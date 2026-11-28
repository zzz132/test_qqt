package persistence

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestTimedPurpleDiamondExpiresWithoutChangingPermanentIdentity(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.Identity = uint32(game.IdentityQQMember)
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 25, 10, 0, 0, 0, time.UTC)
	if got, err := store.EffectiveIdentity(ctx, uin, profile.Identity, now); err != nil || got != profile.Identity {
		t.Fatalf("before grant identity = %d, %v; want %d", got, err, profile.Identity)
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := grantTimedPurpleDiamondTx(ctx, tx, uin, now, 30*24*time.Hour); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	expected := profile.Identity | uint32(game.IdentityPurpleDiamond)
	for _, at := range []time.Time{now, now.Add(15 * 24 * time.Hour), now.Add(30*24*time.Hour - time.Second)} {
		got, err := store.EffectiveIdentity(ctx, uin, profile.Identity, at)
		if err != nil || got != expected {
			t.Fatalf("active identity at %s = %d, %v; want %d", at, got, err, expected)
		}
	}
	for _, at := range []time.Time{now.Add(30 * 24 * time.Hour), now.Add(31 * 24 * time.Hour)} {
		got, err := store.EffectiveIdentity(ctx, uin, profile.Identity, at)
		if err != nil || got != profile.Identity {
			t.Fatalf("expired identity at %s = %d, %v; want %d", at, got, err, profile.Identity)
		}
	}
	persisted, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.Identity != profile.Identity {
		t.Fatalf("temporary entitlement was saved permanently: identity=%d, want %d", persisted.Identity, profile.Identity)
	}
	// A genuine GM-granted permanent purple diamond must remain after the
	// temporary campaign entitlement expires.
	persisted.Identity |= uint32(game.IdentityPurpleDiamond)
	if err := store.Save(ctx, uin, persisted); err != nil {
		t.Fatal(err)
	}
	got, err := store.EffectiveIdentity(ctx, uin, persisted.Identity, now.Add(31*24*time.Hour))
	if err != nil || got != expected {
		t.Fatalf("permanent identity after expiry = %d, %v; want %d", got, err, expected)
	}
}

func TestTimedPurpleDiamondGrantIsTransactionalAndPersistent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1_000_002
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 25, 10, 0, 0, 0, time.UTC)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := grantTimedPurpleDiamondTx(ctx, tx, uin, now, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got, err := store.EffectiveIdentity(ctx, uin, 0, now); err != nil || got != 0 {
		t.Fatalf("rolled-back grant became active: identity=%d err=%v", got, err)
	}
	tx, err = store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := grantTimedPurpleDiamondTx(ctx, tx, uin, now, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if got, err := store.EffectiveIdentity(ctx, uin, 0, now.Add(29*24*time.Hour)); err != nil || got != uint32(game.IdentityPurpleDiamond) {
		t.Fatalf("reopened timed identity = %d, %v", got, err)
	}
	if got, err := store.EffectiveIdentity(ctx, uin, 0, now.Add(30*24*time.Hour)); err != nil || got != 0 {
		t.Fatalf("reopened expired identity = %d, %v", got, err)
	}
}

func TestTimedPurpleDiamondGrantRejectsInvalidInputAndUnknownPlayer(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 9, 25, 10, 0, 0, 0, time.UTC)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, input := range []struct {
		uin      uint32
		duration time.Duration
	}{
		{0, 30 * 24 * time.Hour},
		{1, 0},
		{1, time.Millisecond},
	} {
		if err := grantTimedPurpleDiamondTx(ctx, tx, input.uin, now, input.duration); err == nil {
			t.Fatalf("accepted invalid grant: %+v", input)
		}
	}
	if err := grantTimedPurpleDiamondTx(ctx, tx, 1_000_003, now, 30*24*time.Hour); err == nil {
		t.Fatal("granted entitlement to non-existent account")
	}
	if _, err := store.EffectiveIdentity(ctx, 0, 0, now); err == nil {
		t.Fatal("accepted zero-UIN identity lookup")
	}
}

func TestTimedPurpleDiamondFractionalGrantNeverExpiresEarly(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_005
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 25, 10, 0, 0, 700_000_000, time.UTC)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := grantTimedPurpleDiamondTx(ctx, tx, uin, now, 30*24*time.Hour); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got, err := store.EffectiveIdentity(ctx, uin, 0, now.Add(30*24*time.Hour-time.Nanosecond)); err != nil || got != uint32(game.IdentityPurpleDiamond) {
		t.Fatalf("fractional grant ended early: identity=%d err=%v", got, err)
	}
	if got, err := store.EffectiveIdentity(ctx, uin, 0, now.Add(30*24*time.Hour+time.Second)); err != nil || got != 0 {
		t.Fatalf("fractional grant stayed active too long: identity=%d err=%v", got, err)
	}
}

func TestWelcomeClaimSchemaIsPerCampaignAndSurvivesAccountDeletion(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_004
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	for _, campaign := range []string{"opening-2026", "opening-2026-next"} {
		if _, err := store.db.ExecContext(ctx, `INSERT INTO player_welcome_claims(uin, campaign_id, claimed_unix) VALUES(?, ?, ?)`, uin, campaign, 1_790_320_000); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := grantTimedPurpleDiamondTx(ctx, tx, uin, time.Date(2026, 9, 25, 10, 0, 0, 0, time.UTC), 30*24*time.Hour); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO player_welcome_claims(uin, campaign_id, claimed_unix) VALUES(?, ?, ?)`, uin, "opening-2026", 1_790_320_001); err == nil {
		t.Fatal("duplicate claim was accepted for one campaign")
	}
	if _, err := store.db.ExecContext(ctx, `DELETE FROM local_players WHERE uin = ?`, uin); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_welcome_claims WHERE uin = ?`, uin).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("deleted account has %d campaign claims; want both preserved", count)
	}
	if err := store.db.QueryRowContext(ctx, `SELECT expires_unix FROM player_timed_purple_diamond WHERE uin = ?`, uin).Scan(new(int64)); err != sql.ErrNoRows {
		t.Fatalf("deleted account retained timed identity: %v", err)
	}
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO player_welcome_claims(uin, campaign_id, claimed_unix) VALUES(?, ?, ?)`, uin, "opening-2026", 1_790_320_002); err == nil {
		t.Fatal("recreated account claimed the same campaign again")
	}
}
