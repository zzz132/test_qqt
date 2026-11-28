package match

import "fmt"

// The ordinary relay identity already includes the exact native body: actor,
// original scene time, position and payload. Timed-player observations add the
// confirmed server lifecycle at first sight; no client/wall-clock comparison is
// made. These fields share the existing per-battle relay table.
type competitiveNativeRelayObservation struct {
	relayed             bool
	timedDeathObserved  bool
	timedDeathEpoch     uint64
	timedDeathApplied   bool
	timedRespawnApplied bool
}

func (battle *CompetitiveBattle) usesTimedPlayerAuditLocked() bool {
	return battle.playerLifecycle == CompetitivePlayerTimedRespawn &&
		(battle.objective == CompetitiveObjectiveBun || battle.objective == CompetitiveObjectiveWrestle)
}

func (battle *CompetitiveBattle) UsesTimedPlayerAudit() bool {
	if battle == nil {
		return false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.usesTimedPlayerAuditLocked()
}

// ObserveTimedPlayerDeath preserves fast's existing non-authoritative human
// death semantics. The original reliable copy can still account the first
// death in this life, so it cannot steal a later host kill's statistics.
// Strict mode admits self/current-arbitrator observations. An explicit
// compatibility policy also admits another current participant, retaining the
// true reporter and target and never applying a death from the fast mirror.
// Registered NPC authors and targets retain their existing handling.
func (battle *CompetitiveBattle) ObserveTimedPlayerDeath(reporterID, playerID uint16, body []byte, allowParticipantObserver ...bool) {
	if battle == nil {
		return
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if !battle.usesTimedPlayerAuditLocked() || len(body) == 0 {
		return
	}
	if _, ok := battle.participantByID[reporterID]; !ok {
		return
	}
	if _, ok := battle.participantByID[playerID]; !ok {
		return
	}
	if reporterID != playerID && reporterID != battle.arbitratorID && (len(allowParticipantObserver) == 0 || !allowParticipantObserver[0]) {
		return
	}
	key := competitiveNativeRelayKey{schema: 0x0FA7, body: string(body)}
	observation := battle.nativeRelays[key]
	if !observation.timedDeathObserved {
		observation.timedDeathObserved = true
		observation.timedDeathEpoch = battle.timedPlayerEpoch[playerID]
		battle.nativeRelays[key] = observation
	}
}

// RecordTimedPlayerDeath applies the reliable audit once in the life in which
// it was first observed. A previously unseen late report is intentionally not
// guessed stale: the wire has no unambiguous server life ID. New native event
// identities and new battles therefore keep the original accounting path.
func (battle *CompetitiveBattle) RecordTimedPlayerDeath(playerID uint16, body []byte) (CompetitiveResolution, bool, error) {
	if battle == nil {
		return CompetitiveResolution{}, false, fmt.Errorf("competitive battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if !battle.usesTimedPlayerAuditLocked() {
		return CompetitiveResolution{}, false, fmt.Errorf("competitive timed-player audit is unsupported")
	}
	if _, ok := battle.participantByID[playerID]; !ok {
		return CompetitiveResolution{}, false, fmt.Errorf("competitive death player %d is not a participant", playerID)
	}
	key := competitiveNativeRelayKey{schema: 0x0FA7, body: string(body)}
	observation := battle.nativeRelays[key]
	if !observation.timedDeathObserved {
		observation.timedDeathObserved = true
		observation.timedDeathEpoch = battle.timedPlayerEpoch[playerID]
	}
	if observation.timedDeathApplied || observation.timedDeathEpoch != battle.timedPlayerEpoch[playerID] {
		return battle.resolution(false), false, nil
	}
	resolution, err := battle.recordDeathLocked(playerID)
	if err == nil {
		observation.timedDeathApplied = true
		battle.nativeRelays[key] = observation
	}
	return resolution, err == nil, err
}

// RecordTimedPlayerRespawn advances the life only after an authorized reliable
// respawn succeeds. Repeats cannot reopen a subsequent dead life. Fast-only
// respawns retain the pre-existing behavior; they do not create a guessed life.
func (battle *CompetitiveBattle) RecordTimedPlayerRespawn(playerID uint16, body []byte) (bool, error) {
	if battle == nil {
		return false, fmt.Errorf("competitive battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if !battle.usesTimedPlayerAuditLocked() {
		return false, fmt.Errorf("competitive timed-player audit is unsupported")
	}
	key := competitiveNativeRelayKey{schema: 0x0FBA, body: string(body)}
	observation := battle.nativeRelays[key]
	if observation.timedRespawnApplied {
		return false, nil
	}
	if battle.timedPlayerEpoch[playerID] == ^uint64(0) {
		return false, fmt.Errorf("competitive player lifecycle exhausted")
	}
	if err := battle.recordRespawnLocked(playerID); err != nil {
		return false, err
	}
	if battle.timedPlayerEpoch == nil {
		battle.timedPlayerEpoch = make(map[uint16]uint64, len(battle.participants))
	}
	battle.timedPlayerEpoch[playerID]++
	observation.timedRespawnApplied = true
	battle.nativeRelays[key] = observation
	return true, nil
}
