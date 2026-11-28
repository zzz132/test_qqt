package gm

// New v2 rows through the existing authenticated read-only feed. NOT_RUN here;
// Root runs this using the existing isolated httptest/TempDir fixture.
import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/server/persistence"
)

func TestS03WindowV2UsesExistingGMAuthenticationAndNeutralAction(t *testing.T) {
	server, store := enforcementGM(t, true)
	before, err := store.Load(t.Context(), 1)
	if err != nil { t.Fatal(err) }
	sample, err := memorywindowv2.ParseSample("ok", "1ffff", "00" + memorywindowv2.BaselineHex[2:])
	if err != nil { t.Fatal(err) }
	request := persistence.MemoryWindowV2ObservationRequest{
		UIN: 1, RoomID: 7, GameID: 77, StageID: 88,
		ScopeSHA256: strings.Repeat("a", 64), BindingSHA256: strings.Repeat("b", 64),
		ManifestSHA256: memorywindowv2.ManifestSHA256(), ProfileSHA256: memorywindowv2.ProfileSHA256(),
		QualificationSHA256: strings.Repeat("d", 64), Sample: sample, BoundOnline: true,
	}
	change, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
	if err != nil || !change.Created { t.Fatal(change, err) }
	request.Sample = memorywindowv2.Sample{Status: memorywindowv2.StatusModuleUnknown}
	request.QualificationSHA256 = memorywindowv2.ZeroDigest
	request.HealthOrdinal = 1
	health, err := store.RecordMemoryWindowV2Observation(t.Context(), request)
	if err != nil || !health.Created { t.Fatal(health, err) }
	request.BindingSHA256 = strings.Repeat("c", 64)
	if duplicate, err := store.RecordMemoryWindowV2Observation(t.Context(), request); err != nil || duplicate.Created || duplicate.EventID != health.EventID {
		t.Fatal(duplicate, err)
	}
	call := func(suffix, user, password string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/gm/api/enforcement-notifications" + suffix, nil)
		if user != "" { req.SetBasicAuth(user, password) }
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, req)
		return response
	}
	for _, credentials := range [][2]string{{"", ""}, {"ordinary-player", "test-secret"}, {"synthetic-evidence-admin", "wrong"}} {
		response := call("", credentials[0], credentials[1])
		if response.Code != http.StatusUnauthorized || strings.Contains(response.Body.String(), change.EventID) || strings.Contains(response.Body.String(), health.EventID) {
			t.Fatal("v2 evidence escaped GM authorization", response.Code)
		}
	}
	response := call("", "synthetic-evidence-admin", "test-secret")
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" { t.Fatal(response.Code) }
	var feed struct {
		Principal string `json:"principal"`
		Stream string `json:"stream_id"`
		Next int64 `json:"next_cursor"`
		Events []persistence.EnforcementEvidence `json:"events"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &feed); err != nil || feed.Principal != "synthetic-evidence-admin" || len(feed.Stream) != 64 || len(feed.Events) != 2 { t.Fatal(feed, err) }
	for index, row := range feed.Events {
		var proof persistence.MemoryWindowV2ObservationAudit
		if err = json.Unmarshal(row.Evidence, &proof); err != nil || row.Kind != "memory_window_v2" || proof.SchemaVersion != 2 ||
			proof.ActualAction != "none" || proof.ExperienceDebit != 0 || proof.Action != row.Action || len(proof.Windows) != 17 || len(proof.ValuesHex) != 116 {
			t.Fatal(row, proof, err)
		}
		if index == 0 && (row.Action != "record_only" || proof.Function != "代码完整性异常；功能待核") ||
			index == 1 && (row.Action != "health_only" || proof.Function != "监测不可用；未判定作弊") {
			t.Fatal("v2 monitor/health represented as a sanction", row, proof)
		}
	}
	if repeated := call("", "synthetic-evidence-admin", "test-secret"); repeated.Body.String() != response.Body.String() { t.Fatal("read changed durable v2 identity") }
	if next := call("?after=" + jsonNumber(feed.Next), "synthetic-evidence-admin", "test-secret"); !strings.Contains(next.Body.String(), `"events":[]`) { t.Fatal("v2 cursor redelivered prior events", next.Body.String()) }
	after, err := store.Load(t.Context(), 1)
	if err != nil || !reflect.DeepEqual(before, after) { t.Fatal("v2 evidence feed changed account", err) }
}
