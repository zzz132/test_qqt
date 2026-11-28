package persistence

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"qqtang/internal/protocol/game"
)

// RoomSettlementRecipient is the durable identity of one frozen reward
// recipient: the account and the exact per-stage event of the room batch.
type RoomSettlementRecipient struct {
	UIN   uint32
	Stage uint32
}

// RoomSettlementClaim is the server-owned identity of one room-wide reward
// transaction. It is carried only by the prepared room settlements (never a
// departure, activity or client field) and is written inside the same SQL
// transaction as the profiles, rewards and per-stage events. A later recovery
// can therefore prove this exact batch committed instead of guessing from a
// per-stage receipt or from the absence of an in-process mark.
type RoomSettlementClaim struct {
	GameID        uint32
	Owner         string
	CompletionKey string
	Recipients    []RoomSettlementRecipient
}

// Validate checks the identity and normalizes the recipient plan.
func (claim *RoomSettlementClaim) Validate() error {
	if claim == nil {
		return fmt.Errorf("room settlement claim is nil")
	}
	if claim.GameID == 0 {
		return fmt.Errorf("room settlement claim requires a game ID")
	}
	if strings.TrimSpace(claim.Owner) == "" {
		return fmt.Errorf("room settlement claim requires the original owner token")
	}
	if len(claim.Recipients) == 0 {
		return fmt.Errorf("room settlement claim requires the frozen recipients")
	}
	seen := make(map[RoomSettlementRecipient]bool, len(claim.Recipients))
	for _, recipient := range claim.Recipients {
		if recipient.UIN == 0 || recipient.Stage == 0 {
			return fmt.Errorf("room settlement claim recipient lacks account or stage")
		}
		if seen[recipient] {
			return fmt.Errorf("room settlement claim repeats recipient %d/%d", recipient.UIN, recipient.Stage)
		}
		seen[recipient] = true
	}
	return nil
}

// RoomSettlementPlanDigest is the canonical digest of the frozen recipient
// plan. Sorting makes it independent of map iteration order.
func RoomSettlementPlanDigest(recipients []RoomSettlementRecipient) string {
	normalized := append([]RoomSettlementRecipient(nil), recipients...)
	sort.Slice(normalized, func(i, j int) bool {
		if normalized[i].UIN != normalized[j].UIN {
			return normalized[i].UIN < normalized[j].UIN
		}
		return normalized[i].Stage < normalized[j].Stage
	})
	var builder strings.Builder
	for index, recipient := range normalized {
		if index != 0 {
			builder.WriteByte(',')
		}
		fmt.Fprintf(&builder, "%d:%d", recipient.UIN, recipient.Stage)
	}
	sum := sha256.Sum256([]byte(builder.String()))
	return hex.EncodeToString(sum[:])
}

// RoomSettlementBatch is the durable credential of one committed room batch.
type RoomSettlementBatch struct {
	Owner         string
	PlanDigest    string
	CompletionKey string
	Recipients    int
}

// RoomSettlementBatch reads the durable room-wide credential of one game. A
// missing row is a definite "this process's batch did not commit", not an
// error; a read error is unknown and must not be treated as a denial.
func (store *PlayerStore) RoomSettlementBatch(ctx context.Context, nonce string, gameID uint32) (RoomSettlementBatch, bool, error) {
	if len(nonce) != 32 || gameID == 0 {
		return RoomSettlementBatch{}, false, fmt.Errorf("room settlement batch requires process and game identity")
	}
	var batch RoomSettlementBatch
	err := store.db.QueryRowContext(ctx, `SELECT owner,plan_digest,completion_key,recipients FROM room_settlement_batches WHERE run_nonce=? AND game_id=?`, nonce, gameID).
		Scan(&batch.Owner, &batch.PlanDigest, &batch.CompletionKey, &batch.Recipients)
	if errors.Is(err, sql.ErrNoRows) {
		return RoomSettlementBatch{}, false, nil
	}
	if err != nil {
		return RoomSettlementBatch{}, false, err
	}
	return batch, true, nil
}

// writeRoomSettlementClaimTx writes the room-wide credential in the SAME
// transaction as the reward/profile batch. The claim must describe exactly the
// profiles and stage events being committed; otherwise the whole transaction
// rolls back. A conflicting existing row for the same game is a hard error, so
// one game can never acquire two different owner/plan credentials.
func writeRoomSettlementClaimTx(ctx context.Context, tx *sql.Tx, nonce string, claim *RoomSettlementClaim, profiles map[uint32]game.PlayerProfile, stages map[uint32]uint32) error {
	if claim == nil {
		return nil
	}
	if len(nonce) != 32 {
		return fmt.Errorf("room settlement claim requires the process nonce")
	}
	if err := claim.Validate(); err != nil {
		return err
	}
	if len(profiles) != len(claim.Recipients) {
		return fmt.Errorf("room settlement claim has %d recipients for %d profiles", len(claim.Recipients), len(profiles))
	}
	for _, recipient := range claim.Recipients {
		if _, ok := profiles[recipient.UIN]; !ok || stages[recipient.UIN] != recipient.Stage {
			return fmt.Errorf("room settlement claim recipient %d/%d is not part of the committed batch", recipient.UIN, recipient.Stage)
		}
	}
	digest := RoomSettlementPlanDigest(claim.Recipients)
	var owner, existingDigest, existingKey string
	var existingRecipients int
	err := tx.QueryRowContext(ctx, `SELECT owner,plan_digest,completion_key,recipients FROM room_settlement_batches WHERE run_nonce=? AND game_id=?`, nonce, claim.GameID).
		Scan(&owner, &existingDigest, &existingKey, &existingRecipients)
	switch {
	case err == nil:
		if owner != claim.Owner || existingDigest != digest || existingKey != claim.CompletionKey || existingRecipients != len(claim.Recipients) {
			return fmt.Errorf("game %d already has a different room settlement credential", claim.GameID)
		}
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO room_settlement_batches(run_nonce,game_id,owner,plan_digest,completion_key,recipients,created_unix) VALUES(?,?,?,?,?,?,strftime('%s','now'))`,
		nonce, claim.GameID, claim.Owner, digest, claim.CompletionKey, len(claim.Recipients))
	return err
}

// roomSettlementClaimFromGrowth finds the single room-wide claim carried by
// the prepared growth entries. Every present claim must describe the same
// batch; inconsistent claims abort the transaction.
func roomSettlementClaimFromGrowth(growth map[uint32]PetGrowth) (*RoomSettlementClaim, error) {
	var claim *RoomSettlementClaim
	var digest string
	for _, entry := range growth {
		if entry.RoomClaim == nil {
			continue
		}
		current := entry.RoomClaim
		currentDigest := RoomSettlementPlanDigest(current.Recipients)
		if claim == nil {
			claim, digest = current, currentDigest
			continue
		}
		if claim.GameID != current.GameID || claim.Owner != current.Owner || claim.CompletionKey != current.CompletionKey || digest != currentDigest {
			return nil, fmt.Errorf("room settlement growth entries carry different claims")
		}
	}
	return claim, nil
}
