package gm

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/server/persistence"
)

func TestQQT4DailyRotationHTTPBothAndInvalidNoMutation(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	handler := (&Server{store: store, settings: NewSettingsStore("")}).Handler()
	request := func(method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(method, "/gm/api/daily-rotation", strings.NewReader(body)))
		return r
	}
	r := request(http.MethodGet, "")
	var today persistence.DailyRotation
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &today) != nil || today.CompetitiveMode == 0 || today.AdventureRoute == 0 {
		t.Fatal(r.Code, r.Body.String())
	}
	r = request(http.MethodPut, fmt.Sprintf(`{"day":%q,"competitive_mode":8,"adventure_route":13}`, today.Tomorrow))
	var updated persistence.DailyRotation
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &updated) != nil || updated.TomorrowCompetitiveMode != 8 || updated.TomorrowAdventureRoute != 13 || updated.CompetitiveMode != today.CompetitiveMode || updated.AdventureRoute != today.AdventureRoute {
		t.Fatal(r.Code, r.Body.String())
	}
	for _, body := range []string{fmt.Sprintf(`{"day":%q,"competitive_mode":999}`, today.Tomorrow), fmt.Sprintf(`{"day":%q,"adventure_route":1}`, today.Tomorrow), fmt.Sprintf(`{"day":%q,"competitive_mode":1}`, today.Day), `{"day":"2026-02-30","competitive_mode":1}`, `{"unexpected":1}`, `{"competitive_mode":null}`, `{`} {
		r = request(http.MethodPut, body)
		if r.Code != 400 {
			t.Fatal(body, r.Code, r.Body.String())
		}
	}
	got, err := store.DailyRotationAt(t.Context(), time.Now())
	if err != nil || got != updated {
		t.Fatal("invalid HTTP update changed schedule", got, err)
	}
	r = request(http.MethodPut, fmt.Sprintf(`{"day":%q,"competitive_mode":0}`, today.Tomorrow))
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	got, err = store.DailyRotationAt(t.Context(), time.Now())
	if err != nil || got.TomorrowCompetitiveMode != 0 || got.TomorrowAdventureRoute != 13 {
		t.Fatal("omitted route overwritten", got, err)
	}
}
