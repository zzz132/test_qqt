package probe

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func footballTreasureTeamCases(rule uint32, free bool) []teamBalanceStartCase {
	unequal := free && rule == 2
	return []teamBalanceStartCase{
		{"1v1", []byte{1, 8}, false, true},
		{"2v2", []byte{1, 8, 1, 8}, false, true},
		{"3v3", []byte{1, 8, 1, 8, 1, 8}, false, true},
		{"4v4", []byte{1, 8, 1, 8, 1, 8, 1, 8}, false, true},
		{"5v1", []byte{1, 1, 1, 1, 1, 8}, false, unequal},
		{"2v1", []byte{1, 1, 8}, false, unequal},
		{"1v1v1", []byte{1, 4, 8}, false, free},
		{"2v2v2", []byte{1, 4, 8, 1, 4, 8}, false, free},
		{"2v2v1", []byte{1, 4, 8, 1, 4}, false, unequal},
		{"four_equal_teams", []byte{1, 4, 6, 8}, false, free},
		{"eight_equal_teams", []byte{1, 2, 3, 4, 5, 6, 7, 8}, false, free},
		{"one_color", []byte{1, 1, 1, 1}, false, false},
		{"random_5v1", []byte{1, 1, 1, 1, 1, 8}, true, true},
		{"random_one_color", []byte{1, 1, 1, 1}, true, true},
		{"random_odd", []byte{1, 1, 8}, true, false},
	}
}

func TestFootballTreasureAllMapTeamStarts(t *testing.T) {
	catalog := teamBalanceClientCatalog(t)
	seen := make(map[uint32]int)
	cases := 0
	for _, id := range catalog.CompetitiveIDs() {
		selected, ok := catalog.CompetitiveMap(id)
		if !ok || !selected.Selectable || (selected.NativeRule != 2 && selected.NativeRule != 5) || selected.RequiredItemField > 1 {
			continue
		}
		seen[selected.NativeRule]++
		for _, free := range []bool{false, true} {
			for _, tc := range footballTreasureTeamCases(selected.NativeRule, free) {
				if len(tc.teams) > int(selected.PlayerLimit) {
					continue
				}
				if tc.name == "one_color" && len(selected.BossCandidates) > 0 {
					continue
				} // Separately verify missing summon materials below.
				cases++
				t.Run(fmt.Sprintf("rule_%d/map_%d/free_%t/%s", selected.NativeRule, id, free, tc.name), func(t *testing.T) { testTeamBalanceStart(t, catalog, selected, tc, free, false) })
			}
		}
	}
	if seen[2] == 0 || seen[5] == 0 {
		t.Fatalf("missing maps: %v", seen)
	}
	t.Logf("verified %d start/admission scenarios; maps by rule: %v", cases, seen)
}

func TestFootballTreasureRandomMapTeamStarts(t *testing.T) {
	catalog := teamBalanceClientCatalog(t)
	for _, rule := range []uint32{2, 5} {
		var selected mapdata.CompetitiveMap
		for _, id := range catalog.CompetitiveIDs() {
			candidate, ok := catalog.CompetitiveMap(id)
			if ok && candidate.Selectable && candidate.NativeRule == rule && candidate.RequiredItemField == 0 && candidate.PlayerLimit == 8 {
				selected = candidate
				break
			}
		}
		if selected.ID == 0 {
			t.Fatalf("no eight-player map for rule %d", rule)
		}
		for _, free := range []bool{false, true} {
			for _, tc := range footballTreasureTeamCases(rule, free) {
				if tc.name == "one_color" {
					continue
				}
				t.Run(fmt.Sprintf("rule_%d/free_%t/%s", rule, free, tc.name), func(t *testing.T) { testTeamBalanceStart(t, catalog, selected, tc, free, true) })
			}
		}
	}
}

