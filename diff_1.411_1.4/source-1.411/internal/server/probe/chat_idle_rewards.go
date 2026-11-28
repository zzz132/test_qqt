package probe

import (
	"context"
	"fmt"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

const (
	// Keep the original unboosted values for hourly base rankings. The morning
	// reward is doubled after the existing tome and identity rounding below.
	chatIdleInterval    = 30 * time.Second
	chatIdleBasePoints  = uint32(9)
	chatIdleBaseCourage = uint32(9)
)

func chatTomeMultiplier(itemID uint16) uint32 {
	switch itemID {
	case 4052:
		return 2
	case 4055:
		return 3
	case 4058:
		return 5
	default:
		return 1
	}
}

// Each tome adds only its bonus above the shared 1x base: 2x + 3x + 5x
// contributes 1 + 2 + 4, for a combined multiplier of 8x.
func chatTomeCombinedMultiplier(effects []persistence.ChatTomeEffect) uint32 {
	multiplier := uint32(1)
	for _, effect := range effects {
		multiplier += chatTomeMultiplier(effect.ItemID) - 1
	}
	return multiplier
}

func (server *Server) runChatIdleRewards(ctx context.Context) {
	defer server.wg.Done()
	ticker := time.NewTicker(chatIdleInterval)
	defer ticker.Stop()
	inventoryTicker := time.NewTicker(time.Second)
	defer inventoryTicker.Stop()
	staffTicker := time.NewTicker(time.Minute)
	defer staffTicker.Stop()
	now := time.Now()
	server.reconcileStaffPolicies(now)
	server.refreshChatTomeDay(now)
	dailyTimer := time.NewTimer(untilNextChatTomeMidnight(now))
	defer dailyTimer.Stop()
	for {
		select {
		case now := <-ticker.C:
			server.grantChatIdleTick(now)
		case now := <-inventoryTicker.C:
			server.refreshExpiredInventories(now)
		case now := <-staffTicker.C:
			server.reconcileStaffPolicies(now)
		case now := <-dailyTimer.C:
			server.reconcileStaffPolicies(now)
			server.refreshChatTomeDay(now)
			dailyTimer.Reset(untilNextChatTomeMidnight(time.Now()))
		case <-ctx.Done():
			return
		case <-server.closeDone:
			return
		}
	}
}

func (server *Server) grantChatIdleTick(now time.Time) {
	if server.playerStore == nil || server.playerService == nil {
		return
	}
	// Use the same Beijing calendar as chat tomes, independent of the host or
	// client clock. Noon is excluded; closed hours never accrue back pay.
	if !now.Before(persistence.ChatTomeDayStart(now).Add(12 * time.Hour)) {
		return
	}
	// Normally this is an atomic day comparison. It also retries a failed
	// midnight refresh before paying an award with an obsolete bonus.
	if !server.refreshChatTomeDay(now) {
		return
	}
	server.liveMu.RLock()
	sessions := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session != nil && !session.auxiliary && session.liveUIN.Load() != 0 && session.liveRoomID.Load() != 0 {
			sessions = append(sessions, session)
		}
	}
	server.liveMu.RUnlock()
	for _, session := range sessions {
		if !session.mu.TryLock() {
			continue
		}
		uin := session.UIN
		roomID := session.RoomID
		if uin == 0 || roomID == 0 || session.CurrentGameID != 0 {
			session.mu.Unlock()
			continue
		}
		state, ok := server.worldState().Room(roomID)
		if !ok {
			session.mu.Unlock()
			continue
		}
		snapshot := state.Snapshot()
		if snapshot.Phase != roomstate.PhasePreparing || snapshot.Settings.GameType != roomstate.GameTypeChat {
			session.mu.Unlock()
			continue
		}
		multiplier, effectErr := server.chatIdleMultiplier(session, now)
		if effectErr != nil {
			server.log(logEvent{Level: "warn", Event: "chat_tome_lookup_failed", ConnectionID: session.connectionID, AccountID: fmt.Sprint(uin), ErrorContext: effectErr.Error()})
			session.mu.Unlock()
			continue
		}
		points := chatIdleBasePoints * multiplier
		courage := chatIdleBaseCourage * multiplier
		currentProfile, identityErr := server.effectivePublicProfile(context.Background(), uin, session.Profile, now)
		if identityErr != nil {
			session.mu.Unlock()
			server.log(logEvent{Level: "warn", Event: "chat_idle_identity_failed", AccountID: fmt.Sprint(uin), ErrorContext: identityErr.Error()})
			continue
		}
		points = applyPersonalIdentityRewardBonus(currentProfile.Identity, points)
		courage = applyPersonalIdentityRewardBonus(currentProfile.Identity, courage)
		points = saturatingAddUint32(points, points)
		courage = saturatingAddUint32(courage, courage)
		profile, err := server.playerService.GrantChatIdleReward(context.Background(), uin, points, courage, persistence.BaseRankingChange{Points: int64(chatIdleBasePoints), Courage: int64(chatIdleBaseCourage)})
		if err == nil {
			session.replaceProfile(profile)
		}
		playerID := session.Profile.PlayerID
		connectionID := session.connectionID
		session.mu.Unlock()
		if err != nil {
			server.log(logEvent{Level: "warn", Event: "chat_idle_reward_failed", ConnectionID: connectionID, AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
			continue
		}
		server.sendChatIdleRewardBatch(uin, playerID, profile, points, courage, now)
		server.log(logEvent{Level: "info", Event: "chat_idle_reward", ConnectionID: connectionID, AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(roomID), Result: fmt.Sprintf("points_%d_courage_%d_multiplier_%d", points, courage, multiplier)})
	}
}

// Chat-room rewards already settle every 30 seconds. Coalesce the committed
// snapshot's existing protocol frames into one queue entry/write, without
// delaying chat or accepting a client's claimed duration.
// TCP remains a framed byte stream; no new client decoder is required.
func (server *Server) sendChatIdleRewardBatch(uin uint32, playerID uint16, profile game.PlayerProfile, points, courage uint32, now time.Time) {
	recipient := server.primarySessionForUIN(uin)
	if recipient == nil || recipient.connection == nil || recipient.transportClosed.Load() {
		return // The committed reward is recovered on the next login.
	}
	recipient.adventureProgressMu.Lock()
	defer recipient.adventureProgressMu.Unlock()
	template := recipient.packetTemplate()
	if len(template) == 0 {
		return
	}
	progressReady := recipient.adventureStateReady.Load()
	includeBalances := progressReady || profile.GameInfo.ExtPoint >= game.LegacyAdventureExperience
	includeProgress := progressReady && (!recipient.adventureProgressSent || recipient.adventureProgressPoints != profile.GameInfo.ExtPoint)
	data, err := buildChatIdleRewardBatch(template, uin, playerID, profile, points, courage, now, includeBalances, includeProgress)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "chat_idle_batch_build_failed", ConnectionID: recipient.connectionID, ErrorContext: err.Error()})
		return
	}
	if server.enqueueTCP(recipient.connection, recipient.connectionID, recipient.localAddress, recipient.remoteAddress, data, "qqt_chat_idle_reward_batch") && includeProgress {
		recipient.adventureProgressPoints, recipient.adventureProgressSent = profile.GameInfo.ExtPoint, true
	}
}

func buildChatIdleRewardBatch(template []byte, uin uint32, playerID uint16, profile game.PlayerProfile, points, courage uint32, now time.Time, includeBalances, includeProgress bool) ([]byte, error) {
	message := fmt.Sprintf("您刻苦的思考，使您获得了 %d 点经验值和 %d 点勇气值", points, courage)
	data, err := game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{
		SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: playerID, Content: message,
	})
	if err != nil {
		return nil, err
	}
	if includeBalances {
		balances, err := game.BuildLocalPointsRefreshNotification(template, game.PointsRefreshNotification{
			UIN: uin, Time: uint32(now.Unix()), GameInfo: profile.GameInfo,
			Identity: profile.Identity, Honor: profile.Honor, Patterns: profile.PatternPoints,
		})
		if err != nil {
			return nil, err
		}
		data = append(data, balances...)
	}
	if includeProgress {
		progress, err := game.BuildLocalAdventureProgressNotification(template, uin, profile.GameInfo.ExtPoint)
		if err != nil {
			return nil, err
		}
		data = append(data, progress...)
	}
	return data, nil
}
