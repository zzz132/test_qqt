package probe

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"math/big"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/game/petplan"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func validateCompetitiveParticipantTeams(selectedMap mapdata.CompetitiveMap, participants []match.CompetitiveParticipant) error {
	return selectedMap.ValidateParticipantTeams(competitiveParticipantTeamIDs(participants))
}

func competitiveParticipantTeamIDs(participants []match.CompetitiveParticipant) []byte {
	teams := make([]byte, len(participants))
	for index, participant := range participants {
		teams[index] = participant.TeamID
	}
	return teams
}

func validateCompetitiveRoomParticipantTeams(selectedMap mapdata.CompetitiveMap, participants []match.CompetitiveParticipant, snapshot roomstate.Snapshot, bossActive bool) error {
	// A qualified Boss uses a cooperative single camp. The lobby loot field
	// separately requires every player to have their own team. Neither uses
	// the ordinary PvP treasure map's room-rule gate.
	if bossActive || snapshot.Settings.GameType == roomstate.GameTypeCompetitiveLoot {
		return validateCompetitiveParticipantTeams(selectedMap, participants)
	}
	return selectedMap.ValidateRoomParticipantTeams(competitiveParticipantTeamIDs(participants), snapshot.Properties.UsesFreeRule())
}

func (server *Server) newCompetitiveGameData(session *connectionSession, selectedMap mapdata.CompetitiveMap, field roomstate.CompetitiveFieldType, arbitratorID uint16, participants []match.CompetitiveParticipant, bossEnabled bool) (game.GameBeginData, error) {
	// Validate the final wire roster, regardless of free/standard room rules,
	// before seeds, items or a GAME_BEGIN can be produced.
	if err := validateCompetitiveParticipantTeams(selectedMap, participants); err != nil {
		return game.GameBeginData{}, err
	}
	ruleSpec, ok := mapdata.LookupCompetitiveRuleByNativeID(selectedMap.NativeRule)
	if !ok || ruleSpec.RoundDurationMS == 0 {
		return game.GameBeginData{}, fmt.Errorf("competitive map %d has no native round duration for rule %d", selectedMap.ID, selectedMap.NativeRule)
	}
	var entropy [8]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return game.GameBeginData{}, fmt.Errorf("generate competitive seeds: %w", err)
	}
	spawnSeed := binary.BigEndian.Uint32(entropy[0:4])
	itemSeed := binary.BigEndian.Uint32(entropy[4:8])
	if spawnSeed == 0 {
		spawnSeed = 1
	}
	if itemSeed == 0 {
		itemSeed = 1
	}
	players := make([]game.PlayerGameInfo, 0, len(participants))
	for _, participant := range participants {
		var preparedItems []game.GameItemType
		if field == roomstate.CompetitiveFieldItem && participant.Source == match.CompetitiveParticipantHuman {
			profile, err := server.adventureParticipantProfile(session, participant.PlayerID)
			if err != nil {
				return game.GameBeginData{}, err
			}
			preparedItems, err = server.preparedMatchItems(profile, participant.RoleID, itemeffect.ScopeCompetitiveItem)
			if err != nil {
				return game.GameBeginData{}, err
			}
		}
		players = append(players, game.PlayerGameInfo{
			PlayerID: participant.PlayerID, RoleID: participant.RoleID, TeamID: participant.TeamID,
			DelayTime: participant.DelayTime, ExtPoint: participant.Point, NewItems: preparedItems,
		})
	}
	teamSizes := make(map[byte]int)
	largestTeam := 0
	for _, participant := range participants {
		teamSizes[participant.TeamID]++
		if teamSizes[participant.TeamID] > largestTeam {
			largestTeam = teamSizes[participant.TeamID]
		}
	}
	birdPolicy := selectedMap.OrdinaryBirdTransformationMask(bossEnabled)
	roll, err := selectedMap.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{
		ItemSeed: itemSeed, ParticipantCount: len(participants), LargestTeamSize: largestTeam, BossActive: bossEnabled,
		BrawlWithoutTransformations: birdPolicy == itemdelivery.BrawlSupplyFlag,
	})
	if err != nil {
		return game.GameBeginData{}, err
	}
	wallItems := mergeCompetitiveSceneItems(roll.FinalItems)
	gameTime := uint32(game.DefaultCompetitiveGameTimeMS)
	if selectedMap.RoundDurationMS(bossEnabled) == mapdata.FootballBossRoundDurationMS {
		gameTime = mapdata.FootballBossRoundDurationMS
	}
	data, err := game.NewGameBeginData(game.GameBeginOptions{
		GameID: session.CurrentGameID, MapID: selectedMap.ID,
		SpawnSeed: spawnSeed, ItemSeed: itemSeed, ArbitratorPlayerID: arbitratorID,
		ContinueID: game.NoRemoteContinueFileID, MapHash: selectedMap.MapHash,
		GameTime: gameTime, Players: players,
		// NewItems combines the selected map's ordinary pool with its native
		// rule-owned objective pool. The client combines quantities with
		// ItemSeed and embedded wall positions, so the server still does not
		// invent coordinates.
		Items:    mergeCompetitiveSceneItems(roll.PendingItems),
		NewItems: wallItems,
	})
	data.ServerBossTransformations = bossEnabled
	data.ServerBirdTransformMask = birdPolicy
	return data, err
}

