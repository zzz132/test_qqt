package probe

import (
	"path/filepath"
	"testing"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestBlastWaveClientWearAndSnapshot(t *testing.T) {
	ctx := t.Context()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "wear.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	s := &Server{playerStore: store}
	owner := &connectionSession{UIN: 30001}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(34008, 1), game.NewPermanentItemInfo(34009, 1), game.NewPermanentItemInfo(2401, 1)}
	if err = store.Save(ctx, owner.UIN, profile); err != nil {
		t.Fatal(err)
	}
	if err = store.ApplyEquipmentChanges(ctx, owner.UIN, []equipment.Change{
		{ItemID: 2401, RoleID: 7, Slot: equipment.SlotBubble, Equipped: true},
	}); err != nil {
		t.Fatal(err)
	}
	send := func(fields ...string) protocolMessageResult {
		return s.handleBlastWaveCommand(owner, nil, append([]string{"blast-wave"}, fields...), false)
	}
	if send("equip", "7", "34008").postResponse != nil {
		t.Fatal("old client should not mutate or receive private replies")
	}
	send("ready", "1")
	if send("equip", "7", "34008").postResponse == nil {
		t.Fatal("paired client did not receive a receipt")
	}
	roster := []contests.NativeDataPlayer{{UIN: owner.UIN, PlayerID: 2, RoleID: 7}, {UIN: owner.UIN, PlayerID: 3, RoleID: 200}}
	opening := s.matchBlastWaves(roster)
	if opening[2] != 1 || opening[3] != 0 {
		t.Fatalf("opening selection %+v", opening)
	}
	send("equip", "7", "34009")
	if current := s.matchBlastWaves(roster); current[2] != 2 || opening[2] != 1 {
		t.Fatalf("selection after swap %+v, opening %+v", current, opening)
	}
	send("remove", "7")
	if current := s.matchBlastWaves(roster); len(current) != 0 {
		t.Fatalf("wave was not removed: %+v", current)
	}
	assignments, err := store.LoadEquipment(ctx, owner.UIN)
	if err != nil || len(assignments) != 1 || assignments[0].ItemID != 2401 || assignments[0].Slot != equipment.SlotBubble {
		t.Fatalf("bubble changed: %+v %v", assignments, err)
	}
}
