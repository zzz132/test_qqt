package persistence

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

func codexDailySeed(t *testing.T, store *PlayerStore, uins ...uint32) {
	t.Helper()
	for _, uin := range uins {
		profile := game.DefaultPlayerProfile()
		profile.Nickname = "图鉴昵称"
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
}

func codexDailyReleaseAt(t *testing.T, store *PlayerStore, uin, petType uint32, now time.Time) uint32 {
	t.Helper()
	pet, err := store.GrantPet(t.Context(), uin, petType, "保留获得记录")
	if err != nil {
		t.Fatal(err)
	}
	codexSetPetLevel(t, store, uin, pet.PetID, petplan.CodexReleaseMinimumLevel)
	if removed, err := store.DeletePetAt(t.Context(), uin, pet.PetID, now); err != nil || !removed {
		t.Fatalf("release %d: %t, %v", petType, removed, err)
	}
	return pet.PetID
}

func codexDailyTrackWrites(t *testing.T, store *PlayerStore) {
	t.Helper()
	for _, statement := range []string{
		`CREATE TABLE codex_snapshot_writes (count INTEGER NOT NULL)`,
		`INSERT INTO codex_snapshot_writes VALUES(0)`,
		`CREATE TRIGGER count_codex_insert AFTER INSERT ON player_pet_codex_daily BEGIN UPDATE codex_snapshot_writes SET count=count+1; END`,
		`CREATE TRIGGER count_codex_update AFTER UPDATE ON player_pet_codex_daily BEGIN UPDATE codex_snapshot_writes SET count=count+1; END`,
	} {
		if _, err := store.db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
}

func codexDailyWrites(t *testing.T, store *PlayerStore) int {
	t.Helper()
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT count FROM codex_snapshot_writes`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestPetCodexDailyBeijingMidnightAllFiveBonusesAndReleaseReplay(t *testing.T) {
	store, path := codexTestStore(t)
	const uin uint32 = 1_000_101
	codexDailySeed(t, store, uin)
	codexDailyTrackWrites(t, store)
	before := time.Date(2026, 10, 5, 23, 59, 59, 0, petCodexBeijing)
	after := before.Add(time.Second)
	var initialProfile string
	if err := store.db.QueryRowContext(t.Context(), `SELECT profile_json FROM local_players WHERE uin=?`, uin).Scan(&initialProfile); err != nil {
		t.Fatal(err)
	}
	initial, err := store.PetCodexDailySnapshotAt(t.Context(), uin, before.Add(-time.Hour))
	if err != nil || initial.ActivatedCount != 0 || len(initial.Bonuses()) != 0 {
		t.Fatalf("initial snapshot = %+v, %v", initial, err)
	}
	for _, pet := range petplan.AllCodex() {
		codexDailyReleaseAt(t, store, uin, pet.PetTypeID, before)
	}
	// Re-adopting and releasing a type on a later date must not push its first
	// effective date forward, or erase the original acquisition/activation.
	codexDailyReleaseAt(t, store, uin, petplan.AllCodex()[0].PetTypeID, before.AddDate(0, 0, 2))
	var activationCount int
	if err := store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM player_pet_codex_activations WHERE uin=? AND effective_day='2026-10-06'`, uin).Scan(&activationCount); err != nil || activationCount != 65 {
		t.Fatalf("original activation dates/count lost: %d, %v", activationCount, err)
	}
	daytime, err := store.PetCodexDailySnapshotAt(t.Context(), uin, before)
	if err != nil || daytime != initial || codexDailyWrites(t, store) != 1 {
		t.Fatalf("same-day releases recalculated today's bonuses: %+v, %v", daytime, err)
	}
	entries, err := store.ListPetCodexAt(t.Context(), uin, before)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.Acquired || entry.Activated || !entry.Pending {
			t.Fatalf("release did not remain pending: %+v", entry)
		}
	}
	next, err := store.PetCodexDailySnapshotAt(t.Context(), uin, after.In(time.FixedZone("Tokyo", 9*60*60)))
	want := map[string]uint32{"积分": 4800, "勇气": 5050, "糖币": 4300, "亲密": 910, "材料": 4600}
	if err != nil || next.DayKey != "2026-10-06" || next.ActivatedCount != 65 || !reflect.DeepEqual(next.Bonuses(), want) || codexDailyWrites(t, store) != 2 {
		t.Fatalf("midnight snapshot = %+v, %v", next, err)
	}
	// A delayed request from the previous day may not overwrite the new day.
	old, err := store.PetCodexDailySnapshotAt(t.Context(), uin, before)
	if err != nil || len(old.Bonuses()) != 0 || codexDailyWrites(t, store) != 2 {
		t.Fatalf("delayed previous-day lookup damaged new snapshot: %+v, %v", old, err)
	}
	var storedDay string
	if err := store.db.QueryRowContext(t.Context(), `SELECT MAX(day_key) FROM player_pet_codex_daily WHERE uin=?`, uin).Scan(&storedDay); err != nil || storedDay != next.DayKey {
		t.Fatalf("new day overwritten: %s, %v", storedDay, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for range 10 {
		persisted, err := reopened.PetCodexDailySnapshotAt(t.Context(), uin, after.Add(time.Hour))
		if err != nil || persisted != next || codexDailyWrites(t, reopened) != 2 {
			t.Fatalf("restart/same-day lookup recalculated snapshot: %+v, %v", persisted, err)
		}
	}
	var rows int
	var profile string
	if err := reopened.db.QueryRowContext(t.Context(), `SELECT count(*) FROM player_pet_codex_daily WHERE uin=?`, uin).Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("daily history grew unbounded: %d, %v", rows, err)
	}
	if err := reopened.db.QueryRowContext(t.Context(), `SELECT profile_json FROM local_players WHERE uin=?`, uin).Scan(&profile); err != nil || profile != initialProfile {
		t.Fatal("daily aggregation rewrote player profile or nickname")
	}
	for offset := 1; offset <= 4; offset++ {
		if _, err := reopened.PetCodexDailySnapshotAt(t.Context(), uin, after.AddDate(0, 0, offset)); err != nil {
			t.Fatal(err)
		}
	}
	if err := reopened.db.QueryRowContext(t.Context(), `SELECT count(*) FROM player_pet_codex_daily WHERE uin=?`, uin).Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("retained daily snapshots grew with successive dates: %d, %v", rows, err)
	}
}

