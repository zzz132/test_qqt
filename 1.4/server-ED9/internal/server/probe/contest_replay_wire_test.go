package probe

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/scenedata"
	"qqtang/internal/protocol/game"
)

type contestNativeReply struct {
	accepted, published bool
	ack                 uint32
	status              int
	raw                 []byte
}

// The explicit executable is built from scripts/fixtures with the production
// C++ receiver headers. Its only native dependency is the read-only zlib DLL.
// The resulting decoded-frame ACK is sent back to the real Go QSV1 handler.
func contestNativeReceiver(t *testing.T) func([]byte) contestNativeReply {
	t.Helper()
	path := os.Getenv("QQT_TEST_CONTEST_RECEIVER")
	if path == "" {
		t.Skip("explicit independently compiled C++ receiver fixture required")
	}
	command := exec.Command(path, filepath.Join(os.Getenv("QQT_TEST_CLIENT_ROOT"), "zlib1.dll"))
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var errors bytes.Buffer
	command.Stderr = &errors
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		input.Close()
		if err := command.Wait(); err != nil {
			t.Errorf("native receiver: %v %s", err, &errors)
		}
	})
	reader := bufio.NewReader(output)
	return func(packet []byte) contestNativeReply {
		t.Helper()
		if _, err := fmt.Fprintln(input, hex.EncodeToString(packet)); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("native receiver output: %v", err)
		}
		fields := strings.Fields(line)
		if len(fields) != 5 {
			t.Fatalf("native receiver malformed response: %q", line)
		}
		ack, err := strconv.ParseUint(fields[2], 10, 32)
		status, err2 := strconv.Atoi(fields[3])
		if err != nil || err2 != nil {
			t.Fatal("native receiver invalid ACK/status")
		}
		var raw []byte
		if fields[4] != "-" {
			raw, err = hex.DecodeString(fields[4])
			if err != nil {
				t.Fatal(err)
			}
		}
		return contestNativeReply{fields[0] == "1", fields[1] == "1", uint32(ack), status, raw}
	}
}

