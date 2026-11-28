package persistence

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"qqtang/internal/game/contests"
)

const ContestBestPageSize = 10
const contestBestSchemaVersion = 1
const contestBestVerificationBudget = 64
const contestBestRestoreBudget = 16

var ErrContestBestVerificationPending = errors.New("historical recording verification is still in progress; retry the list")

type ContestPersonalBest struct {
	State        string
	Entry        *contests.Entry
	Pending      *contests.Result
	PendingState string
	Latest       *contests.Result
}

type ContestBestPage struct {
	Entries      []contests.Entry
	Pending      []contests.Entry
	PendingState string
	Total        int
	Page         int
	PageSize     int
	HasMore      bool
	Mine         ContestPersonalBest
}

// Scores are an independently rebuildable index, not a replacement for raw
// runs. Keep all score keys for fallback if a player's stronger recording is
// lost/corrupt. The candidate table bounds ordinary board work to at most three
// rows per player/map: incomplete information, information only, and recording.
// Daily selections, attempts, courage bonuses and reward sealing never refer
// to either projection.
func normalizeContestBestTx(ctx context.Context, tx *sql.Tx) error {
	var existingTables int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('contest_historical_scores','contest_best_candidates')`).Scan(&existingTables); err != nil {
		return err
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS contest_best_schema (id INTEGER PRIMARY KEY CHECK(id=1), version INTEGER NOT NULL, skipped_invalid INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS contest_historical_scores (
		 run_id TEXT PRIMARY KEY REFERENCES contest_runs(id) ON DELETE CASCADE,
		 kind TEXT NOT NULL, map_id INTEGER NOT NULL, uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		 claimed_evidence INTEGER NOT NULL CHECK(claimed_evidence BETWEEN 0 AND 2),
		 evidence INTEGER NOT NULL CHECK(evidence BETWEEN 0 AND 2),
		 score_key TEXT NOT NULL, replay_state TEXT NOT NULL DEFAULT '',
		 replay_size INTEGER NOT NULL DEFAULT 0, replay_mtime TEXT NOT NULL DEFAULT '', recheck_utc TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS contest_historical_fallback ON contest_historical_scores(kind,map_id,uin,evidence,score_key)`,
		`CREATE INDEX IF NOT EXISTS contest_historical_unverified ON contest_historical_scores(kind,map_id,recheck_utc,score_key) WHERE claimed_evidence=2 AND evidence<2`,
		`CREATE INDEX IF NOT EXISTS contest_historical_restore_best ON contest_historical_scores(kind,map_id,score_key) WHERE claimed_evidence=2 AND evidence<2`,
		`CREATE TABLE IF NOT EXISTS contest_best_candidates (
		 kind TEXT NOT NULL, map_id INTEGER NOT NULL, uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		 evidence INTEGER NOT NULL CHECK(evidence BETWEEN 0 AND 2),
		 run_id TEXT NOT NULL REFERENCES contest_historical_scores(run_id) ON DELETE CASCADE,
		 score_key TEXT NOT NULL,
		 PRIMARY KEY(kind,map_id,uin,evidence)
		)`,
		`CREATE INDEX IF NOT EXISTS contest_best_order ON contest_best_candidates(kind,map_id,evidence,score_key)`,
		`CREATE INDEX IF NOT EXISTS contest_best_run ON contest_best_candidates(run_id)`,
		`CREATE INDEX IF NOT EXISTS contest_history_by_map ON contest_runs(uin,kind,map_id,started_utc DESC,id DESC)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("normalize historical best records: %w", err)
		}
	}
	var version int
	err := tx.QueryRowContext(ctx, `SELECT version FROM contest_best_schema WHERE id=1`).Scan(&version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if version == contestBestSchemaVersion && existingTables == 2 {
		return nil
	}
	return rebuildContestBestTx(ctx, tx)
}

// The caller's startup/schema transaction owns the rebuild. Invalid legacy
// JSON/identity is counted for diagnostics and left untouched in contest_runs.
// Unknown rules_version alone is deliberately not an exclusion criterion.
func rebuildContestBestTx(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{`DELETE FROM contest_best_candidates`, `DELETE FROM contest_historical_scores`} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	type legacyRow struct {
		id, kind, status, encoded string
		mapID, uin                uint32
	}
	cursor, skipped := "", 0
	for {
		rows, err := tx.QueryContext(ctx, `SELECT id,kind,map_id,uin,status,result_json FROM contest_runs WHERE id>? AND status<>'running' ORDER BY id LIMIT 512`, cursor)
		if err != nil {
			return err
		}
		batch := make([]legacyRow, 0, 512)
		for rows.Next() {
			var row legacyRow
			if err = rows.Scan(&row.id, &row.kind, &row.mapID, &row.uin, &row.status, &row.encoded); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, row)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		for _, row := range batch {
			var result contests.Result
			if json.Unmarshal([]byte(row.encoded), &result) != nil || result.ID != row.id || result.UIN != row.uin || string(result.Kind) != row.kind || result.MapID != row.mapID || result.Status != row.status {
				skipped++
				continue
			}
			if err := indexContestBestTx(ctx, tx, result); err != nil {
				return err
			}
		}
		cursor = batch[len(batch)-1].id
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO contest_best_schema(id,version,skipped_invalid) VALUES(1,?,?) ON CONFLICT(id) DO UPDATE SET version=excluded.version,skipped_invalid=excluded.skipped_invalid`, contestBestSchemaVersion, skipped)
	return err
}

