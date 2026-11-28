package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// Defer only the account ID. A GM edit can be followed by a reward before this
// worker runs; read and publish the current committed balance under its lock.
func (server *Server) scheduleCommittedAdventureBalanceRefresh(uin uint32) {
	if server == nil || server.playerStore == nil || uin == 0 {
		return
	}
	server.runAfter(0, func() { server.sendCommittedAdventureBalanceRefresh(uin) })
}

func (server *Server) sendCommittedAdventureBalanceRefresh(uin uint32) {
	if server == nil || server.playerStore == nil || uin == 0 {
		return
	}
	primary := server.primarySessionForUIN(uin)
	if primary == nil {
		return
	}
	primary.mu.Lock()
	defer primary.mu.Unlock()
	if primary.liveUIN.Load() != uin || primary.connection == nil || primary.moderationKicked.Load() || primary.transportClosed.Load() {
		return
	}
	template := primary.packetTemplate()
	if len(template) == 0 {
		return
	}
	players, err := server.players()
	if err == nil {
		err = players.ReadPublicProfileSnapshot(context.Background(), uin, func(profile game.PlayerProfile) error {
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
			if !server.enqueueTCP(primary.connection, primary.connectionID, primary.localAddress, primary.remoteAddress, packet, "qqt_adventure_balance_refresh") {
				return fmt.Errorf("adventure balance refresh was not queued")
			}
			server.sendAdventureProgressToSession(primary, uin, profile.GameInfo.ExtPoint, false)
			return nil
		})
	}
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "adventure_balance_refresh_failed", ConnectionID: primary.connectionID,
			AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
	}
}
