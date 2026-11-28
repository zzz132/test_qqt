package persistence

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"qqtang/internal/game/memorywindowv2"
)

// This request is built by the authenticated owning-session ingress, never
// decoded directly from client JSON. QualificationSHA256 names the detached
// catalog approved by the server; declaring it is not remote attestation.
type MemoryWindowV2ObservationRequest struct {
	UIN uint32
	RoomID uint16
	GameID, StageID uint32
	ScopeSHA256, BindingSHA256 string
	ManifestSHA256, ProfileSHA256, QualificationSHA256 string
	Sample memorywindowv2.Sample
	BoundOnline bool
	HealthOrdinal uint64
	// Server-owned: an already accepted duplicate or known login health receipt
	// must verify its original durable row. Never decoded from client input.
	RequireExisting bool
	// Recheck current grant/owner/scope immediately before Commit. This does
	// not make a future revoke atomic with Commit; the ingress must recheck
	// again after Commit and before any ACK. No global auth lock spans DB work.
	BeforeCommit func() error
}

type MemoryWindowV2ObservationAudit struct {
	SchemaVersion uint16 `json:"schema_version"`
	UIN uint32 `json:"uin"`
	RoomID uint16 `json:"room_id"`
	GameID uint32 `json:"game_id"`
	StageID uint32 `json:"stage_id"`
	ScopeSHA256 string `json:"scope_sha256"`
	FirstBindingSHA256 string `json:"first_binding_sha256"`
	ManifestSHA256 string `json:"manifest_sha256"`
	ProfileSHA256 string `json:"profile_sha256"`
	QualificationSHA256 string `json:"qualification_sha256"`
	Status string `json:"status"`
	ReadMask uint32 `json:"stable_read_mask"`
	ValuesHex string `json:"values_hex"`
	HealthOrdinal uint64 `json:"health_ordinal,omitempty"`
	Windows []memorywindowv2.WindowEvidence `json:"windows"`
	Function string `json:"function"`
	Action string `json:"action"`
	ActualAction string `json:"actual_action"`
	ExperienceDebit uint64 `json:"experience_debit"`
	SourceClaim string `json:"source_claim"`
}

// Independent v2 record-only namespace. This method cannot mutate an account,
// issue a sanction, enable legacy direct policy or write an experience action.
func (store *PlayerStore) RecordMemoryWindowV2Observation(ctx context.Context, request MemoryWindowV2ObservationRequest) (MemoryWindowObservationReceipt, error) {
	empty := MemoryWindowObservationReceipt{}
	audit, status, err := canonicalMemoryWindowV2ObservationAudit(request)
	if err != nil { return empty, err }
	if status == "no_change" { return MemoryWindowObservationReceipt{Status: status}, nil }

	// Binding/producer/sequence are deliberately absent from retry identity.
	// Qualification, room and all observation semantics belong to the identity.
	identity, err := json.Marshal(struct {
		Version uint16
		Scope, Manifest, Profile, Qualification string
		UIN uint32
		Room uint16
		Game, Stage uint32
		Status, Values string
		Mask uint32
		HealthOrdinal uint64
	}{2, request.ScopeSHA256, request.ManifestSHA256, request.ProfileSHA256, request.QualificationSHA256,
		request.UIN, request.RoomID, request.GameID, request.StageID, request.Sample.Status,
		audit.ValuesHex, request.Sample.Mask, request.HealthOrdinal})
	if err != nil { return empty, err }
	id := enforcementEventID("memorywindow-observation/v2/" + string(identity))
	raw, err := json.Marshal(audit)
	if err != nil { return empty, err }
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil { return empty, err }
	defer tx.Rollback()
	created := false
	if !request.RequireExisting {
		created, err = insertEnforcementEvidenceTx(ctx, tx, EnforcementEvidence{
			ID: id, Kind: "memory_window_v2", UIN: request.UIN, GameID: request.GameID, Action: audit.Action, Evidence: raw,
		})
		if err != nil { return empty, fmt.Errorf("persist window-v2 observation: %w", err) }
	}
	if !created {
		var kind, action, proof string
		var uin, gameID uint32
		if err = tx.QueryRowContext(ctx, `SELECT kind,uin,game_id,action,evidence_json FROM enforcement_evidence WHERE event_id=?`, id).
			Scan(&kind, &uin, &gameID, &action, &proof); err != nil { return empty, err }
		if kind != "memory_window_v2" || uin != request.UIN || gameID != request.GameID || action != audit.Action {
			return empty, fmt.Errorf("stored window-v2 receipt conflicts with indexed identity/action")
		}
		if err = validateStoredMemoryWindowV2Observation(proof, audit); err != nil { return empty, err }
	}
	if request.BeforeCommit != nil {
		if err = request.BeforeCommit(); err != nil { return empty, err }
	}
	if err = tx.Commit(); err != nil { return empty, err }
	return MemoryWindowObservationReceipt{EventID: id, Status: status, Created: created}, nil
}

