package probe

import (
	"context"
	"fmt"
	"time"
)

// moderationRemainingDays formats one ban window for the client message.
func moderationRemainingDays(untilUnix int64) int64 {
	remaining := untilUnix - time.Now().Unix()
	if remaining <= 0 {
		return 0
	}
	return (remaining + 86400 - 1) / 86400
}

// banDaysForCount returns BanBase^banCount days, capped so the value cannot
// overflow. The first ban is BanBase days, the second BanBase squared, and so
// on; a zero BanBase disables bans.
func banDaysForCount(base, banCount uint32) int64 {
	if base < 2 || banCount == 0 {
		return 0
	}
	days := int64(1)
	for index := uint32(0); index < banCount; index++ {
		days *= int64(base)
		if days > 36500 {
			return 36500
		}
	}
	return days
}

// enforceMultiClientPolicy runs at login: banned accounts are rejected, and a
// login from an IP that already hosts another live account records one
// warning. Reaching the warning threshold applies the next ban immediately and
// rejects the login.
func (server *Server) enforceMultiClientPolicy(remote string, uin uint32) (string, bool) {
	rules := server.config.MultiClientRules
	if server.playerStore == nil || uin == 0 {
		return "", true
	}
	manual, err := server.playerStore.ManualModeration(context.Background(), uin)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "manual_moderation_lookup_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
	} else if manual.Permanent {
		return "该账号已被永久封禁，请联系高级 GM", false
	} else if now := time.Now().Unix(); manual.BannedUntil > now {
		return fmt.Sprintf("该账号已被巡查封禁，剩余 %d 天", moderationRemainingDays(manual.BannedUntil)), false
	}
	if !rules.Enabled {
		return "", true
	}
	state, err := server.playerStore.Moderation(context.Background(), uin)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "moderation_lookup_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
		return "", true
	}
	if now := time.Now().Unix(); state.BannedUntil > now {
		return fmt.Sprintf("该账号已被封禁，剩余 %d 天", moderationRemainingDays(state.BannedUntil)), false
	}
	host := remoteHost(remote)
	if host == "" {
		return "", true
	}
	if !server.otherLiveAccountFromHost(host, uin) {
		return "", true
	}
	if server.config.EnableGameplayCompatibilityMode {
		server.log(logEvent{Level: "info", Event: "multi_client_observed", AccountID: fmt.Sprint(uin), Result: "compatibility_mode_no_automatic_action"})
		return "", true
	}
	warnings, err := server.playerStore.AddModerationWarning(context.Background(), uin)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "moderation_warning_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
		return "", true
	}
	server.log(logEvent{
		Level: "warn", Event: "multi_client_warning", AccountID: fmt.Sprint(uin),
		Result: fmt.Sprintf("warnings_%d_threshold_%d_from_%s", warnings, rules.WarningsBeforeBan, host),
	})
	if rules.WarningsBeforeBan == 0 || warnings < rules.WarningsBeforeBan {
		return "", true
	}
	banCount := state.BanCount + 1
	days := banDaysForCount(rules.BanBase, banCount)
	if days <= 0 {
		return "", true
	}
	until := time.Now().Add(time.Duration(days) * 24 * time.Hour).Unix()
	if err := server.playerStore.ApplyModerationBan(context.Background(), uin, banCount, until); err != nil {
		server.log(logEvent{Level: "warn", Event: "moderation_ban_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
		return "", true
	}
	server.log(logEvent{
		Level: "warn", Event: "multi_client_banned", AccountID: fmt.Sprint(uin),
		Result: fmt.Sprintf("ban_count_%d_days_%d_until_%d_from_%s", banCount, days, until, host),
	})
	return fmt.Sprintf("检测到多开，账号已被封禁 %d 天", days), false
}

// otherLiveAccountFromHost reports whether another live connection from the
// same host currently holds a logged-in account.
func (server *Server) otherLiveAccountFromHost(host string, uin uint32) bool {
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	for _, live := range server.liveSessions {
		if live == nil || live.liveUIN.Load() == 0 || live.liveUIN.Load() == uin {
			continue
		}
		if remoteHost(live.remoteAddress) == host {
			return true
		}
	}
	return false
}