func TestPetCodexDailyMigrationKeepsOldSameDayActivationsAndOwnership(t *testing.T) {
	store, path := codexTestStore(t)
	const uin uint32 = 1_000_102
	codexDailySeed(t, store, uin)
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, petCodexBeijing)
	owned, err := store.GrantPet(t.Context(), uin, 25909, "原有昵称")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`DROP TABLE player_pet_codex_activations`,
		`CREATE TABLE player_pet_codex_activations (uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE, pet_type_id INTEGER NOT NULL, activated_unix INTEGER NOT NULL, PRIMARY KEY(uin,pet_type_id))`,
	} {
		if _, err := store.db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	// Both a historic release and one earlier on upgrade day were already
	// active under the old code. An acquired-only third type stays inactive.
	for _, activation := range []struct {
		pet uint32
		at  time.Time
	}{{25909, now.AddDate(0, 0, -5)}, {25906, now.Add(-time.Hour)}} {
		if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_pet_codex_activations VALUES(?,?,?)`, uin, activation.pet, activation.at.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.GrantPet(t.Context(), uin, 25912, "仅获得未放生"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	bonuses, err := reopened.PetCodexBonusesAt(t.Context(), uin, now)
	want := map[string]uint32{"积分": 500, "糖币": 500, "勇气": 500, "亲密": 100}
	if err != nil || !reflect.DeepEqual(bonuses, want) {
		t.Fatalf("upgrade removed existing bonuses: %v, %v", bonuses, err)
	}
	if removed, err := reopened.DeletePetAt(t.Context(), uin, owned.PetID, now); err != nil || !removed {
		t.Fatalf("repeat old activation release: %t, %v", removed, err)
	}
	var effectiveDay string
	if err := reopened.db.QueryRowContext(t.Context(), `SELECT effective_day FROM player_pet_codex_activations WHERE uin=? AND pet_type_id=25909`, uin).Scan(&effectiveDay); err != nil || effectiveDay != "" {
		t.Fatalf("grandfathered activation delayed by repeat release: %q, %v", effectiveDay, err)
	}
	pets, err := reopened.ListPets(t.Context(), uin)
	if err != nil || len(pets) != 1 || pets[0].PetName != "仅获得未放生" {
		t.Fatalf("owned pet/name lost on migration: %+v, %v", pets, err)
	}
	codexSetPetLevel(t, reopened, uin, pets[0].PetID, petplan.CodexReleaseMinimumLevel)
	if removed, err := reopened.DeletePetAt(t.Context(), uin, pets[0].PetID, now); err != nil || !removed {
		t.Fatal(err)
	}
	still, err := reopened.PetCodexBonusesAt(t.Context(), uin, now)
	if err != nil || !reflect.DeepEqual(still, want) {
		t.Fatalf("post-upgrade release activated on the same day: %v, %v", still, err)
	}
	entries, err := reopened.ListPetCodexAt(t.Context(), uin, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.PetTypeID == 25912 && (!entry.Acquired || entry.Activated || !entry.Pending) {
			t.Fatalf("new activation should remain pending: %+v", entry)
		}
	}
	profile, err := reopened.Load(t.Context(), uin)
	if err != nil || profile.Nickname != "图鉴昵称" {
		t.Fatal("migration changed player nickname")
	}
}

func TestPetCodexDailyConcurrentStoresAggregateOnceAndRollbackFailure(t *testing.T) {
	store, path := codexTestStore(t)
	const uin uint32 = 1_000_103
	codexDailySeed(t, store, uin)
	codexDailyTrackWrites(t, store)
	now := time.Date(2026, 10, 6, 0, 0, 0, 0, petCodexBeijing)
	codexDailyReleaseAt(t, store, uin, 25909, now.Add(-time.Second))
	if _, err := store.db.ExecContext(t.Context(), `CREATE TRIGGER fail_codex_daily BEFORE INSERT ON player_pet_codex_daily BEGIN SELECT RAISE(ABORT,'snapshot failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PetCodexDailySnapshotAt(t.Context(), uin, now); err == nil || codexDailyWrites(t, store) != 0 {
		t.Fatal("failed snapshot was published")
	}
	if _, err := store.db.ExecContext(t.Context(), `DROP TRIGGER fail_codex_daily`); err != nil {
		t.Fatal(err)
	}
	second, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	start := make(chan struct{})
	results := make(chan error, 40)
	var wg sync.WaitGroup
	for index := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			chosen := store
			if index%2 != 0 {
				chosen = second
			}
			snapshot, err := chosen.PetCodexDailySnapshotAt(t.Context(), uin, now)
			if err == nil && (snapshot.PointBPS != 500 || snapshot.MoneyBPS != 500 || snapshot.ActivatedCount != 1) {
				err = errors.New("concurrent snapshot returned wrong bonuses")
			}
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	if codexDailyWrites(t, store) != 1 {
		t.Fatal("concurrent access aggregated/persisted the same account/day twice")
	}
}

func TestPetCodexDailyRewardTransactionsReuseSnapshotAndPreserveFractions(t *testing.T) {
	store, _ := codexTestStore(t)
	const first, second uint32 = 1_000_104, 1_000_105
	codexDailySeed(t, store, first, second)
	for index, uin := range []uint32{first, second} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		profile.Gender = byte(index)
		if index == 0 {
			profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(MarriageProposalItemID, 1))
		}
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateMarriageProposal(t.Context(), first, second, "图鉴夫妻测试"); err != nil {
		t.Fatal(err)
	}
	marriage, err := store.AnswerMarriageProposal(t.Context(), second, first, true)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Date(2026, 10, 5, 23, 59, 59, 0, petCodexBeijing)
	// A pet provides material +2.5%; an S pet provides shared intimacy +5%.
	codexDailyReleaseAt(t, store, first, 25912, before.AddDate(0, 0, -1))
	codexDailyReleaseAt(t, store, first, 25906, before.AddDate(0, 0, -1))
	for _, uin := range []uint32{first, second} {
		if _, err := store.PetCodexDailySnapshotAt(t.Context(), uin, before); err != nil {
			t.Fatal(err)
		}
	}
	// Hiding the source table proves that all reward paths use today's row,
	// rather than scanning activations again for each material/intimacy award.
	if _, err := store.db.ExecContext(t.Context(), `ALTER TABLE player_pet_codex_activations RENAME TO hidden_codex_activations`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PetCodexBonusesAt(t.Context(), first, before); err != nil {
		t.Fatal("point/courage/money path rescanned activation records", err)
	}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(21001, 1)}
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	projected, err := applyPetCodexMaterialsTx(t.Context(), tx, first, profile, map[uint32]uint32{21001: 1}, before)
	if err != nil || projected.Inventory[0].NumOfItem != 1 {
		t.Fatal("material path rescanned activations", err)
	}
	intimacy, err := applyPetCodexMarriageBonusTx(t.Context(), tx, marriage, 1, before)
	if err != nil || intimacy != 1 {
		t.Fatal("intimacy path rescanned activations", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var remainder uint32
	if err := store.db.QueryRowContext(t.Context(), `SELECT remainder FROM pet_codex_material_remainders WHERE uin=? AND item_id=21001`, first).Scan(&remainder); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("rolled-back material credit was retained: %d, %v", remainder, err)
	}
	if err := store.db.QueryRowContext(t.Context(), `SELECT remainder FROM pet_codex_marriage_remainders WHERE marriage_id=?`, marriage.ID).Scan(&remainder); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("rolled-back intimacy credit was retained: %d, %v", remainder, err)
	}
	if _, err := store.db.ExecContext(t.Context(), `ALTER TABLE hidden_codex_activations RENAME TO player_pet_codex_activations`); err != nil {
		t.Fatal(err)
	}
	// A first reward of the new day may create both spouses' snapshots. All
	// those rows and fractional credits must roll back with a failed award.
	tx, err = store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyPetCodexMaterialsTx(t.Context(), tx, first, profile, map[uint32]uint32{21001: 1}, before.Add(time.Second)); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if _, err := applyPetCodexMarriageBonusTx(t.Context(), tx, marriage, 1, before.Add(time.Second)); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	for _, uin := range []uint32{first, second} {
		persisted, err := loadPetCodexDaily(t.Context(), store.db, uin, petCodexDayKey(before.Add(time.Second)))
		if !errors.Is(err, sql.ErrNoRows) || persisted.DayKey != "" {
			t.Fatal("failed first new-day reward committed or cached its snapshot", err)
		}
	}
	// First-day remainder survives a next-day aggregate refresh and contributes
	// to the extra item; the failed transaction above contributed nothing.
	intimacyTotal := uint32(0)
	for iteration := 0; iteration < 40; iteration++ {
		now := before
		if iteration >= 19 {
			now = before.Add(time.Second)
		}
		tx, err := store.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		projected, err := applyPetCodexMaterialsTx(t.Context(), tx, first, profile, map[uint32]uint32{21001: 1}, now)
		if err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		intimacy, err := applyPetCodexMarriageBonusTx(t.Context(), tx, marriage, 1, now)
		if err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		intimacyTotal += intimacy
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if iteration == 39 && projected.Inventory[0].NumOfItem != 2 {
			t.Fatal("cross-day material fractional carry did not pay one item")
		}
	}
	if intimacyTotal != 40 {
		t.Fatalf("cross-day spouse fractional carry = %d, want 40", intimacyTotal)
	}
}