func mergeCompetitiveSceneItems(groups ...[]mapdata.CompetitiveWallItem) []game.GameItemType {
	quantities := make(map[uint32]int)
	order := make([]uint32, 0)
	for _, group := range groups {
		for _, item := range group {
			if item.SceneID == 0 || item.Quantity <= 0 {
				continue
			}
			if _, exists := quantities[item.SceneID]; !exists {
				order = append(order, item.SceneID)
			}
			quantities[item.SceneID] += int(item.Quantity)
		}
	}
	items := make([]game.GameItemType, 0, len(order))
	for _, sceneID := range order {
		quantity := quantities[sceneID]
		if quantity <= 0 || quantity > int(^uint16(0)>>1) {
			continue
		}
		items = append(items, game.GameItemType{ItemID: sceneID, Quantity: int16(quantity)})
	}
	return items
}

// Extract only proven native money rewards, after the ordinary seed-dependent
// rolls have completed. Retain the order and complete values of every other
// item. Items (workbook/box pending pool) and NewItems (wall/objective pool)
// are distinct GAME_BEGIN sources; neither is a second copy of the other.
func competitiveDirectCoinPools(begin *game.GameBeginData, bosses *game.CreateNPCBoss, nativeRule uint32) (uint32, map[uint16]uint32, error) {
	if begin == nil || bosses == nil {
		return 0, nil, fmt.Errorf("competitive direct coin sources unavailable")
	}
	coinValue := func(id uint32) uint32 {
		reward, ok := sceneelement.NativeReward(sceneelement.ID(id))
		if !ok || reward.Kind != sceneelement.RewardMatchSugar {
			return 0
		}
		return reward.Value
	}
	add := func(total *uint64, value uint32, count uint32) error {
		*total += uint64(value) * uint64(count)
		if *total > math.MaxUint32 {
			return fmt.Errorf("competitive direct coin pool exceeds uint32")
		}
		return nil
	}
	var team uint64
	filterScene := func(items []game.GameItemType) ([]game.GameItemType, error) {
		if items == nil {
			return nil, nil
		}
		kept := make([]game.GameItemType, 0, len(items))
		for _, item := range items {
			value := coinValue(item.ItemID)
			if value == 0 {
				kept = append(kept, item)
				continue
			}
			if item.Quantity <= 0 {
				return nil, fmt.Errorf("competitive coin %d has invalid quantity %d", item.ItemID, item.Quantity)
			}
			if err := add(&team, value, uint32(item.Quantity)); err != nil {
				return nil, err
			}
		}
		return kept, nil
	}
	items, err := filterScene(begin.Items)
	if err != nil {
		return 0, nil, err
	}
	newItems, err := filterScene(begin.NewItems)
	if err != nil {
		return 0, nil, err
	}
	pools := make(map[uint16]uint32, len(bosses.Bosses))
	filteredBosses := append([]game.CompetitiveBossInfo(nil), bosses.Bosses...)
	for index, boss := range bosses.Bosses {
		if boss.BossID == 0 {
			return 0, nil, fmt.Errorf("competitive coin pool has zero Boss ID")
		}
		if _, duplicate := pools[boss.BossID]; duplicate {
			return 0, nil, fmt.Errorf("competitive coin pool repeats Boss %d", boss.BossID)
		}
		var total uint64
		marker := boss
		marker.NormalItems = append([]game.BossItemInfo(nil), boss.NormalItems...)
		for i := range marker.NormalItems {
			if marker.NormalItems[i].ItemID == uint32(sceneelement.SugarCoin100) {
				marker.NormalItems[i].ItemCount = 0
			}
		}
		keepMarker := (nativeRule == 1 || nativeRule == 2) && marker.HasZeroCoinMarker()
		filterBoss := func(items []game.BossItemInfo, preserveMarker bool) ([]game.BossItemInfo, error) {
			if items == nil {
				return nil, nil
			}
			kept := make([]game.BossItemInfo, 0, len(items))
			for _, item := range items {
				if value := coinValue(item.ItemID); value != 0 {
					if err := add(&total, value, uint32(item.ItemCount)); err != nil {
						return nil, err
					}
					if preserveMarker && item.ItemID == uint32(sceneelement.SugarCoin100) {
						item.ItemCount = 0
						kept = append(kept, item)
					}
				} else {
					kept = append(kept, item)
				}
			}
			return kept, nil
		}
		filteredBosses[index].NormalItems, err = filterBoss(boss.NormalItems, keepMarker)
		if err != nil {
			return 0, nil, err
		}
		filteredBosses[index].OutfitItems, err = filterBoss(boss.OutfitItems, false)
		if err != nil {
			return 0, nil, err
		}
		pools[boss.BossID] = uint32(total)
	}
	begin.Items, begin.NewItems = items, newItems
	bosses.Bosses = filteredBosses
	return uint32(team), pools, nil
}

