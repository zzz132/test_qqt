package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"qqtang/internal/protocol/game"
)

type Authority string

const (
	AuthorityPlayer    Authority = "player"
	AuthorityInspector Authority = "inspector"
	AuthoritySeniorGM  Authority = "senior_gm"
)

func (authority Authority) Valid() bool {
	return authority == AuthorityPlayer || authority == AuthorityInspector || authority == AuthoritySeniorGM
}

func (authority Authority) CanPatrol() bool {
	return authority == AuthorityInspector || authority == AuthoritySeniorGM
}

func (authority Authority) CanModerate(target Authority) bool {
	if authority == AuthoritySeniorGM {
		return target != AuthoritySeniorGM
	}
	return authority == AuthorityInspector && target == AuthorityPlayer
}

type ManualModerationState struct {
	Warnings    uint32 `json:"warnings"`
	MutedUntil  int64  `json:"muted_until"`
	BannedUntil int64  `json:"banned_until"`
	Permanent   bool   `json:"permanent_ban"`
}

type ModerationAction struct {
	ID              int64  `json:"id"`
	ActorUIN        uint32 `json:"actor_uin"`
	ActorAuthority  string `json:"actor_authority"`
	Action          string `json:"action"`
	TargetUIN       uint32 `json:"target_uin"`
	RoomID          uint16 `json:"room_id"`
	DurationSeconds int64  `json:"duration_seconds"`
	Reason          string `json:"reason"`
	CreatedUnix     int64  `json:"created_unix"`
}

func (store *PlayerStore) Authority(ctx context.Context, uin uint32) (Authority, error) {
	if store == nil || store.db == nil || uin == 0 {
		return AuthorityPlayer, fmt.Errorf("authority lookup requires a player store and UIN")
	}
	var raw string
	err := store.db.QueryRowContext(ctx, `SELECT authority FROM player_authorities WHERE uin = ?`, uin).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		var identity uint32
		identityErr := store.db.QueryRowContext(ctx, `SELECT COALESCE(json_extract(profile_json,'$.identity'),0) FROM local_players WHERE uin=?`, uin).Scan(&identity)
		if identityErr != nil && !errors.Is(identityErr, sql.ErrNoRows) {
			return AuthorityPlayer, identityErr
		}
		if identity&uint32(game.IdentityAntiCheatCaptain) != 0 {
			return AuthorityInspector, nil
		}
		return AuthorityPlayer, nil
	}
	if err != nil {
		return AuthorityPlayer, fmt.Errorf("load authority for UIN %d: %w", uin, err)
	}
	authority := Authority(raw)
	if !authority.Valid() {
		return AuthorityPlayer, fmt.Errorf("UIN %d has invalid authority %q", uin, raw)
	}
	return authority, nil
}

