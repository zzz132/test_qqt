package probe

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/mapdata"
)

func TestQQT1Water11DropWireIndependentOfPartySize(t *testing.T) {
	candidate, ok := mapdata.LookupCompetitiveBossCandidate("sailor")
	if !ok {
		t.Fatal("missing sailor")
	}
	server := &Server{config: Config{CompetitiveBossRewards: map[string][]CompetitiveBossRewardConfig{
		"sailor": {
			{ItemID: uint32(sceneelement.Experience20), ItemCount: 3},
			{ItemID: 451, ItemCount: 2},
			{ItemID: 450, ItemCount: 1, ChancePercent: 20},
		},
	}}}
	activation := competitiveMatchActivation{MapID: 11, Candidate: candidate, Active: true}
	// Fixed seeds cover configured independent chance rolls and rare pet rolls.
	// Compare the bytes delivered to the client, including both drop pools.
	for seed := uint32(0); seed < 10000; seed++ {
		one, enabled, err := server.competitiveBossStartData(activation, seed, 1)
		if err != nil || !enabled {
			t.Fatalf("single-player seed %d: %v", seed, err)
		}
		want, err := one.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		for players := 2; players <= competitiveBossMaxParticipants; players++ {
			many, enabled, err := server.competitiveBossStartData(activation, seed, players)
			if err != nil || !enabled {
				t.Fatalf("party %d seed %d: %v", players, seed, err)
			}
			got, err := many.MarshalNetworkBinary()
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("Water11 drops change with party size %d seed %d: one=%+v many=%+v err=%v", players, seed, one, many, err)
			}
		}
	}
}

func TestQQT1Water11FixedQuantityDoesNotChangeOtherSailorMap(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "server-directory-local-ui.json"))
	if err != nil {
		t.Fatal(err)
	}
	var shipped Config
	if err = json.Unmarshal(data, &shipped); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		name   string
		config Config
	}{{"empty_config", Config{}}, {"shipped_config", shipped}} {
		t.Run(fixture.name, func(t *testing.T) {
			server := &Server{config: fixture.config}
			beforeConfig, err := json.Marshal(server.config.CompetitiveBossRewards)
			if err != nil {
				t.Fatal(err)
			}
			beforeCandidates, err := json.Marshal(mapdata.LookupCompetitiveBossCandidates(11))
			if err != nil {
				t.Fatal(err)
			}
			// Alternate maps and repeat to catch state leaking between calls.
			for _, mapID := range []uint32{11, 124, 11, 124} {
				for players := 1; players <= competitiveBossMaxParticipants; players++ {
					inventory, err := server.competitiveBossRewardItems(mapID, "sailor", 1, players)
					if err != nil {
						t.Fatal(err)
					}
					wantCoins, wantExperience := uint16(6*players), uint16(6*players)
					if mapID == 11 {
						// The shared Water11 pool retains six XP pickups. Only its
						// six original sugar pickups were halved by the later policy.
						wantCoins, wantExperience = 3, 6
					}
					seen := 0
					for _, item := range inventory.OutfitItems {
						var want uint16
						switch item.ItemID {
						case uint32(sceneelement.SugarCoin100):
							want = wantCoins
						case uint32(sceneelement.Experience50):
							want = wantExperience
						default:
							continue
						}
						seen++
						if item.ItemCount != want {
							t.Fatalf("map %d party %d item %+v, want %d", mapID, players, item, want)
						}
					}
					if seen != 2 {
						t.Fatalf("map %d lost canonical drops", mapID)
					}
				}
			}
			afterConfig, err := json.Marshal(server.config.CompetitiveBossRewards)
			if err != nil || !bytes.Equal(beforeConfig, afterConfig) {
				t.Fatalf("reward producer mutated its configured slices: %v", err)
			}
			afterCandidates, err := json.Marshal(mapdata.LookupCompetitiveBossCandidates(11))
			if err != nil || !bytes.Equal(beforeCandidates, afterCandidates) {
				t.Fatalf("reward producer mutated global candidate state: %v", err)
			}
		})
	}
}
