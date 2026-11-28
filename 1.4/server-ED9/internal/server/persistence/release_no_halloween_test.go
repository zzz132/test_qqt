//go:build qqt_release_no_halloween

package persistence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func release12ActivityStore(t *testing.T) (*PlayerStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "owned-release12.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func release12LegacyConfig(t *testing.T, s *PlayerStore, id string, cfg activities.Config) string {
	t.Helper()
	cfg.Revision = 7
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`INSERT INTO activity_configs(id,revision,config_json) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,config_json=excluded.config_json`, id, 7, string(b))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRelease12HalloweenDefaultsAreNotSeeded(t *testing.T) {
	if !activities.ReleaseNoHalloween {
		t.Fatal("release build profile not selected")
	}
	s, _ := release12ActivityStore(t)
	for _, table := range []string{"activity_configs", "activity_config_history", "activity_cleanup_schedule"} {
		column := "activity_id"
		if table == "activity_configs" {
			column = "id"
		}
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE `+column+`=?`, activities.HalloweenID).Scan(&n); err != nil || n != 0 {
			t.Fatalf("seeded %s=%d err=%v", table, n, err)
		}
	}
	if _, err := s.GetActivityConfig(t.Context(), activities.HalloweenID); !errors.Is(err, activities.ErrClosed) {
		t.Fatalf("Get=%v", err)
	}
	// The two out-of-scope defaults are closed, while ordinary custom IDs remain available.
	ordinary := activities.Config{ID: "ordinary-release-control", Title: "Ordinary control", Kind: "gift", Status: "draft"}
	if _, err := s.SaveActivityConfig(t.Context(), ordinary, "synthetic-admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetActivityConfig(t.Context(), ordinary.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRelease12HalloweenLegacyRowsStayDormantAndUnchanged(t *testing.T) {
	ctx := context.Background()
	s, path := release12ActivityStore(t)
	cfg := activities.DefaultConfigs()[0]
	raw := release12LegacyConfig(t, s, cfg.ID, cfg)
	if _, err := s.db.Exec(`INSERT INTO activity_config_history(activity_id,revision,config_json,actor,saved_at) VALUES(?,7,?,'legacy',?)`, cfg.ID, raw, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	_, err := s.db.Exec(`INSERT INTO activity_cleanup_schedule(activity_id,item_id,cleanup_unix) VALUES(?,?,?),(?,?,?) ON CONFLICT(activity_id,item_id) DO UPDATE SET cleanup_unix=excluded.cleanup_unix`, cfg.ID, activities.CandyID, cfg.CleanupAt.Unix(), cfg.ID, activities.GiftBoxID, cfg.CleanupAt.Unix())
	if err != nil {
		t.Fatal(err)
	}
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 90000
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 7), game.NewPermanentItemInfo(activities.GiftBoxID, 3)}
	if _, err = s.LoadOrCreate(ctx, 101, p); err != nil {
		t.Fatal(err)
	}
	before, err := s.Load(ctx, 101)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 24, 12, 0, 0, 0, activities.Beijing)
	old := activities.Request{ActivityID: cfg.ID, RequestID: "old-success", Action: "login", Quantity: 1}
	requestJSON, _ := json.Marshal(old)
	sum := sha256.Sum256(requestJSON)
	resultJSON, _ := json.Marshal(activities.Result{ActivityID: cfg.ID, RequestID: old.RequestID, Action: old.Action, Revision: 7, Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: activities.CandyID, Quantity: 1}}}})
	_, err = s.db.Exec(`INSERT INTO activity_receipts(activity_id,uin,request_id,fingerprint,request_json,result_json,created_at) VALUES(?,?,?,?,?,?,?)`, cfg.ID, 101, old.RequestID, hex.EncodeToString(sum[:]), string(requestJSON), string(resultJSON), at.Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	closed := func(err error) {
		t.Helper()
		if !errors.Is(err, activities.ErrClosed) {
			t.Fatalf("want closed, got %v", err)
		}
	}
	_, err = s.GetActivityConfig(ctx, cfg.ID)
	closed(err)
	_, err = s.ActivityState(ctx, 101, cfg.ID, at)
	closed(err)
	_, err = s.SaveActivityConfig(ctx, cfg, "synthetic-admin")
	closed(err)
	for _, req := range []activities.Request{
		old,
		{ActivityID: cfg.ID, RequestID: "new-login", Action: "login", Quantity: 1},
		{ActivityID: cfg.ID, RequestID: "buy", Action: "buy", Quantity: 1},
		{ActivityID: cfg.ID, RequestID: "redeem", Action: "redeem", Quantity: 1, OfferID: "background"},
		{ActivityID: cfg.ID, RequestID: "convert", Action: "convert", Quantity: 1},
	} {
		t.Run(req.RequestID, func(t *testing.T) { _, err := s.ApplyActivityAction(ctx, 101, req, at); closed(err) })
	}
	for _, source := range []string{activities.SourceCompetitive, activities.SourceBoss5, activities.SourceBossHigh, activities.SourceAdventureCandy, activities.SourceAdventureBox} {
		t.Run(source, func(t *testing.T) {
			_, err := s.PickupActivityItem(ctx, 101, activities.Request{ActivityID: cfg.ID, RequestID: source, Action: "pickup", Quantity: 1, Source: source, PickupID: "retained:" + source, ExpectedItemID: activities.CandyID}, at)
			closed(err)
		})
	}
	rows, err := s.ListActivityConfigs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == cfg.ID {
			t.Fatal("dormant period listed")
		}
	}
	cleaned, err := s.CleanupExpiredActivities(ctx, cfg.CleanupAt.Add(time.Hour))
	if err != nil || cleaned.ItemsRemoved != 0 || len(cleaned.Accounts) != 0 {
		t.Fatalf("cleanup touched dormant inventory: %+v %v", cleaned, err)
	}
	var afterRaw string
	if err = s.db.QueryRow(`SELECT config_json FROM activity_configs WHERE id=?`, cfg.ID).Scan(&afterRaw); err != nil || raw != afterRaw {
		t.Fatalf("legacy config modified: %v", err)
	}
	after, err := s.Load(ctx, 101)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("player mutated: %v", err)
	}
	for _, table := range []string{"activity_daily", "activity_claims", "activity_pickups", "activity_cleanup_history"} {
		var n int
		if err = s.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE activity_id=?`, cfg.ID).Scan(&n); err != nil || n != 0 {
			t.Fatalf("unexpected %s rows=%d %v", table, n, err)
		}
	}
	var receipts, schedule int
	var history int
	if err = s.db.QueryRow(`SELECT count(*) FROM activity_config_history WHERE activity_id=?`, cfg.ID).Scan(&history); err != nil || history != 1 {
		t.Fatalf("history changed %d %v", history, err)
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM activity_receipts WHERE activity_id=?`, cfg.ID).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatalf("receipt was erased or extended %d %v", receipts, err)
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM activity_cleanup_schedule WHERE activity_id=?`, cfg.ID).Scan(&schedule); err != nil || schedule != 2 {
		t.Fatalf("schedule was erased %d %v", schedule, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = reopened.GetActivityConfig(ctx, cfg.ID); !errors.Is(err, activities.ErrClosed) {
		t.Fatalf("reopen revived period: %v", err)
	}
	if err = reopened.db.QueryRow(`SELECT config_json FROM activity_configs WHERE id=?`, cfg.ID).Scan(&afterRaw); err != nil || raw != afterRaw {
		t.Fatalf("reopen rewrote row %v", err)
	}
}

func TestRelease12HalloweenAliasesAndMalformedDormantRowsCannotLeak(t *testing.T) {
	s, _ := release12ActivityStore(t)
	if _, err := s.db.Exec(`INSERT INTO activity_configs(id,revision,config_json) VALUES(?,1,'{broken') ON CONFLICT(id) DO UPDATE SET config_json=excluded.config_json`, activities.HalloweenID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListActivityConfigs(t.Context()); err != nil {
		t.Fatalf("excluded malformed row poisoned ordinary list: %v", err)
	}
	alias := "ordinary-key-with-excluded-body"
	release12LegacyConfig(t, s, alias, activities.DefaultConfigs()[0])
	if _, err := s.GetActivityConfig(t.Context(), alias); !errors.Is(err, activities.ErrClosed) {
		t.Fatalf("JSON alias=%v", err)
	}
	if _, err := s.ActivityState(t.Context(), 101, alias, activityTime(24)); !errors.Is(err, activities.ErrClosed) {
		t.Fatalf("transaction alias=%v", err)
	}
	rows, err := s.ListActivityConfigs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range rows {
		if cfg.ID == activities.HalloweenID {
			t.Fatal("JSON alias listed")
		}
	}
	// A dormant malformed row cannot block cleanup of a different real period.
	at := activityTime(24)
	ordinary := activities.Config{ID: "ordinary-expiry", Title: "Ordinary expiry", Kind: "gift", Status: "published", StartsAt: at.Add(-time.Hour), EarnEndsAt: at.Add(time.Hour), ClaimEndsAt: at.Add(2 * time.Hour), CleanupAt: at.Add(3 * time.Hour), CleanupItemIDs: []uint16{20065}}
	if _, err = s.SaveActivityConfig(t.Context(), ordinary, "synthetic-admin"); err != nil {
		t.Fatal(err)
	}
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20065, 2)}
	if _, err = s.LoadOrCreate(t.Context(), 102, p); err != nil {
		t.Fatal(err)
	}
	cleaned, err := s.CleanupExpiredActivities(t.Context(), at.Add(4*time.Hour))
	if err != nil || cleaned.ItemsRemoved != 2 || len(cleaned.Accounts) != 1 || cleaned.Accounts[0] != 102 {
		t.Fatalf("ordinary expiry blocked: %+v %v", cleaned, err)
	}
}

