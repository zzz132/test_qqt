package match

import (
	"fmt"

	"qqtang/internal/game/securityaudit"
)

type minimumVictoryStage struct {
	StageID, MapID, ItemSeed uint32
	Exempt                   bool
	UntrustedObjective       bool
}

// FreezeMinimumVictoryStage binds only the new minimum-time rule. The full
// native bootstrap may precede PublishWireStage; recording a completed proof
// later still requires the published generation, map and item seed to match.
func (battle *AdventureBattle) FreezeMinimumVictoryStage(stageID, mapID, itemSeed uint32, exempt bool) error {
	if battle == nil {
		return fmt.Errorf("minimum-victory battle unavailable")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if stageID == 0 || mapID != battle.mapID || itemSeed != battle.itemSeed {
		return fmt.Errorf("minimum-victory bootstrap identity mismatch")
	}
	previous := battle.minimumVictoryStage
	if previous.StageID == stageID {
		if previous.MapID != mapID || previous.ItemSeed != itemSeed || previous.Exempt != exempt {
			return fmt.Errorf("minimum-victory bootstrap identity already frozen")
		}
		return nil // A repeated bootstrap cannot erase earlier untrusted inputs.
	}
	battle.minimumVictoryStage = minimumVictoryStage{StageID: stageID, MapID: mapID, ItemSeed: itemSeed, Exempt: exempt,
		UntrustedObjective: battle.npcDeathCount != 0 || !battle.stageCompletedAt.IsZero()}
	return nil
}

// Runs in the same battle lock as a newly recorded NPC death, before its final
// objective clock is exposed. Compatibility relay may accept other members;
// those inputs never become punitive timing proof, even if the last is trusted.
func (battle *AdventureBattle) recordMinimumVictoryObjectiveSourceLocked(playerID uint16, uin uint32) {
	frozen := &battle.minimumVictoryStage
	if frozen.StageID == 0 {
		return
	}
	participant, present := battle.participants[playerID]
	if uin == 0 || !present || participant.UIN != uin || battle.initialRewardParticipants[playerID] != uin ||
		playerID != battle.arbitratorID || frozen.StageID != battle.wireStageGameID ||
		frozen.MapID != battle.mapID || frozen.ItemSeed != battle.itemSeed {
		frozen.UntrustedObjective = true
	}
}

func (battle *AdventureBattle) RecordMinimumVictoryStage() (securityaudit.MinimumVictoryEvidence, bool) {
	if battle == nil {
		return securityaudit.MinimumVictoryEvidence{}, false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	frozen := battle.minimumVictoryStage
	if frozen.Exempt || frozen.UntrustedObjective || battle.expectedNPCDeaths == 0 ||
		!battle.stageCompleted || battle.npcDeathCount < battle.expectedNPCDeaths ||
		frozen.StageID == 0 || frozen.StageID != battle.wireStageGameID || frozen.MapID != battle.mapID ||
		frozen.ItemSeed != battle.itemSeed || battle.stageStartedAt.IsZero() || battle.stageCompletedAt.IsZero() {
		return securityaudit.MinimumVictoryEvidence{}, false
	}
	for _, previous := range battle.minimumVictoryEvidence {
		if previous.StageID == frozen.StageID {
			return securityaudit.MinimumVictoryEvidence{}, false
		}
	}
	evidence, valid := securityaudit.NewMinimumVictoryEvidence(battle.gameID, frozen.StageID, frozen.MapID, frozen.ItemSeed,
		battle.stageCompletedAt.Sub(battle.stageStartedAt))
	if !valid || len(battle.minimumVictoryEvidence) >= 128 {
		return securityaudit.MinimumVictoryEvidence{}, false
	}
	battle.minimumVictoryEvidence = append(battle.minimumVictoryEvidence, evidence)
	return evidence, true
}

func (battle *AdventureBattle) MinimumVictoryEvidence() []securityaudit.MinimumVictoryEvidence {
	if battle == nil {
		return nil
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return append([]securityaudit.MinimumVictoryEvidence(nil), battle.minimumVictoryEvidence...)
}
