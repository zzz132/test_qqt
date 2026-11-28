package persistence

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"
)

// NormalizeBanIP accepts one address (or the IP:port copied from the online
// roster), never a hostname or subnet. Unmap prevents IPv4-mapped IPv6 aliases
// from bypassing an IPv4 block. Ports and IPv6 scope IDs are not ban identities.
func NormalizeBanIP(value string) (string, error) {
	value = strings.TrimSpace(value)
	address, err := netip.ParseAddr(value)
	if err != nil {
		host, _, splitErr := net.SplitHostPort(value)
		if splitErr == nil {
			address, err = netip.ParseAddr(host)
		}
	}
	if err != nil || !address.IsValid() || address.IsUnspecified() || address.IsMulticast() {
		return "", fmt.Errorf("需要有效的 IPv4 或 IPv6 单个地址")
	}
	return address.WithZone("").Unmap().String(), nil
}

type IPBan struct {
	IP          string `json:"ip"`
	Until       int64  `json:"until"`
	Permanent   bool   `json:"permanent"`
	Reason      string `json:"reason"`
	CreatedUnix int64  `json:"created_unix"`
	UpdatedUnix int64  `json:"updated_unix"`
}

func (ban IPBan) Active(now time.Time) bool { return ban.Permanent || ban.Until > now.Unix() }

// ActiveIPBans is read at server startup and after GM edits, not per UDP packet.
func (store *PlayerStore) ActiveIPBans(ctx context.Context, now time.Time) ([]IPBan, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT ip, banned_until, permanent, reason, created_unix, updated_unix
		FROM ip_bans WHERE permanent = 1 OR banned_until > ? ORDER BY ip`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bans := make([]IPBan, 0)
	for rows.Next() {
		var ban IPBan
		if err := rows.Scan(&ban.IP, &ban.Until, &ban.Permanent, &ban.Reason, &ban.CreatedUnix, &ban.UpdatedUnix); err != nil {
			return nil, err
		}
		bans = append(bans, ban)
	}
	return bans, rows.Err()
}

// SetIPBan commits the block and its audit record together. Account bans and IP
// bans are independent; lifting an IP never alters a player's account state.
func (store *PlayerStore) SetIPBan(ctx context.Context, ban IPBan, actor string, now time.Time) (IPBan, error) {
	ip, err := NormalizeBanIP(ban.IP)
	if err != nil {
		return IPBan{}, err
	}
	ban.IP, ban.Reason = ip, strings.TrimSpace(ban.Reason)
	if utf8.RuneCountInString(ban.Reason) > 200 || !utf8.ValidString(ban.Reason) {
		return IPBan{}, fmt.Errorf("封禁原因最多 200 字")
	}
	if ban.Permanent {
		ban.Until = 0
	} else if ban.Until <= now.Unix() {
		return IPBan{}, fmt.Errorf("临时封禁到期时间必须晚于当前时间")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return IPBan{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO ip_bans (ip, banned_until, permanent, reason, created_unix, updated_unix)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(ip) DO UPDATE SET banned_until=excluded.banned_until,
		permanent=excluded.permanent, reason=excluded.reason, updated_unix=excluded.updated_unix`,
		ban.IP, ban.Until, ban.Permanent, ban.Reason, now.Unix(), now.Unix()); err != nil {
		return IPBan{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO ip_ban_actions (ip, action, actor, banned_until, permanent, reason, created_unix)
		VALUES (?, 'ban', ?, ?, ?, ?, ?)`, ban.IP, actor, ban.Until, ban.Permanent, ban.Reason, now.Unix()); err != nil {
		return IPBan{}, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT created_unix, updated_unix FROM ip_bans WHERE ip=?`, ban.IP).
		Scan(&ban.CreatedUnix, &ban.UpdatedUnix); err != nil {
		return IPBan{}, err
	}
	return ban, tx.Commit()
}

func (store *PlayerStore) LiftIPBan(ctx context.Context, value, actor string, now time.Time) (string, error) {
	ip, err := NormalizeBanIP(value)
	if err != nil {
		return "", err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM ip_bans WHERE ip=?`, ip); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO ip_ban_actions (ip, action, actor, banned_until, permanent, reason, created_unix)
		VALUES (?, 'unban', ?, 0, 0, '', ?)`, ip, actor, now.Unix()); err != nil {
		return "", err
	}
	return ip, tx.Commit()
}
