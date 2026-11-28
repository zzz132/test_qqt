package match

import (
	"fmt"
	"slices"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/protocol/game"
)

const GoldenPrinceID = "golden_prince"

type GoldenPrinceSkill uint8

const (
	GoldenGlue GoldenPrinceSkill = iota
	GoldenQuestion
	GoldenBlood
	GoldenDart
	GoldenInvisible
	GoldenNet
	goldenSkillCount
)

var goldenPeriods = [goldenSkillCount]time.Duration{15 * time.Second, 20 * time.Second, 20 * time.Second, 20 * time.Second, 20 * time.Second, 15 * time.Second}

const goldenGuard = 5 * time.Second

type GoldenPrinceCast struct {
	Skill GoldenPrinceSkill
	Tick  uint32
	First bool
}
type goldenBloodKey struct {
	Cast     uint32
	Row, Col byte
}
type princePlacement struct {
	cells         map[game.NPCSkillItem]bool
	until         time.Time
	placed        []game.NPCSkillItem
	confirmedTick uint32
	first         bool
}
type goldenNetWave struct {
	tick  uint32
	items [5]game.NPCSkillItem // cast and origin, followed by four destinations
}
type goldenPrinceRound struct {
	hp, lowest                      uint8
	started                         time.Time
	startTick, lastState            uint32
	lastHitDrops                    []uint32
	stateWasHit                     bool
	next                            [goldenSkillCount]time.Time
	warned                          [goldenSkillCount]time.Time
	firstPending                    [goldenSkillCount]bool
	hitUntil, cycleFrom, cycleUntil time.Time
	blood                           map[goldenBloodKey]time.Time
	pending                         map[[2]uint32]princePlacement
	netCast, netLastTick            uint32
	netCount                        int
	netWaves                        [game.GoldenPrinceNetWaveCount]goldenNetWave
}

func goldenPhase(hp uint8) (GoldenPrinceSkill, bool) {
	switch hp {
	case 10:
		return GoldenQuestion, true
	case 8:
		return GoldenBlood, true
	case 6:
		return GoldenDart, true
	case 5:
		return GoldenInvisible, true
	case 3:
		return GoldenNet, true
	}
	return 0, false
}
func (r *goldenPrinceRound) phase(now time.Time, newLowest bool) {
	for key, placement := range r.pending {
		if GoldenPrinceSkill(key[1]) != GoldenGlue && !placement.first {
			delete(r.pending, key)
		}
	}
	for i := GoldenQuestion; i < goldenSkillCount; i++ {
		if !r.firstPending[i] {
			r.next[i] = time.Time{}
		}
	}
	if s, ok := goldenPhase(r.hp); ok && !r.firstPending[s] {
		r.next[s] = now.Add(goldenPeriods[s])
		if newLowest && s >= GoldenBlood {
			r.firstPending[s] = true
			r.next[s] = now.Add(princeSkillWarningLead)
		}
	}
}
func (r *goldenPrinceRound) eventTime(tick uint32, received time.Time) (time.Time, bool) {
	delta := int32(tick - r.startTick)
	now := r.started.Add(time.Duration(delta) * time.Millisecond)
	return now, delta >= 0 && int32(tick-r.lastState) >= 0 && !now.After(received.Add(2*time.Second))
}
func (b *CompetitiveBattle) StartGoldenPrinceClock(now time.Time, tick uint32) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bossID != GoldenPrinceID || b.goldenPrince != nil || b.concluded {
		return false
	}
	r := &goldenPrinceRound{hp: 10, lowest: 10, started: now, startTick: tick, lastState: tick, blood: make(map[goldenBloodKey]time.Time)}
	r.next[GoldenGlue] = now.Add(goldenPeriods[GoldenGlue])
	r.phase(now.Add(-time.Duration(tick)*time.Millisecond), false)
	b.goldenPrince = r
	return true
}

// GoldenPrinceHitConfirmation is an immutable cut of one accepted hit. The
// original tick and loot remain stable when its acknowledgement is replayed.
type GoldenPrinceHitConfirmation struct {
	HP   uint8
	Tick uint32
	Loot []uint32
}

func (b *CompetitiveBattle) RecordGoldenPrinceHit(reporter, boss uint16, hp uint8, tick uint32, received time.Time) (bool, []uint32) {
	confirmation, ok := b.ConfirmGoldenPrinceHit(reporter, boss, hp, tick, received)
	return ok, confirmation.Loot
}

