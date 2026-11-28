package match

// Petrification is synchronized against the server clock. The original
// Boss AI still selects the target; it cannot choose the duration or extend a
// retransmitted cast. Only living, advertised skill-2 Bosses are accepted.
import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

const PetrifyWarningMS uint64 = 3000
const PetrifyHoldMS uint64 = 10000
const PetrifySlideMS uint64 = 10000
const PetrifyDurationMS uint64 = PetrifyHoldMS + PetrifySlideMS
const PetrifyLegacyDurationMS uint64 = 5000

type Petrification struct {
	Sequence                                 uint32
	Target, Boss                             uint16
	CastTime                                 uint32
	WarnAt, StartAt, EndAt                   uint64
	X, Y                                     uint16
	PositionConfirmed                        bool
	frozen                                   bool
	NativeSlide, DirectionConfirmed, Trapped bool
	Direction                                byte
	SlideElapsed, SlideX, SlideY             uint16
}

// ConfirmPetrificationPosition is called only for the authenticated target's
// own scene sample. Movement records describe the beginning of a trajectory,
// not necessarily the position reached when the warning ends. Never promote
// those cached coordinates (including the initial spawn) into a freeze snap.
func (battle *CompetitiveBattle) ConfirmPetrificationPosition(player uint16, sequence uint32, x, y uint16, now time.Time) bool {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.confirmPetrificationPositionLocked(player, sequence, x, y, now)
}

func (battle *CompetitiveBattle) confirmPetrificationPositionLocked(player uint16, sequence uint32, x, y uint16, now time.Time) bool {
	s := battle.petrification
	if s == nil || battle.concluded || battle.bossVictoryGrace || !battle.alive[player] || battle.departed[player] || battle.trapped[player] || x >= 1600 || y >= 1600 {
		return false
	}
	p, ok := s.Casts[player]
	tick := uint64(now.UnixMilli())
	if !ok || p.Sequence != sequence || !battle.bossAlive[p.Boss] || tick+250 < p.StartAt || tick >= p.StartAt+1500 {
		return false
	}
	if p.PositionConfirmed {
		return p.X == x && p.Y == y // Retry cannot move an existing statue.
	}
	p.X, p.Y, p.PositionConfirmed, p.frozen = x, y, true, true
	s.Casts[player] = p
	return true
}

type petrificationState struct {
	Sequence  uint32
	Casts     map[uint16]Petrification
	Last      map[uint16]uint32
	Nonce     string
	Positions map[uint16]petrifyPosition
}
type petrifyPosition struct {
	X, Y uint16
	Tick uint32
}

func (battle *CompetitiveBattle) ConfigurePetrification(positions map[uint16][2]uint16) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if (battle.bossID != "ghost_griffin" && battle.bossID != "great_nian") || battle.petrification != nil {
		return
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return
	}
	battle.petrification = &petrificationState{Casts: make(map[uint16]Petrification), Last: make(map[uint16]uint32), Nonce: hex.EncodeToString(nonce[:]), Positions: make(map[uint16]petrifyPosition)}
	for id, p := range positions {
		battle.petrification.Positions[id] = petrifyPosition{X: p[0], Y: p[1]}
	}
}
func (battle *CompetitiveBattle) PetrificationIdentity() (uint32, uint32, string) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.petrification == nil {
		return 0, 0, ""
	}
	return battle.gameID, battle.mapID, battle.petrification.Nonce
}
func (battle *CompetitiveBattle) ObservePetrificationPosition(id uint16, tick uint32, x, y uint16, now time.Time) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	s := battle.petrification
	if s == nil || !battle.alive[id] || x >= 1600 || y >= 1600 {
		return
	}
	if p, ok := s.Casts[id]; ok && uint64(now.UnixMilli()) >= p.StartAt && uint64(now.UnixMilli()) < p.EndAt {
		return
	}
	old, ok := s.Positions[id]
	if !ok || int32(tick-old.Tick) > 0 {
		s.Positions[id] = petrifyPosition{x, y, tick}
	}
}

