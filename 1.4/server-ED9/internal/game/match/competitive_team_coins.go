package match

import (
	"fmt"
	"sort"

	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
)

func (battle *CompetitiveBattle) configureDirectCoins(config CompetitiveRuleConfig) error {
	if !config.TeamCoinsDirect {
		return nil
	}
	// A final single recipient must still have a representable uint32 share.
	// Keep raw pools and event receipts unscaled; multiply only at the freeze.
	potential := uint64(config.TeamCoinPool)
	if potential > uint64(^uint32(0))/uint64(moneyreward.DirectCoinMultiplier) {
		return fmt.Errorf("direct coin pool overflow after settlement multiplier")
	}
	battle.teamBossCoinPools = make(map[uint16]uint32, len(config.BossCoinPools))
	for id, value := range config.BossCoinPools {
		if _, ok := battle.bossAlive[id]; !ok || id == 0 {
			return fmt.Errorf("direct coin pool references unregistered Boss %d", id)
		}
		potential += uint64(value)
		if potential > uint64(^uint32(0))/uint64(moneyreward.DirectCoinMultiplier) {
			return fmt.Errorf("direct coin pool overflow")
		}
		battle.teamBossCoinPools[id] = value
	}
	battle.teamCoinsDirect = true
	battle.teamCoinPool = config.TeamCoinPool
	battle.teamCoinPotential = uint32(potential)
	battle.teamBossCoinPending = make(map[uint16]uint32)
	battle.teamBossCoinEvents = make(map[uint16]map[string]uint32)
	return nil
}

func (battle *CompetitiveBattle) TeamCoinsDirect() bool {
	if battle == nil {
		return false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.teamCoinsDirect
}

// RecordBossCoinEvent escrows one server-calculated Boss coin event. Only that
// entity's real death redeems it; failure/timeout cannot award pending hit money.
// Call after native authority/HP validation, before its lethal callback. Keys
// identify real events across both transports; amounts never come from client
// money fields. Do not configure the same amount again in BossCoinPools.
func (battle *CompetitiveBattle) RecordBossCoinEvent(boss uint16, eventKey string, amount uint32) (bool, error) {
	if battle == nil {
		return false, fmt.Errorf("competitive battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.recordBossCoinEventLocked(boss, eventKey, amount)
}

// Internal producers holding battle.mu use this form before their kill or
// victory callback invokes resolution and freezes recipient membership.
func (battle *CompetitiveBattle) recordBossCoinEventLocked(boss uint16, eventKey string, amount uint32) (bool, error) {
	if !battle.teamCoinsDirect {
		return false, nil
	}
	if eventKey == "" || len(eventKey) > 256 {
		return false, fmt.Errorf("invalid direct coin event identity")
	}
	alive, registered := battle.bossAlive[boss]
	if boss == 0 || !registered {
		return false, fmt.Errorf("coin event references unregistered Boss %d", boss)
	}
	events := battle.teamBossCoinEvents[boss]
	if previous, exists := events[eventKey]; exists {
		if previous != amount {
			return false, fmt.Errorf("direct coin event amount conflict")
		}
		return false, nil
	}
	if !alive || battle.concluded || battle.teamCoinFrozen {
		return false, fmt.Errorf("direct coin event arrived after conclusion")
	}
	if amount == 0 {
		return false, nil
	}
	// Native protection periods bound real damage well below this count even
	// in a long round. Keep an explicit per-entity receipt memory bound too.
	if len(events) >= 4096 {
		return false, fmt.Errorf("Boss coin event receipt limit reached")
	}
	if uint64(battle.teamCoinPotential)+uint64(amount) > uint64(^uint32(0))/uint64(moneyreward.DirectCoinMultiplier) {
		return false, fmt.Errorf("direct coin pool overflow")
	}
	battle.teamCoinPotential += amount
	battle.teamBossCoinPending[boss] += amount
	if events == nil {
		events = make(map[string]uint32)
		battle.teamBossCoinEvents[boss] = events
	}
	events[eventKey] = amount
	return true, nil
}

func (battle *CompetitiveBattle) freezeDirectCoinSharesLocked() {
	if !battle.teamCoinsDirect || !battle.concluded || battle.teamCoinFrozen {
		return
	}
	battle.teamCoinFrozen = true
	battle.teamCoinShares = make(map[uint16]uint32)
	players := append([]CompetitiveParticipant(nil), battle.participants...)
	sort.Slice(players, func(i, j int) bool { return players[i].PlayerID < players[j].PlayerID })
	seen := make(map[uint32]bool)
	ids := make([]uint16, 0, len(players))
	for _, p := range players {
		if p.UIN == 0 || p.Source != CompetitiveParticipantHuman || !game.IsHumanPlayerID(p.PlayerID) || battle.departed[p.PlayerID] || seen[p.UIN] {
			continue
		}
		seen[p.UIN] = true
		ids = append(ids, p.PlayerID)
	}
	if len(ids) == 0 {
		return
	}
	// Scale the whole verified room pool once before division, so integer
	// remainders follow the same stable slot order rather than doubling old
	// rounded personal shares. Frozen/replayed receipts are never rescaled.
	total := uint64(battle.teamCoinPool) * uint64(moneyreward.DirectCoinMultiplier)
	base, remainder := uint32(total/uint64(len(ids))), uint32(total%uint64(len(ids)))
	for index, id := range ids {
		share := base
		if uint32(index) < remainder {
			share++
		}
		battle.teamCoinShares[id] = share
	}
}

// DirectCoinShares is an immutable diagnostic view, empty until authoritative
// conclusion. Currency application should use DirectCoinShare's account check.
func (battle *CompetitiveBattle) DirectCoinShares() map[uint16]uint32 {
	if battle == nil {
		return nil
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	battle.freezeDirectCoinSharesLocked()
	result := make(map[uint16]uint32, len(battle.teamCoinShares))
	for id, share := range battle.teamCoinShares {
		result[id] = share
	}
	return result
}

// DirectCoinShare is separate from SceneRewards so equipment/pet multipliers
// cannot inflate the equal share. The original authenticated account must still
// match its slot. Membership was frozen at conclusion, before later departures.
func (battle *CompetitiveBattle) DirectCoinShare(playerID uint16, uin uint32) uint32 {
	if battle == nil || uin == 0 {
		return 0
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	participant, ok := battle.participantByID[playerID]
	if !ok || participant.UIN != uin {
		return 0
	}
	battle.freezeDirectCoinSharesLocked()
	return battle.teamCoinShares[playerID]
}
