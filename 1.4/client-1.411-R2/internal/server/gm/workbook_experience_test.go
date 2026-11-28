package gm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestWorkbookXPLegacyMigrationAndReopen(t *testing.T) {
	for _, tc := range []struct {
		old        string
		hundredths int64
	}{{"0.1", -90}, {"1", 0}, {"2", 100}, {"100", 9900}} {
		t.Run(tc.old, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, []byte(`{"experience_multiplier":`+tc.old+`}`), 0600); err != nil {
				t.Fatal(err)
			}
			store, err := LoadSettings(path)
			if err != nil {
				t.Fatal(err)
			}
			got := store.Snapshot()
			if got.CompetitiveExperienceExtraHundredths() != tc.hundredths {
				t.Fatalf("migration %+v", got)
			}
			old := got.ExperienceMultiplier
			if err := store.Update(got); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				store, err = LoadSettings(path)
				if err != nil {
					t.Fatal(err)
				}
				got = store.Snapshot()
				if got.ExperienceMultiplier != old || got.CompetitiveExperienceExtraHundredths() != tc.hundredths {
					t.Fatalf("repeat migration %+v", got)
				}
				if err := store.Update(got); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestWorkbookXPExplicitZeroDoesNotRemigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"experience_multiplier":5,"competitive_experience_extra":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	got := store.Snapshot()
	if got.ExperienceMultiplier != 5 || got.CompetitiveExperienceExtraHundredths() != 0 || got.CourageExperienceMultiplier != 5 {
		t.Fatalf("separation %+v", got)
	}
	*got.CompetitiveExperienceExtra = 99
	if store.Snapshot().CompetitiveExperienceExtraHundredths() != 0 {
		t.Fatal("snapshot aliases store")
	}
	empty := NewSettingsStore("").Snapshot()
	if empty.CompetitiveExperienceExtra == nil || empty.CompetitiveExperienceExtraHundredths() != 0 {
		t.Fatalf("new default %+v", empty)
	}
}

func TestWorkbookXPExtraAPIValidationAndLegacySeparation(t *testing.T) {
	store := NewSettingsStore("")
	server := &Server{settings: store}
	put := func(body string) int {
		r := httptest.NewRecorder()
		server.Handler().ServeHTTP(r, httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(body)))
		return r.Code
	}
	for _, value := range []string{"-0.9", "0", "1.13", "100"} {
		if code := put(`{"competitive_experience_extra":` + value + `}`); code != http.StatusOK {
			t.Fatalf("%s status %d", value, code)
		}
		if store.Snapshot().ExperienceMultiplier != 1 || store.Snapshot().CourageExperienceMultiplier != 1 {
			t.Fatal("changed legacy setting")
		}
	}
	for _, value := range []string{"-0.91", "100.01", "1.001"} {
		if code := put(`{"competitive_experience_extra":` + value + `}`); code != http.StatusBadRequest {
			t.Fatalf("invalid %s status %d", value, code)
		}
	}
	if code := put(`{"experience_multiplier":5}`); code != http.StatusOK {
		t.Fatal(code)
	}
	if store.Snapshot().CompetitiveExperienceExtraHundredths() != 10000 {
		t.Fatal("legacy update replaced explicit extra")
	}
}

func TestWorkbookXPSettingsSnapshotsAreIndependent(t *testing.T) {
	store := NewSettingsStore("")
	var group sync.WaitGroup
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			for j := 0; j < 50; j++ {
				snapshot := store.Snapshot()
				*snapshot.CompetitiveExperienceExtra = float64(i)
				if store.Snapshot().CompetitiveExperienceExtraHundredths() != 0 {
					t.Error(fmt.Sprintf("snapshot mutation escaped %d", i))
					return
				}
			}
		}(i)
	}
	group.Wait()
}

func TestWorkbookXPInvalidStoredExtraFailsWithoutRewriting(t *testing.T) {
	for _, body := range []string{`{"experience_multiplier":5,"competitive_experience_extra":null}`, `{"competitive_experience_extra":-1}`, `{"competitive_experience_extra":1.234}`, `{"competitive_experience_extra":"0"}`} {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSettings(path); err == nil {
			t.Fatalf("accepted %s", body)
		}
		bytes, err := os.ReadFile(path)
		if err != nil || string(bytes) != body {
			t.Fatalf("load rewrote invalid settings %s %v", bytes, err)
		}
	}
}

func TestWorkbookXPOmittedSplitFieldSurvivesConcurrentSettingsWrite(t *testing.T) {
	for _, extraOnly := range []bool{false, true} {
		name := "old_API_preserves_new_extra"
		if extraOnly {
			name = "extra_only_preserves_new_Boss_multiplier"
		}
		t.Run(name, func(t *testing.T) {
			store := NewSettingsStore("")
			server := &Server{settings: store}
			captured := make(chan struct{})
			release := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				// Match the real handler sequence: initial Snapshot, parse
				// explicit fields, then UpdateGeneralSettings under its lock.
				stale := store.Snapshot()
				var fields GeneralExperienceUpdate
				if extraOnly {
					v := 9.0
					stale.CompetitiveExperienceExtra = &v
					fields.Extra = &v
				} else {
					v := 5.0
					stale.ExperienceMultiplier = v
					fields.Multiplier = &v
				}
				close(captured)
				<-release
				done <- store.UpdateGeneralSettings(stale, fields)
			}()
			<-captured
			body := `{"competitive_experience_extra":9}`
			if extraOnly {
				body = `{"experience_multiplier":5}`
			}
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(body)))
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if response.Code != http.StatusOK {
				t.Fatalf("concurrent handler %d %s", response.Code, response.Body.String())
			}
			final := store.Snapshot()
			if final.ExperienceMultiplier != 5 || final.CompetitiveExperienceExtraHundredths() != 900 {
				t.Fatalf("omitted XP field overwrote concurrent value %+v", final)
			}
		})
	}
}
