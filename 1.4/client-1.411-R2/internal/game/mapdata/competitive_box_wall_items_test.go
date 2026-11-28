package mapdata

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/itemdelivery"
)

func TestShippedBoxWallItemDistribution(t *testing.T) {
	catalog := boxWallItemTestCatalog(t)
	entry := catalog.competitiveMaps[1401]
	if len(entry.AppliedWallItemOverrides) != 1 {
		t.Fatalf("box overrides = %+v, want one mode default", entry.AppliedWallItemOverrides)
	}
	override := entry.AppliedWallItemOverrides[0]
	if override.ID != "mode-box-v1" || override.DistributionID != "box-pickups-v1" || override.Level != CompetitiveMapOverrideModeRule {
		t.Fatalf("box override = %+v, want dedicated box pickup distribution", override)
	}
	if entry.WallItemPipelineProfile != CompetitiveWallItemPipelineLiteralWall {
		t.Fatalf("box pipeline = %q, want dedicated box pipeline", entry.WallItemPipelineProfile)
	}
	if len(entry.WallItemRules) != 6 {
		t.Fatal("box pool must contain exactly six pickup types")
	}
	for _, want := range itemdelivery.BoxRanges() {
		found := false
		for _, rule := range entry.WallItemRules {
			if rule.SceneID == want.SceneID {
				found = int(rule.Minimum) == want.Minimum && int(rule.Maximum) == want.Maximum
			}
		}
		if !found {
			t.Fatalf("box configured range differs from planner: %+v", want)
		}
	}
	for _, sceneID := range []uint32{1, 2, 23, 25, 27, 115} {
		if !hasCompetitiveSceneID(entry.WallItemRules, sceneID) {
			t.Fatalf("box wall rules are missing base pickup %d", sceneID)
		}
	}
	for _, rule := range entry.ResolvedWallItemRules {
		if rule.Origin != CompetitiveWallItemOriginModeRule || rule.OverrideID != "mode-box-v1" {
			t.Fatalf("box wall rule did not come from the server-owned mode default: %+v", rule)
		}
		if !sceneelement.IsClientID(rule.SceneID) || !sceneelement.IsDeterministicCompetitivePickup(sceneelement.ID(rule.SceneID)) {
			t.Fatalf("box fallback contains an unsupported common pickup: %+v", rule)
		}
	}
}

