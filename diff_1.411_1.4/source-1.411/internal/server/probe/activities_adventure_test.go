package probe

import (
	"context"
	"os"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"testing"
	"time"
)

func TestActivityAdventureFinalStageWireIdentityAndIndependentRolls(t *testing.T) {
	root := os.Getenv("QQT_ACTIVITY_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("set QQT_ACTIVITY_TEST_CLIENT_ROOT to verify shipped PVE maps")
	}
	f := newActivityProbeFixture(t, "")
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	f.server.mapCatalog = catalog
	for _, r := range activities.AdventureRoutes() {
		first, ok := catalog.SelectableMap(r.FirstMap)
		if !ok || first.SequenceID != int32(r.ID) {
			t.Fatal(r)
		}
		last, ok := catalog.Map(r.LastMap)
		if !ok || last.SequenceID != int32(r.ID) {
			t.Fatal(r)
		}
		if _, more := catalog.Next(r.LastMap); more {
			t.Fatalf("%s is not final", r.Name)
		}
		_, cells, ok := catalog.ActivityGeometry(r.LastMap)
		if !ok || len(cells) < 26 {
			t.Fatalf("%s lacks capacity: %d", r.Name, len(cells))
		}
	}
	participants := []match.AdventureParticipant{{UIN: f.owner.UIN, PlayerID: 1, TeamID: 1}, {UIN: f.peer.UIN, PlayerID: 2, TeamID: 1}}
	b, err := match.NewAdventureBattleWithStage(77, 1601, 1, 1, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	// Even an obsolete cached battle difficulty cannot select retired rewards.
	if err = b.SetDifficulty(9); err != nil {
		t.Fatal(err)
	}
	f.server.initializeAdventureActivity(f.owner.RoomID, 77, 1601, b)
	f.round = f.server.activityRound(77)
	if len(f.round.humans) != 2 {
		t.Fatal("initial humans not frozen", f.round.humans)
	}
	schedule := adventureFinalVictorySchedule{gameID: 77, roomID: f.owner.RoomID, battle: b}
	f.server.dropAdventureActivities(schedule)
	if len(f.round.items) != 0 {
		t.Fatal("early-stage drop")
	}
	if _, err = b.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	if err = b.AdvanceStageWithRule(1606, 1, 1, 1, participants); err != nil {
		t.Fatal(err)
	}
	if !b.PublishWireStage(77, 88) {
		t.Fatal("stage publication")
	}
	f.owner.CurrentStageGameID = 88
	f.peer.CurrentStageGameID = 88
	cfg, err := f.server.playerStore.GetActivityConfig(context.Background(), activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	level := &cfg.Adventure.Routes[0]
	level.Candy.ChanceBPS = 10000
	level.Candy.Quantity = 3
	level.GiftBox.ChanceBPS = 0
	if _, err = f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err = b.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	if _, err = b.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	f.server.dropAdventureActivities(schedule)
	if len(f.round.items) != 3 {
		t.Fatalf("expected GM quantity 3, got %d", len(f.round.items))
	}
	for _, entry := range f.round.items {
		if entry.Item.ItemID != uint32(activities.CandyID) {
			t.Fatal("box rolled despite zero probability")
		}
	}
	// The final-stage collector's single early receipt suffices once the
	// pickup deadline passes, even while the peer has sent no receipt.
	var entry *activitySceneItem
	for _, candidate := range f.round.items {
		entry = candidate
		break
	}
	f.recordEarlyActivityLanding(t, f.owner, entry)
	item := entry.Item
	pickup := nativePickupArgs(f, item)
	if err := f.server.requestActivityPickup(f.owner, "adventure-first", pickup, entry.NotBefore); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(pickup, "1"), entry.NotBefore); err != nil {
		t.Fatal(err)
	}
	if f.state(t, f.owner).DailyCounts["drop:boss5"] != 1 {
		t.Fatal("wrong quota")
	}
	f.server.dropAdventureActivities(schedule)
	if len(f.round.items) != 3 {
		t.Fatal("final clear repeated batch")
	}
	args := activityLandingArgs(f.round, f.round.items[activitySceneKey{ItemID: item.ItemID, Row: item.Row, Col: item.Col}])
	args[0] = "77"
	if err = f.server.recordActivityLanding(f.owner, args, time.Now()); err == nil {
		t.Fatal("old stage accepted")
	}
	if _, err = b.FinalizePendingVictory(); err != nil {
		t.Fatal(err)
	}
	if err = f.pickup(t, f.peer, item, "after-final"); err == nil {
		t.Fatal("pickup after final settlement")
	}
}
