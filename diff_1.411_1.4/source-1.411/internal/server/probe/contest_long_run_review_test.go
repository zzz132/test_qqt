package probe

// This file is a protocol/persistence regression review for the reported
// long low-tier Black Dragon Kingdom run. It uses synthetic clocks and a
// temporary SQLite database. It does not wait for a real 20/25/45 minute
// match and does not claim native session or production reproduction.

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/contests"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

const longRunReportedSeconds = uint32(20 * 60)

// Continue.ini [continue4] is 1616..1622. The server action catalog also
// names that route 黑龙王国; deriving the first stage here avoids a second
// client-resource load in this focused persistence review.
func blackDragonLowTierMap(t *testing.T) uint32 {
	t.Helper()
	for _, route := range activities.AdventureRoutes() {
		if route.Name == "黑龙王国" {
			if route.FirstMap != 1616 || route.LastMap != 1622 {
				t.Fatalf("installed Black Dragon route changed: %d..%d", route.FirstMap, route.LastMap)
			}
			return route.FirstMap
		}
	}
	t.Fatal("server adventure catalog has no 黑龙王国 route")
	return 0
}

func hasLongRunEvent(messages []string, event, id string) bool {
	for _, message := range messages {
		parts := strings.Split(message, "|")
		if len(parts) >= 4 && parts[2] == event && parts[3] == id {
			return true
		}
	}
	return false
}

