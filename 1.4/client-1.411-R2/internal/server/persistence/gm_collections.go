package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"qqtang/internal/game/petplan"
)

const gmCollectionResetSchema = `CREATE TABLE IF NOT EXISTS gm_collection_resets (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    uin INTEGER NOT NULL, actor TEXT NOT NULL, created_utc TEXT NOT NULL,
    codex_scope TEXT NOT NULL CHECK (codex_scope IN ('s', 'all')),
    inventory_kinds INTEGER NOT NULL, pet_count INTEGER NOT NULL,
    codex_acquired INTEGER NOT NULL, codex_activated INTEGER NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('success', 'failed')),
    error TEXT NOT NULL DEFAULT ''
)`

type CollectionResetAudit struct {
	Actor      string
	CodexScope string
}

func (audit CollectionResetAudit) Validate() error {
	if strings.TrimSpace(audit.Actor) == "" || len([]rune(audit.Actor)) > 64 {
		return fmt.Errorf("invalid collection reset actor")
	}
	if audit.CodexScope != "s" && audit.CodexScope != "all" {
		return fmt.Errorf("invalid collection reset codex scope")
	}
	return nil
}

type CollectionResetRecord struct {
	ID             int64     `json:"id"`
	UIN            uint32    `json:"uin"`
	Actor          string    `json:"actor"`
	CreatedAt      time.Time `json:"created_at"`
	CodexScope     string    `json:"codex_scope"`
	InventoryKinds int64     `json:"inventory_kinds"`
	PetCount       int64     `json:"pet_count"`
	CodexAcquired  int64     `json:"codex_acquired"`
	CodexActivated int64     `json:"codex_activated"`
	Status         string    `json:"status"`
	Error          string    `json:"error,omitempty"`
}

func insertCollectionResetLog(ctx context.Context, query interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, record CollectionResetRecord) error {
	_, err := query.ExecContext(ctx, `INSERT INTO gm_collection_resets
        (uin, actor, created_utc, codex_scope, inventory_kinds, pet_count, codex_acquired, codex_activated, status, error)
        VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, record.UIN, record.Actor, record.CreatedAt.UTC().Format(time.RFC3339Nano),
		record.CodexScope, record.InventoryKinds, record.PetCount, record.CodexAcquired, record.CodexActivated, record.Status, record.Error)
	return err
}

// ResetPlayerCollections clears ownership and selected codex rewards in one
// transaction with its success log. This is not a release and never activates
// blessings. The caller serializes the account and drains its old sockets.
func (store *PlayerStore) ResetPlayerCollections(ctx context.Context, uin uint32, audit CollectionResetAudit) error {
	if store == nil || store.db == nil || uin == 0 {
		return fmt.Errorf("collection reset requires a store and non-zero UIN")
	}
	if err := audit.Validate(); err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists uint32
	if err = tx.QueryRowContext(ctx, `SELECT uin FROM local_players WHERE uin = ?`, uin).Scan(&exists); err != nil {
		return fmt.Errorf("find collection reset account: %w", err)
	}
	record := CollectionResetRecord{UIN: uin, Actor: audit.Actor, CodexScope: audit.CodexScope, CreatedAt: time.Now().UTC(), Status: "success"}
	for _, area := range []struct {
		table string
		count *int64
	}{
		{"player_inventory", &record.InventoryKinds}, {"player_loadouts", nil}, {"player_recipes", nil},
		{"player_pets", &record.PetCount}, {"player_pet_codex", &record.CodexAcquired},
		{"player_pet_codex_activations", &record.CodexActivated}, {"player_pet_codex_daily", nil},
		{"pet_codex_material_remainders", nil},
	} {
		// Only fixed table names enter this SQL; the account is bound.
		statement := `DELETE FROM ` + area.table + ` WHERE uin = ?`
		args := []any{uin}
		if audit.CodexScope == "s" && (area.table == "player_pet_codex" || area.table == "player_pet_codex_activations") {
			ids := petplan.ByRank(petplan.RankS)
			if len(ids) == 0 {
				return fmt.Errorf("S-rank codex catalog is empty")
			}
			statement += ` AND pet_type_id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
			for _, pet := range ids {
				args = append(args, pet.PetTypeID)
			}
		}
		result, deleteErr := tx.ExecContext(ctx, statement, args...)
		if deleteErr != nil {
			return fmt.Errorf("reset %s for UIN %d: %w", area.table, uin, deleteErr)
		}
		if area.count != nil {
			if *area.count, err = result.RowsAffected(); err != nil {
				return err
			}
		}
	}
	// Pet care cascades from pets. Marriage fractions belong to both spouses
	// and stay, as do credentials, currency, progression and event claims.
	// Edit only these JSON paths to preserve even fields unknown to this build.
	if _, err = tx.ExecContext(ctx, `UPDATE local_players SET profile_json =
        json_set(profile_json, '$.inventory', NULL, '$.game_info.pet_id', 0), updated_utc = ?
        WHERE uin = ?`, record.CreatedAt.Format(time.RFC3339Nano), uin); err != nil {
		return fmt.Errorf("clear collection references for UIN %d: %w", uin, err)
	}
	if err = insertCollectionResetLog(ctx, tx, record); err != nil {
		return fmt.Errorf("record collection reset for UIN %d: %w", uin, err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit collection reset for UIN %d: %w", uin, err)
	}
	return nil
}

// Failed attempts are separate from the rolled-back clear transaction.
func (store *PlayerStore) RecordCollectionResetFailure(ctx context.Context, uin uint32, audit CollectionResetAudit, failure error) error {
	if err := audit.Validate(); err != nil {
		return err
	}
	if uin == 0 || failure == nil {
		return fmt.Errorf("failed collection reset requires an account and error")
	}
	return insertCollectionResetLog(ctx, store.db, CollectionResetRecord{UIN: uin, Actor: audit.Actor, CodexScope: audit.CodexScope, CreatedAt: time.Now().UTC(), Status: "failed", Error: failure.Error()})
}

func (store *PlayerStore) ListCollectionResetHistory(ctx context.Context, uin uint32) ([]CollectionResetRecord, error) {
	records := []CollectionResetRecord{}
	rows, err := store.db.QueryContext(ctx, `SELECT id, uin, actor, created_utc, codex_scope,
        inventory_kinds, pet_count, codex_acquired, codex_activated, status, error
        FROM gm_collection_resets WHERE uin = ? ORDER BY id DESC LIMIT 50`, uin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var record CollectionResetRecord
		var created string
		if err = rows.Scan(&record.ID, &record.UIN, &record.Actor, &created, &record.CodexScope, &record.InventoryKinds, &record.PetCount, &record.CodexAcquired, &record.CodexActivated, &record.Status, &record.Error); err != nil {
			return nil, err
		}
		if record.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}
