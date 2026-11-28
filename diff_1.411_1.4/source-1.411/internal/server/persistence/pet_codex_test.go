package persistence

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

func TestSPetCodexTracksGrantAdoptionAndRelease(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28057, 1)}
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	entries, err := store.ListSPetCodex(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{"圣诞老人", "九尾狐", "至尊火麒麟", "熊猫大宝", "雪人", "白光虎", "神龙", "海豚", "独角兽", "地狱火龙", "沙漠乔驼"}
	gotNames := make([]string, 0, len(entries))
	for _, entry := range entries {
		gotNames = append(gotNames, entry.Name)
		if entry.Acquired {
			t.Fatalf("new account already acquired %+v", entry)
		}
		pet, ok := petplan.ByPetType(entry.PetTypeID)
		if !ok || pet.Rank != petplan.RankS || pet.CardItemID != entry.CardItemID {
			t.Fatalf("non-S pet or mismatched card in codex: %+v", entry)
		}
	}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("S codex entries = %v, want %v", gotNames, wantNames)
	}
	granted, err := store.GrantPet(ctx, uin, 25909, "圣诞老人")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AdoptPetFromInventory(ctx, uin, 28057, 25057, "独角兽"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GrantPet(ctx, uin, 25912, "寒光马"); err != nil {
		t.Fatal(err)
	}
	entries, err = store.ListSPetCodex(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Acquired != (entry.PetTypeID == 25909 || entry.PetTypeID == 25057) {
			t.Fatalf("after grant/adoption %+v", entry)
		}
	}
	removed, err := store.DeletePet(ctx, uin, granted.PetID)
	if err != nil || !removed {
		t.Fatalf("release granted pet: removed=%v err=%v", removed, err)
	}
	entries, err = store.ListSPetCodex(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if !entries[0].Acquired {
		t.Fatal("released S pet disappeared from permanent codex")
	}
	const otherUIN uint32 = 1_000_003
	if err := store.Save(ctx, otherUIN, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	otherEntries, err := store.ListSPetCodex(ctx, otherUIN)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range otherEntries {
		if entry.Acquired {
			t.Fatalf("another account inherited a codex entry: %+v", entry)
		}
	}
}

func TestSPetCodexBackfillsExistingPetsWithoutResettingHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	const uin uint32 = 1_000_002
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	pet, err := store.GrantPet(ctx, uin, 25904, "海豚")
	if err != nil {
		t.Fatal(err)
	}
	// Reproduce a pre-codex database: an owned pet exists but no history row.
	if _, err := store.db.ExecContext(ctx, `DELETE FROM player_pet_codex WHERE uin = ?`, uin); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := store.ListSPetCodex(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Acquired != (entry.PetTypeID == 25904) {
			t.Fatalf("legacy migration result %+v", entry)
		}
	}
	removed, err := store.DeletePet(ctx, uin, pet.PetID)
	if err != nil || !removed {
		t.Fatalf("release backfilled pet: removed=%v err=%v", removed, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	entries, err = store.ListSPetCodex(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.PetTypeID == 25904 && !entry.Acquired {
			t.Fatal("released S pet was lost after reopening the database")
		}
	}
}
