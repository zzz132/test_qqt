package probe

import (
	"fmt"
	"io"
	"os"
	"slices"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestBossMaxStatsLiveGameBeginWire(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("QQT_TEST_CLIENT_ROOT required for packaged maps")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := mapdata.LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err = catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	server := &Server{logWriter: io.Discard}
	session := &connectionSession{RoomID: 1, CurrentGameID: 19}
	for _, id := range []uint32{11, 12, 102, 104, 124, 411, 510, 511, 512, 513} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			entry, ok := catalog.CompetitiveMap(id)
			if !ok || len(entry.BossCandidates) == 0 {
				t.Fatalf("missing eligible BOSS map %d", id)
			}
			for _, players := range []int{1, 2, 5} {
				participants := make([]match.CompetitiveParticipant, players)
				for i := range participants {
					participants[i] = match.CompetitiveParticipant{PlayerID: uint16(i + 1), RoleID: 7, TeamID: 1}
				}
				begin, err := server.newCompetitiveGameData(session, entry, roomstate.CompetitiveFieldNoItem, 1, participants, true)
				if err != nil {
					t.Fatal(err)
				}
				wire, err := begin.MarshalLengthPrefixedNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				decoded, err := game.ParseLengthPrefixedGameBeginDataNetwork(wire)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(begin.NewItems, decoded.NewItems) || !slices.Equal(begin.Items, decoded.Items) {
					t.Fatal("wire changed hidden or pending item quantities")
				}
				counts := map[uint32]int{}
				for _, group := range [][]game.GameItemType{decoded.NewItems, decoded.Items} {
					for _, item := range group {
						counts[item.ItemID] += int(item.Quantity)
					}
				}
				if (id == 11 || id == 12 || id == 411) && (counts[24] < 2 || counts[24] > 3) {
					t.Fatalf("map %d players %d game-begin forks=%d, want 2..3", id, players, counts[24])
				}
				for _, scene := range []uint32{6, 7, 8} {
					if counts[scene] < 3 || counts[scene] > 7 {
						t.Fatalf("game-begin scene %d = %d, want 3..7", scene, counts[scene])
					}
				}
				roll, err := entry.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{ItemSeed: begin.ItemSeed, ParticipantCount: players, LargestTeamSize: players, BossActive: true})
				if err != nil || !slices.Equal(decoded.Items, mergeCompetitiveSceneItems(roll.PendingItems)) || !slices.Equal(decoded.NewItems, mergeCompetitiveSceneItems(roll.FinalItems)) {
					t.Fatal("game-begin disagrees with the deterministic plan")
				}
			}
		})
	}
}