func contestEvidence(result contests.Result) int {
	if !result.InformationComplete {
		return 0
	}
	if result.VideoComplete && len(result.ArchiveSHA256) == 64 {
		if _, err := hex.DecodeString(result.ArchiveSHA256); err == nil {
			return 2
		}
	}
	if result.ServerDataComplete && len(result.ServerDataSHA256) == 64 {
		if _, err := hex.DecodeString(result.ServerDataSHA256); err == nil {
			return 2
		}
	}
	return 1
}

func indexContestBestTx(ctx context.Context, tx *sql.Tx, result contests.Result) error {
	key, ok := contests.HistoricalScoreKey(result)
	if !ok {
		return nil
	}
	evidence := contestEvidence(result)
	if _, err := tx.ExecContext(ctx, `INSERT INTO contest_historical_scores(run_id,kind,map_id,uin,claimed_evidence,evidence,score_key) VALUES(?,?,?,?,?,?,?)`, result.ID, string(result.Kind), result.MapID, result.UIN, evidence, evidence, key); err != nil {
		return fmt.Errorf("index historical score: %w", err)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO contest_best_candidates(kind,map_id,uin,evidence,run_id,score_key) VALUES(?,?,?,?,?,?)
	 ON CONFLICT(kind,map_id,uin,evidence) DO UPDATE SET run_id=excluded.run_id,score_key=excluded.score_key WHERE excluded.score_key<contest_best_candidates.score_key`, string(result.Kind), result.MapID, result.UIN, evidence, result.ID, key)
	return err
}

func refreshContestBestPlayerTx(ctx context.Context, tx *sql.Tx, result contests.Result) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM contest_best_candidates WHERE kind=? AND map_id=? AND uin=?`, string(result.Kind), result.MapID, result.UIN); err != nil {
		return err
	}
	for evidence := 0; evidence <= 2; evidence++ {
		if _, err := tx.ExecContext(ctx, `INSERT INTO contest_best_candidates(kind,map_id,uin,evidence,run_id,score_key)
		 SELECT kind,map_id,uin,evidence,run_id,score_key FROM contest_historical_scores WHERE kind=? AND map_id=? AND uin=? AND evidence=? ORDER BY score_key LIMIT 1`, string(result.Kind), result.MapID, result.UIN, evidence); err != nil {
			return err
		}
	}
	return nil
}

type contestReplayCheck struct {
	SHA256 string
	Size   int64
	MTime  time.Time
	State  string
	Exists bool
}

