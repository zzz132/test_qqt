package persistence

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"qqtang/internal/game/securityaudit"
)

// A pending stage records observations, never an estimated reward/debit. The
// boot nonce is the existing authoritative reward-run nonce, not client input.
const minimumVictoryPendingSchema = `CREATE TABLE IF NOT EXISTS minimum_victory_stage_proofs (
 cursor INTEGER PRIMARY KEY AUTOINCREMENT,
 boot_nonce TEXT NOT NULL, game_id INTEGER NOT NULL, stage_id INTEGER NOT NULL,
 owner_uin INTEGER NOT NULL, reporter_uin INTEGER NOT NULL,
 proof_sha256 TEXT NOT NULL, proof_json TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('pending_final_award','settled','not_winner')),
 event_id TEXT NOT NULL DEFAULT '', created_utc TEXT NOT NULL,
 UNIQUE(boot_nonce,game_id,stage_id,owner_uin));
 CREATE INDEX IF NOT EXISTS minimum_victory_pending_cursor ON minimum_victory_stage_proofs(state,cursor);`

type PendingMinimumVictoryProof struct {
	Cursor             int64                                `json:"cursor"`
	BootNonce          string                               `json:"boot_nonce"`
	GameID             uint32                               `json:"game_id"`
	StageID            uint32                               `json:"stage_id"`
	OwnerUIN           uint32                               `json:"owner_uin"`
	ReporterUIN        uint32                               `json:"reporter_uin"`
	ProofSHA256        string                               `json:"proof_sha256"`
	Proof              securityaudit.MinimumVictoryEvidence `json:"proof"`
	State              string                               `json:"state"`
	CreatedUTC         string                               `json:"created_utc"`
	NormalFinalAward   *uint32                              `json:"normal_final_award"`
	RequestedDeduction *uint64                              `json:"requested_deduction"`
}

func validMinimumVictoryBoot(nonce string) bool {
	if len(nonce) != 32 {
		return false
	}
	b, err := hex.DecodeString(nonce)
	return err == nil && hex.EncodeToString(b) == nonce
}

