package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func teamBalanceClientCatalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "runtime", "client-patched")
		if _, err := os.Stat(root); err != nil {
			t.Skip("set QQT_TEST_CLIENT_ROOT to run real-map team-balance integration")
		}
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

type teamBalanceStartCase struct {
	name        string
	teams       []byte
	randomTeams bool
	start       bool
}

// Exercises the production START_GAME handler and readiness admission on every
// installed selectable map in the four equal-team modes, including item field.
func TestBalancedCompetitiveModesStart(t *testing.T) {
	catalog := teamBalanceClientCatalog(t)
	maps, cases := 0, 0
	seen := make(map[uint32]int)
	for _, id := range catalog.CompetitiveIDs() {
		selected, ok := catalog.CompetitiveMap(id)
		spec, _ := mapdata.LookupCompetitiveRuleByNativeID(selected.NativeRule)
		if !ok || !selected.Selectable || !spec.BalancedTeams || selected.RequiredItemField > 1 {
			continue
		}
		maps++
		seen[selected.NativeRule]++
		for _, tc := range []teamBalanceStartCase{
			{"1v1", []byte{1, 8}, false, true},
			{"2v2", []byte{1, 8, 1, 8}, false, true},
			{"3v3", []byte{1, 8, 1, 8, 1, 8}, false, true},
			{"4v4", []byte{1, 8, 1, 8, 1, 8, 1, 8}, false, true},
			{"3v1", []byte{1, 1, 1, 8}, false, false},
			{"4v2", []byte{1, 1, 1, 1, 8, 8}, false, false},
			{"5v1", []byte{1, 1, 1, 1, 1, 8}, false, false},
			{"6v2", []byte{1, 1, 1, 1, 1, 1, 8, 8}, false, false},
			{"7v1", []byte{1, 1, 1, 1, 1, 1, 1, 8}, false, false},
			{"one_color", []byte{1, 1, 1, 1}, false, false},
			{"three_equal_teams", []byte{1, 2, 3, 1, 2, 3}, false, false},
			{"four_equal_teams", []byte{1, 2, 3, 4}, false, false},
			{"odd", []byte{1, 1, 8}, false, false},
			{"random_5v1", []byte{1, 1, 1, 1, 1, 2}, true, true},
			{"random_same_color", []byte{1, 1, 1, 1}, true, true},
			{"random_odd", []byte{1, 1, 2}, true, false},
		} {
			if len(tc.teams) > int(selected.PlayerLimit) {
				continue
			}
			for _, free := range []bool{false, true} {
				cases++
				t.Run(fmt.Sprintf("rule_%d/map_%d/free_%t/%s", selected.NativeRule, id, free, tc.name), func(t *testing.T) {
					testTeamBalanceStart(t, catalog, selected, tc, free, false)
				})
			}
		}
	}
	for _, rule := range []uint32{3, 6, 7, 8, 13} {
		if seen[rule] == 0 {
			t.Fatalf("no selectable real maps for rule %d", rule)
		}
	}
	t.Logf("verified %d real maps, %d start/admission scenarios; maps by rule: %v", maps, cases, seen)
}

func TestBalancedCompetitiveModesRandomMapStart(t *testing.T) {
	catalog := teamBalanceClientCatalog(t)
	for _, rule := range []uint32{3, 6, 7, 8, 13} {
		var selected mapdata.CompetitiveMap
		for _, id := range catalog.CompetitiveIDs() {
			candidate, ok := catalog.CompetitiveMap(id)
			if ok && candidate.Selectable && candidate.NativeRule == rule && candidate.RequiredItemField == 0 && candidate.PlayerLimit >= 6 {
				selected = candidate
				break
			}
		}
		if selected.ID == 0 {
			t.Fatalf("no six-player map for rule %d", rule)
		}
		for _, tc := range []teamBalanceStartCase{
			{"5v1", []byte{1, 1, 1, 1, 1, 2}, false, false},
			{"three_teams", []byte{1, 2, 3, 1, 2, 3}, false, false},
			{"3v3", []byte{1, 1, 1, 2, 2, 2}, false, true},
			{"random_5v1", []byte{1, 1, 1, 1, 1, 2}, true, true},
		} {
			for _, free := range []bool{false, true} {
				t.Run(fmt.Sprintf("rule_%d/free_%t/%s", rule, free, tc.name), func(t *testing.T) {
					testTeamBalanceStart(t, catalog, selected, tc, free, true)
				})
			}
		}
	}
}

