package persistence

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestMarriageLevelThresholds(t *testing.T) {
	want := []uint32{0, 350, 875, 1575, 2450, 3500, 4900, 6475, 8225, 10150, 12250, 14700, 17500, 21000}
	if len(marriageLevelThresholds) != len(want) {
		t.Fatalf("marriage threshold count = %d, want %d", len(marriageLevelThresholds), len(want))
	}
	if MarriageInitialLevelValue != want[1] || MarriageMaximumLoyalty != want[len(want)-1] {
		t.Fatalf("marriage schema defaults do not match level thresholds: initial=%d maximum=%d", MarriageInitialLevelValue, MarriageMaximumLoyalty)
	}
	for index := 1; index < len(want); index++ {
		levelBefore := uint16(index)
		threshold := want[index]
		if marriageLevelThresholds[index] != threshold || marriageLevelForLoyalty(threshold-1) != levelBefore ||
			marriageLevelForLoyalty(threshold) != levelBefore+1 || marriageLevelValue(levelBefore) != threshold {
			t.Fatalf("marriage threshold %d = %d, level before=%d at=%d next value=%d", index, marriageLevelThresholds[index], marriageLevelForLoyalty(threshold-1), marriageLevelForLoyalty(threshold), marriageLevelValue(levelBefore))
		}
	}
	if marriageLevelForLoyalty(21000) != MarriageMaximumLevel || marriageLevelForLoyalty(26000) != MarriageMaximumLevel || marriageLevelValue(MarriageMaximumLevel) != 21000 {
		t.Fatal("marriage level 14 did not stay full at the 21000-point cap")
	}
}

func TestSetMarriageLoyalty(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	for index, uin := range []uint32{1_000_001, 1_000_002} {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(index + 1)
		profile.Nickname = "婚姻测试"
		profile.Gender = byte(index)
		if index == 0 {
			profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(MarriageProposalItemID, 1))
		}
		if err := store.Save(ctx, uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateMarriageProposal(ctx, 1_000_001, 1_000_002, "一起玩"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AnswerMarriageProposal(ctx, 1_000_002, 1_000_001, true); err != nil {
		t.Fatal(err)
	}

	// Fast-forward the couple to level 2 (threshold 350) from either spouse.
	marriage, grants, err := store.SetMarriageLoyalty(ctx, 1_000_001, 350)
	if err != nil {
		t.Fatal(err)
	}
	if marriage.Loyalty != 350 || marriage.Level != 2 {
		t.Fatalf("set loyalty = %+v, want loyalty 350 level 2", marriage)
	}
	if len(grants[1_000_001]) == 0 || len(grants[1_000_002]) == 0 {
		t.Fatalf("both spouses should receive the level-2 reward, got %+v", grants)
	}
	// Both members share the same intimacy after a GM overwrite.
	other, err := store.LoadMarriage(ctx, 1_000_002)
	if err != nil {
		t.Fatal(err)
	}
	if other.Loyalty != 350 || other.Level != 2 {
		t.Fatalf("spouse progression = %+v, want loyalty 350 level 2", other)
	}

	// Values above the cap clamp to the maximum level (14).
	marriage, _, err = store.SetMarriageLoyalty(ctx, 1_000_002, 9_999_999)
	if err != nil {
		t.Fatal(err)
	}
	if marriage.Loyalty != MarriageMaximumLoyalty || marriage.Level != MarriageMaximumLevel {
		t.Fatalf("clamped set = %+v, want loyalty %d level %d", marriage, MarriageMaximumLoyalty, MarriageMaximumLevel)
	}

	// A single account has no marriage to overwrite.
	if _, _, err := store.SetMarriageLoyalty(ctx, 1_000_003, 100); !errors.Is(err, ErrMarriageNotFound) {
		t.Fatalf("single account set loyalty err = %v, want ErrMarriageNotFound", err)
	}
}

func TestMarriageProgressAwardCapAndOldDatabaseNormalization(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	for index, uin := range []uint32{1_000_001, 1_000_002} {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(index + 1)
		profile.Nickname = "婚姻测试"
		// The official rules require two players of different gender.
		profile.Gender = byte(index)
		if index == 0 {
			profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(MarriageProposalItemID, 1))
		}
		if err := store.Save(ctx, uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateMarriageProposal(ctx, 1_000_001, 1_000_002, "一起玩"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AnswerMarriageProposal(ctx, 1_000_002, 1_000_001, true); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		delta, loyalty uint32
		level          uint16
		next           uint32
	}{
		{349, 349, 1, 350}, {1, 350, 2, 875}, {20650, 21000, 14, 21000}, {500, 21000, 14, 21000},
	} {
		progress, _, err := store.AddMarriageIntimacy(ctx, 1_000_001, 1_000_002, step.delta)
		if err != nil || progress.Loyalty != step.loyalty || progress.Level != step.level || progress.LevelValue != step.next {
			t.Fatalf("marriage award %+v: progress=%+v err=%v", step, progress, err)
		}
	}
	spouse, err := store.LoadMarriage(ctx, 1_000_002)
	if err != nil || spouse.Loyalty != MarriageMaximumLoyalty || spouse.Level != MarriageMaximumLevel {
		t.Fatalf("marriage award was not shared: %+v err=%v", spouse, err)
	}
	// Simulate the prior build's level_value=100+loyalty convention, then
	// reopen the database. Existing intimacy must be promoted, not discarded.
	if _, err := store.db.ExecContext(ctx, `UPDATE marriages SET loyalty = 0, level = 1, level_value = 350`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE marriage_members SET loyalty = 0, level = 1, level_value = 350`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE marriage_members SET loyalty = 2350, level = 1, level_value = 2450 WHERE uin = ?`, 1_000_001); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	progress, err := store.LoadMarriage(ctx, 1_000_001)
	if err != nil || progress.Loyalty != 2350 || progress.Level != 4 || progress.LevelValue != 2450 {
		t.Fatalf("old marriage progress normalization = %+v err=%v", progress, err)
	}
	spouse, err = store.LoadMarriage(ctx, 1_000_002)
	if err != nil || spouse.Loyalty != progress.Loyalty || spouse.Level != progress.Level {
		t.Fatalf("old progress was not reconciled for spouse: %+v err=%v", spouse, err)
	}
	// A player capped by the previous 12000-point release must retain the
	// earned intimacy, but resume progression under the new 21000-point cap.
	if _, err := store.db.ExecContext(ctx, `UPDATE marriage_members SET loyalty = 12000, level = 14, level_value = 12000 WHERE uin = ?`, 1_000_001); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	progress, _, err = store.AddMarriageIntimacy(ctx, 1_000_001, 1_000_002, 1)
	if err != nil || progress.Loyalty != 12001 || progress.Level != 10 || progress.LevelValue != 12250 {
		t.Fatalf("previous-cap marriage did not resume progression: %+v err=%v", progress, err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE marriage_members SET loyalty = 26000, level = 1, level_value = 26100 WHERE uin = ?`, 1_000_001); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	progress, _, err = store.AddMarriageIntimacy(ctx, 1_000_001, 1_000_002, 10)
	if err != nil || progress.Loyalty != 26000 || progress.Level != 14 || progress.LevelValue != 26000 {
		t.Fatalf("old affinity above the new cap was lost or still growing: %+v err=%v", progress, err)
	}
}
