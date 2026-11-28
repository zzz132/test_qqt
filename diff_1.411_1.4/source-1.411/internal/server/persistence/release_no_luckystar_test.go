//go:build qqt_release_no_halloween && !qqt_release_activity14

package persistence

// The v1.2 profile closes the Lucky Star period. The v1.4 opt-in profile
// (qqt_release_activity14) deliberately reopens it, so this negative suite keeps
// running only for the pure v1.2 build instead of being relaxed.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestRelease12LuckyStarDefaultsAreNotSeededOrSaved(t *testing.T) {
	s, _ := release12ActivityStore(t)
	for _, table := range []string{"activity_configs", "activity_config_history", "activity_cleanup_schedule"} {
		column := "activity_id"
		if table == "activity_configs" {
			column = "id"
		}
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE `+column+`=?`, activities.LuckyStarID).Scan(&n); err != nil || n != 0 {
			t.Errorf("default seeded %s=%d err=%v", table, n, err)
		}
	}
	if _, err := s.SaveActivityConfig(t.Context(), activities.DefaultConfigs()[1], "synthetic-admin"); !errors.Is(err, activities.ErrClosed) {
		t.Fatalf("Save default=%v", err)
	}
}

func TestRelease12LuckyStarLegacyDrawPickupAndCleanupRemainDormant(t *testing.T) {
	s, path := release12ActivityStore(t)
	cfg := activities.DefaultConfigs()[1]
	cfg.Revision = 7
	// Old GM-managed rows may contain more capabilities than the default.
	// The release gate must not depend on today's default drop/cleanup fields.
	cfg.DropEnabled = true
	cfg.DropSources = []activities.DropRule{{Source: activities.SourceCompetitive, ItemID: activities.CandyID, ChanceBPS: 10000, Quantity: 1, DailyLimit: 8, MinRealPlayers: 1}}
	cfg.CleanupAt = cfg.ClaimEndsAt
	cfg.CleanupItemIDs = []uint16{activities.CandyID}
	raw := release12LegacyConfig(t, s, cfg.ID, cfg)
	if _, err := s.db.Exec(`INSERT INTO activity_cleanup_schedule(activity_id,item_id,cleanup_unix) VALUES(?,?,?) ON CONFLICT(activity_id,item_id) DO UPDATE SET cleanup_unix=excluded.cleanup_unix`, cfg.ID, activities.CandyID, cfg.CleanupAt.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO activity_progress(activity_id,uin,draw_count,first_rare_obtained) VALUES(?,101,13,1)`, cfg.ID); err != nil {
		t.Fatal(err)
	}
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 100000
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 4)}
	if _, err := s.LoadOrCreate(t.Context(), 101, p); err != nil {
		t.Fatal(err)
	}
	before, err := s.Load(t.Context(), 101)
	if err != nil {
		t.Fatal(err)
	}
	at := activityTime(24)
	old := activities.Request{ActivityID: cfg.ID, RequestID: "old-draw", Action: "draw", Quantity: 1}
	request, _ := json.Marshal(old)
	sum := sha256.Sum256(request)
	stored, _ := json.Marshal(activities.Result{ActivityID: cfg.ID, RequestID: old.RequestID, Action: old.Action, Revision: 7, Reward: activities.Reward{Money: 5000}})
	if _, err := s.db.Exec(`INSERT INTO activity_receipts(activity_id,uin,request_id,fingerprint,request_json,result_json,created_at) VALUES(?,?,?,?,?,?,?)`, cfg.ID, 101, old.RequestID, hex.EncodeToString(sum[:]), string(request), string(stored), at.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"get", "state", "save", "new-draw", "old-receipt", "pickup"} {
		t.Run(name, func(t *testing.T) {
			var err error
			switch name {
			case "get":
				_, err = s.GetActivityConfig(t.Context(), cfg.ID)
			case "state":
				_, err = s.ActivityState(t.Context(), 101, cfg.ID, at)
			case "save":
				_, err = s.SaveActivityConfig(t.Context(), cfg, "synthetic-admin")
			case "new-draw":
				req := old
				req.RequestID = "new-draw"
				_, err = s.ApplyActivityAction(t.Context(), 101, req, at)
			case "old-receipt":
				_, err = s.ApplyActivityAction(t.Context(), 101, old, at)
			case "pickup":
				_, err = s.PickupActivityItem(t.Context(), 101, activities.Request{ActivityID: cfg.ID, RequestID: "pickup", Action: "pickup", Quantity: 1, Source: activities.SourceCompetitive, PickupID: "legacy:ground", ExpectedItemID: activities.CandyID}, at)
			}
			if !errors.Is(err, activities.ErrClosed) {
				t.Fatalf("%s is not closed: %v", name, err)
			}
		})
	}
	rows, err := s.ListActivityConfigs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == cfg.ID {
			t.Error("stored published lottery leaked into List")
		}
	}
	cleaned, err := s.CleanupExpiredActivities(t.Context(), cfg.CleanupAt.Add(time.Hour))
	if err != nil || cleaned.ItemsRemoved != 0 {
		t.Errorf("old inventory cleaned: %+v %v", cleaned, err)
	}
	after, err := s.Load(t.Context(), 101)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("player changed: %v", err)
	}
	var afterRaw string
	if err = s.db.QueryRow(`SELECT config_json FROM activity_configs WHERE id=?`, cfg.ID).Scan(&afterRaw); err != nil || raw != afterRaw {
		t.Errorf("old config changed: %v", err)
	}
	var draws, rare, receipts, plans int
	if err = s.db.QueryRow(`SELECT draw_count,first_rare_obtained FROM activity_progress WHERE activity_id=? AND uin=101`, cfg.ID).Scan(&draws, &rare); err != nil || draws != 13 || rare != 1 {
		t.Errorf("progress changed: %d/%d %v", draws, rare, err)
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM activity_receipts WHERE activity_id=?`, cfg.ID).Scan(&receipts); err != nil || receipts != 1 {
		t.Errorf("receipt changed: %d %v", receipts, err)
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM activity_cleanup_schedule WHERE activity_id=?`, cfg.ID).Scan(&plans); err != nil || plans != 1 {
		t.Errorf("schedule changed: %d %v", plans, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = reopened.GetActivityConfig(t.Context(), cfg.ID); !errors.Is(err, activities.ErrClosed) {
		t.Errorf("reopen enabled lottery: %v", err)
	}
	if err = reopened.db.QueryRow(`SELECT config_json FROM activity_configs WHERE id=?`, cfg.ID).Scan(&afterRaw); err != nil || raw != afterRaw {
		t.Errorf("reopen rewrote row: %v", err)
	}
}

func TestRelease12LuckyStarStoredAliasesAreNotListed(t *testing.T) {
	s, _ := release12ActivityStore(t)
	if _, err := s.db.Exec(`INSERT INTO activity_configs(id,revision,config_json) VALUES(?,1,'{broken') ON CONFLICT(id) DO UPDATE SET config_json=excluded.config_json`, activities.LuckyStarID); err != nil {
		t.Fatal(err)
	}
	release12LegacyConfig(t, s, "ordinary-key-with-lottery-body", activities.DefaultConfigs()[1])
	if _, err := s.GetActivityConfig(t.Context(), "ordinary-key-with-lottery-body"); !errors.Is(err, activities.ErrClosed) {
		t.Errorf("alias Get=%v", err)
	}
	rows, err := s.ListActivityConfigs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range rows {
		if cfg.ID == activities.LuckyStarID {
			t.Error("alias listed")
		}
	}
}
