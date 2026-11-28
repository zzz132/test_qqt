package gm

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/clientintegrity15"
	"qqtang/internal/server/persistence"
)

func TestEnforcementMonitorUsesExistingAuthenticatedReadOnlyFeed(t *testing.T) {
	server, store := enforcementGM(t, true) // Synthetic SQLite and in-memory HTTP only.
	before, err := store.Load(t.Context(), 1)
	if err != nil { t.Fatal(err) }
	request := persistence.Integrity15ObservationRequest{UIN: 1, RoomID: 7, GameID: 77, StageID: 88,
		BindingSHA256: strings.Repeat("a", 64), ScopeSHA256: strings.Repeat("c",64), ManifestSHA256: clientintegrity15.ManifestSHA256(), BoundOnline: true}
	for _, m := range clientintegrity15.Baseline().Modules {
		request.Modules = append(request.Modules, clientintegrity15.ModuleIdentity{ID: m.ID, SHA256: m.SHA256, Timestamp: m.Timestamp, ImageSize: m.ImageSize})
	}
	for _, p := range clientintegrity15.Baseline().Points {
		value, err := hex.DecodeString(p.Expected)
		if err != nil { t.Fatal(err) }
		request.Readings = append(request.Readings, clientintegrity15.Observation{PointID: p.ID, Actual: value[0], Readable: true})
	}
	request.Readings[0].Actual ^= 1
	receipt, err := store.RecordIntegrity15Observation(t.Context(), request)
	if err != nil || !receipt.Created { t.Fatal(receipt, err) }
	if duplicate, err := store.RecordIntegrity15Observation(t.Context(), request); err != nil || duplicate.Created || duplicate.EventID != receipt.EventID {
		t.Fatal("monitor duplicate did not retain the existing action ID", duplicate, err)
	}
	call := func(method, suffix, username, password string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/gm/api/enforcement-notifications"+suffix, nil)
		if username != "" { r.SetBasicAuth(username, password) }
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w
	}
	for _, credentials := range [][2]string{{"", ""}, {"ordinary-player", "test-secret"}, {"synthetic-evidence-admin", "wrong"}} {
		response := call(http.MethodGet, "", credentials[0], credentials[1])
		if response.Code != http.StatusUnauthorized || strings.Contains(response.Body.String(), receipt.EventID) {
			t.Fatal("record-only evidence bypassed existing administrator authentication", response.Code)
		}
	}
	if response := call(http.MethodPost, "", "synthetic-evidence-admin", "test-secret"); response.Code != http.StatusMethodNotAllowed {
		t.Fatal("monitor added a mutation to the GM read feed", response.Code)
	}
	response := call(http.MethodGet, "", "synthetic-evidence-admin", "test-secret")
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" { t.Fatal(response.Code) }
	var feed struct {
		Principal string `json:"principal"`
		Stream string `json:"stream_id"`
		Next int64 `json:"next_cursor"`
		Events []persistence.EnforcementEvidence `json:"events"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &feed); err != nil || feed.Principal != "synthetic-evidence-admin" || len(feed.Stream) != 64 || len(feed.Events) != 1 {
		t.Fatal(feed, err)
	}
	var proof persistence.Integrity15ObservationAudit
	if err = json.Unmarshal(feed.Events[0].Evidence, &proof); err != nil || feed.Events[0].ID != receipt.EventID ||
		feed.Events[0].Kind != "integrity15" || feed.Events[0].Action != "record_only" || proof.Action != "record_only" || proof.ExperienceDebit != 0 {
		t.Fatal("GM actual action was inferred from old kind instead of stored action", proof, err)
	}
	if repeat := call(http.MethodGet, "", "synthetic-evidence-admin", "test-secret"); repeat.Body.String() != response.Body.String() {
		t.Fatal("read/retry changed action identity or stream")
	}
	if after := call(http.MethodGet, "?after="+jsonNumber(feed.Next), "synthetic-evidence-admin", "test-secret"); !strings.Contains(after.Body.String(), `"events":[]`) {
		t.Fatal("committed monitor event repeated after cursor", after.Body.String())
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || !reflect.DeepEqual(before, profile) { t.Fatal("monitor/feed changed account", err) }
	unauthenticated, _ := enforcementGM(t, false)
	w := httptest.NewRecorder()
	unauthenticated.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/gm/api/enforcement-notifications", nil))
	if w.Code != http.StatusServiceUnavailable { t.Fatal("no-credentials mode exposed monitor feed", w.Code) }
}