func (store *PlayerStore) SetAuthority(ctx context.Context, uin uint32, authority Authority) error {
	if store == nil || store.db == nil || uin == 0 || !authority.Valid() {
		return fmt.Errorf("set authority requires a player store, UIN, and valid authority")
	}
	if authority == AuthorityPlayer {
		if _, err := store.db.ExecContext(ctx, `DELETE FROM player_authorities WHERE uin = ?`, uin); err != nil {
			return fmt.Errorf("clear authority for UIN %d: %w", uin, err)
		}
		return nil
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO player_authorities(uin, authority, updated_utc) VALUES (?, ?, ?)
		ON CONFLICT(uin) DO UPDATE SET authority = excluded.authority, updated_utc = excluded.updated_utc`,
		uin, authority, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return fmt.Errorf("set authority for UIN %d: %w", uin, err)
	}
	return nil
}

func (store *PlayerStore) ManualModeration(ctx context.Context, uin uint32) (ManualModerationState, error) {
	if store == nil || store.db == nil || uin == 0 {
		return ManualModerationState{}, fmt.Errorf("manual moderation lookup requires a player store and UIN")
	}
	var warnings, mutedUntil, bannedUntil, permanent int64
	err := store.db.QueryRowContext(ctx, `SELECT warnings, muted_until, banned_until, permanent_ban FROM player_manual_moderation WHERE uin = ?`, uin).
		Scan(&warnings, &mutedUntil, &bannedUntil, &permanent)
	if errors.Is(err, sql.ErrNoRows) {
		return ManualModerationState{}, nil
	}
	if err != nil {
		return ManualModerationState{}, fmt.Errorf("load manual moderation for UIN %d: %w", uin, err)
	}
	if warnings < 0 {
		warnings = 0
	}
	return ManualModerationState{Warnings: uint32(warnings), MutedUntil: mutedUntil, BannedUntil: bannedUntil, Permanent: permanent != 0}, nil
}

func (store *PlayerStore) RecordPatrolWarning(ctx context.Context, actorUIN, targetUIN uint32, authority Authority, reason string) (uint32, error) {
	if err := validatePatrolMutation(store, actorUIN, targetUIN, authority, reason); err != nil {
		return 0, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now()
	if _, err = tx.ExecContext(ctx, `INSERT INTO player_manual_moderation(uin, warnings, updated_utc) VALUES (?, 1, ?)
		ON CONFLICT(uin) DO UPDATE SET warnings = warnings + 1, updated_utc = excluded.updated_utc`, targetUIN, now.UTC().Format(time.RFC3339Nano)); err != nil {
		return 0, fmt.Errorf("record patrol warning: %w", err)
	}
	if err = insertModerationAction(ctx, tx, ModerationAction{ActorUIN: actorUIN, ActorAuthority: string(authority), Action: "warn", TargetUIN: targetUIN, Reason: reason, CreatedUnix: now.Unix()}); err != nil {
		return 0, err
	}
	var warnings uint32
	if err = tx.QueryRowContext(ctx, `SELECT warnings FROM player_manual_moderation WHERE uin = ?`, targetUIN).Scan(&warnings); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return warnings, nil
}

func (store *PlayerStore) ApplyPatrolMute(ctx context.Context, actorUIN, targetUIN uint32, authority Authority, duration time.Duration, reason string) (int64, error) {
	if err := validatePatrolMutation(store, actorUIN, targetUIN, authority, reason); err != nil {
		return 0, err
	}
	if duration <= 0 || duration > 12*time.Hour {
		return 0, fmt.Errorf("mute duration must be within 12 hours")
	}
	state, err := store.ManualModeration(ctx, targetUIN)
	if err != nil {
		return 0, err
	}
	if state.Warnings == 0 {
		return 0, fmt.Errorf("player must receive a recorded warning before mute")
	}
	now := time.Now()
	until := now.Add(duration).Unix()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO player_manual_moderation(uin, muted_until, updated_utc) VALUES (?, ?, ?)
		ON CONFLICT(uin) DO UPDATE SET muted_until = excluded.muted_until, updated_utc = excluded.updated_utc`, targetUIN, until, now.UTC().Format(time.RFC3339Nano)); err != nil {
		return 0, err
	}
	if err = insertModerationAction(ctx, tx, ModerationAction{ActorUIN: actorUIN, ActorAuthority: string(authority), Action: "mute", TargetUIN: targetUIN, DurationSeconds: int64(duration / time.Second), Reason: reason, CreatedUnix: now.Unix()}); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return until, nil
}

