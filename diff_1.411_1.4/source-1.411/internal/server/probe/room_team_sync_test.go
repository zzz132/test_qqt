package probe

import (
	"encoding/binary"
	"net"
	"os"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestRoomTeamSyncOrdinaryStartMatchesActualGameBegin(t *testing.T) {
	clientRoot := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if clientRoot == "" {
		t.Skip("QQT_TEST_CLIENT_ROOT required for actual map start")
	}
	catalog, err := mapdata.LoadCatalog(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	var selected mapdata.CompetitiveMap
	for _, id := range catalog.CompetitiveIDs() {
		candidate, ok := catalog.CompetitiveMap(id)
		if ok && candidate.Selectable && candidate.Rule == mapdata.CompetitiveRuleOrdinary && candidate.RequiredItemField == 0 && candidate.PlayerLimit >= 2 {
			selected = candidate
			break
		}
	}
	if selected.ID == 0 {
		t.Fatal("no ordinary two-player map")
	}
	server, owner, peer, ac, bc := teamSyncFixture(t, true)
	server.mapCatalog = catalog
	if err = server.updateSessionRoomSettings(owner, selected.ID, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err = server.updateSessionRoomTeam(owner, 2); err != nil {
		t.Fatal(err)
	}
	if _, err = server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 8)
	binary.BigEndian.PutUint32(payload, owner.UIN)
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 1, owner.Profile.PlayerID, owner.UIN, payload)
	result := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, owner, "ordinary", "local", "remote", request)
	if !result.handled || len(result.followUp) == 0 || result.postResponse == nil {
		t.Fatalf("ordinary start omitted team synchronization: %+v", result)
	}
	packet, err := game.InspectLocalPacket(result.followUp)
	if err != nil {
		t.Fatal(err)
	}
	begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
	if err != nil || len(begin.Players) != 2 {
		t.Fatalf("begin decode: %+v/%v", begin, err)
	}
	result.postResponse() // actual delivery runs this before writing GAME_BEGIN
	for _, receiver := range []struct {
		s *connectionSession
		c net.Conn
	}{{owner, ac}, {peer, bc}} {
		colors := teamSyncThroughFence(t, server, receiver.s, receiver.c)
		for _, player := range begin.Players {
			if colors[player.PlayerID] != player.TeamID {
				t.Fatalf("client %d cache %v differs from GAME_BEGIN %+v", receiver.s.UIN, colors, begin.Players)
			}
		}
	}
}

func teamSyncRequest(t *testing.T, session *connectionSession, team byte) []byte {
	t.Helper()
	payload := make([]byte, 10)
	binary.BigEndian.PutUint32(payload, session.UIN)
	binary.BigEndian.PutUint16(payload[8:], uint16(team))
	return testLocalRoutedPacketWithPayload(t, game.ChangeTeamCommand, 3, session.RoomID, session.Profile.PlayerID, session.UIN, payload)
}

func teamSyncFixture(t *testing.T, join bool) (*Server, *connectionSession, *connectionSession, net.Conn, net.Conn) {
	t.Helper()
	a, ac := net.Pipe()
	b, bc := net.Pipe()
	owner := newChatSession(1000001, 1, 1, 0, a, nil)
	peer := newChatSession(1000002, 2, 1, 0, b, nil)
	owner.notePacket(teamSyncRequest(t, owner, 1))
	peer.notePacket(teamSyncRequest(t, peer, 1))
	server := newChatTestServer(t, map[net.Conn]*connectionSession{a: owner, b: peer})
	t.Cleanup(func() { server.roomActors.close(); a.Close(); ac.Close(); b.Close(); bc.Close() })
	if err := server.createSessionRoom(owner, 1, 0); err != nil {
		t.Fatal(err)
	}
	if join {
		if _, err := server.worldState().JoinRoom(peer.UIN, peer.Profile, 1, peer.selectedRoleID(), 1); err != nil {
			t.Fatal(err)
		}
		peer.setRoomID(1)
	}
	ac.SetReadDeadline(time.Now().Add(4 * time.Second))
	bc.SetReadDeadline(time.Now().Add(4 * time.Second))
	return server, owner, peer, ac, bc
}

