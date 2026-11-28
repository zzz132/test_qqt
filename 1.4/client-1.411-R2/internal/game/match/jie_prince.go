package match

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/protocol/game"
)

const jiePrinceID = "jie_prince"

type JiePrinceSkill uint8

const (
	JiePrinceGlueVolley JiePrinceSkill = iota
	JiePrinceDartVolley
	JiePrinceReverse
	JiePrinceSmoke
	JiePrinceGlueLock
	JiePrinceBubbleLock
	jiePrinceSkillCount
)

var jiePrincePeriods = [jiePrinceSkillCount]time.Duration{
	JiePrinceGlueVolley: 15 * time.Second,
	JiePrinceDartVolley: 30 * time.Second,
	JiePrinceReverse:    20 * time.Second,
	JiePrinceSmoke:      20 * time.Second,
	JiePrinceGlueLock:   20 * time.Second,
	JiePrinceBubbleLock: 20 * time.Second,
}

const (
	jiePrinceEffectDuration = 5 * time.Second
	jiePrincePhaseFirstCast = princeSkillWarningLead
)

type JiePrinceCast struct {
	Skill      JiePrinceSkill
	TargetID   uint16 // Zero for untargeted skills and lock casts that only drop supplies.
	EarlyForks bool
}

type jiePrinceRewardPlacement struct {
	tick        uint32
	items       []game.NPCSkillItem
	rewardCount int
}

type jiePrinceRound struct {
	hp              uint8
	started         time.Time
	startTick       uint32
	lastHitTick     uint32
	nextCast        [jiePrinceSkillCount]time.Time
	warned          [jiePrinceSkillCount]time.Time
	hitGuardUntil   time.Time
	cycleGuardUntil time.Time
	claimedOrders   map[uint16]bool
	trapReportedAt  map[uint16]uint32
	slowLockCast    bool
	placements      [game.JiePrincePlacementCount]princePlacement
	placementTicks  [game.JiePrincePlacementCount]uint32
	rewards         [game.JiePrinceRewardCount]jiePrinceRewardPlacement
}

// OfferJiePrinceRewards keeps equipment in the victory batch for its existing
// placement flow. The owner only selects cells for the ordinary rewards.
func (battle *CompetitiveBattle) OfferJiePrinceRewards(index uint16, tick uint32, items []game.NPCSkillItem) []game.NPCSkillItem {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.jiePrince == nil || (index == 0) != battle.bossVictoryGrace {
		return nil
	}
	count := len(items)
	if index == 0 {
		count = slices.IndexFunc(items, func(item game.NPCSkillItem) bool {
			return item.SceneID != uint32(sceneelement.Experience50) &&
				item.SceneID != uint32(sceneelement.SugarCoin100) &&
				item.SceneID != game.GeneralOrderItemID
		})
		if count < 0 {
			count = len(items)
		}
	}
	battle.jiePrince.rewards[index] = jiePrinceRewardPlacement{tick, slices.Clone(items), count}
	return items[:count]
}

func (battle *CompetitiveBattle) ConfirmJiePrinceRewards(reporter, index uint16, tick uint32, items []game.NPCSkillItem) []game.NPCSkillItem {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.jiePrince == nil || reporter != battle.arbitratorID ||
		(index == 0) != battle.bossVictoryGrace || (index != 0 && battle.concluded) {
		return nil
	}
	offer := &battle.jiePrince.rewards[index]
	if offer.tick != tick || offer.rewardCount == 0 || len(items) != offer.rewardCount {
		return nil
	}
	for i, item := range items {
		if item.SceneID != offer.items[i].SceneID {
			return nil
		}
	}
	placed := offer.items
	copy(placed, items)
	*offer = jiePrinceRewardPlacement{}
	return placed
}

func (battle *CompetitiveBattle) RegisterJiePrincePlacement(index int, tick uint32, items []game.NPCSkillItem, now time.Time) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if round := battle.jiePrince; round != nil && !battle.concluded && !battle.bossVictoryGrace {
		round.placementTicks[index] = tick
		round.placements[index] = newPrincePlacement(items, now.Add(10*time.Second))
	}
}

func (battle *CompetitiveBattle) ResolveJiePrincePlacement(reporter uint16, index int, tick uint32, items []game.NPCSkillItem, now time.Time) bool {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	round := battle.jiePrince
	if round == nil || battle.concluded || battle.bossVictoryGrace || reporter != battle.arbitratorID || round.placementTicks[index] != tick {
		return false
	}
	placement := &round.placements[index]
	limits := [...]int{5, 5, 1, 2}
	return now.Before(placement.until) && placement.confirm(items, tick, limits[index])
}