type competitiveMatchActivation struct {
	MapID       uint32
	Candidate   mapdata.CompetitiveBossCandidate
	Active      bool
	SummonItems map[uint32][]mapdata.CompetitiveBossItemRequirement
	// Capture the admission policy with the plan, including a midnight crossing.
	// Only the Golden City weekend waiver fills this; 0 means normal debits.
	WaivedTicket uint16
}

const competitiveBossMaxParticipants = 5

type competitiveBossParticipantCountError struct {
	Count int
}

func (err *competitiveBossParticipantCountError) Error() string {
	return fmt.Sprintf("competitive Boss supports at most %d participants; got %d", competitiveBossMaxParticipants, err.Count)
}

func validateCompetitiveBossParticipantCount(count int) error {
	if count > competitiveBossMaxParticipants {
		return &competitiveBossParticipantCountError{Count: count}
	}
	return nil
}

type satisfiedCompetitiveBossCandidate struct {
	Candidate mapdata.CompetitiveBossCandidate
	Plan      map[uint16][]mapdata.CompetitiveBossItemRequirement
}

func inventoryQuantity(inventory []game.ItemInfo, itemID uint16) uint32 {
	for _, item := range inventory {
		if item.ItemID == itemID {
			return item.NumOfItem
		}
	}
	return 0
}

func competitiveBossCandidateSatisfied(candidate mapdata.CompetitiveBossCandidate, participants []match.CompetitiveParticipant, inventories map[uint16][]game.ItemInfo, hostPlayerID uint16) (bool, error) {
	_, satisfied, err := competitiveBossCandidateConsumptionPlan(candidate, participants, inventories, hostPlayerID)
	return satisfied, err
}

// competitiveBossCandidateConsumptionPlan chooses the first complete option
// for every active participant, then excludes ownership-only requirements.
// The returned plan is still read-only; one later SQLite transaction owns
// the actual all-player debit.
func competitiveBossCandidateConsumptionPlan(candidate mapdata.CompetitiveBossCandidate, participants []match.CompetitiveParticipant, inventories map[uint16][]game.ItemInfo, hostPlayerID uint16) (map[uint16][]mapdata.CompetitiveBossItemRequirement, bool, error) {
	return competitiveBossCandidateConsumptionPlanWithFreeTickets(candidate, participants, inventories, hostPlayerID, 0)
}

func competitiveBossCandidateConsumptionPlanWithFreeTickets(candidate mapdata.CompetitiveBossCandidate, participants []match.CompetitiveParticipant, inventories map[uint16][]game.ItemInfo, hostPlayerID uint16, waivedTicket uint16) (map[uint16][]mapdata.CompetitiveBossItemRequirement, bool, error) {
	switch candidate.Activation {
	case mapdata.CompetitiveBossActivationUnconditional:
		return map[uint16][]mapdata.CompetitiveBossItemRequirement{}, true, nil
	case mapdata.CompetitiveBossActivationHostOnly, mapdata.CompetitiveBossActivationAllPlayersOwn:
		// Legacy host_only candidates obey the same per-player qualification
		// and debit policy. A host's item must never cover another participant.
		if len(candidate.ItemOptions) == 0 {
			return nil, false, fmt.Errorf("Boss candidate %q requires all players to own an empty item option set", candidate.ID)
		}
		plan := make(map[uint16][]mapdata.CompetitiveBossItemRequirement, len(participants))
		for _, participant := range participants {
			inventory, ok := inventories[participant.PlayerID]
			if !ok {
				return nil, false, nil
			}
			selected, err := selectCompetitiveBossItemOptionWithFreeTickets(candidate, inventory, waivedTicket)
			if err != nil {
				return nil, false, err
			}
			if len(selected) == 0 {
				return nil, false, nil
			}
			for _, requirement := range selected {
				if !requirement.OwnershipOnly && !waivedEntryTicket(requirement, waivedTicket) {
					plan[participant.PlayerID] = append(plan[participant.PlayerID], requirement)
				}
			}
		}
		return plan, true, nil
	default:
		return nil, false, fmt.Errorf("Boss candidate %q has unsupported activation %q", candidate.ID, candidate.Activation)
	}
}

// selectCompetitiveBossItemOption picks the first item option fully covered by
// one player's inventory. An empty result means no option qualified.
func selectCompetitiveBossItemOption(candidate mapdata.CompetitiveBossCandidate, inventory []game.ItemInfo) ([]mapdata.CompetitiveBossItemRequirement, error) {
	return selectCompetitiveBossItemOptionWithFreeTickets(candidate, inventory, 0)
}