func contestReplayStamp(root string, result contests.Result) (contestReplayCheck, error) {
	stamp := contestReplayCheck{SHA256: result.ReplaySHA256()}
	if result.ServerDataComplete {
		root = contests.ServerDataRoot(root)
	}
	info, err := os.Stat(filepath.Join(root, result.ID+".qcr"))
	if errors.Is(err, os.ErrNotExist) {
		stamp.State = "missing"
		return stamp, nil
	}
	if err != nil {
		return stamp, err
	}
	stamp.Exists, stamp.Size, stamp.MTime = true, info.Size(), info.ModTime()
	if !info.Mode().IsRegular() {
		stamp.State = "corrupt"
	}
	return stamp, nil
}

func sameContestReplayStamp(a, b contestReplayCheck) bool {
	return a.SHA256 == b.SHA256 && a.Exists == b.Exists && a.Size == b.Size && a.MTime.Equal(b.MTime)
}

// The best-list mutex owns this cache. A successful checksum verification is
// reused only while the immutable file's size, mtime and expected hash agree.
// Neither a DB boolean nor a newer but broken file may certify first place.
func (store *PlayerStore) verifyContestBestReplay(ctx context.Context, tx *sql.Tx, result contests.Result, budget *int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	stamp, err := contestReplayStamp(store.contestArchiveRoot, result)
	if err != nil {
		return "", err
	}
	if cached, ok := store.contestReplayChecks[result.ID]; ok && stamp.State != "corrupt" && sameContestReplayStamp(cached, stamp) {
		return cached.State, nil
	}
	// Retain verified fingerprints in the disposable index as well, so a
	// bounded in-memory cache does not repeatedly hash old corrupt recordings.
	var persisted contestReplayCheck
	var modified string
	if err = tx.QueryRowContext(ctx, `SELECT replay_state,replay_size,replay_mtime FROM contest_historical_scores WHERE run_id=?`, result.ID).Scan(&persisted.State, &persisted.Size, &modified); err != nil {
		return "", err
	}
	if persisted.State != "" {
		persisted.SHA256, persisted.Exists = result.ReplaySHA256(), persisted.State != "missing"
		persisted.MTime, err = time.Parse(time.RFC3339Nano, modified)
		if err == nil && stamp.State != "corrupt" && sameContestReplayStamp(persisted, stamp) {
			store.cacheContestReplayCheck(result.ID, persisted)
			return persisted.State, nil
		}
	}
	if *budget <= 0 {
		return "", ErrContestBestVerificationPending
	}
	if result.ServerDataComplete {
		// Data proofs are prepared outside this transaction. A concurrent new
		// result or file change needs another bounded pass, never slow IO here.
		if stamp.State != "" {
			store.cacheContestReplayCheck(result.ID, stamp)
			return stamp.State, nil
		}
		return "", ErrContestBestVerificationPending
	}
	*budget -= 1
	if stamp.State == "" {
		var replay *contests.Replay
		var openErr error
		replay, openErr = contests.OpenReplayContext(ctx, store.contestArchiveRoot, result.ID, result.ArchiveSHA256)
		if openErr != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			stamp.State = "corrupt"
		} else {
			recordingMS := result.RecordingMS
			if recordingMS == 0 {
				recordingMS = result.ElapsedMS
			}
			complete := result.ServerDataComplete || replay.CompleteVideo(recordingMS)
			if err = replay.Close(); err != nil {
				return "", err
			}
			stamp.State = "verified"
			if !complete {
				stamp.State = "partial"
			}
		}
		after, statErr := contestReplayStamp(store.contestArchiveRoot, result)
		if statErr != nil {
			return "", statErr
		}
		if !sameContestReplayStamp(stamp, after) {
			return "", fmt.Errorf("challenge recording changed during verification")
		}
	}
	store.cacheContestReplayCheck(result.ID, stamp)
	return stamp.State, nil
}

func (store *PlayerStore) cacheContestReplayCheck(id string, check contestReplayCheck) {
	if store.contestReplayChecks == nil {
		store.contestReplayChecks = make(map[string]contestReplayCheck)
	}
	if _, exists := store.contestReplayChecks[id]; !exists && len(store.contestReplayChecks) >= 512 {
		for key := range store.contestReplayChecks {
			delete(store.contestReplayChecks, key)
			break
		}
	}
	store.contestReplayChecks[id] = check
}

