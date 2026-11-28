package game

import (
	"fmt"
	"math"
	"time"
)

// Staff chat mute ("禁言").
//
// QQTSection ships the three announcement lines the official staff desk used
// and treats any duration of at least MutePermanentHours as the permanent
// variant. The same function picks the role wording from the operator's own
// identity bits — 网管 for IdentityNetAdmin, 巡查员 for every other staff role
// (QQTSection.dll 0x100285F0, whose packet field +0x08 selects mute vs the
// section-login ban at 0x10028301):
//
//	用户[%u]因不良言行被%s禁言%d小时!
//	用户[%u]因不良言行被%s永久禁言!
//	对用户[%u]的禁言已解除
const (
	// MuteDefaultHours is the duration a staff command applies when the
	// operator does not spell one out; the official example line reads
	// "禁言2小时".
	MuteDefaultHours = 2
	// MuteMaximumHours is the ceiling the official staff rules put on a chat
	// mute: "老规则是最多 12 小时不能发言".
	MuteMaximumHours = 12
	// MutePermanentHours is the native permanent marker. The operator-side
	// front-end command reaches it through the keyword 永久.
	MutePermanentHours = 9999
)

// MutedUntilForever is the MutedUntil sentinel for a permanent mute. It sits far
// beyond any wall clock a local server will see, and MutePermanent recognises it
// so callers never derive a remaining duration from it.
const MutedUntilForever int64 = math.MaxInt64 / 2

// MuteActive reports whether the account is muted at now.
func (profile PlayerProfile) MuteActive(now time.Time) bool {
	return profile.MutedUntil > now.Unix()
}

// MutePermanent reports whether the running mute has no scheduled release.
func (profile PlayerProfile) MutePermanent() bool {
	return profile.MutedUntil >= MutedUntilForever
}

// MuteRemainingLabel renders how much longer the mute lasts for the private
// notice a muted player receives when a chat line is dropped. It returns an
// empty string when the account is free to chat, and "永久" for a mute without
// a release date.
func (profile PlayerProfile) MuteRemainingLabel(now time.Time) string {
	if !profile.MuteActive(now) {
		return ""
	}
	if profile.MutePermanent() {
		return "永久"
	}
	remaining := time.Duration(profile.MutedUntil-now.Unix()) * time.Second
	// Round up so a freshly applied two-hour mute reads "2 小时" instead of
	// "1 小时 59 分钟".
	if hours := (remaining + time.Hour - 1) / time.Hour; hours >= 1 {
		return fmt.Sprintf("%d 小时", hours)
	}
	minutes := (remaining + time.Minute - 1) / time.Minute
	if minutes < 1 {
		minutes = 1
	}
	return fmt.Sprintf("%d 分钟", minutes)
}
