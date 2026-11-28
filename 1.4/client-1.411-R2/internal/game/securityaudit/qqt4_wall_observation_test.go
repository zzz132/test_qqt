package securityaudit

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestQQT4StaticWallCannotIdentifyTAB(t *testing.T) {
	var events []Event
	observer := NewObserver([16]byte{4}, func(event Event) bool {
		events = append(events, event)
		return true
	})
	scope := auditScope()
	scope.Adventure = false
	scope.MapID = 101
	// An initial solid-cell callback cannot distinguish an allowed wall move,
	// changed terrain, or an illegal movement. It must no longer emit "wall".
	scope.Blocked = func(x, y uint16) bool { return x >= 40 && x < 80 }
	now := time.Now()
	for index, x := range []uint16{20, 39, 40, 59, 60, 79, 80} {
		observer.Observe(scope, uint32(game.PlayerMoveSchema), auditMove(t, uint16(index+1), x), now.Add(time.Duration(index)*100*time.Millisecond))
	}
	if len(events) != 0 {
		t.Fatalf("static geometry still produces a gameplay violation: %+v", events)
	}
}

func TestQQT4LegacyWallEvidenceRemainsQueryable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic-wall-history.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := Event{ID: fmt.Sprintf("%064x", 4), At: time.Now(), UIN: 1000001, RoomID: 7, GameID: 77, StageID: 77,
		Kind: "wall", Reason: "旧版本的静态格观察，不是已确认作弊"}
	if !store.Record(legacy) {
		t.Fatal("historical wall category is no longer readable/writable for existing records")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	report, err := store.Query(t.Context(), Filter{Kind: "wall"})
	if err != nil || report.Total != 1 || len(report.Events) != 1 || report.Events[0].Reason != legacy.Reason || report.AutomaticBan {
		t.Fatalf("historical evidence changed or became a penalty: %+v, %v", report, err)
	}
	for _, coverage := range report.Coverage {
		if coverage.Kind == "wall" {
			if !strings.Contains(coverage.Name, "历史") || !strings.Contains(coverage.Scope, "停用") {
				t.Fatalf("retired static-cell rule is still presented as live detection: %+v", coverage)
			}
			return
		}
	}
	t.Fatal("history category disappeared")
}
