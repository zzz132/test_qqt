package persistence

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

func seedCollectionReset(t *testing.T, store *PlayerStore, uin uint32) string {
	t.Helper()
	ctx := context.Background()
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "清空测试"
	profile.GameInfo.Money = 12345
	profile.GameInfo.Point = 54321
	profile.GameInfo.ExtPoint = 987654
	profile.GameInfo.WinNum = 7
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(22, 1), game.NewPermanentItemInfo(31, 8)}
	if err := store.CreateAccount(ctx, uin, profile, "reset-test12"); err != nil {
		t.Fatal(err)
	}
	pet, err := store.GrantPet(ctx, uin, 25909, "清空宠物")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetPetActive(ctx, uin, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	statements := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO player_loadouts(uin, role_id, slot, item_id) VALUES(?, 7, 'head_front', 22)`, []any{uin}},
		{`INSERT INTO player_recipes(uin, book_item_id, product_item_id, learned_utc) VALUES(?, 31, 22, '2026-10-01')`, []any{uin}},
		{`INSERT INTO player_pet_codex_activations(uin, pet_type_id, activated_unix, effective_day) VALUES(?, 25909, 1, '')`, []any{uin}},
		{`INSERT INTO player_pet_codex_activations(uin, pet_type_id, activated_unix, effective_day) VALUES(?, 25910, 1, '2099-01-01')`, []any{uin}},
		{`INSERT INTO player_pet_codex_daily VALUES(?, ?, 1, 100, 150, 200, 250, 500)`, []any{uin, petCodexDayKey(time.Now())}},
		{`INSERT INTO pet_codex_material_remainders VALUES(?, 31, 9000)`, []any{uin}},
		{`INSERT INTO pet_care_clock VALUES(?, 123, 456)`, []any{pet.PetID}},
		{`UPDATE local_players SET profile_json=json_set(profile_json, '$.future_field', 'preserved') WHERE uin=?`, []any{uin}},
	}
	for _, statement := range statements {
		if _, err = store.db.ExecContext(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	var raw string
	if err = store.db.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=?`, uin).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func assertCollectionsEmpty(t *testing.T, store *PlayerStore, uin uint32) {
	t.Helper()
	ctx := context.Background()
	profile, err := store.Load(ctx, uin)
	if err != nil || len(profile.Inventory) != 0 || profile.GameInfo.PetID != 0 {
		t.Fatalf("profile after reset = %+v, %v", profile, err)
	}
	pets, err := store.ListPets(ctx, uin)
	if err != nil || len(pets) != 0 {
		t.Fatalf("pets after reset = %v, %v", pets, err)
	}
	entries, err := store.ListPetCodex(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Acquired || entry.Activated || entry.Pending {
			t.Fatalf("retained codex entry: %+v", entry)
		}
	}
	for _, at := range []time.Time{time.Now(), time.Now().AddDate(0, 0, 1)} {
		bonuses, err := store.PetCodexBonusesAt(ctx, uin, at)
		if err != nil || len(bonuses) != 0 {
			t.Fatalf("codex bonuses after reset at %s = %v, %v", at, bonuses, err)
		}
	}
	for _, table := range []string{"player_loadouts", "player_recipes", "pet_codex_material_remainders"} {
		var count int
		if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE uin=?`, uin).Scan(&count); err != nil || count != 0 {
			t.Fatalf("retained %s rows = %d, %v", table, count, err)
		}
	}
}

func TestResetPlayerCollectionsPreservesAccountAndOtherPlayer(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	const target, other uint32 = 1000001, 1000002
	before := seedCollectionReset(t, store, target)
	otherBefore := seedCollectionReset(t, store, other)
	if err = store.ResetPlayerCollections(ctx, target, CollectionResetAudit{Actor: "test-gm", CodexScope: "all"}); err != nil {
		t.Fatal(err)
	}
	assertCollectionsEmpty(t, store, target)
	var after, otherAfter string
	if err = store.db.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=?`, target).Scan(&after); err != nil {
		t.Fatal(err)
	}
	var expected, actual map[string]any
	if err = json.Unmarshal([]byte(before), &expected); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(after), &actual); err != nil {
		t.Fatal(err)
	}
	expected["inventory"] = nil
	expected["game_info"].(map[string]any)["pet_id"] = float64(0)
	if !reflect.DeepEqual(expected, actual) {
		t.Fatalf("unrelated profile fields changed: expected %s; got %s", before, after)
	}
	if err = store.db.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=?`, other).Scan(&otherAfter); err != nil || otherBefore != otherAfter {
		t.Fatalf("other profile changed: %v", err)
	}
	otherProfile, err := store.Load(ctx, other)
	if err != nil || len(otherProfile.Inventory) != 2 || otherProfile.GameInfo.PetID == 0 {
		t.Fatalf("other inventory/pet changed: %+v, %v", otherProfile, err)
	}
	bonuses, err := store.PetCodexBonuses(ctx, other)
	if err != nil || len(bonuses) != 5 {
		t.Fatalf("other bonuses changed: %v, %v", bonuses, err)
	}
	iterations, salt, err := store.PasswordParameters(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	nonce := bytes.Repeat([]byte{0x5c}, accountauth.NonceSize)
	proof, err := accountauth.ClientProof([]byte("reset-test12"), salt, iterations, nonce, target)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := store.VerifyPasswordProof(ctx, target, nonce, proof); err != nil || !ok {
		t.Fatalf("credentials changed: %v", err)
	}
	logs, err := store.ListCollectionResetHistory(ctx, target)
	if err != nil || len(logs) != 1 || logs[0].Actor != "test-gm" || logs[0].InventoryKinds != 2 || logs[0].PetCount != 1 || logs[0].Status != "success" || logs[0].CodexScope != "all" {
		t.Fatalf("success log = %v, %v", logs, err)
	}
	var careCount int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM pet_care_clock`).Scan(&careCount); err != nil || careCount != 1 {
		t.Fatalf("pet care did not cascade exactly for target: %d, %v", careCount, err)
	}
	if err = store.ResetPlayerCollections(ctx, target, CollectionResetAudit{Actor: "test-gm", CodexScope: "all"}); err != nil {
		t.Fatalf("repeated reset: %v", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	assertCollectionsEmpty(t, store, target)
}

func TestResetPlayerCollectionsRollsBackAllAreas(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	before := seedCollectionReset(t, store, 1000001)
	if _, err = store.db.ExecContext(ctx, `CREATE TRIGGER fail_collection_reset BEFORE DELETE ON player_pet_codex_daily BEGIN SELECT RAISE(ABORT, 'reset failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = store.ResetPlayerCollections(ctx, 1000001, CollectionResetAudit{Actor: "test-gm", CodexScope: "all"}); err == nil {
		t.Fatal("injected reset failure was ignored")
	}
	var after string
	if err = store.db.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=1000001`).Scan(&after); err != nil || after != before {
		t.Fatalf("failed reset changed profile: %v", err)
	}
	for table, want := range map[string]int{
		"player_inventory": 2, "player_loadouts": 1, "player_recipes": 1, "player_pets": 1,
		"player_pet_codex": 1, "player_pet_codex_activations": 2, "player_pet_codex_daily": 1,
		"pet_codex_material_remainders": 1,
	} {
		var count int
		if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE uin=1000001`).Scan(&count); err != nil || count != want {
			t.Fatalf("failed reset changed %s: %d, %v", table, count, err)
		}
	}
	var careCount int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM pet_care_clock`).Scan(&careCount); err != nil || careCount != 1 {
		t.Fatalf("failed reset changed care clock: %d, %v", careCount, err)
	}
}

func TestResetPlayerCollectionsRequiresExistingAccount(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.ResetPlayerCollections(context.Background(), 1000001, CollectionResetAudit{Actor: "test-gm", CodexScope: "all"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing account = %v", err)
	}
}

func TestResetPlayerCollectionsOnlySCodexKeepsOtherBlessings(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1000001
	seedCollectionReset(t, store, uin)
	// Coldlight Horse is A rank: material +2.5%, intimacy +0.5% effective.
	// Keep a known intimacy case so catalog display-order changes cannot weaken this test.
	kept, ok := petplan.CodexByPetType(25912)
	if !ok || kept.Rank != petplan.RankA {
		t.Fatal("missing A-rank Coldlight Horse codex")
	}
	for _, statement := range []string{
		`INSERT OR IGNORE INTO player_pet_codex VALUES(?, ?, 1)`,
		`INSERT OR IGNORE INTO player_pet_codex_activations VALUES(?, ?, 1, '')`,
	} {
		if _, err = store.db.ExecContext(ctx, statement, uin, kept.PetTypeID); err != nil {
			t.Fatal(err)
		}
	}
	if err = store.ResetPlayerCollections(ctx, uin, CollectionResetAudit{Actor: "test-gm", CodexScope: "s"}); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{time.Now(), time.Now().AddDate(0, 0, 1)} {
		entries, err := store.ListPetCodexAt(ctx, uin, at)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, entry := range entries {
			if entry.Rank == petplan.RankS && (entry.Activated || entry.Acquired || entry.Pending) {
				t.Fatalf("S codex retained: %+v", entry)
			}
			if entry.PetTypeID == kept.PetTypeID {
				found = entry.Activated && entry.Acquired
			}
		}
		if !found {
			t.Fatal("non-S codex was lost")
		}
		bonuses, err := store.PetCodexBonusesAt(ctx, uin, at)
		// The catalog and stored snapshots retain raw rates; only the API's
		// intimacy percentage is reduced to one fifth (250 -> 50 basis points).
		expected := map[string]uint32{"材料": 250, "亲密": 50}
		if err != nil || !reflect.DeepEqual(bonuses, expected) {
			t.Fatalf("retained bonuses %v, %v want %v", bonuses, err, expected)
		}
		// Reset invalidates the daily cache but must not store the already-scaled
		// value and divide it a second time on the next read or next day.
		var material, intimacy uint32
		if err := store.db.QueryRowContext(ctx, `SELECT material_bps,intimacy_bps FROM player_pet_codex_daily WHERE uin=? AND day_key=?`, uin, petCodexDayKey(at)).Scan(&material, &intimacy); err != nil || material != 250 || intimacy != 250 {
			t.Fatalf("raw daily snapshot changed: material=%d intimacy=%d err=%v", material, intimacy, err)
		}
		cached, err := store.PetCodexBonusesAt(ctx, uin, at)
		if err != nil || !reflect.DeepEqual(cached, expected) {
			t.Fatalf("cached effective bonuses %v, %v want %v", cached, err, expected)
		}

	}
	profile, err := store.Load(ctx, uin)
	if err != nil || len(profile.Inventory) != 0 || profile.GameInfo.PetID != 0 {
		t.Fatal("S-only codex selection skipped inventory/pet clear")
	}
	pets, err := store.ListPets(ctx, uin)
	if err != nil || len(pets) != 0 {
		t.Fatal("S-only codex selection skipped pets")
	}
	logs, err := store.ListCollectionResetHistory(ctx, uin)
	if err != nil || len(logs) != 1 || logs[0].CodexScope != "s" {
		t.Fatalf("S scope log: %v %v", logs, err)
	}
}

func TestResetPlayerCollectionsLogFailurePreventsClear(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	before := seedCollectionReset(t, store, 1000001)
	if _, err = store.db.ExecContext(ctx, `CREATE TRIGGER fail_reset_log BEFORE INSERT ON gm_collection_resets BEGIN SELECT RAISE(ABORT,'audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = store.ResetPlayerCollections(ctx, 1000001, CollectionResetAudit{Actor: "test-gm", CodexScope: "all"}); err == nil {
		t.Fatal("clear committed without its log")
	}
	var after string
	if err = store.db.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=1000001`).Scan(&after); err != nil || after != before {
		t.Fatalf("audit failure altered profile: %v", err)
	}
	profile, err := store.Load(ctx, 1000001)
	if err != nil || len(profile.Inventory) != 2 || profile.GameInfo.PetID == 0 {
		t.Fatal("audit failure altered inventory/pet")
	}
	logs, err := store.ListCollectionResetHistory(ctx, 1000001)
	if err != nil || len(logs) != 0 {
		t.Fatalf("false success log: %v %v", logs, err)
	}
}