func selectCompetitiveBossItemOptionWithFreeTickets(candidate mapdata.CompetitiveBossCandidate, inventory []game.ItemInfo, waivedTicket uint16) ([]mapdata.CompetitiveBossItemRequirement, error) {
	for optionIndex, option := range candidate.ItemOptions {
		if len(option.Requirements) == 0 {
			return nil, fmt.Errorf("Boss candidate %q item option %d is empty", candidate.ID, optionIndex)
		}
		optionSatisfied := true
		for _, requirement := range option.Requirements {
			if requirement.ItemID == 0 || requirement.Count == 0 {
				return nil, fmt.Errorf("Boss candidate %q has an invalid item requirement %+v", candidate.ID, requirement)
			}
			if !waivedEntryTicket(requirement, waivedTicket) && inventoryQuantity(inventory, requirement.ItemID) < requirement.Count {
				optionSatisfied = false
				break
			}
		}
		if optionSatisfied {
			return append([]mapdata.CompetitiveBossItemRequirement(nil), option.Requirements...), nil
		}
	}
	return nil, nil
}

// chooseCompetitiveBossCandidate selects one uniformly from the pool whose
// conditions every active participant satisfies. A map may advertise several
// alternatives, but CompetitiveMaximumActiveBosses still limits the resulting
// round to the one selected entity.
func chooseCompetitiveBossCandidate(pool []satisfiedCompetitiveBossCandidate, random io.Reader) (satisfiedCompetitiveBossCandidate, error) {
	if len(pool) == 0 {
		return satisfiedCompetitiveBossCandidate{}, fmt.Errorf("cannot choose a competitive Boss from an empty pool")
	}
	if len(pool) == 1 {
		return pool[0], nil
	}
	if random == nil {
		return satisfiedCompetitiveBossCandidate{}, fmt.Errorf("competitive Boss selection requires randomness")
	}
	index, err := rand.Int(random, big.NewInt(int64(len(pool))))
	if err != nil {
		return satisfiedCompetitiveBossCandidate{}, fmt.Errorf("select one of %d competitive Boss candidates: %w", len(pool), err)
	}
	return pool[index.Int64()], nil
}

func satisfiedCompetitiveBossCandidates(mapID uint32, candidates []mapdata.CompetitiveBossCandidate, participants []match.CompetitiveParticipant, inventories map[uint16][]game.ItemInfo, hostPlayerID uint16) ([]satisfiedCompetitiveBossCandidate, error) {
	return satisfiedCompetitiveBossCandidatesWithFreeTickets(mapID, candidates, participants, inventories, hostPlayerID, 0)
}

func satisfiedCompetitiveBossCandidatesWithFreeTickets(mapID uint32, candidates []mapdata.CompetitiveBossCandidate, participants []match.CompetitiveParticipant, inventories map[uint16][]game.ItemInfo, hostPlayerID uint16, waivedTicket uint16) ([]satisfiedCompetitiveBossCandidate, error) {
	pool := make([]satisfiedCompetitiveBossCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		plan, satisfied, err := competitiveBossCandidateConsumptionPlanWithFreeTickets(candidate, participants, inventories, hostPlayerID, waivedTicket)
		if err != nil {
			return nil, fmt.Errorf("competitive map %d: %w", mapID, err)
		}
		if satisfied {
			pool = append(pool, satisfiedCompetitiveBossCandidate{Candidate: candidate, Plan: plan})
		}
	}
	return pool, nil
}

