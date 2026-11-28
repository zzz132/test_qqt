package securityaudit

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"sync"
	"time"

	"qqtang/internal/protocol/game"
)

const MaxScopes = 1024

// Scope is supplied only after the existing authenticated room/game gates.
// Session is a server-issued connection identifier, never a packet claim.
type Scope struct {
	UIN                    uint32
	RoomID                 uint16
	GameID, StageID, MapID uint32
	PlayerID               uint16
	Session                string
	Adventure              bool
	Arbitrator             bool
	StageAge               time.Duration
	// Deprecated: ignored. Initial map collision cannot establish a wall/TAB
	// violation; legal wall moves and dynamic collision are not reconstructed.
	// Keep the field for old callers/fixtures, without generating new records.
	Blocked func(x, y uint16) bool
}
type scopeKey struct {
	uin         uint32
	room        uint16
	game, stage uint32
	session     string
}
type motion struct {
	at       time.Time
	x, y     uint16
	sequence uint16
}
type harmKey struct {
	actor uint16
	at    uint32
}
type harm struct {
	key  harmKey
	loss uint16
	used bool
}
type bombReport struct {
	at     time.Time
	digest [32]byte
}
type state struct {
	last       time.Time
	seen       [128][32]byte
	next       int
	motion     motion
	bombs      [64]bombReport
	bombNext   int
	harms      [32]harm
	harmNext   int
	lastSignal [5]time.Time
}
type Observer struct {
	mu      sync.Mutex
	states  map[scopeKey]*state
	boot    [16]byte
	sink    func(Event) bool
	dropped uint64
}

