package securityaudit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// MinimumVictoryEvidence is a completed stage observed by the server. It is
// retained through the journey and charged only to authoritative final winners.
// This proof does not enable HP admission or any other legacy penalty tier.
type MinimumVictoryEvidence struct {
	GameID        uint32 `json:"game_id"`
	StageID       uint32 `json:"stage_id"`
	MapID         uint32 `json:"map_id"`
	ItemSeed      uint32 `json:"item_seed"`
	ElapsedNS     int64  `json:"elapsed_ns"`
	MinimumMS     uint32 `json:"minimum_ms"`
	PolicyVersion string `json:"policy_version"`
	PolicySHA256  string `json:"policy_sha256"`
}

// adventurePolicyGeneration is one closed, exact stage-floor table. A proof is
// only valid for the generation whose version and hash both match it, so a
// self-declared threshold or an unknown generation cannot be verified.
type adventurePolicyGeneration struct {
	Version string
	Rules   []AdventureRule
}

func adventurePolicySHA256(version string, rules []AdventureRule) string {
	raw, _ := json.Marshal(struct {
		Version string
		Rules   []AdventureRule
	}{version, rules})
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

// CurrentAdventurePolicyGeneration is the only table used for new proofs.
func CurrentAdventurePolicyGeneration() adventurePolicyGeneration {
	return adventurePolicyGeneration{Version: AdventureStageFloorPolicyVersion, Rules: AdventureRules()}
}

// LegacyAdventurePolicyGeneration is the audited 2026-10-15 table, retained
// only so proofs already durable under it still verify exactly. New evidence is
// never created with it.
func LegacyAdventurePolicyGeneration() adventurePolicyGeneration {
	return adventurePolicyGeneration{Version: AdventurePolicyVersion, Rules: legacyAdventureRules()}
}

func previousAdventureStageFloorGeneration() adventurePolicyGeneration {
	return adventurePolicyGeneration{Version: previousAdventureStageFloorPolicyVersion, Rules: previousAdventureStageFloorRules()}
}

func (generation adventurePolicyGeneration) sha256() string {
	return adventurePolicySHA256(generation.Version, generation.Rules)
}

func AdventureMinimumPolicySHA256() string {
	return CurrentAdventurePolicyGeneration().sha256()
}

func LegacyAdventureMinimumPolicySHA256() string {
	return LegacyAdventurePolicyGeneration().sha256()
}

// minimumVictoryGeneration resolves a proof version+hash pair from the closed
// known list. An unknown pair is rejected instead of being trusted.
func minimumVictoryGeneration(version, hash string) (adventurePolicyGeneration, bool) {
	for _, generation := range []adventurePolicyGeneration{CurrentAdventurePolicyGeneration(), previousAdventureStageFloorGeneration(), LegacyAdventurePolicyGeneration()} {
		if generation.Version == version && generation.sha256() == hash {
			return generation, true
		}
	}
	return adventurePolicyGeneration{}, false
}

func newMinimumVictoryEvidenceFor(generation adventurePolicyGeneration, gameID, stageID, mapID, itemSeed uint32, elapsed time.Duration) (MinimumVictoryEvidence, bool) {
	rule, index, listed := adventureThresholdIn(generation.Rules, mapID)
	if !listed || gameID == 0 || stageID == 0 || itemSeed == 0 || elapsed < 0 ||
		elapsed >= time.Duration(rule.Seconds[index])*time.Second {
		return MinimumVictoryEvidence{}, false
	}
	return MinimumVictoryEvidence{GameID: gameID, StageID: stageID, MapID: mapID, ItemSeed: itemSeed,
		ElapsedNS: int64(elapsed), MinimumMS: rule.Seconds[index] * 1000,
		PolicyVersion: generation.Version, PolicySHA256: generation.sha256()}, true
}

// NewMinimumVictoryEvidence creates a proof under the current stage-floor table.
func NewMinimumVictoryEvidence(gameID, stageID, mapID, itemSeed uint32, elapsed time.Duration) (MinimumVictoryEvidence, bool) {
	return newMinimumVictoryEvidenceFor(CurrentAdventurePolicyGeneration(), gameID, stageID, mapID, itemSeed, elapsed)
}

// NewLegacyMinimumVictoryEvidence rebuilds a pre-2026-11-18 proof for migration
// tests and re-verification of already durable evidence. It never becomes the
// current rule.
func NewLegacyMinimumVictoryEvidence(gameID, stageID, mapID, itemSeed uint32, elapsed time.Duration) (MinimumVictoryEvidence, bool) {
	return newMinimumVictoryEvidenceFor(LegacyAdventurePolicyGeneration(), gameID, stageID, mapID, itemSeed, elapsed)
}

// ValidateMinimumVictoryEvidence accepts a proof only from one exact known
// generation. Old pending proofs keep their original table and rule; tampered,
// mismatched version/hash pairs and unknown-version records are rejected.
func ValidateMinimumVictoryEvidence(gameID uint32, entries []MinimumVictoryEvidence) error {
	if len(entries) > 128 {
		return fmt.Errorf("too many minimum-victory stages")
	}
	seen := map[uint32]bool{}
	for _, entry := range entries {
		generation, known := minimumVictoryGeneration(entry.PolicyVersion, entry.PolicySHA256)
		if !known {
			return fmt.Errorf("minimum-victory proof uses an unknown policy generation")
		}
		want, valid := newMinimumVictoryEvidenceFor(generation, entry.GameID, entry.StageID, entry.MapID, entry.ItemSeed, time.Duration(entry.ElapsedNS))
		if !valid || entry.GameID != gameID || want != entry || seen[entry.StageID] {
			return fmt.Errorf("minimum-victory proof does not match its game, clock or frozen table")
		}
		seen[entry.StageID] = true
	}
	return nil
}