func (store *PlayerStore) ApplyPatrolBan(ctx context.Context, actorUIN, targetUIN uint32, authority Authority, duration time.Duration, permanent bool, reason string) (int64, error) {
	if err := validatePatrolMutation(store, actorUIN, targetUIN, authority, reason); err != nil {
		return 0, err
	}
	if permanent {
		if authority != AuthoritySeniorGM {
			return 0, fmt.Errorf("permanent bans require senior GM authority")
		}
	} else if duration <= 0 || authority == AuthorityInspector && duration > 7*24*time.Hour {
		return 0, fmt.Errorf("inspector temporary bans must be within 7 days")
	}
	now := time.Now()
	until := int64(0)
	if !permanent {
		until = now.Add(duration).Unix()
	}
	permanentValue := 0
	if permanent {
		permanentValue = 1
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO player_manual_moderation(uin, banned_until, permanent_ban, updated_utc) VALUES (?, ?, ?, ?)
		ON CONFLICT(uin) DO UPDATE SET banned_until = excluded.banned_until, permanent_ban = excluded.permanent_ban, updated_utc = excluded.updated_utc`,
		targetUIN, until, permanentValue, now.UTC().Format(time.RFC3339Nano)); err != nil {
		return 0, err
	}
	action := "ban"
	if permanent {
		action = "permanent_ban"
	}
	if err = insertModerationAction(ctx, tx, ModerationAction{ActorUIN: actorUIN, ActorAuthority: string(authority), Action: action, TargetUIN: targetUIN, DurationSeconds: int64(duration / time.Second), Reason: reason, CreatedUnix: now.Unix()}); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return until, nil
}

func (store *PlayerStore) RecordPatrolAction(ctx context.Context, action ModerationAction) error {
	if store == nil || store.db == nil || action.ActorUIN == 0 || strings.TrimSpace(action.Action) == "" || strings.TrimSpace(action.Reason) == "" {
		return fmt.Errorf("patrol action requires store, actor, action, and reason")
	}
	if action.CreatedUnix == 0 {
		action.CreatedUnix = time.Now().Unix()
	}
	_, err := store.db.ExecContext(ctx, `INSERT INTO moderation_actions(actor_uin, actor_authority, action, target_uin, room_id, duration_seconds, reason, created_unix)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, action.ActorUIN, action.ActorAuthority, action.Action, action.TargetUIN, action.RoomID, action.DurationSeconds, strings.TrimSpace(action.Reason), action.CreatedUnix)
	return err
}

func (store *PlayerStore) ModerationActions(ctx context.Context, limit int) ([]ModerationAction, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("moderation action list requires a player store")
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := store.db.QueryContext(ctx, `SELECT id, actor_uin, actor_authority, action, target_uin, room_id, duration_seconds, reason, created_unix
		FROM moderation_actions ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var actions []ModerationAction
	for rows.Next() {
		var action ModerationAction
		if err := rows.Scan(&action.ID, &action.ActorUIN, &action.ActorAuthority, &action.Action, &action.TargetUIN, &action.RoomID, &action.DurationSeconds, &action.Reason, &action.CreatedUnix); err != nil {
			return nil, err
		}
		actions = append(actions, action)
	}
	return actions, rows.Err()
}

func validatePatrolMutation(store *PlayerStore, actorUIN, targetUIN uint32, authority Authority, reason string) error {
	if store == nil || store.db == nil || actorUIN == 0 || targetUIN == 0 || actorUIN == targetUIN || !authority.CanPatrol() {
		return fmt.Errorf("patrol mutation requires distinct actor/target and patrol authority")
	}
	if strings.TrimSpace(reason) == "" || len([]rune(strings.TrimSpace(reason))) > 200 {
		return fmt.Errorf("patrol reason is required and limited to 200 characters")
	}
	actual, err := store.Authority(context.Background(), actorUIN)
	if err != nil {
		return err
	}
	if actual != authority {
		return fmt.Errorf("actor authority changed from %q to %q", authority, actual)
	}
	targetAuthority, err := store.Authority(context.Background(), targetUIN)
	if err != nil {
		return err
	}
	if !authority.CanModerate(targetAuthority) {
		return fmt.Errorf("%s cannot moderate %s account", authority, targetAuthority)
	}
	return nil
}

func insertModerationAction(ctx context.Context, tx *sql.Tx, action ModerationAction) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO moderation_actions(actor_uin, actor_authority, action, target_uin, room_id, duration_seconds, reason, created_unix)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, action.ActorUIN, action.ActorAuthority, action.Action, action.TargetUIN, action.RoomID, action.DurationSeconds, strings.TrimSpace(action.Reason), action.CreatedUnix)
	return err
}
