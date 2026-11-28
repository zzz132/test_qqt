package probe

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// Only a failed atomic reward write is eligible for automatic completion retry.
// Invalid/stale room identity and transport failures must never be retried here.
type roomRewardPersistenceError struct{ error }

func (failure *roomRewardPersistenceError) Unwrap() error { return failure.error }

func retryableRoomRewardWrite(err error) bool {
	var failure *roomRewardPersistenceError
	return errors.As(err, &failure)
}

const roomSettlementRetryAttempts = 8
const roomSettlementRetryTimeout = 15 * time.Second

// freezeSettlementRecipients keeps the recipient plan of the FIRST attempt that
// reached a database write. A retry that re-prepares after a departure must not
// replace the actual transaction set with a shrunken one: the exhausted probe
// has to inspect the exact events the original write claimed. Only an empty
// slot (no prepared attempt yet) is filled.
func (server *Server) freezeSettlementRecipients(slot *[]roomSettlementRecipient, gameID uint32, prepared []roomSettlementRecipient) {
	if slot == nil {
		return
	}
	if len(*slot) == 0 {
		*slot = append([]roomSettlementRecipient(nil), prepared...)
		return
	}
	if len(*slot) != len(prepared) {
		server.log(logEvent{Level: "warn", Event: "room_settlement_recipients_frozen", GameID: gameID,
			Result: fmt.Sprintf("frozen_%d_reprepared_%d_original_plan_retained", len(*slot), len(prepared))})
	}
}

func roomSettlementRetryDelay(failures uint32) time.Duration {
	if failures == 0 {
		return 200 * time.Millisecond
	}
	return min(time.Second, 200*time.Millisecond<<min(failures-1, 3))
}

func (server *Server) startSessionRoomMatch(session *connectionSession) error {
	state, err := server.sessionRoom(session)
	if err != nil {
		return err
	}
	options, err := server.sessionRoomStartValidationOptions(session, state)
	if err != nil {
		return err
	}
	return server.startSessionRoomMatchWithOptions(session, state, options)
}

func (server *Server) startSessionRoomMatchWithOptions(session *connectionSession, state *roomstate.State, options roomstate.StartValidationOptions) error {
	if session == nil || state == nil {
		return fmt.Errorf("cannot start a room match without session state")
	}
	// Recheck at the actual transition, before entry debit. Preparation can
	// straddle Sunday midnight even if its earlier admission check passed.
	if err := server.validateAdventureDifficultyStart(state.Snapshot()); err != nil {
		return err
	}
	if err := state.ValidateStartWithOptions(session.Profile.PlayerID, options); err != nil {
		return err
	}
	gameID := session.CurrentGameID
	if gameID == 0 {
		return fmt.Errorf("cannot start a room match without an allocated game ID")
	}
	// Reserve the bounded settlement record BEFORE the authoritative room
	// transition. A capacity refusal must leave the room untouched, and a
	// failed start must never leave an authorizing record behind.
	if err := server.reserveRoomSettlementGate(state.Snapshot().RoomID, gameID); err != nil {
		return err
	}
	started := false
	defer func() {
		if !started {
			server.discardRoomSettlementGate(gameID)
		}
	}()
	if _, err := server.worldState().StartMatchWithIDOptions(sessionWorldUIN(session), gameID, options); err != nil {
		return err
	}
	// Authorization for this game's rewards exists only from this real start.
	if err := server.activateRoomSettlementGate(gameID); err != nil {
		if _, rollbackErr := server.worldState().CompleteMatch(sessionWorldUIN(session), gameID); rollbackErr != nil {
			return fmt.Errorf("%w; roll back room start: %v", err, rollbackErr)
		}
		return err
	}
	started = true
	return nil
}

// validateSessionRoomStart owns the account-backed admission checks that the
// pure room state cannot perform. Item 99 is the original client entitlement;
// item 30098 is the local competitive Boss counterpart. Neither is consumed.
func (server *Server) validateSessionRoomStart(session *connectionSession, state *roomstate.State) error {
	if state != nil && session != nil {
		snapshot := state.Snapshot()
		category, categoryErr := snapshot.Settings.GameType.Category()
		if categoryErr != nil {
			return categoryErr
		}
		if err := server.validateAdventureDifficultyStart(snapshot); err != nil {
			return err
		}
		hasBossCard := profileOwnsActiveUncollectedItem(session.Profile, game.SinglePlayerBossCardItemID)
		hasAICard := server.config.CompetitiveAI.Enabled && profileOwnsActiveUncollectedItem(session.Profile, game.CompetitiveAICardItemID)
		// A multiplayer cooperative Boss needs every participant's summon materials,
		// not the single-player entitlement. Resolve that qualification before
		// the ordinary two-camp gate can reject an otherwise valid Boss room.
		if category == roomstate.CategoryCompetitive && len(snapshot.Members) > 1 &&
			!snapshot.Settings.RandomTeams && snapshot.Settings.Map.Kind == roomstate.MapSelectionFixed && server.mapCatalog != nil {
			selected, exists := server.mapCatalog.CompetitiveMap(snapshot.Settings.Map.MapID)
			if exists && len(selected.BossCandidates) != 0 {
				participants, err := server.localCompetitiveParticipants(session)
				if err != nil {
					return err
				}
				activation, err := server.resolveCompetitiveMatchActivation(session, selected, participants)
				if err != nil {
					return err
				}
				if activation.Active {
					return state.ValidateStartWithOptions(session.Profile.PlayerID, roomstate.StartValidationOptions{DeferCompetitiveTopology: true})
				}
			}
		}
		if category == roomstate.CategoryCompetitive && (hasBossCard || hasAICard) {
			eligible, eligibilityErr := server.competitiveControlCardAdmissionEligible(snapshot)
			if eligibilityErr != nil {
				return eligibilityErr
			}
			if eligible {
				// Preparation resolves Boss qualification first, AI fill second and
				// ordinary room topology last. Keep phase/readiness authoritative here
				// without rejecting a roster that one of those two overlays will replace.
				return state.ValidateStartWithOptions(session.Profile.PlayerID, roomstate.StartValidationOptions{DeferCompetitiveTopology: true})
			}
		}
	}
	options, err := server.sessionRoomStartValidationOptions(session, state)
	if err != nil {
		return err
	}
	return state.ValidateStartWithOptions(session.Profile.PlayerID, options)
}

func (server *Server) competitiveControlCardAdmissionEligible(snapshot roomstate.Snapshot) (bool, error) {
	switch snapshot.Settings.Map.Kind {
	case roomstate.MapSelectionRandom:
		// Random competitive selection is resolved exclusively through
		// RandomEligibleOrdinaryCompetitive.
		return true, nil
	case roomstate.MapSelectionFixed:
		if server.mapCatalog == nil {
			return false, fmt.Errorf("competitive room %d has no map catalog", snapshot.RoomID)
		}
		selected, ok := server.mapCatalog.CompetitiveMap(snapshot.Settings.Map.MapID)
		if !ok {
			return false, fmt.Errorf("fixed competitive map %d is not installed or selectable", snapshot.Settings.Map.MapID)
		}
		return competitiveMapAllowsControlCardAdmission(selected), nil
	default:
		return false, fmt.Errorf("unknown competitive map selection kind %d", snapshot.Settings.Map.Kind)
	}
}

func (server *Server) sessionRoomStartValidationOptions(session *connectionSession, state *roomstate.State) (roomstate.StartValidationOptions, error) {
	if session == nil || state == nil {
		return roomstate.StartValidationOptions{}, fmt.Errorf("cannot validate a room start without session state")
	}
	snapshot := state.Snapshot()
	if err := server.validateContestStart(session, snapshot); err != nil {
		return roomstate.StartValidationOptions{}, err
	}
	category, err := snapshot.Settings.GameType.Category()
	if err != nil {
		return roomstate.StartValidationOptions{}, err
	}
	if len(snapshot.Members) != 1 {
		return roomstate.StartValidationOptions{}, nil
	}
	switch category {
	case roomstate.CategoryAdventure:
		if server.contestPlanForRoom(snapshot.RoomID) != nil {
			return roomstate.StartValidationOptions{}, nil
		}
		if !profileOwnsActiveItem(session.Profile, game.SinglePlayerAdventureCardItemID) {
			return roomstate.StartValidationOptions{}, fmt.Errorf("single-player adventure room %d requires item %d", snapshot.RoomID, game.SinglePlayerAdventureCardItemID)
		}
		return roomstate.StartValidationOptions{}, nil
	case roomstate.CategoryCompetitive:
		if !profileOwnsActiveUncollectedItem(session.Profile, game.SinglePlayerBossCardItemID) {
			return roomstate.StartValidationOptions{}, fmt.Errorf("single-player competitive Boss room %d requires item %d", snapshot.RoomID, game.SinglePlayerBossCardItemID)
		}
		return roomstate.StartValidationOptions{AllowSinglePlayerCompetitive: true}, nil
	default:
		return roomstate.StartValidationOptions{}, nil
	}
}

