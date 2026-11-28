package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"qqtang/internal/protocol/game"
)

const (
	TaskStateAvailable uint16 = 0
	TaskStateActive    uint16 = 1
	TaskStateCompleted uint16 = 2
	TaskStateClaimed   uint16 = 3
)

type TaskSeed struct {
	TaskID        uint16
	ProgressSlots int
}
type TaskRecord struct {
	TaskID                 uint16
	State                  uint16
	Progress               []uint16
	AcceptedUnix, Deadline uint32
}

type TaskReward struct {
	Points uint32
	Honor  uint32
	Items  []game.ItemInfo
}

func validateTaskDayKey(dayKey string) error {
	parsed, err := time.Parse("2006-01-02", dayKey)
	if err != nil || parsed.Format("2006-01-02") != dayKey {
		return fmt.Errorf("invalid task day key %q", dayKey)
	}
	return nil
}

func (store *PlayerStore) EnsureDailyTasks(ctx context.Context, uin uint32, dayKey string, seeds []TaskSeed) ([]TaskRecord, error) {
	if store == nil || store.db == nil || uin == 0 {
		return nil, fmt.Errorf("task player store or UIN is invalid")
	}
	if err := validateTaskDayKey(dayKey); err != nil {
		return nil, err
	}
	if len(seeds) > 6 {
		return nil, fmt.Errorf("task seed count %d exceeds 6", len(seeds))
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin daily tasks: %w", err)
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, seed := range seeds {
		if seed.TaskID == 0 || seed.ProgressSlots < 0 || seed.ProgressSlots > 6 {
			return nil, fmt.Errorf("invalid task seed %+v", seed)
		}
		progress, _ := json.Marshal(make([]uint16, seed.ProgressSlots))
		if _, err = tx.ExecContext(ctx, `INSERT INTO player_tasks(uin,day_key,task_id,state,progress_json,created_utc,updated_utc)
			VALUES(?,?,?,?,?,?,?) ON CONFLICT(uin,day_key,task_id) DO NOTHING`, uin, dayKey, seed.TaskID, TaskStateAvailable, string(progress), now, now); err != nil {
			return nil, fmt.Errorf("ensure task %d: %w", seed.TaskID, err)
		}
	}
	records := make([]TaskRecord, 0, len(seeds))
	for _, seed := range seeds {
		record, loadErr := loadTaskRecordTx(ctx, tx, uin, dayKey, seed.TaskID)
		if loadErr != nil {
			return nil, loadErr
		}
		if len(record.Progress) != seed.ProgressSlots {
			return nil, fmt.Errorf("task %d progress slots %d, want %d", seed.TaskID, len(record.Progress), seed.ProgressSlots)
		}
		records = append(records, record)
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit daily tasks: %w", err)
	}
	return records, nil
}

func (store *PlayerStore) UpdateDailyTasks(ctx context.Context, uin uint32, dayKey string, update func([]TaskRecord) error) ([]TaskRecord, error) {
	if store == nil || store.db == nil || uin == 0 || update == nil {
		return nil, fmt.Errorf("task update arguments are invalid")
	}
	if err := validateTaskDayKey(dayKey); err != nil {
		return nil, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT task_id,state,progress_json,accepted_unix,deadline_unix FROM player_tasks WHERE uin=? AND day_key=? ORDER BY task_id`, uin, dayKey)
	if err != nil {
		return nil, err
	}
	var records []TaskRecord
	for rows.Next() {
		var record TaskRecord
		var encoded string
		if err = rows.Scan(&record.TaskID, &record.State, &encoded, &record.AcceptedUnix, &record.Deadline); err != nil {
			rows.Close()
			return nil, err
		}
		if err = json.Unmarshal([]byte(encoded), &record.Progress); err != nil {
			rows.Close()
			return nil, fmt.Errorf("decode task %d progress: %w", record.TaskID, err)
		}
		records = append(records, record)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err = update(records); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, record := range records {
		if record.State > TaskStateClaimed || len(record.Progress) > 6 {
			return nil, fmt.Errorf("invalid updated task %+v", record)
		}
		encoded, _ := json.Marshal(record.Progress)
		result, execErr := tx.ExecContext(ctx, `UPDATE player_tasks SET state=?,progress_json=?,accepted_unix=?,deadline_unix=?,updated_utc=? WHERE uin=? AND day_key=? AND task_id=?`, record.State, string(encoded), record.AcceptedUnix, record.Deadline, now, uin, dayKey, record.TaskID)
		if execErr != nil {
			return nil, execErr
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return nil, sql.ErrNoRows
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return records, nil
}

func loadTaskRecordTx(ctx context.Context, tx *sql.Tx, uin uint32, dayKey string, taskID uint16) (TaskRecord, error) {
	var record TaskRecord
	var encoded string
	err := tx.QueryRowContext(ctx, `SELECT task_id,state,progress_json,accepted_unix,deadline_unix FROM player_tasks WHERE uin=? AND day_key=? AND task_id=?`, uin, dayKey, taskID).Scan(&record.TaskID, &record.State, &encoded, &record.AcceptedUnix, &record.Deadline)
	if err != nil {
		return record, fmt.Errorf("load task %d: %w", taskID, err)
	}
	if err = json.Unmarshal([]byte(encoded), &record.Progress); err != nil {
		return record, fmt.Errorf("decode task %d progress: %w", taskID, err)
	}
	return record, nil
}

func (store *PlayerStore) Task(ctx context.Context, uin uint32, dayKey string, taskID uint16) (TaskRecord, error) {
	if store == nil || store.db == nil || uin == 0 || taskID == 0 {
		return TaskRecord{}, fmt.Errorf("task lookup arguments are invalid")
	}
	if err := validateTaskDayKey(dayKey); err != nil {
		return TaskRecord{}, err
	}
	var record TaskRecord
	var encoded string
	err := store.db.QueryRowContext(ctx, `SELECT task_id,state,progress_json,accepted_unix,deadline_unix FROM player_tasks WHERE uin=? AND day_key=? AND task_id=?`, uin, dayKey, taskID).Scan(&record.TaskID, &record.State, &encoded, &record.AcceptedUnix, &record.Deadline)
	if err != nil {
		return record, err
	}
	if err = json.Unmarshal([]byte(encoded), &record.Progress); err != nil {
		return record, fmt.Errorf("decode task %d progress: %w", taskID, err)
	}
	return record, nil
}

func (store *PlayerStore) AcceptTask(ctx context.Context, uin uint32, dayKey string, taskID uint16, acceptedUnix, deadlineUnix uint32) (TaskRecord, error) {
	if store == nil || store.db == nil || uin == 0 || taskID == 0 || acceptedUnix == 0 || (deadlineUnix != 0 && deadlineUnix <= acceptedUnix) {
		return TaskRecord{}, fmt.Errorf("task acceptance arguments are invalid")
	}
	if err := validateTaskDayKey(dayKey); err != nil {
		return TaskRecord{}, err
	}
	result, err := store.db.ExecContext(ctx, `UPDATE player_tasks SET state=?,accepted_unix=?,deadline_unix=?,updated_utc=? WHERE uin=? AND day_key=? AND task_id=? AND state=?`,
		TaskStateActive, acceptedUnix, deadlineUnix, time.Now().UTC().Format(time.RFC3339Nano), uin, dayKey, taskID, TaskStateAvailable)
	if err != nil {
		return TaskRecord{}, err
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		return TaskRecord{}, fmt.Errorf("task %d is not available", taskID)
	}
	return store.Task(ctx, uin, dayKey, taskID)
}

// ClaimTask atomically changes a completed task to claimed and grants every
// configured reward. A repeated or premature request rolls back without
// changing either the task row or the account.
func (store *PlayerStore) ClaimTask(ctx context.Context, uin uint32, dayKey string, taskID uint16, reward TaskReward) (game.PlayerProfile, error) {
	if store == nil || store.db == nil || uin == 0 || taskID == 0 {
		return game.PlayerProfile{}, fmt.Errorf("task claim arguments are invalid")
	}
	if err := validateTaskDayKey(dayKey); err != nil {
		return game.PlayerProfile{}, err
	}
	for _, item := range reward.Items {
		if item.ItemID == 0 || item.NumOfItem == 0 || item.AvailPeriod == 0 {
			return game.PlayerProfile{}, fmt.Errorf("invalid task reward item %+v", item)
		}
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return game.PlayerProfile{}, fmt.Errorf("begin task claim: %w", err)
	}
	defer tx.Rollback()
	var state uint16
	if err = tx.QueryRowContext(ctx, `SELECT state FROM player_tasks WHERE uin=? AND day_key=? AND task_id=?`, uin, dayKey, taskID).Scan(&state); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("load task claim state: %w", err)
	}
	if state != TaskStateCompleted {
		return game.PlayerProfile{}, fmt.Errorf("task %d state %d is not completed", taskID, state)
	}
	profile, err := readProfileRecordTx(ctx, tx, uin)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	at := time.Now().UTC()
	if reward.Points > 0 {
		allowed, limitErr := competitiveExperienceAllowanceTx(ctx, tx, uin, reward.Points, store.CompetitiveDailyExperienceLimit(), at)
		if limitErr != nil {
			return game.PlayerProfile{}, limitErr
		}
		profile.GameInfo, _ = game.ApplyCompetitiveExperience(profile.GameInfo, allowed)
	}
	if uint64(profile.Honor)+uint64(reward.Honor) > math.MaxUint32 {
		profile.Honor = math.MaxUint32
	} else {
		profile.Honor += reward.Honor
	}
	if err = writeProfileRecordTxAt(ctx, tx, uin, profile, at); err != nil {
		return game.PlayerProfile{}, err
	}
	grantIDs := make([]uint16, 0, len(reward.Items))
	for _, item := range reward.Items {
		grantIDs = append(grantIDs, item.ItemID)
	}
	if err = validateInventoryKindLimitTx(ctx, tx, uin, grantIDs); err != nil {
		return game.PlayerProfile{}, err
	}
	for _, item := range reward.Items {
		if _, err = tx.ExecContext(ctx, `INSERT INTO player_inventory(
			uin,item_id,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period
		) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(uin,item_id) DO UPDATE SET
			quantity=min(4294967295,player_inventory.quantity+excluded.quantity),
			buy_time=CASE WHEN player_inventory.available_period=4294967295 THEN player_inventory.buy_time ELSE excluded.buy_time END,
			available_period=max(player_inventory.available_period,excluded.available_period)`,
			uin, item.ItemID, item.NumOfItem, item.ItemStatus, item.ItemRoleID, item.ItemEffect, item.ItemColor, item.BuyTime, item.AvailPeriod); err != nil {
			return game.PlayerProfile{}, fmt.Errorf("grant task %d item %d: %w", taskID, item.ItemID, err)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `UPDATE player_tasks SET state=?,updated_utc=?,claimed_utc=? WHERE uin=? AND day_key=? AND task_id=? AND state=?`, TaskStateClaimed, now, now, uin, dayKey, taskID, TaskStateCompleted)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		return game.PlayerProfile{}, fmt.Errorf("task %d claim lost completion state", taskID)
	}
	if err = tx.Commit(); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("commit task claim: %w", err)
	}
	return store.Load(ctx, uin)
}
