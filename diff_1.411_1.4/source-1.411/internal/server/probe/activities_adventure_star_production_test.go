package probe

import (
	"context"
	"os"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"testing"
)

func TestActivityAdventureStarsPerSurvivingHumanProduction(t *testing.T) {
	for _, scenario := range []string{"two", "dead", "offline", "nonparticipant", "one", "zero"} {
		t.Run(scenario, func(t *testing.T) {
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
			cfg, err := f.server.playerStore.GetActivityConfig(context.Background(), activities.StarfleeceActivityID)
			if err != nil {
				t.Fatal(err)
			}
			level := &cfg.Adventure.Routes[0]
			level.Candy.ChanceBPS = 10000
			level.Candy.Quantity = 3
			if level.GiftBox != nil {
				level.GiftBox.ChanceBPS = 0
			}
			if _, err = f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "test"); err != nil {
				t.Fatal(err)
			}
			if _, err = b.RecordNPCDeath(0); err != nil {
				t.Fatal(err)
			}
			if scenario == "nonparticipant" {
				if _, err = b.RemoveParticipant(2, match.AdventureDepartureDisconnected); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = b.BeginFinalStageVictory(); err != nil {
				t.Fatal(err)
			}
			if scenario == "dead" {
				if _, err = b.RecordDeath(2); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "offline" || scenario == "zero" {
				f.peer.liveRoomID.Store(0)
			}
			if scenario == "zero" {
				f.owner.liveRoomID.Store(0)
			}

			if scenario == "one" {
				delete(f.round.humans, 2)
			}
			want := 6
			if scenario != "two" {
				want = 3
			}
			if scenario == "zero" {
				want = 0
			}
			f.server.dropActivity(f.round, activities.StarfleeceActivityID, activities.SourceAdventureCandy, 0)
			if len(f.round.items) != want {
				t.Fatalf("expected two independent humans times GM quantity3, got %d", len(f.round.items))
			}
			for _, entry := range f.round.items {
				if entry.Item.ItemID != uint32(activities.StarfleeceStarID) {
					t.Fatal("box rolled despite zero probability")
				}
			}

			f.server.dropActivity(f.round, activities.StarfleeceActivityID, activities.SourceAdventureCandy, 0)
			if len(f.round.items) != want {
				t.Fatal("duplicate final drop")
			}

		})
	}
}
