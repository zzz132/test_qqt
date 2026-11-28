package probe

import (
	"bytes"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	lobbystate "qqtang/internal/game/lobby"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func newPatrolLocationTest(t *testing.T) (*Server, *connectionSession, *connectionSession, *bytes.Buffer) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "location.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	adminProfile := game.DefaultPlayerProfile()
	adminProfile.Identity = uint32(game.IdentityNetAdmin)
	profile := game.DefaultPlayerProfile()
	profile.PlayerID, profile.SectionID = 2, 2
	admin := &connectionSession{UIN: 1, Profile: adminProfile, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9001"}
	target := &connectionSession{UIN: 1000002, Profile: profile, openedAt: time.Now(), localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9002"}
	admin.setUIN(admin.UIN)
	target.setUIN(target.UIN)
	for _, session := range []*connectionSession{admin, target} {
		if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	logs := new(bytes.Buffer)
	server := &Server{playerStore: store, logWriter: logs, liveSessions: map[net.Conn]*connectionSession{nil: target}}
	return server, admin, target, logs
}

func decodeDiagnosticEvents(t *testing.T, output *bytes.Buffer) []logEvent {
	t.Helper()
	var events []logEvent
	decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
	for decoder.More() {
		var event logEvent
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	return events
}

func TestFindFriendUsesMembershipInsteadOfCachedRoomOrLobbySummary(t *testing.T) {
	server, admin, target, _ := newPatrolLocationTest(t)
	if err := server.createSessionRoom(target, 17, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	for _, cached := range []uint16{17, 0, 77} {
		target.liveRoomID.Store(uint32(cached))
		friend, err := server.findFriendResponse(admin, target.UIN)
		if err != nil || friend.RoomID != 17 || friend.SectionID != 2 || friend.Status != game.FindFriendStatusInRoom {
			t.Fatalf("cache %d: %+v / %v", cached, friend, err)
		}
	}
	if _, err := server.worldState().LeaveRoom(target.UIN, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	section, _ := server.worldState().Section(2)
	if err := section.UpsertRoom(lobbystate.RoomSummary{RoomID: 77, Name: "过期摘要", OwnerID: 2, Players: 1, MaxPlayers: 8, Phase: lobbystate.RoomPhaseInMatch}); err != nil {
		t.Fatal(err)
	}
	friend, err := server.findFriendResponse(admin, target.UIN)
	if err != nil || friend.RoomID != 0 || friend.RoomName != "" || friend.Status != game.FindFriendStatusOnline {
		t.Fatalf("invented stale room: %+v / %v", friend, err)
	}
	users := server.onlineUsersForGM()
	if len(users) != 1 || users[0].RoomID != 0 || users[0].SessionRoomID != 77 || users[0].RoomStatus != "room_state_mismatch" {
		t.Fatalf("GM stale location: %+v", users)
	}
	// A room number can be reused by another account. The old connection must
	// not appear in that new room, even when the number still exists.
	other := &connectionSession{UIN: 1000003, Profile: game.DefaultPlayerProfile()}
	other.Profile.PlayerID, other.Profile.SectionID = 3, 2
	if err := server.createSessionRoom(other, 17, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	target.liveRoomID.Store(17)
	friend, err = server.findFriendResponse(admin, target.UIN)
	if err != nil || friend.RoomID != 0 {
		t.Fatalf("reused room aliased: %+v / %v", friend, err)
	}
}

func TestPrimarySessionIgnoresAuxiliaryClosedAndSupersededConnections(t *testing.T) {
	server, admin, target, _ := newPatrolLocationTest(t)
	if err := server.createSessionRoom(target, 17, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"auxiliary", "closed", "kicked", "superseded", "nil"} {
		candidate := &connectionSession{UIN: target.UIN, Profile: target.Profile, openedAt: target.openedAt.Add(time.Hour)}
		candidate.setUIN(target.UIN)
		candidate.setRoomID(77)
		switch kind {
		case "auxiliary":
			candidate.auxiliary = true
		case "closed":
			candidate.transportClosed.Store(true)
		case "kicked":
			candidate.moderationKicked.Store(true)
		case "superseded":
			candidate.openedAt = target.openedAt.Add(-time.Hour)
		case "nil":
			candidate = nil
		}
		server.liveSessions[&net.TCPConn{}] = candidate
	}
	for i := 0; i < 20; i++ {
		if server.primarySessionForUIN(target.UIN) != target {
			t.Fatal("selected stale primary")
		}
		friend, err := server.findFriendResponse(admin, target.UIN)
		if err != nil || friend.RoomID != 17 {
			t.Fatalf("wrong room: %+v / %v", friend, err)
		}
	}
	// Close the most recent owning connection. An older connection is selected
	// only if it is still open; neither auxiliary nor closed sockets count.
	for _, session := range server.liveSessions {
		if session != nil {
			session.transportClosed.Store(true)
		}
	}
	if server.primarySessionForUIN(target.UIN) != nil || len(server.onlineUsersForGM()) != 0 {
		t.Fatal("closed account remains online")
	}
}

func TestPatrolLocateFollowsMovesAndReportsMismatchWithoutReset(t *testing.T) {
	server, admin, target, logs := newPatrolLocationTest(t)
	locate := func() string {
		message, _ := server.executePlayerFeatureCommand(admin, "patrol locate 1000002")
		return message
	}
	if err := server.createSessionRoom(target, 17, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	if message := locate(); !strings.Contains(message, "[017]") {
		t.Fatal(message)
	}
	if _, err := server.leaveSessionRoom(target, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	if err := server.createSessionRoom(target, 19, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	if message := locate(); !strings.Contains(message, "[019]") {
		t.Fatal(message)
	}
	if _, err := server.worldState().LeaveRoom(target.UIN, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	if message := locate(); !strings.Contains(message, "状态不一致") || !strings.Contains(message, "[019]") {
		t.Fatal(message)
	}
	if target.liveRoomID.Load() != 19 {
		t.Fatal("read-only query reset the connection")
	}
	events := decodeDiagnosticEvents(t, logs)
	if len(events) != 3 || events[2].Result != "room_state_mismatch" || events[2].SessionRoomID == nil || *events[2].SessionRoomID != 19 || events[2].TargetAccountID != "1000002" {
		t.Fatalf("location audit: %+v", events)
	}
	profile := admin.Profile
	profile.Identity = 0
	if err := server.playerStore.SaveWithManagedIdentity(t.Context(), admin.UIN, profile); err != nil {
		t.Fatal(err)
	}
	if message := locate(); !strings.Contains(message, "没有旁观权限") || strings.Contains(message, "[019]") {
		t.Fatal("ordinary player learned location:", message)
	}
	if authority, err := server.playerStore.Authority(t.Context(), admin.UIN); err != nil || authority != persistence.AuthorityPlayer {
		t.Fatal("location query promoted authority")
	}
}
