package probe

import (
	"math"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/gm"
)

func TestAdventureCalendarBeijingBoundaryAndIndependentPersonalBonuses(t *testing.T) {
	for _, tc := range []struct {
		name, at    string
		extra       float64
		vip         bool
		identity    uint32
		value, want uint32
	}{
		{"Friday_before_midnight", "2026-10-09T15:59:59Z", 0, false, 0, 100, 100},
		{"Saturday_midnight", "2026-10-09T16:00:00Z", 0, false, 0, 100, 200},
		{"Sunday_last_second", "2026-10-11T15:59:59Z", 0, false, 0, 100, 200},
		{"Monday_midnight", "2026-10-11T16:00:00Z", 0, false, 0, 100, 100},
		{"weekday_extra_one", "2026-10-09T12:00:00Z", 1, false, 0, 100, 200},
		{"weekend_extra_one", "2026-10-10T12:00:00Z", 1, false, 0, 100, 300},
		{"weekend_fraction", "2026-10-10T12:00:00Z", 0.25, false, 0, 101, 227},
		{"weekday_VIP", "2026-10-09T12:00:00Z", 0, true, 0, 100, 200},
		{"weekend_VIP", "2026-10-10T12:00:00Z", 0, true, 0, 100, 300},
		{"weekend_VIP_extra", "2026-10-10T12:00:00Z", 1, true, 0, 100, 400},
		{"purple", "2026-10-10T12:00:00Z", 0, false, uint32(game.IdentityPurpleDiamond), 100, 260},
		{"staff_diamond_deferred", "2026-10-10T12:00:00Z", 0, false, uint32(game.IdentityPatrol | game.IdentityPurpleDiamond), 100, 200},
		{"zero_not_resurrected", "2026-10-10T12:00:00Z", 100, true, 0, 0, 0},
		{"saturation", "2026-10-10T12:00:00Z", 100, true, 0, math.MaxUint32, math.MaxUint32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at, err := time.Parse(time.RFC3339, tc.at)
			if err != nil {
				t.Fatal(err)
			}
			store := gm.NewSettingsStore("")
			settings := store.Snapshot()
			settings.AdventureExperienceExtra = &tc.extra
			settings.ExperienceMultiplier = 9 // A competitive/Boss setting cannot enter adventure.
			if err := store.Update(settings); err != nil {
				t.Fatal(err)
			}
			server := &Server{config: Config{GMSettings: store}}
			profile := game.DefaultPlayerProfile()
			profile.Identity = tc.identity
			profile.Inventory = nil
			if tc.vip {
				profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
			}
			if got := server.applyAdventureAccountRewardMultipliers(profile, tc.value, at); got != tc.want {
				t.Fatalf("got %d want %d", got, tc.want)
			}
			// Existing Friday Boss/legacy account calendar remains separate.
			if tc.name == "Friday_before_midnight" {
				if n, d := accountCalendarRewardMultiplier(profile, at.In(adventureExperienceLocation)); n != 2 || d != 1 {
					t.Fatal("legacy calendar changed", n, d)
				}
			}
		})
	}
}

func TestAdventureCalendarDisplayWireAndDurableCredit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		day     int
		extra   float64
		balance int64
		want    uint32
	}{
		{"Monday_normal", 12, 0, application.AdventureProgressionBonusLimit, 100},
		{"Friday_normal", 9, 0, application.AdventureProgressionBonusLimit, 100},
		{"Saturday_normal", 10, 0, application.AdventureProgressionBonusLimit, 200},
		{"Sunday_normal", 11, 0, application.AdventureProgressionBonusLimit, 200},
		{"weekday_extra", 9, 1, application.AdventureProgressionBonusLimit, 200},
		{"weekend_extra", 10, 1, application.AdventureProgressionBonusLimit, 300},
		{"low_total_weekday", 9, 0, 1000, 200},
		{"low_total_weekend", 10, 0, 1000, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// This fixture consumed no prepared prop: the whole-party active-item
			// rule scales the display and the durable credit by the same 130%.
			tc.want = uint32(uint64(tc.want) * uint64(adventurereward.ItemUseExperiencePercent(0)) / 100)
			server, sessions, _, _ := adventurePenaltyParty(t, 1)
			actor := sessions[0]
			actor.Profile.Identity = 0
			actor.Profile.Inventory = nil
			actor.Profile.GameInfo.ExtPoint = tc.balance
			if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
				t.Fatal(err)
			}
			settings := gm.NewSettingsStore("")
			s := settings.Snapshot()
			s.AdventureExperienceExtra = &tc.extra
			s.ExperienceMultiplier = 9
			if err := settings.Update(s); err != nil {
				t.Fatal(err)
			}
			server.config.GMSettings = settings
			data := game.GameOverData{CodexAt: workbookTestTime(tc.day), GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{PlayerID: actor.Profile.PlayerID, Result: game.GameResultLoss, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields()}}}
			server.applyAdventurePetCourageBonus(&data, sessions)
			display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
				multiplier: 1, elapsedMS: 90_000, penaltiesEnabled: true, itemUse: server.adventureItemUseSnapshotForGame(88),
			})
			if display.Results[0].TotalFieldScore() != tc.want {
				t.Fatalf("display %d want %d", display.Results[0].TotalFieldScore(), tc.want)
			}
			wire, err := display.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := game.ParseGameOverData(wire)
			if err != nil || decoded.Results[0].TotalFieldScore() != tc.want {
				t.Fatal("wire mismatch", decoded, err)
			}
			settlement, err := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := server.prepareAdventureRoomSettlement(actor, settlement)
			if err != nil {
				t.Fatal(err)
			}
			prepared.settlement.Reward.WholeElapsedMS = 90_000
			before := actor.Profile.GameInfo
			if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
				t.Fatal(err)
			}
			stored, err := server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil || stored.GameInfo.ExtPoint-before.ExtPoint != int64(tc.want) || stored.GameInfo.Point != before.Point || stored.GameInfo.Degree != before.Degree {
				t.Fatal("durable/display mismatch or competitive balance changed", stored.GameInfo, err)
			}
			if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
				t.Fatal(err)
			}
			stored, err = server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil || stored.GameInfo.ExtPoint-before.ExtPoint != int64(tc.want) {
				t.Fatal("duplicate settlement credited twice", err)
			}
		})
	}
}
