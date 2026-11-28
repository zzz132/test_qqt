package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"qqtang/internal/game/contests"
)

// SaveContestNativeDataRun stores a partial immutable journal forensics report.
// Complete reports require SaveContestNativeDataRunWithReceipt; rediscovery
// from disk cannot manufacture successful-close provenance.
// It does not change result_json, old replay flags, ranking gates,
// rewards, or sanction policy. File IO completes before taking SQLite's sole
// connection. Missing/failed native coverage can be stored as such.
func (store *PlayerStore) SaveContestNativeDataRun(ctx context.Context, ownerUIN uint32, report contests.NativeDataRunReport) error {
	if report.NativeDataComplete {
		return contests.ErrNativeDataCloseUntrusted
	}
	return store.saveContestNativeDataRun(ctx, ownerUIN, report, false)
}

// SaveContestNativeDataRunWithReceipt admits a complete manifest only from the
// live run's original process-local successful-close capability. Neither report
// JSON nor a caller-supplied success boolean can substitute for that capability.
func (store *PlayerStore) SaveContestNativeDataRunWithReceipt(ctx context.Context, ownerUIN uint32, report contests.NativeDataRunReport, receipt *contests.NativeDataCloseReceipt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := contests.ValidateNativeDataCloseReceipt(store.contestArchiveRoot, report, receipt); err != nil {
		return err
	}
	return store.saveContestNativeDataRun(ctx, ownerUIN, report, true)
}

func (store *PlayerStore) saveContestNativeDataRun(ctx context.Context, ownerUIN uint32, report contests.NativeDataRunReport, trusted bool) error {
	if ownerUIN == 0 || !contests.ValidID(report.RunID) {
		return contests.ErrNativeDataConflict
	}
	actual, err := contests.ReadNativeDataRun(store.contestArchiveRoot, report.RunID)
	if err != nil {
		return fmt.Errorf("verify native journal before persistence: %w", err)
	}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	frozen, err := json.Marshal(actual)
	if err != nil {
		return err
	}
	if report.ManifestSHA256 == "" || report.ManifestSHA256 != actual.ManifestSHA256 || string(data) != string(frozen) {
		return contests.ErrNativeDataConflict
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var uin uint32
	if err = tx.QueryRowContext(ctx, `SELECT uin FROM contest_runs WHERE id=?`, report.RunID).Scan(&uin); err != nil {
		return err
	}
	if uin != ownerUIN {
		return contests.ErrNativeDataConflict
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS contest_native_data_runs (
	 run_id TEXT PRIMARY KEY REFERENCES contest_runs(id) ON DELETE CASCADE,
	 owner_uin INTEGER NOT NULL,
	 manifest_sha256 TEXT NOT NULL CHECK(length(manifest_sha256)=64),
	 report_json TEXT NOT NULL
	)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO contest_native_data_runs(run_id,owner_uin,manifest_sha256,report_json) VALUES(?,?,?,?) ON CONFLICT(run_id) DO NOTHING`, report.RunID, ownerUIN, report.ManifestSHA256, string(data)); err != nil {
		return err
	}
	var savedOwner uint32
	var savedSHA, savedJSON string
	if err = tx.QueryRowContext(ctx, `SELECT owner_uin,manifest_sha256,report_json FROM contest_native_data_runs WHERE run_id=?`, report.RunID).Scan(&savedOwner, &savedSHA, &savedJSON); err != nil {
		return err
	}
	if savedOwner != ownerUIN || savedSHA != report.ManifestSHA256 || savedJSON != string(data) {
		return contests.ErrNativeDataConflict
	}
	if trusted {
		// This is a durable record of an admission already checked in this
		// process, never a way to recreate the process-local capability.
		if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS contest_native_data_close_admissions (
		 run_id TEXT PRIMARY KEY REFERENCES contest_native_data_runs(run_id) ON DELETE CASCADE,
		 owner_uin INTEGER NOT NULL,
		 manifest_sha256 TEXT NOT NULL,
		 report_json TEXT NOT NULL
		)`); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO contest_native_data_close_admissions(run_id,owner_uin,manifest_sha256,report_json) VALUES(?,?,?,?) ON CONFLICT(run_id) DO NOTHING`, report.RunID, ownerUIN, report.ManifestSHA256, string(data)); err != nil {
			return err
		}
		var admittedOwner uint32
		var admittedSHA, admittedJSON string
		if err = tx.QueryRowContext(ctx, `SELECT owner_uin,manifest_sha256,report_json FROM contest_native_data_close_admissions WHERE run_id=?`, report.RunID).Scan(&admittedOwner, &admittedSHA, &admittedJSON); err != nil {
			return err
		}
		if admittedOwner != ownerUIN || admittedSHA != report.ManifestSHA256 || admittedJSON != string(data) {
			return contests.ErrNativeDataCloseUntrusted
		}
	}
	return tx.Commit()
}

// Load does not create a table in a legacy database. Owner binding and the
// actual immutable files are rechecked before exposing a saved manifest.
func (store *PlayerStore) LoadContestNativeDataRun(ctx context.Context, ownerUIN uint32, id string) (*contests.NativeDataRunReport, error) {
	if ownerUIN == 0 || !contests.ValidID(id) {
		return nil, contests.ErrNativeDataConflict
	}
	var exists int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='contest_native_data_runs'`).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, nil
	}
	var raw, expected string
	err := store.db.QueryRowContext(ctx, `SELECT report_json,manifest_sha256 FROM contest_native_data_runs WHERE run_id=? AND owner_uin=?`, id, ownerUIN).Scan(&raw, &expected)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	actual, err := contests.ReadNativeDataRun(store.contestArchiveRoot, id)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(actual)
	if err != nil {
		return nil, err
	}
	if expected != actual.ManifestSHA256 || raw != string(body) {
		return nil, contests.ErrNativeDataConflict
	}
	if actual.NativeDataComplete {
		// Older report-only rows remain forensic material, not proof that a
		// successful live close was ever observed. Loads never mint receipts.
		var tableExists int
		if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='contest_native_data_close_admissions'`).Scan(&tableExists); err != nil {
			return nil, err
		}
		if tableExists == 0 {
			return nil, contests.ErrNativeDataCloseUntrusted
		}
		var admitted int
		if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM contest_native_data_close_admissions WHERE run_id=? AND owner_uin=? AND manifest_sha256=? AND report_json=?`, id, ownerUIN, expected, raw).Scan(&admitted); err != nil {
			return nil, err
		}
		if admitted != 1 {
			return nil, contests.ErrNativeDataCloseUntrusted
		}
	}
	return &actual, nil
}
