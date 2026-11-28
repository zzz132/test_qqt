package persistence

import (
	"errors"
	"math"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func petTestDailyRaw(t *testing.T, store *PlayerStore, uin uint32, at time.Time, intimacy, materials uint32) {
	t.Helper()
	if _, err := store.PetCodexDailySnapshotAt(t.Context(), uin, at); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(t.Context(), `UPDATE player_pet_codex_daily SET intimacy_bps=?,material_bps=? WHERE uin=? AND day_key=?`, intimacy, materials, uin, petCodexDayKey(at)); err != nil {
		t.Fatal(err)
	}
}

func TestPetAdditiveIntimacyRawCacheHigherSpouseProcAndExplicitGrant(t *testing.T) {
	store, _ := c29Store(t)
	at := time.Now()
	petTestDailyRaw(t, store, 1000001, at, 7500, 0)
	petTestDailyRaw(t, store, 1000002, at, 5000, 0)
	for i := 0; i < 2; i++ {
		snapshot, err := store.PetCodexDailySnapshotAt(t.Context(), 1000001, at)
		if err != nil || snapshot.IntimacyBPS != 1500 {
			t.Fatalf("raw75%% must load as15%% exactly once: %+v %v", snapshot, err)
		}
	}
	var raw uint32
	if err := store.db.QueryRowContext(t.Context(), `SELECT intimacy_bps FROM player_pet_codex_daily WHERE uin=1000001`).Scan(&raw); err != nil || raw != 7500 {
		t.Fatalf("raw cache rewritten: %d %v", raw, err)
	}
	m, err := store.LoadMarriage(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// First spouse 15%+10%=25%, second 10%+20%=30%. Apply 30% once.
	value, err := applyPetMarriageBonusTx(t.Context(), tx, m, 100, PetRewardBonus{BasisPoints: 5000}, PetRewardBonus{BasisPoints: 10000}, at)
	if err != nil || value != 130 {
		t.Fatalf("spouse additive reward=%d %v", value, err)
	}
	value, err = applyPetMarriageBonusTx(t.Context(), tx, m, 100, PetRewardBonus{BasisPoints: 5000, DoubleApplied: true}, PetRewardBonus{BasisPoints: 10000, DoubleApplied: true}, at)
	if err != nil || value != 230 {
		t.Fatalf("chance must add100%% of the original base once: %d %v", value, err)
	}
	value, err = applyPetMarriageBonusTx(t.Context(), tx, m, 100, PetRewardBonus{BasisPoints: 5000, DoubleChance: 3}, PetRewardBonus{BasisPoints: 10000, DoubleChance: 3, DoubleApplied: true}, at)
	if err != nil || value != 130 {
		t.Fatalf("equal spouse chances must not add an extra roll: %d %v", value, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	updated, _, err := store.AddMarriageIntimacy(t.Context(), 1000001, 1000002, 100)
	if err != nil || updated.Loyalty != m.Loyalty+100 {
		t.Fatal("explicit grant changed", updated, err)
	}
}

func TestPetAdditiveMaterialFractionsNegativeProcRollbackReplayAndRestart(t *testing.T) {
	store, path := codexTestStore(t)
	const uin uint32 = 1000401
	p := game.DefaultPlayerProfile()
	p.Inventory = nil
	if err := store.Save(t.Context(), uin, p); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	petTestDailyRaw(t, store, uin, at, 0, 5000)
	apply := func(id, qty uint32, pet PetRewardBonus) error {
		p, err := store.Load(t.Context(), uin)
		if err != nil {
			return err
		}
		found := false
		for i := range p.Inventory {
			if p.Inventory[i].ItemID == 21001 {
				p.Inventory[i].NumOfItem += qty
				found = true
			}
		}
		if !found {
			p.Inventory = append(p.Inventory, game.NewPermanentItemInfo(21001, qty))
		}
		return store.SaveMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{uin: p}, map[uint32]PetGrowth{uin: {CodexAt: at, CodexMaterials: map[uint32]uint32{21001: qty}, MaterialEffects: map[uint32]PetRewardBonus{21001: pet}}}, map[uint32]uint32{uin: id}, c29Nonce)
	}
	for id := uint32(1); id <= 2; id++ {
		if err := apply(id, 1, PetRewardBonus{BasisPoints: 5000}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := store.Load(t.Context(), uin)
	if err != nil || p.Inventory[0].NumOfItem != 4 {
		t.Fatalf("two raw1*(1+50%%+50%%) must yield4: %+v %v", p.Inventory, err)
	}
	if err := apply(2, 1, PetRewardBonus{BasisPoints: 5000}); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatal("replay accepted", err)
	}
	petTestDailyRaw(t, store, uin, at, 0, 2500)
	if err := apply(3, 3, PetRewardBonus{BasisPoints: -5000}); err != nil {
		t.Fatal(err)
	} // 3*75%=2.25
	if err := apply(4, 1, PetRewardBonus{BasisPoints: 0, DoubleApplied: true}); err != nil {
		t.Fatal(err)
	} // 2.25+.25=2.50
	var remainder uint32
	if err := store.db.QueryRowContext(t.Context(), `SELECT remainder FROM pet_codex_material_remainders WHERE uin=? AND item_id=21001`, uin).Scan(&remainder); err != nil || remainder != 5000 {
		t.Fatalf("fraction=%d %v", remainder, err)
	}
	c29Exec(t, store, `CREATE TRIGGER pet_fail_material BEFORE UPDATE ON pet_codex_material_remainders BEGIN SELECT RAISE(ABORT,'injected material failure'); END`)
	if err := apply(5, 1, PetRewardBonus{BasisPoints: 0}); err == nil {
		t.Fatal("injected failure ignored")
	}
	c29Exec(t, store, `DROP TRIGGER pet_fail_material`)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	store = reopened
	if err := apply(5, 1, PetRewardBonus{BasisPoints: 0}); err != nil {
		t.Fatal(err)
	}
	p, err = store.Load(t.Context(), uin)
	if err != nil || p.Inventory[0].NumOfItem != 9 {
		t.Fatalf("restart total=%+v %v", p.Inventory, err)
	} // 4+2+2+1; 0.75 stays as durable fractional credit
	// A hard prohibition cannot be restored by codex, or spend old credit.
	if err := apply(6, 1, PetRewardBonus{Prohibited: true}); err != nil {
		t.Fatal(err)
	}
	p, _ = store.Load(t.Context(), uin)
	if p.Inventory[0].NumOfItem != 9 {
		t.Fatal("prohibition bypassed")
	}
}

func TestPetAdditiveCompetitiveMarriageAtomicFreezeReplayAndRecovery(t *testing.T) {
	store, path := c29Store(t)
	before := time.Date(2026, 10, 15, 23, 59, 59, 0, petCodexBeijing)
	for _, uin := range []uint32{1000001, 1000002} {
		petTestDailyRaw(t, store, uin, before, 7500, 0)
		petTestDailyRaw(t, store, uin, before.Add(time.Second), 0, 0)
	}
	profiles := map[uint32]game.PlayerProfile{}
	for _, uin := range []uint32{1000001, 1000002} {
		p, err := store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		profiles[uin] = p
	}
	growth := map[uint32]PetGrowth{1000001: {MarriageBase: 3, CodexAt: before, IntimacyEffect: PetRewardBonus{BasisPoints: 2500}}, 1000002: {MarriageBase: 3, CodexAt: before}}
	save := func() error {
		return store.SaveMatchProfilesWithPetGrowth(t.Context(), profiles, growth, map[uint32]uint32{1000001: 91, 1000002: 91}, c29Nonce)
	}
	c29Exec(t, store, `CREATE TRIGGER pet_fail_intimacy BEFORE INSERT ON adventure_marriage_rewards BEGIN SELECT RAISE(ABORT,'injected intimacy enqueue failure'); END`)
	if err := save(); err == nil {
		t.Fatal("enqueue failure ignored")
	}
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM player_match_reward_events`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("event claim escaped rollback: %d %v", count, err)
	}
	c29Exec(t, store, `DROP TRIGGER pet_fail_intimacy`)
	if err := save(); err != nil {
		t.Fatal(err)
	}
	if err := save(); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatal("competitive replay accepted", err)
	}
	job := c29Job(t, store)
	if job.Delta != 3 {
		t.Fatalf("before-midnight 3*(1+15%%+5%%)=%+v", job)
	}
	var remainder uint32
	if err := store.db.QueryRowContext(t.Context(), `SELECT remainder FROM pet_codex_marriage_remainders`).Scan(&remainder); err != nil || remainder != 6000 {
		t.Fatalf("remainder=%d %v", remainder, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.RecoverAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ok, err := reopened.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || !ok {
		t.Fatalf("recovery=%t %v", ok, err)
	}
	if ok, err := reopened.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || ok {
		t.Fatalf("duplicate delivery=%t %v", ok, err)
	}
	if got := c29Loyalty(t, reopened); got != 3 {
		t.Fatalf("competitive loyalty=%d", got)
	}
}

func TestPetIntimacyDepartedAdventureSnapshotSurvivesRestart(t *testing.T) {
	store, path := c29Store(t)
	at := time.Now()
	for _, uin := range []uint32{1000001, 1000002} {
		petTestDailyRaw(t, store, uin, at, 7500, 0)
	}
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// The departing spouse's observed pet is saved with their non-final stage
	// escrow. Later final-party expansion has no live session or growth entry.
	err = rememberAdventurePetIntimacyTx(t.Context(), tx, c29Nonce, []AdventureReward{{UIN: 1000001, GameID: 92}}, []map[uint32]PetGrowth{{1000001: {IntimacyEffect: PetRewardBonus{Captured: true, BasisPoints: 2500, DoubleApplied: true}}}})
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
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
	if err := c29Finalize(t, reopened, c29Nonce, 92); err != nil {
		t.Fatal(err)
	}
	job := c29Job(t, reopened)
	if job.Delta != 6 {
		t.Fatalf("departed bonus lost: floor(3*(1+15%%+5%%+100%%))=%+v", job)
	}
	if ok, err := reopened.ApplyAdventureMarriageReward(t.Context(), job, time.Now()); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := c29Loyalty(t, reopened); got != 6 {
		t.Fatalf("loyalty=%d", got)
	}
}

func TestPetAdditiveNegativeMaterialAtSaturatedInventoryKeepsOldStock(t *testing.T) {
	store, _ := codexTestStore(t)
	const uin uint32 = 1000402
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(21001, math.MaxUint32-1)}
	if err := store.Save(t.Context(), uin, p); err != nil {
		t.Fatal(err)
	}
	p.Inventory[0].NumOfItem = math.MaxUint32 // raw pickup 3 was already saturated.
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	got, err := applyPetMaterialBonusesTx(t.Context(), tx, uin, p, map[uint32]uint32{21001: 3}, map[uint32]PetRewardBonus{21001: {BasisPoints: -5000}}, time.Now())
	if err != nil || got.Inventory[0].NumOfItem != math.MaxUint32 {
		t.Fatalf("old stock removed by saturated projection: %+v %v", got.Inventory, err)
	}
}
