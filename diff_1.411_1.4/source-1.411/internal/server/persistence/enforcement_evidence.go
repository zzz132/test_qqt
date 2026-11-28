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
	"qqtang/internal/protocol/game"
)

// Evidence and the corresponding account mutation share one transaction. This
// durable feed is also the GM notification source; duplicate requests do not
// allocate a second notification or reapply a moderation/experience action.
const enforcementEvidenceSchema = `CREATE TABLE IF NOT EXISTS enforcement_evidence (
 cursor INTEGER PRIMARY KEY AUTOINCREMENT, event_id TEXT NOT NULL UNIQUE,
 kind TEXT NOT NULL, uin INTEGER NOT NULL, game_id INTEGER NOT NULL,
 action TEXT NOT NULL, evidence_json TEXT NOT NULL, created_utc TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS enforcement_evidence_account ON enforcement_evidence(uin,cursor);
 CREATE TABLE IF NOT EXISTS enforcement_evidence_meta (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), stream_id TEXT NOT NULL);
 INSERT OR IGNORE INTO enforcement_evidence_meta(singleton,stream_id) VALUES(1,lower(hex(randomblob(32))));`

type EnforcementEvidence struct {
	Cursor   int64           `json:"cursor"`
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	UIN      uint32          `json:"uin"`
	GameID   uint32          `json:"game_id"`
	Action   string          `json:"action"`
	Evidence json.RawMessage `json:"evidence"`
	At       string          `json:"at"`
}

func (store *PlayerStore) normalizeEnforcementEvidence(ctx context.Context) error {
	_, err := store.db.ExecContext(ctx, enforcementEvidenceSchema+minimumVictoryPendingSchema)
	return err
}

// Browser cursors belong to this persistent database stream, not a server boot
// or a replacement database that happens to use the same URL.
func (store *PlayerStore) EnforcementEvidenceStreamID(ctx context.Context) (string, error) {
	var stream string
	err := store.db.QueryRowContext(ctx, `SELECT stream_id FROM enforcement_evidence_meta WHERE singleton=1`).Scan(&stream)
	return stream, err
}

func enforcementEventID(scope string) string {
	hash := sha256.Sum256([]byte(scope))
	return hex.EncodeToString(hash[:])
}

