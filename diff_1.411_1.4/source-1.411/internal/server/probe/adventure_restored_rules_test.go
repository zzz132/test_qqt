package probe

import (
	"database/sql"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func restoredAdventureResult(player uint16, base uint32) game.GameResultData {
	return game.GameResultData{PlayerID: player, Result: game.GameResultLoss,
		Fields: (game.AdventureResultStatistics{KillScore: base}).GameResultFields()}
}

func TestRestoredAdventureEquipmentPetCodexGroupedAndDurable(t *testing.T) {
	server, sessions, _, _ := adventurePenaltyParty(t, 1)
	actor := sessions[0]
	actor.Profile.Identity, actor.Profile.Inventory = 0, nil
	actor.Profile.GameInfo.ExtPoint = application.AdventureProgressionBonusLimit
	actor.SelectedRoleID = 7
	worn := game.NewPermanentItemInfo(3939, 1)
	worn.ItemStatus, worn.ItemRoleID = game.ItemStatusActive, 7
	actor.Profile.Inventory = []game.ItemInfo{worn}
	if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
		t.Fatal(err)
	}
	server.itemEffectCatalog = itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{
		{ID: 3939, RegistryCategory: "npack", Description: "所获勇气增加20%"},
	}))
	server.petCardItemByType = map[uint32]uint16{25030: 28042}
	pet, err := server.playerStore.GrantPet(t.Context(), actor.UIN, 25030, "至尊火麒麟") // innate courage +10%, no courage chance
	if err != nil {
		t.Fatal(err)
	}
	if _, err = server.playerStore.SetPetActive(t.Context(), actor.UIN, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	releaseCodexProbePetAt(t, server.playerStore, actor.UIN, 25906, time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC)) // actual codex courage +5%
	actor.Profile, err = server.playerStore.Load(t.Context(), actor.UIN)
	if err != nil {
		t.Fatal(err)
	}
	data := game.GameOverData{CodexAt: time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC),
		GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{restoredAdventureResult(actor.Profile.PlayerID, 10001)}}
	server.applyAdventurePetCourageBonus(&data, sessions)
	// Cosmetic 3939 leaves base 10001 unchanged; pet10% + codex5% give 11501.
	const want uint32 = 11501
	if got := data.Results[0].TotalFieldScore(); got != want {
		t.Fatalf("equipment x (pet + codex) got %d want %d", got, want)
	}
	// No prepared prop was consumed in this fixture, so the whole-party rule
	// scales the ordinary credit once for display and SQLite alike.
	itemUse := server.adventureItemUseSnapshotForGame(88)
	wantCredit := itemUse.apply(want)
	display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
		multiplier: 1, elapsedMS: 80 * 60 * 1000, penaltiesEnabled: true, itemUse: itemUse,
	})
	wire, err := display.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := game.ParseGameOverData(wire)
	if err != nil || decoded.Results[0].TotalFieldScore() != wantCredit {
		t.Fatal("long journey/wire changed restored reward", decoded, err)
	}
	settlement, err := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := server.prepareAdventureRoomSettlement(actor, settlement)
	if err != nil {
		t.Fatal(err)
	}
	prepared.settlement.Reward.WholeElapsedMS = 80 * 60 * 1000
	before := actor.Profile.GameInfo
	for attempt := 0; attempt < 2; attempt++ {
		if err = server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
			t.Fatal(err)
		}
		stored, loadErr := server.playerStore.Load(t.Context(), actor.UIN)
		if loadErr != nil || stored.GameInfo.ExtPoint-before.ExtPoint != int64(wantCredit) || stored.GameInfo.Point != before.Point || stored.GameInfo.Degree != before.Degree {
			t.Fatalf("attempt %d display/SQLite mismatch or competitive changed: %+v, %v", attempt, stored.GameInfo, loadErr)
		}
	}
}

func TestRestoredAdventureMarriageAddsTenthCourageForSpousesInSameMatch(t *testing.T) {
	server, first, second, _ := c29ProbeMarriageFixture(t)
	for _, actor := range []*connectionSession{first, second} {
		actor.Profile.Identity, actor.Profile.Inventory = 0, nil
	}
	at := time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC)
	makeData := func() game.GameOverData {
		return game.GameOverData{CodexAt: at, GameMode: game.SettlementGameModeAdventure,
			Results: []game.GameResultData{restoredAdventureResult(first.Profile.PlayerID, 10000), restoredAdventureResult(second.Profile.PlayerID, 10000)}}
	}
	// The fixture's fresh marriage is level 1, so the restored tenth-scale
	// table grants 80bp (0.8%) instead of the historical 8%.
	data := makeData()
	server.applyAdventurePetCourageBonus(&data, []*connectionSession{first, second})
	for _, result := range data.Results {
		if got := result.TotalFieldScore(); got != 10080 {
			t.Fatalf("same-match marriage courage: got %d want10080", got)
		}
	}
	data = makeData()
	server.applyAdventurePetCourageBonus(&data, []*connectionSession{first})
	if got := data.Results[0].TotalFieldScore(); got != 10000 {
		t.Fatalf("absent spouse granted %d", got)
	}
	if bonuses := server.marriageExperienceBonuses([]*connectionSession{first, second}); len(bonuses) != 0 || addMarriageExperienceBonus(10000, 75) != 10000 {
		t.Fatal("competitive marriage policy was changed")
	}
}

