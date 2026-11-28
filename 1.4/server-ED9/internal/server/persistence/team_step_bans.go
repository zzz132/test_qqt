package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

const teamStepBansSchema = `CREATE TABLE IF NOT EXISTS team_step_bans (
 incident TEXT PRIMARY KEY CHECK(length(incident)=32),
 evidence TEXT NOT NULL, accounts TEXT NOT NULL, banned_until INTEGER NOT NULL,
 created_unix INTEGER NOT NULL
)`

// TeamStepBan is a strict operator-selected gameplay rule, not a verdict that
// client telemetry independently proves cheating. Evidence and every account
// change commit together. Incident is the server's random per-stage nonce.
type TeamStepBan struct {
	Incident string
	UINs     []uint32
	Evidence json.RawMessage
}

type TeamStepBanReceipt struct {
	BannedUntil int64
	Duplicate   bool
}

func (store *PlayerStore) ApplyTeamStepBan(ctx context.Context, request TeamStepBan, now time.Time) (TeamStepBanReceipt, error) {
	if store == nil || store.db == nil || len(request.Incident) != 32 || len(request.UINs) == 0 || len(request.UINs) > 8 ||
		len(request.Evidence) > 16384 || !json.Valid(request.Evidence) || now.IsZero() {
		return TeamStepBanReceipt{}, fmt.Errorf("invalid team-step ban request")
	}
	for _, c := range request.Incident {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return TeamStepBanReceipt{}, fmt.Errorf("invalid incident")
		}
	}
	uins := append([]uint32(nil), request.UINs...)
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	for i, uin := range uins {
		if uin == 0 || i > 0 && uin == uins[i-1] {
			return TeamStepBanReceipt{}, fmt.Errorf("invalid team-step roster")
		}
	}
	accounts, _ := json.Marshal(uins)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return TeamStepBanReceipt{}, err
	}
	defer tx.Rollback()
	var previousAccounts string
	var until int64
	err = tx.QueryRowContext(ctx, `SELECT accounts,banned_until FROM team_step_bans WHERE incident=?`, request.Incident).Scan(&previousAccounts, &until)
	if err == nil {
		if previousAccounts != string(accounts) {
			return TeamStepBanReceipt{}, fmt.Errorf("incident roster conflict")
		}
		return TeamStepBanReceipt{BannedUntil: until, Duplicate: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return TeamStepBanReceipt{}, err
	}
	until = now.Add(72 * time.Hour).Unix()
	if _, err = tx.ExecContext(ctx, `INSERT INTO team_step_bans(incident,evidence,accounts,banned_until,created_unix) VALUES(?,?,?,?,?)`,
		request.Incident, string(request.Evidence), string(accounts), until, now.Unix()); err != nil {
		return TeamStepBanReceipt{}, err
	}
	const reason = "BOSS击杀时本关全队累计移动不足5格（全队3天规则）"
	for _, uin := range uins {
		// Only these two moderation fields change. Preserve inventory, currency,
		// progression and stronger/permanent existing bans byte-for-byte in JSON.
		result, updateErr := tx.ExecContext(ctx, `UPDATE local_players SET profile_json=json_set(profile_json,
		 '$.ban_reason', CASE WHEN COALESCE(json_extract(profile_json,'$.banned_until'),0) < ? THEN ? ELSE COALESCE(json_extract(profile_json,'$.ban_reason'),'') END,
		 '$.banned_until', MAX(COALESCE(json_extract(profile_json,'$.banned_until'),0),?)), updated_utc=? WHERE uin=?`, until, reason, until, now.UTC().Format(time.RFC3339Nano), uin)
		if updateErr != nil {
			return TeamStepBanReceipt{}, updateErr
		}
		n, countErr := result.RowsAffected()
		if countErr != nil || n != 1 {
			return TeamStepBanReceipt{}, fmt.Errorf("missing team-step account %d: %v", uin, countErr)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO moderation_actions(actor_uin,actor_authority,action,target_uin,room_id,duration_seconds,reason,created_unix)
		 VALUES(0,'system','team_step_ban',?,0,259200,?,?)`, uin, reason, now.Unix()); err != nil {
			return TeamStepBanReceipt{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return TeamStepBanReceipt{}, err
	}
	return TeamStepBanReceipt{BannedUntil: until}, nil
}
