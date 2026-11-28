//go:build !qqt_release_no_halloween && !qqt_release_activity14

package persistence

import (
	"path/filepath"
	"testing"

	"qqtang/internal/game/activities"
)

func TestReleaseDefaultKeepsDev13ActivitiesAndHistory(t *testing.T) {
	if activities.ReleaseNoHalloween {
		t.Fatal("dev1.3 must allow GM-configured activities")
	}
	s, err := OpenPlayerStore(filepath.Join(t.TempDir(), "owned-dev13-profile.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{activities.HalloweenID, activities.LuckyStarID} {
		cfg, err := s.GetActivityConfig(t.Context(), id)
		if err != nil || cfg.ID != id {
			t.Fatalf("missing dev1.3 default %s: %+v %v", id, cfg, err)
		}
		for _, table := range []string{"activity_configs", "activity_config_history"} {
			column := "activity_id"
			if table == "activity_configs" {
				column = "id"
			}
			var count int
			if err := s.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE `+column+`=?`, id).Scan(&count); err != nil || count == 0 {
				t.Fatalf("missing dev1.3 %s row for %s: count=%d err=%v", table, id, count, err)
			}
		}
		updated, err := s.SaveActivityConfig(t.Context(), cfg, "synthetic-dev13-admin")
		if err != nil || updated.Revision != cfg.Revision+1 {
			t.Fatalf("GM edit failed %s: %+v %v", id, updated, err)
		}
	}
}
