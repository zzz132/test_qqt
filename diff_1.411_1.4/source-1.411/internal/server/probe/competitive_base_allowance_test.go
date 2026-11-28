package probe

import (
	"database/sql"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func newCompetitiveBaseAllowanceFixture(t *testing.T) (*Server, *connectionSession, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	session := newChatSession(1_000_001, 1, 1, 1, nil, nil)
	session.CurrentGameID = 11
	session.departureRewardContext = &departureRewardContext{elapsedMS: 60_000}
	session.Profile.Identity = 0
	session.Profile.Inventory = nil
	session.Profile.GameInfo.PetID = 0
	if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
		t.Fatal(err)
	}
	settings := gm.NewSettingsStore("")
	current := settings.Snapshot()
	current.CompetitiveDailyPointCap = 1000
	if err := settings.Update(current); err != nil {
		t.Fatal(err)
	}
	// Exercise the normal award branch without introducing wall-clock waits.
	// Short-round zero-XP and boundary coverage has its own integration tests.
	server := &Server{
		config:      Config{GMSettings: settings, DailyPointRules: DailyPointRules{FullRatePoints: 1000, AboveRatePercent: 100}},
		playerStore: store, logWriter: io.Discard,
		itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover([]itemcatalog.Entry{
			{ID: 3913, Categories: []string{"bomb"}, Description: "携带此道具，所获积分增加7%。"},
			{ID: 27021, Kind: "pet-skill-book", Description: "增加所获得的积分3%。"},
			{ID: 27052, Kind: "pet-skill-book", Description: "有100%的概率使得获得的积分翻倍。"},
		})),
		petSkillItemByID: map[byte]uint16{111: 27021, 204: 27052},
	}
	return server, session, path
}

func equipCompetitiveAllowancePet(t *testing.T, server *Server, session *connectionSession, double bool) {
	t.Helper()
	pet, err := server.playerStore.GrantPet(t.Context(), session.UIN, 25001, "allowance-pet")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerStore.SetPetActive(t.Context(), session.UIN, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	session.Profile, err = server.playerStore.Load(t.Context(), session.UIN)
	if err != nil {
		t.Fatal(err)
	}
	books := []struct {
		itemID         uint16
		skillID, level byte
	}{{27021, 111, 1}}
	if double {
		if err := server.playerStore.SaveProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{session.UIN: session.Profile},
			map[uint32]persistence.PetGrowth{session.UIN: {PetID: pet.PetID, Experience: 20, Thresholds: []uint32{0, 20, 50}}}); err != nil {
			t.Fatal(err)
		}
		books = append(books, struct {
			itemID         uint16
			skillID, level byte
		}{27052, 204, 2})
	}
	for _, book := range books {
		if err := server.playerStore.SetInventoryItem(t.Context(), session.UIN, game.NewPermanentItemInfo(book.itemID, 1)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := server.playerStore.LearnPetSkillFromInventory(t.Context(), session.UIN, pet.PetID, book.itemID, book.skillID, book.level); err != nil {
			t.Fatal(err)
		}
	}
	session.Profile, err = server.playerStore.Load(t.Context(), session.UIN)
	if err != nil {
		t.Fatal(err)
	}
	session.Profile.PlayerID = 1
}

func assertCompetitiveAllowanceDaily(t *testing.T, server *Server, session *connectionSession, want uint32) {
	t.Helper()
	got, err := server.playerStore.DailyPointsEarned(t.Context(), session.UIN, time.Now().Format("2006-01-02"))
	if err != nil || got != want {
		t.Fatalf("daily allowance = %d, %v, want %d", got, err, want)
	}
}

func TestCompetitiveBaseAllowanceDependencyErrorDoesNotBookDaily(t *testing.T) {
	for _, tc := range []struct{ name, table, message string }{
		{"profile", "player_timed_purple_diamond", "load timed purple diamond"},
		{"pet", "player_pets", "load pets"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, session, path := newCompetitiveBaseAllowanceFixture(t)
			equipCompetitiveAllowancePet(t, server, session, false)
			day := time.Now().Format("2006-01-02")
			if err := server.playerStore.AddDailyPoints(t.Context(), session.UIN, day, 17); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			// Fail only the selected dependency; the daily ledger remains readable.
			if _, err := db.ExecContext(t.Context(), "ALTER TABLE "+tc.table+" RENAME TO allowance_unavailable"); err != nil {
				t.Fatal(err)
			}
			settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 100, PointCap: 200}
			_, _, rewardErr := server.competitiveSettlementRewardEffects(session, settlement, true)
			if _, err := db.ExecContext(t.Context(), "ALTER TABLE allowance_unavailable RENAME TO "+tc.table); err != nil {
				t.Fatal(err)
			}
			if rewardErr == nil || !strings.Contains(rewardErr.Error(), tc.message) {
				t.Fatalf("dependency error = %v, want %q", rewardErr, tc.message)
			}
			assertCompetitiveAllowanceDaily(t, server, session, 17)
			effects, _, err := server.competitiveSettlementRewardEffects(session, settlement, true)
			if err != nil || effects.BaseAllowance != 100 {
				t.Fatalf("retry effects = %+v, %v, want 100 allowed base points", effects, err)
			}
			assertCompetitiveAllowanceDaily(t, server, session, 117)
		})
	}
}

