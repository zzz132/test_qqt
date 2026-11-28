package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func ipBanCall(server *Server, method, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "http://127.0.0.1/gm/api/ip-bans", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func TestGMIPBanAPIAndSecurity(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	var changed []persistence.IPBan
	server.ipBanChanged = func(ban persistence.IPBan) int { changed = append(changed, ban); return 2 }
	response := ipBanCall(server, http.MethodPut, `{"ip":"::ffff:203.0.113.7","permanent":true,"reason":"测试"}`)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"kicked":2`) {
		t.Fatalf("PUT=%d %s", response.Code, response.Body.String())
	}
	entries, err := store.ActiveIPBans(t.Context(), time.Now())
	if err != nil || len(entries) != 1 || entries[0].IP != "203.0.113.7" || !entries[0].Permanent {
		t.Fatalf("entries=%+v %v", entries, err)
	}
	response = ipBanCall(server, http.MethodPut, `{"ip":"203.0.113.7:54321","permanent":false,"days":1,"reason":"临时"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("temporary=%d %s", response.Code, response.Body.String())
	}
	response = ipBanCall(server, http.MethodGet, "")
	var list struct {
		Entries []persistence.IPBan `json:"entries"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &list); err != nil || len(list.Entries) != 1 || list.Entries[0].Permanent {
		t.Fatalf("list=%+v %v", list, err)
	}
	response = ipBanCall(server, http.MethodDelete, `{"ip":"::ffff:203.0.113.7"}`)
	if response.Code != http.StatusOK || len(changed) != 3 || changed[2].Active(time.Now()) {
		t.Fatalf("DELETE=%d changes=%+v", response.Code, changed)
	}
	for _, body := range []string{`{"ip":"evil.test","permanent":true}`, `{"ip":"203.0.113.0/24","permanent":true}`, `{"ip":"203.0.113.7","days":0}`, `{"ip":"203.0.113.7","days":3651}`, `{"ip":"203.0.113.7","permanent":true,"unknown":1}`} {
		if response = ipBanCall(server, http.MethodPut, body); response.Code != http.StatusBadRequest {
			t.Fatalf("invalid=%d %s", response.Code, response.Body.String())
		}
	}
	if len(changed) != 3 {
		t.Fatal("invalid input reached runtime enforcement")
	}
	credentials, err := NewCredentials("test-admin", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	server.credentials = credentials
	request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1/gm/api/ip-bans", strings.NewReader(`{"ip":"203.0.113.7","permanent":true}`))
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauth=%d", response.Code)
	}
	request.SetBasicAuth("test-admin", "test-password")
	request.Header.Set("Origin", "http://evil.test")
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross origin=%d", response.Code)
	}
}

func TestGMIPBanConcurrentLiftKeepsCacheInCommitOrder(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	var cached persistence.IPBan
	server.ipBanChanged = func(ban persistence.IPBan) int {
		if ban.Permanent {
			close(entered)
			<-release
		}
		cached = ban
		return 0
	}
	putDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { putDone <- ipBanCall(server, http.MethodPut, `{"ip":"203.0.113.7","permanent":true}`) }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("PUT hook not entered")
	}
	deleteDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { deleteDone <- ipBanCall(server, http.MethodDelete, `{"ip":"203.0.113.7"}`) }()
	select {
	case <-deleteDone:
		t.Fatal("DELETE passed a pending PUT cache update")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	for _, channel := range []chan *httptest.ResponseRecorder{putDone, deleteDone} {
		select {
		case response := <-channel:
			if response.Code != http.StatusOK {
				t.Fatalf("mutation=%d %s", response.Code, response.Body.String())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("mutation stuck")
		}
	}
	entries, err := store.ActiveIPBans(t.Context(), time.Now())
	if err != nil || len(entries) != 0 || cached.Active(time.Now()) {
		t.Fatalf("DB/cache differ: entries=%+v cached=%+v err=%v", entries, cached, err)
	}
}

func TestGMAccountBanCallsRuntimeOnlyAfterCommit(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	if err := store.Save(t.Context(), 1000001, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	var calls int
	server.accountBanChanged = func(uin uint32) int {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || !profile.BanActive(time.Now()) {
			t.Errorf("enforced before commit: %+v %v", profile, err)
		}
		calls++
		return 3
	}
	response := penaltyCall(t, server, http.MethodPut, `{"uin":1000001,"kind":"ban","permanent":true}`)
	if response.Code != http.StatusOK || calls != 1 || !strings.Contains(response.Body.String(), `"kicked":3`) {
		t.Fatalf("ban=%d %s calls=%d", response.Code, response.Body.String(), calls)
	}
	response = penaltyCall(t, server, http.MethodPut, `{"uin":1000001,"kind":"ban","days":0}`)
	if response.Code != http.StatusBadRequest || calls != 1 {
		t.Fatal("invalid mutation reached runtime")
	}
	response = penaltyCall(t, server, http.MethodDelete, `{"uin":1000001,"kind":"ban"}`)
	profile, err := store.Load(t.Context(), 1000001)
	if response.Code != http.StatusOK || err != nil || profile.BanActive(time.Now()) {
		t.Fatalf("unban=%d %+v %v", response.Code, profile, err)
	}
}
