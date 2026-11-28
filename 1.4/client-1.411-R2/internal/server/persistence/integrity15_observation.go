package persistence

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"qqtang/internal/game/clientintegrity15"
)

// This API has no account or moderation mutation. The ingress independently
// binds this request to the current authenticated owning socket and scope.
type Integrity15ObservationRequest struct {
	UIN             uint32
	RoomID          uint16
	GameID, StageID uint32
	BindingSHA256   string
	ScopeSHA256     string // Server-owned login/connection/room/game/stage; no producer.
	ManifestSHA256  string
	Modules         []clientintegrity15.ModuleIdentity
	Readings        []clientintegrity15.Observation
	BoundOnline     bool
	// Trusted ingress only: an exact ACK retry must read an existing receipt.
	// A missing row is an error; never recreate evidence from a socket cache.
	RequireExisting bool
	// Optional owning-session authority check immediately before Commit.
	// The ingress also checks after Commit; this does not promise future atomicity.
	BeforeCommit func() error
}

type Integrity15ObservationReceipt struct {
	EventID   string `json:"event_id,omitempty"`
	Created   bool   `json:"created"`
	Confirmed int    `json:"confirmed_points"`
}

type Integrity15ObservationAudit struct {
	UIN             uint32                            `json:"uin"`
	RoomID          uint16                            `json:"room_id"`
	GameID          uint32                            `json:"game_id"`
	StageID         uint32                            `json:"stage_id"`
	BindingSHA256   string                            `json:"binding_sha256"` // First committed producer only.
	ScopeSHA256     string                            `json:"scope_sha256"`
	ManifestSHA256  string                            `json:"manifest_sha256"`
	Modules         []clientintegrity15.ModuleIdentity `json:"modules"`
	Points          []clientintegrity15.Evidence       `json:"points"`
	Function        string                            `json:"function"`
	Action          string                            `json:"action"`
	ExperienceDebit uint64                            `json:"experience_debit"`
}

func (store *PlayerStore) RecordIntegrity15Observation(ctx context.Context, request Integrity15ObservationRequest) (Integrity15ObservationReceipt, error) {
	if request.UIN == 0 || (request.GameID == 0) != (request.StageID == 0) ||
		request.GameID != 0 && request.RoomID == 0 || !integrity15ObservationDigest(request.BindingSHA256) || !integrity15ObservationDigest(request.ScopeSHA256) {
		return Integrity15ObservationReceipt{}, fmt.Errorf("integrity15 observation lacks an authenticated live binding")
	}
	points, err := clientintegrity15.Evaluate(request.BoundOnline, request.ManifestSHA256, request.Modules, request.Readings)
	if err != nil {
		return Integrity15ObservationReceipt{}, err
	}
	var modified []clientintegrity15.Evidence
	for _, point := range points {
		if point.Verdict == clientintegrity15.ConfirmedByteChange {
			modified = append(modified, point)
		}
	}
	if len(modified) == 0 {
		// Unknown builds, read failures, point8 and offline data are not changes.
		// The separate window-v1 health channel must not label them cheating.
		return Integrity15ObservationReceipt{}, nil
	}
	identity, err := json.Marshal(struct {
		Scope, Manifest  string
		UIN, Game, Stage uint32
		Room             uint16
		Changes          []clientintegrity15.Evidence
	}{request.ScopeSHA256, request.ManifestSHA256, request.UIN, request.GameID, request.StageID, request.RoomID, modified})
	if err != nil {
		return Integrity15ObservationReceipt{}, err
	}
	// Independent from the legacy integrity15/v1 ban and its GM-clear tombstone.
	// Sequence/retry and unchanged/unverified background bytes are not identity.
	id := enforcementEventID("integrity15-monitor/v2/" + string(identity))
	audit := canonicalIntegrity15ObservationAudit(request, points)
	raw, err := json.Marshal(audit)
	if err != nil {
		return Integrity15ObservationReceipt{}, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Integrity15ObservationReceipt{}, err
	}
	defer tx.Rollback()
	created := false
	if !request.RequireExisting {
		created, err = insertEnforcementEvidenceTx(ctx, tx, EnforcementEvidence{
			ID: id, Kind: "integrity15", UIN: request.UIN, GameID: request.GameID, Action: "record_only", Evidence: raw})
		if err != nil {
			return Integrity15ObservationReceipt{}, fmt.Errorf("persist integrity15 observation: %w", err)
		}
	}
	if !created {
		// A conflicting/corrupt action is not a durable monitor receipt.
		var kind, action, storedProof string
		var uin, gameID uint32
		if err = tx.QueryRowContext(ctx, `SELECT kind,uin,game_id,action,evidence_json FROM enforcement_evidence WHERE event_id=?`, id).
			Scan(&kind, &uin, &gameID, &action, &storedProof); err != nil {
			return Integrity15ObservationReceipt{}, err
		}
		if kind != "integrity15" || uin != request.UIN || gameID != request.GameID || action != "record_only" {
			return Integrity15ObservationReceipt{}, fmt.Errorf("integrity15 observation identity conflicts with stored action")
		}
		if err = validateStoredIntegrity15Observation(storedProof, request, modified); err != nil {
			return Integrity15ObservationReceipt{}, err
		}
	}
	if request.BeforeCommit != nil {
		if err = request.BeforeCommit(); err != nil { return Integrity15ObservationReceipt{}, err }
	}
	if err = tx.Commit(); err != nil {
		return Integrity15ObservationReceipt{}, err
	}
	return Integrity15ObservationReceipt{EventID: id, Created: created, Confirmed: len(modified)}, nil
}

func integrity15ObservationDigest(value string) bool {
 raw, err := hex.DecodeString(value)
 return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == value
}

// A duplicate must refer to the same durable action, accepted scope and exact
// confirmed changes. Background point8/unreadable observations may differ on
// a later retry; the first full evidence and its first binding remain intact.
func validateStoredIntegrity15Observation(raw string, request Integrity15ObservationRequest, modified []clientintegrity15.Evidence) error {
	var stored Integrity15ObservationAudit
	if err := json.Unmarshal([]byte(raw), &stored); err != nil { return fmt.Errorf("stored integrity15 monitor proof cannot be decoded: %w", err) }
	if !integrity15ObservationDigest(stored.BindingSHA256) { return fmt.Errorf("stored integrity15 monitor binding is not canonical") }
	points, confirmed, err := canonicalStoredIntegrity15Points(stored.ManifestSHA256, stored.Modules, stored.Points)
	if err != nil { return err }
	if !sameIntegrity15Changes(confirmed, modified) { return fmt.Errorf("stored integrity15 monitor changes differ") }
	// Scope and confirmed changes identify the event. A valid earlier binding
	// and valid earlier background observations belong to the first receipt.
	request.BindingSHA256, request.Modules = stored.BindingSHA256, stored.Modules
	expected := canonicalIntegrity15ObservationAudit(request, points)
	want, err := json.Marshal(expected)
	if err != nil { return err }
	if err = validateIntegrity15ProofShape([]byte(raw), want); err != nil { return err }
	got, err := json.Marshal(stored)
	if err != nil { return err }
	if !bytes.Equal(got, want) { return fmt.Errorf("stored integrity15 monitor proof differs from canonical scope/action") }
	return nil
}
