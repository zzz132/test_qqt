package probe

import (
	"context"
	"fmt"
	"qqtang/internal/game/contests"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Use the durable profile at first GAME_BEGIN, then freeze the exact wire row
// for the entire run. Changes through other connections cannot raise it later.
func (server *Server) contestCombatPoints(session *connectionSession, participant match.AdventureParticipant, profile game.PlayerProfile) (uint32, error) {
	if run := server.contest(session.CurrentGameID); run != nil && run.kind == contests.LowTier {
		run.mu.Lock()
		defer run.mu.Unlock()
		if run.uin != session.UIN || participant.PlayerID != profile.PlayerID || run.result.CombatTier == nil || run.roomID != session.RoomID || participant.RoleID != run.result.CombatRole {
			run.complete = false
			return 0, fmt.Errorf("invalid low-tier participant")
		}
		fresh, err := server.playerStore.Load(context.Background(), session.UIN)
		if err != nil {
			return 0, err
		}
		actual := game.AdventureRankForPoints(fresh.GameInfo.ExtPoint).Level
		if game.AdventureStatsForLevel(actual).HP < run.result.CombatHP {
			run.complete = false
			return 0, fmt.Errorf("低档赛事档位已超过当前解锁上限，本次记录无效")
		}
		return run.result.CombatPoints, nil
	}
	plan := server.contestPlanForRoom(session.RoomID)
	if plan == nil || plan.Kind != contests.LowTier {
		return game.AdventureCombatClientPoints(participant.ExtPoint, profile.AdventureTierOverride), nil
	}
	if plan.UIN != session.UIN || profile.PlayerID != participant.PlayerID || server.playerStore == nil {
		return 0, fmt.Errorf("invalid low-tier owner")
	}
	fresh, err := server.playerStore.Load(context.Background(), session.UIN)
	if err != nil {
		return 0, err
	}
	// The lesser real value protects both a stale participant and a stale saved
	// profile. The user's preference is never treated as an unlocked attribute.
	points := game.AdventureCombatPoints(min(participant.ExtPoint, fresh.GameInfo.ExtPoint), fresh.AdventureTierOverride)
	tier := game.AdventureRankForPoints(points).Level
	wire := game.AdventureClientPoints(points)
	server.contestMu.Lock()
	plan.combatTier, plan.combatPoints, plan.combatHP = &tier, wire, game.AdventureStatsForLevel(tier).HP
	plan.combatRole = participant.RoleID
	server.contestMu.Unlock()
	return wire, nil
}

// Auxiliary login connections may not have CurrentGameID set. Consult the
// server-owned runs by account rather than trusting that connection's fields.
// A contest that has already entered finalization is no longer a *playing*
// scene. Deferred archive persistence may still hold accountContestActive,
// which is a stronger guard used for prize and inventory operations. Rank
// selection only needs the active-scene guard: it can recover after a quit or
// loss without waiting for the archive's eventual retry.
func (server *Server) accountContestRunning(uin uint32) bool {
	if server == nil || uin == 0 {
		return false
	}
	// A process that stayed up across a maintenance/restart boundary may still
	// hold a runtime whose durable run already finished or whose World scene
	// disappeared. Reconcile before answering; live World scenes are preserved.
	server.reconcileContestRuntimeForAccount(uin)
	server.contestMu.Lock()
	defer server.contestMu.Unlock()
	for _, r := range server.contestRuns {
		if r.uin != uin {
			continue
		}
		r.mu.Lock()
		running := !r.finished && r.finishingAt.IsZero()
		r.mu.Unlock()
		if running {
			return true
		}
	}
	return false
}

func (server *Server) accountContestActive(uin uint32) bool {
	if uin == 0 {
		return false
	}
	// Pet, inventory, farm and tier guards all pass through here. Healing the
	// stale runtime here repairs every account lock without a second API or a
	// GM-only path. A live World scene is never finalized by the reconcile.
	server.reconcileContestRuntimeForAccount(uin)
	server.contestMu.Lock()
	defer server.contestMu.Unlock()
	for _, run := range server.contestRuns {
		if run.uin == uin {
			run.mu.Lock()
			active := !run.finished
			run.mu.Unlock()
			if active {
				return true
			}
		}
	}
	return false
}

func (server *Server) validateContestItemEvent(session *connectionSession, schema uint16) error {
	switch schema {
	// World pickup (GET_ITEM), player bubbles and passive prop triggers are
	// intentionally absent. USE_ITEM is pressing a collected item's hotkey.
	case game.RequestUseItem, game.NotifyPlayerUseItem, game.RequestPreparedUseProp, game.NotifyPreparedUseProp:
		if session != nil && server.accountContestActive(session.UIN) {
			return fmt.Errorf("赛事内禁止主动使用道具")
		}
	}
	return nil
}
