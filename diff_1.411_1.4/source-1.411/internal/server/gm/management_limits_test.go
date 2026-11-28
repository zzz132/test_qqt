package gm

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func managementCall(t *testing.T, server *Server, method, path, body string, value any) int {
	t.Helper()
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(method, "/gm/api/"+path, strings.NewReader(body)))
	if value != nil && response.Code == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), value); err != nil {
			t.Fatalf("%s: %v: %s", path, err, response.Body.String())
		}
	}
	return response.Code
}

func TestGMManagementHidesPermanentBansBeforePagination(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	for i, until := range []int64{0, game.BannedUntilForever, time.Now().Add(time.Hour).Unix(), 1, game.BannedUntilForever + 1024, 0} {
		p := game.DefaultPlayerProfile()
		p.Nickname = fmt.Sprintf("玩家%d", i+1)
		p.BannedUntil = until
		p.Identity = uint32(game.IdentityPurpleDiamond)
		p.GameInfo.ExtPoint = int64(1000 + i)
		if i == 5 {
			p.MutedUntil = game.MutedUntilForever
		}
		if err := store.Save(t.Context(), uint32(1000001+i), p); err != nil {
			t.Fatal(err)
		}
	}
	server.onlineUsers = func() []OnlineUser {
		return []OnlineUser{{UIN: 1000001, RemoteAddress: "203.0.113.7:1234"}, {UIN: 1000002}, {UIN: 1000003}, {UIN: 1000005}, {UIN: 1000006}}
	}
	var accounts struct {
		Accounts []struct {
			UIN           uint32 `json:"uin"`
			RemoteAddress string `json:"remote_address"`
		} `json:"accounts"`
		Total int `json:"total_count"`
		Pages int `json:"total_pages"`
	}
	for page, want := range [][]uint32{{1000001, 1000003}, {1000004, 1000006}} {
		path := fmt.Sprintf("accounts?identity=8192&page=%d&page_size=2", page+1)
		if managementCall(t, server, "GET", path, "", &accounts) != http.StatusOK || accounts.Total != 4 || accounts.Pages != 2 || len(accounts.Accounts) != 2 {
			t.Fatalf("page %d: %+v", page+1, accounts)
		}
		for i, uin := range want {
			if accounts.Accounts[i].UIN != uin {
				t.Fatalf("page %d: %+v", page+1, accounts)
			}
		}
		if page == 0 && accounts.Accounts[0].RemoteAddress != "203.0.113.7:1234" {
			t.Fatal("management action lost current online endpoint")
		}
	}
	if managementCall(t, server, "GET", "accounts?q=1000002", "", &accounts) != http.StatusOK || accounts.Total != 0 || len(accounts.Accounts) != 0 {
		t.Fatalf("search leaked permanent ban: %+v", accounts)
	}
	var online struct {
		Count int          `json:"count"`
		Users []OnlineUser `json:"users"`
	}
	if managementCall(t, server, "GET", "online-users?page_size=2&page=2", "", &online) != http.StatusOK || online.Count != 3 || len(online.Users) != 1 || online.Users[0].UIN != 1000006 {
		t.Fatalf("online visibility/paging: %+v", online)
	}
	var penalties struct{ Entries []penaltyEntry }
	if managementCall(t, server, "GET", "penalties?exclude_permanent=1", "", &penalties) != http.StatusOK {
		t.Fatal("penalty projection failed")
	}
	for _, entry := range penalties.Entries {
		if entry.UIN == 1000002 || entry.UIN == 1000005 {
			t.Fatalf("hidden penalty account: %+v", entry)
		}
	}
	var rankings persistence.PlayerRankings
	if managementCall(t, server, "GET", "rankings", "", &rankings) != http.StatusOK {
		t.Fatal("rankings failed")
	}
	for _, entry := range rankings.Adventure {
		if entry.UIN == 1000002 || entry.UIN == 1000005 {
			t.Fatalf("ranking leaked hidden account: %+v", entry)
		}
	}
	all, err := store.ListAccountsPaginated(t.Context(), persistence.AccountListFilter{PageSize: 100})
	if err != nil || all.TotalCount != 6 {
		t.Fatalf("visibility must not delete or hide from non-GM callers: %+v %v", all, err)
	}
	if managementCall(t, server, "DELETE", "penalties", `{"uin":1000002,"kind":"ban"}`, nil) != http.StatusOK {
		t.Fatal("explicit unban must still work")
	}
	if managementCall(t, server, "GET", "accounts?q=1000002", "", &accounts) != http.StatusOK || accounts.Total != 1 {
		t.Fatal("unbanned player did not reappear")
	}
}