// ConfirmGoldenPrinceHit commits state and scene inventory under one lock.
func (b *CompetitiveBattle) ConfirmGoldenPrinceHit(reporter, boss uint16, hp uint8, tick uint32, received time.Time) (GoldenPrinceHitConfirmation, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.goldenPrince
	if r == nil || b.concluded || reporter != b.arbitratorID || !b.bossAlive[boss] || hp == 0 || hp > 9 || (hp+1 != r.hp && hp != r.hp) {
		return GoldenPrinceHitConfirmation{}, false
	}
	now, ok := r.eventTime(tick, received)
	if !ok {
		return GoldenPrinceHitConfirmation{}, false
	}
	// If the first state push is lost, the native owner remains one HP behind.
	// Replay the original confirmation without minting inventory, resetting the
	// phase, or granting protection again.
	if hp == r.hp {
		if !r.stateWasHit {
			return GoldenPrinceHitConfirmation{}, false
		}
		return r.hitConfirmation(), true
	}
	if now.Before(r.hitUntil) || !now.Before(r.cycleFrom) && now.Before(r.cycleUntil) {
		return GoldenPrinceHitConfirmation{}, false
	}
	if b.teamCoinsDirect && hp < r.lowest {
		if _, err := b.recordBossCoinEventLocked(boss, fmt.Sprintf("golden-hit:%d:%d", boss, hp), 100); err != nil {
			return GoldenPrinceHitConfirmation{}, false
		}
	}
	r.hp = hp
	r.lastState = tick
	r.stateWasHit = true
	r.hitUntil = now.Add(goldenGuard)
	r.phase(now, hp < r.lowest)
	r.lastHitDrops = nil
	if hp < r.lowest {
		r.lowest = hp
		r.lastHitDrops = []uint32{uint32(sceneelement.Experience100), uint32(sceneelement.SugarCoin100)}
		if b.teamCoinsDirect {
			r.lastHitDrops = r.lastHitDrops[:1]
		}
		// Hit drops are already on the ground; no second reservation transaction.
		for _, id := range r.lastHitDrops {
			b.droppedSceneItems[id]++
			b.bossSceneItemCapacity[id]++
			b.observeRewardFallbackDropLocked(id)
		}
	}
	return r.hitConfirmation(), true
}

func (r *goldenPrinceRound) hitConfirmation() GoldenPrinceHitConfirmation {
	return GoldenPrinceHitConfirmation{HP: r.hp, Tick: r.lastState, Loot: append([]uint32(nil), r.lastHitDrops...)}
}

// GoldenPrinceConfirmedState supplies a read-only diagnostic snapshot.
func (b *CompetitiveBattle) GoldenPrinceConfirmedState() (uint8, uint32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.goldenPrince == nil {
		return 0, 0
	}
	return b.goldenPrince.hp, b.goldenPrince.lastState
}

func (b *CompetitiveBattle) PollGoldenPrinceCasts(now time.Time) ([]GoldenPrinceCast, []game.NPCUseSkillEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.goldenPrince
	if r == nil || b.concluded || b.bossVictoryGrace {
		return nil, nil
	}
	for key, until := range r.blood {
		if !now.Before(until) {
			delete(r.blood, key)
		}
	}
	var casts []GoldenPrinceCast
	var warnings []game.NPCUseSkillEvent
	for s, due := range r.next {
		if GoldenPrinceSkill(s) == GoldenNet && r.netCast != 0 && r.netCount < len(r.netWaves) {
			if !due.IsZero() && now.Add(princeSkillWarningLead).After(due) {
				r.next[s] = now.Add(princeSkillWarningLead)
			}
			continue
		}
		if GoldenPrinceSkill(s) != GoldenGlue {
			warnings = pollPrinceSkillWarning(warnings, &r.warned[s], now, due, r.started, r.startTick, game.GoldenPrinceWarningOffset+uint16(s))
		}
		if due.IsZero() || now.Before(due) {
			continue
		}
		r.warned[s] = time.Time{}
		cast := GoldenPrinceCast{Skill: GoldenPrinceSkill(s), Tick: r.startTick + uint32(now.Sub(r.started)/time.Millisecond), First: r.firstPending[s]}
		r.firstPending[s] = false
		r.next[s] = time.Time{}
		if phase, ok := goldenPhase(r.hp); cast.Skill == GoldenGlue || ok && cast.Skill == phase {
			r.next[s] = now.Add(goldenPeriods[s])
		}
		if cast.Skill == GoldenDart {
			r.cycleFrom = now
			r.cycleUntil = now.Add(goldenGuard)
		}
		if cast.Skill == GoldenNet {
			r.netCast, r.netLastTick, r.netCount = cast.Tick, cast.Tick-250, 0
		}
		casts = append(casts, cast)
	}
	return casts, warnings
}
func (b *CompetitiveBattle) RegisterGoldenPrincePlacement(cast GoldenPrinceCast, items []game.NPCSkillItem) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.goldenPrince
	if r == nil || b.concluded || cast.Skill > GoldenBlood {
		return
	}
	if r.pending == nil {
		r.pending = make(map[[2]uint32]princePlacement)
	}
	until := r.started.Add(time.Duration(int32(cast.Tick-r.startTick))*time.Millisecond + 10*time.Second)
	for key, p := range r.pending {
		if !until.Add(-10 * time.Second).Before(p.until) {
			delete(r.pending, key)
		}
	}
	placement := newPrincePlacement(items, until)
	placement.first = cast.First
	r.pending[[2]uint32{cast.Tick, uint32(cast.Skill)}] = placement
}