// completeAdventureMatch disposes the short-lived battle while retaining the
// long-lived room, owner, members, and selected next-match configuration.
func (server *Server) completeAdventureMatch(session *connectionSession, connectionID string, settlement *adventureSettlementCommit) error {
	roomID := sessionRoomActorID(session)
	if roomID == 0 {
		return fmt.Errorf("cannot complete adventure without an active room")
	}
	return runRoomActor(server, roomID, "complete-adventure-match", func() error {
		return server.completeAdventureMatchOnRoomActor(session, connectionID, settlement)
	})
}

func (server *Server) completeAdventureMatchOnRoomActor(session *connectionSession, connectionID string, settlement *adventureSettlementCommit) error {
	if session == nil {
		return fmt.Errorf("cannot complete adventure without an active game")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.CurrentGameID == 0 {
		return fmt.Errorf("cannot complete adventure without an active game")
	}
	gameID := session.CurrentGameID
	mapID := session.CurrentMapID
	modeID := server.roomTaskMode(session.RoomID)
	if err := server.beginAdventureSettlement(sessionWorldUIN(session), gameID, session.RoomID); err != nil {
		return err
	}
	if settlement != nil {
		settlement.Deferred = false
		if err := server.commitAdventureSettlement(session, *settlement, connectionID); err != nil {
			return err
		}
		server.advanceTasksAfterMatch(session.UIN, mapID, modeID, settlement.Result, session.Profile, connectionID)
	}
	if _, err := server.worldState().FinishSettlement(sessionWorldUIN(session), gameID); err != nil {
		return err
	}
	server.broadcastRoomLobbyMutation(session.Profile.SectionID, session.RoomID, false, "qqt_room_lobby_push_adventure_settled")
	if battle, battleErr := server.adventureBattle(gameID); battleErr == nil {
		server.retireCommittedAdventureBattle(gameID, battle)
	} else {
		server.removeAdventureBattle(gameID)
	}
	session.CurrentGameID = 0
	session.CurrentStageGameID = 0
	session.CurrentMapID = 0
	server.log(logEvent{
		Level: "info", Event: "adventure_match_completed_room_retained", ConnectionID: connectionID,
		RoomID: fmt.Sprint(session.RoomID), Result: fmt.Sprintf("game_%d_room_preparing", gameID),
	})
	return nil
}

// completeAdventureRoomMatch commits one authoritative GAME_OVER for every
// connected participant before returning the retained room to preparing.
// Each account receives only its own progression and collected items, while
// all clients consume the same result table.
func (server *Server) completeAdventureRoomMatch(actor *connectionSession, connectionID string, commit adventureRoomSettlementCommit) error {
	roomID := sessionRoomActorID(actor)
	if roomID == 0 {
		return fmt.Errorf("cannot complete adventure room without an active room")
	}
	return runRoomActor(server, roomID, "complete-adventure-room-match", func() error {
		return server.completeAdventureRoomMatchOnRoomActor(actor, connectionID, commit)
	})
}

func (server *Server) completeAdventureRoomMatchOnRoomActor(actor *connectionSession, connectionID string, commit adventureRoomSettlementCommit) error {
	if actor == nil || commit.Battle == nil {
		return fmt.Errorf("cannot complete adventure room without an active game and battle")
	}
	actor.mu.Lock()
	gameID, roomID, actorUIN, sectionID := actor.CurrentGameID, actor.RoomID, sessionWorldUIN(actor), actor.Profile.SectionID
	actor.mu.Unlock()
	if gameID == 0 || roomID == 0 {
		return fmt.Errorf("cannot complete adventure room without an active game and room")
	}
	owner := commit.SettlementOwner
	if owner == "" {
		owner = server.newRoomSettlementOwner(roomID, gameID)
	}
	lease, err := server.beginRoomSettlementWrite(gameID, owner, server.currentSettlementRoom(roomID))
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			lease.Keep()
		}
	}()
	members := server.liveRoomMatchSessions(roomID, gameID)
	if len(members) == 0 {
		members = []*connectionSession{actor}
	}
	prepared := make([]preparedAdventureRoomSettlement, 0, len(members))
	// Freeze the whole-party item-use snapshot once for the whole batch: every
	// member row of this transaction must record the identical final total.
	snapshot := server.adventureItemUseSnapshotForGame(gameID)
	for _, member := range members {
		member.mu.Lock()
		settlement, settlementErr := adventureSettlementForPlayer(commit.GameOver, member.Profile.PlayerID)
		if settlementErr == nil {
			settlementErr = attachAdventureCollectedItems(commit.Battle, member.Profile.PlayerID, &settlement)
		}
		if settlementErr != nil {
			member.mu.Unlock()
			return settlementErr
		}
		var item preparedAdventureRoomSettlement
		if settlementErr == nil {
			item, settlementErr = server.prepareAdventureRoomSettlement(member, settlement, snapshot)
		}
		member.mu.Unlock()
		if settlementErr != nil {
			return settlementErr
		}
		prepared = append(prepared, item)
	}
	// Freeze the exact transaction recipients (account + per-stage event)
	// from the first prepared settlements, so an exhausted retry probes the
	// same events the durable write claimed even if a member departed since.
	if commit.Recipients != nil {
		recipients := make([]roomSettlementRecipient, 0, len(prepared))
		for _, item := range prepared {
			recipients = append(recipients, roomSettlementRecipient{UIN: item.uin, Stage: item.petRound.RewardEventID, Player: item.playerID})
		}
		server.freezeSettlementRecipients(commit.Recipients, gameID, recipients)
	}
	// Adventure keeps the finalized-ledger proof: its SQL batch may expand to
	// earlier departed escrow rows, so the credential scope is not limited to
	// the live terminal recipients. Competitive attaches its exact batch claim.
	if err := server.beginAdventureSettlement(actorUIN, gameID, roomID); err != nil {
		return err
	}
	persistErr := server.persistAdventureRoomSettlements(prepared)
	if persistErr != nil {
		return &roomRewardPersistenceError{persistErr}
	}
	committed = true
	lease.Commit(server.currentSettlementRoom(roomID))
	if persistErr == nil {
		server.applyAdventureRoomSettlementProfiles(prepared, nil)
		for _, item := range prepared {
			server.sendPetGrowthRefresh(item.uin)
		}
	}
	if _, err := server.worldState().FinishSettlement(actorUIN, gameID); err != nil {
		if persistErr != nil {
			return fmt.Errorf("persist adventure room settlement: %v; finish room settlement: %w", persistErr, err)
		}
		// The reward transaction already committed. A room-reset failure must
		// never downgrade that decision to an abandoned settlement; retry only
		// the state transition and keep publishing the committed result.
		server.log(logEvent{Level: "error", Event: "adventure_room_finalize_failed", RoomID: fmt.Sprint(roomID), GameID: gameID, ErrorContext: err.Error()})
		server.retryCommittedRoomReset(roomID, gameID, 0)
	}
	server.contestSettlement(gameID, commit.GameOver)
	server.retireCommittedAdventureBattle(gameID, commit.Battle)
	for _, member := range members {
		member.mu.Lock()
		if member.CurrentGameID == gameID {
			member.CurrentGameID = 0
			member.CurrentStageGameID = 0
			member.CurrentMapID = 0
		}
		member.mu.Unlock()
	}
	server.broadcastRoomLobbyMutation(sectionID, roomID, false, "qqt_room_lobby_push_adventure_settled")
	if persistErr == nil {
		for _, item := range prepared {
			template := item.session.packetTemplate()
			if !server.enqueueAdventureSettlementInventoryRefresh(
				item.session.connection, item.session, item.session.connectionID,
				item.session.localAddress, item.session.remoteAddress, template, &item.settlement,
			) {
				server.log(logEvent{Level: "warn", Event: "adventure_settlement_inventory_refresh_failed", ConnectionID: item.session.connectionID, RoomID: fmt.Sprint(roomID), Result: fmt.Sprintf("game_%d_player_%d", gameID, item.playerID)})
			}
		}
	}
	completionResult := fmt.Sprintf("game_%d_players_%d_room_preparing", gameID, len(prepared))
	if persistErr != nil {
		completionResult += "_persistence_failed"
	}
	server.log(logEvent{
		Level: "info", Event: "adventure_room_match_completed", ConnectionID: connectionID,
		RoomID: fmt.Sprint(roomID), Result: completionResult,
	})
	return persistErr
}