func TestContestWireRecordingCommitBoardAndNativeReplay(t *testing.T) {
	receive := contestNativeReceiver(t)
	server, owner, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
	upload := contestWireDamage(t, server, owner)
	if upload(1, 10, 100) != "A" || upload(1, 10, 100) != "A" || upload(2, 20, 200) != "A" {
		t.Fatal("authenticated upload or exact retry failed")
	}
	// An actual reliable scene event changes the reconstructed player state.
	move, err := (game.PlayerMove{PlayerID: 2, SeqReply: 1, Entries: []game.PlayerMoveEntry{{PlayerID: 2, Move: game.PlayerMoveSequence{Sequence: 1, TimeStamp: 20, CurrentPosX: 80, CurrentPosY: 60, EndPosX: 80, EndPosY: 60, Speed: 5}}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	moved := sendAdventureTransitionEvent(t, server, owner, 1, game.PlayerMoveSchema, move)
	if !moved.handled || len(moved.response) == 0 || run.dataFailed {
		t.Fatalf("reliable movement not recorded: %s %s", moved.result, run.dataError)
	}
	contestWireCommand(t, server, owner, fmt.Sprintf("/qqt events attest %s 1 100 0", run.id))
	ack := contestWireCommand(t, server, owner, fmt.Sprintf("/qqt events attest %s 2 300 0", run.id))
	if !bytes.Contains(ack, []byte("|2|300|0|matched")) {
		t.Fatal("latest summary not acknowledged")
	}
	// Produce terminal state through the real death dispatcher and settlement,
	// rather than setting a finished flag or writing a synthetic score.
	body, _ := (game.PlayerDeathEvent{PlayerID: 2, ClientTime: 30, PosX: 80, PosY: 60}).MarshalNetworkBinary()
	terminal := sendAdventureTransitionEvent(t, server, owner, 2, game.NotifyPlayerDieEvent, body)
	if !terminal.completeAdventureAfterSend || terminal.adventureRoomSettlement == nil {
		t.Fatalf("death did not request authoritative settlement: %+v", terminal)
	}
	// Force one temporary SQLite update failure, then release it. Only this
	// fixture's private accounts.sqlite is ever opened by the second handle.
	database, err := sql.Open("sqlite", filepath.Join(filepath.Dir(server.playerStore.ContestArchiveRoot()), "accounts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = database.ExecContext(t.Context(), `CREATE TRIGGER fixture_contest_failure BEFORE UPDATE ON contest_runs BEGIN SELECT RAISE(ABORT,'fixture temporary failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	var frozenDamage uint64
	receipts := contestWireAction(t, server, owner, func(_ []byte) {
		if err := server.completeAdventureRoomMatch(owner, "contest-wire-fixture", *terminal.adventureRoomSettlement); err != nil {
			t.Fatal(err)
		}
		run.mu.Lock()
		finish := run.finishingAt
		run.mu.Unlock()
		if server.finalizeContestAt(run.gameID, finish.Add(time.Second), true) {
			t.Fatal("minimum terminal drain bypassed")
		}
		// true means the drain loop is handled (including a scheduled save
		// retry), not that SQLite committed. Check persisted/runtime facts.
		server.finalizeContestAt(run.gameID, finish.Add(3*time.Second), true)
		stored, err := server.playerStore.ContestResult(t.Context(), run.id)
		if err != nil || stored.Status != "running" {
			t.Fatal("failed commit exposed finished score", err)
		}
		run.mu.Lock()
		if run.finishSnapshot == nil || run.finished || run.finishRetries != 1 {
			run.mu.Unlock()
			t.Fatal("failed commit discarded immutable snapshot")
		}
		frozenDamage = run.finishSnapshot.Damage
		run.mu.Unlock()
		if _, err = database.ExecContext(t.Context(), `DROP TRIGGER fixture_contest_failure`); err != nil {
			t.Fatal(err)
		}
		if !server.finalizeContestAt(run.gameID, finish.Add(4*time.Second), true) {
			t.Fatal("retry failed to commit frozen real evidence")
		}
	})
	result, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil || !result.InformationComplete || !result.ServerDataComplete || result.VideoComplete || result.Damage != 300 || result.Damage != frozenDamage {
		t.Fatalf("recorded result differs: %+v %v", result, err)
	}
	if !bytes.Contains(receipts, []byte("|END|"+run.id+"|failed|")) || !bytes.Contains(receipts, []byte("|false|true|1|complete")) {
		t.Fatalf("committed data receipt not delivered: %s", receipts)
	}
	if upload(3, 40, 999) != "E" {
		t.Fatal("closed match accepted another damage event")
	}
	contestWireCommand(t, server, owner, "/qqt events select "+run.id)
	board := contestWireCommand(t, server, owner, "/qqt events list2 board damage 1650 0 wireboard")
	if !bytes.Contains(board, []byte("|ROW2|wireboard|board|damage|1650|0|1|"+run.id)) || !bytes.Contains(board, []byte("|ENDLIST2|wireboard|")) {
		t.Fatalf("actual recording did not enter public rank one: %s", board)
	}
	viewer := &connectionSession{UIN: 7, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9007"}
	viewer.liveUIN.Store(7)
	viewer.contestReady.Store(true)
	if err = server.playerStore.Save(t.Context(), 7, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	replay := contestWireCommand(t, server, viewer, "/qqt events replay2 "+run.id+" wirereplay")
	parts := strings.Split(strings.TrimSpace(string(replay)), "|")
	if len(parts) != 10 || parts[2] != "VIEW2" || parts[9] != contests.ServerDataReplayFormat {
		t.Fatalf("reconstruction not explicitly labelled: %s", replay)
	}
	request := func(ack uint32) []byte {
		return server.spectatorScreenReply(viewer.remoteAddress, screenRequest(parts[5], 'V', binary.BigEndian.AppendUint32(nil, ack|0x80000000)))
	}
	first := request(0)
	if len(first) < 16 || first[0] != 'C' {
		t.Fatalf("no first reconstruction frame: %x", first)
	}
	// Deliver only the ending fragment of a real frame. Missing initial data
	// cannot advance the native receiver's decoded-frame ACK.
	offset := (len(first) - 15) / 2
	missing := append(append([]byte(nil), first[:15]...), first[15+offset:]...)
	binary.BigEndian.PutUint32(missing[11:15], uint32(offset))
	if bad := receive(missing); bad.accepted || bad.ack != 0 {
		t.Fatal("native decoder acknowledged a frame with missing fragments")
	}
	corrupt := append([]byte(nil), first...)
	corrupt[len(corrupt)-1] ^= 1
	if bad := receive(corrupt); bad.accepted || bad.ack != 0 {
		t.Fatal("native decoder acknowledged corrupt frame")
	}
	decoded := receive(first)
	if !decoded.accepted || !decoded.published || decoded.ack == 0 {
		t.Fatal("native did not decode and publish first frame")
	}
	initial := append([]byte(nil), decoded.raw...)
	// Withhold a real native ACK: the endpoint must retransmit, and the native
	// decoder must accept the exact retry without publishing/counting twice.
	time.Sleep(260 * time.Millisecond)
	retry := request(0)
	if !bytes.Equal(retry, first) {
		t.Fatal("unacknowledged first frame not retransmitted")
	}
	duplicate := receive(retry)
	if !duplicate.accepted || duplicate.published || duplicate.ack != decoded.ack {
		t.Fatal("native duplicate changed ACK or republished frame")
	}
	deadline := time.Now().Add(5 * time.Second)
	frames := 1
	for decoded.status != 2 && time.Now().Before(deadline) {
		packet := request(decoded.ack) // ACK produced only by the real C++ decoder.
		decoded = receive(packet)
		if !decoded.accepted {
			t.Fatalf("native rejected valid timeline packet: %x", packet[:min(16, len(packet))])
		}
		if decoded.published {
			frames++
			if _, _, err := scenedata.ValidateFrame(decoded.raw); err != nil {
				t.Fatal(err)
			}
		}
		if decoded.status != 2 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if decoded.status != 2 || frames < 2 || bytes.Equal(initial, decoded.raw) || !bytes.Contains(decoded.raw, []byte("damage=300;unknown-native-animation")) {
		t.Fatalf("reconstructed timeline did not finish on decoded terminal ACK: frames=%d status=%d", frames, decoded.status)
	}
	// Release the viewer's real archive handle before faulting temporary files
	// (Windows correctly prevents deleting a recording while it is in use).
	server.executeSpectatorScreenCommand(viewer, []string{"screen", "off"})
	// A previously valid public score must cease to be replay-verifiable when
	// its actual temporary recording is removed/truncated/corrupted. Hash and
	// file-fingerprint checks must run again, not trust the cached valid row.
	path := filepath.Join(contests.ServerDataRoot(server.playerStore.ContestArchiveRoot()), result.ID+".qcr")
	recording, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range []string{"missing", "truncated", "corrupt"} {
		if failure == "missing" {
			err = os.Remove(path)
		} else {
			bad := append([]byte(nil), recording...)
			if failure == "truncated" {
				bad = bad[:len(bad)-1]
			} else {
				bad[len(bad)/2] ^= 1
			}
			err = os.WriteFile(path, bad, 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
		page, err := server.playerStore.ContestBestBoard(t.Context(), contests.Damage, contests.DamageMapID, 0, owner.UIN)
		if err != nil || len(page.Entries) != 0 {
			t.Fatalf("%s recording retained a verified public score: %+v %v", failure, page, err)
		}
		if err = os.WriteFile(path, recording, 0600); err != nil {
			t.Fatal(err)
		}
		page, err = server.playerStore.ContestBestBoard(t.Context(), contests.Damage, contests.DamageMapID, 0, owner.UIN)
		if err != nil || len(page.Entries) != 1 || page.Entries[0].Result.ReplayState != "verified" {
			t.Fatalf("restored fixture bytes failed fresh deep verification: %+v %v", page, err)
		}
	}
	if out := os.Getenv("QQT_SERVER_DATA_VECTOR_DIR"); out != "" {
		for name, data := range map[string][]byte{"wire-first-S.qsv": first, "wire-final-raw.qsc2": decoded.raw, "wire-ACK2.txt": ack, "wire-END.txt": receipts, "wire-board.txt": board} {
			if err := os.WriteFile(filepath.Join(out, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("85B D upload/retry -> real scene/death -> failed SQLite commit/retry -> END -> rank1 -> native decoded %d frames, final ACK %d, clock=%dms; imageComplete=false dataComplete=true", frames, decoded.ack, result.RecordingMS)
}
