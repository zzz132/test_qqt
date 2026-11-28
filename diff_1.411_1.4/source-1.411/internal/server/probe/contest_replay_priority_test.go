package probe

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/scenedata"
)

// bothCompleteReplay records one real run with a complete original viewport
// archive and a complete server-data sidecar. The reported 1.4 failure needs
// exactly this state: the sidecar exists, so the old selector ignored the
// still-valid original QCR and showed the schematic.
func bothCompleteReplay(t *testing.T) (*Server, *connectionSession, contests.Result, []byte) {
	t.Helper()
	server, owner, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
	parts := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(parts) != 6 {
		t.Fatalf("source grant: %v", parts)
	}
	ticket := parts[3]
	frame := reviewViewportJPEG(t)
	// The real recorder starts in negotiation mode. Move its protected
	// first-frame deadline back so the existing P path commits viewport format.
	run.mu.Lock()
	run.recordingProbeAt = time.Now().Add(-3 * time.Second)
	run.mu.Unlock()
	for index := 0; index < 2; index++ {
		server.screenMu.Lock()
		if grant := server.screenGrants[ticket]; grant != nil {
			grant.lastUpload = time.Time{}
		}
		server.screenMu.Unlock()
		if got := string(server.spectatorScreenReply(owner.remoteAddress, screenRequest(ticket, 'P', frame))); got == "E" {
			t.Fatalf("real viewport frame %d rejected", index)
		}
	}
	result := finishBothClassRun(t, server, owner, run)
	if !result.VideoComplete || !result.ServerDataComplete {
		t.Fatalf("fixture is not dual-complete: video=%t data=%t", result.VideoComplete, result.ServerDataComplete)
	}
	return server, owner, result, frame
}