// completeCompetitiveRoomMatch persists one ordinary competitive outcome per
// participant, retains room membership, and resets readiness for the next
// round. Adventure counters and ExtPoint are never touched here.
func (server *Server) completeCompetitiveRoomMatch(actor *connectionSession, connectionID string, commit competitiveRoomSettlementCommit) error {
	roomID := commit.RoomID
	if roomID == 0 {
		// Synchronous internal callers already supply their current actor.
		// TCP transport always captures RoomID at the dispatch boundary.
		roomID = sessionRoomActorID(actor)
	}
	if roomID == 0 {
		return fmt.Errorf("cannot complete competitive room without an active room")
	}
	if server.asyncCompetitiveCompletion(&commit) {
		job, err := callRoomActor(server, roomID, "capture-competitive-room-result", func() (*competitiveCompletionJob, error) {
			return server.startCompetitiveCompletionOnRoomActor(roomID, commit, "qqt_competitive_game_over_completed", true)
		})
		if err != nil || job == nil {
			return err
		}
		<-job.first
		return job.firstErr
	}
	return runRoomActor(server, roomID, "complete-competitive-room-match", func() error {
		if commit.RoomID != 0 && commit.Battle != nil {
			gameID := commit.Battle.GameID()
			registered, err := server.competitiveBattle(gameID)
			if err != nil || registered != commit.Battle {
				return nil
			}
			members := server.liveRoomMatchSessions(roomID, gameID)
			if len(members) == 0 {
				return nil
			}
			// A departed producer was settled by departure. Complete the
			// original room from a remaining participant, exactly once.
			actor = members[0]
		}
		return server.completeCompetitiveRoomMatchOnRoomActor(actor, connectionID, commit)
	})
}

func (server *Server) completeCompetitiveRoomMatchOnRoomActor(actor *connectionSession, connectionID string, commit competitiveRoomSettlementCommit) error {
	if actor == nil || commit.Battle == nil {
		return fmt.Errorf("cannot complete competitive room without an active game and battle")
	}
	// An earlier departure can be persisting outside this actor. Retry the
	// terminal delivery, without holding up the remaining room's event loop.
	if commit.Battle.HasPendingExperienceCommits() {
		return &roomRewardPersistenceError{fmt.Errorf("departure reward receipt is still committing")}
	}
	participants := commit.Battle.Participants()
	if len(commit.GameOver.Results) != len(participants) {
		return fmt.Errorf("competitive GAME_OVER has %d results for %d participants", len(commit.GameOver.Results), len(participants))
	}
	for _, participant := range participants {
		if _, err := competitiveSettlementForPlayer(commit.GameOver, participant.PlayerID); err != nil {
			return err
		}
	}
	actor.mu.Lock()
	gameID, roomID, actorUIN, sectionID := actor.CurrentGameID, actor.RoomID, sessionWorldUIN(actor), actor.Profile.SectionID
	actor.mu.Unlock()
	if gameID == 0 || roomID == 0 {
		return fmt.Errorf("cannot complete competitive room without an active game and room")
	}
	if gameID != commit.Battle.GameID() {
		return fmt.Errorf("competitive settlement game %d does not match active game %d", commit.Battle.GameID(), gameID)
	}
	owner := commit.SettlementOwner
	if owner == "" {
		owner = server.newRoomSettlementOwner(roomID, gameID)
	}
	lease, err := server.beginRoomSettlementWrite(gameID, owner, server.currentSettlementRoom(roomID))
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			lease.Keep()
		}
	}()
	members := server.liveRoomMatchSessions(roomID, gameID)
	if len(members) == 0 {
		members = []*connectionSession{actor}
	}
	codexAt := commit.Battle.PetCodexSettlementTime(time.Now())
	marriageBonuses := server.marriageExperienceBonuses(members)
	sceneRewards := commit.Battle.SceneRewards()
	collectedBossItems := commit.Battle.CollectedBossItemsForSettlement()
	prepared := make([]preparedCompetitiveRoomSettlement, 0, len(members))
	for _, member := range members {
		member.mu.Lock()
		settlement, settlementErr := competitiveSettlementForPlayer(commit.GameOver, member.Profile.PlayerID)
		settlement.CodexAt = codexAt
		if settlementErr != nil {
			member.mu.Unlock()
			return settlementErr
		}
		reward := sceneRewards[member.Profile.PlayerID]
		settlement.SceneExperience = reward.Experience
		settlement.MoneyReward = reward.Money
		server.applyCompetitiveEconomyRules(&settlement, commit.Battle)
		settlement.CollectedItems = collectedBossItems[member.Profile.PlayerID]
		stampPatternAward(&settlement, commit.Battle)
		var item preparedCompetitiveRoomSettlement
		if settlementErr == nil {
			item, settlementErr = server.prepareCompetitiveRoomSettlement(member, settlement, marriageBonuses[member.UIN])
		}
		member.mu.Unlock()
		if settlementErr != nil {
			return settlementErr
		}
		prepared = append(prepared, item)
	}
	// Freeze the exact transaction recipients from the first prepared
	// settlements, so an exhausted retry probes the same per-stage events the
	// durable write claimed even if a member departed since.
	if commit.Recipients != nil {
		recipients := make([]roomSettlementRecipient, 0, len(prepared))
		for _, item := range prepared {
			recipients = append(recipients, roomSettlementRecipient{UIN: item.uin, Stage: item.petRound.RewardEventID, Player: item.playerID})
		}
		server.freezeSettlementRecipients(commit.Recipients, gameID, recipients)
		// Never replace an earlier unknown transaction scope with the current
		// live set. Only a definitively missing marker proves that the first
		// scope did not commit; otherwise the frozen plan is retained for
		// recovery.
		if len(*commit.Recipients) != 0 && len(*commit.Recipients) != len(recipients) {
			exact, found, markerErr := server.roomSettlementMarkerState(gameID, owner, "", *commit.Recipients)
			if markerErr != nil {
				return &roomRewardPersistenceError{markerErr}
			}
			if found || exact {
				return &roomRewardPersistenceError{fmt.Errorf("game %d settlement scope changed after a durable marker", gameID)}
			}
			*commit.Recipients = recipients
		}
		if len(*commit.Recipients) == 0 {
			*commit.Recipients = recipients
		}
	}
	if commit.Recipients != nil {
		claim := server.roomSettlementClaim(gameID, owner, "", *commit.Recipients)
		for index := range prepared {
			prepared[index].petRound.RoomClaim = claim
		}
	}
	// Like adventure, retry only the same retained game in PhaseSettling.
	if err := server.beginAdventureSettlement(actorUIN, gameID, roomID); err != nil {
		return err
	}
	persistErr := server.persistCompetitiveRoomSettlements(prepared)
	if persistErr != nil {
		return &roomRewardPersistenceError{persistErr}
	}
	committed = true
	lease.Commit(server.currentSettlementRoom(roomID))
	if persistErr == nil {
		for _, item := range prepared {
			commit.Battle.RecordCommittedExperience(item.playerID, item.progression.AppliedPoints)
		}
		server.applyCompetitiveRoomSettlementProfiles(prepared, nil)
		for _, item := range prepared {
			server.sendPetGrowthRefresh(item.uin)
		}
	}
	if _, err := server.worldState().FinishSettlement(actorUIN, gameID); err != nil {
		if persistErr != nil {
			return fmt.Errorf("persist competitive room settlement: %v; finish room settlement: %w", persistErr, err)
		}
		// The reward transaction already committed. A room-reset failure must
		// never downgrade that decision to an abandoned settlement; retry only
		// the state transition and keep publishing the committed result.
		server.log(logEvent{Level: "error", Event: "competitive_room_finalize_failed", RoomID: fmt.Sprint(roomID), GameID: gameID, ErrorContext: err.Error()})
		server.retryCommittedRoomReset(roomID, gameID, 0)
	}
	roomOwnerID := uint16(0)
	if room, active := server.worldState().Room(roomID); active {
		roomOwnerID = room.Snapshot().OwnerID
	}
	server.broadcastCompetitiveAILeaveProjections(roomID, gameID, roomOwnerID, commit.Battle.ArbitratorPlayerID())
	server.removeCompetitiveBattle(gameID)
	for _, member := range members {
		member.mu.Lock()
		if member.CurrentGameID == gameID {
			member.CurrentGameID = 0
			member.CurrentStageGameID = 0
			member.CurrentMapID = 0
		}
		member.mu.Unlock()
	}
	server.broadcastRoomLobbyMutation(sectionID, roomID, false, "qqt_room_lobby_push_competitive_settled")
	if commit.deferredRefreshes != nil {
		*commit.deferredRefreshes = prepared
	} else {
		server.publishCompetitiveSettlementRefreshes(prepared, roomID, gameID)
	}

	completionResult := fmt.Sprintf("game_%d_players_%d_room_preparing", gameID, len(members))
	if persistErr != nil {
		completionResult += "_persistence_failed"
	}
	server.log(logEvent{
		Level: "info", Event: "competitive_room_match_completed", ConnectionID: connectionID,
		RoomID: fmt.Sprint(roomID), Result: completionResult,
	})
	return persistErr
}