func (store *PlayerStore) setContestReplayEvidenceTx(ctx context.Context, tx *sql.Tx, result contests.Result, state string) error {
	evidence := 1
	if state == "verified" {
		evidence = 2
	}
	check := store.contestReplayChecks[result.ID]
	modified := check.MTime.UTC().Format(time.RFC3339Nano)
	changed, err := tx.ExecContext(ctx, `UPDATE contest_historical_scores SET evidence=?,replay_state=?,replay_size=?,replay_mtime=? WHERE run_id=? AND claimed_evidence=2 AND (evidence<>? OR replay_state<>? OR replay_size<>? OR replay_mtime<>?)`, evidence, state, check.Size, modified, result.ID, evidence, state, check.Size, modified)
	if err != nil {
		return err
	}
	n, err := changed.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	return refreshContestBestPlayerTx(ctx, tx, result)
}

func (store *PlayerStore) readContestBestProjection(ctx context.Context, tx *sql.Tx, id string) (contests.Result, error) {
	var encoded string
	var result contests.Result
	var state, modified sql.NullString
	var size sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT r.result_json,s.replay_state,s.replay_size,s.replay_mtime FROM contest_runs r LEFT JOIN contest_historical_scores s ON s.run_id=r.id WHERE r.id=?`, id).Scan(&encoded, &state, &size, &modified); err != nil {
		return result, err
	}
	if err := json.Unmarshal([]byte(encoded), &result); err != nil {
		return result, err
	}
	result.ReplayState = state.String
	store.cacheContestReplayProjection(result, state.String, size.Int64, modified.String)
	return result, nil
}

func (store *PlayerStore) cacheContestReplayProjection(result contests.Result, state string, size int64, modified string) {
	if state == "" {
		return
	}
	// A source file checked just before the transaction is newer evidence
	// than this disposable row. Do not replace that fingerprint with old SQL
	// metadata while loading the candidate that we are about to certify.
	if _, exists := store.contestReplayChecks[result.ID]; exists {
		return
	}
	mtime, err := time.Parse(time.RFC3339Nano, modified)
	if err == nil {
		store.cacheContestReplayCheck(result.ID, contestReplayCheck{SHA256: result.ReplaySHA256(), State: state, Size: size, MTime: mtime, Exists: state != "missing"})
	}
}

func (store *PlayerStore) certifyContestBestTx(ctx context.Context, tx *sql.Tx, kind contests.Kind, mapID, uin uint32) error {
	restoreBudget := contestBestRestoreBudget
	// Previously lost/corrupt recordings can be restored without restarting or
	// editing raw results. Rotation is indexed and limited independently of the
	// champion search, so a long damaged-recording history cannot starve it.
	// The strongest global and own candidates get priority on restoration.
	var invalid []string
	seen := make(map[string]bool)
	for _, query := range []struct {
		statement string
		args      []any
	}{
		{`SELECT run_id FROM contest_historical_scores WHERE kind=? AND map_id=? AND claimed_evidence=2 AND evidence<2 ORDER BY score_key LIMIT 1`, []any{string(kind), mapID}},
		{`SELECT run_id FROM contest_historical_scores WHERE kind=? AND map_id=? AND uin=? AND claimed_evidence=2 AND evidence=1 ORDER BY score_key LIMIT 1`, []any{string(kind), mapID, uin}},
	} {
		var id string
		err := tx.QueryRowContext(ctx, query.statement, query.args...).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && !seen[id] {
			invalid, seen[id] = append(invalid, id), true
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT s.run_id FROM contest_historical_scores s WHERE s.kind=? AND s.map_id=? AND s.claimed_evidence=2 AND s.evidence<2 ORDER BY s.recheck_utc,s.score_key LIMIT ?`, string(kind), mapID, contestBestRestoreBudget)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if !seen[id] && len(invalid) < contestBestRestoreBudget {
			invalid, seen[id] = append(invalid, id), true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range invalid {
		result, err := store.readContestBestProjection(ctx, tx, id)
		if err != nil {
			return err
		}
		state, err := store.verifyContestBestReplay(ctx, tx, result, &restoreBudget)
		if err != nil {
			return err
		}
		if err = store.setContestReplayEvidenceTx(ctx, tx, result, state); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE contest_historical_scores SET recheck_utc=? WHERE run_id=?`, time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z"), id); err != nil {
			return err
		}
	}
	budget := contestBestVerificationBudget
	for {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT run_id FROM contest_best_candidates WHERE kind=? AND map_id=? AND evidence=2 ORDER BY score_key LIMIT 1`, string(kind), mapID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		result, err := store.readContestBestProjection(ctx, tx, id)
		if err != nil {
			return err
		}
		state, err := store.verifyContestBestReplay(ctx, tx, result, &budget)
		if err != nil {
			return err
		}
		if err = store.setContestReplayEvidenceTx(ctx, tx, result, state); err != nil {
			return err
		}
		if state == "verified" {
			return nil
		}
	}
}

