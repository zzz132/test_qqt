package probe

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func personalContestFixture(t *testing.T) (*Server, time.Time) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "events.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return &Server{playerStore: store, logWriter: io.Discard}, time.Date(2026, 10, 5, 12, 0, 0, 0, time.FixedZone("CST", 8*3600))
}

func personalContestResult(t *testing.T, server *Server, uin uint32, seq int, kind contests.Kind, status string, info, video, selectIt bool, now time.Time) string {
	t.Helper()
	if err := server.playerStore.Save(t.Context(), uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("%032x", uint64(uin)*100+uint64(seq))
	mapID := uint32(1649)
	if kind == contests.Damage {
		mapID = 1650
	}
	initial := contests.Result{ID: id, UIN: uin, Nickname: "fixture", Kind: kind, MapID: mapID, StartedAt: now.Add(-time.Minute), Status: "running", Metadata: []byte(`{}`)}
	if kind == contests.LowTier {
		tier := byte(9)
		initial.CombatTier = &tier
		initial.CombatHP = 1400
	}
	_, err := server.playerStore.StartContest(t.Context(), initial)
	if err != nil {
		t.Fatal(err)
	}
	if status != "running" {
		finish := persistence.ContestFinish{Status: status, ElapsedMS: 60000, Damage: 35500, ClearedStages: 2, InformationComplete: info, VideoComplete: video, ArchiveSHA256: strings.Repeat("f", 64)}
		if kind == contests.Speedrun {
			finish.Damage = 0
		}
		if _, err = server.playerStore.FinishContest(t.Context(), id, finish, now); err != nil {
			t.Fatal(err)
		}
	}
	if selectIt {
		if err = server.playerStore.SelectContest(t.Context(), uin, id, now); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func personalRecord(t *testing.T, messages []string, kind string) []string {
	t.Helper()
	for _, message := range messages {
		parts := strings.Split(message, "|")
		if len(parts) > 2 && parts[2] == kind {
			return parts
		}
	}
	t.Fatalf("missing %s in %v", kind, messages)
	return nil
}

func TestContestPersonalRankMatchesAuthoritativeTiesBeyondFirstPage(t *testing.T) {
	for _, kind := range []contests.Kind{contests.Speedrun, contests.Damage, contests.LowTier} {
		t.Run(string(kind), func(t *testing.T) {
			server, now := personalContestFixture(t)
			for i := uint32(1); i <= 12; i++ {
				personalContestResult(t, server, 1000000+i, 1, kind, "cleared", true, true, true, now)
			}
			messages := server.contestPersonalMessages(1000012, kind, now)
			rank := personalRecord(t, messages, "MYRANK")
			width := 12
			if kind == contests.LowTier {
				width = 13
			}
			if len(rank) != width || rank[6] != "12" || rank[7] != "ranked" {
				t.Fatalf("personal rank=%v", rank)
			}
			mapID := uint32(1649)
			if kind == contests.Damage {
				mapID = 1650
			}
			board, err := server.playerStore.ContestLeaderboard(t.Context(), persistence.ContestDay(now), kind, mapID)
			if err != nil || len(board) != 12 || board[11].Rank != 12 || board[11].Result.ID != rank[4] {
				t.Fatalf("rank diverged from board: %v %v", board, err)
			}
			// A new session has no private rank cache to reconstruct incorrectly.
			again := server.contestPersonalMessages(1000012, kind, now)
			if strings.Join(again, "\n") != strings.Join(messages, "\n") {
				t.Fatal("relogin changed current rank")
			}
		})
	}
}

func TestContestPersonalEligibilityAndLatestAreSeparateFromPublished(t *testing.T) {
	for _, tc := range []struct {
		name, status, want    string
		info, video, selected bool
	}{
		{"running", "running", "running", false, false, false},
		{"saved_not_published", "cleared", "unpublished", true, true, false},
		{"failed", "failed", "not_cleared", true, true, true},
		{"quit", "quit", "not_cleared", true, true, true},
		{"missing_information", "cleared", "incomplete", false, true, true},
		{"uncertified_first", "cleared", "pending_video", true, false, true},
		{"certified", "cleared", "ranked", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, now := personalContestFixture(t)
			id := personalContestResult(t, server, 1000001, 1, contests.Speedrun, tc.status, tc.info, tc.video, tc.selected, now)
			messages := server.contestPersonalMessages(1000001, contests.Speedrun, now)
			rank, latest := personalRecord(t, messages, "MYRANK"), personalRecord(t, messages, "LATEST")
			if rank[7] != tc.want || latest[4] != id || latest[6] != tc.status {
				t.Fatalf("wrong personal state: %v", messages)
			}
			if tc.want != "ranked" && rank[6] != "0" {
				t.Fatalf("invented rank: %v", rank)
			}
			if !tc.selected && rank[4] != "" {
				t.Fatal("saved result was automatically published")
			}
		})
	}
	server, now := personalContestFixture(t)
	old := personalContestResult(t, server, 1000001, 1, contests.Speedrun, "cleared", true, true, true, now)
	newer := personalContestResult(t, server, 1000001, 2, contests.Speedrun, "quit", true, true, false, now.Add(time.Minute))
	messages := server.contestPersonalMessages(1000001, contests.Speedrun, now.Add(time.Minute))
	if rank := personalRecord(t, messages, "MYRANK"); rank[4] != old || rank[6] != "1" {
		t.Fatalf("quit replaced selected result: %v", rank)
	}
	if latest := personalRecord(t, messages, "LATEST"); latest[4] != newer || latest[6] != "quit" {
		t.Fatalf("latest record missing: %v", latest)
	}
	if used, err := server.playerStore.ContestAttempts(t.Context(), 1000001, now); err != nil || used != 2 {
		t.Fatalf("attempt count=%d %v", used, err)
	}
}

func TestContestPersonalNeverInventsRankOnReadFailureOrNewDay(t *testing.T) {
	server, now := personalContestFixture(t)
	personalContestResult(t, server, 1000001, 1, contests.Damage, "timeout", true, true, true, now)
	if used, err := server.playerStore.ContestAttempts(t.Context(), 1000001, now); err != nil || used != 0 {
		t.Fatalf("damage consumed speedrun attempts: %d %v", used, err)
	}
	if rank := personalRecord(t, server.contestPersonalMessages(1000001, contests.Damage, now.AddDate(0, 0, 1)), "MYRANK"); rank[6] != "0" || rank[7] != "unpublished" {
		t.Fatalf("yesterday shown as today's rank: %v", rank)
	}
	server.playerStore.Close()
	if rank := personalRecord(t, server.contestPersonalMessages(1000001, contests.Damage, now), "MYRANK"); rank[6] != "0" || rank[7] != "unavailable" {
		t.Fatalf("failed read invented rank: %v", rank)
	}
}

func TestContestPersonalRecordsFitAuthenticatedNotification(t *testing.T) {
	server, now := personalContestFixture(t)
	personalContestResult(t, server, 1000001, 1, contests.Speedrun, "cleared", true, true, true, now)
	template := taskPacketForTest(t, game.TaskActionCommand, 1000001, 2, 2)
	for _, message := range server.contestPersonalMessages(1000001, contests.Speedrun, now) {
		if _, err := game.BuildLocalRawSectionChatNotification(template, message); err != nil {
			t.Fatalf("notice cannot be sent: %v", err)
		}
	}
}

func TestContestFinishPushesSavedStateOnlyAfterSuccessfulCommit(t *testing.T) {
	server, owner, _ := contestTestParty(t)
	run := server.contest(99)
	left, right := net.Pipe()
	defer right.Close()
	defer left.Close()
	right.SetReadDeadline(time.Now().Add(5 * time.Second))
	owner.connection = left
	owner.notePacket(taskPacketForTest(t, game.TaskActionCommand, owner.UIN, 2, 2))
	server.liveSessions[left] = owner
	cleanupTestTCPSenders(t, server)
	db, err := sql.Open("sqlite", filepath.Join(filepath.Dir(server.playerStore.ContestArchiveRoot()), "events.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER synthetic_finish_failure BEFORE UPDATE OF status ON contest_runs BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}
	run.mu.Lock()
	run.finishingAt = time.Now()
	run.finishStatus = "timeout"
	run.result.Damage = 35500
	run.attested = true
	run.mu.Unlock()
	server.finalizeContest(99)
	server.liveMu.RLock()
	senders := len(server.tcpSenders)
	server.liveMu.RUnlock()
	if senders != 0 {
		t.Fatal("failed save emitted success/state notifications")
	}
	stored, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil || stored.Finished() {
		t.Fatalf("failed save presented as finished: %+v %v", stored, err)
	}
	if _, err = db.Exec(`DROP TRIGGER synthetic_finish_failure`); err != nil {
		t.Fatal(err)
	}
	reads := readChatPackets(right, 9)
	server.finalizeContest(99)
	stored, err = server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil || !stored.Finished() || stored.Damage != 35500 {
		t.Fatalf("result not durable before notification: %+v %v", stored, err)
	}
	var messages []byte
	for i := 0; i < 9; i++ {
		read := <-reads
		if read.err != nil {
			t.Fatal(read.err)
		}
		packet, err := game.InspectLocalPacket(read.packet)
		if err != nil || packet.Command != game.SectionChatNotifyCommand {
			t.Fatalf("wrong private notice: %+v %v", packet, err)
		}
		messages = append(messages, packet.Payload...)
	}
	for _, expected := range []string{"|END|" + run.id, "|STATUS|0|", "|MYRANK|damage||0|0|unpublished", "|LATEST|damage|" + run.id} {
		if !bytes.Contains(messages, []byte(expected)) {
			t.Fatalf("missing %s", expected)
		}
	}
	if selected, err := server.playerStore.ContestSelection(t.Context(), owner.UIN, contests.Damage, time.Now()); err != nil || selected != "" {
		t.Fatalf("finish auto-published: %s %v", selected, err)
	}
}
