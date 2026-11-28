package gm

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestAdventureExtraMigrationExplicitZeroAndReopen(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       int64
	}{
		{"default", `{}`, 0},
		{"legacy_shared", `{"experience_multiplier":3}`, 200},
		{"legacy_separate", `{"experience_multiplier":9,"courage_experience_multiplier":2.5}`, 150},
		{"legacy_reduction", `{"courage_experience_multiplier":0.1}`, -90},
		{"explicit_zero", `{"courage_experience_multiplier":5,"adventure_experience_extra":0}`, 0},
		{"explicit_extra", `{"adventure_experience_extra":1.25}`, 125},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "gm-settings.json")
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 3; i++ {
				store, err := LoadSettings(path)
				if err != nil {
					t.Fatal(err)
				}
				got := store.Snapshot()
				if got.AdventureExperienceExtra == nil || got.AdventureExperienceExtraHundredths() != tc.want {
					t.Fatalf("load %d: %+v", i, got)
				}
				*got.AdventureExperienceExtra = 99
				if store.Snapshot().AdventureExperienceExtraHundredths() != tc.want {
					t.Fatal("snapshot aliases live setting")
				}
				if err = store.Update(store.Snapshot()); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestAdventureExtraHTTPZeroPersistenceValidationAndSeparation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gm-settings.json")
	store := NewSettingsStore(path)
	handler := (&Server{settings: store}).Handler()
	put := func(body string) int {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(body)))
		return r.Code
	}
	for _, tc := range []struct {
		value string
		want  int64
	}{{"1", 100}, {"0", 0}, {"0.25", 25}, {"100", 10000}, {"-0.9", -90}} {
		if code := put(`{"adventure_experience_extra":` + tc.value + `}`); code != http.StatusOK {
			t.Fatalf("%s: %d", tc.value, code)
		}
		s := store.Snapshot()
		if s.AdventureExperienceExtraHundredths() != tc.want || s.ExperienceMultiplier != 1 || s.CourageExperienceMultiplier != 1 || s.CompetitiveExperienceExtraHundredths() != 0 {
			t.Fatal("independent fields changed", s)
		}
		loaded, err := LoadSettings(path)
		if err != nil || loaded.Snapshot().AdventureExperienceExtraHundredths() != tc.want {
			t.Fatal("save/reopen mismatch", err)
		}
	}
	for _, value := range []string{"-0.91", "100.01", "1.001", `"0"`} {
		if code := put(`{"adventure_experience_extra":` + value + `}`); code != http.StatusBadRequest {
			t.Fatalf("invalid %s: %d", value, code)
		}
		if store.Snapshot().AdventureExperienceExtraHundredths() != -90 {
			t.Fatal("invalid update changed live value")
		}
	}
	if code := put(`{"courage_experience_multiplier":3}`); code != http.StatusOK || store.Snapshot().AdventureExperienceExtraHundredths() != 200 {
		t.Fatal("legacy API conversion", code)
	}
	if code := put(`{"courage_experience_multiplier":5,"adventure_experience_extra":0}`); code != http.StatusOK || store.Snapshot().AdventureExperienceExtraHundredths() != 0 {
		t.Fatal("explicit zero lost", code)
	}
	if code := put(`{"experience_multiplier":7,"competitive_experience_extra":2}`); code != http.StatusOK || store.Snapshot().AdventureExperienceExtraHundredths() != 0 {
		t.Fatal("competitive settings changed adventure", code)
	}
}

func TestAdventureExtraRejectsInvalidStoredValuesWithoutRewriting(t *testing.T) {
	for _, value := range []string{"null", "-1", "100.01", "1.234", `"0"`} {
		body := `{"adventure_experience_extra":` + value + `}`
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSettings(path); err == nil {
			t.Fatalf("accepted %s", body)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != body {
			t.Fatal("failed load rewrote config", err)
		}
	}
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		store := NewSettingsStore("")
		s := store.Snapshot()
		s.AdventureExperienceExtra = &value
		if err := store.Update(s); err == nil || store.Snapshot().AdventureExperienceExtraHundredths() != 0 {
			t.Fatal("invalid floating value published", value, err)
		}
	}
}

func TestAdventureExtraOmittedFieldsSurviveConcurrentSettingsWrite(t *testing.T) {
	store := NewSettingsStore("")
	stale := store.Snapshot()
	extra := 1.25
	if err := store.UpdateGeneralSettings(store.Snapshot(), GeneralExperienceUpdate{AdventureExtra: &extra}); err != nil {
		t.Fatal(err)
	}
	competitive := 3.0
	if err := store.UpdateGeneralSettings(stale, GeneralExperienceUpdate{Extra: &competitive}); err != nil {
		t.Fatal(err)
	}
	if s := store.Snapshot(); s.AdventureExperienceExtraHundredths() != 125 || s.CompetitiveExperienceExtraHundredths() != 300 {
		t.Fatal("stale settings overwrote adventure", s)
	}
	var group sync.WaitGroup
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			for j := 0; j < 50; j++ {
				s := store.Snapshot()
				*s.AdventureExperienceExtra = float64(i)
				if store.Snapshot().AdventureExperienceExtraHundredths() != 125 {
					t.Error(fmt.Sprint("snapshot mutation escaped ", i))
					return
				}
			}
		}(i)
	}
	group.Wait()
}