func readTeamSync(t *testing.T, packets <-chan chatPacketRead, count int, recipient uint32) map[uint16]byte {
	t.Helper()
	cache := map[uint16]byte{}
	for i := 0; i < count; i++ {
		read := <-packets
		if read.err != nil {
			t.Fatal(read.err)
		}
		packet, err := game.InspectLocalPacket(read.packet)
		if err != nil {
			t.Fatal(err)
		}
		if packet.Command != game.ChangeTeamNotifyCommand {
			continue
		}
		if packet.EnvelopeUIN != recipient || packet.Route != 3 || packet.SectionID != 1 || len(packet.Payload) != 7 {
			t.Fatalf("wrong team route: %+v", packet)
		}
		cache[binary.BigEndian.Uint16(packet.Payload[4:])] = packet.Payload[6]
	}
	return cache
}

// A FIFO transport fence observes the final colour without assuming how many
// notification packets an implementation uses (including the retained old code).
func teamSyncThroughFence(t *testing.T, server *Server, session *connectionSession, client net.Conn) map[uint16]byte {
	t.Helper()
	fence := testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 1, session.Profile.PlayerID, session.UIN, nil)
	if !server.enqueueTCP(session.connection, "team-fence", "local", "remote", fence, "team-test-fence") {
		t.Fatal("fence enqueue failed")
	}
	cache := map[uint16]byte{}
	for i := 0; i < 4096; i++ {
		read := <-readChatPacket(client)
		if read.err != nil {
			t.Fatal(read.err)
		}
		packet, err := game.InspectLocalPacket(read.packet)
		if err != nil {
			t.Fatal(err)
		}
		if packet.Command == game.HelloCommand {
			return cache
		}
		if packet.Command != game.ChangeTeamNotifyCommand {
			continue
		}
		if packet.EnvelopeUIN != session.UIN || packet.SectionID != session.RoomID || packet.Route != 3 {
			t.Fatalf("wrong recipient route: %+v", packet)
		}
		cache[binary.BigEndian.Uint16(packet.Payload[4:])] = packet.Payload[6]
	}
	t.Fatal("missing transport fence")
	return nil
}

func TestRoomTeamSyncLateSelectionCannotRestoreOldColor(t *testing.T) {
	server, owner, peer, ac, bc := teamSyncFixture(t, true)
	config := ListenerConfig{Response: ResponseConfig{QQTGameBegin: true}}
	old := server.handleRoomMessage(config, owner, "old", teamSyncRequest(t, owner, 8))
	latest := server.handleRoomMessage(config, owner, "new", teamSyncRequest(t, owner, 2))
	if old.postResponse == nil || latest.postResponse == nil {
		t.Fatal("team changes not accepted")
	}
	// Force the old transport callback to run after the new callback.
	latest.postResponse()
	old.postResponse()
	for _, receiver := range []struct {
		s *connectionSession
		c net.Conn
	}{{peer, bc}, {owner, ac}} {
		cache := teamSyncThroughFence(t, server, receiver.s, receiver.c)
		if cache[1] != 2 || cache[2] != 1 {
			t.Fatalf("client %d retained stale colors: %v", receiver.s.UIN, cache)
		}
	}
	if owner.selectedTeamID() != 2 {
		t.Fatal("team preference differs from authoritative selection")
	}
}