// finishBothClassRun is finishServerDataDamage without its image-less
// assertion: this fixture deliberately keeps both real recordings complete.
// Damage keeps its exact hit/attestation path; other kinds are driven through
// the same real finalizer without inventing a hit.
func finishBothClassRun(t *testing.T, server *Server, owner *connectionSession, run *contestRuntime) contests.Result {
	t.Helper()
	if run.kind == contests.Damage {
		if !server.contestDamage(run, 1, 10, 321, time.Now()) {
			t.Fatal("accepted hit refused")
		}
		server.executeContestCommand(owner, []string{"events", "attest", run.id, "1", "321", "0"})
		if !run.attested {
			t.Fatal("attestation failed")
		}
	}
	run.finishingAt = time.Now()
	run.finishStatus = "quit"
	if !server.finalizeContestAt(run.gameID, run.finishingAt.Add(3*time.Second), true) {
		t.Fatal("finish did not commit")
	}
	result, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func replayViewer(uin uint32, remote string) *connectionSession {
	viewer := &connectionSession{UIN: uin, localAddress: "127.0.0.1:8000", remoteAddress: remote}
	viewer.liveUIN.Store(uin)
	return viewer
}

func nativeFrame(t *testing.T, server *Server, ticket string, remote string) []byte {
	t.Helper()
	server.screenMu.Lock()
	server.screenGrants[ticket].replayStart = time.Now().Add(-2 * time.Second)
	server.screenMu.Unlock()
	return server.spectatorScreenReply(remote, screenRequest(ticket, 'V', make([]byte, 4)))
}

func closeReplayGrant(t *testing.T, server *Server, ticket string) {
	t.Helper()
	server.screenMu.Lock()
	grant := server.screenGrants[ticket]
	delete(server.screenGrants, ticket)
	server.screenMu.Unlock()
	if grant != nil && grant.replay != nil {
		grant.replay.Close()
	}
}

func TestContestReplayPrefersOriginalWhenBothClassesComplete(t *testing.T) {
	server, _, result, frame := bothCompleteReplay(t)
	root := server.playerStore.ContestArchiveRoot()

	// Both stored claims are backed by real files, not just flags.
	if replay, err := contests.OpenReplayContext(t.Context(), root, result.ID, result.ArchiveSHA256); err != nil {
		t.Fatalf("original archive does not verify: %v", err)
	} else {
		replay.Close()
	}
	if replay, err := contests.OpenServerDataReplayContext(t.Context(), root, result); err != nil {
		t.Fatalf("server-data sidecar does not verify: %v", err)
	} else {
		replay.Close()
	}

	// The selected source and digest must describe the same file; the playback
	// grant below is created from this exact opener path.
	selection, err := contests.SelectReplayContext(t.Context(), root, result)
	if err != nil {
		t.Fatalf("dual-complete selection failed: %v", err)
	}
	if selection.Source != contests.ReplaySourceArchive || selection.SHA256 != result.ArchiveSHA256 {
		t.Fatalf("selection mixed classes: source=%s sha=%s", selection.Source, selection.SHA256)
	}
	selection.Replay.Close()

	// This is the regression: the old branch opened server data solely because
	// ServerDataComplete was true. Drive the real replay2 command (persistence
	// read, precheck, ticket creation, QSV1 stream), not just the helper, and
	// require the original VIEW2 shape with real viewport frames.
	viewer := replayViewer(7, "127.0.0.1:9031")
	viewer.contestReady.Store(true)
	reply := server.contestReplayMessagesV2(viewer, []string{"events", "replay2", result.ID, "bothvalid1"})
	if len(reply) != 1 {
		t.Fatalf("real replay2 did not answer: %v", reply)
	}
	view := strings.Split(reply[0], "|")
	if len(view) != 9 || view[2] != "VIEW2" || view[4] != result.ID {
		t.Fatalf("original replay was not selected despite both classes being complete: %s", reply[0])
	}
	got := nativeFrame(t, server, view[5], viewer.remoteAddress)
	if len(got) <= 5 || got[0] != 'F' || !bytes.Equal(got[5:], frame) {
		t.Fatalf("selected source did not stream the original viewport: %x", got[:min(len(got), 8)])
	}
	closeReplayGrant(t, server, view[5])
}

func TestContestReplaySourceClassesStaySeparate(t *testing.T) {
	server, _, result, frame := bothCompleteReplay(t)

	// Native-only claims must ignore the unclaimed sidecar file that still
	// exists on disk.
	nativeOnly := result
	nativeOnly.ServerDataComplete, nativeOnly.ServerDataSHA256 = false, ""
	view := strings.Split(server.createContestReplay(replayViewer(7, "127.0.0.1:9032"), nativeOnly), "|")
	if len(view) != 7 || view[2] != "VIEW" {
		t.Fatalf("native-only replay changed class: %v", view)
	}
	if got := nativeFrame(t, server, view[3], "127.0.0.1:9032"); len(got) <= 5 || got[0] != 'F' || !bytes.Equal(got[5:], frame) {
		t.Fatal("native-only replay did not stream the original viewport")
	}
	closeReplayGrant(t, server, view[3])

	// Server-data-only claims must stay explicitly labelled as a schematic and
	// must not borrow the original archive's digest or file.
	dataOnly := result
	dataOnly.VideoComplete, dataOnly.ArchiveSHA256 = false, ""
	view = strings.Split(server.createContestReplay(replayViewer(7, "127.0.0.1:9032"), dataOnly), "|")
	if len(view) != 8 || view[2] != "VIEW" || view[7] != contests.ServerDataReplayFormat {
		t.Fatalf("server-only replay lost its schematic marker: %v", view)
	}
	selection, err := contests.SelectReplayContext(t.Context(), server.playerStore.ContestArchiveRoot(), dataOnly)
	if err != nil {
		t.Fatalf("server-only selection failed: %v", err)
	}
	if selection.Source != contests.ReplaySourceServerData || selection.SHA256 != dataOnly.ServerDataSHA256 {
		t.Fatalf("server-only selection mixed classes: source=%s sha=%s", selection.Source, selection.SHA256)
	}
	selection.Replay.Close()
	chunk := server.spectatorScreenReply("127.0.0.1:9032", screenRequest(view[3], 'V', binary.BigEndian.AppendUint32(nil, 0x80000000)))
	if len(chunk) < 15 || chunk[0] != 'C' {
		t.Fatalf("server-data-only replay did not stream its own data: %x", chunk)
	}
	closeReplayGrant(t, server, view[3])
}

func TestContestReplayDamagedOriginalFallsBackToMarkedSchematic(t *testing.T) {
	server, _, result, _ := bothCompleteReplay(t)
	root := server.playerStore.ContestArchiveRoot()
	nativePath := filepath.Join(root, result.ID+".qcr")
	if err := os.WriteFile(nativePath, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	server.logWriter = &logs

	view := strings.Split(server.createContestReplay(replayViewer(7, "127.0.0.1:9033"), result), "|")
	if len(view) != 8 || view[2] != "VIEW" || view[7] != contests.ServerDataReplayFormat {
		t.Fatalf("damaged original did not fall back to a clearly labelled schematic: %v", view)
	}
	if !strings.Contains(logs.String(), "contest_replay_schematic_fallback") || !strings.Contains(logs.String(), contests.ReplayFailureCorrupt) {
		t.Fatalf("fallback reason was not recorded: %s", logs.String())
	}
	chunk := server.spectatorScreenReply("127.0.0.1:9033", screenRequest(view[3], 'V', binary.BigEndian.AppendUint32(nil, 0x80000000)))
	if len(chunk) < 15 || chunk[0] != 'C' {
		t.Fatalf("fallback schematic did not play: %x", chunk)
	}
	closeReplayGrant(t, server, view[3])

	// Corrupt both classes: playback must fail instead of silently claiming one.
	// The schematic marker remains only when the server-data sidecar is usable.
	if err := os.WriteFile(filepath.Join(contests.ServerDataRoot(root), result.ID+".qcr"), []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if msg := server.createContestReplay(replayViewer(7, "127.0.0.1:9033"), result); !strings.Contains(msg, "|ERR|") {
		t.Fatalf("two damaged classes produced a replay: %s", msg)
	}
}

func TestContestReplayDeniesUnauthenticatedAndInRoomRequests(t *testing.T) {
	server, _, result, _ := bothCompleteReplay(t)
	token := "security1"
	anonymous := &connectionSession{}
	if got := server.executeContestCommand(anonymous, []string{"events", "replay2", result.ID, token}); len(got) == 0 || !strings.Contains(got[0], "|ERR|") {
		t.Fatalf("unauthenticated replay was not denied: %v", got)
	}
	// Cross-account replay remains public to logged-in players by existing
	// policy, but a player who is still in a room is denied. Token and run ID
	// stay bound, so a stale/mismatched request cannot open a grant.
	inRoom := replayViewer(7, "127.0.0.1:9034")
	inRoom.RoomID = 63
	inRoom.contestReady.Store(true)
	if got := server.contestReplayMessagesV2(inRoom, []string{"events", "replay2", result.ID, token}); len(got) != 1 || !strings.Contains(got[0], "|REPLAYERR2|") {
		t.Fatalf("in-room replay was not denied: %v", got)
	}
	out := replayViewer(8, "127.0.0.1:9035")
	out.contestReady.Store(true)
	badToken := server.contestReplayMessagesV2(out, []string{"events", "replay2", result.ID, "bad token"})
	if len(badToken) != 1 || !strings.Contains(badToken[0], "|REPLAYERR2|") {
		t.Fatalf("invalid token was accepted: %v", badToken)
	}
}

// bothCompleteSceneV2Replay records the original through the real QSC2 scene
// upload path (asset + full QSC2 frames), not the JPEG compatibility path. The
// returned encoded frame is the exact bytes stored in the native archive.
func bothCompleteSceneV2Replay(t *testing.T) (*Server, contests.Result, [][]byte) {
	t.Helper()
	server, owner, run := newServerDataParty(t, contests.Speedrun, 1649)
	parts := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(parts) != 6 {
		t.Fatalf("source grant: %v", parts)
	}
	ticket := parts[3]
	rawAsset, encodedAsset := sceneTestAsset(t)
	if response := sceneTestUpload(t, server, ticket, 'A', 1, encodedAsset, 58000); response != 'S' && response != 'B' {
		t.Fatalf("real scene material rejected: %c", response)
	}
	var frames [][]byte
	for index := uint32(1); index <= 2; index++ {
		raw := sceneTestFrame(index, rawAsset[4:36])
		frames = append(frames, append([]byte(nil), raw...))
		encoded := sceneTestZip(t, raw)
		server.screenMu.Lock()
		server.screenGrants[ticket].scene.at = time.Time{}
		server.screenMu.Unlock()
		if response := sceneTestUpload(t, server, ticket, 'S', index+1, encoded, 58000); response != 'S' && response != 'B' {
			t.Fatalf("real QSC2 frame %d rejected: %c", index, response)
		}
	}
	if !run.archive.SceneFormat() {
		t.Fatal("scene-v2 fixture did not select the original drawing format")
	}
	result := finishBothClassRun(t, server, owner, run)
	if !result.VideoComplete || !result.ServerDataComplete {
		t.Fatalf("scene fixture is not dual-complete: video=%t data=%t", result.VideoComplete, result.ServerDataComplete)
	}
	return server, result, frames
}

func firstCompleteScenePayload(t *testing.T, server *Server, ticket, remote string) []byte {
	t.Helper()
	for attempt := 0; attempt < 12; attempt++ {
		chunk := server.spectatorScreenReply(remote, screenRequest(ticket, 'V', binary.BigEndian.AppendUint32(nil, 0x80000000)))
		if len(chunk) == 0 {
			t.Fatal("scene replay closed")
		}
		if chunk[0] == 'W' {
			continue
		}
		if len(chunk) < 15 || chunk[0] != 'C' {
			t.Fatalf("unexpected scene replay packet: %x", chunk[:min(len(chunk), 16)])
		}
		if chunk[1] != 'S' || chunk[2]&1 == 0 {
			continue // material prerequisite or a non-final fragment
		}
		if binary.BigEndian.Uint32(chunk[7:11]) != uint32(len(chunk)-15) || binary.BigEndian.Uint32(chunk[11:15]) != 0 {
			t.Fatalf("scene frame fragment was not complete: total=%d offset=%d payload=%d",
				binary.BigEndian.Uint32(chunk[7:11]), binary.BigEndian.Uint32(chunk[11:15]), len(chunk)-15)
		}
		return append([]byte(nil), chunk[15:]...)
	}
	t.Fatal("no complete scene frame arrived")
	return nil
}

func TestContestSceneV2ReplayPrefersOriginalWhenBothClassesComplete(t *testing.T) {
	server, result, rawFrames := bothCompleteSceneV2Replay(t)
	root := server.playerStore.ContestArchiveRoot()
	if replay, err := contests.OpenServerDataReplayContext(t.Context(), root, result); err != nil {
		t.Fatalf("scene fixture sidecar does not verify: %v", err)
	} else {
		replay.Close()
	}
	selection, err := contests.SelectReplayContext(t.Context(), root, result)
	if err != nil {
		t.Fatalf("scene dual-complete selection failed: %v", err)
	}
	if selection.Source != contests.ReplaySourceArchive || selection.SHA256 != result.ArchiveSHA256 {
		t.Fatalf("scene selection mixed classes: source=%s sha=%s", selection.Source, selection.SHA256)
	}
	selection.Replay.Close()

	view := strings.Split(server.createContestReplay(replayViewer(7, "127.0.0.1:9036"), result), "|")
	if len(view) != 7 || view[2] != "VIEW" {
		t.Fatalf("scene original was not selected: %v", view)
	}
	payload := firstCompleteScenePayload(t, server, view[3], "127.0.0.1:9036")
	raw, err := scenedata.Inflate(payload, scenedata.MaxFrame)
	matched := false
	for _, want := range rawFrames {
		matched = matched || bytes.Equal(raw, want)
	}
	if err != nil || !matched {
		t.Fatalf("scene replay streamed a frame outside its original archive: got %d bytes err=%v", len(raw), err)
	}
	t.Logf("scene-v2 original selected: kind=%s map=%d elapsed=%d recording=%d video=%t data=%t archive_sha=%s qsc2=%d bytes",
		result.Kind, result.MapID, result.ElapsedMS, result.RecordingMS, result.VideoComplete, result.ServerDataComplete, result.ArchiveSHA256, len(raw))
	closeReplayGrant(t, server, view[3])
}

// TestContestReplayV2PrecheckAcceptsValidOriginalWhenSidecarSHAMissing drives
// the real replay2 command and its persistence read. A sidecar flag without a
// digest must not pre-reject the valid original; ranking semantics and
// ReplaySHA256() remain untouched.
func TestContestReplayV2PrecheckAcceptsValidOriginalWhenSidecarSHAMissing(t *testing.T) {
	server, _, result, frame := bothCompleteReplay(t)
	if result.ServerDataSHA256 == "" {
		t.Fatal("fixture sidecar digest unexpectedly empty")
	}
	result.ServerDataSHA256 = ""
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	database, err := sql.Open("sqlite", filepath.Join(filepath.Dir(server.playerStore.ContestArchiveRoot()), "accounts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.ExecContext(t.Context(), `UPDATE contest_runs SET result_json=? WHERE id=?`, string(encoded), result.ID); err != nil {
		t.Fatal(err)
	}
	viewer := replayViewer(7, "127.0.0.1:9039")
	viewer.contestReady.Store(true)
	reply := server.contestReplayMessagesV2(viewer, []string{"events", "replay2", result.ID, "precheck1"})
	if len(reply) != 1 {
		t.Fatalf("replay2 precheck rejected a valid original: %v", reply)
	}
	parts := strings.Split(reply[0], "|")
	if len(parts) != 9 || parts[2] != "VIEW2" || parts[4] != result.ID {
		t.Fatalf("replay2 did not open the original: %s", reply[0])
	}
	got := nativeFrame(t, server, parts[5], "127.0.0.1:9039")
	if len(got) <= 5 || got[0] != 'F' || !bytes.Equal(got[5:], frame) {
		t.Fatalf("replay2 precheck path did not stream the original viewport: %x", got[:min(len(got), 8)])
	}
	t.Logf("real replay2 with server_data_complete=true, server_data_sha256 empty: VIEW2 fields=%d source=original", len(parts))
	closeReplayGrant(t, server, parts[5])
}