func (battle *CompetitiveBattle) petrificationClock(now time.Time) uint64 {
	return uint64(now.UnixMilli())
}

// BeginPetrification preserves the existing API for all native skill routes.
// Armed clients ignore the raw skill's old local transition.
func (battle *CompetitiveBattle) BeginPetrification(sender, boss, target uint16, castTime uint32, now time.Time) (Petrification, bool) {
	p, reason := battle.BeginPetrificationObserved(sender, boss, target, castTime, now)
	return p, reason == "accepted"
}

// BeginPetrificationObserved is shared by native UDP, room-fast TCP and the
// original REQUEST_PLAY mirror. Native cast time identifies the same cast on
// all routes; no transport is allowed to restart the warning or statue.
func (battle *CompetitiveBattle) BeginPetrificationObserved(sender, boss, target uint16, castTime uint32, now time.Time) (Petrification, string) {
	return battle.BeginPetrificationObservedWithSlide(sender, boss, target, castTime, now, true)
}

// Mixed rooms retain the old five-second protocol until every participant
// advertises slide support. A cast's mode and deadlines never change mid-flight.
func (battle *CompetitiveBattle) BeginPetrificationObservedWithSlide(sender, boss, target uint16, castTime uint32, now time.Time, nativeSlide bool) (Petrification, string) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	reject := func(reason string) (Petrification, string) { return Petrification{}, reason }
	if battle.concluded || battle.bossVictoryGrace {
		return reject("terminal")
	}
	if battle.arbitratorID != sender {
		return reject("not_arbitrator")
	}
	if !battle.alive[target] || battle.departed[target] || battle.trapped[target] {
		return reject("target_ineligible")
	}
	if battle.bossID != "ghost_griffin" && battle.bossID != "great_nian" {
		return reject("unsupported_boss")
	}
	if boss == 0 {
		for id, alive := range battle.bossAlive {
			if _, ok := battle.bossSkills[id][2]; alive && ok {
				if boss != 0 {
					return reject("ambiguous_boss")
				}
				boss = id
			}
		}
	}
	if !battle.bossAlive[boss] {
		return reject("boss_not_alive")
	}
	if _, ok := battle.bossSkills[boss][2]; !ok {
		return reject("skill_not_advertised")
	}
	if battle.petrification == nil {
		return reject("scope_not_initialized")
	}
	s := battle.petrification
	if last, seen := s.Last[boss]; seen && int32(castTime-last) <= 0 {
		return reject("duplicate_tick")
	}
	tick := battle.petrificationClock(now)
	if old, ok := s.Casts[target]; ok && tick < old.EndAt {
		return reject("target_already_active")
	}
	position, known := s.Positions[target]
	if !known {
		return reject("target_position_unknown")
	}
	s.Last[boss] = castTime
	s.Sequence++
	p := Petrification{Sequence: s.Sequence, Target: target, Boss: boss, CastTime: castTime, WarnAt: tick, StartAt: tick + PetrifyWarningMS, EndAt: tick + PetrifyWarningMS + PetrifyDurationMS, X: position.X, Y: position.Y}
	p.NativeSlide = nativeSlide
	if !nativeSlide {
		p.EndAt = p.StartAt + PetrifyLegacyDurationMS
	}
	s.Casts[target] = p
	return p, "accepted"
}

func (battle *CompetitiveBattle) Petrifications(now time.Time) (uint64, []Petrification) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	tick := battle.petrificationClock(now)
	var result []Petrification
	if battle.petrification == nil {
		return tick, result
	}
	for id, p := range battle.petrification.Casts {
		if battle.concluded || battle.bossVictoryGrace || !battle.bossAlive[p.Boss] || !battle.alive[id] || battle.departed[id] || (battle.trapped[id] && (!p.NativeSlide || tick < p.StartAt)) || tick >= p.EndAt {
			delete(battle.petrification.Casts, id)
			continue
		}
		p.Trapped = battle.trapped[id]
		if !p.PositionConfirmed && (tick < p.StartAt || !p.frozen) {
			if pos, ok := battle.petrification.Positions[id]; ok {
				p.X, p.Y = pos.X, pos.Y
				battle.petrification.Casts[id] = p
			}
			if tick >= p.StartAt {
				p.frozen = true
				battle.petrification.Casts[id] = p
			}
		}
		result = append(result, p)
	}
	return tick, result
}

