package persistence

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"qqtang/internal/game/contests"
)

var (
	ErrContestReplayContractMissing    = errors.New("independent contest replay contract missing")
	ErrContestReplaySchemaInvalid      = errors.New("contest replay schema or one-time cutover marker invalid")
	ErrContestReplayContractMismatch   = errors.New("contest replay contract does not match immutable identity")
	ErrContestNativeManifestConflict   = errors.New("contest native manifest conflicts with pinned identity")
	ErrContestNativeEvidenceConflict   = errors.New("contest native evidence conflicts with attached receipt")
	ErrContestNativeEvidenceIncomplete = errors.New("contest native evidence is not independently complete")
)

// Independent from QQ1's contest_native_data_runs journal. Contracts freeze
// creation identity; native evidence is a late attachment, never a new result.
// Physical native-source verification and rank/reward integration are external.
// These definitions are also the v1 schema contract. Existing installations
// are validated before any CREATE, so startup never repairs a partial schema or
// repopulates legacy records after activation. Unrelated QQ1 journal tables are
// deliberately outside this namespace.
var contestReplaySchemaV1 = []string{
	`CREATE TABLE IF NOT EXISTS contest_replay_contracts (
		 run_id TEXT PRIMARY KEY REFERENCES contest_runs(id) ON DELETE CASCADE,
		 uin INTEGER NOT NULL, requirement TEXT NOT NULL,
		 identity_json TEXT NOT NULL CHECK(json_valid(identity_json)),
		 metadata_sha256 TEXT NOT NULL CHECK(length(metadata_sha256)=64),
		 manifest_sha256 TEXT CHECK(manifest_sha256 IS NULL OR length(manifest_sha256)=64)
		)`,
	`CREATE TABLE IF NOT EXISTS contest_native_evidence (
		 run_id TEXT PRIMARY KEY REFERENCES contest_replay_contracts(run_id) ON DELETE CASCADE,
		 uin INTEGER NOT NULL, manifest_sha256 TEXT NOT NULL,
		 final_result_sha256 TEXT NOT NULL, report_sha256 TEXT NOT NULL,
		 report_json TEXT NOT NULL CHECK(json_valid(report_json)), attached_utc TEXT NOT NULL
		)`,
	`CREATE TABLE IF NOT EXISTS contest_replay_legacy_runs (
		 run_id TEXT PRIMARY KEY REFERENCES contest_runs(id) ON DELETE CASCADE,
		 uin INTEGER NOT NULL, requirement TEXT NOT NULL,
		 identity_json TEXT NOT NULL CHECK(json_valid(identity_json)),
		 metadata_sha256 TEXT NOT NULL CHECK(length(metadata_sha256)=64)
		)`,
	`CREATE TABLE IF NOT EXISTS contest_replay_cutover (
		 id INTEGER PRIMARY KEY CHECK(id=1), version INTEGER NOT NULL CHECK(version=1)
		)`,
	`CREATE TRIGGER IF NOT EXISTS contest_replay_contract_identity_immutable
		 BEFORE UPDATE OF run_id,uin,requirement,identity_json,metadata_sha256 ON contest_replay_contracts
		 BEGIN SELECT RAISE(ABORT,'immutable replay creation contract'); END`,
	`CREATE TRIGGER IF NOT EXISTS contest_replay_contract_manifest_immutable
		 BEFORE UPDATE OF manifest_sha256 ON contest_replay_contracts
		 WHEN OLD.manifest_sha256 IS NOT NULL AND NEW.manifest_sha256 IS NOT OLD.manifest_sha256
		 BEGIN SELECT RAISE(ABORT,'immutable replay manifest'); END`,
	`CREATE TRIGGER IF NOT EXISTS contest_native_evidence_immutable
		 BEFORE UPDATE ON contest_native_evidence
		 BEGIN SELECT RAISE(ABORT,'immutable native evidence receipt'); END`,
	`CREATE TRIGGER IF NOT EXISTS contest_replay_legacy_identity_immutable
		 BEFORE UPDATE ON contest_replay_legacy_runs
		 BEGIN SELECT RAISE(ABORT,'immutable historical legacy identity'); END`,
}