func TestGMManagementOfflineIPUsesRegistrationRecord(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	verifier, err := accountauth.NewVerifier("fixture-only")
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "离线注册玩家"
	if err := store.SubmitRegistration(t.Context(), 1000007, "198.51.100.8", profile, verifier, 10, false); err != nil {
		t.Fatal(err)
	}
	var result struct{ Accounts []persistence.AccountSummary }
	if managementCall(t, server, "GET", "accounts?q=1000007", "", &result) != http.StatusOK || len(result.Accounts) != 1 || result.Accounts[0].RegistrationIP != "198.51.100.8" {
		t.Fatalf("registered IP projection: %+v", result)
	}
}

func TestGMPetCatalogPagesIncludeEntriesAfterFirstHundred(t *testing.T) {
	server := &Server{petCatalog: petcatalog.Catalog{}}
	for i := range 125 {
		server.petCatalog.Definitions = append(server.petCatalog.Definitions, petcatalog.Definition{PetTypeID: uint32(26000 + i), Name: fmt.Sprintf("宠物%03d", i), Assignable: true})
	}
	var result struct {
		Pets   []petCatalogView `json:"pets"`
		Total  int              `json:"total"`
		Offset int              `json:"offset"`
	}
	for _, offset := range []int{0, 20, 100, 120, 125} {
		if managementCall(t, server, "GET", fmt.Sprintf("pets?offset=%d&limit=20", offset), "", &result) != http.StatusOK || result.Total != 125 || result.Offset != offset || len(result.Pets) != min(20, 125-offset) {
			t.Fatalf("offset %d: %+v", offset, result)
		}
		if len(result.Pets) > 0 && result.Pets[0].PetTypeID != uint32(26000+offset) {
			t.Fatal("pet offset ignored")
		}
	}
	if managementCall(t, server, "GET", "pets?q=宠物124&offset=0&limit=20", "", &result) != http.StatusOK || result.Total != 1 || result.Pets[0].PetTypeID != 26124 {
		t.Fatal("search did not cover later catalog pages")
	}
}

func TestGMItemQuantity99999SurvivesPersistenceAndWire(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	server.itemByID = map[uint32]itemcatalog.Entry{22: {ID: 22}}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = nil
	if err := store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	if status := managementCall(t, server, "PUT", "accounts/1000001/inventory/22", `{"quantity":99999}`, nil); status != http.StatusOK {
		t.Fatalf("99999 status: %d", status)
	}
	if status := managementCall(t, server, "PUT", "accounts/1000001/inventory/22", `{"quantity":100000}`, nil); status != http.StatusBadRequest {
		t.Fatalf("over-limit status: %d", status)
	}
	loaded, err := store.Load(t.Context(), 1000001)
	if err != nil || len(loaded.Inventory) != 1 || loaded.Inventory[0].NumOfItem != 99999 {
		t.Fatalf("durable quantity: %+v %v", loaded.Inventory, err)
	}
	decoded, err := game.ParseItemInfoNetwork(loaded.Inventory[0].AppendClientNetworkBinary(nil))
	if err != nil || decoded.NumOfItem != 99999 {
		t.Fatalf("client wire quantity truncated: %+v %v", decoded, err)
	}
	server.settings = NewSettingsStore("")
	if managementCall(t, server, "PUT", "registration-reward", `{"enabled":true,"items":[{"item_id":22,"quantity":99999}]}`, nil) != http.StatusOK {
		t.Fatal("registration gift rejected 99999")
	}
	if managementCall(t, server, "PUT", "registration-reward", `{"enabled":true,"items":[{"item_id":22,"quantity":100000}]}`, nil) != http.StatusBadRequest {
		t.Fatal("registration gift accepted over-limit quantity")
	}
	verifier, err := accountauth.NewVerifier("fixture-only")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SubmitRegistrationWithReward(t.Context(), 1000008, "192.0.2.8", profile, verifier, 10, false, server.settings.Snapshot().RegistrationReward); err != nil {
		t.Fatal(err)
	}
	registered, err := store.Load(t.Context(), 1000008)
	if err != nil || len(registered.Inventory) != 1 || registered.Inventory[0].NumOfItem != 99999 {
		t.Fatalf("registered gift: %+v %v", registered.Inventory, err)
	}
	if managementCall(t, server, "POST", "rewards", `{"uins":[1000001],"items":[{"item_id":22,"quantity":100000}]}`, nil) != http.StatusBadRequest {
		t.Fatal("reward accepted over-limit quantity")
	}
	if managementCall(t, server, "POST", "rewards", `{"uins":[1000001],"items":[{"item_id":22,"quantity":99999}]}`, nil) != http.StatusOK {
		t.Fatal("reward rejected 99999")
	}
	loaded, err = store.Load(t.Context(), 1000001)
	if err != nil || len(loaded.Inventory) != 1 || loaded.Inventory[0].NumOfItem != 199998 {
		t.Fatalf("durable reward did not add exactly 99999: %+v %v", loaded.Inventory, err)
	}
}
