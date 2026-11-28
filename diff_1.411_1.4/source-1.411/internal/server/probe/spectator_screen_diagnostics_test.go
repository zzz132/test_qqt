package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestScreenFailuresLogSpecificCauseWithoutSuccessfulAudit(t *testing.T) {
	server, admin, owner, logs := newPatrolLocationTest(t)
	if err := server.createSessionRoom(owner, 63, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	command := func(value string) string {
		return server.executeSpectatorScreenCommand(admin, strings.Fields("screen watch "+value))
	}
	checkRejected := func(room, reason, message string) {
		t.Helper()
		logs.Reset()
		if reply := command(room); !strings.Contains(reply, message) {
			t.Fatal(reply)
		}
		events := decodeDiagnosticEvents(t, logs)
		if len(events) != 2 || events[0].Event != "spectator_watch_requested" || events[1].Event != "spectator_watch_rejected" || events[1].RejectReason != reason {
			t.Fatalf("wrong rejection: %+v", events)
		}
		actions, err := server.playerStore.ModerationActions(t.Context(), 10)
		if err != nil || len(actions) != 0 {
			t.Fatalf("rejection reported as success: %+v / %v", actions, err)
		}
	}
	checkRejected("0", "invalid_room_id", "无效")
	checkRejected("bad", "invalid_room_id", "无效")
	checkRejected("77", "room_missing", "不存在")
	checkRejected("63", "room_not_in_match", "已经开局")
	peer := game.DefaultPlayerProfile()
	peer.PlayerID, peer.SectionID = 3, 2
	if err := server.worldState().EnterLobby(1000003, peer); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(1000003, peer, 63, 0, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().SetReady(1000003, true); err != nil {
		t.Fatal(err)
	}
	state, _ := server.worldState().Room(63)
	if _, err := state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID = 99
	checkRejected("63", "no_live_screen_source", "暂无画面")
	source := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(source) != 6 || source[2] != "SOURCE" {
		t.Fatal(source)
	}
	admin.localAddress = "missing-port"
	checkRejected("63", "screen_address_unavailable", "地址不可用")
	admin.localAddress = "127.0.0.1:8000"
	// Cache-only stale sources cannot become valid screen publishers just
	// because a room with the same number still exists.
	if _, err := server.worldState().LeaveRoom(owner.UIN, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	if snapshot := state.Snapshot(); snapshot.Phase != roomstate.PhaseInMatch || snapshot.RoomID != 63 {
		t.Fatal("remaining peer did not retain the active room")
	}
	if reply := server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}); !strings.Contains(reply, "已结束") {
		t.Fatal(reply)
	}
}

func TestScreenContestReplayTCPDoesNotCreatePatrolAudit(t *testing.T) {
	server, _, viewer, logs := newPatrolLocationTest(t)
	const archiveID = "0123456789abcdef0123456789abcdef"
	archive, err := contests.NewArchive(server.playerStore.ContestArchiveRoot(), archiveID, []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 600, 520)), nil); err != nil {
		t.Fatal(err)
	}
	for _, elapsed := range []uint32{0, 1000} {
		if err := archive.Frame(elapsed, frame.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := archive.Close(1000)
	if err != nil {
		t.Fatal(err)
	}
	view := strings.Split(server.createContestReplay(viewer, contests.Result{ID: archiveID, ArchiveSHA256: summary.SHA256, RecordingMS: 1000}), "|")
	if len(view) != 7 || view[2] != "VIEW" {
		t.Fatal(view)
	}
	grant := server.screenGrants[view[3]]
	connection, peer := net.Pipe()
	defer connection.Close()
	defer peer.Close()
	readDone := make(chan error, 1)
	go func() {
		_ = peer.SetReadDeadline(time.Now().Add(3 * time.Second))
		header := make([]byte, 4)
		_, err := io.ReadFull(peer, header)
		if err == nil {
			payload := make([]byte, int(binary.BigEndian.Uint32(header))-4)
			_, err = io.ReadFull(peer, payload)
			if err == nil && (len(payload) < 5 || payload[0] != 'F' || !bytes.Equal(payload[5:], frame.Bytes())) {
				err = fmt.Errorf("wrong replay JPEG")
			}
		}
		readDone <- err
	}()
	if !server.handleSpectatorScreenFrame(screenChunkedConn{connection}, viewer.remoteAddress, screenRequest(view[3], 'V', make([]byte, 4))) {
		t.Fatal("ordinary player's replay transmission failed")
	}
	if err := <-readDone; err != nil {
		t.Fatal(err)
	}
	if actions, err := server.playerStore.ModerationActions(t.Context(), 10); err != nil || len(actions) != 0 {
		t.Fatalf("replay counted as patrol: %+v / %v", actions, err)
	}
	if strings.Contains(logs.String(), "spectator_first_frame_delivered") {
		t.Fatal("replay logged as live patrol")
	}
	server.executeSpectatorScreenCommand(viewer, []string{"screen", "off"})
	if _, err := grant.replay.File.Stat(); err == nil {
		t.Fatal("replay file was not closed")
	}
}

// Force partial writes through a real connection, so logging a first frame
// before its final byte is sent is observable.
type screenChunkedConn struct{ net.Conn }

func (c screenChunkedConn) Write(data []byte) (int, error) {
	if len(data) > 31 {
		data = data[:31]
	}
	return c.Conn.Write(data)
}

func TestScreenAuditSeparatesAuthorizationFromCompleteFrameDelivery(t *testing.T) {
	server, admin, owner, logs := newPatrolLocationTest(t)
	if err := server.createSessionRoom(owner, 63, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, _ := server.worldState().Room(63)
	if _, err := state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID = 99
	source := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	view := strings.Split(server.executeSpectatorScreenCommand(admin, []string{"screen", "watch", "63"}), "|")
	if len(source) != 6 || len(view) != 6 || view[2] != "VIEW" {
		t.Fatalf("source/view: %v / %v", source, view)
	}
	assertAudit := func(wantDelivered bool) {
		t.Helper()
		actions, err := server.playerStore.ModerationActions(t.Context(), 10)
		if err != nil {
			t.Fatal(err)
		}
		counts := map[string]int{}
		for _, action := range actions {
			counts[action.Action]++
			if action.ActorUIN != admin.UIN || action.ActorAuthority != "net_admin" || action.RoomID != 63 || action.TargetUIN != owner.UIN {
				t.Fatalf("wrong audit attribution: %+v", action)
			}
		}
		want := 0
		if wantDelivered {
			want = 1
		}
		if counts["spectator_request"] != 1 || counts["spectator_frame_delivered"] != want || counts["spectator_join"] != 0 || len(actions) != 1+want {
			t.Fatalf("false or duplicate success: %+v", actions)
		}
	}
	assertAudit(false)
	var jpegFrame bytes.Buffer
	if err := jpeg.Encode(&jpegFrame, image.NewRGBA(image.Rect(0, 0, 600, 520)), nil); err != nil {
		t.Fatal(err)
	}
	if result := server.spectatorScreenReply(owner.remoteAddress, screenRequest(source[3], 'P', jpegFrame.Bytes())); string(result) != "A" {
		t.Fatal(string(result))
	}
	request := screenRequest(view[3], 'V', make([]byte, 4))
	// Building the reply still does not prove a single byte reached a viewer.
	if result := server.spectatorScreenReply(admin.remoteAddress, request); result[0] != 'F' {
		t.Fatal(string(result))
	}
	assertAudit(false)
	broken, brokenPeer := net.Pipe()
	done := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(brokenPeer, make([]byte, 31))
		brokenPeer.Close()
		done <- err
	}()
	if server.handleSpectatorScreenFrame(screenChunkedConn{broken}, admin.remoteAddress, request) {
		t.Fatal("partial broken write reported as complete")
	}
	broken.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	assertAudit(false)
	for i := 0; i < 2; i++ {
		connection, peer := net.Pipe()
		readDone := make(chan error, 1)
		go func() {
			defer peer.Close()
			_ = peer.SetReadDeadline(time.Now().Add(3 * time.Second))
			header := make([]byte, 4)
			_, err := io.ReadFull(peer, header)
			if err == nil {
				payload := make([]byte, int(binary.BigEndian.Uint32(header))-4)
				_, err = io.ReadFull(peer, payload)
				if err == nil && (len(payload) < 5 || payload[0] != 'F' || !bytes.Equal(payload[5:], jpegFrame.Bytes())) {
					err = fmt.Errorf("wrong delivered JPEG")
				}
			}
			readDone <- err
		}()
		if !server.handleSpectatorScreenFrame(screenChunkedConn{connection}, admin.remoteAddress, request) {
			t.Fatal("frame not delivered")
		}
		connection.Close()
		if err := <-readDone; err != nil {
			t.Fatal(err)
		}
		assertAudit(true)
	}
	events := decodeDiagnosticEvents(t, logs)
	var published, delivered int
	for _, event := range events {
		if event.Event == "spectator_source_first_frame" {
			published++
		}
		if event.Event == "spectator_first_frame_delivered" {
			delivered++
			if event.RoomID != "63" || event.GameID != 99 || event.TargetAccountID != "1000002" || event.Result != "frame_sent" {
				t.Fatalf("bad first-frame diagnostic: %+v", event)
			}
		}
	}
	if published != 1 || delivered != 1 {
		t.Fatalf("first-frame counts: %d / %d", published, delivered)
	}
	if strings.Contains(logs.String(), source[3]) || strings.Contains(logs.String(), view[3]) {
		t.Fatal("screen ticket leaked into logs")
	}
	// Stored role revocation terminates the view and records why, even while
	// the old client still sends a valid ticket.
	profile := admin.Profile
	profile.Identity = 0
	if err := server.playerStore.SaveWithManagedIdentity(t.Context(), admin.UIN, profile); err != nil {
		t.Fatal(err)
	}
	if result := server.spectatorScreenReply(admin.remoteAddress, request); string(result) != "E" {
		t.Fatal("revoked viewer continued")
	}
	events = decodeDiagnosticEvents(t, logs)
	if last := events[len(events)-1]; last.Event != "spectator_grant_ended" || last.RejectReason != "permission_revoked" {
		t.Fatalf("missing revocation cause: %+v", last)
	}
	if authority, err := server.playerStore.Authority(t.Context(), admin.UIN); err != nil || authority != persistence.AuthorityPlayer {
		t.Fatal("screen viewing promoted moderation authority")
	}
}
