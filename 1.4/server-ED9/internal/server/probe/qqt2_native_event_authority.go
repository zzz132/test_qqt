package probe

import (
	"fmt"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// These ordinary protocol checks adapt the actor guard from Dot's f247c0d6
// candidate. They authenticate producers, not damage, rate, capacity or client
// integrity. In particular a BombID is an appearance, not a unique bubble ID.
func validateNativeEventActors(packet game.GameplayDataPackage, sender uint16, competitive *match.CompetitiveBattle, adventure *match.AdventureBattle) error {
	for _, message := range packet.Messages {
		if err := validateNativeMovementShape(message.DataID, message.Data); err != nil {
			return &qqt4MatchInputRejection{kind: nativeMovementShapeInput, cause: err}
		}
	}
	if nativeActorEventsPresent(packet) && ((competitive != nil && !competitive.HasParticipant(sender)) || (adventure != nil && !adventure.HasParticipant(sender))) {
		return fmt.Errorf("native event sender %d is not a battle participant", sender)
	}
	// The raw Type-2 datagram can arrive before its reliable/fast mirror.
	// Apply the existing recovery parser and producer rule on both routes.
	if err := validateNativeAvatarRecoveryMessages(packet, sender, competitive); err != nil {
		return err
	}
	for index, message := range packet.Messages {
		if message.DataID <= 0xffff {
			if err := validatePetrificationEvent(competitive, game.GameEvent{Schema: uint16(message.DataID), Body: message.Data}); err != nil {
				return err
			}
		}
		if err := validateNativePeerEventSafety(message, sender, competitive, adventure); err != nil {
			return fmt.Errorf("native message %d: %w", index, err)
		}
		switch message.DataID {
		case game.PlayerBeHarmed:
			harmed, err := game.ParseEntityHarmedEvent(game.GameEvent{Schema: game.PlayerBeHarmed, Body: message.Data})
			if err != nil {
				return fmt.Errorf("harm message %d: %w", index, err)
			}
			// Boss HP and adventure harm have different native semantics.
			// Only the rule-7/8 participant-layer path uses this authority gate;
			// no LossHP allowlist or physical hit claim is inferred here.
			if competitive == nil || !competitive.UsesNativeDurability() {
				continue
			}
			if competitive.HasParticipant(harmed.ObjectID) {
				if !competitive.AuthorizesParticipantObservation(sender, harmed.ObjectID) {
					return fmt.Errorf("native-durability harm sender %d cannot report player %d", sender, harmed.ObjectID)
				}
			} else if !competitive.IsArbitrator(sender) || !competitive.HasNativeNPCEntity(harmed.ObjectID) {
				return fmt.Errorf("native-durability harm target %d is not an authorized native entity", harmed.ObjectID)
			}
		case game.PlayerUseBomb, game.NotifyPlayerUseBomb:
			// Both schemas have the same native 15-byte placement body.
			placement, err := game.ParsePlayerUseBombEvent(game.GameEvent{Schema: game.PlayerUseBomb, Body: message.Data})
			if err != nil {
				return fmt.Errorf("bubble message %d: %w", index, err)
			}
			if placement.PlayerID != packet.PlayerID && packet.PlayerID != sender {
				return fmt.Errorf("bubble owner %d differs from proxy %d", placement.PlayerID, packet.PlayerID)
			}
			if placement.PlayerID == sender {
				continue
			}
			if competitive != nil && competitive.IsArbitrator(sender) &&
				(competitive.HasParticipant(placement.PlayerID) || competitive.HasBossEntity(placement.PlayerID) || competitive.HasNativeNPCEntity(placement.PlayerID)) {
				continue
			}
			// PVE instance IDs are client allocated. Preserve the elected host's
			// existing native namespace; this is not a proof of NPC lifetime.
			if adventure != nil && adventure.IsArbitrator(sender) &&
				(adventure.HasParticipant(placement.PlayerID) || placement.PlayerID >= 30000) {
				continue
			}
			return fmt.Errorf("sender %d cannot place bubble for %d", sender, placement.PlayerID)
		case game.NotifyNPCUseSkill:
			skill, err := game.ParseNPCUseSkillEvent(game.GameEvent{Schema: game.NotifyNPCUseSkill, Body: message.Data})
			if err != nil {
				return fmt.Errorf("NPC skill message %d: %w", index, err)
			}
			if adventure != nil && adventure.IsArbitrator(sender) {
				continue
			}
			if competitive == nil || !competitive.IsArbitrator(sender) {
				return fmt.Errorf("NPC skill sender %d is not the current arbitrator", sender)
			}
			if competitive.BossID() == "" {
				continue
			}
			// The inner ObjectID can be a targeted participant, not the Boss.
			if packet.PlayerID != sender {
				if !competitive.AuthorizesBossSkill(sender, packet.PlayerID, skill.SkillID) ||
					(!competitive.HasParticipant(skill.ObjectID) && !competitive.HasBossEntity(skill.ObjectID)) {
					return fmt.Errorf("NPC skill %d proxy/target is not authorized", skill.SkillID)
				}
			} else if !competitive.AuthorizesBossSkillTarget(sender, skill.ObjectID, skill.SkillID) {
				return fmt.Errorf("NPC skill %d target %d is not authorized", skill.SkillID, skill.ObjectID)
			}
		}
	}
	for _, message := range packet.Messages {
		if message.DataID == uint32(game.PlayerMoveSchema) {
			observePetrificationMovement(competitive, game.GameEvent{Schema: game.PlayerMoveSchema, Body: message.Data})
		}
	}
	return nil
}

func nativeActorEventsPresent(packet game.GameplayDataPackage) bool {
	for _, message := range packet.Messages {
		if nativeSafetyEventPresent(message.DataID) {
			return true
		}
		switch message.DataID {
		case game.PlayerUseBomb, game.NotifyPlayerUseBomb, game.NotifyNPCUseSkill, game.PlayerBeHarmed:
			return true
		}
	}
	return false
}

// Resolve a live adventure's stage from its battle, not a possibly queued TCP
// projection. Legacy transport fixtures with no registered battle retain their
// existing fallback. This never waits for a peer's session.mu under sender.mu.
func (server *Server) currentNativeRelayGameID(roomID uint16, sender *connectionSession) uint32 {
	fallback := func() uint32 {
		if sender != nil && sender.mu.TryLock() {
			defer sender.mu.Unlock()
			return sender.gameplayGameID()
		}
		return 0
	}
	state, ok := server.worldState().Room(roomID)
	if !ok {
		return fallback()
	}
	gameID := state.Snapshot().ActiveGameID
	server.battleMu.RLock()
	adventure := server.battles[gameID]
	competitive := server.competitiveBattles[gameID]
	server.battleMu.RUnlock()
	if adventure != nil {
		return adventure.WireStageGameID()
	}
	if competitive != nil {
		return gameID
	}
	return fallback()
}

// Validate only typed, covered events. Native ACK/opaque packets retain their
// transport contract. No bytes are rewritten or deduplicated by this guard.
func (server *Server) validateNativeActorRelayBatch(batch game.GameplayBatch, sender, roomID uint16, stageGameID uint32) (validationErr error) {
	if err := server.validatePickupResultRelayBatch(batch, sender, roomID, stageGameID); err != nil {
		return err
	}
	for _, entry := range batch.Entries {
		for _, message := range entry.Package.Messages {
			if message.DataID > 65535 {
				continue
			}
			event := game.GameEvent{Schema: uint16(message.DataID), Body: message.Data}
			if err := validateActivityPeerEvent(event); err != nil {
				return err
			}
			if event.Schema == game.RequestGetItem || event.Schema == game.NotifyPlayerGetItem {
				if room, ok := server.worldState().Room(roomID); ok {
					if err := validateManagedPetPickup(server.activityRound(room.Snapshot().ActiveGameID), event); err != nil {
						return err
					}
				}
			}
		}
	}
	defer func() {
		if validationErr == nil {
			server.observeActivityBatch(batch, sender, roomID, stageGameID)
		}
	}()
	if server.config.EnableGameplayCompatibilityMode {
		if err := server.validateOrdinaryCompetitivePickupRelayBatch(batch, sender, roomID, stageGameID, true); err != nil {
			return err
		}
		covered := false
		for _, entry := range batch.Entries {
			covered = covered || nativeActorEventsPresent(entry.Package)
		}
		// Preserve the strict path's uncovered/ACK contract. Their established
		// old-round boundary remains in the sequence anchor before this guard.
		if !covered {
			return nil
		}
		if batch.GameID != stageGameID || stageGameID == 0 {
			return fmt.Errorf("native batch game %d != current stage %d", batch.GameID, stageGameID)
		}
		packages := make([]game.GameplayDataPackage, 0, len(batch.Entries))
		for _, entry := range batch.Entries {
			if nativeActorEventsPresent(entry.Package) {
				packages = append(packages, entry.Package)
			}
		}
		if state, ok := server.worldState().Room(roomID); ok {
			battle, _ := server.competitiveBattle(state.Snapshot().ActiveGameID)
			if err := validateCompatibilityBossPackages(packages, sender, battle); err != nil {
				return err
			}
		}
		// ACK-only batches have no package author or body to interpret.
		if len(packages) == 0 {
			return nil
		}
		return validateGameplayPackageGameIDs(packages, stageGameID)
	}
	// Preflight every entry before the uncovered-event early return. A mixed
	// batch cannot forward a valid prefix followed by a malformed movement.
	for _, entry := range batch.Entries {
		for _, message := range entry.Package.Messages {
			if err := validateNativeMovementShape(message.DataID, message.Data); err != nil {
				return &qqt4MatchInputRejection{kind: nativeMovementShapeInput, cause: err}
			}
		}
	}
	if err := server.validateOrdinaryCompetitivePickupRelayBatch(batch, sender, roomID, stageGameID); err != nil {
		return err
	}
	covered := false
	for _, entry := range batch.Entries {
		if nativeActorEventsPresent(entry.Package) {
			covered = true
			break
		}
	}
	if !covered {
		return nil
	}
	if sender == 0 || stageGameID == 0 || batch.GameID != stageGameID {
		return fmt.Errorf("native actor batch does not belong to current stage %d", stageGameID)
	}
	state, ok := server.worldState().Room(roomID)
	if !ok {
		return fmt.Errorf("native actor room %d is absent", roomID)
	}
	snapshot := state.Snapshot()
	// ActiveGameID is stable over the route. Looking up an adventure by the
	// per-stage wire ID would reject legitimate host proxies after NEXT_MAP.
	competitive, _ := server.competitiveBattle(snapshot.ActiveGameID)
	adventure, _ := server.adventureBattle(snapshot.ActiveGameID)
	if competitive == nil && adventure == nil {
		return fmt.Errorf("native actor room %d has no active battle", roomID)
	}
	for index, entry := range batch.Entries {
		if !nativeActorEventsPresent(entry.Package) {
			continue
		}
		if entry.Package.GameID != stageGameID {
			return fmt.Errorf("native actor entry %d has stale stage", index)
		}
		if err := server.validateNativeBombDispatchPackages([]game.GameplayDataPackage{entry.Package}, sender, competitive); err != nil {
			return fmt.Errorf("native actor entry %d: %w", index, err)
		}
		if err := server.validateNativeMachinePackages([]game.GameplayDataPackage{entry.Package}, sender, competitive); err != nil {
			return fmt.Errorf("native actor entry %d: %w", index, err)
		}
		// The package author has the same self/proxy contract as its TCP audit
		// mirror. Producer validation alone leaves non-bomb messages able to
		// name an unrelated participant or an unauthorized native entity.
		// Use the live wire stage already resolved above, never a queued
		// per-session stage projection. ACK/opaque entries retain the gate above.
		if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{entry.Package}, sender, stageGameID, competitive, adventure); err != nil {
			return fmt.Errorf("native actor entry %d: %w", index, err)
		}
	}
	return nil
}

