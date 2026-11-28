package gm

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestDailyFinalExperienceSettingsAreLiveAndIndependentOfCourage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gm-settings.json")
	store := NewSettingsStore(path)
	if got := store.Snapshot().CompetitiveDailyExperienceBase; got != 200_000 {
		t.Fatalf("default daily base %d", got)
	}
	handler := (&Server{settings: store}).Handler()
	put := func(body string) int {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(body)))
		return response.Code
	}
	if got := store.Snapshot().CompetitiveDailyExperienceLimit(); got != 400_000 {
		t.Fatalf("default daily final limit %d", got)
	}
	if code := put(`{"courage_experience_multiplier":5}`); code != http.StatusOK {
		t.Fatal(code)
	}
	for _, test := range []struct {
		json string
		want uint32
	}{{`{"experience_multiplier":0.1}`, 20_000}, {`{"experience_multiplier":1.13}`, 226_000},
		{`{"experience_multiplier":2}`, 400_000}, {`{"experience_multiplier":2.5}`, 500_000},
		{`{"experience_multiplier":100}`, 20_000_000}} {
		if code := put(test.json); code != http.StatusOK {
			t.Fatal(code)
		}
		current := store.Snapshot()
		if current.CompetitiveDailyExperienceLimit() != test.want*2 || current.CourageExperienceMultiplier != 5 {
			t.Fatalf("live/independent settings %+v want %d", current, test.want)
		}
	}
	if code := put(`{"competitive_daily_experience_base":200000,"experience_multiplier":2}`); code != http.StatusOK {
		t.Fatal(code)
	}
	for _, body := range []string{`{"competitive_daily_experience_base":0}`, `{"competitive_daily_experience_base":1}`, `{"competitive_daily_experience_base":10000001}`} {
		if code := put(body); code != http.StatusBadRequest || store.Snapshot().CompetitiveDailyExperienceLimit() != 800_000 {
			t.Fatalf("invalid update changed settings %s: %d %+v", body, code, store.Snapshot())
		}
	}
	reloaded, err := LoadSettings(path)
	if err != nil || reloaded.Snapshot().CompetitiveDailyExperienceLimit() != 800_000 || reloaded.Snapshot().CourageExperienceMultiplier != 5 {
		t.Fatalf("durable settings %+v %v", reloaded, err)
	}
}