// The original client is an external, read-only test input. Never copy its
// maps into the source tree. Set QQT_BOX_CLIENT_ROOT to run this integration
// check; a supplied but wrong or incomplete input must fail rather than skip.
func TestShippedBoxWallItemsAgainstOriginalClient(t *testing.T) {
	clientRoot := os.Getenv("QQT_BOX_CLIENT_ROOT")
	if clientRoot == "" {
		t.Skip("set QQT_BOX_CLIENT_ROOT to the extracted original client")
	}
	catalog, err := LoadCatalog(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err = catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}

	// These capacities, native MD5 strings and SHA256 digests identify the nine
	// actual rule-8 files used for this regression, without embedding client data.
	fixtures := []struct {
		id          uint32
		fileName    string
		capacity    int
		playerLimit byte
		md5         string
		sha256      string
	}{
		{1401, "box01_8.map", 92, 8, "CBFA4B4D96B13F90614C7BB7C41DB95D", "8c18a91a4c79bc9300ec9a0101e89bac4e2c932258d682f0d82abac0a9f17d17"},
		{1402, "box02_8.map", 55, 8, "4C345283CAF1BA97CFCB6CC5DE09A79C", "8ebba4dd80504ccbc704d4af08d8e6c398218f1c360115edf654669ae0ebf01f"},
		{1403, "box03_8.map", 82, 8, "878FDA95F0679D5E8F730AD7A245B2AB", "48cd0f47388d4ffca92c0cf58cb336257df909ea56d4fe6a99e7f84961deceee"},
		{1404, "box04_8.map", 85, 8, "297D2F9808D4B2057F2E15E1C80799FA", "6783af0596c807c49df0fb9cd5ec7f459e2b2c2b67ce5686e42d6d8497a9e6a5"},
		{1405, "box05_6.map", 93, 6, "CE39FD33BEA0CE64344C126EF1C58B20", "cf96649cef9194e5a14956a19b015e9305db61c5668002421b253e69177279be"},
		{1406, "box06_6.map", 108, 6, "8C1107321A5FCEF37316512A03EFC46A", "05fe3d6d0b8e89b5b1298c918760857ab7827638ae28406de0c690303cb1d517"},
		{1407, "box07_8.map", 70, 8, "1800E3FB6089E90EAAABE84FC7199B92", "95ff625018e1a734ee03e8a439a21f137a58a9227bc4ab193f83ebaf3ca91464"},
		{1408, "box08_8.map", 65, 8, "604C019B096924E0ED7E5462052F3285", "371e42287ebed9448fc58d187418c72e58442ca8da9bd852586782d9bd07e3ce"},
		{1409, "box09_8.map", 83, 8, "BF22E2A7473589D8D3632B76AB86171C", "a8305fec33b66c37c0b911ec5b337d99ffa91d6ccf0797272b96cd30a38874eb"},
	}
	boxCount := 0
	for _, id := range catalog.AllCompetitiveIDs() {
		entry, _ := catalog.CompetitiveMapMetadata(id)
		if entry.NativeRule == 8 {
			boxCount++
		}
	}
	if boxCount != len(fixtures) {
		t.Fatalf("original rule-8 map count = %d, want %d", boxCount, len(fixtures))
	}
	seeds := []uint32{0x12345678, 0x89ABCDEF, 0xFFFFFFFF}
	for seed := uint32(1); seed <= 128; seed++ {
		seeds = append(seeds, seed)
	}
	for _, fixture := range fixtures {
		t.Run(fmt.Sprintf("map_%d", fixture.id), func(t *testing.T) {
			entry, ok := catalog.CompetitiveMapMetadata(fixture.id)
			if !ok || !entry.Selectable || entry.Family != "box" || entry.NativeRule != 8 || entry.Rule != CompetitiveRuleBox {
				t.Fatalf("unexpected original box-map selector: %+v", entry)
			}
			if entry.FileName != fixture.fileName || entry.PlayerLimit != fixture.playerLimit || len(entry.HiddenItemCells) != fixture.capacity || string(entry.MapHash[:]) != fixture.md5 {
				t.Fatalf("map %d metadata differs: file=%s players=%d hidden=%d md5=%s", entry.ID, entry.FileName, entry.PlayerLimit, len(entry.HiddenItemCells), entry.MapHash)
			}
			data, err := os.ReadFile(filepath.Join(clientRoot, "map", fixture.fileName))
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != fixture.sha256 {
				t.Fatalf("map %d SHA256 = %s, want %s", entry.ID, got, fixture.sha256)
			}
			offset, err := competitiveWallItemTableOffset(data)
			if err != nil {
				t.Fatal(err)
			}
			if count := binary.LittleEndian.Uint32(data[offset : offset+4]); count != 0 {
				t.Fatalf("map %d embedded item table contains %d rules, want known empty original", entry.ID, count)
			}
			if len(entry.BossCandidates) != 0 || len(entry.ObjectiveCells) != 0 {
				t.Fatalf("box map unexpectedly has Boss candidates or objective cells: %+v", entry)
			}
			if len(entry.AppliedWallItemOverrides) != 1 || entry.AppliedWallItemOverrides[0].ID != "mode-box-v1" || entry.AppliedWallItemOverrides[0].DistributionID != "box-pickups-v1" {
				t.Fatalf("box map does not use the dedicated box pool: %+v", entry.AppliedWallItemOverrides)
			}
			minimum, maximum := fixture.capacity+1, 0
			// Check all counts to cover the shared generator, including the
			// single-player practice path. The separate live multiplayer gate
			// still permits only even counts for native rule 8.
			for players := 1; players <= int(entry.PlayerLimit); players++ {
				if err := entry.ValidateParticipantCount(players); (err == nil) != (players%2 == 0) {
					t.Fatalf("players %d changed the native rule-8 parity gate: %v", players, err)
				}
				for _, seed := range seeds {
					options := CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: players, LargestTeamSize: 1}
					roll, err := entry.RollCompetitiveWallItems(options)
					if err != nil {
						t.Fatalf("players %d seed %08X: %v", players, seed, err)
					}
					if len(roll.ObjectiveItems) != 0 {
						t.Fatalf("box roll invented objective items: %+v", roll.ObjectiveItems)
					}
					total := 0
					for _, item := range roll.PendingItems {
						if item.Quantity <= 0 || !sceneelement.IsClientID(item.SceneID) || !sceneelement.IsDeterministicCompetitivePickup(sceneelement.ID(item.SceneID)) {
							t.Fatalf("invalid common box pickup: %+v", item)
						}
						total += int(item.Quantity)
					}
					lo, hi := itemdelivery.BoxTotalRange(players)
					if total < lo || total > hi || len(roll.FinalItems) != 0 || roll.WorkbookPlan == nil {
						t.Fatalf("players %d seed %08X generated %d pickups for %d hidden cells", players, seed, total, fixture.capacity)
					}
					minimum, maximum = min(minimum, total), max(maximum, total)
					repeat, err := entry.RollCompetitiveWallItems(options)
					if err != nil || !reflect.DeepEqual(roll, repeat) {
						t.Fatalf("players %d seed %08X is not deterministic: %v", players, seed, err)
					}
					ordinary := entry.RollFinalCompetitiveOrdinaryWallItems(seed, players, fixture.capacity, fixture.capacity/2)
					if !slices.Equal(roll.FinalItems, ordinary) {
						t.Fatalf("players %d seed %08X shared ordinary entry point differs", players, seed)
					}
				}
			}
			t.Logf("%s: capacity=%d players=1..%d seeds=%d generated=%d..%d sha256=%s", fixture.fileName, fixture.capacity, fixture.playerLimit, len(seeds), minimum, maximum, fixture.sha256)
		})
	}
}

