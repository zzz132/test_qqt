package persistence

import (
	"context"
	"encoding/json"
	"path/filepath"
	"qqtang/internal/game/activities"
	"testing"
	"time"
)

func TestActivityHistorySurvivesReopenAndExpiry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	ctx := context.Background()
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	originals := map[string]string{}
	for _, id := range []string{activities.HalloweenID, activities.LuckyStarID} {
		c, err := store.GetActivityConfig(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(c)
		originals[id] = string(raw)
		for i := 0; i < 2; i++ {
			c.Title += "修改"
			if c.Lottery != nil {
				c.Lottery.Price += 1000
			}
			c, err = store.SaveActivityConfig(ctx, c, "GM:history-test")
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	old, err := store.GetActivityConfig(ctx, activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	old.ID = "halloween-2025"
	old.Revision = 0
	old.Status = "draft"
	if _, err = store.SaveActivityConfig(ctx, old, "GM:archive-test"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CleanupExpiredActivities(ctx, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for id, want := range originals {
		history, err := store.ListActivityConfigHistory(ctx, id)
		if err != nil || len(history) != 3 {
			t.Fatal(id, len(history), err)
		}
		raw, _ := json.Marshal(history[2].Config)
		if string(raw) != want {
			t.Fatal("original snapshot changed", id)
		}
		if history[0].Config.Revision != 3 || history[0].Actor != "GM:history-test" || history[0].SavedAt.IsZero() {
			t.Fatal(history[0])
		}
		current, err := store.GetActivityConfig(ctx, id)
		if err != nil || current.Revision != 3 {
			t.Fatal(current, err)
		}
		if _, err := store.SaveActivityConfig(ctx, history[2].Config, "GM:stale-save"); err != activities.ErrRevisionConflict {
			t.Fatal("accepted historical overwrite", err)
		}
	}
	configs, err := store.ListActivityConfigs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range configs {
		if c.ID == old.ID {
			return
		}
	}
	t.Fatal("past period disappeared")
}
