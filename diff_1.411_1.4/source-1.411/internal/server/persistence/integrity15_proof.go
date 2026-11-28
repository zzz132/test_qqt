package persistence

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"qqtang/internal/game/clientintegrity15"
)

// Keep the original stored label and action domains. This helper validates
// existing receipts; it neither attributes a specific cheat nor applies one.
const integrity15AuditFunction = "指定点完整性变动；具体功能按已核实指令上下文解释"

func canonicalIntegrity15ObservationAudit(request Integrity15ObservationRequest, points []clientintegrity15.Evidence) Integrity15ObservationAudit {
	return Integrity15ObservationAudit{UIN: request.UIN, RoomID: request.RoomID, GameID: request.GameID, StageID: request.StageID,
		BindingSHA256: request.BindingSHA256, ScopeSHA256: request.ScopeSHA256, ManifestSHA256: request.ManifestSHA256,
		Modules: request.Modules, Points: points, Function: integrity15AuditFunction, Action: "record_only", ExperienceDebit: 0}
}

func canonicalIntegrity15BanAudit(request Integrity15BanRequest, points []clientintegrity15.Evidence) Integrity15BanAudit {
	return Integrity15BanAudit{UIN: request.UIN, RoomID: request.RoomID, GameID: request.GameID, StageID: request.StageID,
		BindingSHA256: request.BindingSHA256, ManifestSHA256: request.ManifestSHA256, Modules: request.Modules, Points: points,
		Function: integrity15AuditFunction, Action: "ban_matching_account", ExperienceDebit: 0}
}

// Reconstruct the original complete observation independently of a retry's
// background reads. Point8 and an unrelated unreadable point can legitimately
// differ on retry; all stored fifteen point semantics must still be canonical.
func canonicalStoredIntegrity15Points(manifest string, modules []clientintegrity15.ModuleIdentity, points []clientintegrity15.Evidence) ([]clientintegrity15.Evidence, []clientintegrity15.Evidence, error) {
	if !clientintegrity15.KnownModules(manifest, modules) || len(points) != clientintegrity15.PointCount {
		return nil, nil, fmt.Errorf("stored integrity15 manifest/modules/point count is invalid")
	}
	readings := make([]clientintegrity15.Observation, 0, len(points))
	for _, point := range points {
		value := byte(0)
		if point.Actual != "" {
			raw, err := hex.DecodeString(point.Actual)
			if err != nil || len(raw) != 1 || hex.EncodeToString(raw) != point.Actual {
				return nil, nil, fmt.Errorf("stored integrity15 actual byte is not canonical")
			}
			value = raw[0]
		}
		readings = append(readings, clientintegrity15.Observation{PointID: point.PointID, Actual: value, Readable: point.Actual != ""})
	}
	recomputed, err := clientintegrity15.Evaluate(true, manifest, modules, readings)
	if err != nil { return nil, nil, err }
	var modified []clientintegrity15.Evidence
	for i, point := range recomputed {
		if point != points[i] { return nil, nil, fmt.Errorf("stored integrity15 point is not baseline-consistent") }
		if point.Verdict == clientintegrity15.ConfirmedByteChange { modified = append(modified, point) }
	}
	return recomputed, modified, nil
}

func sameIntegrity15Changes(stored, requested []clientintegrity15.Evidence) bool {
	if len(stored) != len(requested) { return false }
	for i, point := range stored { if point != requested[i] { return false } }
	return true
}

// Reuse A01's strict object decoder and field/type comparison. Unlike a bare
// struct Unmarshal this rejects duplicate/escaped-alias keys, missing fields,
// unknown fields, null aliases and malformed nested module/point objects.
func validateIntegrity15ProofShape(raw, canonical []byte) error {
	fields, err := matchingMemoryWindowProofFields(raw, canonical)
	if err != nil { return err }
	want, err := memoryWindowProofObject(canonical)
	if err != nil { return err }
	for _, key := range []string{"modules", "points"} {
		var actual, expected []json.RawMessage
		if err = json.Unmarshal(fields[key], &actual); err != nil { return err }
		if err = json.Unmarshal(want[key], &expected); err != nil { return err }
		if len(actual) != len(expected) { return fmt.Errorf("stored integrity15 %s count differs", key) }
		for i := range expected {
			if _, err = matchingMemoryWindowProofFields(actual[i], expected[i]); err != nil { return err }
		}
	}
	return nil
}

func validateStoredIntegrity15Ban(raw string, request Integrity15BanRequest, modified []clientintegrity15.Evidence) error {
	var stored Integrity15BanAudit
	if err := json.Unmarshal([]byte(raw), &stored); err != nil { return fmt.Errorf("stored integrity15 direct proof cannot be decoded: %w", err) }
	points, confirmed, err := canonicalStoredIntegrity15Points(stored.ManifestSHA256, stored.Modules, stored.Points)
	if err != nil { return err }
	if !sameIntegrity15Changes(confirmed, modified) { return fmt.Errorf("stored integrity15 direct changes differ") }
	// The original direct ID contains BindingSHA256, so it must match exactly.
	// Known module declaration order and non-identity background observations
	// may differ on retry; keep the first complete canonical evidence.
	request.Modules = stored.Modules
	expected := canonicalIntegrity15BanAudit(request, points)
	want, err := json.Marshal(expected)
	if err != nil { return err }
	if err = validateIntegrity15ProofShape([]byte(raw), want); err != nil { return err }
	got, err := json.Marshal(stored)
	if err != nil { return err }
	if !bytes.Equal(got, want) { return fmt.Errorf("stored integrity15 direct proof differs from canonical identity/action") }
	return nil
}

// An old direct receipt requires both its original durable action tombstone
// and its matching evidence. GM clear changes current ban/account state, not
// these facts, so no current profile/ban-state comparison belongs here.
func validateIntegrity15BanReceiptTx(ctx context.Context, tx *sql.Tx, id string, request Integrity15BanRequest, modified []clientintegrity15.Evidence) error {
	var actionKey string
	if err := tx.QueryRowContext(ctx, `SELECT action_key FROM adventure_guard_actions WHERE action_key=?`, "integrity15/"+id).Scan(&actionKey); err != nil {
		return fmt.Errorf("stored integrity15 direct action is unavailable: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT uin FROM adventure_guard_targets WHERE action_key=? ORDER BY uin`, actionKey)
	if err != nil { return err }
	var targets []uint32
	for rows.Next() {
		var uin uint32
		if err = rows.Scan(&uin); err != nil { rows.Close(); return err }
		targets = append(targets, uin)
	}
	if err = rows.Err(); err != nil { rows.Close(); return err }
	if err = rows.Close(); err != nil { return err }
	if len(targets) != 1 || targets[0] != request.UIN { return fmt.Errorf("stored integrity15 direct action target differs") }
	var kind, action, proof string
	var uin, gameID uint32
	if err = tx.QueryRowContext(ctx, `SELECT kind,uin,game_id,action,evidence_json FROM enforcement_evidence WHERE event_id=?`, id).
		Scan(&kind, &uin, &gameID, &action, &proof); err != nil { return err }
	if kind != "integrity15" || uin != request.UIN || gameID != request.GameID || action != "ban_matching_account" {
		return fmt.Errorf("stored integrity15 direct indexed identity/action differs")
	}
	return validateStoredIntegrity15Ban(proof, request, modified)
}
