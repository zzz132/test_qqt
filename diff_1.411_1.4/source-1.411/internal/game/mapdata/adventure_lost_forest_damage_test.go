package mapdata

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestLostForestClientDataMatchesServerAndMetadata(t *testing.T) {
	assets := filepath.Join("..", "..", "..", "assets", "adventure", "lost-forest")
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(assets, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var metadata struct {
		Maps []struct {
			MapID       uint32 `json:"new_map_id"`
			BaseCourage uint32 `json:"base_courage_sum"`
			Width       uint32 `json:"width"`
			Height      uint32 `json:"height"`
			MapFile     string `json:"map_file"`
			PlayerAreas []struct {
				Field          string   `json:"field"`
				MonsterBounds  [4]int   `json:"monster_bounds"`
				OriginalBounds [4]int   `json:"original_player_bounds"`
				PlayerBounds   [4]int   `json:"player_bounds"`
				NPCIDs         []uint16 `json:"npc_ids"`
			} `json:"player_areas"`
		} `json:"maps"`
		NPCs []struct {
			MapID          uint32            `json:"new_map_id"`
			ID             uint16            `json:"new_npc_id"`
			Node           string            `json:"npc_node"`
			Name           string            `json:"name"`
			BaseCourage    uint32            `json:"base_courage"`
			CurrentDamage  uint32            `json:"current_damage"`
			PreviousDamage uint32            `json:"damage_before_20261004"`
			Attributes     map[string]string `json:"original_attributes"`
		} `json:"npcs"`
		DamageBalance struct {
			Min       uint32 `json:"range_min_inclusive"`
			Max       uint32 `json:"range_max_inclusive"`
			Reduction uint32 `json:"reduction_percent"`
			Rounding  string `json:"rounding"`
			Changed   uint32 `json:"changed_npcs"`
		} `json:"damage_balance"`
		DamageFollowup struct {
			Reduction uint32 `json:"reduction_percent"`
			Rounding  string `json:"rounding"`
			Changed   uint32 `json:"changed_npcs"`
			Input     string `json:"input"`
			RangeMin  uint32 `json:"range_min_inclusive"`
			RangeMax  uint32 `json:"range_max_inclusive"`
		} `json:"damage_balance_followup"`
		PlayerAreaAdjustment struct {
			MarginCells   int `json:"margin_cells"`
			ChangedFields int `json:"changed_fields"`
		} `json:"player_area_adjustment"`
	}
	if err := json.Unmarshal(read("id_map.json"), &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata.Maps) != 5 || len(metadata.NPCs) != 51 {
		t.Fatal("Lost Forest metadata must contain five stages and 51 NPCs")
	}
	if balance := metadata.DamageBalance; balance.Min != 400 || balance.Max != 2500 ||
		balance.Reduction != 75 || balance.Rounding != "floor_to_100" || balance.Changed != 27 {
		t.Fatalf("damage metadata does not match the agreed rule: %+v", balance)
	}
	if areas := metadata.PlayerAreaAdjustment; areas.MarginCells != 0 || areas.ChangedFields != 15 {
		t.Fatalf("player-area metadata does not match the agreed rule: %+v", areas)
	}
	if balance := metadata.DamageFollowup; balance.RangeMin != 2500 || balance.RangeMax != 4500 ||
		balance.Reduction != 80 || balance.Rounding != "floor_to_100" || balance.Changed != 3 ||
		balance.Input != "current_damage_after_20261003_balance" {
		t.Fatalf("follow-up damage rule differs: %+v", balance)
	}
	rules := loadLostForestRules(t)
	for _, want := range []struct {
		mapID, nextMap, count, courage, changed, followup uint32
		firstNPC                                          uint16
	}{
		{1800, 1801, 12, 6051, 2, 0, 31040},
		{1801, 1802, 9, 5282, 2, 1, 31001},
		{1802, 1803, 11, 21185, 9, 1, 31010},
		{1803, 1804, 11, 42758, 9, 0, 31021},
		{1804, 0, 8, 61778, 5, 1, 31032},
	} {
		t.Run(fmt.Sprint(want.mapID), func(t *testing.T) {
			source := read(fmt.Sprintf("xml/battlefield_map%d.xml", want.mapID))
			// Restore the client's CRLF bytes regardless of Git checkout endings.
			source = bytes.ReplaceAll(bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
			encoded := read(fmt.Sprintf("config/battlefield_map%d.dat", want.mapID))
			if len(encoded) < 2 {
				t.Fatal("battlefield DAT is truncated")
			}
			// Undo the client's backward XOR chain before inflating the GBK XML.
			encoded[len(encoded)-1] ^= encoded[0]
			for i := len(encoded) - 2; i >= 0; i-- {
				encoded[i] ^= encoded[i+1]
			}
			stream, err := zlib.NewReader(bytes.NewReader(encoded))
			if err != nil {
				t.Fatal(err)
			}
			expanded, err := io.ReadAll(stream)
			closeErr := stream.Close()
			if err != nil || closeErr != nil {
				t.Fatalf("inflate DAT: %v, close: %v", err, closeErr)
			}
			if !bytes.Equal(expanded, source) {
				t.Fatal("DAT does not contain the checked-in XML bytes")
			}
			var battlefield struct {
				Map struct {
					ContinueID uint32 `xml:"ContinueID,attr"`
					NextMap    uint32 `xml:"NextMapIndex,attr"`
					Fields     struct {
						Count int `xml:"BattleNum,attr"`
						Nodes []struct {
							XMLName xml.Name
							X       int `xml:"ox,attr"`
							Y       int `xml:"oy,attr"`
							Width   int `xml:"w,attr"`
							Height  int `xml:"h,attr"`
						} `xml:",any"`
					} `xml:"BattleFields"`
					NPCs struct {
						Count uint32 `xml:"NPCNum,attr"`
						Nodes []struct {
							XMLName xml.Name
							Info    struct {
								ID      uint16 `xml:"NPCID,attr"`
								Name    string `xml:"NickName,attr"`
								Health  uint32 `xml:"HP,attr"`
								Damage  uint32 `xml:"Harm,attr"`
								Defense uint32 `xml:"Defense,attr"`
								Speed   uint32 `xml:"Speed,attr"`
								IsBoss  bool   `xml:"IsBoss,attr"`
							} `xml:"NPCInfo"`
							Bounds struct {
								Left   int `xml:"BeginCol,attr"`
								Top    int `xml:"BeginRow,attr"`
								Right  int `xml:"EndCol,attr"`
								Bottom int `xml:"EndRow,attr"`
							} `xml:"NPCBounds"`
						} `xml:",any"`
					} `xml:"NPCs"`
				} `xml:"map"`
			}
			decoder := xml.NewDecoder(bytes.NewReader(source))
			decoder.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
				switch strings.ToLower(label) {
				case "gb2312", "gbk":
					return simplifiedchinese.GBK.NewDecoder().Reader(input), nil
				default:
					return nil, fmt.Errorf("unsupported battlefield encoding %q", label)
				}
			}
			if err := decoder.Decode(&battlefield); err != nil {
				t.Fatal(err)
			}
			if battlefield.Map.ContinueID != 13 || battlefield.Map.NextMap != want.nextMap ||
				battlefield.Map.NPCs.Count != want.count || len(battlefield.Map.NPCs.Nodes) != int(want.count) {
				t.Fatalf("route, next map or NPC count changed: %+v", battlefield.Map)
			}
			stage, ok := rules.Stage(want.mapID)
			if !ok || stage.ExpectedNPCDeaths != want.count || len(stage.NPCDropGroups) != int(want.count) {
				t.Fatal("server rules have the wrong NPC count")
			}
			var total, changed, followup uint32
			for index, node := range battlefield.Map.NPCs.Nodes {
				npc := node.Info
				if npc.ID != want.firstNPC+uint16(index) || node.XMLName.Local != fmt.Sprintf("NPC%d", index+1) {
					t.Fatalf("NPC mapping changed: %s %+v", node.XMLName.Local, npc)
				}
				combat := AdventureNPCCombat{Health: npc.Health, Damage: npc.Damage, Defense: npc.Defense, Speed: npc.Speed, IsBoss: npc.IsBoss}
				courage := combat.Courage()
				total += courage
				groups := 0
				for _, group := range stage.NPCDropGroups {
					if group.BossID != npc.ID {
						continue
					}
					groups++
					if group.BossCount != 1 || len(group.CombatProfiles) != 1 || group.CombatProfiles[0].Count != 1 ||
						group.CombatProfiles[0].AdventureNPCCombat != combat || group.Courage() != courage {
						t.Fatalf("NPC %d server combat differs from XML: %+v, want %+v", npc.ID, group, combat)
					}
				}
				entries := 0
				for _, entry := range metadata.NPCs {
					if entry.MapID != want.mapID || entry.ID != npc.ID {
						continue
					}
					entries++
					if entry.Node != node.XMLName.Local || entry.Name != npc.Name || entry.BaseCourage != courage || entry.CurrentDamage != npc.Damage {
						t.Fatalf("NPC %d metadata differs from XML: %+v", npc.ID, entry)
					}
					oldDamage, err := strconv.ParseUint(entry.Attributes["Harm"], 10, 32)
					if err != nil {
						t.Fatal(err)
					}
					wantDamage := uint32(oldDamage)
					if oldDamage >= 400 && oldDamage <= 2500 {
						wantDamage = uint32(oldDamage / 4 / 100 * 100)
						changed++
						oldCombat := combat
						oldCombat.Damage = uint32(oldDamage)
						oldGroup := AdventureNPCDropGroup{BossCount: 1, CombatProfiles: []AdventureNPCCombatProfile{{Count: 1, AdventureNPCCombat: oldCombat}}}
						newGroup := AdventureNPCDropGroup{BossCount: 1, CombatProfiles: []AdventureNPCCombatProfile{{Count: 1, AdventureNPCCombat: combat}}}
						if scaleAdventureDropChance(oldGroup.materialBonusChance(rules.NormalNPCMaterialBonus), stage.DropRateMultiplier) !=
							scaleAdventureDropChance(newGroup.materialBonusChance(rules.NormalNPCMaterialBonus), stage.DropRateMultiplier) {
							t.Fatalf("NPC %d extra-material chance changed", npc.ID)
						}
					}
					if wantDamage >= 2500 && wantDamage <= 4500 {
						if entry.PreviousDamage != wantDamage {
							t.Fatalf("NPC %d previous damage = %d, want %d", npc.ID, entry.PreviousDamage, wantDamage)
						}
						wantDamage = wantDamage / 500 * 100
						followup++
					} else if entry.PreviousDamage != 0 {
						t.Fatalf("NPC %d outside follow-up range unexpectedly marked changed", npc.ID)
					}
					// Latest rule preserves the original attack above 4000;
					// earlier reduction fields remain historical metadata.
					if oldDamage > 4000 {
						wantDamage = uint32(oldDamage)
					}
					if npc.ID == 31004 {
						wantDamage = 4500
					}
					if npc.ID == 31006 {
						wantDamage = 2500
					}
					if npc.Damage != wantDamage {
						t.Errorf("NPC %d damage = %d, original %d requires %d", npc.ID, npc.Damage, oldDamage, wantDamage)
					}
					boss := uint32(0)
					if npc.IsBoss {
						boss = 1
					}
					for key, value := range map[string]uint32{"HP": npc.Health, "Defense": npc.Defense, "Speed": npc.Speed, "IsBoss": boss} {
						wantAttribute := entry.Attributes[key]
						if npc.ID == 31035 && key == "Speed" {
							wantAttribute = "2"
						}
						if wantAttribute != fmt.Sprint(value) {
							t.Errorf("NPC %d metadata %s = %q, want %d", npc.ID, key, entry.Attributes[key], value)
						}
					}
				}
				if groups != 1 || entries != 1 {
					t.Fatalf("NPC %d has %d server groups and %d metadata entries, want one each", npc.ID, groups, entries)
				}
			}
			if followup != want.followup {
				t.Fatalf("follow-up NPC count = %d, want %d", followup, want.followup)
			}
			if total != want.courage || changed != want.changed {
				t.Fatalf("base courage = %d, changed NPCs = %d; want %d and %d", total, changed, want.courage, want.changed)
			}
			maps := 0
			for _, entry := range metadata.Maps {
				if entry.MapID == want.mapID {
					maps++
					if entry.BaseCourage != total {
						t.Errorf("metadata base courage = %d, want %d", entry.BaseCourage, total)
					}
					_, width, height, err := competitiveMapGeometry(read("map/" + entry.MapFile))
					if err != nil || width != entry.Width || height != entry.Height {
						t.Fatalf("map dimensions do not match metadata: %dx%d, %v", width, height, err)
					}
					fields := battlefield.Map.Fields
					wantFieldCount := map[uint32]int{1800: 4, 1801: 3, 1802: 3, 1803: 2, 1804: 3}[want.mapID]
					if fields.Count != wantFieldCount || len(fields.Nodes) != wantFieldCount || len(entry.PlayerAreas) != wantFieldCount {
						t.Fatal("player area count changed")
					}
					seen := make(map[uint16]bool)
					for i, area := range entry.PlayerAreas {
						field := fields.Nodes[i]
						bounds := [4]int{field.X, field.Y, field.Width, field.Height}
						monster := area.MonsterBounds
						wantBounds := area.OriginalBounds
						if field.XMLName.Local != fmt.Sprintf("Field%d", i+1) || area.Field != field.XMLName.Local ||
							bounds != area.PlayerBounds || bounds != wantBounds || field.Width <= 0 || field.Height <= 0 ||
							field.X < 0 || field.Y < 0 || field.X+field.Width > int(width) || field.Y+field.Height > int(height) {
							t.Fatalf("invalid restored player area %s: %+v, want %+v", area.Field, bounds, wantBounds)
						}
						if len(area.NPCIDs) == 0 {
							t.Fatalf("player area %s has no associated monsters", area.Field)
						}
						for _, id := range area.NPCIDs {
							if seen[id] {
								t.Fatalf("NPC %d belongs to more than one monster area", id)
							}
							found := false
							for _, node := range battlefield.Map.NPCs.Nodes {
								if node.Info.ID != id {
									continue
								}
								found = true
								b := node.Bounds
								if actual := [4]int{b.Left, b.Top, b.Right - b.Left + 1, b.Bottom - b.Top + 1}; actual != monster {
									t.Fatalf("NPC %d monster area changed: %+v, want %+v", id, actual, monster)
								}
							}
							if !found {
								t.Fatalf("unknown NPC %d in player-area metadata", id)
							}
							seen[id] = true
						}
					}
					if len(seen) != int(want.count) {
						t.Fatal("player-area metadata omitted NPCs")
					}
				}
			}
			if maps != 1 {
				t.Fatalf("map %d has %d metadata entries, want one", want.mapID, maps)
			}
		})
	}
}
