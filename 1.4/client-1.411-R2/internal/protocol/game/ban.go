package game

import (
	"fmt"
	"math"
	"time"
)

// Staff account ban ("拉黑" / 服务器踢出): the moderator kicks the player off
// the section and blocks the account from logging back in for a limited time.
// QQTSection ships all three lines natively, which is why the operator path
// writes the same wording instead of inventing its own:
//
//	用户[%u]因不良言行被%s禁止登陆小区%d小时!       (0x62298, public line)
//	对用户[%u]的禁止登陆已解除                       (0x622DC, release line)
//	您被游戏管理员踢出游戏，并限制%d小时内不能登录游戏! (0x622FC, to the kicked player)
//
// Unlike the chat mute there is deliberately no permanent variant: the official
// rules keep permanent account closure behind a customer-service review, so the
// front-end command can only ever write a dated release.
const (
	// BanDefaultDays is the official example duration ("早期是 7 天").
	BanDefaultDays = 7
	// BanMaximumDays caps the front-end command so one slip cannot turn into an
	// unbounded block.
	BanMaximumDays = 30
)

// BannedUntilForever is the BannedUntil sentinel for a login block with no
// release date. The in-game front-end command never writes it — the official
// rules route permanent closure through a customer-service review — but the GM
// panel may, since the operator is the server owner.
const BannedUntilForever int64 = math.MaxInt64 / 2

// BanActive reports whether the account is blocked from logging in at now.
func (profile PlayerProfile) BanActive(now time.Time) bool {
	return profile.BannedUntil > now.Unix()
}

// BanPermanent reports whether the running block has no scheduled release.
func (profile PlayerProfile) BanPermanent() bool {
	return profile.BannedUntil >= BannedUntilForever
}

// BanRemainingLabel renders the rest of the block for the operator reply, e.g.
// "7 天", "23 小时" or "永久". It returns an empty string when the account may
// log in.
func (profile PlayerProfile) BanRemainingLabel(now time.Time) string {
	if !profile.BanActive(now) {
		return ""
	}
	if profile.BanPermanent() {
		return "永久"
	}
	remaining := time.Duration(profile.BannedUntil-now.Unix()) * time.Second
	// Round up so a freshly applied seven-day block reads "7 天" rather than
	// "6 天 23 小时".
	if days := (remaining + 24*time.Hour - 1) / (24 * time.Hour); days >= 1 {
		return fmt.Sprintf("%d 天", days)
	}
	if hours := (remaining + time.Hour - 1) / time.Hour; hours >= 1 {
		return fmt.Sprintf("%d 小时", hours)
	}
	minutes := (remaining + time.Minute - 1) / time.Minute
	if minutes < 1 {
		minutes = 1
	}
	return fmt.Sprintf("%d 分钟", minutes)
}
