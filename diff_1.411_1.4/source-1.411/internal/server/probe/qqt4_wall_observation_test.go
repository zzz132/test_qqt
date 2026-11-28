package probe

import (
	"bytes"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
)

func TestQQT4SecurityIngressDoesNotClassifyInitialSolidCells(t *testing.T) {
	server := &Server{mapCatalog: &mapdata.Catalog{}}
	// Freeze the same initial-geometry cache used by the old production path.
	// This is deliberately not a live collision/ability state authority.
	server.securityGeometry.Store(uint32(101), mapdata.CompetitiveBattlefield{
		Width: 3, Height: 1, Cells: []mapdata.CompetitiveBattleCell{
			{Collision: mapdata.CompetitiveCellOpen},
			{Collision: mapdata.CompetitiveCellSolid},
			{Collision: mapdata.CompetitiveCellOpen},
		},
	})
	var events []securityaudit.Event
	server.securityObserver = securityaudit.NewObserver([16]byte{4}, func(event securityaudit.Event) bool {
		events = append(events, event)
		return true
	})
	scope := securityaudit.Scope{UIN: 1000001, RoomID: 7, GameID: 77, StageID: 77, MapID: 101, PlayerID: 1, Session: "synthetic-wall-test"}
	now := time.Now()
	for index, x := range []uint16{20, 39, 40, 60, 79, 80} {
		body, err := (game.PlayerMove{PlayerID: 1, Entries: []game.PlayerMoveEntry{{PlayerID: 1,
			Move: game.PlayerMoveSequence{Sequence: uint16(index + 1), CurrentPosX: x, CurrentPosY: 20}}}}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		before := append([]byte(nil), body...)
		server.observeSecurityMessage(scope, uint32(game.PlayerMoveSchema), body, now.Add(time.Duration(index)*100*time.Millisecond))
		if !bytes.Equal(before, body) {
			t.Fatal("observation changed the original movement payload")
		}
	}
	if len(events) != 0 {
		t.Fatalf("initial collision geometry is still treated as wall evidence: %+v", events)
	}
}
