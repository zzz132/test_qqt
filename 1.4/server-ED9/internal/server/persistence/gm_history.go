package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

const gmHistorySchema = `CREATE TABLE IF NOT EXISTS gm_operation_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	kind TEXT NOT NULL CHECK (kind IN ('broadcast', 'rewards')),
	actor TEXT NOT NULL,
	created_utc TEXT NOT NULL,
	details_json TEXT NOT NULL,
	recipients_json TEXT NOT NULL
)`

type GMHistoryItem struct {
	RewardItem
	Name string `json:"name"`
}

// GMHistoryStoredItem is the read-only projection of one persisted reward
// item. Quantity is signed because rows written by an earlier build can hold a
// negative value (for example -1). The history endpoints preserve that raw
// value instead of failing the whole page; it is never used to apply a reward
// and never accepted from a grant request. New grants still use
// RewardItem.Quantity (uint32) with the usual 1..MaxRewardItemQuantity check.
type GMHistoryStoredItem struct {
	ItemID          uint16 `json:"item_id"`
	Quantity        int64  `json:"quantity"`
	AvailablePeriod uint32 `json:"available_period,omitempty"`
	Name            string `json:"name"`
}

// GMHistoryStoredDetails mirrors GMHistoryDetails for reads. It is a separate
// type so historical compatibility never loosens the write-side grant model.
type GMHistoryStoredDetails struct {
	Message        string                `json:"message,omitempty"`
	Scope          string                `json:"scope,omitempty"`
	RecipientCount int                   `json:"recipient_count"`
	Money          uint32                `json:"money,omitempty"`
	Items          []GMHistoryStoredItem `json:"items,omitempty"`
}

type GMHistoryDetails struct {
	Message        string          `json:"message,omitempty"`
	Scope          string          `json:"scope,omitempty"`
	RecipientCount int             `json:"recipient_count"`
	Money          uint32          `json:"money,omitempty"`
	Items          []GMHistoryItem `json:"items,omitempty"`
}

// GMRewardAudit is server-owned metadata, never accepted from the request body.
type GMRewardAudit struct {
	Actor string
	Scope string
	Items []GMHistoryItem
}

type GMHistoryRecord struct {
	ID        int64                  `json:"id"`
	Kind      string                 `json:"kind"`
	Actor     string                 `json:"actor"`
	CreatedAt time.Time              `json:"created_at"`
	Details   GMHistoryStoredDetails `json:"details"`
	UINs      []uint32               `json:"uins,omitempty"`
}

type GMHistoryPage struct {
	Records    []GMHistoryRecord `json:"records"`
	Page       int               `json:"page"`
	PageSize   int               `json:"page_size"`
	TotalCount int               `json:"total_count"`
	TotalPages int               `json:"total_pages"`
}

func insertGMHistoryTx(ctx context.Context, tx *sql.Tx, kind, actor string, details GMHistoryDetails, recipients []uint32) error {
	detailJSON, err := json.Marshal(details)
	if err != nil {
		return err
	}
	recipientJSON, err := json.Marshal(recipients)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO gm_operation_history(kind, actor, created_utc, details_json, recipients_json) VALUES (?, ?, ?, ?, ?)`,
		kind, actor, time.Now().UTC().Format(time.RFC3339Nano), string(detailJSON), string(recipientJSON))
	return err
}

// RecordGMBroadcast persists the submission before invoking the broadcast callback.
// The callback provides no delivery acknowledgement from individual clients.
func (store *PlayerStore) RecordGMBroadcast(ctx context.Context, actor, message string) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := insertGMHistoryTx(ctx, tx, "broadcast", actor, GMHistoryDetails{Message: message}, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func (store *PlayerStore) ListGMHistory(ctx context.Context, kind string, page, size int) (GMHistoryPage, error) {
	result := GMHistoryPage{Records: []GMHistoryRecord{}, Page: page, PageSize: size}
	if page < 1 || size < 1 || size > 100 {
		return result, fmt.Errorf("invalid history pagination")
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM gm_operation_history WHERE kind = ?`, kind).Scan(&result.TotalCount); err != nil {
		return result, err
	}
	result.TotalPages = (result.TotalCount + size - 1) / size
	if result.TotalPages == 0 {
		page = 1
		result.Page = page
	} else if page > result.TotalPages {
		page = result.TotalPages
		result.Page = page
	}
	// Recipient snapshots are loaded only when opening a record's details.
	rows, err := tx.QueryContext(ctx, `SELECT id, kind, actor, created_utc, details_json FROM gm_operation_history WHERE kind = ? ORDER BY id DESC LIMIT ? OFFSET ?`, kind, size, (page-1)*size)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var record GMHistoryRecord
		var created, details string
		if err := rows.Scan(&record.ID, &record.Kind, &record.Actor, &created, &details); err != nil {
			return result, err
		}
		if err := decodeGMHistory(&record, created, details); err != nil {
			return result, err
		}
		result.Records = append(result.Records, record)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	return result, nil
}

func (store *PlayerStore) GMHistory(ctx context.Context, kind string, id int64) (GMHistoryRecord, error) {
	var record GMHistoryRecord
	var created, details, recipients string
	err := store.db.QueryRowContext(ctx, `SELECT id, kind, actor, created_utc, details_json, recipients_json FROM gm_operation_history WHERE kind = ? AND id = ?`, kind, id).
		Scan(&record.ID, &record.Kind, &record.Actor, &created, &details, &recipients)
	if err != nil {
		return record, err
	}
	if err := decodeGMHistory(&record, created, details); err != nil {
		return record, err
	}
	err = json.Unmarshal([]byte(recipients), &record.UINs)
	return record, err
}

func decodeGMHistory(record *GMHistoryRecord, created, details string) error {
	var err error
	record.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(details), &record.Details)
}
