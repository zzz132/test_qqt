package probe

import (
	"context"
	"fmt"
	"strconv"

	"qqtang/internal/protocol/game"
)

const adventureTierPrefix = "QQT_ADVENTURE_TIER|"

// sync is sent only after the client's native state receiver reports ready.
// Read both records from one durable snapshot, including balances below Lv30.
func (server *Server) adventureTierSnapshot(session *connectionSession) (string, int64) {
	players, err := server.players()
	if err != nil {
		return adventureTierRecord(session.UIN, session.Profile, 4), session.Profile.GameInfo.ExtPoint
	}
	profile, err := players.Load(context.Background(), session.UIN)
	if err != nil {
		return adventureTierRecord(session.UIN, session.Profile, 5), session.Profile.GameInfo.ExtPoint
	}
	return adventureTierRecord(session.UIN, profile, 0), profile.GameInfo.ExtPoint
}

// Codes: 0=status, 1=saved, 2=match active, 3=bad command, 4=unavailable,
// 5=save/read failure, 6=tier not unlocked. Every record is private to its
// authenticated owner; actual courage is never replaced by the selected tier.
func adventureTierRecord(uin uint32, profile game.PlayerProfile, code int) string {
	selected := -1
	if profile.AdventureTierOverride != nil {
		selected = int(*profile.AdventureTierOverride)
	}
	actual := game.AdventureRankForPoints(profile.GameInfo.ExtPoint).Level
	effective := game.AdventureRankForPoints(game.AdventureCombatPoints(profile.GameInfo.ExtPoint, profile.AdventureTierOverride)).Level
	return fmt.Sprintf("%s%d|%d|%d|%d|%d", adventureTierPrefix, uin, selected, actual, effective, code)
}

func (server *Server) executeAdventureTierCommand(session *connectionSession, args []string) string {
	if session == nil || session.UIN == 0 {
		return adventureTierRecord(0, game.DefaultPlayerProfile(), 4)
	}
	result := func(code int) string { return adventureTierRecord(session.UIN, session.Profile, code) }
	if len(args) != 2 {
		return result(3)
	}
	status := args[1] == "status"
	var selected *byte
	if !status && args[1] != "off" {
		level, err := strconv.ParseUint(args[1], 10, 8)
		if err != nil || level > game.MaxAdventureLevel {
			return result(3)
		}
		value := byte(level)
		selected = &value
	}
	if !status {
		// A reconnect or a long-lived process may still carry a cached game ID
		// after the World has returned the account to idle/preparing. Reconcile
		// only that cached projection first; a real match or pending start is
		// preserved and the gate stays closed. The player does not need to touch
		// pets or another feature to repair the stale tier entry.
		server.reconcileContestSessionProjection(session)
		if session.CurrentGameID != 0 || server.accountContestRunning(session.UIN) {
			return result(2)
		}
	}
	players, err := server.players()
	if err != nil {
		return result(4)
	}
	if status {
		profile, loadErr := players.Load(context.Background(), session.UIN)
		if loadErr != nil {
			return result(5)
		}
		return adventureTierRecord(session.UIN, profile, 0)
	}
	locked := false
	profile, err := players.UpdateProfile(context.Background(), session.UIN, func(profile *game.PlayerProfile) error {
		actual := game.AdventureRankForPoints(profile.GameInfo.ExtPoint).Level
		if selected != nil && game.AdventureStatsForLevel(*selected).HP > game.AdventureStatsForLevel(actual).HP {
			locked = true
			return fmt.Errorf("adventure tier %d exceeds unlocked tier %d", *selected, actual)
		}
		profile.AdventureTierOverride = selected
		return nil
	})
	if err != nil {
		if locked {
			// Return the durable current state, not an older session snapshot.
			if current, loadErr := players.Load(context.Background(), session.UIN); loadErr == nil {
				return adventureTierRecord(session.UIN, current, 6)
			}
		}
		return result(5)
	}
	session.replaceProfile(profile)
	server.syncPrimarySessionProfile(session, session.UIN, profile)
	return adventureTierRecord(session.UIN, profile, 1)
}
