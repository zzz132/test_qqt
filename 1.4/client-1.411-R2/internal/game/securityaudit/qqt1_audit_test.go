package securityaudit

import (
	"encoding/binary"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func auditScope() Scope {
	return Scope{UIN: 1000001, PlayerID: 1, RoomID: 7, GameID: 77, StageID: 77, MapID: 1601, Session: "synthetic-session", Adventure: true, Arbitrator: true, StageAge: time.Second}
}
func auditMove(t *testing.T, seq uint16, x uint16) []byte {
	t.Helper()
	data, err := (game.PlayerMove{PlayerID: 1, Entries: []game.PlayerMoveEntry{{PlayerID: 1, Move: game.PlayerMoveSequence{Sequence: seq, TimeStamp: uint32(seq) * 100, CurrentPosX: x, CurrentPosY: 20}}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func auditBomb(t *testing.T, when uint32) []byte {
	t.Helper()
	body, err := (game.PlayerUseBombEvent{PlayerID: 1, ClientTime: when, BombID: 1, Row: 2, Column: 2, Power: 1}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestQQT1AuditActiveKindsAndMirrorDedup(t *testing.T) {
	var events []Event
	o := NewObserver([16]byte{1}, func(e Event) bool { events = append(events, e); return true })
	scope := auditScope()
	now := time.Now()
	death, err := (game.PlayerDeathEvent{PlayerID: 30000, ClientTime: 100}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	o.Observe(scope, game.NotifyPlayerDieEvent, death, now)
	o.Observe(scope, game.NotifyPlayerDieEvent, death, now.Add(time.Millisecond))
	damage := make([]byte, 13)
	binary.BigEndian.PutUint16(damage, 30000)
	binary.BigEndian.PutUint32(damage[2:], 100)
	binary.BigEndian.PutUint16(damage[11:], 500)
	o.Observe(scope, game.PlayerBeHarmed, damage, now)
	conflict := append([]byte(nil), damage...)
	binary.BigEndian.PutUint16(conflict[11:], 1000)
	o.Observe(scope, game.PlayerBeHarmed, conflict, now)
	for i := range 16 {
		body := auditBomb(t, uint32(i+1))
		o.Observe(scope, game.PlayerUseBomb, body, now)
		o.Observe(scope, game.NotifyPlayerUseBomb, body, now)
	}
	o.Observe(scope, uint32(game.PlayerMoveSchema), auditMove(t, 1, 20), now)
	scope.Blocked = func(x, y uint16) bool { return x == 1000 }
	o.Observe(scope, uint32(game.PlayerMoveSchema), auditMove(t, 2, 1000), now.Add(20*time.Millisecond))
	if len(events) != 4 {
		t.Fatalf("four active kinds not collected exactly once: %+v", events)
	}
	seen := map[string]bool{}
	for _, e := range events {
		seen[e.Kind] = true
		if e.UIN != scope.UIN || e.GameID != 77 || len(e.ID) != 64 {
			t.Fatal(e)
		}
	}
	for _, c := range Capabilities() {
		if c.Kind == "wall" {
			if seen[c.Kind] {
				t.Fatal("retired static-wall rule generated a new observation")
			}
			continue
		}
		if !seen[c.Kind] {
			t.Fatal("missing", c.Kind)
		}
	}
}

func TestQQT1AuditNormalProxyAndIsolation(t *testing.T) {
	var events []Event
	o := NewObserver([16]byte{2}, func(e Event) bool { events = append(events, e); return true })
	s := auditScope()
	now := time.Now()
	for i := range 8 {
		o.Observe(s, game.PlayerUseBomb, auditBomb(t, uint32(i+1)), now.Add(time.Duration(i)*time.Second))
	}
	o.Observe(s, uint32(game.PlayerMoveSchema), auditMove(t, 1, 20), now)
	o.Observe(s, uint32(game.PlayerMoveSchema), auditMove(t, 2, 30), now.Add(time.Second))
	o.Observe(s, uint32(game.PlayerMoveSchema), auditMove(t, 1, 5000), now.Add(time.Second+time.Millisecond))
	other := s
	other.StageID = 333
	o.Observe(other, uint32(game.PlayerMoveSchema), auditMove(t, 1, 1000), now)
	proxy, err := (game.PlayerUseBombEvent{PlayerID: 2, ClientTime: 1, BombID: 1, Row: 2, Column: 2, Power: 1}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		o.Observe(s, game.PlayerUseBomb, proxy, now)
	}
	if len(events) != 0 {
		t.Fatalf("normal/proxy/other stage produced suspicion: %+v", events)
	}
	for _, bad := range []Scope{{}, {UIN: 1, RoomID: 7, GameID: 77, StageID: 77, PlayerID: 1}} {
		o.Observe(bad, game.PlayerUseBomb, auditBomb(t, 99), now)
	}
	if len(events) != 0 {
		t.Fatal(events)
	}
}

func TestQQT1AuditBoundsAndConcurrency(t *testing.T) {
	o := NewObserver([16]byte{3}, func(Event) bool { return true })
	now := time.Now()
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := range 400 {
				s := auditScope()
				s.Session = fmt.Sprint(worker, "/", j)
				o.Observe(s, uint32(game.PlayerMoveSchema), []byte{}, now)
			}
		}(i)
	}
	wg.Wait()
	if len(o.states) != MaxScopes || o.DroppedScopes() != 1600-MaxScopes {
		t.Fatalf("state bound %d dropped %d", len(o.states), o.DroppedScopes())
	}
	s := auditScope()
	s.Session = "after-expiry"
	o.Observe(s, uint32(game.PlayerMoveSchema), []byte{}, now.Add(3*time.Minute))
	if len(o.states) != 1 {
		t.Fatal(len(o.states))
	}
}

func TestQQT1AuditStorePersistsAndFilters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "observations.sqlite")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 30 {
		e := Event{ID: fmt.Sprintf("%064x", i+1), At: time.Now(), UIN: uint32(1000001 + i%2), RoomID: 7, GameID: 77, StageID: 77, Kind: "bombs", Reason: "合成记录"}
		if !r.Record(e) || !r.Record(e) {
			t.Fatal("record failed")
		}
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	if r.Record(Event{}) {
		t.Fatal("record after close")
	}
	r, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := r.Query(t.Context(), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 30 || len(got.Events) != 20 || len(got.Summary) != 2 || got.AutomaticBan {
		t.Fatalf("bad report %+v", got)
	}
	got, err = r.Query(t.Context(), Filter{UIN: 1000001, Kind: "bombs", Page: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 15 || len(got.Events) != 0 {
		t.Fatal(got)
	}
	if _, err = r.Query(t.Context(), Filter{Kind: "invalid"}); err == nil {
		t.Fatal("unknown category")
	}
}

func TestQQT1AdventurePolicyExactThresholds(t *testing.T) {
	count := 0
	for _, rule := range AdventureRules() {
		for i, seconds := range rule.Seconds {
			count++
			mapID := rule.FirstMapID + uint32(i)
			limit := time.Duration(seconds) * time.Second
			if v := AdventureViolation(mapID, rule.MinimumHP, limit, true, false); v != "" {
				t.Fatalf("equality rejected %d %s", mapID, v)
			}
			if v := AdventureViolation(mapID, rule.MinimumHP-1, limit, true, false); v != "insufficient_room_hp" {
				t.Fatal(mapID, v)
			}
			if v := AdventureViolation(mapID, rule.MinimumHP, limit-time.Nanosecond, true, false); v != "stage_too_fast" {
				t.Fatal(mapID, v)
			}
			if v := AdventureViolation(mapID, 1, 0, true, true); v != "" {
				t.Fatal("contest not exempt", mapID, v)
			}
		}
	}
	if count != 43 {
		t.Fatal("rule count", count)
	}
	r, _, ok := AdventureThreshold(1633)
	if !ok || r.MinimumHP != 2600 {
		t.Fatal("latest bottom override not applied")
	}
	for _, id := range []uint32{1, 300, 1637, 1640, 1643, 1646, 1700, 1805} {
		if v := AdventureViolation(id, 1, 0, true, false); v != "" {
			t.Fatal("unlisted rule", id, v)
		}
	}
}

func TestQQT1AuditBombReplaySurvivesMovementRingEviction(t *testing.T) {
	var events []Event
	o := NewObserver([16]byte{4}, func(e Event) bool { events = append(events, e); return true })
	now := time.Now()
	scope := auditScope()
	for i := range 15 {
		o.Observe(scope, game.PlayerUseBomb, auditBomb(t, uint32(i+1)), now)
	}
	for i := range 129 {
		o.Observe(scope, uint32(game.PlayerMoveSchema), auditMove(t, uint16(i+1), 20), now)
	}
	o.Observe(scope, game.NotifyPlayerUseBomb, auditBomb(t, 1), now.Add(time.Millisecond))
	if len(events) != 0 {
		t.Fatal("native replay counted as a new placement", events)
	}
	o.Observe(scope, game.PlayerUseBomb, auditBomb(t, 16), now.Add(2*time.Millisecond))
	if len(events) != 1 || events[0].Kind != "bombs" {
		t.Fatal("distinct placement was lost", events)
	}
}

func TestQQT1AuditChronologicalOrderAtExactSecond(t *testing.T) {
	path := filepath.Join(t.TempDir(), "observations.sqlite")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	second := time.Now().UTC().Truncate(time.Second)
	for i, at := range []time.Time{second, second.Add(time.Millisecond)} {
		if !r.Record(Event{ID: fmt.Sprintf("%064x", i+1), At: at, UIN: 1, RoomID: 1, GameID: 1, StageID: 1, Kind: "speed", Reason: "合成排序用例"}) {
			t.Fatal("enqueue")
		}
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	r, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := r.Query(t.Context(), Filter{})
	if err != nil || len(got.Events) != 2 || !got.Events[0].At.After(got.Events[1].At) {
		t.Fatal("latest-first ordering failed", got.Events, err)
	}
}
