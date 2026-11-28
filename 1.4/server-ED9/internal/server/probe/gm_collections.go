package probe

import (
	"context"
	"fmt"
	"time"
)

// Drain normal departure/settlement before clearing storage. Using the existing
// admission stripe prevents a fresh district login from loading a stale save.
// The temporary binding gate also covers non-owning shop/navigation sockets.
// This operation is a manual GM action and never applies a durable account ban.
func (server *Server) gmCollectionReset(ctx context.Context, uin uint32, reset func(context.Context) error) error {
	if uin == 0 || reset == nil {
		return fmt.Errorf("collection reset requires an account and mutation")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	slot := server.districtLoginSlot(uin)
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("等待账号登录操作结束超时，未清空: %w", ctx.Err())
	case <-server.done:
		return fmt.Errorf("服务正在关闭，未清空")
	}
	defer func() { <-slot }()
	server.gmCollectionResetting.Store(uin, struct{}{})
	defer server.gmCollectionResetting.Delete(uin)
	server.revokeBannedAuth(func(key accountAuthGrant) bool { return key.UIN == uin })
	server.liveMu.RLock()
	targets := make([]*connectionSession, 0, 2)
	for _, session := range server.liveSessions {
		if session != nil && (session.boundUIN.Load() == uin || session.liveUIN.Load() == uin ||
			session.authNavigationUIN.Load() == uin || session.authProofUIN.Load() == uin) {
			session.moderationKicked.Store(true)
			targets = append(targets, session)
		}
	}
	server.liveMu.RUnlock()
	server.clearRoomPeerUDPIdentity(uin)
	for _, session := range targets {
		server.stopTCP(session.connection)
	}
	for _, session := range targets {
		select {
		case <-session.cleanupDone:
		case <-ctx.Done():
			server.log(logEvent{Level: "warn", Event: "gm_collection_reset_failed", AccountID: fmt.Sprint(uin), Result: "departure_pending"})
			return fmt.Errorf("旧连接尚未完成退房结算，未清空: %w", ctx.Err())
		case <-server.done:
			return fmt.Errorf("服务正在关闭，未清空")
		}
	}
	server.revokeBannedAuth(func(key accountAuthGrant) bool { return key.UIN == uin })
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := reset(ctx); err != nil {
		server.log(logEvent{Level: "warn", Event: "gm_collection_reset_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
		return err
	}
	server.log(logEvent{Level: "info", Event: "gm_collection_reset", AccountID: fmt.Sprint(uin), Result: fmt.Sprintf("kicked_%d_then_reset", len(targets))})
	return nil
}
