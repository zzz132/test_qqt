package persistence

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"qqtang/internal/game/clientintegrity15"
)

type Integrity15BanRequest struct {
	UIN             uint32
	RoomID          uint16
	GameID, StageID uint32
	BindingSHA256   string
	ManifestSHA256  string
	Modules         []clientintegrity15.ModuleIdentity
	Readings        []clientintegrity15.Observation
	BoundOnline     bool
	// Trusted exact retransmission: validate existing tombstone/proof only.
	// This mode never invokes the ban helper or creates a missing receipt.
	RequireExisting bool
}

type Integrity15BanReceipt struct {
	EventID   string `json:"event_id,omitempty"`
	Applied   bool   `json:"applied"`
	Confirmed int    `json:"confirmed_points"`
}

type Integrity15BanAudit struct {
	UIN             uint32                             `json:"uin"`
	RoomID          uint16                             `json:"room_id"`
	GameID          uint32                             `json:"game_id"`
	StageID         uint32                             `json:"stage_id"`
	BindingSHA256   string                             `json:"binding_sha256"`
	ManifestSHA256  string                             `json:"manifest_sha256"`
	Modules         []clientintegrity15.ModuleIdentity `json:"modules"`
	Points          []clientintegrity15.Evidence       `json:"points"`
	Function        string                             `json:"function"`
	Action          string                             `json:"action"`
	ExperienceDebit uint64                             `json:"experience_debit"`
}

func (store *PlayerStore) ApplyIntegrity15Ban(ctx context.Context, request Integrity15BanRequest) (Integrity15BanReceipt, error) {
	if request.UIN == 0 || (request.GameID == 0) != (request.StageID == 0) ||
		request.GameID != 0 && request.RoomID == 0 || len(request.BindingSHA256) != 64 {
		return Integrity15BanReceipt{}, fmt.Errorf("integrity15 lacks an authenticated live round binding")
	}
	if _, err := hex.DecodeString(request.BindingSHA256); err != nil {
		return Integrity15BanReceipt{}, fmt.Errorf("invalid integrity15 binding")
	}
	points, err := clientintegrity15.Evaluate(request.BoundOnline, request.ManifestSHA256, request.Modules, request.Readings)
	if err != nil {
		return Integrity15BanReceipt{}, err
	}
	var modified []clientintegrity15.Evidence
	for _, point := range points {
		if point.Verdict == clientintegrity15.ConfirmedByteChange {
			modified = append(modified, point)
		}
	}
	if len(modified) == 0 {
		return Integrity15BanReceipt{}, nil // Unknown version/read/data/replay is not a ban.
	}
	// Producer sequence/retry counters are deliberately absent from the action
	// identity: replaying the same evidence cannot re-ban after a GM unban.
	identity, _ := json.Marshal(struct {
		Binding, Manifest string
		UIN, Game, Stage  uint32
		Changes           []clientintegrity15.Evidence
	}{request.BindingSHA256, request.ManifestSHA256, request.UIN, request.GameID, request.StageID, modified})
	id := enforcementEventID("integrity15/v1/" + string(identity))
	audit := canonicalIntegrity15BanAudit(request, points)
	raw, err := json.Marshal(audit)
	if err != nil {
		return Integrity15BanReceipt{}, err
	}
	reason := fmt.Sprintf("指定点内容变动：%s RVA%08X %s>%s；证据%.12s", modified[0].Module, modified[0].RVA, modified[0].Expected, modified[0].Actual, id)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Integrity15BanReceipt{}, err
	}
	defer tx.Rollback()
	applied := false
	if !request.RequireExisting {
		applied, err = applyAdventureGuardBanTx(ctx, tx, "integrity15/"+id, request.RoomID, []uint32{request.UIN}, reason, "integrity15_ban")
		if err != nil {
			return Integrity15BanReceipt{}, err
		}
	}
	if !applied {
		if err = validateIntegrity15BanReceiptTx(ctx, tx, id, request, modified); err != nil {
			return Integrity15BanReceipt{}, err
		}
		if err = tx.Commit(); err != nil {
			return Integrity15BanReceipt{}, err
		}
		return Integrity15BanReceipt{EventID: id, Confirmed: len(modified)}, nil
	}
	created, err := insertEnforcementEvidenceTx(ctx, tx, EnforcementEvidence{
		ID: id, Kind: "integrity15", UIN: request.UIN, GameID: request.GameID, Action: "ban_matching_account", Evidence: raw})
	if err != nil {
		return Integrity15BanReceipt{}, fmt.Errorf("persist integrity15 ban evidence: %w", err)
	}
	if !created {
		return Integrity15BanReceipt{}, fmt.Errorf("integrity15 ban lacks a newly committed matching receipt")
	}
	if err = tx.Commit(); err != nil {
		return Integrity15BanReceipt{}, err
	}
	return Integrity15BanReceipt{EventID: id, Applied: true, Confirmed: len(modified)}, nil
}