func longRunCompleteArchive(t *testing.T, root, id string, metadata []byte, elapsed uint32) contests.ArchiveSummary {
	t.Helper()
	archive, err := contests.NewArchive(root, id, metadata)
	if err != nil {
		t.Fatal(err)
	}
	var frame bytes.Buffer
	if err = jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	for at := uint32(0); at < elapsed; at += 2000 {
		if err = archive.Frame(at, frame.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if err = archive.Frame(elapsed, frame.Bytes()); err != nil {
		t.Fatal(err)
	}
	summary, err := archive.Close(elapsed)
	if err != nil || !summary.VideoComplete {
		t.Fatalf("valid low-tier recording fixture failed: %+v %v", summary, err)
	}
	return summary
}

func TestContestLowTierBlackDragonLongDurationsPersistPublishAndRank(t *testing.T) {
	mapID := blackDragonLowTierMap(t)
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "long-run.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := &Server{playerStore: store, logWriter: io.Discard}
	ended := time.Now()
	// 1 ms before the reported 20-minute mark, exactly at it, and after it,
	// plus the ordinary 25-minute and 45-minute total durations. ElapsedMS is
	// uint32, so all of these must survive JSON, SQLite and the board verbatim.
	durations := []uint32{
		longRunReportedSeconds*1000 - 1,
		longRunReportedSeconds * 1000,
		longRunReportedSeconds*1000 + 1,
		25 * 60 * 1000,
		45 * 60 * 1000,
	}
	for index, elapsed := range durations {
		uin := uint32(1100000 + index)
		result := bestProtocolResult(t, server, uin, 1, contests.LowTier, mapID, elapsed, 0, true, ended)
		if result.Status != "cleared" || result.ElapsedMS != elapsed || result.RecordingMS != elapsed {
			t.Fatalf("duration %d was not saved exactly: %+v", elapsed, result)
		}
		if result.MapID != mapID || result.Kind != contests.LowTier || !result.InformationComplete || !result.VideoComplete || result.ArchiveSHA256 == "" {
			t.Fatalf("duration %d lost identity/evidence: %+v", elapsed, result)
		}
		stored, err := store.ContestResult(t.Context(), result.ID)
		if err != nil || stored.ElapsedMS != elapsed || stored.RecordingMS != elapsed || stored.Status != "cleared" {
			t.Fatalf("duration %d changed after durable read: %+v %v", elapsed, stored, err)
		}
		replay, err := contests.OpenReplay(store.ContestArchiveRoot(), result.ID, result.ArchiveSHA256)
		if err != nil {
			t.Fatalf("duration %d archive is invalid: %v", elapsed, err)
		}
		complete := replay.CompleteVideo(result.RecordingMS)
		if err = replay.Close(); err != nil {
			t.Fatal(err)
		}
		if !complete {
			t.Fatalf("duration %d archive lacks continuous frame coverage", elapsed)
		}
		session := bestProtocolSession(uin)
		messages := server.executeContestCommand(session, []string{"events", "select", result.ID})
		if !hasLongRunEvent(messages, "SELECTED", result.ID) {
			t.Fatalf("duration %d was not publishable through the authenticated command: %v", elapsed, messages)
		}
		selected, err := store.ContestSelection(t.Context(), uin, contests.LowTier, ended)
		if err != nil || selected != result.ID {
			t.Fatalf("duration %d selection was not durable: %q %v", elapsed, selected, err)
		}
	}

	board, err := store.ContestLeaderboard(t.Context(), persistence.ContestDay(ended), contests.LowTier, mapID)
	if err != nil || len(board) != len(durations) {
		t.Fatalf("board did not retain all long runs: %d %v", len(board), err)
	}
	for index, entry := range board {
		wantElapsed := durations[index]
		if entry.Rank != index+1 || entry.Result.MapID != mapID || entry.Result.ElapsedMS != wantElapsed ||
			entry.Result.Status != "cleared" || !entry.Result.InformationComplete || !entry.Result.VideoComplete {
			t.Fatalf("board row %d lost exact duration/status: %+v", index, entry)
		}
	}

	// The legacy board command is the publishing path used by the paired
	// client. Its decimal fields must retain every uint32 millisecond value.
	session := bestProtocolSession(1100000)
	messages := server.executeContestCommand(session, []string{"events", "board", "lowtier", strconv.FormatUint(uint64(mapID), 10), "0"})
	seen := make(map[uint32]bool)
	for _, message := range messages {
		parts := strings.Split(message, "|")
		if len(parts) < 17 || parts[2] != "ROW" {
			continue
		}
		elapsed, parseErr := strconv.ParseUint(parts[8], 10, 32)
		if parseErr != nil {
			t.Fatalf("board elapsed is not a uint32 decimal: %q", parts[8])
		}
		if parts[7] != strconv.FormatUint(uint64(mapID), 10) || parts[11] != "cleared" || parts[12] != "true" || parts[13] != "true" || parts[16] != "1400" {
			t.Fatalf("board row lost map/status/evidence: %v", parts)
		}
		seen[uint32(elapsed)] = true
	}
	for _, elapsed := range durations {
		if !seen[elapsed] {
			t.Fatalf("legacy board omitted or truncated duration %d: %v", elapsed, messages)
		}
	}
}

func TestContestStartupInterruptCannotBeOverwrittenAsCleared(t *testing.T) {
	mapID := blackDragonLowTierMap(t)
	for index, elapsed := range []uint32{60 * 1000, 45 * 60 * 1000} {
		t.Run(strconv.FormatUint(uint64(elapsed), 10), func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "interrupted.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			uin := uint32(1100900 + index)
			profile := game.DefaultPlayerProfile()
			profile.PlayerID = 2
			if err = store.Save(t.Context(), uin, profile); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			tier := byte(9)
			initial := contests.Result{
				ID: fmt.Sprintf("%032x", uint64(uin)*100+1), UIN: uin, Nickname: "中断回归",
				Kind: contests.LowTier, MapID: mapID, CurrentMapID: mapID,
				Status: "running", StartedAt: now.Add(-time.Duration(elapsed) * time.Millisecond),
				RuleVersion: contests.CurrentRuleVersion, Metadata: []byte(`{"schema":1,"fixture":"long-run-interrupt"}`),
				CombatTier: &tier, CombatHP: 1400, CombatRole: 2,
			}
			if _, err = store.StartContest(t.Context(), initial); err != nil {
				t.Fatal(err)
			}
			before, err := store.ContestResult(t.Context(), initial.ID)
			if err != nil || before.Status != "running" {
				t.Fatalf("start did not persist a running row: %+v %v", before, err)
			}
			summary := longRunCompleteArchive(t, store.ContestArchiveRoot(), initial.ID, initial.Metadata, elapsed)

			// This is exactly the server-startup cleanup path: an unfinished
			// durable row becomes interrupted and its evidence flags are cleared.
			interruptedAt := now.Add(time.Second)
			if err = store.InterruptContests(t.Context(), interruptedAt); err != nil {
				t.Fatal(err)
			}
			stored, err := store.ContestResult(t.Context(), initial.ID)
			if err != nil || stored.Status != "interrupted" || !stored.Finished() ||
				stored.InformationComplete || stored.VideoComplete || stored.ElapsedMS != 0 {
				t.Fatalf("startup audit did not preserve interrupted state: %+v %v", stored, err)
			}

			// A complete-looking cleared submission, including a real archive
			// checksum, must not turn the interrupted row into a win.
			attempt := persistence.ContestFinish{
				Status: "cleared", ElapsedMS: elapsed, RecordingMS: elapsed,
				ClearedStages: 7, CurrentMapID: mapID, InformationComplete: true,
				VideoComplete: summary.VideoComplete, ArchiveSHA256: summary.SHA256,
			}
			returned, err := store.FinishContest(t.Context(), initial.ID, attempt, interruptedAt.Add(time.Second))
			if err != nil {
				t.Fatalf("cleared retry rejected with an unexpected error: %v", err)
			}
			if returned.Status != "interrupted" || returned.ElapsedMS != 0 || returned.InformationComplete ||
				returned.VideoComplete || returned.ArchiveSHA256 != "" || returned.ClearedStages != 0 {
				t.Fatalf("cleared retry overwrote interrupted evidence: %+v", returned)
			}
			after, err := store.ContestResult(t.Context(), initial.ID)
			if err != nil || after.Status != "interrupted" || after.ElapsedMS != 0 || after.VideoComplete ||
				after.InformationComplete || after.ArchiveSHA256 != "" {
				t.Fatalf("interrupted row changed after cleared retry: %+v %v", after, err)
			}
			if !after.FinishedAt.Equal(interruptedAt.UTC()) {
				t.Fatalf("interrupted timestamp changed: got %s want %s", after.FinishedAt, interruptedAt.UTC())
			}
			if used, err := store.ContestAttemptsForKind(t.Context(), uin, contests.LowTier, initial.StartedAt); err != nil || used != 1 {
				t.Fatalf("interrupted attempt was lost or refunded: %d %v", used, err)
			}
			board, err := store.ContestLeaderboard(t.Context(), persistence.ContestDay(interruptedAt), contests.LowTier, mapID)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range board {
				if entry.Result.ID == initial.ID {
					t.Fatalf("interrupted row was published as a win: %+v", entry)
				}
			}
		})
	}
}