func TestFootballBossSingleCampRoomRules(t *testing.T) {
	catalog := teamBalanceClientCatalog(t)
	for _, mapID := range []uint32{701, 702} {
		for _, free := range []bool{false, true} {
			for _, tc := range []struct {
				name           string
				count          int
				mixed, missing bool
			}{
				{"two_same", 2, false, false}, {"three_same", 3, false, false}, {"five_same", 5, false, false},
				{"mixed_2v1", 3, true, false}, {"missing_material", 2, false, true},
			} {
				t.Run(fmt.Sprintf("map_%d/free_%t/%s", mapID, free, tc.name), func(t *testing.T) {
					server, owner, state, request := bossLimitParty(t, catalog, mapID, tc.count, tc.mixed)
					t.Cleanup(server.roomActors.close)
					t.Cleanup(server.roomReadyTimeouts.close)
					t.Cleanup(server.roomLobbyPushes.close)
					if !free {
						if _, err := state.UpdateProperties(owner.Profile.PlayerID, roomstate.Properties{}); err != nil {
							t.Fatal(err)
						}
					}
					if tc.missing {
						owner.Profile.Inventory = nil
						if err := server.playerStore.Save(t.Context(), owner.UIN, owner.Profile); err != nil {
							t.Fatal(err)
						}
					}
					profiles := map[uint16]game.PlayerProfile{owner.Profile.PlayerID: owner.Profile}
					for _, peer := range server.liveSessions {
						profiles[peer.Profile.PlayerID] = peer.Profile
					}
					want := !tc.missing && (!tc.mixed || free)
					if admitted := server.roomReadyCompetitiveAdmission(owner, state, state.Snapshot(), profiles); admitted != want {
						t.Fatalf("admission=%t want=%t", admitted, want)
					}
					before := state.Snapshot()
					inventory := append([]game.ItemInfo(nil), owner.Profile.Inventory...)
					result := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, owner, "football-teams", "local", "remote", request)
					if !want {
						if result.result != "qqt_start_game_rejected" || len(result.startFollowUp) != 0 || owner.CurrentGameID != 0 || len(server.competitiveBattles) != 0 || !reflect.DeepEqual(before, state.Snapshot()) || !reflect.DeepEqual(inventory, owner.Profile.Inventory) {
							t.Fatalf("rejected start changed state: %+v", result)
						}
						packet, err := game.InspectLocalPacket(result.response)
						wantResult := game.StartGameResultTeamInvalid
						if tc.missing {
							wantResult = game.StartGameResultItemRequired
						}
						if err != nil || len(packet.Payload) != 2 || binary.BigEndian.Uint16(packet.Payload) != wantResult {
							t.Fatalf("rejection=%+v %v", packet, err)
						}
						return
					}
					if result.result != "qqt_start_game_success" {
						t.Fatalf("start=%+v", result)
					}
					packet, err := game.InspectLocalPacket(result.followUp)
					if err != nil {
						t.Fatal(err)
					}
					begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
					if err != nil {
						t.Fatal(err)
					}
					teams := map[byte]int{}
					for _, p := range begin.Players {
						teams[p.TeamID]++
					}
					if tc.mixed {
						if len(result.startFollowUp) != 0 || len(teams) != 2 || server.competitiveBattles[begin.GameID].BossID() != "" || !reflect.DeepEqual(inventory, owner.Profile.Inventory) {
							t.Fatal("mixed football incorrectly activated Boss")
						}
					} else if len(teams) != 1 || len(result.startFollowUp) == 0 || len(begin.Players) != tc.count || server.competitiveBattles[begin.GameID].BossID() == "" {
						t.Fatal("single-camp Boss did not start")
					}
				})
			}
		}
	}
}

func TestFootballTreasureRoomRuleMessagesAndLobbyLoot(t *testing.T) {
	for _, tc := range []struct {
		rule  uint32
		multi bool
		text  string
	}{
		{2, false, "标准规则下必须分为两队"}, {5, false, "标准规则下必须分为两队"}, {5, true, "所有队伍人数必须相等；允许多队"},
	} {
		err := &mapdata.NativeTeamLayoutError{NativeRule: tc.rule, AllowMultipleTeams: tc.multi, TeamSizes: map[byte]int{1: 2, 2: 1}}
		got := classifyStartGameRejection(err)
		if got.ResultID != game.StartGameResultTeamInvalid || !strings.Contains(got.Message, tc.text) {
			t.Fatalf("wrong notice: %+v", got)
		}
	}
	// Lobby loot's existing one-player-per-team rule is not a treasure PvP room.
	participants := []match.CompetitiveParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 2}, {PlayerID: 3, TeamID: 3}}
	snapshot := roomstate.Snapshot{Settings: roomstate.MatchSettings{GameType: roomstate.GameTypeCompetitiveLoot}}
	for _, rule := range []uint32{2, 5} {
		if err := validateCompetitiveRoomParticipantTeams(mapdata.CompetitiveMap{NativeRule: rule}, participants, snapshot, false); err != nil {
			t.Fatal(err)
		}
	}
}
