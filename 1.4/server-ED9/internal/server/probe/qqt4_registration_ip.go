package probe

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"qqtang/internal/server/registrationip"
)

const registrationIPRejectedMessage = "当前网络来源不允许注册，请关闭代理/VPN或更换正常网络；如有误判请联系管理员。"

type registrationIPState struct {
	once       sync.Once
	policy     *registrationip.Policy
	err        error
	lastLog    atomic.Int64
	suppressed atomic.Uint64
}

func (server *Server) registrationIPDecision(remote string) registrationip.Decision {
	state := &server.registrationIPs
	state.once.Do(func() {
		if state.policy == nil {
			state.policy, state.err = registrationip.New(server.config.RegistrationIP)
		}
	})
	if state.err != nil {
		return registrationip.Decision{Blocked: true, Reason: "rules_unavailable"}
	}
	now := time.Now()
	d := state.policy.Check(remote, now)
	// A registration-only exception can never override a live administrator ban.
	if d.IP.IsValid() && server.ipBanActive(d.IP.String(), now) {
		d.Blocked, d.Reason, d.Source = true, "gm_ip_ban", ""
	}
	return d
}

func (server *Server) logRegistrationIPDecision(id, remote string, uin uint32, d registrationip.Decision) {
	if !d.Blocked && !d.Stale {
		return
	}
	state := &server.registrationIPs
	now := time.Now().UnixNano()
	last := state.lastLog.Load()
	if last != 0 && now-last < int64(5*time.Second) || !state.lastLog.CompareAndSwap(last, now) {
		state.suppressed.Add(1)
		return
	}
	event := "account_registration_ip_rejected"
	if !d.Blocked {
		event = "registration_ip_rules_expired"
	}
	server.log(logEvent{Level: "warn", Event: event, ConnectionID: id, AccountID: fmt.Sprint(uin),
		RemoteAddress: remote, Network: "tcp", Result: d.Reason,
		ErrorContext: fmt.Sprintf("source=%s expired_feed=%t suppressed=%d", d.Source, d.Stale, state.suppressed.Swap(0))})
}

// File reloads run outside the connection/session lock. Operators can publish
// an atomically replaced snapshot without stopping the game or touching DBs.
func (server *Server) runRegistrationIPReload(ctx context.Context) {
	defer server.wg.Done()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-server.done:
			return
		case <-ticker.C:
			changed, err := server.registrationIPs.policy.Reload()
			if err != nil {
				server.log(logEvent{Level: "warn", Event: "registration_ip_reload_failed", Result: "previous_snapshot_retained", ErrorContext: err.Error()})
			} else if changed {
				server.log(logEvent{Level: "info", Event: "registration_ip_rules_reloaded", Result: "ok"})
			}
		}
	}
}