func TestRestoredAdventureIgnoresCachedDifficultyForExperience(t *testing.T) {
	server, sessions, _, _ := adventurePenaltyParty(t, 1)
	actor := sessions[0]
	actor.Profile.Identity, actor.Profile.Inventory = 0, nil
	actor.Profile.GameInfo.ExtPoint = game.AdventureRanks()[33].MinPoints
	battle, err := match.NewAdventureBattleWithStage(88, 1649, 1, 1, actor.Profile.PlayerID,
		[]match.AdventureParticipant{{UIN: actor.UIN, PlayerID: actor.Profile.PlayerID, TeamID: 1, ExtPoint: actor.Profile.GameInfo.ExtPoint}})
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.SetDifficulty(9); err != nil {
		t.Fatal(err)
	}
	data := game.GameOverData{CodexAt: time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC),
		GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{restoredAdventureResult(actor.Profile.PlayerID, 10000)}}
	server.applyAdventurePetCourageBonus(&data, sessions, battle)
	if got := data.Results[0].TotalFieldScore(); got != 10000 {
		t.Fatalf("cached difficulty must not award extra XP: got %d want10000", got)
	}
}

func TestRestoredAdventureFrozenMentorsCapAndEveryParticipantCredit(t *testing.T) {
	for _, low := range []int{0, 1, 3, 4} {
		t.Run(fmt.Sprintf("low%d", low), func(t *testing.T) {
			server, sessions, _, _ := adventurePenaltyParty(t, 4)
			server.config.EnableGameplayCompatibilityMode = true
			participants := make([]match.AdventureParticipant, 0, len(sessions))
			before := make(map[uint32]int64, len(sessions))
			for index, actor := range sessions {
				actor.Profile.Identity, actor.Profile.Inventory = 0, nil
				actor.Profile.GameInfo.ExtPoint = game.AdventureRanks()[33].MinPoints
				if index < low {
					actor.Profile.GameInfo.ExtPoint--
				}
				if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
					t.Fatal(err)
				}
				before[actor.UIN] = actor.Profile.GameInfo.ExtPoint
				participants = append(participants, match.AdventureParticipant{UIN: actor.UIN, PlayerID: actor.Profile.PlayerID,
					TeamID: 1, ExtPoint: actor.Profile.GameInfo.ExtPoint})
			}
			battle, err := match.NewAdventureBattleWithStage(88, 1649, 1, 1, 1, participants)
			if err != nil {
				t.Fatal(err)
			}
			server.battles[88] = battle
			if low != 0 {
				// A live level change does not alter the authoritative start snapshot.
				sessions[0].Profile.GameInfo.ExtPoint++
			}
			data := game.GameOverData{CodexAt: time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC), GameMode: game.SettlementGameModeAdventure}
			for _, actor := range sessions {
				data.Results = append(data.Results, restoredAdventureResult(actor.Profile.PlayerID, 10000))
			}
			server.applyAdventurePetCourageBonus(&data, sessions, battle)
			want := uint32(10000 + 1000*min(4, low))
			itemUse := server.adventureItemUseSnapshotForGame(88)
			wantCredit := itemUse.apply(want)
			display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
				multiplier: 1, elapsedMS: 90_000, penaltiesEnabled: true, itemUse: itemUse,
			})
			prepared := make([]preparedAdventureRoomSettlement, 0, len(sessions))
			for index, actor := range sessions {
				if got := display.Results[index].TotalFieldScore(); got != wantCredit {
					t.Fatalf("player%d display%d want%d", actor.Profile.PlayerID, got, wantCredit)
				}
				settlement, settleErr := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
				if settleErr != nil {
					t.Fatal(settleErr)
				}
				reward, prepareErr := server.prepareAdventureRoomSettlement(actor, settlement)
				if prepareErr != nil {
					t.Fatal(prepareErr)
				}
				reward.settlement.Reward.WholeElapsedMS = 90_000
				prepared = append(prepared, reward)
			}
			for attempt := 0; attempt < 2; attempt++ {
				if err = server.persistAdventureRoomSettlements(prepared); err != nil {
					t.Fatal(err)
				}
				for _, actor := range sessions {
					stored, loadErr := server.playerStore.Load(t.Context(), actor.UIN)
					if loadErr != nil || stored.GameInfo.ExtPoint-before[actor.UIN] != int64(wantCredit) {
						t.Fatalf("player%d attempt%d actual=%d want%d: %v", actor.Profile.PlayerID, attempt, stored.GameInfo.ExtPoint-before[actor.UIN], wantCredit, loadErr)
					}
				}
			}
		})
	}
}