// The recorded leader supplies the same first-place gate as contests.Rank.
// Information-only candidates below it may rank normally. If a player's best
// information-only run is above that gate, an index seek finds that same
// player's next admissible run, retaining both their official result and an
// unranked stronger candidate. No player consumes two official places.
const contestBestRankCTE = `WITH
 candidates AS (SELECT * FROM contest_best_candidates WHERE kind=? AND map_id=?),
 leader AS (SELECT min(score_key) AS score_key FROM candidates WHERE evidence=2),
 information AS (
  SELECT c.uin,CASE WHEN c.score_key>=l.score_key THEN c.run_id ELSE
   (SELECT s.run_id FROM contest_historical_scores s WHERE s.kind=c.kind AND s.map_id=c.map_id AND s.uin=c.uin AND s.evidence=1 AND s.score_key>=l.score_key ORDER BY s.score_key LIMIT 1)
  END AS run_id
  FROM candidates c CROSS JOIN leader l WHERE c.evidence=1 AND l.score_key IS NOT NULL
 ),
 admissible AS (
  SELECT uin,run_id,score_key FROM candidates WHERE evidence=2
  UNION ALL
  SELECT i.uin,s.run_id,s.score_key FROM information i JOIN contest_historical_scores s ON s.run_id=i.run_id
 ),
 owned AS (SELECT *,row_number() OVER(PARTITION BY uin ORDER BY score_key) AS own_rank FROM admissible),
 ranked AS (SELECT uin,run_id,score_key,row_number() OVER(ORDER BY score_key) AS board_rank FROM owned WHERE own_rank=1)
 `

func validateContestBestRequest(uin uint32, kind contests.Kind, mapID uint32, page int) error {
	if uin == 0 || !kind.Valid() || mapID == 0 || (kind == contests.Damage && mapID != contests.DamageMapID) || page < 0 || page > 100000 {
		return fmt.Errorf("invalid historical contest page")
	}
	return nil
}

