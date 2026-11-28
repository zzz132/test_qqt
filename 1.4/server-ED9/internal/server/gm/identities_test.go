package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMAccountDetailShowsTimedPurpleDiamondWithoutChangingStoredIdentity(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	catalog, err := equipment.NewCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return profile })
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		grantAge time.Duration
		wantLive bool
	}{
		{name: "expired", grantAge: 48 * time.Hour},
		{name: "active", wantLive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const duration = 24 * time.Hour
			granted := time.Now().Truncate(time.Second).Add(-tc.grantAge)
			if _, err := store.ClaimWelcomeGift(t.Context(), uin, persistence.WelcomeGiftCampaign{ID: tc.name, PurpleDiamondDuration: duration}, granted); err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/gm/api/accounts/1000001", nil))
			var detail accountDetail
			if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil || response.Code != http.StatusOK {
				t.Fatalf("detail response = %d %s, decode error = %v", response.Code, response.Body, err)
			}
			var expiry int64
			if tc.wantLive {
				expiry = granted.Add(duration).Unix()
			}
			if detail.Profile.Identity != 0 || detail.PurpleDiamondExpiresUnix != expiry {
				t.Fatalf("stored identity = %d, purple expiry = %d, want 0 and %d", detail.Profile.Identity, detail.PurpleDiamondExpiresUnix, expiry)
			}
		})
	}
}

func TestGMIdentityBatchEndpointAllTargetsAndCommittedReload(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, uin := range []uint32{1000001, 1000002, 1000003} {
		profile := game.DefaultPlayerProfile()
		if uin == 1000001 {
			profile.Identity = uint32(game.IdentityPurpleDiamond)
		}
		if uin == 1000003 {
			profile.Identity = game.IdentityWithStaffPerks(uint32(game.IdentityNetAdmin))
		}
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ClaimWelcomeGift(t.Context(), uin, persistence.WelcomeGiftCampaign{ID: "gm-identity", PurpleDiamondDuration: 30 * 24 * time.Hour}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	catalog, _ := equipment.NewCatalog(nil)
	var reloads []uint32
	var expectedIdentity uint32
	server, err := New(store, nil, catalog, t.TempDir(), func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, WithProfileReload(func(uin uint32) {
		for _, target := range []uint32{1000001, 1000002, 1000003} {
			profile, err := store.Load(t.Context(), target)
			if err != nil || profile.Identity != expectedIdentity {
				t.Errorf("reload sees partial batch: %+v, %v", profile, err)
			}
			identity, err := store.EffectiveIdentity(t.Context(), target, 0, time.Now())
			if err != nil || identity != expectedIdentity {
				t.Errorf("reload sees old timed purple diamond: %d, %v", identity, err)
			}
		}
		reloads = append(reloads, uin)
	}))
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	for _, test := range []struct {
		method, body string
		status       int
	}{
		{http.MethodGet, "", http.StatusMethodNotAllowed},
		{http.MethodPost, `{"uins":[1000001]}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[1000001],"identity":null}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[],"identity":0}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[1000001,1000001],"identity":0}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[0],"identity":0}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[1000001],"identity":-1}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[1000001],"identity":4294967296}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[1000001],"identity":1}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[1000001],"identity":262144}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[1000001],"identity":0,"role":"player"}`, http.StatusBadRequest},
		{http.MethodPost, `{"uins":[1000001,1000099],"identity":0}`, http.StatusNotFound},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(test.method, "/gm/api/accounts/identities", strings.NewReader(test.body)))
		if response.Code != test.status {
			t.Fatalf("invalid batch = %d: %s", response.Code, response.Body.String())
		}
		if len(reloads) != 0 {
			t.Fatalf("failed batch reloaded accounts: %v", reloads)
		}
	}
	for _, target := range game.ManagedIdentities() {
		if target.Value&uint32(game.IdentityAntiCheatCaptain) != 0 {
			reloads = nil
			body, _ := json.Marshal(persistence.IdentityBatch{UINs: []uint32{1000001, 1000002}, Identity: target.Value})
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/accounts/identities", strings.NewReader(string(body))))
			if response.Code != http.StatusBadRequest || len(reloads) != 0 {
				t.Fatal("multi-captain request mutated accounts")
			}
			continue
		}
		expectedIdentity = target.Value
		reloads = nil
		body, err := json.Marshal(persistence.IdentityBatch{UINs: []uint32{1000001, 1000002, 1000003}, Identity: target.Value})
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/gm/api/accounts/identities", strings.NewReader(string(body))))
		if response.Code != http.StatusOK {
			t.Fatalf("target %s = %d: %s", target.Label, response.Code, response.Body.String())
		}
		var result struct {
			OK       bool   `json:"ok"`
			Count    int    `json:"account_count"`
			Identity uint32 `json:"identity"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || !result.OK || result.Count != 3 || result.Identity != target.Value {
			t.Fatalf("batch response = %+v, %v", result, err)
		}
		if !reflect.DeepEqual(reloads, []uint32{1000001, 1000002, 1000003}) {
			t.Fatalf("reloads = %v", reloads)
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/gm/api/accounts?identity=663552&q=1000002", nil))
	var list persistence.AccountListResult
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || response.Code != http.StatusOK || list.TotalCount != 1 || list.Accounts[0].Identity != 663552 {
		t.Fatalf("identity filter = %+v, %v", list, err)
	}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/gm/api/accounts?identity=invalid", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid filter = %d", response.Code)
	}
}
