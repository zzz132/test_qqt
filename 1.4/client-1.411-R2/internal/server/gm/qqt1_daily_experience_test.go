package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQQT1DailyModeHTTPPersistenceAndExplicitOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := NewSettingsStore(path)
	handler := (&Server{settings: store}).Handler()
	request := func(method, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, "/gm/api/settings", strings.NewReader(body)))
		return response
	}
	if store.Snapshot().CompetitiveDailyMode != 0 {
		t.Fatal("new installs selected a daily mode without GM choice")
	}
	for _, mode := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "13", "0"} {
		response := request(http.MethodPut, `{"competitive_daily_mode":`+mode+`,"competitive_daily_experience_base":123456,"courage_experience_multiplier":7}`)
		if response.Code != http.StatusOK {
			t.Fatalf("mode %s: %d %s", mode, response.Code, response.Body.String())
		}
		reloaded, err := LoadSettings(path)
		if err != nil {
			t.Fatal(err)
		}
		response = request(http.MethodGet, "")
		var returned Settings
		if err := json.Unmarshal(response.Body.Bytes(), &returned); err != nil {
			t.Fatal(err)
		}
		if returned.CompetitiveDailyMode != reloaded.Snapshot().CompetitiveDailyMode || returned.CompetitiveDailyExperienceBase != 123456 || returned.CourageExperienceMultiplier != 7 {
			t.Fatalf("GET/reopen lost daily fields: %+v", returned)
		}
	}
	if store.Snapshot().CompetitiveDailyMode != 0 {
		t.Fatal("explicit mode zero did not disable the daily mode")
	}
	for _, body := range []string{`{"competitive_daily_mode":9}`, `{"competitive_daily_mode":999}`, `{"competitive_daily_mode":-1}`, `{"competitive_daily_mode":1.5}`, `{"competitive_daily_experience_base":0}`} {
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		response := request(http.MethodPut, body)
		after, readErr := os.ReadFile(path)
		if response.Code != http.StatusBadRequest || readErr != nil || string(before) != string(after) {
			t.Fatalf("invalid update changed durable settings: %s: %d %v", body, response.Code, readErr)
		}
	}
}

func TestQQT1OmittedDailyFieldsDoNotOverwriteConcurrentGMUpdate(t *testing.T) {
	store := NewSettingsStore("")
	stale := store.Snapshot()
	mode, base := uint32(8), uint32(765432)
	if err := store.UpdateGeneralSettings(store.Snapshot(), GeneralExperienceUpdate{DailyMode: &mode, DailyBase: &base}); err != nil {
		t.Fatal(err)
	}
	extra := 1.25
	if err := store.UpdateGeneralSettings(stale, GeneralExperienceUpdate{Extra: &extra}); err != nil {
		t.Fatal(err)
	}
	got := store.Snapshot()
	if got.CompetitiveDailyMode != mode || got.CompetitiveDailyExperienceBase != base || got.CompetitiveExperienceExtraHundredths() != 125 {
		t.Fatalf("omitted daily fields reverted a newer selection: %+v", got)
	}
	stale = got
	off := uint32(0)
	if err := store.UpdateGeneralSettings(stale, GeneralExperienceUpdate{DailyMode: &off}); err != nil {
		t.Fatal(err)
	}
	if store.Snapshot().CompetitiveDailyMode != 0 || store.Snapshot().CompetitiveDailyExperienceBase != base {
		t.Fatal("explicit off or omitted base presence was lost")
	}
}