func TestRestoredAdventureMarriageCourageUsesTenthTableAcrossLevels(t *testing.T) {
	for level := 0; level <= int(persistence.MarriageMaximumLevel); level++ {
		want := historicalAdventureMarriagePercent[level] * 10
		if got := adventureMarriageExperienceBasisPoints(uint16(level)); got != want {
			t.Fatalf("level%d got%dbp want%dbp", level, got, want)
		}
	}
	if adventureMarriageExperienceBasisPoints(math.MaxUint16) != 750 || addAdventureMarriageExperienceBasisPoints(math.MaxUint32, 750) != math.MaxUint32 || addAdventureMarriageExperienceBasisPoints(0, 750) != 0 || addAdventureMarriageExperienceBasisPoints(125, 80) != 126 || addAdventureMarriageExperienceBasisPoints(25, 80) != 25 {
		t.Fatal("adventure marriage courage does not follow the tenth-scale basis-point table")
	}
}

func TestRestoredAdventureContestRewardMultipliesEquipmentInsteadOfSharingRawBase(t *testing.T) {
	server, sessions, _, path := adventurePenaltyParty(t, 1)
	actor := sessions[0]
	actor.Profile.Identity, actor.Profile.Inventory = 0, nil
	actor.SelectedRoleID = 7
	server.itemEffectCatalog = itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{
		{ID: 3939, RegistryCategory: "npack", Description: "所获勇气增加20%"},
		// A test-only registered reward item keeps the multiplication-order
		// assertion independent of the disabled shop appearance's identity.
		{ID: 55002, RegistryCategory: "npack", Description: "所获勇气增加20%"},
	}))
	// Seed only this temporary database's already-sealed reward. The production
	// lookup still reads its own date/UIN row; no ranking algorithm is replaced.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	day := persistence.ContestDay(time.Now())
	if _, err = db.ExecContext(t.Context(), `INSERT INTO contest_reward_days(day,sealed_utc) VALUES(?,?)`, day, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(t.Context(), `INSERT INTO contest_courage_bonuses(day,uin,percent) VALUES(?,?,?)`, day, actor.UIN, 30); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		id   uint16
		want uint32
	}{{"cosmetic_ignores_old_text", 3939, 13000}, {"registered_reward_multiplies_before_contest", 55002, 15600}} {
		t.Run(tc.name, func(t *testing.T) {
			worn := game.NewPermanentItemInfo(tc.id, 1)
			worn.ItemStatus, worn.ItemRoleID = game.ItemStatusActive, 7
			actor.Profile.Inventory = []game.ItemInfo{worn}
			data := game.GameOverData{CodexAt: time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC),
				GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{restoredAdventureResult(actor.Profile.PlayerID, 10000)}}
			server.applyAdventurePetCourageBonus(&data, sessions)
			if got := data.Results[0].TotalFieldScore(); got != tc.want {
				t.Fatalf("item %d contest courage=%d want%d", tc.id, got, tc.want)
			}
		})
	}
}

func TestRestoredAdventureVIPWeekendAndGMDisplayedAsCredited(t *testing.T) {
	for _, tc := range []struct {
		name  string
		day   int
		vip   bool
		extra float64
		want  uint32
	}{{"weekend_vip", 24, true, 0, 30000}, {"weekend_vip_extra2", 24, true, 2, 50000},
		{"weekday_vip", 23, true, 0, 20000}, {"weekend_GM_unchanged", 24, false, 2, 40000}} {
		t.Run(tc.name, func(t *testing.T) {
			server, sessions, _, _ := adventurePenaltyParty(t, 1)
			actor := sessions[0]
			actor.Profile.Identity, actor.Profile.Inventory = 0, nil
			actor.Profile.GameInfo.ExtPoint = application.AdventureProgressionBonusLimit
			if tc.vip {
				actor.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(vipCardItemID, 1)}
			}
			if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
				t.Fatal(err)
			}
			settings := gm.NewSettingsStore("")
			configured := settings.Snapshot()
			configured.AdventureExperienceExtra = &tc.extra
			configured.ExperienceMultiplier = 9 // competitive setting stays independent
			if err := settings.Update(configured); err != nil {
				t.Fatal(err)
			}
			server.config.GMSettings = settings
			beforeSettings := settings.Snapshot()
			data := game.GameOverData{CodexAt: time.Date(2026, 10, tc.day, 4, 0, 0, 0, time.UTC),
				GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{restoredAdventureResult(actor.Profile.PlayerID, 10000)}}
			server.applyAdventurePetCourageBonus(&data, sessions)
			itemUse := server.adventureItemUseSnapshotForGame(88)
			wantCredit := itemUse.apply(tc.want)
			display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
				multiplier: 1, elapsedMS: 90_000, penaltiesEnabled: true, itemUse: itemUse,
			})
			if got := display.Results[0].TotalFieldScore(); got != wantCredit {
				t.Fatalf("display%d want%d", got, wantCredit)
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
			if err = server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
				t.Fatal(err)
			}
			stored, err := server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil || stored.GameInfo.ExtPoint-application.AdventureProgressionBonusLimit != int64(wantCredit) || !reflect.DeepEqual(beforeSettings, settings.Snapshot()) {
				t.Fatalf("credit mismatch or GM config mutated: %+v %v", stored.GameInfo, err)
			}
		})
	}
}