// ConfirmPetrificationOrigin binds direction to the same authenticated sample
// as the simulation position. It is immutable across retries and snapshots.
func (battle *CompetitiveBattle) ConfirmPetrificationOrigin(player uint16, sequence uint32, x, y uint16, direction byte, now time.Time) bool {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if direction > 3 || !battle.confirmPetrificationPositionLocked(player, sequence, x, y, now) {
		return false
	}
	p, ok := battle.petrification.Casts[player]
	if !ok || p.Sequence != sequence {
		return false
	}
	if p.DirectionConfirmed {
		return p.Direction == direction
	}
	p.Direction, p.DirectionConfirmed = direction, true
	battle.petrification.Casts[player] = p
	return true
}

// ConfirmPetrificationSlide accepts only the target's phase-scoped, monotonic
// straight-line samples. Ordinary movement packets remain forbidden throughout.
func (battle *CompetitiveBattle) ConfirmPetrificationSlide(player uint16, sequence uint32, elapsed, x, y uint16, now time.Time) bool {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.petrification == nil || battle.concluded || battle.bossVictoryGrace || !battle.alive[player] || battle.departed[player] || battle.trapped[player] || x >= 1600 || y >= 1600 {
		return false
	}
	p, ok := battle.petrification.Casts[player]
	tick := uint64(now.UnixMilli())
	if !ok || p.Sequence != sequence || !p.NativeSlide || !p.DirectionConfirmed || !p.PositionConfirmed || !battle.bossAlive[p.Boss] || tick < p.StartAt+PetrifyHoldMS || tick >= p.EndAt || uint64(elapsed) > PetrifySlideMS {
		return false
	}
	age := int64(tick-p.StartAt-PetrifyHoldMS) - int64(elapsed)
	if age < -250 || age > 1500 || elapsed < p.SlideElapsed {
		return false
	}
	if elapsed == p.SlideElapsed && p.SlideElapsed != 0 {
		return x == p.SlideX && y == p.SlideY
	}
	dx, dy := int(x)-int(p.X), int(y)-int(p.Y)
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	forward, side := dx, dy
	switch p.Direction {
	case 1:
		forward, side = -dy, dx
	case 2:
		forward, side = -dx, dy
	case 3:
		forward, side = dy, dx
	}
	if forward < -2 || abs(side) > 40 || forward > int(elapsed)*600/1000+40 {
		return false
	}
	lastX, lastY := p.SlideX, p.SlideY
	if p.SlideElapsed == 0 {
		lastX, lastY = p.X, p.Y
	}
	stepForward := int(x) - int(lastX)
	switch p.Direction {
	case 1:
		stepForward = int(lastY) - int(y)
	case 2:
		stepForward = int(lastX) - int(x)
	case 3:
		stepForward = int(y) - int(lastY)
	}
	if stepForward < -2 {
		return false
	}
	if abs(int(x)-int(lastX))+abs(int(y)-int(lastY)) > int(elapsed-p.SlideElapsed)*600/1000+80 {
		return false
	}
	p.SlideElapsed, p.SlideX, p.SlideY = elapsed, x, y
	battle.petrification.Casts[player] = p
	return true
}

// PetrificationBlocks checks the timestamp of an operation as well as receipt
// time, so a pre-freeze operation in flight is not rejected as a new action.
func (battle *CompetitiveBattle) PetrificationBlocks(player uint16, actionTick uint32, now time.Time) bool {
	tick, active := battle.Petrifications(now)
	for _, p := range active {
		if p.Target == player && tick >= p.StartAt && tick < p.EndAt {
			// Compare native operation time with the native cast tick. Do not
			// compare two different scene-start offsets or reject a pre-cast
			// operation that was already in flight when the statue began.
			return int32(actionTick-(p.CastTime+uint32(PetrifyWarningMS))) >= 0
		}
	}
	return false
}
