package probe

import (
	"context"
	"fmt"
	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"strconv"
	"strings"
	"sync"
	"time"
)

func (server *Server) freezePickupCaps(battle *match.CompetitiveBattle) error {
	caps := make(map[uint16]match.PickupCaps)
	policy, ok := battle.ExperiencePolicy()
	if !ok {
		return fmt.Errorf("pickup caps require frozen XP policy")
	}
	bucket := persistence.CompetitiveExperienceBucketOrdinary
	if policy.Featured {
		bucket = persistence.CompetitiveExperienceBucketFeatured
	} else if battle.Objective() == match.CompetitiveObjectiveBoss {
		bucket = persistence.CompetitiveExperienceBucketBoss
	}
	award := persistence.CompetitiveExperienceAward{At: policy.At, Bucket: bucket, Limit: policy.DailyLimit, Uncapped: policy.Uncapped}
	for _, p := range battle.Participants() {
		if p.Source != match.CompetitiveParticipantHuman || p.UIN == 0 || server.playerStore == nil {
			continue
		}
		money, err := server.playerStore.DailyMoneyEarned(context.Background(), p.UIN, moneyreward.Day(policy.At))
		if err != nil {
			return fmt.Errorf("read start coin quota: %w", err)
		}
		remaining, err := server.playerStore.HasCompetitiveExperienceAllowance(context.Background(), p.UIN, award)
		if err != nil {
			return fmt.Errorf("read start XP quota: %w", err)
		}
		limit := uint32(competitiveDailyMoneyCap)
		if policy.Money != nil {
			limit = policy.Money.DailyLimit
		}
		if money >= limit {
			caps[p.PlayerID] |= match.PickupCapMoney
		}
		if !remaining {
			caps[p.PlayerID] |= match.PickupCapExperience
		}
	}
	battle.PinPickupCaps(caps)
	return nil
}

func (server *Server) pickupCapsPrefix(gameID uint32, template []byte) []byte {
	battle, err := server.competitiveBattle(gameID)
	if err != nil {
		return nil
	}
	var rows []string
	for _, p := range battle.Participants() {
		// AI may have NPC-range IDs (20000+); only room humans need masks.
		if p.Source != match.CompetitiveParticipantHuman || p.PlayerID == 0 || p.PlayerID > 8 {
			continue
		}
		rows = append(rows, fmt.Sprintf("%d,%d", p.PlayerID, battle.PickupCaps(p.PlayerID)))
	}
	packet, _ := game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_PICKUP_CAPS|1|%d|%s", gameID, strings.Join(rows, ";")))
	return packet
}

type pickupNoticeLimiter struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (l *pickupNoticeLimiter) allow(key string, at time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if previous, ok := l.last[key]; ok && at.Sub(previous) < 5*time.Second {
		return false
	}
	if l.last == nil {
		l.last = map[string]time.Time{}
	}
	l.last[key] = at
	return true
}

// All room members, including the picker. Bind queued messages to this round
// and this connection's room epoch so an old notice cannot leak after rejoin.
func (server *Server) notifyPickupCap(session *connectionSession, r *activityRound, kind string, at time.Time) {
	if session == nil || r == nil || session.RoomID != r.roomID || session.CurrentGameID != r.matchID {
		return
	}
	if !r.capNotices.allow(fmt.Sprintf("%d:%s", session.UIN, kind), at) {
		return
	}
	message := fmt.Sprintf("玩家%s：%s已达到今日获取上限，无法拾取。", session.Profile.Nickname, kind)
	start := server.captureMatchStartDelivery(session)
	start.broadcast(server, 0, "qqt_pickup_daily_cap", func(peer *connectionSession, template []byte) ([]byte, error) {
		return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: uint16(peer.livePlayerID.Load()), Content: message})
	})
}

func (server *Server) handlePickupCapCommand(session *connectionSession, response []byte, args []string) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_pickup_cap_ignored"}
	if session == nil || len(args) != 4 {
		return result
	}
	values := make([]uint64, 3)
	for i, a := range args[1:] {
		v, err := strconv.ParseUint(a, 10, 32)
		if err != nil {
			return result
		}
		values[i] = v
	}
	if values[0] == 0 || values[0] != uint64(session.CurrentGameID) || values[1] != uint64(session.Profile.PlayerID) {
		return result
	}
	battle, err := server.competitiveBattle(session.CurrentGameID)
	if err != nil || !battle.PickupCaps(session.Profile.PlayerID).Blocks(uint32(values[2])) {
		return result
	}
	r := server.activityRound(session.CurrentGameID)
	if r == nil || r.humans[session.Profile.PlayerID] != session.UIN {
		return result
	}
	reward, _ := sceneelement.NativeReward(sceneelement.ID(values[2]))
	kind := "积分"
	if reward.Kind == sceneelement.RewardMatchSugar {
		kind = "糖币"
	}
	server.notifyPickupCap(session, r, kind, time.Now())
	result.result = "qqt_pickup_cap_blocked"
	return result
}
