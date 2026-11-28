package securityaudit

import "time"

// AdventurePolicyVersion identifies the pre-2026-11-18 stage table. It is still
// the prefix of the HP-admission ban key, so its value is not rewritten; new
// minimum-victory proofs carry AdventureStageFloorPolicyVersion instead.
const AdventurePolicyVersion = "20261015-r2-mystery-bottom-2600"

// AdventureStageFloorPolicyVersion identifies the user-confirmed 2026-11-18
// per-stage floor table used by new minimum-victory proofs.
const AdventureStageFloorPolicyVersion = "20261123-r4-magic2-stage5-21s"

const previousAdventureStageFloorPolicyVersion = "20261118-r3-stage-floor-speedrun"

type AdventureRule struct {
	Name       string   `json:"name"`
	FirstMapID uint32   `json:"first_map_id"`
	MinimumHP  uint32   `json:"minimum_hp"`
	Seconds    []uint32 `json:"seconds"`
}

// User-confirmed ordinary-adventure rules. Unlisted routes and every official
// contest are exempt. Equality is allowed; compare full duration, not seconds
// truncated from a client's reported clock. MinimumHP keeps its audited value;
// only the per-stage Seconds floors follow the 2026-11-18 user table.
func AdventureRules() []AdventureRule {
	rules := previousAdventureStageFloorRules()
	rules[1].Seconds[4] = 21
	return rules
}

// Frozen 2026-11-18 table validates already durable proofs exactly.
func previousAdventureStageFloorRules() []AdventureRule {
	return []AdventureRule{
		{"魔法王国1", 1601, 700, []uint32{9, 40, 50, 38, 40, 20}},
		{"魔法王国2", 1607, 1900, []uint32{20, 25, 20, 33, 23}},
		{"机械王国", 1612, 1400, []uint32{13, 17, 18, 20}},
		{"黑龙王国", 1616, 1900, []uint32{20, 20, 20, 40, 14, 30, 40}},
		{"迷之森林", 1623, 1900, []uint32{16, 12, 12, 12, 20}},
		{"迷之沙漠", 1628, 2600, []uint32{12, 12, 11, 17, 27}},
		{"迷之底", 1633, 2600, []uint32{12, 20, 14, 30}},
		{"迷失森林", 1800, 4000, []uint32{20, 25, 27, 29, 48}},
		{"永冬之颠", 1649, 2100, []uint32{10, 13}},
	}
}

// legacyAdventureRules is the exact audited 2026-10-15 table. It exists only to
// validate minimum-victory proofs that were already durable before this update;
// it never creates a new proof and never adds a route.
func legacyAdventureRules() []AdventureRule {
	return []AdventureRule{
		{"魔法王国1", 1601, 700, []uint32{10, 45, 55, 42, 45, 25}},
		{"魔法王国2", 1607, 1900, []uint32{25, 30, 28, 40, 27}},
		{"机械王国", 1612, 1400, []uint32{16, 21, 23, 26}},
		{"黑龙王国", 1616, 1900, []uint32{28, 28, 33, 55, 15, 42, 75}},
		{"迷之森林", 1623, 1900, []uint32{20, 13, 16, 16, 26}},
		{"迷之沙漠", 1628, 2600, []uint32{16, 16, 14, 20, 50}},
		{"迷之底", 1633, 2600, []uint32{14, 27, 18, 36}},
		{"迷失森林", 1800, 4000, []uint32{20, 35, 40, 45, 55}},
		{"永冬之颠", 1649, 2100, []uint32{14, 13}},
	}
}

func AdventureThreshold(mapID uint32) (AdventureRule, int, bool) {
	return adventureThresholdIn(AdventureRules(), mapID)
}

func adventureThresholdIn(rules []AdventureRule, mapID uint32) (AdventureRule, int, bool) {
	for _, rule := range rules {
		if mapID >= rule.FirstMapID && mapID-rule.FirstMapID < uint32(len(rule.Seconds)) {
			return rule, int(mapID - rule.FirstMapID), true
		}
	}
	return AdventureRule{}, 0, false
}

func AdventureViolation(mapID, maxSelectedHP uint32, elapsed time.Duration, checkTime, contest bool) string {
	if contest {
		return ""
	}
	rule, index, ok := AdventureThreshold(mapID)
	if !ok {
		return ""
	}
	if maxSelectedHP < rule.MinimumHP {
		return "insufficient_room_hp"
	}
	if checkTime && elapsed >= 0 && elapsed < time.Duration(rule.Seconds[index])*time.Second {
		return "stage_too_fast"
	}
	return ""
}