func insertEnforcementEvidenceTx(ctx context.Context, tx *sql.Tx, event EnforcementEvidence) (bool, error) {
	if len(event.ID) != 64 || event.UIN == 0 || event.Action == "" || !json.Valid(event.Evidence) || len(event.Evidence) > 64*1024 ||
		(event.Kind != "integrity15" && event.Kind != "minimum_victory" && event.Kind != "memory_window_v1" && event.Kind != "memory_window_v2") {
		return false, fmt.Errorf("invalid precise enforcement evidence")
	}
	if _, err := hex.DecodeString(event.ID); err != nil {
		return false, fmt.Errorf("invalid enforcement id")
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO enforcement_evidence(event_id,kind,uin,game_id,action,evidence_json,created_utc)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(event_id) DO NOTHING`, event.ID, event.Kind, event.UIN, event.GameID, event.Action, string(event.Evidence), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

// EnforcementEvidenceAfter is a read-only bounded cursor feed. The GM HTTP
// handler must authenticate the configured administrator before calling it.
func (store *PlayerStore) EnforcementEvidenceAfter(ctx context.Context, cursor int64, limit int) ([]EnforcementEvidence, error) {
	if cursor < 0 || limit < 1 || limit > 100 {
		return nil, fmt.Errorf("invalid enforcement cursor/page")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT cursor,event_id,kind,uin,game_id,action,evidence_json,created_utc
 FROM enforcement_evidence WHERE cursor>? ORDER BY cursor LIMIT ?`, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []EnforcementEvidence{}
	for rows.Next() {
		var event EnforcementEvidence
		var raw string
		if err = rows.Scan(&event.Cursor, &event.ID, &event.Kind, &event.UIN, &event.GameID, &event.Action, &raw, &event.At); err != nil {
			return nil, err
		}
		event.Evidence = json.RawMessage(raw)
		result = append(result, event)
	}
	return result, rows.Err()
}

type MinimumVictoryPenaltyAudit struct {
	RunNonce           string                                 `json:"run_nonce"`
	GameID             uint32                                 `json:"game_id"`
	UIN                uint32                                 `json:"uin"`
	Won                bool                                   `json:"won"`
	Stages             []securityaudit.MinimumVictoryEvidence `json:"stages"`
	NormalFinalAward   uint32                                 `json:"normal_final_award"`
	Multiplier         uint32                                 `json:"multiplier"`
	RequestedDeduction uint64                                 `json:"requested_deduction"`
	AppliedDeduction   uint64                                 `json:"applied_deduction"`
	BalanceBefore      int64                                  `json:"balance_before"`
	BalanceAfter       int64                                  `json:"balance_after"`
	NormalCredit       uint32                                 `json:"normal_credit"`
	AwardMultiplier    float64                                `json:"award_multiplier"`
	WholeElapsedMS     uint32                                 `json:"whole_elapsed_ms"`
	Rule               string                                 `json:"rule"`
}

func writeMinimumVictoryEvidenceTx(ctx context.Context, tx *sql.Tx, nonce string, reward AdventureReward) error {
	if err := validateMinimumVictoryProofsTx(ctx, tx, nonce, reward); err != nil {
		return err
	}
	if len(reward.MinimumVictoryEvidence) == 0 || !reward.Final || !reward.Won {
		return nil
	}
	if err := securityaudit.ValidateMinimumVictoryEvidence(reward.GameID, reward.MinimumVictoryEvidence); err != nil {
		return err
	}
	if reward.ExperienceMultiplier != 10 || reward.CourageMultiplier != 0 || reward.AwardedExperience != 0 ||
		reward.RequestedDeduction != uint64(reward.NormalFinalExperience)*10 ||
		reward.BalanceBefore < game.MinAdventureExperience || reward.BalanceBefore > game.MaxAdventureExperience ||
		reward.BalanceAfter < game.MinAdventureExperience || reward.BalanceAfter > reward.BalanceBefore ||
		reward.DeductedExperience != uint64(reward.BalanceBefore-reward.BalanceAfter) || reward.DeductedExperience > reward.RequestedDeduction {
		return fmt.Errorf("minimum-victory audit disagrees with the committed balance")
	}
	wantAfter := game.MinAdventureExperience
	if reward.RequestedDeduction < uint64(reward.BalanceBefore-game.MinAdventureExperience) {
		wantAfter = reward.BalanceBefore - int64(reward.RequestedDeduction)
	}
	if reward.BalanceAfter != wantAfter {
		return fmt.Errorf("minimum-victory actual deduction does not use the existing debt floor")
	}
	audit := MinimumVictoryPenaltyAudit{RunNonce: nonce, GameID: reward.GameID, UIN: reward.UIN, Won: true,
		Stages: reward.MinimumVictoryEvidence, NormalFinalAward: reward.NormalFinalExperience, Multiplier: 10,
		RequestedDeduction: reward.RequestedDeduction, AppliedDeduction: reward.DeductedExperience,
		BalanceBefore: reward.BalanceBefore, BalanceAfter: reward.BalanceAfter,
		NormalCredit: 0, AwardMultiplier: reward.AwardMultiplier, WholeElapsedMS: reward.WholeElapsedMS,
		Rule: "replace ordinary +A with -10*A in the same transaction; signed debt saturates at the existing minimum"}
	raw, err := json.Marshal(audit)
	if err != nil {
		return err
	}
	created, err := insertEnforcementEvidenceTx(ctx, tx, EnforcementEvidence{
		ID:   enforcementEventID(fmt.Sprintf("minimum-victory/v1/%s/%d/%d", nonce, reward.GameID, reward.UIN)),
		Kind: "minimum_victory", UIN: reward.UIN, GameID: reward.GameID, Action: "deduct_normal_award_x10", Evidence: raw})
	if err != nil {
		return err
	}
	if !created {
		return fmt.Errorf("minimum-victory deduction lacks a newly committed matching receipt")
	}
	return settleMinimumVictoryProofsTx(ctx, tx, nonce, reward, enforcementEventID(fmt.Sprintf("minimum-victory/v1/%s/%d/%d", nonce, reward.GameID, reward.UIN)))
}