func TestCompetitiveBaseAllowanceExhaustedStillAwardsRawScenePoints(t *testing.T) {
	server, session, _ := newCompetitiveBaseAllowanceFixture(t)
	equipCompetitiveAllowancePet(t, server, session, true)
	if err := server.playerStore.AddDailyPoints(t.Context(), session.UIN, time.Now().Format("2006-01-02"), 2000); err != nil {
		t.Fatal(err)
	}
	settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 100, SceneExperience: 700, PointCap: 50, MoneyReward: 17}
	for _, commit := range []bool{false, true} {
		effects, money, err := server.competitiveSettlementRewardEffects(session, settlement, commit)
		if err != nil {
			t.Fatal(err)
		}
		if !effects.DailyPointsCapped || effects.BasePoints != 100 || effects.BaseAllowance != 0 || effects.FinalPoints != 0 ||
			effects.PetPercent != 3 || !effects.PetDoubleApplied || effects.ScenePoints != 700 {
			t.Fatalf("exhausted allowance effects = %+v, want raw scene 700 independently of pet bonuses and the zero base", effects)
		}
		if money.BaseValue != 17 || money.FinalValue != 17 {
			t.Fatalf("point allowance changed sugar coins: %+v", money)
		}
		assertCompetitiveAllowanceDaily(t, server, session, 2000)
	}
	if got := server.competitiveBaseRankingPoints(session, settlement); got != 750 {
		t.Fatalf("exhausted player's base ranking = %d, want capped raw 50 + raw scene 700", got)
	}
	prepared, err := server.prepareCompetitiveRoomSettlement(session, settlement, 0)
	if err != nil || prepared.pointEffects.FinalPoints != 700 || prepared.rankingBasePoints != 750 {
		t.Fatalf("prepared exhausted allowance = %+v, %v", prepared, err)
	}
	assertCompetitiveAllowanceDaily(t, server, session, 2000)
}

