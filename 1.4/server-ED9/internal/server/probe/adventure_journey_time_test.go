package probe

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/gm"
)

// Freeze a deterministic server endpoint through the real battle timeout API.
// Advancing its supplied now does not wait or alter the process/system clock.
func journeyProbeBattle(t *testing.T, server *Server, actor *connectionSession, mapID, elapsedMS uint32, dailyRouteID ...uint32) *match.AdventureBattle {
	t.Helper()
	party := []match.AdventureParticipant{{UIN: actor.UIN, PlayerID: actor.Profile.PlayerID, TeamID: 1, ExtPoint: actor.Profile.GameInfo.ExtPoint}}
	b, err := match.NewAdventureBattle(88, mapID, actor.Profile.PlayerID, party)
	if err != nil {
		t.Fatal(err)
	}
	var daily uint32
	if len(dailyRouteID) != 0 {
		daily = dailyRouteID[0]
	}
	if err = b.SetCourageRewardPolicy(adventurereward.ForMap(mapID, daily, "2026-10-24")); err != nil {
		t.Fatal(err)
	}
	if err = b.ConfigureTimeLimit(time.Duration(elapsedMS) * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if result, err := b.ConcludeTimeout(b.Deadline()); err != nil || !result.NewlyConcluded || b.ElapsedMilliseconds() != elapsedMS {
		t.Fatal("authoritative endpoint did not freeze", result, err, b.ElapsedMilliseconds())
	}
	server.battles[88] = b
	return b
}

func TestRouteJourneyDailyMechanicalAndForestKeepTimeFactorSeparate(t *testing.T) {
	for _, tc := range []struct {
		id, mapID, elapsed, want uint32
		storedMultiplier         float64
	}{
		{3, 1612, 300_000, 600, 6}, {3, 1612, 300_001, 1200, 6},
		{13, 1800, 720_000, 300, 3}, {13, 1800, 720_001, 600, 3},
	} {
		t.Run(fmt.Sprintf("route%d/elapsed%d", tc.id, tc.elapsed), func(t *testing.T) {
			server, sessions, _, _ := adventurePenaltyParty(t, 1)
			server.config.EnableGameplayCompatibilityMode = true
			actor := sessions[0]
			actor.Profile.Identity, actor.Profile.Inventory = 0, nil
			actor.Profile.GameInfo.ExtPoint = max(application.AdventureProgressionBonusLimit, game.AdventureRanks()[33].MinPoints)
			if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
				t.Fatal(err)
			}
			b := journeyProbeBattle(t, server, actor, tc.mapID, tc.elapsed, tc.id)
			if multiplier := b.CourageRewardPolicy().Multiplier(); multiplier != tc.storedMultiplier || !adventurereward.ValidMultiplier(multiplier) || adventurereward.ValidMultiplier(12) {
				t.Fatal("time factor was put inside a widened original multiplier", multiplier)
			}
			data := game.GameOverData{CodexAt: time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC), GameMode: game.SettlementGameModeAdventure,
				Results: []game.GameResultData{restoredAdventureResult(actor.Profile.PlayerID, 100)}}
			server.applyAdventurePetCourageBonus(&data, sessions, b)
			journeyProbeCredit(t, server, actor, b, data, tc.want)
		})
	}
}