func NewObserver(boot [16]byte, sink func(Event) bool) *Observer {
	return &Observer{states: make(map[scopeKey]*state), boot: boot, sink: sink}
}
func (o *Observer) Observe(scope Scope, schema uint32, body []byte, now time.Time) {
	if o == nil || o.sink == nil || scope.UIN == 0 || scope.PlayerID == 0 || scope.RoomID == 0 || scope.GameID == 0 || scope.StageID == 0 || scope.Session == "" || len(body) > 2048 {
		return
	}
	switch schema {
	case uint32(game.PlayerMoveSchema), game.PlayerUseBomb, game.NotifyPlayerUseBomb, game.PlayerBeHarmed, game.NotifyPlayerDieEvent:
	default:
		return
	}
	// Request/notification placement bodies describe the same logical report.
	if schema == game.NotifyPlayerUseBomb {
		schema = game.PlayerUseBomb
	}
	key := scopeKey{scope.UIN, scope.RoomID, scope.GameID, scope.StageID, scope.Session}
	var header [22]byte
	binary.LittleEndian.PutUint32(header[:4], scope.UIN)
	binary.LittleEndian.PutUint16(header[4:6], scope.RoomID)
	binary.LittleEndian.PutUint32(header[6:10], scope.GameID)
	binary.LittleEndian.PutUint32(header[10:14], scope.StageID)
	binary.LittleEndian.PutUint32(header[14:18], schema)
	binary.LittleEndian.PutUint32(header[18:22], scope.MapID)
	h := sha256.New()
	h.Write(o.boot[:])
	h.Write(header[:])
	h.Write([]byte(scope.Session))
	h.Write(body)
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	o.mu.Lock()
	defer o.mu.Unlock()
	s := o.states[key]
	if s == nil {
		if len(o.states) >= MaxScopes {
			for k, v := range o.states {
				if now.Sub(v.last) > 2*time.Minute {
					delete(o.states, k)
				}
			}
			if len(o.states) >= MaxScopes {
				o.dropped++
				return
			}
		}
		s = &state{}
		o.states[key] = s
	}
	s.last = now
	for _, old := range s.seen {
		if old == digest {
			return
		}
	}
	s.seen[s.next%len(s.seen)] = digest
	s.next++
	emit := func(index int, kind string, actor uint16, reason string) {
		// Count deduplicated observations, at most one per category/sender/10s.
		// The GM UI states this sampling unit and never calls it cheat count.
		if !s.lastSignal[index].IsZero() && now.Sub(s.lastSignal[index]) < 10*time.Second {
			return
		}
		s.lastSignal[index] = now
		id := sha256.Sum256(append(append([]byte{}, digest[:]...), kind...))
		o.sink(Event{ID: hex.EncodeToString(id[:]), At: now, UIN: scope.UIN, RoomID: scope.RoomID, GameID: scope.GameID, StageID: scope.StageID, MapID: scope.MapID, ActorID: actor, Kind: kind, Reason: reason})
	}
	switch schema {
	case uint32(game.PlayerMoveSchema):
		move, err := game.ParsePlayerMove(body)
		if err != nil {
			return
		}
		for _, entry := range move.Entries {
			if entry.PlayerID != scope.PlayerID {
				continue
			} // Never blame a proxy's subject.
			m := entry.Move
			previous := s.motion
			if !previous.at.IsZero() {
				delta := uint16(m.Sequence - previous.sequence)
				if delta == 0 || delta >= 0x8000 {
					continue
				} // Retransmitted/older observations do not move the baseline.
			}
			if !previous.at.IsZero() && now.After(previous.at) {
				dt := now.Sub(previous.at)
				distance := math.Hypot(float64(int(m.CurrentPosX)-int(previous.x)), float64(int(m.CurrentPosY)-int(previous.y)))
				// Deliberately loose observation envelope (not an adjudicated speed
				// limit): large jump over a short receive interval needs a replay.
				if dt <= 2*time.Second && distance > 160+800*dt.Seconds() {
					emit(3, "speed", entry.PlayerID, fmt.Sprintf("连续报告位移跳变 %.0f 像素／%.0f 毫秒；需排除网络积压、传送及技能", distance, float64(dt)/float64(time.Millisecond)))
				}
			}
			s.motion = motion{now, m.CurrentPosX, m.CurrentPosY, m.Sequence}
		}
	case game.PlayerUseBomb:
		bomb, err := game.ParsePlayerUseBombEvent(game.GameEvent{Schema: game.PlayerUseBomb, Body: body})
		if err != nil || bomb.PlayerID != scope.PlayerID {
			return
		}
		// Placement deduplication survives unrelated movement evicting the
		// general message ring during the one-second observation window.
		for _, old := range s.bombs {
			if old.digest == digest && !now.Before(old.at) && now.Sub(old.at) <= time.Second {
				return
			}
		}
		s.bombs[s.bombNext%len(s.bombs)] = bombReport{now, digest}
		s.bombNext++
		count := 0
		for _, report := range s.bombs {
			if !report.at.IsZero() && !now.Before(report.at) && now.Sub(report.at) <= time.Second {
				count++
			}
		}
		if count >= 16 {
			emit(2, "bombs", bomb.PlayerID, fmt.Sprintf("1秒内收到%d条不同放泡报告；已排除相同报文补发，需核对连爆／主动技能", count))
		}
	case game.PlayerBeHarmed:
		damage, err := game.ParseEntityHarmedEvent(game.GameEvent{Schema: game.PlayerBeHarmed, Body: body})
		if err != nil {
			return
		}
		key := harmKey{damage.ObjectID, damage.Time}
		for _, old := range s.harms {
			if old.used && old.key == key {
				if old.loss != damage.LossHP {
					emit(1, "damage", damage.ObjectID, fmt.Sprintf("同一对象%d、报告时刻%d的伤害字段冲突：%d／%d；不是独立伤害真值", damage.ObjectID, damage.Time, old.loss, damage.LossHP))
				}
				return
			}
		}
		s.harms[s.harmNext%len(s.harms)] = harm{key, damage.LossHP, true}
		s.harmNext++
	case game.NotifyPlayerDieEvent:
		death, err := game.ParsePlayerDeathEvent(game.GameEvent{Schema: game.NotifyPlayerDieEvent, Body: body})
		if err != nil {
			return
		}
		if scope.Adventure && scope.Arbitrator && death.PlayerID >= 30000 && death.PlayerID <= 30200 && scope.StageAge >= 0 && scope.StageAge <= 5*time.Second {
			emit(0, "fast_kill", death.PlayerID, fmt.Sprintf("服务器开关卡后%d毫秒收到NPC死亡报告；快速击杀本身不证明作弊", scope.StageAge.Milliseconds()))
		}
	}
}

func (o *Observer) DroppedScopes() uint64 {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.dropped
}
