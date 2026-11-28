package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func screenRequest(ticket string, kind byte, data []byte) []byte {
	frame := append([]byte{0, 0, 0, 0, 'Q', 'S', 'V', '1', kind}, []byte(ticket)...)
	frame = append(frame, data...)
	binary.BigEndian.PutUint32(frame, uint32(len(frame)))
	return frame
}

func TestScreenLockedFullRoomRelaysFramesWithoutJoining(t *testing.T) {
	t.Run("legacy JPEG", func(t *testing.T) { testScreenLockedFullRoomRelaysFrames(t, false) })
	t.Run("client roster APP15 JPEG", func(t *testing.T) { testScreenLockedFullRoomRelaysFrames(t, true) })
}

func testScreenLockedFullRoomRelaysFrames(t *testing.T, withRoster bool) {
	for _, role := range []struct {
		name     string
		identity uint32
	}{{"net admin", uint32(game.IdentityNetAdmin)}, {"patrol", uint32(game.IdentityPatrol)}} {
		t.Run(role.name, func(t *testing.T) { testStaffScreenLockedFullRoomRelaysFrames(t, withRoster, role.identity) })
	}
}

func testStaffScreenLockedFullRoomRelaysFrames(t *testing.T, withRoster bool, staffIdentity uint32) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "screen.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.Identity = staffIdentity
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	ownerProfile := game.DefaultPlayerProfile()
	ownerProfile.PlayerID = 2
	owner := &connectionSession{UIN: 2, Profile: ownerProfile, CurrentGameID: 99, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9000"}
	owner.liveUIN.Store(2)
	owner.livePlayerID.Store(2)
	if err := server.createSessionRoom(owner, 63, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, _ := server.worldState().Room(63)
	properties := state.Snapshot().Properties
	properties.Flag |= roomstate.PropertyFlagPassword
	properties.HasPassword = true
	copy(properties.Password[:], "private")
	if _, err := state.UpdateProperties(2, properties); err != nil {
		t.Fatal(err)
	}
	for seat := byte(1); seat <= roomstate.RoomSeatCount; seat++ {
		if seat != state.Snapshot().Members[0].SeatID {
			if _, err := state.SetSeatLocked(2, seat, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	admin := &connectionSession{UIN: 1, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9001"}
	admin.liveUIN.Store(1)
	command := func(session *connectionSession, value string) string {
		return server.executeSpectatorScreenCommand(session, strings.Fields(value))
	}
	if result := command(admin, "screen status"); !strings.HasSuffix(result, "CAP|1") {
		t.Fatal(result)
	}
	if result := command(admin, "screen watch 63"); !strings.Contains(result, "暂无画面") {
		t.Fatal(result)
	}
	source := strings.Split(command(owner, "screen source"), "|")
	if len(source) != 6 || source[2] != "SOURCE" {
		t.Fatal(source)
	}
	call := func(ticket string, kind byte, data []byte) []byte {
		return server.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, kind, data))
	}
	if r := call(source[3], 'Q', nil); string(r) != "I" {
		t.Fatalf("unwatched source transmits: %q", r)
	}
	view := strings.Split(command(admin, "screen watch 63"), "|")
	if len(view) != 6 || view[2] != "VIEW" {
		t.Fatal(view)
	}
	if r := call(source[3], 'Q', nil); string(r) != "A" {
		t.Fatalf("source did not activate: %q", r)
	}
	if r := server.spectatorScreenReply("192.0.2.1:1", screenRequest(view[3], 'V', make([]byte, 4))); string(r) != "E" {
		t.Fatal("foreign host accepted")
	}
	if r := call(strings.Repeat("0", 64), 'V', make([]byte, 4)); string(r) != "E" {
		t.Fatal("forged ticket accepted")
	}
	if r := call(view[3], 'P', nil); string(r) != "E" {
		t.Fatal("viewer can publish")
	}
	var jpegFrame bytes.Buffer
	if err := jpeg.Encode(&jpegFrame, image.NewRGBA(image.Rect(0, 0, 600, 520)), nil); err != nil {
		t.Fatal(err)
	}
	jpegPayload := jpegFrame.Bytes()
	if withRoster {
		// Match the optional client APP15 marker. The existing server must relay
		// it unchanged while retaining every host/ticket/role/room check above.
		var rows []string
		for seat := 1; seat <= 8; seat++ {
			rows = append(rows, fmt.Sprintf("%d,%d,cdecc3fb7c2c3b", seat, 619745055+seat))
		}
		metadata := []byte("QQTROSTER1\n" + strings.Join(rows, ";"))
		length := len(metadata) + 2
		marked := append([]byte{0xff, 0xd8, 0xff, 0xef, byte(length >> 8), byte(length)}, metadata...)
		jpegPayload = append(marked, jpegPayload[2:]...)
	}
	if r := call(source[3], 'P', jpegPayload); string(r) != "A" {
		t.Fatalf("publish failed: %q", r)
	}
	frame := call(view[3], 'V', make([]byte, 4))
	if len(frame) < 6 || frame[0] != 'F' || !bytes.Equal(frame[5:], jpegPayload) {
		t.Fatal("actual frame not relayed")
	}
	if r := call(view[3], 'V', frame[1:5]); string(r) != "W" {
		t.Fatal("duplicate frame retransmitted")
	}
	if snapshot := state.Snapshot(); snapshot.Capacity() != 1 || len(snapshot.Members) != 1 || snapshot.Properties != properties || admin.RoomID != 0 || admin.CurrentGameID != 0 || admin.spectatingRoomID.Load() != 0 {
		t.Fatal("screen viewer changed room membership, password, gameplay or legacy event subscriptions")
	}
	server.screenGrants[source[3]].frameAt = time.Now().Add(-3 * time.Second)
	if r := call(view[3], 'V', make([]byte, 4)); string(r) != "W" {
		t.Fatal("stale frame presented as live")
	}
	profile.Identity = 0
	if err := store.SaveWithManagedIdentity(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	if r := call(view[3], 'V', make([]byte, 4)); string(r) != "E" {
		t.Fatal("revoked staff identity kept viewing")
	}
	if result := command(admin, "screen watch 63"); !strings.Contains(result, "没有旁观权限") {
		t.Fatal(result)
	}
	owner.transportClosed.Store(true)
	if r := call(source[3], 'Q', nil); string(r) != "E" {
		t.Fatal("disconnected source still authorized")
	}
}

func TestScreenRejectsMalformedFrames(t *testing.T) {
	server := &Server{}
	for _, frame := range [][]byte{nil, make([]byte, 4), screenRequest("short", 'Q', nil), screenRequest(strings.Repeat("x", 64), 'V', make([]byte, screenMaxJPEG+1))} {
		if string(server.spectatorScreenReply("127.0.0.1:1", frame)) != "E" {
			t.Fatal("malformed request accepted")
		}
	}
}
