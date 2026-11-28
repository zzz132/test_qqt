package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// The retail QQTSection callback for NOTIFY_GAME_MONEY (0x0094) does not
// update sugar currency. Keep that legacy notification for compatibility, but
// reconcile the primary connection with the working absolute 0x009B refresh.
// Queue only account identity, never an old settlement/purchase snapshot.
func (server *Server) scheduleCommittedCurrencyRefresh(uin uint32) {
	if server == nil || server.playerStore == nil || uin == 0 {
		return
	}
	server.runAfter(0, func() { server.sendCommittedCurrencyRefresh(uin) })
}

func (server *Server) sendCommittedCurrencyRefresh(uin uint32) {
	if server == nil || server.playerStore == nil || uin == 0 {
		return
	}
	server.liveMu.RLock()
	var primary *connectionSession
	for _, candidate := range server.liveSessions {
		if candidate.liveUIN.Load() == uin && candidate.connection != nil {
			primary = candidate
			break
		}
	}
	server.liveMu.RUnlock()
	if primary == nil {
		return
	}
	primary.mu.Lock()
	defer primary.mu.Unlock()
	if primary.liveUIN.Load() != uin || primary.moderationKicked.Load() || primary.transportClosed.Load() {
		return
	}
	template := primary.packetTemplate()
	if len(template) == 0 {
		return
	}
	players, err := server.players()
	if err == nil {
		err = players.ReadPublicProfileSnapshot(context.Background(), uin, func(profile game.PlayerProfile) error {
			// Do not replace session state: player ID, role, room, match,
			// pending inventory handoffs and temporary battle stats stay owned
			// by their existing paths. The packet contains committed balances
			// and statistics, not character/equipment/battlefield attributes.
			profile, viewErr := server.effectivePublicProfile(context.Background(), uin, profile, time.Now())
			if viewErr != nil {
				return viewErr
			}
			packet, buildErr := game.BuildLocalPointsRefreshNotification(template, game.PointsRefreshNotification{
				UIN: uin, Time: uint32(time.Now().Unix()), GameInfo: profile.GameInfo,
				Identity: profile.Identity, Honor: profile.Honor, Patterns: profile.PatternPoints,
			})
			if buildErr != nil {
				return buildErr
			}
			if !server.enqueueTCP(primary.connection, primary.connectionID, primary.localAddress, primary.remoteAddress,
				packet, "qqt_committed_currency_balances") {
				return fmt.Errorf("primary balance refresh was not queued")
			}
			return nil
		})
	}
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "committed_currency_refresh_failed", ConnectionID: primary.connectionID,
			AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
	}
}
