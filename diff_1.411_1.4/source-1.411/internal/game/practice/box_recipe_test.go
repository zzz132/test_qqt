package practice

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"slices"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/mapdata"
)

// Original maps are opt-in, read-only fixtures, never repository content.
// An explicitly supplied but incomplete client must fail rather than skip.
func TestBoxPracticeRecipesAgainstOriginalClient(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("set QQT_TEST_CLIENT_ROOT to the extracted original client")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := mapdata.LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	boxIDs := make([]uint32, 0, 9)
	for _, id := range catalog.AllCompetitiveIDs() {
		entry, _ := catalog.CompetitiveMapMetadata(id)
		if entry.NativeRule == 8 {
			boxIDs = append(boxIDs, id)
		}
	}
	if !slices.Equal(boxIDs, []uint32{1401, 1402, 1403, 1404, 1405, 1406, 1407, 1408, 1409}) {
		t.Fatalf("original box map IDs = %v, want 1401..1409", boxIDs)
	}
	capacities := []int{92, 55, 82, 85, 93, 108, 70, 65, 83}
	limits := []byte{8, 8, 8, 8, 6, 6, 8, 8, 8}
	seeds := []uint32{0x12345678, 0x89ABCDEF, 0xFFFFFFFF}
	for seed := uint32(1); seed <= 32; seed++ {
		seeds = append(seeds, seed)
	}
	for index, id := range boxIDs {
		t.Run(fmt.Sprintf("map_%d", id), func(t *testing.T) {
			entry, ok := catalog.CompetitiveMap(id)
			fileName := fmt.Sprintf("box%02d_%d.map", index+1, limits[index])
			if !ok || entry.Family != "box" || entry.Rule != mapdata.CompetitiveRuleBox ||
				entry.FileName != fileName || entry.PlayerLimit != limits[index] || len(entry.HiddenItemCells) != capacities[index] {
				t.Fatalf("unexpected original box map %d: file=%s players=%d cells=%d", id, entry.FileName, entry.PlayerLimit, len(entry.HiddenItemCells))
			}
			if len(entry.AppliedWallItemOverrides) != 1 || entry.AppliedWallItemOverrides[0].ID != "mode-box-v1" ||
				entry.AppliedWallItemOverrides[0].DistributionID != "box-pickups-v1" {
				t.Fatalf("box map is missing its staged pickup pool: %+v", entry.AppliedWallItemOverrides)
			}
			minimum, maximum := capacities[index]+1, 0
			for _, seed := range seeds {
				var output bytes.Buffer
				if err := WriteRecipe(&output, entry, seed); err != nil {
					t.Fatalf("seed %08X: %v", seed, err)
				}
				data := output.Bytes()
				if len(data) < 152 {
					t.Fatalf("seed %08X: truncated recipe (%d bytes)", seed, len(data))
				}
				digest := mapdata.DefaultCompetitiveMapRulesDigest()
				if string(data[:4]) != "QPR1" || binary.LittleEndian.Uint32(data[4:8]) != Version ||
					binary.LittleEndian.Uint32(data[8:12]) != id || binary.LittleEndian.Uint32(data[12:16]) != 8 ||
					binary.LittleEndian.Uint32(data[16:20]) != seed || !bytes.Equal(data[20:52], entry.MapHash[:]) ||
					!bytes.Equal(data[52:84], digest[:]) || string(bytes.TrimRight(data[84:148], "\x00")) != fileName {
					t.Fatalf("seed %08X: recipe header differs from selected map, rules or seed", seed)
				}
				count := int(binary.LittleEndian.Uint16(data[148:150]))
				objectives := int(binary.LittleEndian.Uint16(data[150:152]))
				if count == 0 || count > 100 || objectives != 0 || len(entry.ObjectiveCells) != 0 || len(data) != 152+6*count {
					t.Fatalf("seed %08X: invalid box recipe size/counts: bytes=%d items=%d objectives=%d", seed, len(data), count, objectives)
				}
				got := make([]mapdata.CompetitiveWallItem, count)
				total := 0
				for i := range got {
					offset := 152 + 6*i
					got[i] = mapdata.CompetitiveWallItem{
						SceneID:  binary.LittleEndian.Uint32(data[offset : offset+4]),
						Quantity: int16(binary.LittleEndian.Uint16(data[offset+4 : offset+6])),
					}
					if got[i].Quantity <= 0 || !sceneelement.IsClientID(got[i].SceneID) ||
						!sceneelement.IsDeterministicCompetitivePickup(sceneelement.ID(got[i].SceneID)) {
						t.Fatalf("seed %08X: invalid serialized box pickup: %+v", seed, got[i])
					}
					total += int(got[i].Quantity)
				}
				if total < 8 || total > 14 {
					t.Fatalf("seed %08X: recipe contains %d pickups for %d hidden cells", seed, total, capacities[index])
				}
				want, err := entry.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{
					ItemSeed: seed, ParticipantCount: 1, LargestTeamSize: 1, BossActive: false,
				})
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(got, want.PendingItems) || len(want.FinalItems) != 0 {
					t.Fatalf("seed %08X: serialized practice pickups = %+v, want staged roll %+v", seed, got, want.PendingItems)
				}
				var repeated bytes.Buffer
				if err := WriteRecipe(&repeated, entry, seed); err != nil || !bytes.Equal(data, repeated.Bytes()) {
					t.Fatalf("seed %08X: recipe is not deterministic: %v", seed, err)
				}
				minimum, maximum = min(minimum, total), max(maximum, total)
			}
			t.Logf("%s: %d single-player recipes, pickups=%d..%d, hidden cells=%d", fileName, len(seeds), minimum, maximum, capacities[index])
		})
	}
}