func TestRoomTeamSyncRejectedSelectionReturnsRollbackAndActualColors(t *testing.T) {
	server, owner, _, ac, bc := teamSyncFixture(t, true)
	state, _ := server.sessionRoom(owner)
	settings := state.Snapshot().Settings
	settings.RandomTeams = true
	if _, err := state.UpdateMatchSettings(owner.Profile.PlayerID, settings); err != nil {
		t.Fatal(err)
	}
	result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTGameBegin: true}}, owner, "reject", teamSyncRequest(t, owner, 8))
	if !result.handled || len(result.response) == 0 || result.postResponse == nil {
		t.Fatalf("missing rejection response: %+v", result)
	}
	ack, err := game.InspectLocalPacket(result.response)
	if err != nil || len(ack.Payload) != 2 || binary.BigEndian.Uint16(ack.Payload) == 0 {
		t.Fatalf("success/silence on rejection: %+v / %v", ack, err)
	}
	ar, br := readChatPackets(ac, 2), readChatPackets(bc, 2)
	result.postResponse()
	for uin, stream := range map[uint32]<-chan chatPacketRead{1000001: ar, 1000002: br} {
		cache := readTeamSync(t, stream, 2, uin)
		if cache[1] != 1 || cache[2] != 1 {
			t.Fatalf("rejection did not restore actual colors: %v", cache)
		}
	}
}

func TestRoomTeamSyncEntryAfterOldSnapshotAndRoleRefresh(t *testing.T) {
	server, owner, peer, ac, bc := teamSyncFixture(t, false)
	payload := make([]byte, 27)
	binary.BigEndian.PutUint32(payload, peer.UIN)
	binary.BigEndian.PutUint16(payload[8:], 1)
	payload[10] = peer.selectedRoleID()
	// Use the original request encoder layout, validated by its decoder.
	request := testLocalRoutedPacketWithPayload(t, game.EnterRoomCommand, 3, 0xffff, peer.Profile.PlayerID, peer.UIN, payload)
	result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, peer, "enter", request)
	if !result.handled || result.postResponse == nil {
		t.Fatalf("room entry failed: %+v", result)
	}
	// Change after constructing the entry response, before its post-delivery
	// role refresh. The entry snapshot still contains red; current authority is blue.
	if err := server.updateSessionRoomTeam(owner, 2); err != nil {
		t.Fatal(err)
	}
	result.postResponse()
	for _, receiver := range []struct {
		s *connectionSession
		c net.Conn
	}{{peer, bc}, {owner, ac}} {
		cache := teamSyncThroughFence(t, server, receiver.s, receiver.c)
		if cache[1] != 2 || cache[2] != 1 {
			t.Fatalf("entry restored stale team: %v", cache)
		}
	}
}

func TestRoomTeamSyncStartUsesFrozenTeamsAndLateRoomRefreshIsIgnored(t *testing.T) {
	server, owner, peer, ac, bc := teamSyncFixture(t, true)
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().StartMatchWithIDOptions(owner.UIN, 77, roomstate.StartValidationOptions{DeferCompetitiveTopology: true}); err != nil {
		t.Fatal(err)
	}
	changes := []game.ChangeTeamNotification{{PlayerUIN: owner.UIN, PlayerID: 1, NewTeamID: 2}, {PlayerUIN: peer.UIN, PlayerID: 2, NewTeamID: 1}}
	ar, br := readChatPackets(ac, 2), readChatPackets(bc, 2)
	server.syncMatchTeamColors(1, 77, changes)
	server.syncRoomTeamColors(1) // would wrongly replace match blue with room red
	server.syncMatchTeamColors(1, 76, []game.ChangeTeamNotification{{PlayerUIN: owner.UIN, PlayerID: 1, NewTeamID: 8}})
	for uin, stream := range map[uint32]<-chan chatPacketRead{1000001: ar, 1000002: br} {
		cache := readTeamSync(t, stream, 2, uin)
		if cache[1] != 2 || cache[2] != 1 {
			t.Fatalf("start colors differ: %v", cache)
		}
	}
	if err := runRoomActor(server, 1, "test-match-complete", func() error {
		_, err := server.worldState().CompleteMatch(owner.UIN, 77)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for uin, c := range map[uint32]net.Conn{1000001: ac, 1000002: bc} {
		cache := readTeamSync(t, readChatPackets(c, 2), 2, uin)
		if cache[1] != 1 || cache[2] != 1 {
			t.Fatalf("temporary match colors leaked into room: %v", cache)
		}
		if err := c.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if extra := <-readChatPacket(c); extra.err == nil {
			t.Fatal("stale room/game callback emitted extra colors")
		}
	}
}
