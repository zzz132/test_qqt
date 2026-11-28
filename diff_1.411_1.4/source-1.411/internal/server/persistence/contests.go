package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"qqtang/internal/game/contests"
)

var ErrContestAttemptsExhausted = errors.New("today's attempts for this event are exhausted")
var ErrContestActive = errors.New("a challenge is already running")

func ContestDay(now time.Time) string { return now.In(rankingLocation).Format("2006-01-02") }

func normalizeContestsTx(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS contest_runs (
		 id TEXT PRIMARY KEY CHECK(length(id)=32),
		 uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		 kind TEXT NOT NULL CHECK(kind IN ('speedrun','damage','lowtier')),
		 map_id INTEGER NOT NULL CHECK(map_id>0),
		 attempt_day TEXT NOT NULL,
		 status TEXT NOT NULL,
		 started_utc TEXT NOT NULL,
		 result_json TEXT NOT NULL,
		 metadata_json TEXT NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS contest_one_active ON contest_runs(uin) WHERE status='running'`,
		`CREATE INDEX IF NOT EXISTS contest_daily_attempts ON contest_runs(uin,kind,attempt_day)`,
		`CREATE TABLE IF NOT EXISTS contest_selected_results (
		 day TEXT NOT NULL, uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		 kind TEXT NOT NULL CHECK(kind IN ('speedrun','damage','lowtier')),
		 run_id TEXT NOT NULL REFERENCES contest_runs(id) ON DELETE CASCADE,
		 PRIMARY KEY(day,uin,kind)
		)`,
		`CREATE TABLE IF NOT EXISTS contest_reward_days (day TEXT PRIMARY KEY, sealed_utc TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS contest_courage_bonuses (
		 day TEXT NOT NULL REFERENCES contest_reward_days(day) ON DELETE CASCADE,
		 uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		 percent INTEGER NOT NULL CHECK(percent>=0 AND percent<=30),
		 PRIMARY KEY(day,uin)
		)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("normalize challenge records: %w", err)
		}
	}
	if err := migrateContestKindsTx(ctx, tx); err != nil {
		return err
	}
	if err := normalizeContestReplayContractsTx(ctx, tx); err != nil {
		return err
	}
	return normalizeContestBestTx(ctx, tx)
}

func (store *PlayerStore) ContestArchiveRoot() string { return store.contestArchiveRoot }

// The insertion and daily allowance share one transaction. Every formally
// started run counts, including a later failure, quit or server interruption.
func (store *PlayerStore) StartContest(ctx context.Context, result contests.Result) (int, error) {
	if err := result.Validate(); err != nil {
		return 0, err
	}
	if result.Status != "running" || result.Finished() || !json.Valid(result.Metadata) {
		return 0, fmt.Errorf("invalid initial challenge state")
	}
	result.AttemptDay = ContestDay(result.StartedAt)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var active int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM contest_runs WHERE uin=? AND status='running'`, result.UIN).Scan(&active); err != nil {
		return 0, err
	}
	if active != 0 {
		return 0, ErrContestActive
	}
	var attempts int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM contest_runs WHERE uin=? AND kind=? AND attempt_day=?`, result.UIN, string(result.Kind), result.AttemptDay).Scan(&attempts); err != nil {
		return 0, err
	}
	if limit := result.Kind.DailyAttempts(); limit > 0 && attempts >= limit {
		return attempts, ErrContestAttemptsExhausted
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return attempts, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO contest_runs(id,uin,kind,map_id,attempt_day,status,started_utc,result_json,metadata_json) VALUES(?,?,?,?,?,'running',?,?,?)`,
		result.ID, result.UIN, string(result.Kind), result.MapID, result.AttemptDay, result.StartedAt.UTC().Format(time.RFC3339Nano), string(encoded), string(result.Metadata))
	if err != nil {
		return attempts, err
	}
	if err = freezeContestReplayContractTx(ctx, tx, result); err != nil {
		return attempts, err
	}
	if err = tx.Commit(); err != nil {
		return attempts, err
	}
	attempts++
	return attempts, nil
}

func (store *PlayerStore) ContestAttempts(ctx context.Context, uin uint32, now time.Time) (int, error) {
	return store.ContestAttemptsForKind(ctx, uin, contests.Speedrun, now)
}

func (store *PlayerStore) ContestAttemptsForKind(ctx context.Context, uin uint32, kind contests.Kind, now time.Time) (int, error) {
	if !kind.Valid() {
		return 0, fmt.Errorf("invalid event kind")
	}
	var count int
	err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM contest_runs WHERE uin=? AND kind=? AND attempt_day=?`, uin, string(kind), ContestDay(now)).Scan(&count)
	return count, err
}