func TestRelease12OrdinaryActivityClaimsAndPickupsRetainIdempotency(t *testing.T) {
	s, _ := release12ActivityStore(t)
	at := activityTime(24)
	cfg := activities.Config{ID: "ordinary-control", Title: "Ordinary control", Kind: "gift", Status: "published", DisplayEnabled: true, ClaimEnabled: true, DropEnabled: true,
		StartsAt: at.Add(-time.Hour), EarnEndsAt: at.Add(time.Hour), ClaimEndsAt: at.Add(2 * time.Hour), Login: &activities.LoginRule{ItemID: 20055, Quantity: 1},
		DropSources: []activities.DropRule{{Source: activities.SourceCompetitive, ItemID: 20055, ChanceBPS: 10000, Quantity: 1, DailyLimit: 8, MinRealPlayers: 1}}}
	var err error
	if cfg, err = s.SaveActivityConfig(t.Context(), cfg, "synthetic-admin"); err != nil {
		t.Fatal(err)
	}
	p := game.DefaultPlayerProfile()
	p.Inventory = nil
	if _, err = s.LoadOrCreate(t.Context(), 101, p); err != nil {
		t.Fatal(err)
	}
	login := activities.Request{ActivityID: cfg.ID, RequestID: "login", Action: "login", Quantity: 1}
	if _, err = s.ApplyActivityAction(t.Context(), 101, login, at); err != nil {
		t.Fatal(err)
	}
	if result, err := s.ApplyActivityAction(t.Context(), 101, login, at); err != nil || !result.Replayed {
		t.Fatalf("login replay %+v %v", result, err)
	}
	pickup := activities.Request{ActivityID: cfg.ID, RequestID: "pickup", Action: "pickup", Quantity: 1, Source: activities.SourceCompetitive, PickupID: "owned:scene", ExpectedItemID: 20055}
	if _, err = s.PickupActivityItem(t.Context(), 101, pickup, at); err != nil {
		t.Fatal(err)
	}
	if result, err := s.PickupActivityItem(t.Context(), 101, pickup, at); err != nil || !result.Replayed {
		t.Fatalf("pickup replay %+v %v", result, err)
	}
	state, err := s.ActivityState(t.Context(), 101, cfg.ID, at)
	if err != nil || state.Inventory[20055] != 2 || state.DailyCounts["login"] != 1 || state.DailyCounts["drop:competitive"] != 1 {
		t.Fatalf("ordinary state %+v %v", state, err)
	}
}