func canonicalMemoryWindowV2ObservationAudit(request MemoryWindowV2ObservationRequest) (MemoryWindowV2ObservationAudit, string, error) {
	empty := MemoryWindowV2ObservationAudit{}
	if !request.BoundOnline || request.UIN == 0 || (request.GameID == 0) != (request.StageID == 0) ||
		(request.GameID != 0 && request.RoomID == 0) || !memorywindowv2.KnownDeclaration(request.ManifestSHA256, request.ProfileSHA256) {
		return empty, "", fmt.Errorf("window-v2 observation lacks supported online scope")
	}
	for _, digest := range []string{request.ScopeSHA256, request.BindingSHA256} {
		if !memorywindowv2.CanonicalHex(digest, 32) { return empty, "", fmt.Errorf("window-v2 observation digest is not canonical") }
	}
	// Share the same catalog/status contract as native transport and probe:
	// unknown module/profile => zero catalog; OK/unreadable => nonzero catalog.
	if err := request.Sample.ValidateQualification(request.QualificationSHA256); err != nil { return empty, "", err }
	status, action, label := "monitor_health", "health_only", "监测不可用；未判定作弊"
	if request.Sample.Status == memorywindowv2.StatusOK {
		if request.HealthOrdinal != 0 { return empty, "", fmt.Errorf("window-v2 healthy snapshot cannot carry health ordinal") }
		if !request.Sample.Changed() { return empty, "no_change", nil }
		status, action, label = "monitor_recorded", "record_only", "代码完整性异常；功能待核"
	} else if request.HealthOrdinal == 0 {
		return empty, "", fmt.Errorf("window-v2 health observation lacks server ordinal")
	}
	return MemoryWindowV2ObservationAudit{
		SchemaVersion: 2, UIN: request.UIN, RoomID: request.RoomID, GameID: request.GameID, StageID: request.StageID,
		ScopeSHA256: request.ScopeSHA256, FirstBindingSHA256: request.BindingSHA256,
		ManifestSHA256: request.ManifestSHA256, ProfileSHA256: request.ProfileSHA256, QualificationSHA256: request.QualificationSHA256,
		Status: request.Sample.Status, ReadMask: request.Sample.Mask, ValuesHex: hex.EncodeToString(request.Sample.Values[:]),
		HealthOrdinal: request.HealthOrdinal, Windows: request.Sample.Evidence(),
		Function: label, Action: action, ActualAction: "none", ExperienceDebit: 0,
		SourceClaim: "authenticated owning-session client observation; qualification is an approved catalog declaration, not remote attestation; runtime module and legal-patch lifetimes require independent validation",
	}, status, nil
}

func validateStoredMemoryWindowV2Observation(raw string, expected MemoryWindowV2ObservationAudit) error {
	var previous MemoryWindowV2ObservationAudit
	if err := json.Unmarshal([]byte(raw), &previous); err != nil { return fmt.Errorf("stored window-v2 proof cannot be decoded: %w", err) }
	if !memorywindowv2.CanonicalHex(previous.FirstBindingSHA256, 32) { return fmt.Errorf("stored window-v2 first binding is not canonical") }
	// Only the first committed binding may differ. Version, qualification,
	// every identity field and all seventeen ordered windows must match.
	expected.FirstBindingSHA256 = previous.FirstBindingSHA256
	want, err := json.Marshal(expected)
	if err != nil { return err }
	// Reuse the A01 strict object/window-shape validator: no duplicate keys,
	// omitted/extra fields, null scalar aliases or trailing objects.
	if err = validateMemoryWindowProofShape([]byte(raw), want); err != nil { return err }
	got, err := json.Marshal(previous)
	if err != nil { return err }
	if !bytes.Equal(got, want) { return fmt.Errorf("stored window-v2 proof differs from canonical sample/manifest/catalog semantics") }
	return nil
}