func newPrincePlacement(items []game.NPCSkillItem, until time.Time) princePlacement {
	cells := make(map[game.NPCSkillItem]bool, len(items))
	for _, item := range items {
		cells[item] = true
	}
	return princePlacement{cells: cells, until: until}
}

func (p *princePlacement) confirm(items []game.NPCSkillItem, tick uint32, limit int) bool {
	if len(items) == 0 || len(items) > limit {
		return false
	}
	if p.cells == nil {
		return slices.Equal(p.placed, items)
	}
	seen := map[game.NPCSkillItem]bool{}
	for _, item := range items {
		if !p.cells[item] || seen[item] {
			return false
		}
		seen[item] = true
	}
	p.placed, p.cells, p.confirmedTick = slices.Clone(items), nil, tick
	return true
}

// The scene owner selects from the legal terrain pool. The same confirmation
// is replayed on retry, including the original expiry clock for blood bags.
func (b *CompetitiveBattle) ResolveGoldenPrincePlacement(reporter uint16, cast GoldenPrinceCast, items []game.NPCSkillItem, now time.Time) (uint32, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.goldenPrince
	if r == nil || b.concluded || b.bossVictoryGrace || reporter != b.arbitratorID {
		return 0, false
	}
	key := [2]uint32{cast.Tick, uint32(cast.Skill)}
	p, ok := r.pending[key]
	if !ok || !now.Before(p.until) {
		return 0, false
	}
	if phase, has := goldenPhase(r.hp); !p.first && cast.Skill != GoldenGlue && (!has || phase != cast.Skill) {
		delete(r.pending, key)
		return 0, false
	}
	first := p.cells != nil
	if !p.confirm(items, r.startTick+uint32(now.Sub(r.started)/time.Millisecond), 5) {
		return 0, false
	}
	r.pending[key] = p
	if cast.Skill == GoldenBlood && first {
		until := now.Add(15 * time.Second)
		for _, item := range items {
			r.blood[goldenBloodKey{cast.Tick, item.Row, item.Col}] = until
		}
	}
	return p.confirmedTick, true
}

// ConfirmGoldenPrinceNetWave relays a single owner-selected wave. A blocked
// wave has no report and remains due, including after the boss changes phase.
func (b *CompetitiveBattle) ConfirmGoldenPrinceNetWave(reporter uint16, wave int, tick uint32, items [5]game.NPCSkillItem, received time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.goldenPrince
	if r == nil || b.concluded || b.bossVictoryGrace || reporter != b.arbitratorID || r.netCast == 0 ||
		items[0].SceneID != r.netCast || wave < 0 || wave >= len(r.netWaves) || wave > r.netCount {
		return false
	}
	if wave < r.netCount {
		return r.netWaves[wave] == (goldenNetWave{tick, items})
	}
	now := r.started.Add(time.Duration(int32(tick-r.startTick)) * time.Millisecond)
	if int32(tick-r.netLastTick) < 250 || now.After(received.Add(2*time.Second)) {
		return false
	}
	r.netWaves[wave] = goldenNetWave{tick, items}
	r.netLastTick = tick
	r.netCount++
	return true
}