// The entire page, total and own rank share one database snapshot. File
// verification can only change disposable projections within that transaction.
// The endpoint has no calendar/reward side effects and never seals a day.
func (store *PlayerStore) ContestBestBoard(ctx context.Context, kind contests.Kind, mapID uint32, page int, uin uint32) (ContestBestPage, error) {
	answer := ContestBestPage{Page: page, PageSize: ContestBestPageSize, Mine: ContestPersonalBest{State: "no_result"}}
	if err := validateContestBestRequest(uin, kind, mapID, page); err != nil {
		return answer, err
	}
	if !store.contestBestMu.TryLock() {
		return answer, ErrContestBestVerificationPending
	}
	defer store.contestBestMu.Unlock()
	if err := store.primeContestServerData(ctx, kind, mapID, uin); err != nil {
		return answer, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return answer, err
	}
	defer tx.Rollback()
	if err = store.certifyContestBestTx(ctx, tx, kind, mapID, uin); err != nil {
		// Preserve completed verification progress on a deliberately bounded
		// pass. No partial/uncertified board is returned as a formal result.
		if errors.Is(err, ErrContestBestVerificationPending) {
			if commitErr := tx.Commit(); commitErr != nil {
				return answer, commitErr
			}
		}
		return answer, err
	}
	var mineID sql.NullString
	var mineRank int
	err = tx.QueryRowContext(ctx, contestBestRankCTE+`SELECT count(*),coalesce(max(CASE WHEN uin=? THEN board_rank END),0),max(CASE WHEN uin=? THEN run_id END) FROM ranked`, string(kind), mapID, uin, uin).Scan(&answer.Total, &mineRank, &mineID)
	if err != nil {
		return answer, err
	}
	rows, err := tx.QueryContext(ctx, contestBestRankCTE+`SELECT board_rank,run_id FROM ranked ORDER BY board_rank LIMIT ? OFFSET ?`, string(kind), mapID, ContestBestPageSize, page*ContestBestPageSize)
	if err != nil {
		return answer, err
	}
	type rankedID struct {
		rank int
		id   string
	}
	var ids []rankedID
	for rows.Next() {
		var row rankedID
		if err = rows.Scan(&row.rank, &row.id); err != nil {
			rows.Close()
			return answer, err
		}
		ids = append(ids, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return answer, err
	}
	for _, row := range ids {
		result, err := store.readContestBestProjection(ctx, tx, row.id)
		if err != nil {
			return answer, err
		}
		store.projectContestReplay(&result)
		if row.rank == 1 && result.ReplayState != "verified" {
			return answer, fmt.Errorf("first-place recording changed while loading the board; retry")
		}
		answer.Entries = append(answer.Entries, contests.Entry{Rank: row.rank, Result: result})
	}
	answer.HasMore = (page+1)*ContestBestPageSize < answer.Total
	if mineID.Valid {
		result, err := store.readContestBestProjection(ctx, tx, mineID.String)
		if err != nil {
			return answer, err
		}
		store.projectContestReplay(&result)
		if mineRank == 1 && result.ReplayState != "verified" {
			return answer, fmt.Errorf("first-place recording changed while loading personal best; retry")
		}
		answer.Mine.Entry = &contests.Entry{Rank: mineRank, Result: result}
		answer.Mine.State = "ranked"
	}
	if err = store.fillContestPersonalBestTx(ctx, tx, kind, mapID, uin, &answer.Mine); err != nil {
		return answer, err
	}
	if page == 0 {
		var id string
		var first bool
		err = tx.QueryRowContext(ctx, contestBestRankCTE+`SELECT c.run_id,(l.score_key IS NULL OR c.score_key<l.score_key) FROM candidates c CROSS JOIN leader l LEFT JOIN ranked r ON r.uin=c.uin WHERE c.evidence<2 AND (r.run_id IS NULL OR c.score_key<r.score_key) ORDER BY c.score_key LIMIT 1`, string(kind), mapID).Scan(&id, &first)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return answer, err
		}
		if err == nil {
			result, err := store.readContestBestProjection(ctx, tx, id)
			if err != nil {
				return answer, err
			}
			store.projectContestReplay(&result)
			answer.PendingState = contestPendingState(result)
			answer.Pending = []contests.Entry{{Result: result, PendingFirstPlace: first}}
		}
	}
	if err = tx.Commit(); err != nil {
		return answer, err
	}
	return answer, nil
}