func TestShippedBoxWallItemsRespectSyntheticHiddenCellCapacity(t *testing.T) {
	entry := boxWallItemTestCatalog(t).competitiveMaps[1401]
	// These are synthetic boundary cases across every possible v3 hidden-cell
	// count, not a claim about the installed box maps' layouts or capacities.
	for capacity := 0; capacity <= competitiveMapWidthV3*competitiveMapHeightV3; capacity++ {
		t.Run(fmt.Sprintf("cells_%d", capacity), func(t *testing.T) {
			entry.HiddenItemCells = competitiveTestCells(capacity)
			for participants := 1; participants <= 8; participants++ {
				for _, seed := range []uint32{1, 0x12345678, 0x89ABCDEF, 0xFFFFFFFF} {
					options := CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: participants, LargestTeamSize: 1}
					roll, err := entry.RollCompetitiveWallItems(options)
					if err != nil {
						t.Fatal(err)
					}
					if len(roll.ObjectiveItems) != 0 {
						t.Fatalf("box distribution invented objective items: %+v", roll.ObjectiveItems)
					}
					total := 0
					for _, item := range roll.PendingItems {
						if item.Quantity <= 0 || !sceneelement.IsClientID(item.SceneID) {
							t.Fatalf("invalid box wall pickup: %+v", item)
						}
						total += int(item.Quantity)
					}
					lo, hi := itemdelivery.BoxTotalRange(participants)
					if total < lo || total > hi || len(roll.FinalItems) != 0 || roll.WorkbookPlan == nil {
						t.Fatalf("players %d seed %08X generated %d pickups for %d hidden cells", participants, seed, total, capacity)
					}
					repeat, err := entry.RollCompetitiveWallItems(options)
					if err != nil || !reflect.DeepEqual(roll, repeat) {
						t.Fatalf("box wall roll is not deterministic: first=%+v repeat=%+v err=%v", roll, repeat, err)
					}
					ordinary := entry.RollFinalCompetitiveOrdinaryWallItems(seed, participants, capacity, capacity/2)
					if !slices.Equal(roll.FinalItems, ordinary) {
						t.Fatalf("shared ordinary entry point differs: roll=%+v ordinary=%+v", roll.FinalItems, ordinary)
					}
				}
			}
		})
	}
}

func TestShippedBoxWallItemFixLeavesEmptyModesUnchanged(t *testing.T) {
	catalog := boxWallItemTestCatalog(t)
	for _, mapID := range []uint32{701, 1301} {
		entry := catalog.competitiveMaps[mapID]
		entry.HiddenItemCells = competitiveTestCells(competitiveMapWidthV3 * competitiveMapHeightV3)
		roll, err := entry.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: 1, ParticipantCount: 2, LargestTeamSize: 1})
		if err != nil {
			t.Fatal(err)
		}
		if len(entry.WallItemRules) != 0 || len(roll.FinalItems) != 0 {
			t.Fatalf("map %d no longer has its empty wall-item mode default: rules=%+v roll=%+v", mapID, entry.WallItemRules, roll)
		}
	}
}

func boxWallItemTestCatalog(t *testing.T) *Catalog {
	t.Helper()
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	// Only selector metadata is synthesized here; item counts and probabilities
	// always come from the actual embedded server rules.
	catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{
		701:  {ID: 701, Family: "kick", NativeRule: 2, Rule: CompetitiveRuleKickBomb},
		1301: {ID: 1301, Family: "machine", NativeRule: 7, Rule: CompetitiveRuleMachine},
		1401: {ID: 1401, Family: "box", NativeRule: 8, Rule: CompetitiveRuleBox},
	}}
	families := rules.FamilyRules[:0]
	for _, rule := range rules.FamilyRules {
		if rule.Family == "kick" || rule.Family == "machine" || rule.Family == "box" {
			families = append(families, rule)
		}
	}
	rules.FamilyRules = families
	maps := rules.MapRules[:0]
	for _, rule := range rules.MapRules {
		if _, installed := catalog.competitiveMaps[rule.MapID]; installed {
			maps = append(maps, rule)
		}
	}
	rules.MapRules = maps
	if err := catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	return catalog
}