// resolveCompetitiveMatchActivation deliberately runs after map selection and
// participant capture. Mixed camps retain the ordinary round; a same-camp Boss
// room reports missing materials instead of falling back to ordinary play.
// When several candidates qualify, exactly one is selected uniformly.
func (server *Server) resolveCompetitiveMatchActivation(session *connectionSession, selectedMap mapdata.CompetitiveMap, participants []match.CompetitiveParticipant) (competitiveMatchActivation, error) {
	if len(selectedMap.BossCandidates) == 0 {
		return competitiveMatchActivation{}, nil
	}
	// Boss rounds trigger only when the whole room shares one camp. Mixed
	// colours keep the ordinary native round; the unified-team projection at
	// GAME_BEGIN then guarantees the boss rule can actually start.
	for _, participant := range participants {
		if participant.TeamID != participants[0].TeamID {
			return competitiveMatchActivation{}, nil
		}
	}
	inventories := make(map[uint16][]game.ItemInfo, len(participants))
	profiles := make(map[uint16]game.PlayerProfile, len(participants))
	playerUINs := make(map[uint16]uint32, len(participants))
	inventories[session.Profile.PlayerID] = append([]game.ItemInfo(nil), session.Profile.Inventory...)
	profiles[session.Profile.PlayerID] = session.Profile
	playerUINs[session.Profile.PlayerID] = sessionWorldUIN(session)
	server.liveMu.RLock()
	peers := make([]*connectionSession, 0, len(participants)-1)
	for _, live := range server.liveSessions {
		if live != nil && live != session && live.liveRoomID.Load() == uint32(session.RoomID) && live.liveUIN.Load() != 0 {
			peers = append(peers, live)
		}
	}
	server.liveMu.RUnlock()
	for _, peer := range peers {
		playerID := peer.routingPlayerID()
		if peer.auxiliary || peer.liveRoomID.Load() != uint32(session.RoomID) || peer.liveUIN.Load() == 0 || playerID == session.Profile.PlayerID {
			continue
		}
		if peer.mu.TryLock() {
			inventories[playerID] = append([]game.ItemInfo(nil), peer.Profile.Inventory...)
			profiles[playerID] = peer.Profile
			playerUINs[playerID] = peer.liveUIN.Load()
			peer.mu.Unlock()
			continue
		}
		if server.playerStore != nil {
			profile, loadErr := server.playerStore.Load(context.Background(), peer.liveUIN.Load())
			if loadErr != nil {
				return competitiveMatchActivation{}, fmt.Errorf("load competitive Boss inventory for player %d: %w", playerID, loadErr)
			}
			inventories[playerID] = append([]game.ItemInfo(nil), profile.Inventory...)
			profiles[playerID] = profile
			playerUINs[playerID] = peer.liveUIN.Load()
			continue
		}
		return competitiveMatchActivation{}, fmt.Errorf("competitive Boss inventory for player %d is busy and no durable store is available", playerID)
	}
	waivedTicket := server.weekendFreeTicket(selectedMap.ID)
	pool, err := satisfiedCompetitiveBossCandidatesWithFreeTickets(selectedMap.ID, selectedMap.BossCandidates, participants, inventories, session.Profile.PlayerID, waivedTicket)
	if err != nil {
		return competitiveMatchActivation{}, err
	}
	if len(pool) == 0 {
		return competitiveMatchActivation{}, server.missingCompetitiveBossItemsOnMap(selectedMap.ID, selectedMap.BossCandidates, participants, inventories, profiles, session.Profile.PlayerID)
	}
	// Count the authoritative match roster, not room capacity, connections or
	// spectators. Apply the cap only after a Boss qualifies so ordinary rounds
	// retain their existing rules. Both admission and preparation use this gate,
	// before any game ID, battle state or summon-item debit is created.
	if err := validateCompetitiveBossParticipantCount(len(participants)); err != nil {
		return competitiveMatchActivation{}, err
	}
	activated, err := chooseCompetitiveBossCandidate(pool, rand.Reader)
	if err != nil {
		return competitiveMatchActivation{}, fmt.Errorf("competitive map %d: %w", selectedMap.ID, err)
	}
	summonItems := make(map[uint32][]mapdata.CompetitiveBossItemRequirement, len(activated.Plan))
	for playerID, requirements := range activated.Plan {
		uin := playerUINs[playerID]
		if uin == 0 {
			return competitiveMatchActivation{}, fmt.Errorf("competitive Boss %q player %d has no live UIN", activated.Candidate.ID, playerID)
		}
		summonItems[uin] = append([]mapdata.CompetitiveBossItemRequirement(nil), requirements...)
	}
	return competitiveMatchActivation{MapID: selectedMap.ID, Candidate: activated.Candidate, Active: true, SummonItems: summonItems, WaivedTicket: waivedTicket}, nil
}

func (server *Server) consumeCompetitiveBossSummonItems(session *connectionSession, activation competitiveMatchActivation) (map[uint32]game.PlayerProfile, error) {
	if !activation.Active || len(activation.SummonItems) == 0 {
		return map[uint32]game.PlayerProfile{}, nil
	}
	requests := make([]persistence.InventoryConsumption, 0)
	for uin, requirements := range activation.SummonItems {
		for _, requirement := range requirements {
			if requirement.OwnershipOnly || waivedEntryTicket(requirement, activation.WaivedTicket) {
				continue
			}
			requests = append(requests, persistence.InventoryConsumption{
				UIN: uin, ItemID: requirement.ItemID, Quantity: requirement.Count,
			})
		}
	}
	if len(requests) == 0 {
		return map[uint32]game.PlayerProfile{}, nil
	}
	players, err := server.players()
	if err != nil {
		return nil, err
	}
	profiles, err := players.ConsumeInventoryItems(context.Background(), requests)
	if err != nil {
		return nil, fmt.Errorf("consume competitive Boss %q summon items: %w", activation.Candidate.ID, err)
	}
	for uin, profile := range profiles {
		if uin == sessionWorldUIN(session) {
			session.replaceProfile(profile)
		}
		server.syncPrimarySessionProfile(session, uin, profile)
	}
	return profiles, nil
}

func projectCompetitiveParticipants(overlay mapdata.CompetitiveMatchOverlay, participants []match.CompetitiveParticipant) ([]match.CompetitiveParticipant, match.CompetitiveTeamTopology, error) {
	projected := append([]match.CompetitiveParticipant(nil), participants...)
	if overlay.Kind == mapdata.CompetitiveOverlayNone || overlay.TeamProjection == mapdata.CompetitiveTeamsPreserved {
		return projected, match.CompetitiveTeamsOpposed, nil
	}
	if overlay.TeamProjection != mapdata.CompetitiveTeamsUnified || overlay.UnifiedTeamID == 0 {
		return nil, 0, fmt.Errorf("competitive activation has invalid team projection %q/%d", overlay.TeamProjection, overlay.UnifiedTeamID)
	}
	for index := range projected {
		projected[index].TeamID = overlay.UnifiedTeamID
	}
	return projected, match.CompetitiveTeamsCooperative, nil
}

