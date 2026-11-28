package persistence

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestFinalDailyExperienceQuotaCommitsOtherRewardsAndNoReplay(t *testing.T) {
	store := newRankingTestStore(t)
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 100_000 })
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point, profile.GameInfo.Money, profile.GameInfo.ExtPoint = 1000, 100, 4_000_000_000
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	day := time.Now().In(rankingLocation).Format("2006-01-02")
	if _, err := store.db.Exec(`INSERT INTO player_daily_increases(uin,day,points,courage) VALUES(1,?,99990,0)`, day); err != nil {
		t.Fatal(err)
	}
	profile.GameInfo.Point += 40_000
	profile.GameInfo.Money += 73
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20052, 1)}
	profiles, stages := map[uint32]game.PlayerProfile{1: profile}, map[uint32]uint32{1: 77}
	nonce := strings.Repeat("a", 32)
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(t.Context(), 1)
	if err != nil || got.GameInfo.Point != 1010 || got.GameInfo.Money != 173 || got.GameInfo.ExtPoint != 4_000_000_000 || len(got.Inventory) != 1 {
		t.Fatalf("daily final clamp changed other rewards %+v %v", got, err)
	}
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("replay %v", err)
	}
	if allowed, err := store.PreviewCompetitiveExperience(t.Context(), 1, 40_000, time.Now()); err != nil || allowed != 0 {
		t.Fatalf("preview consumed/bypassed final quota %d %v", allowed, err)
	}
	if err := store.ApplyChatIdleReward(t.Context(), 1, 9999, 500_000); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load(t.Context(), 1)
	if err != nil || got.GameInfo.Point != 1010 || got.GameInfo.ExtPoint != 4_000_500_000 {
		t.Fatalf("quota blocked courage or chat bypassed EXP %+v %v", got.GameInfo, err)
	}
	got.GameInfo.ExtPoint += 1_000_000
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{1: got}, nil, map[uint32]uint32{1: 78}, nonce); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load(t.Context(), 1)
	if err != nil || got.GameInfo.Point != 1010 || got.GameInfo.ExtPoint != 4_001_500_000 {
		t.Fatalf("adventure courage was limited %+v %v", got.GameInfo, err)
	}
}

func TestFinalDailyExperienceRollbackRetryAndLiveQuota(t *testing.T) {
	store := newRankingTestStore(t)
	var limit atomic.Uint32
	limit.Store(100_000)
	store.SetCompetitiveDailyExperienceLimit(limit.Load)
	initial := game.DefaultPlayerProfile()
	if err := store.Save(t.Context(), 1, initial); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`CREATE TRIGGER fail_final_exp_inventory BEFORE INSERT ON player_inventory BEGIN SELECT RAISE(ABORT,'fixture failure'); END`); err != nil {
		t.Fatal(err)
	}
	profile := initial
	profile.GameInfo.Point = 150_000
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20052, 1)}
	profiles, stages := map[uint32]game.PlayerProfile{1: profile}, map[uint32]uint32{1: 88}
	nonce := strings.Repeat("b", 32)
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce); err == nil {
		t.Fatal("injected failure accepted")
	}
	got, err := store.Load(t.Context(), 1)
	if err != nil || got.GameInfo.Point != 0 {
		t.Fatalf("failed award committed %+v %v", got, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER fail_final_exp_inventory`); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load(t.Context(), 1)
	if err != nil || got.GameInfo.Point != 100_000 {
		t.Fatalf("retry did not clip final quota %+v %v", got.GameInfo, err)
	}
	limit.Store(250_000)
	if allowed, err := store.PreviewCompetitiveExperience(t.Context(), 1, 200_000, time.Now()); err != nil || allowed != 150_000 {
		t.Fatalf("live increase not used %d %v", allowed, err)
	}
	limit.Store(50_000)
	if allowed, err := store.PreviewCompetitiveExperience(t.Context(), 1, 1, time.Now()); err != nil || allowed != 0 {
		t.Fatalf("live decrease not used %d %v", allowed, err)
	}
	got, err = store.Load(t.Context(), 1)
	if err != nil || got.GameInfo.Point != 100_000 {
		t.Fatal("reducing the quota subtracted already earned EXP")
	}
}

func TestFinalDailyExperienceUTC8MidnightAndTaskShareQuota(t *testing.T) {
	store := newRankingTestStore(t)
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 100_000 })
	if err := store.Save(t.Context(), 1, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`INSERT INTO player_daily_increases(uin,day,points,courage) VALUES(1,'2026-10-05',99990,0)`); err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		at   string
		want uint32
	}{{"2026-10-05T15:59:59.999Z", 10}, {"2026-10-05T16:00:00Z", 100_000}} {
		at, _ := time.Parse(time.RFC3339Nano, test.at)
		got, err := competitiveExperienceAllowanceTx(t.Context(), tx, 1, 200_000, 100_000, at)
		if err != nil || got != test.want {
			t.Fatalf("midnight %s: %d %v", test.at, got, err)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	day := time.Now().In(rankingLocation).Format("2006-01-02")
	if _, err := store.db.Exec(`INSERT INTO player_daily_increases(uin,day,points,courage) VALUES(1,?,100000,0) ON CONFLICT(uin,day) DO UPDATE SET points=100000`, day); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureDailyTasks(t.Context(), 1, day, []TaskSeed{{TaskID: 1, ProgressSlots: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateDailyTasks(t.Context(), 1, day, func(rows []TaskRecord) error { rows[0].State = TaskStateCompleted; return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := store.ClaimTask(t.Context(), 1, day, 1, TaskReward{Points: 9999, Honor: 7, Items: []game.ItemInfo{game.NewPermanentItemInfo(294, 5)}})
	if err != nil || got.GameInfo.Point != 0 || got.Honor != 7 || len(got.Inventory) != 1 || got.Inventory[0].NumOfItem != 5 {
		t.Fatalf("task quota blocked non-EXP rewards %+v %v", got, err)
	}
}
