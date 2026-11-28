package probe

import (
	"fmt"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestActivityScheduledDropsAndSharedCells(t *testing.T) {
	catalog := bossLimitClientCatalog(t)
	now := time.Now()
	friday := now.In(activities.Beijing)
	for friday.Weekday() != time.Friday {
		friday = friday.AddDate(0, 0, 1)
	}
	for _, eventID := range []string{activities.HalloweenID, activities.StarfleeceActivityID} {
		for _, mode := range []string{"competitive", "boss", "adventure"} {
			for _, day := range []struct {
				name         string
				offset, want int
			}{{"weekday", 0, 2}, {"saturday", 1, 3}, {"sunday-zero", 2, 0}, {"sunday-blank", 2, 2}, {"saturday-partial", 1, 3}} {
				t.Run(eventID+"/"+mode+"/"+day.name, func(t *testing.T) {
					f := newActivityProbeFixture(t, "")
					cleanupTestTCPSenders(t, f.server)
					cfg, err := f.server.playerStore.GetActivityConfig(t.Context(), eventID)
					if err != nil {
						t.Fatal(err)
					}
					cfg.StartsAt, cfg.EarnEndsAt, cfg.ClaimEndsAt = now.Add(-24*time.Hour), now.Add(14*24*time.Hour), now.Add(15*24*time.Hour)
					cfg.CleanupAt, cfg.Convert = cfg.ClaimEndsAt, nil
					weekday, saturday, sunday := uint32(2), uint32(3), uint32(0)
					if day.name == "saturday-partial" {
						weekday, saturday = 0, 5
					}
					weekend := activities.WeekendQuantities{SaturdayQuantity: &saturday, SundayQuantity: &sunday}
					if day.name == "sunday-blank" {
						weekend.SundayQuantity = nil
					}
					pool, material := activities.SourceBoss5, activities.CandyID
					if eventID == activities.StarfleeceActivityID {
						material = activities.StarfleeceStarID
					}
					source := activities.SourceCompetitive
					boss := uint16(0)
					switch mode {
					case "competitive":
						for i := range cfg.DropSources {
							rule := &cfg.DropSources[i]
							if rule.Source == source {
								rule.WeekendQuantities, rule.Quantity, rule.ChanceBPS = weekend, weekday, 10000
							}
						}
						if eventID == activities.HalloweenID {
							pool = source
						}
					case "boss":
						f.server.mapCatalog = catalog
						f.startRound(t, 78, 218, "golden_prince")
						cfg.BossDrops.Bosses = []activities.BossDropRule{{BossID: "golden_prince", Enabled: true, MinRealPlayers: 2, Drops: []activities.BossDropItem{
							{ID: "schedule", MapID: 218, Enabled: true, QuotaSource: pool, ItemID: material, ChanceBPS: 10000, Quantity: weekday, WeekendQuantities: weekend},
						}}}
						source, boss = activities.BossDropSource("golden_prince", "schedule"), 30001
					case "adventure":
						f.server.mapCatalog = catalog
						participants := []match.AdventureParticipant{{UIN: f.owner.UIN, PlayerID: 1, TeamID: 1}, {UIN: f.peer.UIN, PlayerID: 2, TeamID: 1}}
						b, err := match.NewAdventureBattleWithStage(77, 1601, 1, 1, 1, participants)
						if err != nil {
							t.Fatal(err)
						}
						f.server.initializeAdventureActivity(f.owner.RoomID, 77, 1601, b)
						if _, err = b.RecordNPCDeath(0); err != nil {
							t.Fatal(err)
						}
						if err = b.AdvanceStageWithRule(1606, 1, 1, 1, participants); err != nil {
							t.Fatal(err)
						}
						if !b.PublishWireStage(77, 88) {
							t.Fatal("stage publication")
						}
						f.owner.CurrentStageGameID, f.peer.CurrentStageGameID = 88, 88
						if _, err = b.RecordNPCDeath(0); err != nil {
							t.Fatal(err)
						}
						if _, err = b.BeginFinalStageVictory(); err != nil {
							t.Fatal(err)
						}
						f.round = f.server.activityRound(77)
						f.round.syncStageLocked()
						source = activities.SourceAdventureCandy
						cfg.Adventure.Routes[0].Candy = &activities.AdventureDropAmount{Quantity: weekday, ChanceBPS: 10000, WeekendQuantities: weekend}
					}
					if _, err = f.server.playerStore.SaveActivityConfig(t.Context(), cfg, "test"); err != nil {
						t.Fatal(err)
					}

					r := f.round
					_, cells, _ := f.server.mapCatalog.ActivityGeometry(r.mapID())
					if len(cells) < 6 {
						t.Fatal("fixture needs six legal cells")
					}
					for _, c := range cells[1:] {
						r.occupied[[2]byte{c.Row, c.Col}] = true
					}
					for i, id := range []uint32{uint32(sceneelement.SugarCoin100), uint32(sceneelement.Experience100), 32990, 34990, 1} {
						c := cells[i+1]
						var stamp uint32
						if id == 1 {
							stamp = r.elapsed() + 100000
						}
						r.reserveNativeDrop(game.GameItem{ItemID: id, Row: c.Row, Col: c.Col}, stamp)
					}
					dayAt := friday.AddDate(0, 0, day.offset)
					f.server.dropActivityAt(r, eventID, source, boss, dayAt)
					if len(r.items) != day.want {
						t.Fatalf("dropped %d, want %d", len(r.items), day.want)
					}
					if day.want == 0 {
						return
					}
					first := cells[0]
					if r.items[activitySceneKey{uint32(material), first.Row, first.Col}] == nil {
						t.Fatal("occupied cell selected before an empty cell")
					}
					f.landItems(t)
					var picked int
					for key, entry := range r.items {
						if key.ItemID != uint32(material) {
							t.Fatal("wrong activity material", key)
						}
						cell := [2]byte{key.Row, key.Col}
						for id := range r.nativeCellItems[cell] {
							if !(id == uint32(sceneelement.SugarCoin100) || id == uint32(sceneelement.Experience100)) {
								t.Fatal("stack on protected or pending drop", id)
							}
							wire, err := (game.PlayerItemEvent{PlayerID: f.owner.Profile.PlayerID, ItemID: id, PosX: uint16(key.Col)*40 + 20, PosY: uint16(key.Row)*40 + 20}).MarshalNetworkBinary()
							if err != nil {
								t.Fatal(err)
							}
							f.server.observeActivityEvent(r, f.owner.Profile.PlayerID, game.GameEvent{Schema: game.NotifyPlayerGetItem, Body: wire})
							if !r.occupied[cell] || len(r.nativeCellItems[cell]) != 0 {
								t.Fatal("ordinary pickup must leave the activity item reserved")
							}
						}
						args := nativePickupArgs(f, entry.Item)
						rid := fmt.Sprintf("schedule-%d-%d", key.Row, key.Col)
						if err := f.server.requestActivityPickup(f.owner, rid, args, time.Now()); err != nil {
							t.Fatal(err)
						}
						_, changed, err := f.server.confirmActivityPickup(f.owner, append(args, fmt.Sprint(f.owner.Profile.PlayerID)), time.Now())
						if err != nil || len(changed) != 1 || changed[0] != material {
							t.Fatalf("confirmed %v: %v", changed, err)
						}
						picked++
						profile, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
						if err != nil || inventoryQuantity(profile.Inventory, material) != uint32(picked) {
							t.Fatalf("after pickup %d: inventory %v, %v", picked, profile.Inventory, err)
						}
					}
					var state activities.State
					if eventID == activities.StarfleeceActivityID {
						state, err = f.server.playerStore.ActivityState(t.Context(), f.owner.UIN, eventID, time.Now())
						if err != nil {
							t.Fatal(err)
						}
					} else {
						state = f.state(t, f.owner)
					}
					if got := state.DailyCounts["drop:"+pool]; got != uint32(day.want) {
						t.Fatalf("shared quota used %d, want %d", got, day.want)
					}
				})
			}
		}
	}
}
