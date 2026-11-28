package probe

import (
	"errors"
	"fmt"
	"testing"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func activityTestExplosion(t *testing.T, schema uint16, items []game.GameItem) game.GameEvent {
	t.Helper()
	var body []byte
	var err error
	if schema == game.NotifyBombExplode {
		event := game.BombExplodeEvent{PlayerID: 1, ClientTime: 100,
			Bombs:    []game.ExplodedBomb{{PlayerID: 1, BombID: 1, Row: 1, Column: 1}},
			MapElems: []game.ExplodedMapElement{{MapElementID: 1, Row: 1, Column: 2}}}
		for _, item := range items {
			event.Items = append(event.Items, game.ExplodedItem{ItemID: item.ItemID, Row: item.Row, Column: item.Col})
		}
		body, err = event.MarshalNetworkBinary()
	} else {
		body, err = (game.ItemsExplodedEvent{PlayerID: 1, Time: 100, Items: items}).MarshalNetworkBinary()
	}
	if err != nil {
		t.Fatal(err)
	}
	return game.GameEvent{Schema: schema, Body: body}
}

func TestActivitySceneHalloweenDropsSurviveExplosions(t *testing.T) {
	for _, tc := range []struct {
		boss, source string
		id           uint16
	}{
		{"", activities.SourceCompetitive, activities.CandyID},
		{"sailor", activities.SourceBoss5, activities.CandyID},
		{"ghost_griffin", activities.SourceBossHigh, activities.GiftBoxID},
	} {
		for _, schema := range []uint16{game.NotifyBombExplode, game.NotifyItemExploded} {
			t.Run(fmt.Sprintf("%s/%04x", tc.source, schema), func(t *testing.T) {
				f := newActivityProbeFixture(t, tc.boss)
				items := f.drop(t, tc.source)
				if len(items) != 2 || items[0].ItemID != uint32(tc.id) || items[1].ItemID != uint32(tc.id) {
					t.Fatalf("unexpected drops: %v", items)
				}
				// Include ordinary and custom activity objects in the same explosion.
				// Their destruction must still take effect, with no collateral change
				// to the protected drops' occupied cells or once-only pickup state.
				mixed := append([]game.GameItem{}, items...)
				var custom *activitySceneItem
				for _, id := range []uint32{1, 33001} {
					for cell := 0; cell < 13*15; cell++ {
						row, col := byte(cell/15), byte(cell%15)
						if f.round.occupied[[2]byte{row, col}] {
							continue
						}
						item := game.GameItem{ItemID: id, Row: row, Col: col}
						f.round.occupied[[2]byte{row, col}] = true
						mixed = append(mixed, item)
						if id == 33001 {
							custom = &activitySceneItem{Item: item}
							f.round.items[activitySceneKey{id, row, col}] = custom
						}
						break
					}
				}
				if custom == nil || len(mixed) != 4 {
					t.Fatal("missing mixed explosion fixture")
				}
				event := activityTestExplosion(t, schema, mixed)
				f.server.observeActivityEvent(f.round, 2, event)
				if custom.Destroyed {
					t.Fatal("non-arbitrator destroyed custom item")
				}
				for i := 0; i < 3; i++ {
					f.server.observeActivityEvent(f.round, 1, event)
				}
				for _, item := range items {
					entry := f.round.items[activitySceneKey{item.ItemID, item.Row, item.Col}]
					if entry.Destroyed || !f.round.occupied[[2]byte{item.Row, item.Col}] {
						t.Fatal("explosion invalidated a protected drop or freed its cell")
					}
				}
				for _, item := range mixed[2:] {
					if f.round.occupied[[2]byte{item.Row, item.Col}] {
						t.Fatalf("unprotected object %d survived", item.ItemID)
					}
				}
				if !custom.Destroyed {
					t.Fatal("custom activity item gained explosion immunity")
				}
				if err := f.pickup(t, f.owner, custom.Item, "custom-destroyed"); !errors.Is(err, errActivityPickupDestroyed) {
					t.Fatalf("destroyed custom material collectible: %v", err)
				}
				f.server.dropActivity(f.round, activities.HalloweenID, tc.source, 0)
				if len(f.round.items) != 3 || !custom.Destroyed {
					t.Fatal("explosion replenished the drop pool")
				}
				if err := f.pickup(t, f.owner, items[0], "survived"); err != nil {
					t.Fatal(err)
				}
				if err := f.pickup(t, f.owner, items[0], "survived"); err != nil {
					t.Fatalf("idempotent retry: %v", err)
				}
				if err := f.pickup(t, f.peer, items[0], "rival"); !errors.Is(err, activities.ErrPickupClaimed) {
					t.Fatalf("rival claimed the same drop: %v", err)
				}
				// A later explosion cannot undo a completed award or stop the other
				// player collecting the remaining material.
				f.server.observeActivityEvent(f.round, 1, event)
				if err := f.pickup(t, f.peer, items[1], "other-survived"); err != nil {
					t.Fatal(err)
				}
				if f.state(t, f.owner).Inventory[tc.id] != 1 || f.state(t, f.peer).Inventory[tc.id] != 1 {
					t.Fatal("surviving drops were lost or awarded more than once")
				}
				for _, item := range items {
					if f.round.occupied[[2]byte{item.Row, item.Col}] {
						t.Fatal("successful pickup did not release the protected drop's cell")
					}
				}
			})
		}
	}
}