func marriageOutcomeBaseIntimacy(result game.GameResultCode) uint32 {
	switch result {
	case game.GameResultWin:
		return 3
	case game.GameResultDraw:
		return 2
	case game.GameResultLoss:
		return 1
	default:
		return 0
	}
}

func marriageSharedBaseIntimacy(first, second game.GameResultCode) uint32 {
	firstBase := marriageOutcomeBaseIntimacy(first)
	secondBase := marriageOutcomeBaseIntimacy(second)
	if firstBase == 0 || secondBase == 0 {
		return 0
	}
	return (firstBase + secondBase) / 2
}

func coupleLoveCardMultiplier(store *persistence.PlayerStore, firstUIN, secondUIN uint32, now time.Time) (uint32, error) {
	var lookupErr error
	for _, uin := range []uint32{firstUIN, secondUIN} {
		_, _, active, err := store.ActiveTimedEffect(context.Background(), uin, persistence.TimedEffectLoveCard, now)
		if err != nil {
			lookupErr = err
			continue
		}
		if active {
			return 2, nil
		}
	}
	return 1, lookupErr
}

type preparedCompetitiveRoomSettlement struct {
	coinRoster        []match.DirectCoinRecipient
	petRound          application.PetRoundSettlement
	session           *connectionSession
	playerID          uint16
	uin               uint32
	settlement        competitiveSettlementCommit
	pointEffects      competitivePointEffects
	rankingBasePoints uint32
	moneyEffects      petRewardEffects
	moneyReceipt      *persistence.CompetitiveMoneyReceipt
	pointsReplayed    bool
	dailyPointsCapped bool
	baseProfile       game.PlayerProfile
	profile           game.PlayerProfile
	progression       game.ProgressionChange
}

func settlementStageGameID(session *connectionSession) uint32 {
	if session == nil {
		return 0
	}
	if session.CurrentStageGameID != 0 {
		return session.CurrentStageGameID
	}
	return session.CurrentGameID
}

func (server *Server) prepareCompetitiveRoomSettlement(session *connectionSession, settlement competitiveSettlementCommit, marriageBonusPercent uint32) (preparedCompetitiveRoomSettlement, error) {
	if session == nil || session.Profile.PlayerID == 0 {
		return preparedCompetitiveRoomSettlement{}, fmt.Errorf("competitive room settlement has no player session")
	}
	settlement.CodexAt = server.competitiveCodexSettlementTime(session, settlement.CodexAt)
	elapsed := server.competitiveRoundElapsed(session)
	settlement.SceneExperience = server.competitiveSettlementSceneExperience(settlement, elapsed)
	pointEffects, moneyEffects, err := server.competitiveSettlementRewardEffects(session, settlement, true)
	if err != nil {
		return preparedCompetitiveRoomSettlement{}, err
	}
	if settlement.BossExperience != nil && pointEffects.BossExperienceAward != nil {
		policy := *settlement.BossExperience
		policy.Award = *pointEffects.BossExperienceAward
		policy.MarriageBonusPercent = marriageBonusPercent
		settlement.BossExperience = &policy
	}
	rankingBasePoints := server.competitiveBaseRankingPoints(session, settlement)
	beforeMarriageBonus := pointEffects.FinalPoints
	if pointEffects.WorkbookReward != nil {
		pointEffects.FinalPoints = finishWorkbookExperience(pointEffects, marriageBonusPercent)
	} else {
		if !server.isShortCompetitiveSettlement(settlement, elapsed) {
			pointEffects.FinalPoints = addMarriageExperienceBonus(pointEffects.FinalPoints, marriageBonusPercent)
		}
		pointEffects.FinalPoints = applyStaffSettlementRewardBonus(pointEffects.RewardIdentity, pointEffects.FinalPoints, server.isShortCompetitiveSettlement(settlement, elapsed))
		pointEffects.FinalPoints = saturatingAddUint32(pointEffects.FinalPoints, pointEffects.ScenePoints)
	}
	if marriageBonusPercent != 0 && !server.isShortCompetitiveSettlement(settlement, elapsed) {
		server.log(logEvent{Level: "info", Event: "competitive_marriage_experience_bonus", ConnectionID: session.connectionID, AccountID: fmt.Sprint(session.UIN), Result: fmt.Sprintf("level_percent_%d_before_%d_after_%d", marriageBonusPercent, beforeMarriageBonus, pointEffects.FinalPoints)})
	}
	intimacy, intimacyErr := server.settlementPetIntimacy(session)
	if intimacyErr != nil {
		return preparedCompetitiveRoomSettlement{}, intimacyErr
	}
	settlement.MoneyReward, settlement.DirectMoneyRequested = server.finalCompetitiveMoney(session, settlement, elapsed, moneyEffects.FinalValue)
	// Durable, exactly-once task progress for this match. It is written in the
	// same transaction as the settlement, so a retry or a finalize-only
	// recovery cannot count the match twice.
	taskPlan := server.matchTaskPlan(settlement.CodexAt, session.CurrentMapID, server.roomTaskMode(session.RoomID))
	taskPlan.Result = settlement.Result
	return preparedCompetitiveRoomSettlement{
		coinRoster: server.competitiveCoinRosterForSession(session),
		petRound:   server.observablePetRound(session, application.PetRoundSettlement{GameID: session.CurrentGameID, RewardEventID: settlementStageGameID(session), ElapsedMS: server.competitiveRoundElapsed(session), CodexAt: settlement.CodexAt, MatchTasks: &taskPlan, IntimacyEffect: intimacy, MarriageBase: marriageOutcomeBaseIntimacy(settlement.Result)}),
		session:    session, playerID: session.Profile.PlayerID, uin: session.UIN,
		settlement: settlement, pointEffects: pointEffects, rankingBasePoints: rankingBasePoints, moneyEffects: moneyEffects, baseProfile: clonePlayerProfile(session.Profile),
	}, nil
}

func (server *Server) competitiveSettlementRewardEffects(session *connectionSession, settlement competitiveSettlementCommit, commitDaily bool) (competitivePointEffects, petRewardEffects, error) {
	return server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, server.competitiveRoundElapsed(session), commitDaily)
}

func (server *Server) competitiveSettlementRewardEffectsAtElapsed(session *connectionSession, settlement competitiveSettlementCommit, elapsed uint32, commitDaily bool) (competitivePointEffects, petRewardEffects, error) {
	// Do this before bonuses, policy lookup and daily allowance accounting.
	// Missing clocks/policies must never turn an active exit into a reward.
	if settlement.ForfeitRewards {
		return competitivePointEffects{}, petRewardEffects{}, nil
	}
	if settlement.WorkbookExperienceUnavailable {
		return competitivePointEffects{}, petRewardEffects{}, fmt.Errorf("competitive battle has no start-frozen experience policy")
	}
	if competitiveExperienceTooShort(elapsed) {
		// Keep the existing money calculation; zero XP before any bonus or
		// allowance can be applied. The normal atomic settlement still runs.
		_, money, _, err := server.competitiveSessionRewardEffectsWithProfile(session, settlement.Result, 0, settlement.MoneyReward, settlement.CodexAt)
		effects := competitivePointEffects{}
		if settlement.BossExperience != nil {
			award := settlement.BossExperience.Award
			award.BossBasePoints = 0
			effects.BossExperienceAward = &award
		}
		return effects, money, err
	}
	if settlement.WorkbookExperience != nil {
		return server.workbookRewardEffects(session, settlement, elapsed)
	}
	if settlement.BossExperience != nil {
		return server.bossExperienceRewardEffects(session, settlement, elapsed)
	}
	settlement.Points = server.observableCompetitivePoints(session, settlement.Points)
	baseMultiplier := server.currentExperienceMultiplier()
	baseWithBonus := scaleExperience(settlement.Points, baseMultiplier)
	effects, moneyEffects, profile, err := server.competitiveSessionRewardEffectsWithProfile(session, settlement.Result, baseWithBonus, settlement.MoneyReward, settlement.CodexAt)
	if err != nil {
		return competitivePointEffects{}, petRewardEffects{}, err
	}
	// The historical GM multiplier is part of the base before its divisor and
	// allowance. Cap and charge that base once, before equipment, pets, account
	// or marriage bonuses: successful bonuses must not be swallowed by the cap.
	// Resolve the pet using the original base first to preserve its seeded roll.
	effects.BaseAllowance, effects.DailyPointsCapped = server.dailyPointRulesWithShortRoundReceipt(session, baseWithBonus, baseMultiplier, settlement.PointCap, commitDaily, server.isShortCompetitiveSettlement(settlement, elapsed))
	allowed := effects
	allowed.BasePoints = effects.BaseAllowance
	allowed = finalizeCompetitivePointEffects(allowed)
	effects.FinalPoints = competitiveAccountExperience(profile, allowed.FinalPoints, settlement.DailyMode, baseMultiplier, petCodexSettlementTime(settlement.CodexAt))
	// Collected scene points are credited at face value, outside every reward
	// bonus and the base daily allowance. The short-round gate still applies.
	effects.ScenePoints = settlement.SceneExperience
	return effects, moneyEffects, nil
}