// RecordMinimumVictoryProof accepts only a server-frozen proof for an existing
// registered party. All original owners are inserted in one transaction. An
// identical retry is harmless even after finalization; a changed payload is not.
func (store *PlayerStore) RecordMinimumVictoryProof(ctx context.Context, nonce string, reporter uint32, proof securityaudit.MinimumVictoryEvidence) error {
	if !validMinimumVictoryBoot(nonce) || reporter == 0 {
		return fmt.Errorf("invalid minimum-victory producer identity")
	}
	if err := securityaudit.ValidateMinimumVictoryEvidence(proof.GameID, []securityaudit.MinimumVictoryEvidence{proof}); err != nil {
		return err
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(raw)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT uin,finalized FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? ORDER BY uin`, nonce, proof.GameID)
	if err != nil {
		return err
	}
	type owner struct {
		uin       uint32
		finalized bool
	}
	owners := []owner{}
	reporterRegistered, anyFinal := false, false
	for rows.Next() {
		var o owner
		if err = rows.Scan(&o.uin, &o.finalized); err != nil {
			rows.Close()
			return err
		}
		owners = append(owners, o)
		reporterRegistered = reporterRegistered || o.uin == reporter
		anyFinal = anyFinal || o.finalized
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if !reporterRegistered || len(owners) == 0 || len(owners) > 8 {
		return fmt.Errorf("minimum-victory producer/party is not registered in this boot")
	}
	var stageCount, thisStage int
	if err = tx.QueryRowContext(ctx, `SELECT count(DISTINCT stage_id),count(CASE WHEN stage_id=? THEN 1 END) FROM minimum_victory_stage_proofs WHERE boot_nonce=? AND game_id=?`, proof.StageID, nonce, proof.GameID).Scan(&stageCount, &thisStage); err != nil {
		return err
	}
	if thisStage == 0 && stageCount >= 128 {
		return fmt.Errorf("minimum-victory stage proof limit")
	}
	for _, o := range owners {
		var previous string
		err = tx.QueryRowContext(ctx, `SELECT proof_json FROM minimum_victory_stage_proofs WHERE boot_nonce=? AND game_id=? AND stage_id=? AND owner_uin=?`, nonce, proof.GameID, proof.StageID, o.uin).Scan(&previous)
		if err == nil {
			if previous != string(raw) {
				return fmt.Errorf("minimum-victory stage already has different frozen evidence")
			}
			continue
		}
		if err != sql.ErrNoRows {
			return err
		}
		if anyFinal {
			return fmt.Errorf("cannot append new evidence to a finalized minimum-victory party")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO minimum_victory_stage_proofs(boot_nonce,game_id,stage_id,owner_uin,reporter_uin,proof_sha256,proof_json,state,created_utc) VALUES(?,?,?,?,?,?,?,'pending_final_award',?)`, nonce, proof.GameID, proof.StageID, o.uin, reporter, hex.EncodeToString(digest[:]), string(raw), time.Now().UTC().Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PendingMinimumVictoryProofsAfter is an administrator-only data source. It
// never resumes a prior boot, invents A, creates a final ledger or changes XP.
func (store *PlayerStore) PendingMinimumVictoryProofsAfter(ctx context.Context, after int64, limit int) ([]PendingMinimumVictoryProof, error) {
	if after < 0 || limit < 1 || limit > 100 {
		return nil, fmt.Errorf("invalid pending proof page")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT cursor,boot_nonce,game_id,stage_id,owner_uin,reporter_uin,proof_sha256,proof_json,state,created_utc FROM minimum_victory_stage_proofs WHERE state='pending_final_award' AND cursor>? ORDER BY cursor LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []PendingMinimumVictoryProof{}
	for rows.Next() {
		var p PendingMinimumVictoryProof
		var raw string
		if err = rows.Scan(&p.Cursor, &p.BootNonce, &p.GameID, &p.StageID, &p.OwnerUIN, &p.ReporterUIN, &p.ProofSHA256, &raw, &p.State, &p.CreatedUTC); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &p.Proof); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

// This runs inside the same final profile/ledger/evidence transaction. It
// prevents a winner from omitting a captured stage or borrowing another boot,
// account or match's proof. Losers close observations without any new action.
func validateMinimumVictoryProofsTx(ctx context.Context, tx *sql.Tx, nonce string, reward AdventureReward) error {
	if !reward.Final {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT stage_id,proof_json,state FROM minimum_victory_stage_proofs WHERE boot_nonce=? AND game_id=? AND owner_uin=? ORDER BY stage_id`, nonce, reward.GameID, reward.UIN)
	if err != nil {
		return err
	}
	type pending struct{ raw, state string }
	stored := map[uint32]pending{}
	for rows.Next() {
		var id uint32
		var p pending
		if err = rows.Scan(&id, &p.raw, &p.state); err != nil {
			rows.Close()
			return err
		}
		stored[id] = p
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if !reward.Won {
		_, err = tx.ExecContext(ctx, `UPDATE minimum_victory_stage_proofs SET state='not_winner' WHERE boot_nonce=? AND game_id=? AND owner_uin=? AND state='pending_final_award'`, nonce, reward.GameID, reward.UIN)
		return err
	}
	if len(stored) != len(reward.MinimumVictoryEvidence) {
		return fmt.Errorf("minimum-victory final reward lacks its exact durable stage proofs")
	}
	for _, proof := range reward.MinimumVictoryEvidence {
		raw, err := json.Marshal(proof)
		if err != nil {
			return err
		}
		p, exists := stored[proof.StageID]
		if !exists || p.state != "pending_final_award" || p.raw != string(raw) {
			return fmt.Errorf("minimum-victory proof belongs to another boot/match/owner or changed stage")
		}
	}
	return nil
}

func settleMinimumVictoryProofsTx(ctx context.Context, tx *sql.Tx, nonce string, reward AdventureReward, eventID string) error {
	result, err := tx.ExecContext(ctx, `UPDATE minimum_victory_stage_proofs SET state='settled',event_id=? WHERE boot_nonce=? AND game_id=? AND owner_uin=? AND state='pending_final_award'`, eventID, nonce, reward.GameID, reward.UIN)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != int64(len(reward.MinimumVictoryEvidence)) {
		return fmt.Errorf("minimum-victory durable claim count changed")
	}
	return nil
}