// All five ordinary FAD producers in the native client are gated by its
// elected scene owner: 605543/605678/605754/6057C1 by 60549A, and 61790E by
// caller6173FD. FAC remains a player request. FFFF is a valid scene cleanup;
// target and body equality are not proof of item existence or instance ID.
// Keep adventure and the separately managed Boss objective unchanged.
func validateOrdinaryCompetitivePickup(message game.BattleMessageData, sender uint16, battle *match.CompetitiveBattle) error {
	if message.DataID != game.NotifyPlayerGetItem || battle == nil || battle.Objective() == match.CompetitiveObjectiveBoss {
		return nil
	}
	if _, err := game.ParsePlayerItemEvent(game.GameEvent{Schema: game.NotifyPlayerGetItem, Body: message.Data}); err != nil {
		return err
	}
	if !battle.IsArbitrator(sender) {
		return fmt.Errorf("pickup notify sender %d is not the current competitive arbitrator", sender)
	}
	return nil
}

// Pure FAD batches formerly took the uncovered-event return above. Opt only
// ordinary competitive pickups into the live-round and producer checks;
// do not make this schema globally covered for adventure/Boss or opaque ACKs.
func (server *Server) validateOrdinaryCompetitivePickupRelayBatch(batch game.GameplayBatch, sender, roomID uint16, stageGameID uint32, compatibilityMode ...bool) error {
	hasPickup := func(packet game.GameplayDataPackage) bool {
		for _, message := range packet.Messages {
			if message.DataID == game.NotifyPlayerGetItem {
				return true
			}
		}
		return false
	}
	present := false
	for _, entry := range batch.Entries {
		present = present || hasPickup(entry.Package)
	}
	if !present {
		return nil
	}
	state, ok := server.worldState().Room(roomID)
	if !ok {
		return nil
	}
	snapshot := state.Snapshot()
	battle, _ := server.competitiveBattle(snapshot.ActiveGameID)
	if snapshot.ActiveGameID == 0 {
		// A completed ordinary round can retain its battle while the UDP
		// caller still holds the earlier game ID. Use it only to establish
		// this guard's scope; it cannot authorize a packet in the lobby.
		battle, _ = server.competitiveBattle(stageGameID)
		if battle == nil && batch.GameID != 0 {
			// A cleared session can also supply stage zero. The decoded ID
			// may identify a still-registered ordinary instance for rejection
			// only; absent/ambiguous registrations retain their old contract.
			server.battleMu.RLock()
			remembered := server.competitiveBattles[batch.GameID]
			adventure := server.battles[batch.GameID]
			server.battleMu.RUnlock()
			if adventure == nil && remembered != nil && remembered.GameID() == batch.GameID {
				battle = remembered
			}
		}
	}
	if battle == nil || battle.Objective() == match.CompetitiveObjectiveBoss {
		return nil
	}
	if sender == 0 || stageGameID == 0 || stageGameID != snapshot.ActiveGameID || batch.GameID != snapshot.ActiveGameID {
		return fmt.Errorf("native pickup batch does not belong to current game %d", stageGameID)
	}
	for index, entry := range batch.Entries {
		if hasPickup(entry.Package) {
			if entry.Package.GameID != stageGameID {
				return fmt.Errorf("native pickup entry %d has stale game", index)
			}
			for _, message := range entry.Package.Messages {
				if err := validateOrdinaryCompetitivePickup(message, sender, battle); err != nil && (len(compatibilityMode) == 0 || !compatibilityMode[0]) {
					return fmt.Errorf("native pickup entry %d: %w", index, err)
				}
			}
		}
	}
	return nil
}
