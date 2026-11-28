package probe

import (
	"fmt"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/server/application"
)

const (
	spectatorRewardHeartbeatLease = 3 * time.Second
	spectatorRewardProofInterval  = 20 * time.Second
	spectatorRewardProofLifetime  = 30 * time.Second
)

func (server *Server) matchRewardAvailability(gameID uint32, playerID uint16) *match.RewardAvailability {
	server.battleMu.RLock()
	adventure, competitive := server.battles[gameID], server.competitiveBattles[gameID]
	server.battleMu.RUnlock()
	if adventure != nil {
		return adventure.RewardAvailability(playerID)
	}
	if competitive != nil {
		return competitive.RewardAvailability(playerID)
	}
	return nil
}

func rewardProofDue(g *spectatorScreenGrant, now time.Time) bool {
	return g.rewardAvailability != nil && (!g.rewardAvailability.Allows(now) || g.rewardProofAt.IsZero() ||
		!g.rewardAvailability.ProofCurrent(g.rewardProofAt) || now.Sub(g.rewardProofAt) >= spectatorRewardProofInterval)
}

// A ticket or a heartbeat alone is not a rendering proof. Demand one valid
// battle JPEG on entry/recovery and at low frequency even without viewers.
// Never send these probes to other players or persist the pictures.
func refreshSpectatorRewards(g *spectatorScreenGrant, now time.Time) {
	if g.rewardAvailability == nil {
		return
	}
	if g.rewardProofAt.IsZero() || now.Sub(g.rewardProofAt) >= spectatorRewardProofLifetime ||
		(!g.rewardAvailability.Allows(now) && now.Sub(g.rewardProofAt) >= spectatorRewardHeartbeatLease) ||
		!g.rewardAvailability.ProofCurrent(g.rewardProofAt) {
		g.rewardAvailability.Suspend(now)
		g.rewardProofAt = time.Time{}
		return
	}
	until := now.Add(spectatorRewardHeartbeatLease)
	if deadline := g.rewardProofAt.Add(spectatorRewardProofLifetime); deadline.Before(until) {
		until = deadline
	}
	g.rewardAvailability.RefreshProof(now, until, g.rewardProofAt)
}

func (server *Server) observableCompetitivePoints(session *connectionSession, points uint32) uint32 {
	if !server.spectatorRewardChecksEnabled() || session == nil {
		return points
	}
	battle, err := server.competitiveRewardBattle(session)
	if err != nil {
		return 0
	}
	return battle.ObservableRewardPoints(session.Profile.PlayerID, points, competitiveKillPoints, competitiveRescuePoints, competitiveActionCountCap)
}

func (server *Server) observablePetRound(session *connectionSession, round application.PetRoundSettlement) application.PetRoundSettlement {
	if !server.spectatorRewardChecksEnabled() || session == nil {
		return round
	}
	if frozen := session.departureRewardContext; frozen != nil {
		round.ObservableElapsedMS = frozen.observableElapsedMS
		return round
	}
	zero := uint32(0)
	round.ObservableElapsedMS = &zero
	if battle, err := server.adventureBattle(session.CurrentGameID); err == nil {
		if elapsed := battle.ObservableRewardElapsedMS(session.Profile.PlayerID); elapsed != nil {
			round.ObservableElapsedMS = elapsed
		}
	} else if battle, err := server.competitiveBattle(session.CurrentGameID); err == nil {
		if elapsed := battle.ObservableRewardElapsedMS(session.Profile.PlayerID); elapsed != nil {
			round.ObservableElapsedMS = elapsed
		}
	}
	server.log(logEvent{Level: "info", Event: "spectator_reward_eligibility_projection",
		AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(session.RoomID), GameID: session.CurrentGameID,
		Result: fmt.Sprintf("observable_ms_%d", *round.ObservableElapsedMS)})
	return round
}