func (server *Server) competitiveBossPointCap(candidateID string) uint32 {
	candidate, ok := mapdata.LookupCompetitiveBossCandidate(candidateID)
	if !ok {
		return 0
	}
	small, large := uint32(900), uint32(1_800)
	if server != nil && server.config.GMSettings != nil {
		settings := server.config.GMSettings.Snapshot()
		small, large = settings.CompetitiveBossSmallPointCap, settings.CompetitiveBossLargePointCap
	}
	if candidate.Entity.HP > 5 {
		return large
	}
	return small
}

func (server *Server) applyCompetitiveEconomyRules(settlement *competitiveSettlementCommit, battle *match.CompetitiveBattle) {
	if settlement == nil || battle == nil {
		return
	}
	if battle.Objective() == match.CompetitiveObjectiveBoss {
		server.stampBossExperience(settlement, battle)
		return
	}
	server.stampWorkbookExperience(settlement, battle)
	settlement.MoneyReward = saturatingAddUint32(settlement.MoneyReward, server.outcomeMoney(battle, settlement.Result))
}

func (server *Server) persistCompetitiveRoomSettlementsOnce(prepared []preparedCompetitiveRoomSettlement) error {
	if len(prepared) == 0 {
		return fmt.Errorf("competitive room settlement has no prepared members")
	}
	if server.playerStore == nil {
		for index := range prepared {
			updated, progression, err := application.ProjectCompetitiveSettlement(server.equipmentCatalog, prepared[index].baseProfile, application.CompetitiveSettlement{
				Result: prepared[index].settlement.Result, Points: prepared[index].pointEffects.FinalPoints,
				ScenePoints: progressionScenePoints(prepared[index].pointEffects),
				MoneyReward: prepared[index].settlement.MoneyReward, CollectedItems: prepared[index].settlement.CollectedItems,
				PatternMode: prepared[index].settlement.PatternMode, PatternAward: patternAwardFor(prepared[index].settlement),
			})
			if err != nil {
				return err
			}
			prepared[index].profile, prepared[index].progression = updated, progression
		}
		return nil
	}
	players, err := server.players()
	if err != nil {
		return err
	}
	requests := make([]application.CompetitiveSettlementRequest, 0, len(prepared))
	for _, item := range prepared {
		if item.uin == 0 {
			return fmt.Errorf("cannot persist competitive settlement for player %d without a UIN", item.playerID)
		}
		requests = append(requests, application.CompetitiveSettlementRequest{UIN: item.uin, Settlement: application.CompetitiveSettlement{
			PetRound:          item.petRound,
			ScenePoints:       progressionScenePoints(item.pointEffects),
			ExperienceAward:   workbookExperienceAward(item.settlement),
			RankingBasePoints: &item.rankingBasePoints,
			Result:            item.settlement.Result, Points: item.pointEffects.FinalPoints, MoneyReward: item.settlement.MoneyReward, MoneyAward: server.competitiveMoneyAward(item.session, item.settlement.CodexAt, item.settlement.DirectMoneyRequested),
			CollectedItems: item.settlement.CollectedItems,
			PatternMode:    item.settlement.PatternMode, PatternAward: patternAwardFor(item.settlement),
		}})
	}
	results, err := players.ApplyCompetitiveSettlements(context.Background(), requests)
	if err != nil {
		return err
	}
	for index := range prepared {
		result, ok := results[prepared[index].uin]
		if !ok {
			return fmt.Errorf("competitive room settlement omitted UIN %d", prepared[index].uin)
		}
		prepared[index].profile, prepared[index].progression = result.Profile, result.Progression
		prepared[index].moneyReceipt = nil
		if result.MoneyCredit != nil {
			prepared[index].moneyReceipt = &persistence.CompetitiveMoneyReceipt{
				MoneyCredit: *result.MoneyCredit,
				DailyLimit:  requests[index].Settlement.MoneyAward.DailyLimit,
			}
		}
		prepared[index].pointsReplayed = result.Replayed
		prepared[index].dailyPointsCapped = result.DailyPointsCapped
	}
	return nil
}

// competitivePatternSummary renders the committed mode-rank totals as a compact
// mode:level list. It lets a server log show at a glance whether a settlement
// wrote the right account's pattern progress (the AccountID must match).
func competitivePatternSummary(points []game.PatternPoint) string {
	var builder strings.Builder
	for index := range points {
		if index > 0 {
			builder.WriteByte('_')
		}
		builder.WriteString(fmt.Sprintf("%d:%d", points[index].GameMode, points[index].PatternLevel))
	}
	return builder.String()
}

func (server *Server) applyCompetitiveRoomSettlementProfiles(prepared []preparedCompetitiveRoomSettlement, lockedActor *connectionSession) {
	for _, item := range prepared {
		if item.session != lockedActor {
			item.session.mu.Lock()
		}
		server.logCompetitiveReceipt(item.session, item.baseProfile.GameInfo, item.profile.GameInfo, item.progression.AppliedPoints)
		item.session.replaceProfile(item.profile)
		if item.session != lockedActor {
			item.session.mu.Unlock()
		}
		server.logCompetitiveSettlementReceipt(item.session.connectionID, item.uin, item.petRound.GameID, competitiveSettlementReceipt{
			Result: item.settlement.Result, PointOutcomeBase: item.settlement.OutcomeBasePoints,
			PointBase: item.pointEffects.BasePoints, PointBaseAllowed: item.pointEffects.BaseAllowance,
			EquipmentPercent: item.pointEffects.EquipmentPercent, PetPercent: item.pointEffects.PetPercent,
			PetDoubleChance: item.pointEffects.PetDoubleChance, PetDoubleApplied: item.pointEffects.PetDoubleApplied,
			WinMultiplier: item.pointEffects.WinMultiplier, PointsFinal: item.pointEffects.FinalPoints,
			AppliedPoints: item.progression.AppliedPoints, TotalPoints: item.profile.GameInfo.Point,
			Degree: item.profile.GameInfo.Degree, MoneyBase: item.moneyEffects.BaseValue,
			MoneyPercent: item.moneyEffects.Percent, MoneyDoubleChance: item.moneyEffects.DoubleChance,
			MoneyDoubleApplied: item.moneyEffects.DoubleApplied, MoneyFinal: item.settlement.MoneyReward,
			MoneyBalance: item.profile.GameInfo.Money, Patterns: item.profile.PatternPoints,
			NativeBase: item.settlement.Points, SceneExperience: item.settlement.SceneExperience,
			ScenePoints: item.pointEffects.ScenePoints, PointCap: item.settlement.PointCap,
			ExperienceMultiplier: server.currentExperienceMultiplier(),
		})
	}
}

func (server *Server) writeCompetitiveRoomMoneyNotifications(prepared []preparedCompetitiveRoomSettlement, roomID uint16, gameID uint32) {
	for _, item := range prepared {
		server.writeSettlementMoneyNotification(item.session, item.baseProfile.GameInfo.Money, item.profile.GameInfo.Money, roomID, gameID, "competitive")
		server.writeCompetitiveMoneyRewardAnnouncement(item.session, item.moneyReceipt, roomID, gameID)
	}
}

func (server *Server) writeCompetitiveMoneyRewardAnnouncement(session *connectionSession, receipt *persistence.CompetitiveMoneyReceipt, roomID uint16, gameID uint32) {
	if session == nil || receipt == nil {
		return
	}
	template := session.packetTemplate()
	if len(template) == 0 {
		return
	}
	content := fmt.Sprintf("本次竞技获得糖币 +%d（今日 %d/%d）", receipt.Awarded, receipt.DailyTotal, receipt.DailyLimit)
	if receipt.Capped > 0 {
		content += "，超出今日剩余额度的部分未发放。"
	}
	announcement, err := game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{
		SourcePlayerID:      game.RoomChatSystemSourcePlayerID,
		DestinationPlayerID: session.Profile.PlayerID,
		Content:             content,
	})
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "competitive_money_announcement_failed", ConnectionID: session.connectionID, AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(roomID), GameID: gameID, ErrorContext: err.Error()})
		return
	}
	server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, announcement, "qqt_competitive_game_money_reward_announcement")
}

