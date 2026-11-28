package probe

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	gmserver "qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
	"qqtang/internal/server/registrationip"
)

// Use the real registration handler, shared store and bot HTTP handler. No
// group bot, external service, player database or live server is contacted.
func TestRegistrationRiskRejectedBeforeBotApproval(t *testing.T) {
	const token = "synthetic-registration-bot-boundary-token"
	t.Setenv("QQT_QQBOT_TOKEN", token)
	server := qqt4IPRegistrationServer(t, gmserver.RegistrationApproval)
	now := time.Now().UTC()
	document := registrationip.Document{Version: 1, GeneratedAt: now}
	categories := []string{"datacenter", "vpn", "proxy", "tor", "high_risk"}
	for index, category := range categories {
		segment := index + 10
		document.Sources = append(document.Sources, registrationip.Source{
			Name: "synthetic-" + category, Category: category,
			URL:    "https://example.invalid/registration-fixture/" + category,
			SHA256: strings.Repeat("0", 64), Attribution: "synthetic test fixture",
			FetchedAt: now.Add(-time.Minute), ValidUntil: now.Add(24 * time.Hour),
			CIDRs: []string{fmt.Sprintf("198.18.%d.0/24", segment), fmt.Sprintf("2001:db8:%d::/48", segment)},
		})
	}
	rules, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	rulesPath := filepath.Join(t.TempDir(), "synthetic-risk-rules.json")
	if err := os.WriteFile(rulesPath, rules, 0600); err != nil {
		t.Fatal(err)
	}
	server.config.RegistrationIP = registrationip.Config{RulesPath: rulesPath}
	catalog, err := equipment.NewCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	gm, err := gmserver.New(server.playerStore, nil, catalog, t.TempDir(),
		func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	handler := gm.Handler()
	call := func(t *testing.T, method, path, body, suppliedToken string, output any) int {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("X-Internal-Token", suppliedToken)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if output != nil {
			if err := json.Unmarshal(response.Body.Bytes(), output); err != nil {
				t.Fatalf("decode %s %s: %v", method, path, err)
			}
		}
		return response.Code
	}
	assertNoAccount := func(t *testing.T, uin uint32) {
		t.Helper()
		if _, _, err := server.playerStore.PasswordParameters(t.Context(), uin); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("rejected account %d has credentials: %v", uin, err)
		}
		if _, err := server.playerStore.Load(t.Context(), uin); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("rejected account %d has profile/reward: %v", uin, err)
		}
		if state, err := server.playerStore.RegistrationStatus(t.Context(), uin); err != nil || state != "" {
			t.Fatalf("rejected account %d entered review state %q: %v", uin, state, err)
		}
	}
	for index, category := range categories {
		segment := index + 10
		for variant, remote := range []string{
			fmt.Sprintf("198.18.%d.7:1000", segment),
			fmt.Sprintf("[::ffff:198.18.%d.7]:1001", segment),
			fmt.Sprintf("[2001:db8:%d::7]:1002", segment),
		} {
			t.Run(fmt.Sprintf("%s/address-%d", category, variant), func(t *testing.T) {
				uin := uint32(21000 + index*3 + variant)
				if d := server.registrationIPDecision(remote); !d.Blocked || d.Reason != category {
					t.Fatalf("fixture did not exercise %s: %+v", category, d)
				}
				result, keep := qqt4IPAuthExchange(t, server, remote, &connectionSession{}, registrationTestFrame(t, uin, "register8"))
				if result.Accepted || keep || result.Reason != registrationIPRejectedMessage {
					t.Fatalf("risk registration not rejected: accepted=%v keep=%v reason=%q", result.Accepted, keep, result.Reason)
				}
				assertNoAccount(t, uin)
				var status struct {
					Status string `json:"status"`
				}
				if code := call(t, http.MethodGet, fmt.Sprintf("/gm/api/qq-activation?uin=%d", uin), "", token, &status); code != http.StatusOK || status.Status != "none" {
					t.Fatalf("bot sees rejected request: HTTP %d status=%q", code, status.Status)
				}
				var approval struct {
					OK     bool   `json:"ok"`
					Reason string `json:"reason"`
				}
				if code := call(t, http.MethodPost, "/gm/api/qq-activation", fmt.Sprintf(`{"qq":%d}`, uin), token, &approval); code != http.StatusOK || approval.OK || approval.Reason != "not_pending" {
					t.Fatalf("bot approved rejected request: HTTP %d %+v", code, approval)
				}
				if code := call(t, http.MethodPost, fmt.Sprintf("/gm/api/registrations/%d/approve", uin), "", "", nil); code != http.StatusConflict {
					t.Fatalf("GM approved absent request: HTTP %d", code)
				}
				assertNoAccount(t, uin)
			})
		}
	}
	var list struct {
		Requests []persistence.RegistrationRequest `json:"requests"`
	}
	if code := call(t, http.MethodGet, "/gm/api/registrations", "", "", &list); code != http.StatusOK || len(list.Requests) != 0 {
		t.Fatalf("risk requests reached review queue: HTTP %d requests=%d", code, len(list.Requests))
	}
	if code := call(t, http.MethodGet, "/gm/api/qq-activation?uin=21999", "", "wrong-synthetic-token", nil); code != http.StatusForbidden {
		t.Fatalf("bot authentication changed: HTTP %d", code)
	}

	// A nonmatching source must still reach approval, and the actual bot route
	// must approve it once. An empty queue alone would miss blanket rejection.
	const controlUIN uint32 = 21999
	result, _ := qqt4IPAuthExchange(t, server, "198.19.10.7:1000", &connectionSession{}, registrationTestFrame(t, controlUIN, "register8"))
	if !result.Accepted {
		t.Fatalf("nonmatching registration rejected: %q", result.Reason)
	}
	if code := call(t, http.MethodGet, "/gm/api/registrations", "", "", &list); code != http.StatusOK || len(list.Requests) != 1 || list.Requests[0].UIN != controlUIN {
		t.Fatalf("legitimate request missing or mixed with blocked requests: HTTP %d %+v", code, list.Requests)
	}
	var status struct {
		Status string `json:"status"`
	}
	if code := call(t, http.MethodGet, "/gm/api/qq-activation?uin=21999", "", token, &status); code != http.StatusOK || status.Status != "pending" {
		t.Fatalf("legitimate bot status: HTTP %d %q", code, status.Status)
	}
	var approval struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	if code := call(t, http.MethodPost, "/gm/api/qq-activation", `{"qq":21999}`, token, &approval); code != http.StatusOK || !approval.OK {
		t.Fatalf("legitimate bot approval: HTTP %d %+v", code, approval)
	}
	profile, err := server.playerStore.Load(t.Context(), controlUIN)
	if err != nil || profile.GameInfo.Money != 23 {
		t.Fatalf("approved control/reward: money=%d err=%v", profile.GameInfo.Money, err)
	}
	if code := call(t, http.MethodPost, "/gm/api/qq-activation", `{"qq":21999}`, token, &approval); code != http.StatusOK || approval.OK || approval.Reason != "not_pending" {
		t.Fatalf("duplicate bot approval accepted: HTTP %d %+v", code, approval)
	}
	profile, err = server.playerStore.Load(t.Context(), controlUIN)
	if err != nil || profile.GameInfo.Money != 23 {
		t.Fatalf("duplicate approval changed control reward: money=%d err=%v", profile.GameInfo.Money, err)
	}
	if code := call(t, http.MethodGet, "/gm/api/registrations", "", "", &list); code != http.StatusOK || len(list.Requests) != 0 {
		t.Fatalf("review queue not drained: HTTP %d requests=%d", code, len(list.Requests))
	}
}
