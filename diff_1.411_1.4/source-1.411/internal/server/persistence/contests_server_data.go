package persistence

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"qqtang/internal/game/contests"
)

// Called under contestBestMu but before a SQL transaction. Each data proof is
// scanned without retaining SQLite's sole connection or a global room lock.
func (store *PlayerStore) primeContestServerData(ctx context.Context, kind contests.Kind, mapID, uin uint32) error {
	type candidate struct {
		raw, state, mtime string
		size              int64
	}
	var candidates []candidate
	for _, q := range []struct {
		order string
		args  []any
	}{
		{"s.score_key", []any{string(kind), mapID, 32}},
		{"CASE WHEN s.uin=? THEN 0 ELSE 1 END,s.score_key", []any{string(kind), mapID, uin, 32}},
		{"s.recheck_utc,s.score_key", []any{string(kind), mapID, 32}},
	} {
		rows, err := store.db.QueryContext(ctx, "SELECT r.result_json,s.replay_state,s.replay_size,s.replay_mtime FROM contest_historical_scores s JOIN contest_runs r ON r.id=s.run_id WHERE s.kind=? AND s.map_id=? AND s.claimed_evidence=2 AND json_valid(r.result_json) AND json_extract(r.result_json,'$.server_data_complete')=1 ORDER BY "+q.order+" LIMIT ?", q.args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var c candidate
			if err = rows.Scan(&c.raw, &c.state, &c.size, &c.mtime); err != nil {
				rows.Close()
				return err
			}
			candidates = append(candidates, c)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		var result contests.Result
		if err := json.Unmarshal([]byte(c.raw), &result); err != nil {
			return err
		}
		if seen[result.ID] {
			continue
		}
		seen[result.ID] = true
		stamp, err := contestReplayStamp(store.contestArchiveRoot, result)
		if err != nil {
			return err
		}
		if cached, ok := store.contestReplayChecks[result.ID]; ok && sameContestReplayStamp(cached, stamp) {
			continue
		}
		mtime, parseErr := time.Parse(time.RFC3339Nano, c.mtime)
		persisted := contestReplayCheck{SHA256: result.ServerDataSHA256, State: c.state, Size: c.size, MTime: mtime, Exists: c.state != "missing"}
		if parseErr == nil && c.state != "" && sameContestReplayStamp(persisted, stamp) {
			store.cacheContestReplayCheck(result.ID, persisted)
			continue
		}
		if stamp.State == "" {
			replay, openErr := contests.OpenServerDataReplayContext(ctx, store.contestArchiveRoot, result)
			if openErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				stamp.State = "corrupt"
			} else {
				if err = replay.Close(); err != nil {
					return err
				}
				stamp.State = "verified"
			}
			after, statErr := contestReplayStamp(store.contestArchiveRoot, result)
			if statErr != nil || !sameContestReplayStamp(stamp, after) {
				return fmt.Errorf("data recording changed outside transaction: %v", statErr)
			}
		}
		store.cacheContestReplayCheck(result.ID, stamp)
	}
	return nil
}

// The UI uses its longer, cancellable data-read deadline only when this route
// actually contains server data. Legacy endpoints retain their normal budget.
func (store *PlayerStore) ContestUsesServerData(ctx context.Context, kind contests.Kind, mapID uint32) (bool, error) {
	var count int
	err := store.db.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1 FROM contest_runs WHERE kind=? AND map_id=? AND json_valid(result_json) AND json_extract(result_json,'$.server_data_complete')=1 LIMIT 1)", string(kind), mapID).Scan(&count)
	return count != 0, err
}

func (store *PlayerStore) primeAllContestServerData(ctx context.Context) error {
	rows, err := store.db.QueryContext(ctx, "SELECT DISTINCT kind,map_id FROM contest_runs WHERE json_valid(result_json) AND json_extract(result_json,'$.server_data_complete')=1")
	if err != nil {
		return err
	}
	type route struct {
		kind  contests.Kind
		mapID uint32
	}
	var routes []route
	for rows.Next() {
		var r route
		if err = rows.Scan(&r.kind, &r.mapID); err != nil {
			rows.Close()
			return err
		}
		routes = append(routes, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, r := range routes {
		if err = store.primeContestServerData(ctx, r.kind, r.mapID, 0); err != nil {
			return err
		}
	}
	return nil
}