// Refresh the client from committed balances after settlement.
func (server *Server) writeSettlementMoneyNotification(session *connectionSession, before, after uint32, roomID uint16, gameID uint32, category string) {
	if session == nil {
		return
	}
	if before == after {
		// A capped/zero award can still leave the client's local round
		// calculation ahead of the durable balance.
		server.scheduleCommittedCurrencyRefresh(session.UIN)
		return
	}
	template := session.packetTemplate()
	if len(template) == 0 {
		server.log(logEvent{Level: "warn", Event: category + "_money_reward_notify_skipped", ConnectionID: session.connectionID, RoomID: fmt.Sprint(roomID), Result: fmt.Sprintf("game_%d_player_%d", gameID, session.Profile.PlayerID), ErrorContext: "player has no packet template"})
		return
	}
	moneyNotice, err := game.BuildLocalGameMoneyNotificationFromRequest(template, game.GameMoneyNotification{
		ResultID: 0, MoneyType: 0, Money: after, UIN: session.UIN,
	})
	if err != nil {
		server.log(logEvent{Level: "warn", Event: category + "_money_reward_notify_build_failed", ConnectionID: session.connectionID, RoomID: fmt.Sprint(roomID), Result: fmt.Sprintf("game_%d_player_%d", gameID, session.Profile.PlayerID), ErrorContext: err.Error()})
		return
	}
	server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, moneyNotice, "qqt_"+category+"_game_money_reward")
	server.scheduleCommittedCurrencyRefresh(session.UIN)
}

type preparedAdventureRoomSettlement struct {
	petRound            application.PetRoundSettlement
	session             *connectionSession
	playerID            uint16
	uin                 uint32
	settlement          adventureSettlementCommit
	baseAdventurePoints uint32
	courageEffects      petRewardEffects
	materialBonusItems  int
	baseProfile         game.PlayerProfile
	profile             game.PlayerProfile
	progression         game.ProgressionChange
}

func (server *Server) prepareAdventureRoomSettlement(session *connectionSession, settlement adventureSettlementCommit, snapshot ...adventureItemUseSnapshot) (preparedAdventureRoomSettlement, error) {
	if session == nil || session.Profile.PlayerID == 0 {
		return preparedAdventureRoomSettlement{}, fmt.Errorf("adventure room settlement has no player session")
	}
	settlement.CodexAt = petCodexSettlementTime(settlement.CodexAt)
	baseAdventurePoints := settlement.AdventurePoints
	settlement.AwardMultiplier = server.adventureCourageAwardMultiplier(session)
	reward, rewardErr := server.adventureRewardForSession(session, settlement, true, snapshot...)
	if rewardErr != nil {
		return preparedAdventureRoomSettlement{}, rewardErr
	}
	settlement.Reward = reward
	elapsed := uint32(0)
	if battle, err := server.adventureBattle(session.CurrentGameID); err == nil {
		elapsed = battle.ElapsedMilliseconds()
	}
	itemIDs, petID, petTypeID, err := server.carriedPetEffectItemIDs(session)
	if err != nil {
		return preparedAdventureRoomSettlement{}, err
	}
	intimacy, intimacyErr := server.settlementPetIntimacy(session)
	if intimacyErr != nil {
		return preparedAdventureRoomSettlement{}, intimacyErr
	}

	// Equipment and pet courage bonuses are already projected into the settlement table's
	// fourth score slot by applyAdventurePetCourageBonus; applying it here
	// again would double-count it. Only material quantities are enriched here.
	courageEffects := petRewardEffects{BaseValue: settlement.AdventurePoints, FinalValue: settlement.AdventurePoints}
	materialBonusItems := 0
	codexMaterials := make(map[uint32]uint32)
	petMaterialEffects := make(map[uint32]persistence.PetRewardBonus)
	if len(settlement.CollectedItems) != 0 {
		collected := make(map[uint32]uint32, len(settlement.CollectedItems))
		for itemID, quantity := range settlement.CollectedItems {
			finalQuantity := quantity
			if itemID <= math.MaxUint16 && server.itemKindsByID[uint16(itemID)] == "material" {
				materialEffects := server.applyPetRewardEffectsForType(session, itemIDs, petID, petTypeID, "材料", quantity, itemID)
				// Raw quantities and both flat rates meet at the durable ledger.
				if server.playerStore == nil {
					finalQuantity = materialEffects.FinalValue
				}
				codexMaterials[itemID] = quantity
				petMaterialEffects[itemID] = persistence.PetRewardBonus{BasisPoints: int64(materialEffects.Percent) * 100, DoubleApplied: materialEffects.DoubleApplied, Prohibited: materialEffects.Percent <= -100}
				if finalQuantity != quantity {
					materialBonusItems++
				}
			}
			collected[itemID] = finalQuantity
		}
		settlement.CollectedItems = collected
	}
	return preparedAdventureRoomSettlement{
		petRound: server.observablePetRound(session, application.PetRoundSettlement{GameID: session.CurrentGameID, RewardEventID: settlementStageGameID(session), ElapsedMS: elapsed, CodexAt: settlement.CodexAt, MatchTasks: func() *persistence.MatchTaskPlan {
			// Durable, exactly-once task progress for this match, committed with
			// the settlement itself.
			plan := server.matchTaskPlan(settlement.CodexAt, session.CurrentMapID, server.roomTaskMode(session.RoomID))
			plan.Result = settlement.Result
			return &plan
		}(), CodexMaterials: codexMaterials, MaterialEffects: petMaterialEffects, IntimacyEffect: intimacy}),
		session: session, playerID: session.Profile.PlayerID, uin: session.UIN, settlement: settlement,
		baseAdventurePoints: baseAdventurePoints, courageEffects: courageEffects, materialBonusItems: materialBonusItems,
		baseProfile: clonePlayerProfile(session.Profile),
	}, nil
}

func (server *Server) persistAdventureRoomSettlements(prepared []preparedAdventureRoomSettlement) error {
	if len(prepared) == 0 {
		return fmt.Errorf("adventure room settlement has no prepared members")
	}
	if server.playerStore == nil {
		for index := range prepared {
			updated, progression, err := application.ProjectAdventureSettlement(server.equipmentCatalog, prepared[index].baseProfile, application.AdventureSettlement{
				AwardMultiplier: prepared[index].settlement.AwardMultiplier,
				Result:          prepared[index].settlement.Result, AdventurePoints: prepared[index].settlement.AdventurePoints,
				CollectedItems: prepared[index].settlement.CollectedItems,
			})
			if err != nil {
				return err
			}
			prepared[index].profile, prepared[index].progression = updated, progression
		}
		return nil
	}
	players, err := server.players()
	if err != nil {
		return err
	}
	requests := make([]application.AdventureSettlementRequest, 0, len(prepared))
	var contributions map[uint32]adventurereward.ContributionSnapshot
	if reward := prepared[0].settlement.Reward; reward != nil {
		contributions = server.adventureContributionsByUIN(reward.GameID)
	}
	for _, item := range prepared {
		if item.uin == 0 {
			return fmt.Errorf("cannot persist adventure settlement for player %d without a UIN", item.playerID)
		}
		requests = append(requests, application.AdventureSettlementRequest{UIN: item.uin, Settlement: application.AdventureSettlement{
			Reward:          item.settlement.Reward,
			PetRound:        item.petRound,
			Result:          item.settlement.Result,
			AdventurePoints: item.settlement.AdventurePoints, CollectedItems: item.settlement.CollectedItems,
			Contributions: contributions,
		}})
	}
	// Journal retries happen before the application computes normal final A.
	// One original owner records the identical stage set for the whole party.
	for _, request := range requests {
		if reward := request.Settlement.Reward; reward != nil && len(reward.MinimumVictoryEvidence) > 0 {
			if err := server.persistMinimumVictoryStages(request.UIN, reward.MinimumVictoryEvidence); err != nil {
				return err
			}
			break
		}
	}
	results, err := players.ApplyAdventureSettlements(context.Background(), requests)
	if err != nil {
		return err
	}
	for index := range prepared {
		result, ok := results[prepared[index].uin]
		if !ok {
			return fmt.Errorf("adventure room settlement omitted UIN %d", prepared[index].uin)
		}
		prepared[index].profile, prepared[index].progression = result.Profile, result.Progression
		prepared[index].settlement.Reward = result.AdventureReward
	}
	skip := make(map[uint32]bool, len(prepared))
	for _, item := range prepared {
		skip[item.uin] = true
	}
	server.syncAdventureRewardResults(results, skip)
	if b, err := server.adventureBattle(prepared[0].petRound.GameID); err == nil {
		proof := make(map[uint32]roomCoinProof, len(results))
		for uin, result := range results {
			proof[uin] = roomCoinProof{nickname: result.Profile.Nickname, credit: result.MoneyCredit}
		}
		targets := make([]*connectionSession, 0, len(prepared))
		for _, item := range prepared {
			targets = append(targets, item.session)
		}
		server.publishAdventureRoomCoins(prepared[0].session.RoomID, prepared[0].petRound.GameID, b, proof, targets)
	}
	return nil
}

