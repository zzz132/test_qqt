package persistence

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"qqtang/internal/protocol/game"
)

func chatIdleInventoryRows(t *testing.T, store *PlayerStore, uin uint32) []string {
	t.Helper()
	rows, err := store.db.Query(`SELECT printf('%d|%d|%d|%d|%d|%d|%d|%d',
		item_id,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period)
		FROM player_inventory WHERE uin=? ORDER BY item_id`, uin)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			t.Fatal(err)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestChatIdleRewardLeavesProtectedAccountTablesUntouched(t *testing.T) {
	store := newRankingTestStore(t)
	const uin = uint32(3305266360)
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point = 1000
	profile.GameInfo.ExtPoint = 4_000_000_000
	profile.GameInfo.Money = 4321
	profile.GameInfo.WinNum, profile.GameInfo.ExtWinNum = 9, 11
	profile.GameInfo = profile.GameInfo.WithDegreeDerivedFromPoints()
	orange := game.NewPermanentItemInfo(20052, 1)
	book := game.NewPermanentItemInfo(24052, 1)
	book.ItemStatus = game.ItemStatusLearnedRecipe
	expired := game.NewPermanentItemInfo(3939, 1)
	expired.BuyTime, expired.AvailPeriod = 1, 30*game.ItemPeriodSecondsPerDay
	profile.Inventory = []game.ItemInfo{orange, book, expired}
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`INSERT INTO player_recipes(uin,book_item_id,product_item_id,learned_utc) VALUES(?,24052,20052,'2026-10-01T00:00:00Z')`, uin); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`INSERT INTO player_loadouts(uin,role_id,slot,item_id) VALUES(?,7,0,3939)`, uin); err != nil {
		t.Fatal(err)
	}
	pet, err := store.GrantPet(t.Context(), uin, 2001, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE local_players SET profile_json=json_set(profile_json,
		'$.future_note','keep','$.game_info.future_score',777,'$.game_info.role_id',7) WHERE uin=?`, uin); err != nil {
		t.Fatal(err)
	}
	before := chatIdleInventoryRows(t, store, uin)
	for _, table := range []string{"player_inventory", "player_loadouts", "player_recipes", "player_pets"} {
		for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
			statement := `CREATE TRIGGER forbid_chat_` + table + `_` + operation + ` BEFORE ` + operation + ` ON ` + table + ` BEGIN SELECT RAISE(ABORT,'protected account table write'); END`
			if _, err := store.db.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := store.ApplyChatIdleReward(t.Context(), uin, 30, 60, BaseRankingChange{Points: 3, Courage: 3}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := game.ApplyCompetitiveExperience(profile.GameInfo, 30)
	want, _ = game.ApplyAdventureExperience(want, 60)
	want.RoleID = 0
	if loaded.GameInfo != want {
		t.Fatalf("reward changed non-reward fields or lost 64-bit courage: got %+v want %+v", loaded.GameInfo, want)
	}
	if got := chatIdleInventoryRows(t, store, uin); !reflect.DeepEqual(got, before) {
		t.Fatalf("durable inventory changed: %v -> %v", before, got)
	}
	for _, item := range loaded.Inventory {
		if item.ItemID == expired.ItemID {
			t.Fatal("expired rental appeared in client projection")
		}
	}
	pets, err := store.ListPets(t.Context(), uin)
	if err != nil || len(pets) != 1 || !reflect.DeepEqual(pets[0], pet) {
		t.Fatalf("pet changed: %v %v", pets, err)
	}
	var outer string
	var inner int
	var role any
	if err := store.db.QueryRow(`SELECT json_extract(profile_json,'$.future_note'),
		json_extract(profile_json,'$.game_info.future_score'),json_extract(profile_json,'$.game_info.role_id')
		FROM local_players WHERE uin=?`, uin).Scan(&outer, &inner, &role); err != nil || outer != "keep" || inner != 777 || role != nil {
		t.Fatalf("unknown fields/character persistence changed: %q %d %v %v", outer, inner, role, err)
	}
	var actualPoints, actualCourage, basePoints, baseCourage int64
	if err := store.db.QueryRow(`SELECT SUM(points),SUM(courage) FROM player_daily_increases WHERE uin=?`, uin).Scan(&actualPoints, &actualCourage); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow(`SELECT SUM(points_change),SUM(courage_change) FROM player_recent_base_changes WHERE uin=?`, uin).Scan(&basePoints, &baseCourage); err != nil {
		t.Fatal(err)
	}
	if actualPoints != 30 || actualCourage != 60 || basePoints != 3 || baseCourage != 3 {
		t.Fatalf("ranking rules changed: actual=%d/%d base=%d/%d", actualPoints, actualCourage, basePoints, baseCourage)
	}
}

func TestChatIdleRewardRankingFailureRollsBackThenRetriesOnce(t *testing.T) {
	store := newRankingTestStore(t)
	before := saveRankingTestProfile(t, store, 1, 1000, 2000)
	before.GameInfo.RoleID = 0
	if _, err := store.db.Exec(`CREATE TRIGGER reject_chat_correction BEFORE UPDATE ON player_recent_base_changes
		WHEN NEW.points_change<OLD.points_change BEGIN SELECT RAISE(ABORT,'injected ranking failure'); END`); err != nil {
		t.Fatal(err)
	}
	base := BaseRankingChange{Points: 3, Courage: 3}
	if err := store.ApplyChatIdleReward(t.Context(), 1, 30, 60, base); err == nil || !strings.Contains(err.Error(), "injected ranking failure") {
		t.Fatalf("ranking failure was not returned: %v", err)
	}
	loaded, err := store.Load(t.Context(), 1)
	if err != nil || loaded.GameInfo != before.GameInfo {
		t.Fatalf("failed award leaked balances: %+v %v", loaded.GameInfo, err)
	}
	for _, table := range []string{"player_daily_increases", "player_recent_base_changes"} {
		var count int
		if err := store.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("failed award leaked %s rows: %d %v", table, count, err)
		}
	}
	if _, err := store.db.Exec(`DROP TRIGGER reject_chat_correction`); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyChatIdleReward(t.Context(), 1, 30, 60, base); err != nil {
		t.Fatal(err)
	}
	loaded, err = store.Load(t.Context(), 1)
	if err != nil || loaded.GameInfo.Point != 1030 || loaded.GameInfo.ExtPoint != 2060 {
		t.Fatalf("retry did not award exactly once: %+v %v", loaded.GameInfo, err)
	}
}

func TestChatIdleRewardConcurrentCreditsAndCaps(t *testing.T) {
	for _, capped := range []bool{false, true} {
		t.Run(map[bool]string{false: "additive", true: "capped"}[capped], func(t *testing.T) {
			store := newRankingTestStore(t)
			profile := game.DefaultPlayerProfile()
			profile.GameInfo.Point, profile.GameInfo.ExtPoint = 1000, 4_000_000_000
			if capped {
				profile.GameInfo.Point = game.MaxPlayerExperience - 5
				profile.GameInfo.ExtPoint = game.MaxAdventureExperience - 8
			}
			profile.GameInfo = profile.GameInfo.WithDegreeDerivedFromPoints()
			if err := store.Save(t.Context(), 1, profile); err != nil {
				t.Fatal(err)
			}
			const workers, iterations = 8, 12
			errors := make(chan error, workers)
			var wg sync.WaitGroup
			for worker := 0; worker < workers; worker++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := 0; i < iterations; i++ {
						if err := store.ApplyChatIdleReward(t.Context(), 1, 30, 60, BaseRankingChange{Points: 3, Courage: 3}); err != nil {
							errors <- err
							return
						}
					}
				}()
			}
			wg.Wait()
			close(errors)
			for err := range errors {
				t.Fatal(err)
			}
			want, _ := game.ApplyCompetitiveExperience(profile.GameInfo, workers*iterations*30)
			want, _ = game.ApplyAdventureExperience(want, workers*iterations*60)
			want.RoleID = 0
			loaded, err := store.Load(t.Context(), 1)
			if err != nil || loaded.GameInfo != want {
				t.Fatalf("concurrent credits lost or overflowed: %+v want %+v %v", loaded.GameInfo, want, err)
			}
			var basePoints, baseCourage int64
			if err := store.db.QueryRow(`SELECT SUM(points_change),SUM(courage_change) FROM player_recent_base_changes WHERE uin=1`).Scan(&basePoints, &baseCourage); err != nil || basePoints != workers*iterations*3 || baseCourage != workers*iterations*3 {
				t.Fatalf("base cap rule changed: %d/%d %v", basePoints, baseCourage, err)
			}
		})
	}
}

func TestChatIdleRewardInvalidOrCancelledRequestDoesNotCreateAccount(t *testing.T) {
	store := newRankingTestStore(t)
	if err := store.ApplyChatIdleReward(t.Context(), 42, 3, 3); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown account: %v", err)
	}
	if err := store.ApplyChatIdleReward(t.Context(), 0, 3, 3); err == nil {
		t.Fatal("zero UIN accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := store.ApplyChatIdleReward(ctx, 42, 3, 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled award: %v", err)
	}
}

func TestChatIdleRewardRejectsInvalidGameInfoShapeWithoutPartialCredit(t *testing.T) {
	for _, shape := range []string{"missing", "null", "array", "string", "number"} {
		t.Run(shape, func(t *testing.T) {
			store := newRankingTestStore(t)
			saveRankingTestProfile(t, store, 1, 1000, 2000)
			statement := `UPDATE local_players SET profile_json=json_remove(profile_json,'$.game_info') WHERE uin=1`
			if shape != "missing" {
				value := map[string]string{"null": "null", "array": "[]", "string": `"invalid"`, "number": "12"}[shape]
				statement = `UPDATE local_players SET profile_json=json_set(profile_json,'$.game_info',json('` + value + `')) WHERE uin=1`
			}
			if _, err := store.db.Exec(statement); err != nil {
				t.Fatal(err)
			}
			var before, after string
			if err := store.db.QueryRow(`SELECT profile_json FROM local_players WHERE uin=1`).Scan(&before); err != nil {
				t.Fatal(err)
			}
			if err := store.ApplyChatIdleReward(t.Context(), 1, 30, 60, BaseRankingChange{Points: 3, Courage: 3}); err == nil || !strings.Contains(err.Error(), "game_info object") {
				t.Fatalf("invalid %s game_info accepted: %v", shape, err)
			}
			if err := store.db.QueryRow(`SELECT profile_json FROM local_players WHERE uin=1`).Scan(&after); err != nil || after != before {
				t.Fatalf("rejected record was changed: %v", err)
			}
		})
	}
}