const (
	competitiveBossNeutralTeamID = byte(7)
	competitiveBossFirstID       = uint16(30_001)
)

type competitiveBossRewardInventory struct {
	NormalItems []game.BossItemInfo
	OutfitItems []game.BossItemInfo
}

func (server *Server) competitiveBossRewardItems(mapID uint32, candidateID string, itemSeed uint32, playerCount int) (competitiveBossRewardInventory, error) {
	if candidateID == "jie_prince" || candidateID == match.GoldenPrinceID {
		// Keep the released-client special encounter inventory unchanged.
		// Private egg shells and the new card are not supported by that client.
		return competitiveBossRewardInventory{}, nil
	}
	configured := server.config.CompetitiveBossRewards[candidateID]
	if _, err := buildCompetitiveBossRewardItems(candidateID, configured); err != nil {
		return competitiveBossRewardInventory{}, err
	}
	if playerCount < 1 {
		playerCount = 1
	}
	// Water 11 has one Boss-wide drop pool, including configured quantities
	// and chance attempts. Keep the actual roster/count validation upstream;
	// map 124 shares this Boss but retains its existing party-size rewards.
	if mapID == 11 {
		playerCount = 1
	}
	inventory := competitiveBossRewardInventory{
		NormalItems: make([]game.BossItemInfo, 0, len(configured)),
		OutfitItems: make([]game.BossItemInfo, 0, len(configured)),
	}
	candidate, found := mapdata.LookupCompetitiveBossCandidate(candidateID)
	largeBoss := found && candidate.Entity.HP > 5
	hitExperienceID := uint32(sceneelement.Experience20)
	for index, item := range configured {
		permanent := sceneelement.IsPermanentInventoryPickup(item.ItemID)
		if !permanent {
			if reward, ok := sceneelement.NativeReward(sceneelement.ID(item.ItemID)); ok {
				// Keep the configured hit-stage experience pool. Filtering all
				// experience here made every non-lethal Boss hit drop no points.
				// Money and the other experience denominations are represented by
				// the canonical death-only pool below.
				if reward.Kind == sceneelement.RewardMatchSugar ||
					(reward.Kind == sceneelement.RewardCompetitiveExperience && (largeBoss || item.ItemID != hitExperienceID)) {
					continue
				}
			}
		}
		chance := item.ChancePercent
		if chance == 0 {
			chance = 100
		}
		if permanent && item.ItemID <= math.MaxUint16 && server.itemKindsByID[uint16(item.ItemID)] == "avatar-cosmetic" {
			chance = 20
		}
		successes := playerCount
		if permanent && chance < 100 {
			successes = 0
			// 每名在场玩家提供一次独立 20%（或配置值）掉落机会。
			// 这使多人只增加尝试次数，不会再同时放大概率和数量。
			for roll := 0; roll < playerCount; roll++ {
				if competitiveBossRewardRoll(itemSeed, candidateID, index, roll, item.ItemID) < uint32(chance) {
					successes++
				}
			}
		} else if !permanent && chance < 100 && competitiveBossRewardRoll(itemSeed, candidateID, index, 0, item.ItemID) >= uint32(chance) {
			continue
		}
		if successes == 0 {
			continue
		}
		scaled := uint64(item.ItemCount) * uint64(successes)
		if item.ItemID == hitExperienceID {
			// Hit drops are one Boss-wide pool, not one pool per player.
			scaled = uint64(item.ItemCount)
		}
		if scaled > uint64(^uint16(0)) {
			scaled = uint64(^uint16(0))
		}
		count := uint16(scaled)
		if count == 0 {
			count = item.ItemCount
		}
		if permanent {
			inventory.OutfitItems = append(inventory.OutfitItems, game.BossItemInfo{ItemID: item.ItemID, ItemCount: count, DropTime: item.DropTime})
		} else {
			inventory.NormalItems = append(inventory.NormalItems, game.BossItemInfo{ItemID: item.ItemID, ItemCount: count, DropTime: item.DropTime})
		}
	}
	count := uint16(6 * playerCount)
	coinCount := count
	// Only Water 11 halves its shared money pool. Other maps, including the
	// same sailor on map 124, retain their original per-player quantities.
	if mapID == 11 {
		coinCount /= 2
	}
	if largeBoss {
		// Nine independent hit trials share one Boss-wide point pool. The
		// separate death pool contributes two 100-point items per player.
		inventory.NormalItems = append(inventory.NormalItems,
			game.BossItemInfo{ItemID: uint32(sceneelement.Experience100), ItemCount: 9},
			game.BossItemInfo{ItemID: uint32(sceneelement.SugarCoin100), ItemCount: coinCount},
		)
		inventory.OutfitItems = append(inventory.OutfitItems,
			game.BossItemInfo{ItemID: uint32(sceneelement.Experience100), ItemCount: uint16(2 * playerCount)},
		)
	} else {
		inventory.OutfitItems = append(inventory.OutfitItems,
			game.BossItemInfo{ItemID: uint32(sceneelement.SugarCoin100), ItemCount: coinCount},
			game.BossItemInfo{ItemID: uint32(sceneelement.Experience50), ItemCount: count},
		)
	}
	if pet, dropped := competitiveBossPetCardReward(mapID, candidateID, itemSeed); dropped {
		inventory.OutfitItems = append(inventory.OutfitItems, game.BossItemInfo{ItemID: uint32(pet.CardItemID), ItemCount: 1})
	}
	if len(inventory.NormalItems) > game.CompetitiveBossMaxItems {
		return competitiveBossRewardInventory{}, fmt.Errorf("competitive Boss %q scene reward count %d exceeds %d", candidateID, len(inventory.NormalItems), game.CompetitiveBossMaxItems)
	}
	if len(inventory.OutfitItems) > game.CompetitiveBossMaxOutfits {
		return competitiveBossRewardInventory{}, fmt.Errorf("competitive Boss %q death reward count %d exceeds %d after pet-card roll", candidateID, len(inventory.OutfitItems), game.CompetitiveBossMaxOutfits)
	}
	return inventory, nil
}

