package gm

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"qqtang/internal/game/moneyreward"
	"testing"
)

func TestMoneyGMHistoryMigrationIsolationAndAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := NewSettingsStore(path)
	h := (&Server{settings: s}).Handler()
	stale := s.Snapshot()
	c := moneyreward.Default()
	c.AdventureRoundLimit = 3000
	c.AdventureCoinRoutes[12] = 7
	body, _ := json.Marshal(map[string]any{"config": c, "version": 0})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/gm/api/settings/money-rewards", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := s.UpdateGeneralSettings(stale); err != nil {
		t.Fatal(err)
	}
	snapshot := s.Snapshot()
	if snapshot.MoneyRewards.AdventureCoinRoutes[12] != 7 || len(snapshot.MoneyRewardHistory) != 2 || snapshot.MoneyRewardHistory[0].Config.AdventureCoinRoutes[12] != 4 {
		t.Fatal("history or scoped settings lost")
	}
	if p := snapshot.MoneyRewards.Adventure(12); p.Ground || p.DirectAmount() != 1400 {
		t.Fatal("saved route did not produce one direct share", p)
	}
	snapshot.MoneyRewards.AdventureCoinRoutes[12] = 1
	snapshot.MoneyRewardHistory[0].Config.AdventureCoinRoutes[12] = 2
	loaded, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Snapshot().MoneyRewards.AdventureCoinRoutes[12] != 7 || s.Snapshot().MoneyRewardHistory[0].Config.AdventureCoinRoutes[12] != 4 {
		t.Fatal("snapshot mutated state")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/gm/api/settings/money-rewards", bytes.NewReader(body)))
	if w.Code != 400 {
		t.Fatal("stale update accepted")
	}
	c.AdventureCoinRoutes[12] = 100001
	if err = s.UpdateMoneyRewards(c, 2); err == nil {
		t.Fatal("invalid reward accepted")
	}
	c.AdventureCoinRoutes[12] = 0
	c.AdventureDailyLimit = 0
	c.AdventureRoundLimit = 0
	if err = s.UpdateMoneyRewards(c, 2); err != nil {
		t.Fatal(err)
	}
	if s.Snapshot().MoneyRewards.AdventureDailyLimit != 0 {
		t.Fatal("explicit0 remigrated")
	}
}

func TestMoneyGMGroundRoutesInitializeOldConfigOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	legacy := moneyreward.Default()
	legacy.AdventureCoinRoutes = nil
	legacy.Routes = map[uint32]uint32{12: 200, 13: 1250}
	legacy.GroundRoutes = map[uint32]uint32{12: 1, 13: 2}
	legacy.Competitive.Win = 71
	legacy.AdventureRoundLimit = 4900
	raw, err := json.Marshal(map[string]any{"money_rewards": legacy})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	initial := s.Snapshot()
	c := initial.MoneyRewards.Clone()
	if c.Adventure(12).N != 4 || c.Adventure(13).N != 8 || c.Adventure(7).N != 6 ||
		c.Competitive.Win != 71 || c.AdventureRoundLimit != 4900 {
		t.Fatal("migration changed unrelated settings or used historical counts", c)
	}
	if p := c.Adventure(13); p.Ground || p.DirectAmount() != 8000 {
		t.Fatal("migrated configuration did not produce one direct share", p)
	}
	if len(initial.MoneyRewardHistory) != 1 || initial.MoneyRewardHistory[0].Config.GroundRoutes[13] != 2 ||
		initial.MoneyRewardHistory[0].Config.Routes[13] != 1250 || initial.MoneyRewardHistory[0].Config.AdventureCoinRoutes != nil {
		t.Fatal("historical settings were not archived", initial.MoneyRewardHistory)
	}
	c.AdventureCoinRoutes[13] = 0
	c.Routes, c.GroundRoutes = nil, nil // The new form does not write history fields.
	if err := s.UpdateMoneyRewards(c, 1); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := loaded.Snapshot()
	if snapshot.MoneyRewards.Adventure(13).N != 0 || snapshot.MoneyRewardHistory[0].Config.GroundRoutes[13] != 2 ||
		snapshot.MoneyRewards.Routes[13] != 1250 {
		t.Fatal("saved zero or historical settings lost")
	}
}