func (store *PlayerStore) fillContestPersonalBestTx(ctx context.Context, tx *sql.Tx, kind contests.Kind, mapID, uin uint32, mine *ContestPersonalBest) error {
	var latestID string
	err := tx.QueryRowContext(ctx, `SELECT id FROM contest_runs WHERE uin=? AND kind=? AND map_id=? ORDER BY started_utc DESC,id DESC LIMIT 1`, uin, string(kind), mapID).Scan(&latestID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		latest, err := store.readContestBestProjection(ctx, tx, latestID)
		if err != nil {
			return err
		}
		store.projectContestReplay(&latest)
		mine.Latest = &latest
		if mine.Entry == nil {
			mine.State = contests.HistoricalState(latest)
			if mine.State == "ranked" {
				mine.State = "unranked"
			}
		}
	}
	var pendingID string
	query := `SELECT run_id FROM contest_best_candidates WHERE kind=? AND map_id=? AND uin=? AND evidence<2`
	args := []any{string(kind), mapID, uin}
	if mine.Entry != nil {
		key, _ := contests.HistoricalScoreKey(mine.Entry.Result)
		query += ` AND score_key<?`
		args = append(args, key)
	}
	err = tx.QueryRowContext(ctx, query+` ORDER BY score_key LIMIT 1`, args...).Scan(&pendingID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	pending, err := store.readContestBestProjection(ctx, tx, pendingID)
	if err != nil {
		return err
	}
	store.projectContestReplay(&pending)
	mine.Pending, mine.PendingState = &pending, contestPendingState(pending)
	if mine.Entry == nil {
		mine.State = mine.PendingState
	}
	return nil
}

func contestPendingState(result contests.Result) string {
	state := contests.HistoricalState(result)
	if state == "ranked" {
		// A file restored since the last bounded verification pass is not yet
		// certified merely because its original stored flag says complete.
		return "pending_video"
	}
	return state
}

// Visible non-leading rows receive a truthful inexpensive availability check.
// "recorded" means the stored recording claim awaits full replay validation;
// "verified" is used only for an unchanged file actually checked above.
func (store *PlayerStore) projectContestReplay(result *contests.Result) {
	if result.ReplaySHA256() == "" {
		result.ReplayState, result.VideoComplete = "missing", false
		return
	}
	stamp, err := contestReplayStamp(store.contestArchiveRoot, *result)
	if err != nil {
		result.ReplayState = "unavailable"
		return
	}
	if stamp.State != "" {
		result.ReplayState = stamp.State
		result.VideoComplete = false
		return
	}
	if cached, ok := store.contestReplayChecks[result.ID]; ok && sameContestReplayStamp(cached, stamp) {
		result.ReplayState = cached.State
		if cached.State != "verified" {
			result.VideoComplete = false
		}
		return
	}
	result.ReplayState = "partial"
	if result.HasReplayEvidence() {
		result.ReplayState = "recorded"
	}
}

// V2 history follows the selected route; the legacy history endpoint remains
// unchanged. Count and rows share a read transaction and the map history index.
func (store *PlayerStore) ContestHistoryForMap(ctx context.Context, uin uint32, kind contests.Kind, mapID uint32, page int) ([]contests.Result, int, error) {
	if err := validateContestBestRequest(uin, kind, mapID, page); err != nil {
		return nil, 0, err
	}
	if !store.contestBestMu.TryLock() {
		return nil, 0, ErrContestBestVerificationPending
	}
	defer store.contestBestMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM contest_runs WHERE uin=? AND kind=? AND map_id=?`, uin, string(kind), mapID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.result_json,s.replay_state,s.replay_size,s.replay_mtime FROM contest_runs r LEFT JOIN contest_historical_scores s ON s.run_id=r.id WHERE r.uin=? AND r.kind=? AND r.map_id=? ORDER BY r.started_utc DESC,r.id DESC LIMIT ? OFFSET ?`, uin, string(kind), mapID, ContestBestPageSize, page*ContestBestPageSize)
	if err != nil {
		return nil, 0, err
	}
	result := make([]contests.Result, 0, ContestBestPageSize)
	for rows.Next() {
		var encoded string
		var row contests.Result
		var state, modified sql.NullString
		var size sql.NullInt64
		if err = rows.Scan(&encoded, &state, &size, &modified); err == nil {
			err = json.Unmarshal([]byte(encoded), &row)
		}
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		store.cacheContestReplayProjection(row, state.String, size.Int64, modified.String)
		store.projectContestReplay(&row)
		result = append(result, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, 0, err
	}
	if err = tx.Commit(); err != nil {
		return nil, 0, err
	}
	return result, total, nil
}