func journeyProbeCredit(t *testing.T, server *Server, actor *connectionSession, battle *match.AdventureBattle, data game.GameOverData, want uint32) {
	t.Helper()
	// A journey without a consumed prepared prop still carries the
	// whole-party 130% rule; it is applied once to the final positive award
	// for the wire display and the durable row alike.
	want = adventureItemUseSnapshotFor(battle).apply(want)
	before, err := server.playerStore.Load(t.Context(), actor.UIN)
	if err != nil {
		t.Fatal(err)
	}
	display := server.adventureRewardDisplay(data, battle)
	if got := display.Results[0].TotalFieldScore(); got != want || display.Results[0].Point != 0 {
		t.Fatalf("display %d want%d", got, want)
	}
	wire, err := display.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := game.ParseGameOverData(wire)
	if err != nil || decoded.Results[0].TotalFieldScore() != want {
		t.Fatal("wire roundtrip differs", decoded, err)
	}
	settlement, err := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := server.prepareAdventureRoomSettlement(actor, settlement)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.settlement.Reward.RouteID != battle.CourageRewardPolicy().RouteID || prepared.settlement.Reward.WholeElapsedMS != battle.ElapsedMilliseconds() {
		t.Fatal("live snapshot lost original route or trusted time", prepared.settlement.Reward)
	}
	for range 2 {
		if err = server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
			t.Fatal(err)
		}
		after, err := server.playerStore.Load(t.Context(), actor.UIN)
		if err != nil || after.GameInfo.ExtPoint-before.GameInfo.ExtPoint != int64(want) || after.GameInfo.Point != before.GameInfo.Point || after.GameInfo.Degree != before.GameInfo.Degree || after.GameInfo.Money != before.GameInfo.Money || !reflect.DeepEqual(after.Inventory, before.Inventory) {
			t.Fatalf("durable/retry mismatch or other balances changed: got%+v before%+v want%d err%v", after.GameInfo, before.GameInfo, want, err)
		}
	}
}

func TestRouteJourneyRealServerClockNineRoutesDisplayAndSQLite(t *testing.T) {
	for _, tc := range []struct {
		id, mapID, minutes uint32
		permanent          float64
	}{
		{1, 1601, 8, 1}, {2, 1607, 8, 2}, {3, 1612, 5, 3},
		{4, 1616, 12, 2}, {5, 1623, 6, 1}, {6, 1628, 6, 2},
		{7, 1633, 6, 1}, {12, 1649, 3, 1}, {13, 1800, 12, 1.5},
	} {
		for _, delta := range []int{-1, 0, 1} {
			t.Run(fmt.Sprintf("route%d/delta%d", tc.id, delta), func(t *testing.T) {
				server, sessions, _, _ := adventurePenaltyParty(t, 1)
				server.config.EnableGameplayCompatibilityMode = true
				actor := sessions[0]
				actor.Profile.Identity, actor.Profile.Inventory = 0, nil
				actor.Profile.GameInfo.ExtPoint = max(application.AdventureProgressionBonusLimit, game.AdventureRanks()[33].MinPoints)
				if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
					t.Fatal(err)
				}
				b := journeyProbeBattle(t, server, actor, tc.mapID, uint32(int(tc.minutes*60_000)+delta))
				data := game.GameOverData{Time: ^uint32(0), CodexAt: time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC), GameMode: game.SettlementGameModeAdventure,
					Results: []game.GameResultData{restoredAdventureResult(actor.Profile.PlayerID, 100)}}
				server.applyAdventurePetCourageBonus(&data, sessions, b)
				want := uint32(100 * tc.permanent)
				if delta > 0 {
					want *= 2
				}
				journeyProbeCredit(t, server, actor, b, data, want)
			})
		}
	}
}