func TestCompetitiveBaseAllowanceRoundingAndUnboostedHourlyRanking(t *testing.T) {
	for _, tc := range []struct {
		name                                                          string
		native, divisor, cap, earned, source, allowed, bonus, ranking uint32
	}{
		// Cosmetic 3913 adds zero; only pet +3% boosts the allowed base.
		{"gm_before_division", 103, 2, 200, 100, 257, 64, 65, 58},
		{"cap_before_daily_tier", 401, 3, 101, 95, 1002, 53, 54, 108},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, session, _ := newCompetitiveBaseAllowanceFixture(t)
			equipCompetitiveAllowancePet(t, server, session, false)
			settings := server.config.GMSettings.Snapshot()
			settings.ExperienceMultiplier = 2.5
			if err := server.config.GMSettings.Update(settings); err != nil {
				t.Fatal(err)
			}
			server.config.DailyPointRules = DailyPointRules{PointDivisor: tc.divisor, FullRatePoints: 100, AboveRatePercent: 50}
			session.SelectedRoleID = 7
			equipment := game.NewPermanentItemInfo(3913, 1)
			equipment.ItemStatus, equipment.ItemRoleID = game.ItemStatusActive, 7
			session.Profile.Inventory = append(session.Profile.Inventory, equipment)
			if err := server.playerStore.Save(t.Context(), session.UIN, session.Profile); err != nil {
				t.Fatal(err)
			}
			if err := server.playerStore.AddDailyPoints(t.Context(), session.UIN, time.Now().Format("2006-01-02"), tc.earned); err != nil {
				t.Fatal(err)
			}
			settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: tc.native, SceneExperience: 7, PointCap: tc.cap, MoneyReward: 17}
			for range 2 {
				preview, _, err := server.competitiveSettlementRewardEffects(session, settlement, false)
				if err != nil || preview.BasePoints != tc.source || preview.BaseAllowance != tc.allowed ||
					preview.EquipmentPercent != 0 || preview.PetPercent != 3 || preview.FinalPoints != tc.bonus*legacyAccountCalendarBonus() {
					t.Fatalf("preview = %+v, %v, want source %d, allowance %d, boosted base %d", preview, err, tc.source, tc.allowed, tc.bonus*legacyAccountCalendarBonus())
				}
				assertCompetitiveAllowanceDaily(t, server, session, tc.earned)
			}
			prepared, err := server.prepareCompetitiveRoomSettlement(session, settlement, 0)
			if err != nil {
				t.Fatal(err)
			}
			wantAward := tc.bonus*legacyAccountCalendarBonus() + 7
			if prepared.pointEffects.BaseAllowance != tc.allowed || prepared.pointEffects.FinalPoints != wantAward || prepared.rankingBasePoints != tc.ranking {
				t.Fatalf("prepared allowance=%d award=%d ranking=%d, want %d/%d/%d", prepared.pointEffects.BaseAllowance, prepared.pointEffects.FinalPoints, prepared.rankingBasePoints, tc.allowed, wantAward, tc.ranking)
			}
			assertCompetitiveAllowanceDaily(t, server, session, tc.earned+tc.allowed)
			before := session.Profile.GameInfo.Point
			for range 2 {
				if err := server.persistCompetitiveRoomSettlements([]preparedCompetitiveRoomSettlement{prepared}); err != nil {
					t.Fatal(err)
				}
			}
			stored, err := server.playerStore.Load(t.Context(), session.UIN)
			wantCredited := (wantAward-7)*2 + 7 // Low-balance x2 excludes scene XP.
			if err != nil || stored.GameInfo.Point-before != wantCredited {
				t.Fatalf("stored increase=%d, %v, want %d", stored.GameInfo.Point-before, err, wantCredited)
			}
			assertCompetitiveAllowanceDaily(t, server, session, tc.earned+tc.allowed)
			rankings, err := server.playerStore.PlayerRankings(t.Context(), time.Now().Add(time.Second), 100)
			if err != nil {
				t.Fatal(err)
			}
			var ranked int64
			for _, hour := range rankings.Hourly {
				for _, row := range hour.Points {
					if row.UIN == session.UIN {
						ranked += row.Change
					}
				}
			}
			if ranked != int64(tc.ranking) {
				t.Fatalf("hourly ranking = %d, want raw divided/capped points + raw scene = %d", ranked, tc.ranking)
			}
		})
	}
}
