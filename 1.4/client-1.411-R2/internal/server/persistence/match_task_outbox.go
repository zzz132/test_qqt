package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"qqtang/internal/game/taskcatalog"
	"qqtang/internal/protocol/game"
)

// Frozen at the original result boundary; delayed work never changes its day,
// eligibility instant or task definitions after a config reload or midnight.
type MatchTaskPlan struct {
	CompletionKey string
	At            time.Time
	MapID         uint32
	ModeID        byte
	Result        game.GameResultCode
	Definitions   []taskcatalog.Definition
}

type MatchTaskEvent struct {
	ID  int64
	UIN uint32
	MatchTaskPlan
	Inventory []game.ItemInfo
}

func enqueueMatchTasksTx(ctx context.Context, tx *sql.Tx, nonce string, gameID, uin uint32, profile game.PlayerProfile, plan MatchTaskPlan) error {
	if len(nonce) != 32 || gameID == 0 || plan.At.IsZero() {
		return fmt.Errorf("invalid durable match task identity")
	}
	// Only inventory conditions need a profile snapshot. Do not put a player's
	// entire backpack in the outbox for a task that only counts wins.
	needed := make(map[uint16]bool)
	for _, definition := range plan.Definitions {
		for _, c := range definition.Postconditions {
			if c.Kind == 3 {
				var id uint16
				if _, err := fmt.Sscan(c.ID, &id); err == nil {
					needed[id] = true
				}
			}
		}
	}
	event := MatchTaskEvent{UIN: uin, MatchTaskPlan: plan}
	for _, item := range profile.Inventory {
		if needed[item.ItemID] {
			event.Inventory = append(event.Inventory, item)
		}
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		return err
	}
	ready := 0
	if plan.CompletionKey == "" {
		ready = 1
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO match_task_outbox(run_nonce,game_id,uin,payload,completion_key,ready) VALUES(?,?,?,?,?,?) ON CONFLICT(run_nonce,game_id,uin) DO NOTHING`, nonce, gameID, uin, string(encoded), plan.CompletionKey, ready)
	return err
}

func (store *PlayerStore) PendingMatchTasks(ctx context.Context) ([]MatchTaskEvent, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT id,uin,payload FROM match_task_outbox AS event WHERE ready=1 AND NOT EXISTS (SELECT 1 FROM match_task_outbox AS prior WHERE prior.uin=event.uin AND prior.id<event.id) ORDER BY id LIMIT 32`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []MatchTaskEvent
	for rows.Next() {
		var event MatchTaskEvent
		var raw string
		var id int64
		var uin uint32
		if err = rows.Scan(&id, &uin, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &event); err != nil {
			return nil, err
		}
		event.ID, event.UIN = id, uin
		events = append(events, event)
	}
	return events, rows.Err()
}

func (store *PlayerStore) ReleaseMatchTasks(ctx context.Context, key string) error {
	_, err := store.db.ExecContext(ctx, `UPDATE match_task_outbox SET ready=1 WHERE completion_key=?`, key)
	return err
}

// Only called during Server construction, before accepting any new matches.
// After a process restart no original terminal socket remains to wait for.
func (store *PlayerStore) RecoverMatchTasks(ctx context.Context) error {
	_, err := store.db.ExecContext(ctx, `UPDATE match_task_outbox SET ready=1 WHERE ready=0`)
	return err
}

// Progress and removal of its pending event commit together. A crash or an
// overlapping worker can never count a match twice.
func (store *PlayerStore) ApplyMatchTasks(ctx context.Context, id int64, update func(MatchTaskEvent, []TaskRecord) error) (bool, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var raw string
	var uin uint32
	if err = tx.QueryRowContext(ctx, `SELECT uin,payload FROM match_task_outbox WHERE id=?`, id).Scan(&uin, &raw); err == sql.ErrNoRows {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var event MatchTaskEvent
	if err = json.Unmarshal([]byte(raw), &event); err != nil {
		return false, err
	}
	event.ID, event.UIN = id, uin
	day := event.At.In(time.FixedZone("UTC+8", 8*60*60)).Format("2006-01-02")
	var records []TaskRecord
	for _, def := range event.Definitions {
		progress, _ := json.Marshal(make([]uint16, len(def.Postconditions)))
		if _, err = tx.ExecContext(ctx, `INSERT INTO player_tasks(uin,day_key,task_id,state,progress_json,created_utc,updated_utc) VALUES(?,?,?,?,?,?,?) ON CONFLICT(uin,day_key,task_id) DO NOTHING`, uin, day, def.ID, TaskStateAvailable, string(progress), event.At.UTC().Format(time.RFC3339Nano), event.At.UTC().Format(time.RFC3339Nano)); err != nil {
			return false, err
		}
		record, loadErr := loadTaskRecordTx(ctx, tx, uin, day, uint16(def.ID))
		if loadErr != nil {
			return false, loadErr
		}
		if len(record.Progress) != len(def.Postconditions) {
			return false, fmt.Errorf("task %d slot count changed", def.ID)
		}
		records = append(records, record)
	}
	if err = update(event, records); err != nil {
		return false, err
	}
	for _, r := range records {
		encoded, _ := json.Marshal(r.Progress)
		if _, err = tx.ExecContext(ctx, `UPDATE player_tasks SET state=?,progress_json=?,updated_utc=? WHERE uin=? AND day_key=? AND task_id=?`, r.State, string(encoded), time.Now().UTC().Format(time.RFC3339Nano), uin, day, r.TaskID); err != nil {
			return false, err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM match_task_outbox WHERE id=?`, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