func TestRouteJourneyForestPreservesPetLearnedCodexVIPWeekendAndGMGroups(t *testing.T) {
	for _, elapsed := range []uint32{720_000, 720_001} {
		t.Run(fmt.Sprint(elapsed), func(t *testing.T) {
			server, sessions, _, _ := adventurePenaltyParty(t, 1)
			server.config.EnableGameplayCompatibilityMode = true
			actor := sessions[0]
			actor.Profile.Identity = 0
			actor.Profile.GameInfo.ExtPoint = max(application.AdventureProgressionBonusLimit, game.AdventureRanks()[33].MinPoints)
			actor.SelectedRoleID = 7
			worn := game.NewPermanentItemInfo(3939, 1)
			worn.ItemStatus, worn.ItemRoleID = game.ItemStatusActive, 7
			actor.Profile.Inventory = []game.ItemInfo{worn, game.NewPermanentItemInfo(vipCardItemID, 1)}
			if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
				t.Fatal(err)
			}
			server.itemEffectCatalog = itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{
				{ID: 3939, RegistryCategory: "npack", Description: "所获勇气增加20%"},
				{ID: 27011, Kind: "pet-skill-book", Description: "增加所获得的勇气3%。"},
			}))
			server.petSkillItemByID = map[byte]uint16{81: 27011}
			server.petCardItemByType = map[uint32]uint16{25030: 28042}
			pet, err := server.playerStore.GrantPet(t.Context(), actor.UIN, 25030, "至尊火麒麟")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = server.playerStore.SetPetActive(t.Context(), actor.UIN, pet.PetID, true); err != nil {
				t.Fatal(err)
			}
			if err = server.playerStore.SetInventoryItem(t.Context(), actor.UIN, game.NewPermanentItemInfo(27011, 1)); err != nil {
				t.Fatal(err)
			}
			if _, _, err = server.playerStore.LearnPetSkillFromInventory(t.Context(), actor.UIN, pet.PetID, 27011, 81, 1); err != nil {
				t.Fatal(err)
			}
			releaseCodexProbePetAt(t, server.playerStore, actor.UIN, 25906, time.Date(2026, 10, 25, 4, 0, 0, 0, time.UTC))
			actor.Profile, err = server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil {
				t.Fatal(err)
			}
			settings := gm.NewSettingsStore("")
			configured := settings.Snapshot()
			extra := 2.0
			configured.AdventureExperienceExtra, configured.ExperienceMultiplier = &extra, 9
			if err = settings.Update(configured); err != nil {
				t.Fatal(err)
			}
			server.config.GMSettings = settings
			beforeSettings := settings.Snapshot()
			b := journeyProbeBattle(t, server, actor, 1800, elapsed)
			data := game.GameOverData{Time: ^uint32(0), CodexAt: time.Date(2026, 10, 31, 4, 0, 0, 0, time.UTC), GameMode: game.SettlementGameModeAdventure,
				Results: []game.GameResultData{restoredAdventureResult(actor.Profile.PlayerID, 10000)}}
			server.applyAdventurePetCourageBonus(&data, sessions, b)
			// Cosmetic 3939 contributes no bonus despite its old description.
			// 10000 * (1+innate.10+learned.03+codex.05)
			// * (weekday1+weekend1+VIP1+GM2) =59000, then forest1.5.
			if got := data.Results[0].TotalFieldScore(); got != 59_000 {
				t.Fatalf("existing additive pet/account groups changed: got%d want59000", got)
			}
			want := uint32(88_500)
			if elapsed > 720_000 {
				want *= 2
			}
			journeyProbeCredit(t, server, actor, b, data, want)
			if !reflect.DeepEqual(beforeSettings, settings.Snapshot()) {
				t.Fatal("experience settlement changed GM settings")
			}
		})
	}
}

func TestRouteJourneyNonAdventureDisplayAndInvalidOutcomesRemainClosed(t *testing.T) {
	server, sessions, _, _ := adventurePenaltyParty(t, 1)
	server.config.EnableGameplayCompatibilityMode = true
	b := journeyProbeBattle(t, server, sessions[0], 1800, 720_001)
	competitive := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Time: ^uint32(0), Results: []game.GameResultData{restoredAdventureResult(1, 100)}}
	if got := server.adventureRewardDisplay(competitive, b); !reflect.DeepEqual(got, competitive) {
		t.Fatal("adventure route bonus changed competitive wire")
	}
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{restoredAdventureResult(1, 100)}}
	data.Results[0].Result = game.GameResultCode(255)
	if _, err := adventureSettlementForPlayer(data, 1); err == nil {
		t.Fatal("invalid adventure outcome opened a reward path")
	}
}