func (server *Server) applyAdventureRoomSettlementProfiles(prepared []preparedAdventureRoomSettlement, lockedActor *connectionSession) {
	for _, item := range prepared {
		if item.session != lockedActor {
			item.session.mu.Lock()
		}
		previousRank := game.AdventureRankForPoints(item.session.Profile.GameInfo.ExtPoint)
		item.session.replaceProfile(item.profile)
		currentRank := game.AdventureRankForPoints(item.session.Profile.GameInfo.ExtPoint)
		if item.settlement.Reward != nil {
			server.writeAdventureRewardNotifications(item.session, item.settlement.Reward, item.session.RoomID, item.settlement.Reward.GameID)
		}
		if item.session != lockedActor {
			item.session.mu.Unlock()
		}
		server.log(logEvent{
			Level: "info", Event: "adventure_profile_reward_committed", ConnectionID: item.session.connectionID, AccountID: fmt.Sprint(item.uin),
			Result: fmt.Sprintf("outcome_%d_courage_outcome_multiplier_percent_%d_adventure_points_pre_effect_%d_applied_%d_extended_points_%d_level_%d_to_%d_leveled_up_%t", item.settlement.Result, item.settlement.OutcomeMultiplierPercent, item.baseAdventurePoints, item.progression.AppliedPoints, item.profile.GameInfo.ExtPoint, previousRank.Level, currentRank.Level, currentRank.Level > previousRank.Level),
		})
		if item.courageEffects.Percent != 0 || item.courageEffects.DoubleChance != 0 || item.materialBonusItems != 0 {
			server.log(logEvent{
				Level: "info", Event: "adventure_pet_reward_effects", ConnectionID: item.session.connectionID, AccountID: fmt.Sprint(item.uin),
				Result: fmt.Sprintf("courage_base_%d_percent_%d_double_chance_%d_double_applied_%t_final_%d_material_items_modified_%d", item.baseAdventurePoints, item.courageEffects.Percent, item.courageEffects.DoubleChance, item.courageEffects.DoubleApplied, item.settlement.AdventurePoints, item.materialBonusItems),
			})
		}
	}
}

func (server *Server) commitCompetitiveSettlement(session *connectionSession, settlement competitiveSettlementCommit, connectionID string) error {
	if session == nil {
		return fmt.Errorf("competitive settlement has no session")
	}
	gate, gateErr := server.beginRoomSettlementRead(session.CurrentGameID, session.departureRewardContext)
	if gateErr != nil {
		server.log(logEvent{Level: "warn", Event: "competitive_settlement_rewards_denied", ConnectionID: connectionID, AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(session.RoomID), GameID: session.CurrentGameID, ErrorContext: gateErr.Error()})
		return gateErr
	}
	defer releaseRoomSettlementRead(gate)
	if session.UIN == 0 && server.playerStore != nil {
		return fmt.Errorf("cannot persist competitive settlement without a session UIN")
	}
	settlement.CodexAt = server.competitiveCodexSettlementTime(session, settlement.CodexAt)
	elapsed := server.competitiveRoundElapsed(session)
	settlement.SceneExperience = server.competitiveSettlementSceneExperience(settlement, elapsed)
	pointEffects, moneyEffects, pointEffectsErr := server.competitiveSettlementRewardEffects(session, settlement, true)
	if pointEffectsErr != nil {
		return pointEffectsErr
	}
	if settlement.BossExperience != nil && pointEffects.BossExperienceAward != nil {
		policy := *settlement.BossExperience
		policy.Award = *pointEffects.BossExperienceAward
		settlement.BossExperience = &policy
	}
	rankingBasePoints := server.competitiveBaseRankingPoints(session, settlement)
	if pointEffects.WorkbookReward != nil {
		pointEffects.FinalPoints = finishWorkbookExperience(pointEffects, 0)
	} else {
		pointEffects.FinalPoints = applyStaffSettlementRewardBonus(pointEffects.RewardIdentity, pointEffects.FinalPoints, server.isShortCompetitiveSettlement(settlement, elapsed))
		pointEffects.FinalPoints = saturatingAddUint32(pointEffects.FinalPoints, pointEffects.ScenePoints)
	}
	settlement.MoneyReward, settlement.DirectMoneyRequested = server.finalCompetitiveMoney(session, settlement, elapsed, moneyEffects.FinalValue)
	// Mode score is its own currency, independent of the competitive points
	// credited to GAME_INFO.Point: winning a displayed mode (包子/比武/英雄)
	// advances it by one, and a non-displayed objective earns nothing.
	patternAward := patternAwardFor(settlement)
	moneyAward := server.competitiveMoneyAward(session, settlement.CodexAt, settlement.DirectMoneyRequested)
	updated, progression, err := application.ProjectCompetitiveSettlement(server.equipmentCatalog, session.Profile, application.CompetitiveSettlement{
		Result: settlement.Result, Points: pointEffects.FinalPoints, MoneyReward: settlement.MoneyReward, MoneyAward: moneyAward,
		ScenePoints:    progressionScenePoints(pointEffects),
		CollectedItems: settlement.CollectedItems,
		PatternMode:    settlement.PatternMode, PatternAward: patternAward,
	})
	if err != nil {
		return err
	}
	var moneyReceipt *persistence.CompetitiveMoneyReceipt
	pointsReplayed, dailyPointsCapped := false, pointEffects.DailyPointsCapped
	if server.playerStore != nil {
		players, serviceErr := server.players()
		if serviceErr != nil {
			return serviceErr
		}
		results, applyErr := players.ApplyCompetitiveSettlements(context.Background(), []application.CompetitiveSettlementRequest{{UIN: session.UIN, Settlement: application.CompetitiveSettlement{
			PetRound:          server.observablePetRound(session, application.PetRoundSettlement{GameID: session.CurrentGameID, RewardEventID: settlementStageGameID(session), CodexAt: settlement.CodexAt}),
			ExperienceAward:   workbookExperienceAward(settlement),
			RankingBasePoints: &rankingBasePoints,
			ScenePoints:       progressionScenePoints(pointEffects),
			Result:            settlement.Result, Points: pointEffects.FinalPoints, MoneyReward: settlement.MoneyReward, MoneyAward: moneyAward,
			CollectedItems: settlement.CollectedItems,
			PatternMode:    settlement.PatternMode, PatternAward: patternAward,
		}}})
		if applyErr != nil {
			return applyErr
		}
		result := results[session.UIN]
		updated, progression = result.Profile, result.Progression
		if result.MoneyCredit != nil {
			moneyReceipt = &persistence.CompetitiveMoneyReceipt{MoneyCredit: *result.MoneyCredit, DailyLimit: moneyAward.DailyLimit}
		}
		pointsReplayed = result.Replayed
		dailyPointsCapped = dailyPointsCapped || result.DailyPointsCapped
	}
	if battle, lookupErr := server.competitiveRewardBattle(session); lookupErr == nil {
		battle.RecordCommittedExperience(session.Profile.PlayerID, progression.AppliedPoints)
	}
	server.logCompetitiveReceipt(session, session.Profile.GameInfo, updated.GameInfo, progression.AppliedPoints)
	previousMoney := session.Profile.GameInfo.Money
	session.replaceProfile(updated)
	server.writeSettlementMoneyNotification(session, previousMoney, updated.GameInfo.Money, session.RoomID, session.CurrentGameID, "competitive")
	server.writeCompetitiveMoneyRewardAnnouncement(session, moneyReceipt, session.RoomID, session.CurrentGameID)
	if !pointsReplayed {
		server.writeCompetitivePointsAnnouncement(session, progression.AppliedPoints, updated.GameInfo.Point, dailyPointsCapped, session.RoomID, session.CurrentGameID)
	}
	server.logCompetitiveSettlementReceipt(connectionID, session.UIN, session.CurrentGameID, competitiveSettlementReceipt{
		Result: settlement.Result, PointOutcomeBase: settlement.OutcomeBasePoints,
		PointBase: pointEffects.BasePoints, PointBaseAllowed: pointEffects.BaseAllowance,
		EquipmentPercent: pointEffects.EquipmentPercent, PetPercent: pointEffects.PetPercent,
		PetDoubleChance: pointEffects.PetDoubleChance, PetDoubleApplied: pointEffects.PetDoubleApplied,
		WinMultiplier: pointEffects.WinMultiplier, PointsFinal: pointEffects.FinalPoints,
		AppliedPoints: progression.AppliedPoints, TotalPoints: updated.GameInfo.Point,
		Degree: updated.GameInfo.Degree, MoneyBase: moneyEffects.BaseValue,
		MoneyPercent: moneyEffects.Percent, MoneyDoubleChance: moneyEffects.DoubleChance,
		MoneyDoubleApplied: moneyEffects.DoubleApplied, MoneyFinal: settlement.MoneyReward,
		MoneyBalance: updated.GameInfo.Money, Patterns: updated.PatternPoints,
		NativeBase: settlement.Points, SceneExperience: settlement.SceneExperience,
		ScenePoints: pointEffects.ScenePoints, PointCap: settlement.PointCap,
		ExperienceMultiplier: server.currentExperienceMultiplier(),
	})
	return nil
}