// The owner reports a single existing blood bag, identified by cast and cell.
// A player pickup/destruction consumes it without healing. Duplicate reports,
// expired bags, non-owner reports and healing a dead/full boss are rejected.
func (b *CompetitiveBattle) ConsumeGoldenPrinceBlood(reporter uint16, tick, cast uint32, row, col byte, heal bool, received time.Time) (uint8, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.goldenPrince
	if r == nil || b.concluded || reporter != b.arbitratorID {
		return 0, false
	}
	now, ok := r.eventTime(tick, received)
	key := goldenBloodKey{cast, row, col}
	until, exists := r.blood[key]
	if !ok || !exists || !now.Before(until) || heal && r.hp >= 10 {
		return r.hp, false
	}
	delete(r.blood, key)
	if heal {
		r.hp++
		r.lastState = tick
		r.lastHitDrops = nil
		r.stateWasHit = false
		r.phase(now, false)
	}
	return r.hp, true
}
func (b *CompetitiveBattle) goldenPrinceDeathQuotaLocked() map[uint32]uint32 {
	n := uint32(len(b.participants)) * 2
	quota := map[uint32]uint32{uint32(sceneelement.Experience100): n, uint32(sceneelement.SugarCoin100): n}
	if b.teamCoinsDirect {
		delete(quota, uint32(sceneelement.SugarCoin100))
	}
	quota[b.princeEquipmentLocked()] = 1
	if b.goldenPrincePetCard != 0 {
		quota[b.goldenPrincePetCard] = 1
	}
	return quota
}
func (b *CompetitiveBattle) validateGoldenPrinceDeathLocked(boss uint16, items []uint32) error {
	if b.goldenPrince == nil || b.goldenPrince.hp != 1 {
		return fmt.Errorf("golden prince death without confirmed one HP")
	}
	quota := b.goldenPrinceDeathQuotaLocked()
	for _, id := range items {
		if quota[id] == 0 {
			return fmt.Errorf("unexpected golden prince death item %d", id)
		}
		quota[id]--
	}
	for _, n := range quota {
		if n != 0 {
			return fmt.Errorf("incomplete golden prince victory pool")
		}
	}
	if b.teamCoinsDirect {
		if _, err := b.recordBossCoinEventLocked(boss, "golden-victory", uint32(len(b.participants))*2*100); err != nil {
			return err
		}
	}
	return nil
}
func (b *CompetitiveBattle) RecordGoldenPrinceVictory(reporter, boss uint16, tick uint32, cells []game.GameItem) (CompetitiveResolution, []game.GameItem, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bossID != GoldenPrinceID || reporter != b.arbitratorID {
		return CompetitiveResolution{}, nil, fmt.Errorf("invalid golden prince victory reporter")
	}
	if b.concluded {
		return b.resolution(false), nil, nil
	}
	r := b.goldenPrince
	if r == nil || r.hp != 1 || !b.bossAlive[boss] {
		return CompetitiveResolution{}, nil, fmt.Errorf("golden prince victory before confirmed final stage")
	}
	now := r.started.Add(time.Duration(int32(tick-r.startTick)) * time.Millisecond)
	if int32(tick-r.lastState) < 0 || now.Before(r.hitUntil) || !now.Before(r.cycleFrom) && now.Before(r.cycleUntil) {
		return CompetitiveResolution{}, nil, fmt.Errorf("golden prince victory during protection")
	}
	quota := b.goldenPrinceDeathQuotaLocked()
	var items []game.GameItem
	var ids []uint32
	for _, id := range [...]uint32{uint32(sceneelement.Experience100), uint32(sceneelement.SugarCoin100), b.princeEquipmentLocked(), b.goldenPrincePetCard} {
		for range quota[id] {
			if len(items) >= len(cells) {
				return CompetitiveResolution{}, nil, fmt.Errorf("not enough golden prince drop cells")
			}
			item := cells[len(items)]
			item.ItemID = id
			items = append(items, item)
			ids = append(ids, id)
		}
	}
	// Inner-city hit rewards stay on the native scene during victory grace.
	// Carry only unclaimed, proven drops across the generic death reset.
	remaining := make(map[uint32]uint32, 2)
	for _, id := range []uint32{uint32(sceneelement.Experience100), uint32(sceneelement.SugarCoin100)} {
		remaining[id] = b.droppedSceneItems[id]
	}
	resolution, err := b.recordCompetitiveBossDeathEventLocked(boss, tick, ids)
	if err != nil || !resolution.NewlyConcluded {
		return resolution, nil, err
	}
	for id, count := range remaining {
		b.bossVictoryItems[id] += count
		b.droppedSceneItems[id] += count
	}
	return resolution, items, nil
}