func TestOtherCompetitiveModesKeepFreeTeamLayouts(t *testing.T) {
	catalog := teamBalanceClientCatalog(t)
	for _, rule := range []uint32{1, 2, 4} {
		var selected mapdata.CompetitiveMap
		for _, id := range catalog.CompetitiveIDs() {
			candidate, ok := catalog.CompetitiveMap(id)
			if ok && candidate.Selectable && candidate.NativeRule == rule && candidate.RequiredItemField == 0 && candidate.PlayerLimit >= 6 && len(candidate.BossCandidates) == 0 {
				selected = candidate
				break
			}
		}
		if selected.ID == 0 {
			t.Fatalf("no ordinary PvP map for rule %d", rule)
		}
		for _, tc := range []teamBalanceStartCase{
			{"5v1", []byte{1, 1, 1, 1, 1, 2}, false, true},
			{"three_teams", []byte{1, 2, 3, 1, 2, 3}, false, true},
		} {
			t.Run(fmt.Sprintf("rule_%d/%s", rule, tc.name), func(t *testing.T) {
				testTeamBalanceStart(t, catalog, selected, tc, true, false)
			})
		}
	}
}

func testTeamBalanceStart(t *testing.T, catalog *mapdata.Catalog, selected mapdata.CompetitiveMap, tc teamBalanceStartCase, free, randomMap bool) game.GameBeginData {
	t.Helper()
	server := &Server{mapCatalog: catalog, logWriter: io.Discard, competitiveBattles: make(map[uint32]*match.CompetitiveBattle)}
	t.Cleanup(server.roomActors.close)
	t.Cleanup(server.roomReadyTimeouts.close)
	t.Cleanup(server.roomLobbyPushes.close)
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point = ^uint32(0)
	owner := &connectionSession{UIN: 1_000_001, Profile: profile}
	if err := server.createSessionRoom(owner, 1, selected.RequiredItemField); err != nil {
		t.Fatal(err)
	}
	if err := server.updateSessionRoomSettings(owner, selected.ID, 0, 0); err != nil {
		t.Fatal(err)
	}
	server.liveSessions = make(map[net.Conn]*connectionSession)
	for index, team := range tc.teams[1:] {
		if _, err := server.worldState().AttachMember(owner.RoomID, roomstate.Member{PlayerID: uint16(index + 2), RoleID: 7, TeamID: team, Ready: true}); err != nil {
			t.Fatal(err)
		}
		// Item-field starts read each active player's prepared-item inventory.
		if selected.RequiredItemField == 1 {
			peerProfile := game.DefaultPlayerProfile()
			peerProfile.PlayerID = uint16(index + 2)
			peer := &connectionSession{Profile: peerProfile}
			peer.setUIN(1_000_002 + uint32(index))
			peer.setRoomID(owner.RoomID)
			connection, remote := net.Pipe()
			t.Cleanup(func() { connection.Close(); remote.Close() })
			go io.Copy(io.Discard, remote)
			server.liveSessions[connection] = peer
		}
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	if free {
		if _, err := state.UpdateProperties(owner.Profile.PlayerID, roomstate.Properties{Flag: roomstate.PropertyFlagFreeRule}); err != nil {
			t.Fatal(err)
		}
	}
	if randomMap {
		settings := state.Snapshot().Settings
		settings.Map, settings.PlayerLimit = roomstate.RandomMapSelection(), 0
		settings.CompetitiveMode = byte(selected.NativeRule)
		if _, err := state.UpdateMatchSettings(owner.Profile.PlayerID, settings); err != nil {
			t.Fatal(err)
		}
	}
	if tc.randomTeams {
		message, _ := server.executePlayerFeatureCommand(owner, "random-teams on")
		if !strings.Contains(message, "随机队友已开启") {
			t.Fatal(message)
		}
	}
	humans, err := server.localCompetitiveParticipants(owner)
	if err != nil {
		t.Fatal(err)
	}
	// Match the read-only random-team admission projection used by the caller.
	if tc.randomTeams {
		for index := range humans {
			humans[index].TeamID = byte(1 + index%2)
		}
	}
	admitted := server.roomReadyCompetitiveMapAdmission(state, state.Snapshot(), selected, humans, competitiveMatchActivation{}, false)
	if admitted != tc.start {
		t.Fatalf("readiness admission=%t, want %t", admitted, tc.start)
	}
	beforeStart := state.Snapshot()
	payload := make([]byte, 8)
	binary.BigEndian.PutUint32(payload[:4], owner.UIN)
	binary.BigEndian.PutUint32(payload[4:], 1)
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, owner.UIN, payload)
	result := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, owner, "team-balance", "local", "remote", request)
	if !result.handled {
		t.Fatal("start request not handled")
	}
	if !tc.start {
		if !reflect.DeepEqual(beforeStart.Members, state.Snapshot().Members) {
			t.Fatal("rejected start mutated ready flags or room members")
		}
		if result.result != "qqt_start_game_rejected" || result.followUpResult != "qqt_start_game_rejection_notice" || len(result.startFollowUp) != 0 || state.Snapshot().Phase != roomstate.PhasePreparing || owner.CurrentGameID != 0 || len(server.competitiveBattles) != 0 {
			t.Fatalf("rejected room started or left active state: %+v", result)
		}
		packet, err := game.InspectLocalPacket(result.response)
		if err != nil {
			t.Fatal(err)
		}
		if len(packet.Payload) != 2 || binary.BigEndian.Uint16(packet.Payload) != game.StartGameResultTeamInvalid {
			t.Fatalf("unexpected rejection payload %x", packet.Payload)
		}
		return game.GameBeginData{}
	}
	packet, err := game.InspectLocalPacket(result.followUp)
	if err != nil {
		t.Fatal(err)
	}
	if packet.Command != game.GameBeginNotifyCommand {
		t.Fatalf("start result=%s, follow-up command=%04x", result.result, packet.Command)
	}
	begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
	if err != nil {
		t.Fatal(err)
	}
	actualMap, ok := catalog.CompetitiveMap(begin.MapID)
	if !ok || actualMap.NativeRule != selected.NativeRule || (!randomMap && begin.MapID != selected.ID) {
		t.Fatalf("wrong map %d", begin.MapID)
	}
	want := make(map[byte]int)
	for _, team := range tc.teams {
		want[team]++
	}
	if tc.randomTeams {
		want = map[byte]int{1: len(tc.teams) / 2, 2: len(tc.teams) / 2}
	}
	wireTeams := make(map[byte]int)
	for _, player := range begin.Players {
		wireTeams[player.TeamID]++
	}
	if !reflect.DeepEqual(wireTeams, want) {
		t.Fatalf("GAME_BEGIN teams=%v, want %v", wireTeams, want)
	}
	battle := server.competitiveBattles[owner.CurrentGameID]
	if battle == nil {
		t.Fatal("missing active battle")
	}
	battleTeams := make(map[byte]int)
	for _, player := range battle.Participants() {
		battleTeams[player.TeamID]++
	}
	if !reflect.DeepEqual(battleTeams, want) {
		t.Fatalf("battle teams=%v, want %v", battleTeams, want)
	}
	return begin
}

func TestNativeTeamLayoutRejectionMessage(t *testing.T) {
	err := fmt.Errorf("map 801: %w", &mapdata.NativeTeamLayoutError{NativeRule: 6, TeamSizes: map[byte]int{1: 5, 2: 1}})
	got := classifyStartGameRejection(err)
	if got.ResultID != game.StartGameResultTeamInvalid || got.Message != "该玩法必须分为两队且人数相等，只允许1v1、2v2、3v3、4v4；标准和自由规则均适用。" {
		t.Fatalf("unexpected rejection: %+v", got)
	}
}