// Called once by a new server process, before accepting clients. A restart
// retains consumed attempts and interrupted evidence rather than stranding
// accounts behind an active-run lock or silently refunding an attempt.
func (store *PlayerStore) InterruptContests(ctx context.Context, now time.Time) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT result_json FROM contest_runs WHERE status='running'`)
	if err != nil {
		return err
	}
	var pending []contests.Result
	for rows.Next() {
		var encoded string
		var result contests.Result
		if err = rows.Scan(&encoded); err == nil {
			err = json.Unmarshal([]byte(encoded), &result)
		}
		if err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, result)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, result := range pending {
		result.Status, result.FinishedAt, result.ResultDay = "interrupted", now.UTC(), ContestDay(now)
		result.InformationComplete, result.VideoComplete = false, false
		encoded, marshalErr := json.Marshal(result)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err = tx.ExecContext(ctx, `UPDATE contest_runs SET status='interrupted',result_json=? WHERE id=? AND status='running'`, string(encoded), result.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type ContestFinish struct {
	Status              string
	ElapsedMS           uint32
	RecordingMS         uint32
	ClearedStages       uint16
	CurrentMapID        uint32
	Damage              uint64
	InformationComplete bool
	VideoComplete       bool
	ArchiveSHA256       string
	ServerDataComplete  bool
	ServerDataSHA256    string
	ServerDataStatus    string
}

func readContest(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) (contests.Result, error) {
	var encoded, metadata string
	err := q.QueryRowContext(ctx, `SELECT result_json,metadata_json FROM contest_runs WHERE id=?`, id).Scan(&encoded, &metadata)
	if err != nil {
		return contests.Result{}, err
	}
	var result contests.Result
	if err = json.Unmarshal([]byte(encoded), &result); err != nil {
		return result, err
	}
	result.Metadata = []byte(metadata)
	return result, nil
}

func (store *PlayerStore) ContestResult(ctx context.Context, id string) (contests.Result, error) {
	if !contests.ValidID(id) {
		return contests.Result{}, fmt.Errorf("invalid challenge ID")
	}
	return readContest(ctx, store.db, id)
}

func (store *PlayerStore) FinishContest(ctx context.Context, id string, finish ContestFinish, now time.Time) (contests.Result, error) {
	// JSON and historical sort keys retain uint64; no signed SQL conversion.
	if !contests.ValidID(id) || finish.Status == "running" || finish.Status == "" {
		return contests.Result{}, fmt.Errorf("invalid challenge result")
	}
	switch finish.Status {
	case "cleared", "failed", "quit", "timeout", "interrupted":
	default:
		return contests.Result{}, fmt.Errorf("unknown challenge outcome")
	}
	// A long data replay is validated before taking SQLite's only connection
	// into a write transaction. The transaction checks the exact frozen result
	// and the unchanged immutable file fingerprint before publishing a score.
	var verified *contests.Result
	var verifiedStamp contestReplayCheck
	if finish.ServerDataComplete {
		initial, readErr := store.ContestResult(ctx, id)
		if readErr != nil || initial.Finished() {
			return initial, readErr
		}
		candidate := applyContestFinish(initial, finish, now)
		before, statErr := contestReplayStamp(store.contestArchiveRoot, candidate)
		if statErr != nil {
			return candidate, statErr
		}
		replay, verifyErr := contests.OpenServerDataReplayContext(ctx, store.contestArchiveRoot, candidate)
		if verifyErr != nil {
			return candidate, fmt.Errorf("verify server data before score commit: %w", verifyErr)
		}
		if closeErr := replay.Close(); closeErr != nil {
			return candidate, closeErr
		}
		after, statErr := contestReplayStamp(store.contestArchiveRoot, candidate)
		if statErr != nil || !sameContestReplayStamp(before, after) {
			return candidate, fmt.Errorf("server data changed during verification: %v", statErr)
		}
		verified, verifiedStamp = &candidate, after
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return contests.Result{}, err
	}
	defer tx.Rollback()
	result, err := readContest(ctx, tx, id)
	if err != nil {
		return result, err
	}
	if result.Finished() {
		return result, nil
	}
	if now.Before(result.StartedAt) || (result.Kind == contests.Damage && finish.ElapsedMS > uint32(contests.DamageDuration/time.Millisecond)) {
		return result, fmt.Errorf("invalid challenge clock")
	}
	if finish.VideoComplete && len(finish.ArchiveSHA256) != 64 {
		return result, fmt.Errorf("recording checksum missing")
	}
	result = applyContestFinish(result, finish, now)
	if verified != nil {
		stamp, statErr := contestReplayStamp(store.contestArchiveRoot, result)
		if statErr != nil || !sameContestReplayStamp(stamp, verifiedStamp) || !reflect.DeepEqual(result, *verified) {
			return result, fmt.Errorf("running identity or data changed before score commit")
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE contest_runs SET status=?,result_json=? WHERE id=? AND status='running'`, result.Status, string(encoded), id); err != nil {
		return result, err
	}
	if err = indexContestBestTx(ctx, tx, result); err != nil {
		return result, err
	}
	if verified != nil {
		if _, err = tx.ExecContext(ctx, `UPDATE contest_historical_scores SET replay_state='verified',replay_size=?,replay_mtime=? WHERE run_id=?`, verifiedStamp.Size, verifiedStamp.MTime.UTC().Format(time.RFC3339Nano), result.ID); err != nil {
			return result, err
		}
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

func applyContestFinish(result contests.Result, finish ContestFinish, now time.Time) contests.Result {
	result.Status, result.FinishedAt, result.ResultDay = finish.Status, now.UTC(), ContestDay(now)
	result.ElapsedMS, result.RecordingMS = finish.ElapsedMS, finish.RecordingMS
	if result.RecordingMS == 0 {
		result.RecordingMS = finish.ElapsedMS
	}
	result.ClearedStages, result.CurrentMapID, result.Damage = finish.ClearedStages, finish.CurrentMapID, finish.Damage
	result.InformationComplete, result.VideoComplete, result.ArchiveSHA256 = finish.InformationComplete, finish.VideoComplete, finish.ArchiveSHA256
	result.ServerDataComplete, result.ServerDataSHA256, result.ServerDataStatus = finish.ServerDataComplete, finish.ServerDataSHA256, finish.ServerDataStatus
	if result.ServerDataComplete {
		result.ServerDataStatus = "complete"
	}
	return result
}

func (store *PlayerStore) ContestHistory(ctx context.Context, uin uint32, kind contests.Kind, page int) ([]contests.Result, error) {
	if !kind.Valid() || page < 0 || page > 100000 {
		return nil, fmt.Errorf("invalid challenge history page")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT result_json FROM contest_runs WHERE uin=? AND kind=? ORDER BY started_utc DESC,id DESC LIMIT 10 OFFSET ?`, uin, string(kind), page*10)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]contests.Result, 0, 10)
	for rows.Next() {
		var encoded string
		if err = rows.Scan(&encoded); err != nil {
			return nil, err
		}
		var r contests.Result
		if err = json.Unmarshal([]byte(encoded), &r); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

// Replacing a public entry never deletes the previous raw challenge. A new
// day's choices cannot rewrite the preceding day's finalized reward basis.
func (store *PlayerStore) SelectContest(ctx context.Context, uin uint32, id string, now time.Time) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := readContest(ctx, tx, id)
	if err != nil {
		return err
	}
	if result.UIN != uin || !result.Finished() || result.ResultDay != ContestDay(now) {
		return fmt.Errorf("only today's own finished challenge can be selected")
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO contest_selected_results(day,uin,kind,run_id) VALUES(?,?,?,?) ON CONFLICT(day,uin,kind) DO UPDATE SET run_id=excluded.run_id`, result.ResultDay, uin, string(result.Kind), id); err != nil {
		return err
	}
	return tx.Commit()
}

func selectedContestResults(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, day string) ([]contests.Result, error) {
	rows, err := q.QueryContext(ctx, `SELECT r.result_json FROM contest_selected_results s JOIN contest_runs r ON r.id=s.run_id WHERE s.day=?`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var results []contests.Result
	for rows.Next() {
		var encoded string
		if err = rows.Scan(&encoded); err != nil {
			return nil, err
		}
		var r contests.Result
		if err = json.Unmarshal([]byte(encoded), &r); err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, rows.Err()
}

func (store *PlayerStore) ContestLeaderboard(ctx context.Context, day string, kind contests.Kind, mapID uint32) ([]contests.Entry, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("unknown event")
	}
	results, err := selectedContestResults(ctx, store.db, day)
	if err != nil {
		return nil, err
	}
	filtered := make([]contests.Result, 0, len(results))
	for _, r := range results {
		if r.Kind == kind && r.MapID == mapID {
			filtered = append(filtered, r)
		}
	}
	return contests.Rank(kind, filtered), nil
}

func (store *PlayerStore) ContestSelection(ctx context.Context, uin uint32, kind contests.Kind, now time.Time) (string, error) {
	var id string
	err := store.db.QueryRowContext(ctx, `SELECT run_id FROM contest_selected_results WHERE day=? AND uin=? AND kind=?`, ContestDay(now), uin, string(kind)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// Lazy sealing is atomic and survives process restarts. The source is exactly
// yesterday's selected final results. Map boards and the two event bonuses
// combine by maximum, never by addition.
func (store *PlayerStore) ContestCourageBonus(ctx context.Context, uin uint32, now time.Time) (uint32, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	day := ContestDay(now)
	var sealed int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM contest_reward_days WHERE day=?`, day).Scan(&sealed); err != nil {
		return 0, err
	}
	if sealed == 0 {
		previous := now.In(rankingLocation).AddDate(0, 0, -1).Format("2006-01-02")
		results, readErr := selectedContestResults(ctx, tx, previous)
		if readErr != nil {
			return 0, readErr
		}
		type key struct {
			kind  contests.Kind
			mapID uint32
		}
		groups := make(map[key][]contests.Result)
		for _, r := range results {
			k := key{r.Kind, r.MapID}
			groups[k] = append(groups[k], r)
		}
		bonuses := make(map[uint32]uint32)
		for k, rows := range groups {
			for _, entry := range contests.Rank(k.kind, rows) {
				bonus := contests.CouragePercent(k.kind, entry.Rank)
				if bonus > bonuses[entry.Result.UIN] {
					bonuses[entry.Result.UIN] = bonus
				}
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO contest_reward_days(day,sealed_utc) VALUES(?,?)`, day, now.UTC().Format(time.RFC3339Nano)); err != nil {
			return 0, err
		}
		for account, percent := range bonuses {
			if _, err = tx.ExecContext(ctx, `INSERT INTO contest_courage_bonuses(day,uin,percent) VALUES(?,?,?)`, day, account, percent); err != nil {
				return 0, err
			}
		}
	}
	var percent uint32
	err = tx.QueryRowContext(ctx, `SELECT percent FROM contest_courage_bonuses WHERE day=? AND uin=?`, day, uin).Scan(&percent)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return percent, nil
}

// Rebuild both FK-linked tables within the caller's schema transaction. Copy
// selections before dropping the old parent; never disable foreign keys.
func migrateContestKindsTx(ctx context.Context, tx *sql.Tx) error {
	var ddl string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE name='contest_runs'`).Scan(&ddl); err != nil {
		return err
	}
	if strings.Contains(ddl, "'lowtier'") {
		return nil
	}
	// These are rebuildable projections; keep no FK to a parent being rebuilt.
	for _, statement := range []string{`DROP TABLE IF EXISTS contest_best_candidates`, `DROP TABLE IF EXISTS contest_historical_scores`, `DROP TABLE IF EXISTS contest_best_schema`} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("prepare historical best migration: %w", err)
		}
	}
	for _, statement := range []string{
		`CREATE TABLE contest_runs_v3 (id TEXT PRIMARY KEY CHECK(length(id)=32), uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE, kind TEXT NOT NULL CHECK(kind IN ('speedrun','damage','lowtier')), map_id INTEGER NOT NULL CHECK(map_id>0), attempt_day TEXT NOT NULL, status TEXT NOT NULL, started_utc TEXT NOT NULL, result_json TEXT NOT NULL, metadata_json TEXT NOT NULL)`,
		`CREATE TABLE contest_selected_results_v3 (day TEXT NOT NULL, uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE, kind TEXT NOT NULL CHECK(kind IN ('speedrun','damage','lowtier')), run_id TEXT NOT NULL REFERENCES contest_runs_v3(id) ON DELETE CASCADE, PRIMARY KEY(day,uin,kind))`,
		`INSERT INTO contest_runs_v3 SELECT * FROM contest_runs`,
		`INSERT INTO contest_selected_results_v3 SELECT * FROM contest_selected_results`,
		`DROP TABLE contest_selected_results`, `DROP TABLE contest_runs`,
		`ALTER TABLE contest_runs_v3 RENAME TO contest_runs`,
		`ALTER TABLE contest_selected_results_v3 RENAME TO contest_selected_results`,
		`CREATE UNIQUE INDEX contest_one_active ON contest_runs(uin) WHERE status='running'`,
		`CREATE INDEX contest_daily_attempts ON contest_runs(uin,kind,attempt_day)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate event kinds: %w", err)
		}
	}
	return nil
}
