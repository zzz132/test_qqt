package persistence

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

// Start with an actual old stored period, so this tests startup wiring rather
// than a direct migration-helper call. Both release profiles run this case.
func TestRootMonthlyPoolStartupReleaseProfile(t *testing.T) {
	for _, custom := range []bool{false, true} {
		name := "canonical"
		if custom {
			name = "gm_reward_edit"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "period.sqlite")
			s, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { s.Close() }()
			var cfg activities.Config
			for _, current := range activities.DefaultConfigs() {
				if current.ID == activities.LuckyStarID {
					cfg = current
				}
			}
			cfg.Revision = 9
			cfg.Lottery.Prizes = canonical152PrizesForTest()
			// Disabled switches and the current period/price remain GM-owned.
			cfg.DisplayEnabled, cfg.ClaimEnabled = false, false
			cfg.Lottery.Price = 6123
			if custom {
				cfg.Lottery.Prizes[1].Reward.Items[0].Quantity = 7
			}
			raw, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec(`INSERT INTO activity_configs(id,revision,config_json) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,config_json=excluded.config_json`, cfg.ID, cfg.Revision, string(raw)); err != nil {
				t.Fatal(err)
			}
			profile := game.DefaultPlayerProfile()
			profile.GameInfo.Money = 90000
			if _, err = s.LoadOrCreate(t.Context(), 101, profile); err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec(`INSERT INTO activity_progress(activity_id,uin,draw_count,first_rare_obtained) VALUES(?,101,137,1)`, cfg.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s, err = OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			var afterRaw string
			if err = s.db.QueryRow(`SELECT config_json FROM activity_configs WHERE id=?`, cfg.ID).Scan(&afterRaw); err != nil {
				t.Fatal(err)
			}
			var got activities.Config
			if err = json.Unmarshal([]byte(afterRaw), &got); err != nil {
				t.Fatal(err)
			}
			upgrade := LuckyMonthlyMigrationEnabled && !custom
			wantRevision, wantPrizes := uint64(9), 13
			if upgrade {
				wantRevision, wantPrizes = 10, 29
			}
			if got.Revision != wantRevision || len(got.Lottery.Prizes) != wantPrizes || got.DisplayEnabled || got.ClaimEnabled || got.Lottery.Price != 6123 || !got.StartsAt.Equal(cfg.StartsAt) || !got.ClaimEndsAt.Equal(cfg.ClaimEndsAt) {
				t.Fatalf("startup changed an unapproved field or missed the pool: %+v", got)
			}
			if !upgrade && afterRaw != string(raw) {
				t.Fatal("excluded/custom period bytes changed")
			}
			var draws, rare int
			if err = s.db.QueryRow(`SELECT draw_count,first_rare_obtained FROM activity_progress WHERE activity_id=? AND uin=101`, cfg.ID).Scan(&draws, &rare); err != nil || draws != 137 || rare != 1 {
				t.Fatalf("progress changed: %d/%d %v", draws, rare, err)
			}
			loaded, err := s.Load(t.Context(), 101)
			if err != nil || loaded.GameInfo.Money != 90000 {
				t.Fatalf("balance changed: %d %v", loaded.GameInfo.Money, err)
			}
			s.Close()
			s, err = OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			var finalRaw string
			if err = s.db.QueryRow(`SELECT config_json FROM activity_configs WHERE id=?`, cfg.ID).Scan(&finalRaw); err != nil || finalRaw != afterRaw {
				t.Fatalf("second startup changed the period: %v", err)
			}
		})
	}
}
