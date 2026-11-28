package gm

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/clientintegrity15"
	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func enforcementGM(t *testing.T, configured bool) (*Server, *persistence.PlayerStore) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic-gm.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.Save(t.Context(), 1, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	catalog, _ := equipment.NewCatalog(nil)
	var options []Option
	if configured {
		credentials, err := NewCredentials("synthetic-evidence-admin", "test-secret")
		if err != nil {
			t.Fatal(err)
		}
		options = append(options, WithCredentials(credentials))
	}
	server, err := New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, options...)
	if err != nil {
		t.Fatal(err)
	}
	return server, store
}

func TestEnforcementGMFeedRequiresRealConfiguredAdministratorAndIsReadOnly(t *testing.T) {
	server, store := enforcementGM(t, true)
	request := persistence.Integrity15BanRequest{UIN: 1, RoomID: 7, GameID: 77, StageID: 88,
		BindingSHA256: strings.Repeat("a", 64), ManifestSHA256: clientintegrity15.ManifestSHA256(), BoundOnline: true}
	for _, m := range clientintegrity15.Baseline().Modules {
		request.Modules = append(request.Modules, clientintegrity15.ModuleIdentity{ID: m.ID, SHA256: m.SHA256, Timestamp: m.Timestamp, ImageSize: m.ImageSize})
	}
	for _, p := range clientintegrity15.Baseline().Points {
		b, _ := hex.DecodeString(p.Expected)
		request.Readings = append(request.Readings, clientintegrity15.Observation{PointID: p.ID, Actual: b[0], Readable: true})
	}
	request.Readings[0].Actual ^= 1
	first, err := store.ApplyIntegrity15Ban(t.Context(), request)
	if err != nil || !first.Applied {
		t.Fatal(first, err)
	}
	if _, err = store.ApplyIntegrity15Ban(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, user, password string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		if user != "" {
			r.SetBasicAuth(user, password)
		}
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w
	}
	path := "/gm/api/enforcement-notifications"
	for _, pair := range [][2]string{{"", ""}, {"ordinary-player", "test-secret"}, {"synthetic-evidence-admin", "wrong"}} {
		if got := call("GET", path, pair[0], pair[1]); got.Code != http.StatusUnauthorized || strings.Contains(got.Body.String(), first.EventID) {
			t.Fatal("evidence leaked to unauthenticated/wrong-account reader", got.Code)
		}
	}
	for _, suffix := range []string{"?after=-1", "?after=999999999999999999999", "?limit=0", "?limit=101"} {
		if got := call("GET", path+suffix, "synthetic-evidence-admin", "test-secret"); got.Code != 400 {
			t.Fatal("unbounded evidence query accepted", suffix, got.Code)
		}
	}
	if got := call("POST", path, "synthetic-evidence-admin", "test-secret"); got.Code != 405 {
		t.Fatal("GM feed gained a punishment mutation endpoint")
	}
	got := call("GET", path, "synthetic-evidence-admin", "test-secret")
	if got.Code != 200 || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(got.Code, got.Body.String())
	}
	var result struct {
		Principal string                            `json:"principal"`
		Next      int64                             `json:"next_cursor"`
		Events    []persistence.EnforcementEvidence `json:"events"`
	}
	if err = json.Unmarshal(got.Body.Bytes(), &result); err != nil || len(result.Events) != 1 || result.Events[0].ID != first.EventID || result.Principal != "synthetic-evidence-admin" {
		t.Fatal("exact once-only GM event missing", result, err)
	}
	repeat := call("GET", path, "synthetic-evidence-admin", "test-secret")
	if repeat.Body.String() != got.Body.String() {
		t.Fatal("reading a notification changed its identity or applied action again")
	}
	after := call("GET", path+"?after="+jsonNumber(result.Next), "synthetic-evidence-admin", "test-secret")
	if !strings.Contains(after.Body.String(), `"events":[]`) {
		t.Fatal("acknowledged cursor replayed an old notification", after.Body.String())
	}
}

func jsonNumber(value int64) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestEnforcementGMFeedClosedWhenGMAuthenticationNotConfigured(t *testing.T) {
	server, _ := enforcementGM(t, false)
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/gm/api/enforcement-notifications", nil))
	if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), `"events"`) {
		t.Fatal("optional local-debug auth opened enforcement data to ordinary readers", w.Code)
	}
}
