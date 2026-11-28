package mapdata

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/itemcatalog"
)

func TestSkillBookTierValidationAndBaseHealthBoundaries(t *testing.T) {
	tiers := []AdventureSkillBookTier{{2000, 1, 2}, {6000, 2, 4}, {12000, 4, 6}, {24000, 6, 8}, {math.MaxUint32, 8, 10}}
	rules := AdventureRules{AllPetSkillBookLevels: true, SkillBookTiers: tiers}
	if err := rules.validateSkillBookTiers(); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		health    uint32
		low, high byte
	}{
		{1, 1, 2}, {2000, 1, 2}, {2001, 2, 4}, {6000, 2, 4}, {6001, 4, 6},
		{12000, 4, 6}, {12001, 6, 8}, {24000, 6, 8}, {24001, 8, 10}, {math.MaxUint32, 8, 10},
	} {
		stage := AdventureStageRule{NPCDropGroups: []AdventureNPCDropGroup{{CombatProfiles: []AdventureNPCCombatProfile{{AdventureNPCCombat: AdventureNPCCombat{Health: fixture.health}}}}}}
		rules.setStageSkillBookBand(&stage)
		if stage.SkillBookMinLevel != fixture.low || stage.SkillBookMaxLevel != fixture.high {
			t.Fatalf("health %d: %d..%d", fixture.health, stage.SkillBookMinLevel, stage.SkillBookMaxLevel)
		}
	}
	for _, bad := range [][]AdventureSkillBookTier{
		{{0, 1, 2}}, {{math.MaxUint32, 1, 1}}, {{math.MaxUint32, 0, 10}},
		{{math.MaxUint32, 1, 11}}, {{math.MaxUint32, 2, 10}}, {{2000, 1, 10}},
		{{2000, 1, 2}, {2000, 2, 10}}, {{2000, 1, 2}, {math.MaxUint32, 4, 10}},
		{{2000, 1, 8}, {math.MaxUint32, 2, 7}},
	} {
		rules.SkillBookTiers = bad
		if err := rules.validateSkillBookTiers(); err == nil {
			t.Fatalf("accepted invalid bands %+v", bad)
		}
	}
	rules.AllPetSkillBookLevels, rules.SkillBookTiers = false, tiers
	if err := rules.validateSkillBookTiers(); err == nil {
		t.Fatal("bands enabled without the ordinary all-level policy")
	}
}

func TestOrdinaryStageBandsCoverEveryExistingBookWithoutDifficulty(t *testing.T) {
	rules := loadLostForestRules(t)
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
	}
	_, registry, err := itemcatalog.LoadItemRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	known := map[uint32]string{}
	for _, book := range registry {
		if book.Category == "skill" && book.ItemID >= 27001 && book.ItemID <= 27080 {
			known[book.ItemID] = book.Name
		}
	}
	if len(known) != 80 {
		t.Fatalf("client has %d canonical learned-book names, want 80", len(known))
	}
	seen := map[uint32]bool{}
	for _, stage := range rules.Maps {
		if stage.SkillBookMinLevel < 1 || stage.SkillBookMinLevel >= stage.SkillBookMaxLevel || stage.SkillBookMaxLevel > 10 {
			t.Fatalf("map %d has no band", stage.MapID)
		}
		ordinary := stage.WithDropQuantityBonuses(0, true)
		stageSeen := map[uint32]bool{}
		for seed := uint32(1); seed <= 2048; seed++ {
			for _, group := range stage.NPCDropGroups {
				items := ordinary.SelectNPCDropInventory(group, seed)
				for _, legacy := range []byte{5, 8, 9, 255} {
					if other := stage.WithDropQuantityBonuses(legacy, true).SelectNPCDropInventory(group, seed); !reflect.DeepEqual(items, other) {
						t.Fatalf("legacy difficulty %d changed map %d loot", legacy, stage.MapID)
					}
				}
				for _, item := range items {
					if item.Kind != "pet-skill-book" {
						continue
					}
					level := byte((item.ItemID-27001)%10 + 1)
					if item.ItemID < 27001 || item.ItemID > 27080 || level < stage.SkillBookMinLevel || level > stage.SkillBookMaxLevel || known[item.ItemID] != item.Name {
						t.Fatalf("map %d band %d..%d has wrong client-visible book %+v, registered %q", stage.MapID, stage.SkillBookMinLevel, stage.SkillBookMaxLevel, item, known[item.ItemID])
					}
					seen[item.ItemID], stageSeen[item.ItemID] = true, true
				}
			}
		}
		if len(stageSeen) != len(stage.skillBookCandidates()) {
			t.Fatalf("map %d observed %d of its %d books", stage.MapID, len(stageSeen), len(stage.skillBookCandidates()))
		}
	}
	if len(seen) != 80 {
		t.Fatalf("ordinary zero-difficulty stages reached %d books, want all 80", len(seen))
	}
}

func TestBunAndOtherNativeTeamRulesRejectUnbalancedTeams(t *testing.T) {
	for _, teams := range [][]byte{{1, 1, 2}, {1, 1, 1, 2}, {1, 1, 1, 1, 1, 2}, {1, 1, 1, 1, 1, 1, 1, 2}} {
		for _, rule := range []uint32{3, 6, 7, 8, 13} {
			if err := (CompetitiveMap{NativeRule: rule}).ValidateParticipantTeams(teams); err == nil {
				t.Fatalf("balanced rule %d accepted %v", rule, teams)
			}
		}
	}
}
