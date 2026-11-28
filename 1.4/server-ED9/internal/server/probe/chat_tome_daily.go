package probe

import (
	"context"
	"time"

	"qqtang/internal/server/persistence"
)

type chatTomeDailyBonus struct {
	store      *persistence.PlayerStore
	day        int64
	epoch      uint64
	uin        uint32
	multiplier uint32
}

// The caller owns session.mu. Cache lifetime is bounded by the live session;
// a shop/auxiliary activation invalidates it without taking another actor lock.
func (server *Server) chatIdleMultiplier(session *connectionSession, now time.Time) (uint32, error) {
	day := persistence.ChatTomeDayStart(now).Unix()
	epoch := session.chatTomeBonusEpoch.Load()
	cached := session.chatTomeBonus
	if cached.store == server.playerStore && cached.day == day && cached.epoch == epoch && cached.uin == session.UIN {
		return cached.multiplier, nil
	}
	multiplier, err := server.playerStore.DailyChatTomeMultiplier(context.Background(), session.UIN, now)
	if err != nil {
		return 0, err
	}
	// Retain the epoch observed before the read. An activation racing with this
	// lookup therefore forces another lookup instead of losing its invalidation.
	session.chatTomeBonus = chatTomeDailyBonus{store: server.playerStore, day: day, epoch: epoch, uin: session.UIN, multiplier: multiplier}
	return multiplier, nil
}

func (server *Server) invalidateChatTomeBonus(uin uint32) {
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	for _, session := range server.liveSessions {
		if session != nil && (session.liveUIN.Load() == uin || session.boundUIN.Load() == uin) {
			session.chatTomeBonusEpoch.Add(1)
		}
	}
}

func (server *Server) refreshChatTomeDay(now time.Time) bool {
	if server.playerStore == nil {
		return false
	}
	if err := server.playerStore.RefreshDailyChatTomes(context.Background(), now); err != nil {
		server.log(logEvent{Level: "warn", Event: "chat_tome_daily_refresh_failed", ErrorContext: err.Error()})
		return false
	}
	return true
}

func untilNextChatTomeMidnight(now time.Time) time.Duration {
	return persistence.ChatTomeDayStart(now).Add(24 * time.Hour).Sub(now)
}
