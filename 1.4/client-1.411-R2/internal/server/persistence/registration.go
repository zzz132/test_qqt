package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/protocol/game"
)

var (
	ErrRegistrationLimit      = errors.New("registration IP limit reached")
	ErrRegistrationPending    = errors.New("registration already pending")
	ErrRegistrationNotPending = errors.New("registration is not pending")
)

type RegistrationRequest struct {
	UIN        uint32 `json:"uin"`
	IP         string `json:"ip"`
	Nickname   string `json:"nickname"`
	Gender     byte   `json:"gender"`
	CreatedUTC string `json:"created_utc"`
}

// SubmitRegistration claims an IP slot and either creates the account or stores
// its verifier for review in the same transaction.
func (store *PlayerStore) SubmitRegistration(ctx context.Context, uin uint32, ip string, profile game.PlayerProfile, verifier accountauth.Verifier, limit int, approval bool) error {
	return store.submitRegistration(ctx, uin, ip, profile, verifier, limit, approval, nil)
}

// SubmitRegistrationWithReward snapshots the configured template for this new
// request. Pending approvals retain it even if the GM later edits the template.
func (store *PlayerStore) SubmitRegistrationWithReward(ctx context.Context, uin uint32, ip string, profile game.PlayerProfile, verifier accountauth.Verifier, limit int, approval bool, reward RegistrationRewardTemplate) error {
	snapshot := reward.Clone()
	if err := snapshot.Validate(); err != nil {
		return err
	}
	return store.submitRegistration(ctx, uin, ip, profile, verifier, limit, approval, &snapshot)
}

func (store *PlayerStore) submitRegistration(ctx context.Context, uin uint32, ip string, profile game.PlayerProfile, verifier accountauth.Verifier, limit int, approval bool, reward *RegistrationRewardTemplate) error {
	if err := store.validatePublicName(profile.Nickname); err != nil {
		return err
	}
	if ip == "" || limit < 1 || uin == 0 {
		return fmt.Errorf("invalid registration IP, limit, or UIN")
	}
	if err := validateNewAccount(uin, profile, verifier); err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var existing int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM local_players WHERE uin = ?`, uin).Scan(&existing); err != nil {
		return err
	}
	if existing != 0 {
		return ErrAccountExists
	}
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM registration_requests WHERE uin = ?`, uin).Scan(&status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if status == "pending" {
		return ErrRegistrationPending
	}
	var used int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM registration_requests r
		WHERE r.ip = ? AND (r.status = 'pending' OR (r.status = 'approved' AND EXISTS
		(SELECT 1 FROM local_players p WHERE p.uin = r.uin)))`, ip).Scan(&used); err != nil {
		return err
	}
	if used >= limit {
		return ErrRegistrationLimit
	}
	snapshot := registrationProfileSnapshot{PlayerProfile: profile, RegistrationReward: reward}
	// An approved registration belonging to a deleted account is not a newly
	// registered identity, even if it predates the new-reward claim ledger.
	if status == "approved" {
		disabled := RegistrationRewardTemplate{}
		// Preserve historical approval before pending/rejected review states
		// replace it. The retained ledger survives rejection and resubmission,
		// including old requests which predate reward-template metadata.
		if err := applyRegistrationRewardTx(ctx, tx, uin, disabled); err != nil {
			return err
		}
		if reward != nil {
			snapshot.RegistrationReward = &disabled
		}
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	newStatus := "approved"
	if approval {
		newStatus = "pending"
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO registration_requests(uin,ip,profile_json,iterations,salt,stored_key,status,created_utc,reviewed_utc)
		VALUES(?,?,?,?,?,?,?,?,NULL) ON CONFLICT(uin) DO UPDATE SET ip=excluded.ip,profile_json=excluded.profile_json,
		iterations=excluded.iterations,salt=excluded.salt,stored_key=excluded.stored_key,status=excluded.status,created_utc=excluded.created_utc,reviewed_utc=NULL`,
		uin, ip, string(encoded), verifier.Iterations, verifier.Salt, verifier.StoredKey, newStatus, now)
	if err != nil {
		return err
	}
	if !approval {
		if err := createAccountTx(ctx, tx, uin, profile, verifier); err != nil {
			return err
		}
		if snapshot.RegistrationReward != nil {
			if err := applyRegistrationRewardTx(ctx, tx, uin, *snapshot.RegistrationReward); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (store *PlayerStore) PendingRegistrations(ctx context.Context) ([]RegistrationRequest, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT uin,ip,profile_json,created_utc FROM registration_requests WHERE status='pending' ORDER BY created_utc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	requests := make([]RegistrationRequest, 0)
	for rows.Next() {
		var request RegistrationRequest
		var encoded string
		if err := rows.Scan(&request.UIN, &request.IP, &encoded, &request.CreatedUTC); err != nil {
			return nil, err
		}
		var profile game.PlayerProfile
		if err := json.Unmarshal([]byte(encoded), &profile); err != nil {
			return nil, err
		}
		request.Nickname, request.Gender = profile.Nickname, profile.Gender
		requests = append(requests, request)
	}
	return requests, rows.Err()
}

func (store *PlayerStore) ReviewRegistration(ctx context.Context, uin uint32, approve bool) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var encoded string
	var verifier accountauth.Verifier
	err = tx.QueryRowContext(ctx, `SELECT profile_json,iterations,salt,stored_key FROM registration_requests WHERE uin=? AND status='pending'`, uin).
		Scan(&encoded, &verifier.Iterations, &verifier.Salt, &verifier.StoredKey)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrRegistrationNotPending
	}
	if err != nil {
		return err
	}
	if approve {
		var snapshot registrationProfileSnapshot
		if err := json.Unmarshal([]byte(encoded), &snapshot); err != nil {
			return err
		}
		if err := createAccountTx(ctx, tx, uin, snapshot.PlayerProfile, verifier); err != nil {
			return err
		}
		if snapshot.RegistrationReward != nil {
			if err := applyRegistrationRewardTx(ctx, tx, uin, *snapshot.RegistrationReward); err != nil {
				return err
			}
		}
	}
	status := "rejected"
	if approve {
		status = "approved"
	}
	if _, err := tx.ExecContext(ctx, `UPDATE registration_requests SET status=?,reviewed_utc=?,profile_json='{}',salt=X'',stored_key=X'' WHERE uin=?`, status, time.Now().UTC().Format(time.RFC3339Nano), uin); err != nil {
		return err
	}
	return tx.Commit()
}

// RegistrationStatus returns the review status stored for the UIN
// ("", "pending", "approved", or "rejected"). An empty string means no
// registration request exists for the UIN.
func (store *PlayerStore) RegistrationStatus(ctx context.Context, uin uint32) (string, error) {
	var status string
	err := store.db.QueryRowContext(ctx, `SELECT status FROM registration_requests WHERE uin = ?`, uin).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return status, nil
}
