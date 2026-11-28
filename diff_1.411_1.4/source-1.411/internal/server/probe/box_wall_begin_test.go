package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"slices"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Exercises the live data producer and complete GAME_BEGIN packet, with the
// original maps kept outside the repository. No native client is executed.
func TestBoxWallItemsGameBeginAgainstOriginalClient(t *testing.T) {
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
				t.Fatalf("box map is missing the dedicated box pool: %+v", entry.AppliedWallItemOverrides)
			}
			// Rule 8 accepts even populations. Cover every supported count,
			// including the six-player limits on box05 and box06.
			for count := 2; count <= int(entry.PlayerLimit); count += 2 {
				t.Run(fmt.Sprintf("players_%d", count), func(t *testing.T) {
					participants := make([]match.CompetitiveParticipant, count)
					for i := range participants {
						participants[i] = match.CompetitiveParticipant{PlayerID: uint16(i + 1), RoleID: 7, TeamID: byte(i%2 + 1)}
					}
					server := &Server{}
					session := &connectionSession{UIN: 1_000_001, CurrentGameID: 99, Profile: game.DefaultPlayerProfile()}
					payload := make([]byte, 8)
					binary.BigEndian.PutUint32(payload[:4], session.UIN)
					binary.BigEndian.PutUint32(payload[4:], 1)
					request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, session.UIN, payload)
					minimum, maximum := capacities[index]+1, 0
					for round := 0; round < 8; round++ {
						data, err := server.newCompetitiveGameData(session, entry, roomstate.CompetitiveFieldNoItem, 1, participants, false)
						if err != nil {
							t.Fatal(err)
						}
						packet, err := game.BuildLocalGameBegin(request, data)
						if err != nil {
							t.Fatal(err)
						}
						inspection, err := game.InspectLocalPacket(packet)
						if err != nil {
							t.Fatal(err)
						}
						if inspection.Command != game.GameBeginNotifyCommand {
							t.Fatalf("packet command = %04X, want GAME_BEGIN", inspection.Command)
						}
						begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(inspection.Payload)
						if err != nil {
							t.Fatal(err)
						}
						if begin.GameID != session.CurrentGameID || begin.MapID != id || begin.MapHash != entry.MapHash ||
							begin.ItemSeed == 0 || begin.ItemSeed != data.ItemSeed || begin.SpawnSeed == 0 || begin.SpawnSeed != data.SpawnSeed ||
							begin.ArbitratorPlayerID != 1 || len(begin.Players) != count || len(begin.Items) != 6 || len(begin.NewItems) != 0 || begin.GameTime != 240000 {
							t.Fatalf("GAME_BEGIN changed the selected map, seeds or population: %+v", begin)
						}
						for i, player := range begin.Players {
							if player.PlayerID != participants[i].PlayerID || player.RoleID != participants[i].RoleID ||
								player.TeamID != participants[i].TeamID || len(player.NewItems) != 0 {
								t.Fatalf("GAME_BEGIN player %d differs from participant: %+v", i, player)
							}
						}
						// Use the captured live seed rather than replacing production
						// entropy. Recompute with the exact map and roster options.
						roll, err := entry.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{
							ItemSeed: begin.ItemSeed, ParticipantCount: count, LargestTeamSize: count / 2, BossActive: false,
						})
						if err != nil {
							t.Fatal(err)
						}
						want := make([]game.GameItemType, len(roll.PendingItems))
						for i, item := range roll.PendingItems {
							want[i] = game.GameItemType{ItemID: item.SceneID, Quantity: item.Quantity}
						}
						if len(want) == 0 || !slices.Equal(begin.Items, want) || !slices.Equal(begin.Items, data.Items) {
							t.Fatalf("seed %08X: GAME_BEGIN pickups = %+v, want server roll %+v", begin.ItemSeed, begin.NewItems, want)
						}
						total := 0
						for _, item := range begin.Items {
							if item.Quantity <= 0 || !sceneelement.IsClientID(item.ItemID) ||
								!sceneelement.IsDeterministicCompetitivePickup(sceneelement.ID(item.ItemID)) {
								t.Fatalf("seed %08X: invalid serialized box pickup: %+v", begin.ItemSeed, item)
							}
							total += int(item.Quantity)
						}
						lo, hi := itemdelivery.BoxTotalRange(count)
						if total < lo || total > hi || len(roll.ObjectiveItems) != 0 {
							t.Fatalf("seed %08X: GAME_BEGIN contains %d pickups for %d hidden cells, objectives=%v", begin.ItemSeed, total, capacities[index], roll.ObjectiveItems)
						}
						roundTrip, err := begin.MarshalLengthPrefixedNetworkBinary()
						if err != nil || !bytes.Equal(roundTrip, inspection.Payload) {
							t.Fatalf("seed %08X: GAME_BEGIN payload did not round-trip: %v", begin.ItemSeed, err)
						}
						minimum, maximum = min(minimum, total), max(maximum, total)
					}
					t.Logf("%s: 8 GAME_BEGIN round-trips, players=%d, pickups=%d..%d, hidden cells=%d", fileName, count, minimum, maximum, capacities[index])
				})
			}
		})
	}
}
