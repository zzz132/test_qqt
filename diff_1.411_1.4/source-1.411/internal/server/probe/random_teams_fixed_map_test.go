package probe

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestFourRandomTeamsStartOnFixedMap(t *testing.T) {
	for _, rule := range []mapdata.CompetitiveRuleKind{
		mapdata.CompetitiveRuleOrdinary, mapdata.CompetitiveRuleBun,
		mapdata.CompetitiveRuleSculpture, mapdata.CompetitiveRuleMachine,
		mapdata.CompetitiveRuleTank,
	} {
		t.Run(string(rule), func(t *testing.T) { testFourRandomTeamsStartOnFixedRule(t, rule) })
	}
}

func testFourRandomTeamsStartOnFixedRule(t *testing.T, rule mapdata.CompetitiveRuleKind) {
	clientRoot := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if clientRoot == "" {
		clientRoot = filepath.Join("..", "..", "..", "runtime", "client-patched")
	}
	catalog, err := mapdata.LoadCatalog(clientRoot)
	if err != nil {
		t.Skipf("verified runtime client is unavailable: %v", err)
	}
	var fixedMap mapdata.CompetitiveMap
	for _, id := range catalog.CompetitiveIDs() {
		candidate, ok := catalog.CompetitiveMap(id)
		if ok && candidate.Selectable && candidate.RequiredItemField == 0 && candidate.PlayerLimit >= 4 && candidate.Rule == rule {
			fixedMap = candidate
			break
		}
	}
	if rule == mapdata.CompetitiveRuleSculpture {
		const heroMode10MapID = 1210
		selected, ok := catalog.CompetitiveMap(heroMode10MapID)
		if !ok || selected.PlayerLimit < 4 || selected.Rule != rule {
			t.Fatalf("hero mode 10 map is unavailable or lacks four seats: %+v", selected)
		}
		fixedMap = selected
	}
	if fixedMap.ID == 0 {
		t.Skipf("no four-player fixed %s map", rule)
	}
	server := &Server{
		mapCatalog: catalog, logWriter: io.Discard,
		competitiveBattles: make(map[uint32]*match.CompetitiveBattle),
	}
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point = ^uint32(0)
	owner := &connectionSession{UIN: 1_000_001, Profile: profile}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	for id := uint16(2); id <= 4; id++ {
		if _, err := server.worldState().AttachMember(owner.RoomID, roomstate.Member{PlayerID: id, RoleID: 7, TeamID: 1, Ready: true}); err != nil {
			t.Fatal(err)
		}
	}
	if message, _ := server.executePlayerFeatureCommand(owner, "random-teams on"); !strings.Contains(message, "随机队友已开启：开局时随机平分两队。") || strings.Contains(message, "奇数人数不能开始") {
		t.Fatalf("random teams confirmation = %q", message)
	}
	for _, gameType := range []roomstate.GameType{roomstate.GameTypeCompetitiveItem, roomstate.GameTypeCompetitiveNoItem} {
		if err := server.updateSessionRoomGameType(owner, byte(gameType), 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.updateSessionRoomSettings(owner, fixedMap.ID, 0, 0); err != nil {
		t.Fatal(err)
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot := state.Snapshot(); len(snapshot.Members) != 4 || !snapshot.Settings.RandomTeams ||
		snapshot.Settings.Map.Kind != roomstate.MapSelectionFixed || snapshot.Settings.Map.MapID != fixedMap.ID ||
		snapshot.Settings.RandomCompetitivePool {
		t.Fatalf("fixed map lost members or random teams: %+v", snapshot)
	}
	payload := make([]byte, 8)
	binary.BigEndian.PutUint32(payload[:4], owner.UIN)
	binary.BigEndian.PutUint32(payload[4:], 1)
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, owner.UIN, payload)
	started := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{
		QQTStartGameSuccess: true, QQTGameBegin: true,
	}}, owner, "fixed-random-teams", "local", "remote", request)
	if !started.handled || len(started.followUp) == 0 {
		t.Fatalf("four-player fixed-map start rejected: %+v", started)
	}
	battle := server.competitiveBattles[owner.CurrentGameID]
	if battle == nil {
		t.Fatal("start did not create a competitive battle")
	}
	teamCounts := map[byte]int{}
	for _, participant := range battle.Participants() {
		teamCounts[participant.TeamID]++
	}
	if teamCounts[1] != 2 || teamCounts[2] != 2 || len(teamCounts) != 2 {
		t.Fatalf("random teams did not split four red-room members into two teams: %v", teamCounts)
	}
}
