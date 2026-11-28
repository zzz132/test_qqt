//go:build qqt_release_activity14

package persistence

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestRootActivity14CanonicalEntriesAndRealFreeDraw(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owned-activity14.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	configs, err := s.ListActivityConfigs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, cfg := range configs {
		found[cfg.ID] = true
	}
	if !found["lucky-star-2026"] || !found["starfleece-2026"] || found["halloween-2026"] {
		t.Fatalf("wrong approved entries: %v", found)
	}
	if !activities.ReleaseActivity14 {
		t.Fatal("activity14 tag was not selected")
	}
	for _, id := range []string{"lucky-star-2026", "starfleece-2026"} {
		if _, err = s.GetActivityConfig(t.Context(), id); err != nil {
			t.Fatal(id, err)
		}
	}
	if _, err = s.GetActivityConfig(t.Context(), "halloween-2026"); !errors.Is(err, activities.ErrClosed) {
		t.Fatalf("Halloween get: %v", err)
	}
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 100000
	if _, err = s.LoadOrCreate(t.Context(), 701, profile); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 18, 12, 0, 0, 0, activities.Beijing)
	request := activities.Request{ActivityID: "lucky-star-2026", RequestID: "owned-free-1", Action: "free-draw", Quantity: 1}
	result, err := s.applyActivityAction(t.Context(), 701, request, at, func() (uint32, error) { return 0, nil })
	if err != nil || result.Replayed {
		t.Fatalf("first free draw: %+v %v", result, err)
	}
	after, err := s.Load(t.Context(), 701)
	if err != nil {
		t.Fatal(err)
	}
	request.RequestID = "owned-free-rejected"
	if _, err = s.applyActivityAction(t.Context(), 701, request, at, func() (uint32, error) { t.Fatal("daily rejection must precede RNG"); return 0, nil }); !errors.Is(err, activities.ErrDailyLimit) {
		t.Fatalf("second free draw: %v", err)
	}
	unchanged, err := s.Load(t.Context(), 701)
	if err != nil || unchanged.GameInfo.Money != after.GameInfo.Money {
		t.Fatal("daily rejection changed balance", err)
	}
	request.RequestID = "owned-free-1"
	replay, err := s.applyActivityAction(t.Context(), 701, request, at, func() (uint32, error) { t.Fatal("replay must precede RNG"); return 0, nil })
	if err != nil || !replay.Replayed {
		t.Fatalf("replayed free draw: %+v %v", replay, err)
	}
}

func TestRootActivity14PreservesLegacyClosedConfigAndGMEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owned-existing-activity14.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := s.GetActivityConfig(t.Context(), "lucky-star-2026")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Title = "Owned administrator title"
	cfg.Lottery.Price = 6123
	saved, err := s.SaveActivityConfig(t.Context(), cfg, "owned-test-admin")
	if err != nil {
		t.Fatal(err)
	}
	legacy := activities.DefaultConfigs()[0]
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO activity_configs(id,revision,config_json) VALUES(?,?,?)`, "halloween-2026", legacy.Revision, string(raw)); err != nil {
		t.Fatal(err)
	}
	s.Close()
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	actual, err := reopened.GetActivityConfig(t.Context(), "lucky-star-2026")
	if err != nil || actual.Revision != saved.Revision || actual.Title != saved.Title || actual.Lottery.Price != 6123 {
		t.Fatal("administrator config overwritten", actual, err)
	}
	if _, err = reopened.GetActivityConfig(t.Context(), "halloween-2026"); !errors.Is(err, activities.ErrClosed) {
		t.Fatal("legacy closed entry reopened", err)
	}
	var retained string
	if err = reopened.db.QueryRow(`SELECT config_json FROM activity_configs WHERE id=?`, "halloween-2026").Scan(&retained); err != nil || retained != string(raw) {
		t.Fatal("legacy stored bytes changed", err)
	}
}
