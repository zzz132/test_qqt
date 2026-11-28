package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// AdventureMarriageMaxAttempts bounds delivery work in one server run. Failed
// rows retain their immutable award and are made eligible again on restart.
const AdventureMarriageMaxAttempts = 8

type AdventureMarriageReward struct {
	RunNonce                                  string
	GameID, MarriageID, UIN, SpouseUIN, Delta uint32
	Attempts                                  int
	State                                     string
}

func ensureAdventureMarriageRewards(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS adventure_marriage_rewards (
 run_nonce TEXT NOT NULL CHECK(length(run_nonce)=32), game_id INTEGER NOT NULL CHECK(game_id>0 AND game_id<=4294967295),
 marriage_id INTEGER NOT NULL CHECK(marriage_id>0 AND marriage_id<=4294967295),
 uin INTEGER NOT NULL CHECK(uin>0 AND uin<=4294967295),
 spouse_uin INTEGER NOT NULL CHECK(spouse_uin>0 AND spouse_uin<=4294967295),
 delta INTEGER NOT NULL CHECK(delta>0 AND delta<=4294967295), captured_unix INTEGER NOT NULL,
 state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','done','failed','cancelled')),
 attempts INTEGER NOT NULL DEFAULT 0 CHECK(attempts>=0 AND attempts<=8), next_attempt_unix INTEGER NOT NULL DEFAULT 0,
 last_error TEXT NOT NULL DEFAULT '', completed_unix INTEGER,
 PRIMARY KEY(run_nonce,game_id,marriage_id), CHECK(uin<spouse_uin));
 CREATE INDEX IF NOT EXISTS adventure_marriage_pending ON adventure_marriage_rewards(state,next_attempt_unix);
 CREATE TABLE IF NOT EXISTS adventure_pet_intimacy_snapshots (
 run_nonce TEXT NOT NULL CHECK(length(run_nonce)=32), game_id INTEGER NOT NULL CHECK(game_id>0 AND game_id<=4294967295),
 uin INTEGER NOT NULL CHECK(uin>0 AND uin<=4294967295),
 raw_bps INTEGER NOT NULL, doubled INTEGER NOT NULL CHECK(doubled IN(0,1)), double_chance INTEGER NOT NULL CHECK(double_chance BETWEEN 0 AND 100),
 PRIMARY KEY(run_nonce,game_id,uin))`)
	return err
}

// Only final rows from this atomic batch are eligible. The application expands
// departing/offline participants from durable escrow before this boundary.
// Neither room membership nor the worker's later equipment state is consulted.
func enqueueAdventureMarriageRewardsTx(ctx context.Context, tx *sql.Tx, nonce string, rewards []AdventureReward, at time.Time, snapshots ...map[uint32]PetGrowth) error {
	if err := rememberAdventurePetIntimacyTx(ctx, tx, nonce, rewards, snapshots); err != nil {
		return err
	}
	finals := make(map[uint32]map[uint32]AdventureReward)
	for _, r := range rewards {
		if !r.Final {
			continue
		}
		if finals[r.GameID] == nil {
			finals[r.GameID] = make(map[uint32]AdventureReward)
		}
		finals[r.GameID][r.UIN] = r
	}
	for gameID, party := range finals {
		for uin, first := range party {
			marriage, err := loadMarriageQuery(ctx, tx, uin)
			if errors.Is(err, ErrMarriageNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			second, eligible := party[marriage.SpouseUIN]
			if !eligible || uin >= marriage.SpouseUIN {
				continue
			}
			// Existing shared outcome policy: win 3, loss 1, mixed 2. Adventure
			// settlement deliberately does not accept a draw outcome.
			base := uint32(1)
			if first.Won {
				base++
			}
			if second.Won {
				base++
			}
			var firstGrowth, secondGrowth PetGrowth
			if len(snapshots) != 0 {
				firstGrowth, secondGrowth = snapshots[0][uin], snapshots[0][marriage.SpouseUIN]
			}
			firstGrowth, err = recoverAdventurePetIntimacyTx(ctx, tx, nonce, gameID, uin, firstGrowth)
			if err != nil {
				return err
			}
			secondGrowth, err = recoverAdventurePetIntimacyTx(ctx, tx, nonce, gameID, marriage.SpouseUIN, secondGrowth)
			if err != nil {
				return err
			}
			if err := enqueueMatchMarriageRewardTx(ctx, tx, nonce, gameID, marriage, base, firstGrowth, secondGrowth, at); err != nil {
				return err
			}
		}
	}
	return nil
}

func (store *PlayerStore) PendingAdventureMarriageRewards(ctx context.Context, at time.Time, limit int) ([]AdventureMarriageReward, error) {
	if limit <= 0 || limit > 128 {
		return nil, fmt.Errorf("adventure marriage batch limit must be 1..128")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT run_nonce,game_id,marriage_id,uin,spouse_uin,delta,attempts,state
 FROM adventure_marriage_rewards WHERE state='pending' AND next_attempt_unix<=?
 ORDER BY next_attempt_unix,captured_unix,run_nonce,game_id,marriage_id LIMIT ?`, at.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []AdventureMarriageReward
	for rows.Next() {
		var j AdventureMarriageReward
		if err := rows.Scan(&j.RunNonce, &j.GameID, &j.MarriageID, &j.UIN, &j.SpouseUIN, &j.Delta, &j.Attempts, &j.State); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// ApplyAdventureMarriageReward reads the authoritative snapshot again, and
// commits the event, shared intimacy and both spouses' level prizes together.
// A crash before commit rolls everything back; after commit a retry is a no-op.
func (store *PlayerStore) ApplyAdventureMarriageReward(ctx context.Context, key AdventureMarriageReward, at time.Time) (bool, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var job AdventureMarriageReward
	err = tx.QueryRowContext(ctx, `SELECT uin,spouse_uin,delta,state FROM adventure_marriage_rewards
 WHERE run_nonce=? AND game_id=? AND marriage_id=?`, key.RunNonce, key.GameID, key.MarriageID).Scan(&job.UIN, &job.SpouseUIN, &job.Delta, &job.State)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if job.State != "pending" {
		return false, nil
	}
	marriage, err := loadMarriageQuery(ctx, tx, job.UIN)
	if err != nil && !errors.Is(err, ErrMarriageNotFound) {
		return false, err
	}
	state := "done"
	if errors.Is(err, ErrMarriageNotFound) || marriage.ID != key.MarriageID || marriage.SpouseUIN != job.SpouseUIN {
		// Never credit a replacement marriage. Retain a visible terminal audit row.
		state = "cancelled"
	} else if _, err = addMarriageIntimacyTx(ctx, tx, marriage, job.Delta, at); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE adventure_marriage_rewards SET state=?,completed_unix=?,last_error=''
 WHERE run_nonce=? AND game_id=? AND marriage_id=? AND state='pending'`, state, at.Unix(), key.RunNonce, key.GameID, key.MarriageID)
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return state == "done", nil
}

func (store *PlayerStore) RetryAdventureMarriageReward(ctx context.Context, key AdventureMarriageReward, at time.Time, cause error) error {
	attempts := key.Attempts + 1
	state := "pending"
	if attempts >= AdventureMarriageMaxAttempts {
		state = "failed"
	}
	delay := time.Second << min(attempts-1, 6)
	message := cause.Error()
	if len(message) > 1024 {
		message = message[:1024]
	}
	_, err := store.db.ExecContext(ctx, `UPDATE adventure_marriage_rewards SET attempts=?,state=?,next_attempt_unix=?,last_error=?
 WHERE run_nonce=? AND game_id=? AND marriage_id=? AND state='pending' AND attempts=?`,
		attempts, state, at.Add(delay).Unix(), message, key.RunNonce, key.GameID, key.MarriageID, key.Attempts)
	return err
}

// DeferAdventureMarriageReward handles account-lock contention without using
// up delivery attempts. Once the account is free it can resume automatically.
func (store *PlayerStore) DeferAdventureMarriageReward(ctx context.Context, key AdventureMarriageReward, retryAt time.Time, cause error) error {
	_, err := store.db.ExecContext(ctx, `UPDATE adventure_marriage_rewards SET next_attempt_unix=?,last_error=?
	WHERE run_nonce=? AND game_id=? AND marriage_id=? AND state='pending' AND attempts=?`,
		retryAt.Unix(), cause.Error(), key.RunNonce, key.GameID, key.MarriageID, key.Attempts)
	return err
}

// Recovery is process-independent: game IDs can be reused under a new nonce,
// but old completed rows never become eligible again. Exhausted rows retain
// their award and receive one fresh bounded delivery budget after restart.
func (store *PlayerStore) RecoverAdventureMarriageRewards(ctx context.Context) error {
	_, err := store.db.ExecContext(ctx, `UPDATE adventure_marriage_rewards SET state='pending',attempts=0,next_attempt_unix=0
 WHERE state IN ('pending','failed')`)
	return err
}