// competitiveBossPetCardReward performs one Boss-wide roll. It is independent
// of player count and can produce at most one map pickup. The ranges are raw
// probabilities rather than normalized weights, so an unmatched roll means no
// pet card drops. Small-Boss B/C/D probabilities are exactly half the large
// Boss values requested by design.
func competitiveBossPetCardReward(mapID uint32, candidateID string, itemSeed uint32) (petplan.Pet, bool) {
	candidate, ok := mapdata.LookupCompetitiveBossCandidate(candidateID)
	if !ok {
		return petplan.Pet{}, false
	}
	roll := competitiveBossPetRoll(itemSeed, candidateID, "grade", 10_000)
	var rank petplan.Rank
	if candidate.Entity.HP > 5 {
		switch {
		case roll < 100:
			rank = petplan.RankS
		case roll < 600:
			rank = petplan.RankA
		case roll < 2_100:
			rank = petplan.RankB
		case roll < 4_100:
			rank = petplan.RankC
		case roll < 7_100:
			rank = petplan.RankD
		default:
			return petplan.Pet{}, false
		}
	} else {
		switch {
		case roll < 750:
			rank = petplan.RankB
		case roll < 1_750:
			rank = petplan.RankC
		case roll < 3_250:
			rank = petplan.RankD
		case mapID == 11 && candidateID == "sailor" && roll < 3_260:
			// Use ten formerly empty outcomes. The B/C/D results keep their
			// original seed ranges and the exclusive S card gets 10/10,000.
			return petplan.ByCardItem(28080)
		default:
			return petplan.Pet{}, false
		}
	}
	if rank == petplan.RankA && candidateID == match.GoldenPrinceID {
		return petplan.ByCardItem(petplan.LittleLoliCardItemID)
	}
	pool := petplan.BossPoolByRank(rank)
	if rank == petplan.RankS {
		pool = petplan.SRankForBoss(candidateID)
	}
	if len(pool) == 0 {
		return petplan.Pet{}, false
	}
	index := competitiveBossPetRoll(itemSeed, candidateID, "pet", uint32(len(pool)))
	return pool[index], true
}

func competitiveBossPetRoll(itemSeed uint32, candidateID, domain string, modulus uint32) uint32 {
	if modulus == 0 {
		return 0
	}
	hash := fnv.New32a()
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], itemSeed)
	_, _ = hash.Write(encoded[:])
	_, _ = hash.Write([]byte(candidateID))
	_, _ = hash.Write([]byte{0})
	_, _ = hash.Write([]byte(domain))
	return hash.Sum32() % modulus
}

func competitiveBossRewardRoll(itemSeed uint32, candidateID string, index, roll int, itemID uint32) uint32 {
	hash := fnv.New32a()
	var encoded [16]byte
	binary.BigEndian.PutUint32(encoded[0:4], itemSeed)
	binary.BigEndian.PutUint32(encoded[4:8], uint32(index))
	binary.BigEndian.PutUint32(encoded[8:12], uint32(roll))
	binary.BigEndian.PutUint32(encoded[12:16], itemID)
	_, _ = hash.Write(encoded[:])
	_, _ = hash.Write([]byte(candidateID))
	return hash.Sum32() % 100
}