// StartJiePrinceClock anchors the two always-on skills to the start of play.
// The round owns the clock, so changing the native arbitrator cannot reset it.
func (battle *CompetitiveBattle) StartJiePrinceClock(now time.Time, tick uint32) bool {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.bossID != jiePrinceID || battle.jiePrince != nil || battle.concluded {
		return false
	}
	round := &jiePrinceRound{
		hp: 5, started: now, startTick: tick,
		claimedOrders: make(map[uint16]bool), trapReportedAt: make(map[uint16]uint32),
	}
	round.nextCast[JiePrinceGlueVolley] = now.Add(jiePrincePeriods[JiePrinceGlueVolley])
	round.nextCast[JiePrinceDartVolley] = now.Add(jiePrincePeriods[JiePrinceDartVolley])
	battle.jiePrince = round
	return true
}

// RecordJiePrinceHit accepts the native post-hit HP, never the legacy 0x10F4
// damage scalar. Only the current arbitrator can report one new lost HP.
// The terminal hit goes through RecordCompetitiveBossDeathEvent.
func (battle *CompetitiveBattle) RecordJiePrinceHit(reporter, boss uint16, hp uint8, tick uint32, received time.Time) bool {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	round := battle.jiePrince
	if round == nil || battle.concluded || reporter != battle.arbitratorID || !battle.bossAlive[boss] ||
		hp == 0 || int(hp)+1 != int(round.hp) {
		return false
	}
	delta := int32(tick - round.startTick)
	now := round.started.Add(time.Duration(delta) * time.Millisecond)
	if delta < 0 || now.After(received.Add(2*time.Second)) ||
		(round.hp != 5 && int32(tick-round.lastHitTick) < int32(jiePrinceEffectDuration/time.Millisecond)) {
		return false
	}
	if battle.teamCoinsDirect {
		if _, err := battle.recordBossCoinEventLocked(boss, fmt.Sprintf("jie-hit:%d:%d", boss, hp), 100); err != nil {
			return false
		}
	}
	// Periodic protection is enforced before the native client subtracts HP.
	// A hit accepted there just before the broadcast must still be accepted
	// if its reliable report crosses the scheduled cast on the network.
	round.hp = hp
	round.lastHitTick = tick
	round.hitGuardUntil = now.Add(jiePrinceEffectDuration)
	// Each HP stage owns one skill. Switching stages cancels the previous
	// stage's next cast, while the two common loops keep their original clocks.
	for phase := JiePrinceReverse; phase < jiePrinceSkillCount; phase++ {
		round.nextCast[phase] = time.Time{}
	}
	skill := JiePrinceReverse + JiePrinceSkill(4-hp)
	// A slow scene clock can put the reconstructed hit time in the past.
	// Give the new phase its full lead time from the confirmed hit.
	round.nextCast[skill] = received.Add(jiePrincePhaseFirstCast)
	if battle.bossSceneItems[boss] == nil {
		battle.bossSceneItems[boss] = make(map[uint32]uint32)
	}
	for _, id := range []uint32{uint32(sceneelement.Experience50), uint32(sceneelement.SugarCoin100)} {
		if battle.teamCoinsDirect && id == uint32(sceneelement.SugarCoin100) {
			continue
		}
		battle.bossSceneItems[boss][id]++
		battle.bossSceneItemCapacity[id]++
	}
	return true
}

func (round *jiePrinceRound) guardUntil() time.Time {
	if round.hitGuardUntil.After(round.cycleGuardUntil) {
		return round.hitGuardUntil
	}
	return round.cycleGuardUntil
}

// RecordJiePrinceTrapState mirrors the local actor state, including a Boss lock
// and releases such as the fork that do not use teammate rescue events.
func (battle *CompetitiveBattle) RecordJiePrinceTrapState(playerID uint16, tick uint32, trapped bool) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	round := battle.jiePrince
	if round == nil || battle.concluded || !battle.alive[playerID] || battle.departed[playerID] {
		return
	}
	if last, ok := round.trapReportedAt[playerID]; ok && int32(tick-last) < 0 {
		return
	}
	round.trapReportedAt[playerID] = tick
	battle.trapped[playerID] = trapped
	battle.pendingDeath[playerID] = false
}