func normalizedContestReplayDDL(statement string) string {
	statement = strings.ReplaceAll(statement, "IF NOT EXISTS ", "")
	return strings.Join(strings.Fields(statement), " ")
}

func validateContestReplaySchemaTx(ctx context.Context, tx *sql.Tx) (bool, error) {
	tables := map[string]bool{
		"contest_replay_contracts": true, "contest_native_evidence": true,
		"contest_replay_legacy_runs": true, "contest_replay_cutover": true,
	}
	names := []string{
		"contest_replay_contracts", "contest_native_evidence", "contest_replay_legacy_runs", "contest_replay_cutover",
		"contest_replay_contract_identity_immutable", "contest_replay_contract_manifest_immutable",
		"contest_native_evidence_immutable", "contest_replay_legacy_identity_immutable",
	}
	expected := make(map[string]string, len(names))
	for i, name := range names {
		expected[name] = normalizedContestReplayDDL(contestReplaySchemaV1[i])
	}
	rows, err := tx.QueryContext(ctx, `SELECT type,name,tbl_name,sql FROM sqlite_master
	 WHERE name GLOB 'contest_replay_*' OR name IN ('contest_native_evidence','contest_native_evidence_immutable')
	 OR (type='trigger' AND tbl_name IN ('contest_replay_contracts','contest_native_evidence','contest_replay_legacy_runs','contest_replay_cutover'))`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	seen := make(map[string]bool, len(expected))
	for rows.Next() {
		var kind, name, table string
		var statement sql.NullString
		if err = rows.Scan(&kind, &name, &table, &statement); err != nil {
			return false, err
		}
		wanted, known := expected[name]
		if !known || seen[name] || !statement.Valid || normalizedContestReplayDDL(statement.String) != wanted ||
			(tables[name] && (kind != "table" || table != name)) || (!tables[name] && (kind != "trigger" || !tables[table])) {
			return false, ErrContestReplaySchemaInvalid
		}
		seen[name] = true
	}
	if err = rows.Err(); err != nil {
		return false, err
	}
	if len(seen) == 0 {
		return false, nil
	}
	if len(seen) != len(expected) {
		return false, ErrContestReplaySchemaInvalid
	}
	return true, nil
}

func validateContestReplayCutoverTx(ctx context.Context, tx *sql.Tx) error {
	// Do not filter by id: wrong ids, duplicate rows and malformed values are
	// corruption, not a reason to run the one-time snapshot again.
	rows, err := tx.QueryContext(ctx, `SELECT id,version FROM contest_replay_cutover`)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id, version int64
		if err = rows.Scan(&id, &version); err != nil || id != 1 || version != 1 || count != 0 {
			return ErrContestReplaySchemaInvalid
		}
		count++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if count != 1 {
		return ErrContestReplaySchemaInvalid
	}
	return nil
}

func normalizeContestReplayContractsTx(ctx context.Context, tx *sql.Tx) error {
	// Only an entirely absent pre-feature schema is a first activation. A lost
	// marker or partial schema must never cause current mutable JSON to become
	// a new historical allowlist. All DDL and the initial snapshot share this tx.
	present, err := validateContestReplaySchemaTx(ctx, tx)
	if err != nil {
		return err
	}
	if present {
		return validateContestReplayCutoverTx(ctx, tx)
	}
	for _, statement := range contestReplaySchemaV1 {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	// Snapshot ONLY genuine existing legacy rows at this one atomic cutover.
	// Missing contracts after this point never cause a new legacy backfill.
	rows, err := tx.QueryContext(ctx, `SELECT id,uin,kind,map_id,attempt_day,started_utc,status,result_json,metadata_json FROM contest_runs`)
	if err != nil {
		return err
	}
	type oldRow struct {
		id          string
		uin         uint32
		requirement contests.ReplayEvidenceRequirement
		identity    []byte
		metadataSHA string
	}
	var historical []oldRow
	for rows.Next() {
		var record contestReplaySQLRecord
		if err = rows.Scan(&record.id, &record.uin, &record.kind, &record.mapID, &record.day, &record.started, &record.status, &record.raw, &record.metadata); err != nil {
			rows.Close()
			return err
		}
		result, decodeErr := record.result()
		if decodeErr != nil || (result.ReplayRequirement != "" && result.ReplayRequirement != contests.ReplayEvidenceLegacy) {
			continue
		}
		identity := contestCreationIdentity(result)
		if err = validateContestCreationIdentity(identity, result.ReplayRequirement); err != nil {
			continue
		}
		encoded, marshalErr := json.Marshal(identity)
		if marshalErr != nil {
			rows.Close()
			return marshalErr
		}
		historical = append(historical, oldRow{record.id, record.uin, result.ReplayRequirement, encoded, contestNativeSHA(record.metadata)})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, row := range historical {
		if _, err = tx.ExecContext(ctx, `INSERT INTO contest_replay_legacy_runs(run_id,uin,requirement,identity_json,metadata_sha256) VALUES(?,?,?,?,?)`, row.id, row.uin, string(row.requirement), string(row.identity), row.metadataSHA); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO contest_replay_cutover(id,version) VALUES(1,1)`)
	return err
}

func contestCreationIdentity(result contests.Result) contests.ReplayRunIdentity {
	run := contests.ReplayRunIdentity{ID: result.ID, UIN: result.UIN, Kind: result.Kind, MapID: result.MapID,
		RuleVersion: result.RuleVersion, AttemptDay: result.AttemptDay, StartedUTC: result.StartedAt.UTC().Format(time.RFC3339Nano),
		CombatHP: result.CombatHP, CombatPoints: result.CombatPoints, CombatRole: result.CombatRole}
	if result.CombatTier != nil {
		run.CombatTierKnown, run.CombatTier = true, *result.CombatTier
	}
	return run
}

func validateContestCreationIdentity(run contests.ReplayRunIdentity, requirement contests.ReplayEvidenceRequirement) error {
	if _, err := contests.FreezeReplayEvidenceRequirement(requirement); err != nil {
		return err
	}
	start, err := time.Parse(time.RFC3339Nano, run.StartedUTC)
	if err != nil || start.IsZero() || start.UTC().Format(time.RFC3339Nano) != run.StartedUTC {
		return ErrContestReplayContractMismatch
	}
	if requirement == contests.ReplayEvidenceNativeMatchV1 && run.RuleVersion == "" {
		return ErrContestReplayContractMismatch
	}
	r := contests.Result{ID: run.ID, UIN: run.UIN, Kind: run.Kind, MapID: run.MapID, StartedAt: start,
		CombatHP: run.CombatHP, CombatPoints: run.CombatPoints, CombatRole: run.CombatRole}
	if run.CombatTierKnown {
		tier := run.CombatTier
		r.CombatTier = &tier
	}
	return r.Validate()
}

func freezeContestReplayContractTx(ctx context.Context, tx *sql.Tx, result contests.Result) error {
	identity := contestCreationIdentity(result)
	if err := validateContestCreationIdentity(identity, result.ReplayRequirement); err != nil {
		return err
	}
	encoded, err := json.Marshal(identity)
	if err != nil {
		return err
	}
	// Hash exactly the same original metadata bytes inserted into contest_runs;
	// JSON parsing/reserialization would erase a meaningful immutable byte pin.
	_, err = tx.ExecContext(ctx, `INSERT INTO contest_replay_contracts(run_id,uin,requirement,identity_json,metadata_sha256) VALUES(?,?,?,?,?)`,
		result.ID, result.UIN, string(result.ReplayRequirement), string(encoded), contestNativeSHA(string(result.Metadata)))
	return err
}

type contestReplaySQLRecord struct {
	id                        string
	uin                       uint32
	kind                      string
	mapID                     uint32
	day, started, status, raw string
	metadata                  string
}

func (record contestReplaySQLRecord) result() (contests.Result, error) {
	var result contests.Result
	if err := json.Unmarshal([]byte(record.raw), &result); err != nil {
		return result, err
	}
	start, err := time.Parse(time.RFC3339Nano, record.started)
	if err != nil || result.ID != record.id || result.UIN != record.uin || string(result.Kind) != record.kind || result.MapID != record.mapID ||
		result.AttemptDay != record.day || !result.StartedAt.Equal(start) || result.Status != record.status {
		return result, ErrContestReplayContractMismatch
	}
	return result, nil
}

type contestReplayQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readContestReplayContract(ctx context.Context, q contestReplayQuery, uin uint32, id string) (contestReplaySQLRecord, contests.Result, contests.NativeEvidenceExpectation, error) {
	var record contestReplaySQLRecord
	var result contests.Result
	var expected contests.NativeEvidenceExpectation
	if uin == 0 || !contests.ValidID(id) {
		return record, result, expected, ErrContestReplayContractMismatch
	}
	err := q.QueryRowContext(ctx, `SELECT id,uin,kind,map_id,attempt_day,started_utc,status,result_json,metadata_json FROM contest_runs WHERE id=?`, id).
		Scan(&record.id, &record.uin, &record.kind, &record.mapID, &record.day, &record.started, &record.status, &record.raw, &record.metadata)
	if err != nil {
		return record, result, expected, err
	}
	if record.uin != uin {
		return record, result, expected, ErrContestReplayContractMismatch
	}
	result, err = record.result()
	if err != nil {
		return record, result, expected, err
	}
	var owner uint32
	var requirement, identity, metadataSHA string
	var manifest sql.NullString
	err = q.QueryRowContext(ctx, `SELECT uin,requirement,identity_json,manifest_sha256,metadata_sha256 FROM contest_replay_contracts WHERE run_id=?`, id).
		Scan(&owner, &requirement, &identity, &manifest, &metadataSHA)
	if errors.Is(err, sql.ErrNoRows) {
		err = q.QueryRowContext(ctx, `SELECT uin,requirement,identity_json,metadata_sha256 FROM contest_replay_legacy_runs WHERE run_id=?`, id).Scan(&owner, &requirement, &identity, &metadataSHA)
		if errors.Is(err, sql.ErrNoRows) {
			return record, result, expected, ErrContestReplayContractMissing
		}
		if err == nil && requirement != "" && requirement != string(contests.ReplayEvidenceLegacy) {
			return record, result, expected, ErrContestReplayContractMismatch
		}
	}
	if err != nil {
		return record, result, expected, err
	}
	if owner != uin || metadataSHA != contestNativeSHA(record.metadata) {
		return record, result, expected, ErrContestReplayContractMismatch
	}
	expected.Requirement, expected.ManifestSHA256 = contests.ReplayEvidenceRequirement(requirement), manifest.String
	if err = json.Unmarshal([]byte(identity), &expected.Run); err != nil {
		return record, result, expected, err
	}
	if err = validateContestCreationIdentity(expected.Run, expected.Requirement); err != nil {
		return record, result, expected, err
	}
	if expected.Run.ID != id || expected.Run.UIN != uin || expected.Run != contestCreationIdentity(result) || expected.Requirement != result.ReplayRequirement {
		return record, result, expected, ErrContestReplayContractMismatch
	}
	return record, result, expected, nil
}

func validContestNativeManifest(value string) bool {
	if len(value) != 64 || value != strings.ToLower(value) || strings.Trim(value, "0") == "" {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// RegisterContestNativeManifestFromTrustedRepository pins the SHA of actual
// run.seal.json BYTES, separately from a later verifier report. Only the trusted
// source repository may call this API after binding its seal to this run. It is
// not a packet/UI endpoint and does not perform that physical-source verifier.
// First registration returns false; exact retries return true. Conflicts never
// change the original pin, creation contract or raw result.
func (store *PlayerStore) RegisterContestNativeManifestFromTrustedRepository(ctx context.Context, uin uint32, id, manifestSHA256 string) (bool, error) {
	if !validContestNativeManifest(manifestSHA256) {
		return false, ErrContestNativeManifestConflict
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	_, _, expected, err := readContestReplayContract(ctx, tx, uin, id)
	if err != nil {
		return false, err
	}
	if expected.Requirement != contests.ReplayEvidenceNativeMatchV1 {
		return false, ErrContestReplayContractMismatch
	}
	if expected.ManifestSHA256 != "" {
		if expected.ManifestSHA256 != manifestSHA256 {
			return false, ErrContestNativeManifestConflict
		}
		return true, tx.Commit()
	}
	updated, err := tx.ExecContext(ctx, `UPDATE contest_replay_contracts SET manifest_sha256=? WHERE run_id=? AND uin=? AND manifest_sha256 IS NULL`, manifestSHA256, id, uin)
	if err != nil {
		return false, err
	}
	count, err := updated.RowsAffected()
	if err != nil {
		return false, err
	}
	if count != 1 {
		return false, ErrContestNativeManifestConflict
	}
	return false, tx.Commit()
}

type ContestNativeEvidenceReceipt struct {
	RunID                                           string
	ManifestSHA256, ReportSHA256, FinalResultSHA256 string
	AttachedAt                                      time.Time
	AlreadyAttached                                 bool
	Decision                                        contests.ReplayEvidenceDecision
}

type contestNativeReceiptRow struct {
	uin                                             uint32
	manifest, finalSHA, reportSHA, report, attached string
}

func readContestNativeReceipt(ctx context.Context, q contestReplayQuery, id string) (contestNativeReceiptRow, error) {
	var row contestNativeReceiptRow
	err := q.QueryRowContext(ctx, `SELECT uin,manifest_sha256,final_result_sha256,report_sha256,report_json,attached_utc FROM contest_native_evidence WHERE run_id=?`, id).
		Scan(&row.uin, &row.manifest, &row.finalSHA, &row.reportSHA, &row.report, &row.attached)
	return row, err
}

func contestNativeSHA(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

// AttachContestNativeEvidenceFromTrustedVerifier accepts ONLY the independent
// server verifier's report. No packet/upload/UI complete flag may be converted
// to this report. The real native verifier is not implemented here.
// Verification must finish before the call; this transaction does only bounded
// value checks and SQLite work, never source I/O, rendering or native decoding.
// A verified but non-cleared/information-incomplete result may retain a data
// receipt while Decision still forbids its score. No old flag is fabricated.
func (store *PlayerStore) AttachContestNativeEvidenceFromTrustedVerifier(ctx context.Context, uin uint32, id string, report contests.NativeEvidenceReport, at time.Time) (ContestNativeEvidenceReceipt, error) {
	var receipt ContestNativeEvidenceReceipt
	proof, err := contests.BindNativeEvidenceFromTrustedReport(report)
	if err != nil {
		return receipt, err
	}
	if at.IsZero() || report.Source != contests.NativeSourceUploaded || report.Verification != contests.NativeVerificationComplete {
		return receipt, ErrContestNativeEvidenceIncomplete
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return receipt, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return receipt, err
	}
	defer tx.Rollback()
	record, result, expected, err := readContestReplayContract(ctx, tx, uin, id)
	if err != nil {
		return receipt, err
	}
	if expected.Requirement != contests.ReplayEvidenceNativeMatchV1 || !result.Finished() {
		return receipt, ErrContestReplayContractMismatch
	}
	if !validContestNativeManifest(expected.ManifestSHA256) || report.ManifestSHA256 != expected.ManifestSHA256 {
		return receipt, ErrContestNativeManifestConflict
	}
	decision := contests.EvaluateReplayEvidence(result, expected, &proof)
	if !decision.RequirementSatisfied {
		return receipt, fmt.Errorf("native final binding rejected: %s", decision.Reason)
	}
	receipt = ContestNativeEvidenceReceipt{RunID: id, ManifestSHA256: expected.ManifestSHA256, ReportSHA256: contestNativeSHA(string(encoded)),
		FinalResultSHA256: contestNativeSHA(record.raw), AttachedAt: at.UTC(), Decision: decision}
	inserted, err := tx.ExecContext(ctx, `INSERT INTO contest_native_evidence(run_id,uin,manifest_sha256,final_result_sha256,report_sha256,report_json,attached_utc)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(run_id) DO NOTHING`, id, uin, receipt.ManifestSHA256, receipt.FinalResultSHA256, receipt.ReportSHA256, string(encoded), receipt.AttachedAt.Format(time.RFC3339Nano))
	if err != nil {
		return ContestNativeEvidenceReceipt{}, err
	}
	count, err := inserted.RowsAffected()
	if err != nil {
		return ContestNativeEvidenceReceipt{}, err
	}
	if count == 0 {
		row, readErr := readContestNativeReceipt(ctx, tx, id)
		if readErr != nil {
			return ContestNativeEvidenceReceipt{}, readErr
		}
		if row.uin != uin || row.manifest != receipt.ManifestSHA256 || row.finalSHA != receipt.FinalResultSHA256 || row.reportSHA != receipt.ReportSHA256 || row.report != string(encoded) {
			return ContestNativeEvidenceReceipt{}, ErrContestNativeEvidenceConflict
		}
		receipt.AttachedAt, err = time.Parse(time.RFC3339Nano, row.attached)
		if err != nil {
			return ContestNativeEvidenceReceipt{}, err
		}
		receipt.AlreadyAttached = true
	}
	if err = tx.Commit(); err != nil {
		return ContestNativeEvidenceReceipt{}, err
	}
	return receipt, nil
}

// ContestReplayEvidenceDecision loads the separate trusted freeze and attached
// report in one read snapshot. It does not certify that source files are still
// present/playable, re-run the physical native verifier, rank or grant rewards.
// Missing native evidence returns a blocked decision; missing/changed freeze or
// corrupted receipt returns an error. Genuine cutover legacy delegates old rules.
func (store *PlayerStore) ContestReplayEvidenceDecision(ctx context.Context, uin uint32, id string) (contests.ReplayEvidenceDecision, error) {
	var empty contests.ReplayEvidenceDecision
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	record, result, expected, err := readContestReplayContract(ctx, tx, uin, id)
	if err != nil {
		return empty, err
	}
	var evidence *contests.BoundNativeEvidence
	if expected.Requirement == contests.ReplayEvidenceNativeMatchV1 {
		row, readErr := readContestNativeReceipt(ctx, tx, id)
		if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
			return empty, readErr
		}
		if readErr == nil {
			if row.uin != uin || row.manifest != expected.ManifestSHA256 || row.finalSHA != contestNativeSHA(record.raw) || row.reportSHA != contestNativeSHA(row.report) {
				return empty, ErrContestNativeEvidenceConflict
			}
			var report contests.NativeEvidenceReport
			if err = json.Unmarshal([]byte(row.report), &report); err != nil {
				return empty, err
			}
			bound, bindErr := contests.BindNativeEvidenceFromTrustedReport(report)
			if bindErr != nil {
				return empty, bindErr
			}
			evidence = &bound
		}
	}
	decision := contests.EvaluateReplayEvidence(result, expected, evidence)
	if evidence != nil && !decision.RequirementSatisfied {
		return empty, ErrContestNativeEvidenceConflict
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	return decision, nil
}
