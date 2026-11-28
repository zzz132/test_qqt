package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"qqtang/internal/game/contests"
)

type ContestReplayCleanup struct {
	Cutoff       time.Time
	Protected    int
	Deleted      int
	DeletedBytes int64
	Skipped      int
}

// PruneContestReplays removes only known, finished, expired run files. It
// reads scores, never deletes/rewrites player or score rows, and never follows
// a per-file link or touches an in-progress .partial recording.
func (store *PlayerStore) PruneContestReplays(ctx context.Context, now time.Time) (ContestReplayCleanup, error) {
	report := ContestReplayCleanup{Cutoff: contests.ReplayRetentionCutoff(now)}
	if !store.contestBestMu.TryLock() {
		return report, fmt.Errorf("historical replay verification is busy")
	}
	defer store.contestBestMu.Unlock()
	if err := store.primeAllContestServerData(ctx); err != nil {
		return report, err
	}
	// Keep certification, the retention list and file removal in one snapshot.
	// PlayerStore has one DB connection; acquire SQLite's writer reservation
	// before reading so another connection cannot finish a run mid-cleanup.
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE contest_best_candidates SET evidence=evidence WHERE 0`); err != nil {
		return report, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,uin,kind,map_id,status,result_json FROM contest_runs`)
	if err != nil {
		return report, err
	}
	results := []contests.Result{}
	for rows.Next() {
		var id, kind, status, raw string
		var uin, mapID uint32
		if err = rows.Scan(&id, &uin, &kind, &mapID, &status, &raw); err != nil {
			rows.Close()
			return report, err
		}
		var r contests.Result
		if err = json.Unmarshal([]byte(raw), &r); err != nil {
			rows.Close()
			return report, err
		}
		if r.ID != id || r.UIN != uin || string(r.Kind) != kind || r.MapID != mapID || r.Status != status {
			rows.Close()
			return report, fmt.Errorf("replay cleanup result identity mismatch")
		}
		results = append(results, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return report, err
	}
	keep, err := store.formalReplayPodiumIDsLocked(ctx, tx, results)
	if err != nil {
		if errors.Is(err, ErrContestBestVerificationPending) {
			if commitErr := tx.Commit(); commitErr != nil {
				return report, commitErr
			}
		}
		return report, err
	}
	report.Protected = len(keep)
	expired := contests.ExpiredReplayIDs(now, results, keep)
	root, err := filepath.EvalSymlinks(store.contestArchiveRoot)
	if os.IsNotExist(err) {
		return report, tx.Commit()
	}
	if err != nil {
		return report, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return report, err
	}
	directories := []string{root}
	dataRoot := contests.ServerDataRoot(root)
	if info, statErr := os.Lstat(dataRoot); statErr == nil {
		if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			directories = append(directories, dataRoot)
		} else {
			report.Skipped++
		}
	} else if !os.IsNotExist(statErr) {
		return report, statErr
	}
	for _, directory := range directories {
		root := directory
		for id := range expired {
			if err = ctx.Err(); err != nil {
				return report, err
			}
			if !contests.ValidID(id) {
				return report, fmt.Errorf("invalid replay deletion identity")
			}
			path := filepath.Join(root, id+".qcr")
			if filepath.Dir(path) != root {
				return report, fmt.Errorf("replay delete path escaped archive root")
			}
			before, err := os.Lstat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return report, err
			}
			if !before.Mode().IsRegular() || before.Mode()&os.ModeSymlink != 0 {
				report.Skipped++
				continue
			}
			file, err := os.Open(path)
			if err != nil {
				report.Skipped++
				continue
			}
			opened, statErr := file.Stat()
			var magic [12]byte
			_, readErr := io.ReadFull(file, magic[:])
			file.Close()
			if statErr != nil || readErr != nil || !os.SameFile(before, opened) || (string(magic[:]) != "QQTCONTEST1\n" && string(magic[:]) != "QQTCONTEST2\n") {
				report.Skipped++
				continue
			}
			current, err := os.Lstat(path)
			if err != nil || !os.SameFile(before, current) || current.Size() != before.Size() || !current.ModTime().Equal(before.ModTime()) || strings.ToLower(filepath.Ext(path)) != ".qcr" {
				report.Skipped++
				continue
			}
			if err = os.Remove(path); err != nil {
				report.Skipped++
				continue
			}
			report.Deleted++
			report.DeletedBytes += before.Size()
		}
	}
	if report.Skipped > 0 {
		return report, fmt.Errorf("replay cleanup retained %d changed, busy or unrecognized files", report.Skipped)
	}
	return report, tx.Commit()
}

// Use the same certification and ranked CTE as the actual historical board.
// A faster pending result must neither occupy a formal podium slot nor cause
// deletion of that player's older certified replay. Only disposable ranking
// projections may be refreshed; immutable run/score/player rows are retained.
// Protect the first ten existing board positions per kind/map, preserving
// row_number's deterministic tie order and one official run per player.
func (store *PlayerStore) formalReplayPodiumIDsLocked(ctx context.Context, tx *sql.Tx, results []contests.Result) (map[string]bool, error) {
	type group struct {
		kind       contests.Kind
		mapID, uin uint32
	}
	groups := map[string]group{}
	for _, r := range results {
		if r.UIN == 0 || !r.Kind.Valid() || r.MapID == 0 {
			continue
		}
		key := fmt.Sprintf("%s/%010d", r.Kind, r.MapID)
		if prior, ok := groups[key]; !ok || r.UIN < prior.uin {
			groups[key] = group{r.Kind, r.MapID, r.UIN}
		}
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	keep := map[string]bool{}
	for _, key := range keys {
		g := groups[key]
		if err := store.certifyContestBestTx(ctx, tx, g.kind, g.mapID, g.uin); err != nil {
			return nil, err
		}
		rows, err := tx.QueryContext(ctx, contestBestRankCTE+`SELECT run_id FROM ranked WHERE board_rank<=10`, string(g.kind), g.mapID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			if !contests.ValidID(id) {
				rows.Close()
				return nil, fmt.Errorf("invalid formal replay identity")
			}
			keep[id] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return keep, nil
}