func (server *Server) commitAdventureSettlement(session *connectionSession, settlement adventureSettlementCommit, connectionID string) error {
	if session == nil {
		return fmt.Errorf("adventure settlement has no session")
	}
	gate, gateErr := server.beginRoomSettlementRead(session.CurrentGameID, session.departureRewardContext)
	if gateErr != nil {
		server.log(logEvent{Level: "warn", Event: "adventure_settlement_rewards_denied", ConnectionID: connectionID, AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(session.RoomID), GameID: session.CurrentGameID, ErrorContext: gateErr.Error()})
		return gateErr
	}
	defer releaseRoomSettlementRead(gate)
	if session.UIN == 0 && server.playerStore != nil {
		return fmt.Errorf("cannot persist adventure settlement without a session UIN")
	}
	settlement.CodexAt = petCodexSettlementTime(settlement.CodexAt)
	baseAdventurePoints := settlement.AdventurePoints
	settlement.AwardMultiplier = server.adventureCourageAwardMultiplier(session)
	reward, rewardErr := server.adventureRewardForSession(session, settlement, !settlement.Deferred)
	if rewardErr != nil {
		return rewardErr
	}
	settlement.Reward = reward
	itemIDs, petID, petTypeID, err := server.carriedPetEffectItemIDs(session)
	if err != nil {
		return err
	}
	intimacy, intimacyErr := server.settlementPetIntimacy(session)
	if intimacyErr != nil {
		return intimacyErr
	}

	// The pet courage bonus is already projected into the settlement table's
	// fourth score slot by applyAdventurePetCourageBonus; applying it here
	// again would double-count it. Only material quantities are enriched here.
	courageEffects := petRewardEffects{BaseValue: settlement.AdventurePoints, FinalValue: settlement.AdventurePoints}
	materialBonusItems := 0
	codexMaterials := make(map[uint32]uint32)
	petMaterialEffects := make(map[uint32]persistence.PetRewardBonus)
	if len(settlement.CollectedItems) != 0 {
		collected := make(map[uint32]uint32, len(settlement.CollectedItems))
		for itemID, quantity := range settlement.CollectedItems {
			finalQuantity := quantity
			if itemID <= math.MaxUint16 && server.itemKindsByID[uint16(itemID)] == "material" {
				materialEffects := server.applyPetRewardEffectsForType(session, itemIDs, petID, petTypeID, "材料", quantity, itemID)
				// Raw quantities and both flat rates meet at the durable ledger.
				if server.playerStore == nil {
					finalQuantity = materialEffects.FinalValue
				}
				codexMaterials[itemID] = quantity
				petMaterialEffects[itemID] = persistence.PetRewardBonus{BasisPoints: int64(materialEffects.Percent) * 100, DoubleApplied: materialEffects.DoubleApplied, Prohibited: materialEffects.Percent <= -100}
				if finalQuantity != quantity {
					materialBonusItems++
				}
			}
			collected[itemID] = finalQuantity
		}
		settlement.CollectedItems = collected
	}
	updated, err := projectAdventureSettlement(server.equipmentCatalog, session.Profile, settlement)
	if err != nil {
		return err
	}
	previousRank := game.AdventureRankForPoints(session.Profile.GameInfo.ExtPoint)
	currentRank := game.AdventureRankForPoints(updated.GameInfo.ExtPoint)
	var appliedPoints uint32
	if updated.GameInfo.ExtPoint >= session.Profile.GameInfo.ExtPoint {
		appliedPoints = uint32(updated.GameInfo.ExtPoint - session.Profile.GameInfo.ExtPoint)
	}
	if server.playerStore != nil {
		players, serviceErr := server.players()
		if serviceErr != nil {
			return serviceErr
		}
		var contributions map[uint32]adventurereward.ContributionSnapshot
		if reward != nil && reward.Final {
			contributions = server.adventureContributionsByUIN(reward.GameID)
		}
		results, applyErr := players.ApplyAdventureSettlements(context.Background(), []application.AdventureSettlementRequest{{UIN: session.UIN, Settlement: application.AdventureSettlement{
			Reward:   settlement.Reward,
			PetRound: server.observablePetRound(session, application.PetRoundSettlement{GameID: session.CurrentGameID, RewardEventID: settlementStageGameID(session), CodexMaterials: codexMaterials, MaterialEffects: petMaterialEffects, IntimacyEffect: intimacy, CodexAt: settlement.CodexAt}),
			Result:   settlement.Result, AdventurePoints: settlement.AdventurePoints, CollectedItems: settlement.CollectedItems,
			Contributions: contributions,
		}}})
		if applyErr != nil {
			return applyErr
		}
		result := results[session.UIN]
		updated, appliedPoints, settlement.Reward = result.Profile, result.Progression.AppliedPoints, result.AdventureReward
		server.syncAdventureRewardResults(results, map[uint32]bool{session.UIN: true})
	}
	session.replaceProfile(updated)
	currentRank = game.AdventureRankForPoints(updated.GameInfo.ExtPoint)
	server.writeAdventureRewardNotifications(session, settlement.Reward, session.RoomID, session.CurrentGameID)
	server.log(logEvent{
		Level: "info", Event: "adventure_profile_reward_committed", ConnectionID: connectionID,
		AccountID: fmt.Sprint(session.UIN),
		Result: fmt.Sprintf(
			"outcome_%d_courage_outcome_multiplier_percent_%d_adventure_points_pre_effect_%d_applied_%d_extended_points_%d_level_%d_to_%d_leveled_up_%t",
			settlement.Result,
			settlement.OutcomeMultiplierPercent,
			baseAdventurePoints,
			appliedPoints,
			updated.GameInfo.ExtPoint,
			previousRank.Level,
			currentRank.Level,
			currentRank.Level > previousRank.Level,
		),
	})
	if courageEffects.Percent != 0 || courageEffects.DoubleChance != 0 || materialBonusItems != 0 {
		server.log(logEvent{
			Level: "info", Event: "adventure_pet_reward_effects", ConnectionID: connectionID,
			AccountID: fmt.Sprint(session.UIN),
			Result:    fmt.Sprintf("courage_base_%d_percent_%d_double_chance_%d_double_applied_%t_final_%d_material_items_modified_%d", baseAdventurePoints, courageEffects.Percent, courageEffects.DoubleChance, courageEffects.DoubleApplied, settlement.AdventurePoints, materialBonusItems),
		})
	}
	return nil
}

func projectAdventureSettlement(catalog *equipment.Catalog, profile game.PlayerProfile, settlement adventureSettlementCommit) (game.PlayerProfile, error) {
	updated, _, err := application.ProjectAdventureSettlement(catalog, profile, application.AdventureSettlement{
		AwardMultiplier: settlement.AwardMultiplier,
		Result:          settlement.Result, AdventurePoints: settlement.AdventurePoints, CollectedItems: settlement.CollectedItems,
	})
	return updated, err
}

func saturatingAddUint32(value, increment uint32) uint32 {
	return saturatingAddUint32Limit(value, increment, math.MaxUint32)
}

func saturatingAddUint32Limit(value, increment, maximum uint32) uint32 {
	if value >= maximum || increment > maximum-value {
		return maximum
	}
	return value + increment
}

func (server *Server) publishCompetitiveSettlementRefreshes(prepared []preparedCompetitiveRoomSettlement, roomID uint16, gameID uint32) {
	if len(prepared) > 0 {
		proof, targets := competitiveCoinProof(prepared)
		server.publishRoomCoins(roomID, gameID, prepared[0].coinRoster, proof, targets)
	}
	server.writeCompetitiveRoomMoneyNotifications(prepared, roomID, gameID)
	for _, item := range prepared {
		if !item.pointsReplayed {
			server.writeCompetitivePointsAnnouncement(item.session, item.progression.AppliedPoints, item.profile.GameInfo.Point, item.dailyPointsCapped || item.pointEffects.DailyPointsCapped, roomID, gameID)
		}
		template := item.session.packetTemplate()
		if !server.enqueueCompetitiveSettlementInventoryRefresh(
			item.session.connection, item.session, item.session.connectionID,
			item.session.localAddress, item.session.remoteAddress, template, &item.settlement,
		) {
			server.log(logEvent{Level: "warn", Event: "competitive_settlement_inventory_refresh_failed", ConnectionID: item.session.connectionID, RoomID: fmt.Sprint(roomID), Result: fmt.Sprintf("game_%d_player_%d", gameID, item.playerID)})
		}
	}
}