func buildCompetitiveBossRewardItems(candidateID string, configured []CompetitiveBossRewardConfig) (competitiveBossRewardInventory, error) {
	inventory := competitiveBossRewardInventory{
		NormalItems: make([]game.BossItemInfo, 0, len(configured)),
		OutfitItems: make([]game.BossItemInfo, 0, len(configured)),
	}
	seen := make(map[uint32]struct{}, len(configured))
	for index, item := range configured {
		if item.ItemID == 0 || item.ItemCount == 0 {
			return competitiveBossRewardInventory{}, fmt.Errorf("competitive Boss %q reward[%d] has invalid item/count %d/%d", candidateID, index, item.ItemID, item.ItemCount)
		}
		if _, duplicate := seen[item.ItemID]; duplicate {
			return competitiveBossRewardInventory{}, fmt.Errorf("competitive Boss %q repeats reward scene ID %d", candidateID, item.ItemID)
		}
		if item.ChancePercent > 100 {
			return competitiveBossRewardInventory{}, fmt.Errorf("competitive Boss %q reward[%d] chance %d is outside 0..100", candidateID, index, item.ChancePercent)
		}
		_, nativeReward := sceneelement.NativeReward(sceneelement.ID(item.ItemID))
		permanent := sceneelement.IsPermanentInventoryPickup(item.ItemID)
		if !nativeReward && !permanent {
			return competitiveBossRewardInventory{}, fmt.Errorf("competitive Boss %q reward scene ID %d has no proven native reward or permanent-item constructor", candidateID, item.ItemID)
		}
		seen[item.ItemID] = struct{}{}
		wire := game.BossItemInfo{ItemID: item.ItemID, ItemCount: item.ItemCount, DropTime: item.DropTime}
		if permanent {
			inventory.OutfitItems = append(inventory.OutfitItems, wire)
		} else {
			inventory.NormalItems = append(inventory.NormalItems, wire)
		}
	}
	if len(inventory.NormalItems) > game.CompetitiveBossMaxItems {
		return competitiveBossRewardInventory{}, fmt.Errorf("competitive Boss %q normal reward count %d exceeds %d", candidateID, len(inventory.NormalItems), game.CompetitiveBossMaxItems)
	}
	if len(inventory.OutfitItems) > game.CompetitiveBossMaxOutfits {
		return competitiveBossRewardInventory{}, fmt.Errorf("competitive Boss %q death reward count %d exceeds %d", candidateID, len(inventory.OutfitItems), game.CompetitiveBossMaxOutfits)
	}
	return inventory, nil
}

func (server *Server) competitiveBossStartData(activation competitiveMatchActivation, itemSeed uint32, playerCount int) (game.CreateNPCBoss, bool, error) {
	if !activation.Active || activation.Candidate.Overlay.Kind == mapdata.CompetitiveOverlayNone {
		return game.CreateNPCBoss{}, false, nil
	}
	// Keep the wire-data boundary safe if a future start path supplies an
	// activation directly instead of using resolveCompetitiveMatchActivation.
	if err := validateCompetitiveBossParticipantCount(playerCount); err != nil {
		return game.CreateNPCBoss{}, false, err
	}
	candidate := activation.Candidate
	if candidate.Overlay.Kind != mapdata.CompetitiveOverlayBoss || candidate.Overlay.BossTemplate != mapdata.CompetitiveBossTemplateSharedNative {
		return game.CreateNPCBoss{}, false, fmt.Errorf("competitive Boss %q has unsupported overlay/template %q/%q", candidate.ID, candidate.Overlay.Kind, candidate.Overlay.BossTemplate)
	}
	if candidate.Entity.RoleID == 0 || candidate.Entity.RoleID > 0xff || candidate.Entity.HP == 0 {
		return game.CreateNPCBoss{}, false, fmt.Errorf("competitive Boss %q has invalid entity profile %+v", candidate.ID, candidate.Entity)
	}
	if err := candidate.Entity.ValidateSkillProgram(); err != nil {
		return game.CreateNPCBoss{}, false, fmt.Errorf("competitive Boss %q: %w", candidate.ID, err)
	}
	aiType, err := candidate.Entity.NativeAIType()
	if err != nil {
		return game.CreateNPCBoss{}, false, fmt.Errorf("competitive Boss %q: %w", candidate.ID, err)
	}
	rewards, err := server.competitiveBossRewardItems(activation.MapID, candidate.ID, itemSeed, playerCount)
	if err != nil {
		return game.CreateNPCBoss{}, false, err
	}
	// The shared native BOSS_INFO receiver can consume several slots, but every
	// currently identified named encounter uses at most one active Boss. Array
	// capacity is not evidence for a multi-Boss round.
	bosses := []game.CompetitiveBossInfo{{
		BossID: competitiveBossFirstID,
		RoleID: byte(candidate.Entity.RoleID), TeamID: competitiveBossNeutralTeamID, AIType: aiType,
		HP: candidate.Entity.HP, Rate: candidate.Entity.Rate, Bubble: candidate.Entity.Bubble, Power: candidate.Entity.Power,
		NormalItems: append([]game.BossItemInfo(nil), rewards.NormalItems...),
		OutfitItems: append([]game.BossItemInfo(nil), rewards.OutfitItems...),
		Skills:      append([]uint32(nil), candidate.Entity.Skills...),
	}}
	// The installed full-model RoleID is candidate-specific. The 500/501
	// entries belong to different rule-1/rule-8 templates and must not be
	// copied into these entities.
	// Label, Time and the other unused arrays stay zero.
	// The receiver resolves the rule-owned spawn cell locally, so Row/Col remain
	// placeholders here.
	return game.CreateNPCBoss{Bosses: bosses}, true, nil
}