// PollJiePrinceCasts consumes due casts once for the match. If dispatch is
// delayed, each skill fires once and resumes its normal interval.
func (battle *CompetitiveBattle) PollJiePrinceCasts(now time.Time) ([]JiePrinceCast, []game.NPCUseSkillEvent) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	round := battle.jiePrince
	if round == nil || battle.concluded || battle.bossVictoryGrace {
		return nil, nil
	}
	var casts []JiePrinceCast
	var warnings []game.NPCUseSkillEvent
	for skill, due := range round.nextCast {
		if JiePrinceSkill(skill) != JiePrinceGlueVolley {
			warnings = pollPrinceSkillWarning(warnings, &round.warned[skill], now, due, round.started, round.startTick, uint16(skill))
		}
		if due.IsZero() || now.Before(due) {
			continue
		}
		round.warned[skill] = time.Time{}
		cast := JiePrinceCast{Skill: JiePrinceSkill(skill)}
		round.nextCast[skill] = now.Add(jiePrincePeriods[skill])
		switch cast.Skill {
		case JiePrinceDartVolley:
			round.cycleGuardUntil = now.Add(jiePrinceEffectDuration)
		case JiePrinceGlueLock, JiePrinceBubbleLock:
			var targets []uint16
			hasLivingPlayer := false
			for _, player := range battle.participants {
				id := player.PlayerID
				if battle.alive[id] && !battle.departed[id] {
					hasLivingPlayer = true
					if !battle.trapped[id] {
						targets = append(targets, id)
					}
				}
			}
			if !hasLivingPlayer {
				continue
			}
			if cast.Skill == JiePrinceGlueLock && !round.slowLockCast {
				cast.EarlyForks = true
				round.slowLockCast = true
			}
			if len(targets) != 0 {
				cast.TargetID = targets[rand.IntN(len(targets))]
			}
		}
		casts = append(casts, cast)
	}
	return casts, warnings
}

func (battle *CompetitiveBattle) jiePrinceDeathQuotaLocked() map[uint32]uint32 {
	var count uint32
	for _, player := range battle.participants {
		if !battle.departed[player.PlayerID] {
			count++
		}
	}
	quota := map[uint32]uint32{
		uint32(sceneelement.Experience50): count * 2,
		uint32(sceneelement.SugarCoin100): count * 2,
		game.GeneralOrderItemID:           count,
	}
	if battle.teamCoinsDirect {
		delete(quota, uint32(sceneelement.SugarCoin100))
	}
	quota[battle.princeEquipmentLocked()] = 1
	return quota
}

func (battle *CompetitiveBattle) validateJiePrinceDeathLocked(boss uint16, items []uint32) error {
	if battle.jiePrince == nil || battle.jiePrince.hp != 1 {
		return fmt.Errorf("Jie Prince death is missing confirmed preceding hits")
	}
	remaining := battle.jiePrinceDeathQuotaLocked()
	for _, id := range items {
		if remaining[id] == 0 {
			return fmt.Errorf("unexpected Jie Prince death pickup %d", id)
		}
		remaining[id]--
	}
	for id, count := range remaining {
		if count != 0 {
			return fmt.Errorf("Jie Prince death is missing %d pickups of item %d", count, id)
		}
	}
	if battle.teamCoinsDirect {
		var count uint32
		for _, p := range battle.participants {
			if !battle.departed[p.PlayerID] {
				count++
			}
		}
		if _, err := battle.recordBossCoinEventLocked(boss, "jie-victory", count*2*100); err != nil {
			return err
		}
	}
	return nil
}

// RecordJiePrinceVictory computes the terminal pool and commits the native
// victory together. A departure cannot change the roster between the two.
// The caller supplies distinct playable cells, in placement order.
func (battle *CompetitiveBattle) RecordJiePrinceVictory(reporter, boss uint16, tick uint32, cells []game.GameItem) (CompetitiveResolution, []game.GameItem, error) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.bossID != jiePrinceID || battle.arbitratorID != reporter || !battle.bossAlive[boss] {
		if battle.bossID == jiePrinceID && battle.concluded {
			return battle.resolution(false), nil, nil
		}
		return CompetitiveResolution{}, nil, fmt.Errorf("invalid Jie Prince victory reporter or entity")
	}
	if battle.jiePrince == nil || battle.jiePrince.hp != 1 ||
		int32(tick-battle.jiePrince.lastHitTick) < int32(jiePrinceEffectDuration/time.Millisecond) {
		return CompetitiveResolution{}, nil, fmt.Errorf("Jie Prince victory occurred before the last hit protection expired")
	}
	quota := battle.jiePrinceDeathQuotaLocked()
	var items []game.GameItem
	var ids []uint32
	for _, id := range []uint32{uint32(sceneelement.Experience50), uint32(sceneelement.SugarCoin100), game.GeneralOrderItemID, battle.princeEquipmentLocked()} {
		for range quota[id] {
			if len(items) >= len(cells) {
				return CompetitiveResolution{}, nil, fmt.Errorf("Jie Prince victory has too few drop cells")
			}
			item := cells[len(items)]
			item.ItemID = id
			items = append(items, item)
			ids = append(ids, id)
		}
	}
	resolution, err := battle.recordCompetitiveBossDeathEventLocked(boss, tick, ids)
	if err != nil || !resolution.NewlyConcluded {
		return resolution, nil, err
	}
	return resolution, items, nil
}