// Keep the context import explicit to make a canceled first lookup exercise
// the public API rather than leaking a SQLite writer or stale process cache.
func TestPetCodexDailyCanceledLookupCanRetry(t *testing.T) {
	store, _ := codexTestStore(t)
	const uin uint32 = 1_000_106
	codexDailySeed(t, store, uin)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.PetCodexDailySnapshotAt(ctx, uin, time.Now()); err == nil {
		t.Fatal("canceled lookup succeeded")
	}
	if _, err := store.PetCodexDailySnapshotAt(t.Context(), uin, time.Now()); err != nil {
		t.Fatal("canceled lookup held writer or poisoned retry", err)
	}
}

func TestPetCodexReleaseWaitingForConnectionUsesSuccessfulDeleteDay(t *testing.T) {
	store, _ := codexTestStore(t)
	const uin uint32 = 1_000_107
	codexDailySeed(t, store, uin)
	pet, err := store.GrantPet(t.Context(), uin, 25909, "午夜放生")
	if err != nil {
		t.Fatal(err)
	}
	codexSetPetLevel(t, store, uin, pet.PetID, petplan.CodexReleaseMinimumLevel)
	before := time.Date(2026, 10, 5, 23, 59, 59, 0, petCodexBeijing)
	after := before.Add(time.Second)
	if _, err := store.PetCodexDailySnapshotAt(t.Context(), uin, after); err != nil {
		t.Fatal(err)
	}
	held, err := store.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	var clockUnix atomic.Int64
	var clockRead atomic.Bool
	clockUnix.Store(before.Unix())
	startWaits := store.db.Stats().WaitCount
	done := make(chan error, 1)
	go func() {
		removed, err := store.deletePetWithClock(t.Context(), uin, pet.PetID, func() time.Time {
			clockRead.Store(true)
			return time.Unix(clockUnix.Load(), 0)
		})
		if err == nil && !removed {
			err = errors.New("queued release did not delete its pet")
		}
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for store.db.Stats().WaitCount == startWaits && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if store.db.Stats().WaitCount == startWaits || clockRead.Load() {
		t.Fatal("release clock ran before the queued transaction/delete")
	}
	clockUnix.Store(after.Unix())
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("release stayed blocked after connection became available")
	}
	var effectiveDay string
	var activatedUnix int64
	if err := store.db.QueryRowContext(t.Context(), `SELECT effective_day, activated_unix FROM player_pet_codex_activations WHERE uin=?`, uin).Scan(&effectiveDay, &activatedUnix); err != nil || effectiveDay != "2026-10-07" || activatedUnix != after.Unix() {
		t.Fatalf("queued release used its pre-midnight call time: %s, %d, %v", effectiveDay, activatedUnix, err)
	}
	entries, err := store.ListPetCodexAt(t.Context(), uin, after)
	if err != nil || !entries[0].Pending || entries[0].Activated {
		t.Fatalf("queued release already active on commit day: %+v, %v", entries[0], err)
	}
	snapshot, err := store.PetCodexDailySnapshotAt(t.Context(), uin, after)
	if err != nil || snapshot.ActivatedCount != 0 {
		t.Fatal("queued release changed the already generated current-day snapshot")
	}
}
