package gm

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"testing"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func onlineTestServer(t testing.TB, users *[]OnlineUser) (*Server, *persistence.PlayerStore, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, nil, catalog, root, func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() },
		WithOnlineUsers(func() []OnlineUser { return *users }))
	if err != nil {
		t.Fatal(err)
	}
	return server, store, path
}

func TestOnlineUsersPagination(t *testing.T) {
	users := make([]OnlineUser, 105)
	for i := range users {
		users[i] = OnlineUser{UIN: uint32(1000105 - i)}
	}
	users = append(users, users[0])
	server, store, _ := onlineTestServer(t, &users)
	profile := game.DefaultPlayerProfile()
	profile.Nickname, profile.PlayerID = "分页玩家", 23
	if err := store.Save(context.Background(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		query                     string
		page, size, pages, length int
		first                     uint32
	}{
		{"", 1, 50, 3, 50, 1000001},
		{"?page=2", 2, 50, 3, 50, 1000051},
		{"?page=999999999", 3, 50, 3, 5, 1000101},
		{"?page=-1&page_size=bad", 1, 50, 3, 50, 1000001},
		{"?page=bad&page_size=0", 1, 50, 3, 50, 1000001},
		{"?page_size=999999", 1, 100, 2, 100, 1000001},
		{"?page=2&page_size=1", 2, 1, 105, 1, 1000002},
	} {
		t.Run(test.query, func(t *testing.T) {
			response := httptest.NewRecorder()
			server.handleOnlineUsers(response, httptest.NewRequest(http.MethodGet, "/gm/api/online-users"+test.query, nil))
			var data struct {
				Count      int          `json:"count"`
				Page       int          `json:"page"`
				PageSize   int          `json:"page_size"`
				TotalPages int          `json:"total_pages"`
				Users      []OnlineUser `json:"users"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
			if response.Code != 200 || data.Count != 105 || data.Page != test.page || data.PageSize != test.size || data.TotalPages != test.pages || len(data.Users) != test.length || data.Users[0].UIN != test.first {
				t.Fatalf("response: %s", response.Body.String())
			}
			for i := 1; i < len(data.Users); i++ {
				if data.Users[i-1].UIN >= data.Users[i].UIN {
					t.Fatal("unordered users")
				}
			}
			if test.first == 1000001 && (data.Users[0].Nickname != profile.Nickname || data.Users[0].PlayerID != 23) {
				t.Fatal("missing persisted label")
			}
		})
	}
	users = []OnlineUser{{UIN: 1000001, PlayerID: 77}}
	response := httptest.NewRecorder()
	server.handleOnlineUsers(response, httptest.NewRequest("GET", "/gm/api/online-users", nil))
	var data struct {
		Users []OnlineUser `json:"users"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data.Users[0].PlayerID != 77 {
		t.Fatal("runtime player ID overwritten")
	}
	users = nil
	response = httptest.NewRecorder()
	server.handleOnlineUsers(response, httptest.NewRequest("GET", "/gm/api/online-users?page=2", nil))
	var empty struct {
		Count      int          `json:"count"`
		Page       int          `json:"page"`
		TotalPages int          `json:"total_pages"`
		Users      []OnlineUser `json:"users"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Count != 0 || empty.Page != 1 || empty.TotalPages != 0 || empty.Users == nil || len(empty.Users) != 0 {
		t.Fatalf("empty: %s", response.Body.String())
	}
	users = []OnlineUser{{UIN: 1000001}}
	store.Close()
	response = httptest.NewRecorder()
	server.handleOnlineUsers(response, httptest.NewRequest("GET", "/gm/api/online-users", nil))
	if response.Code != 500 {
		t.Fatalf("database error status: %d", response.Code)
	}
}

func TestAccountsPresenceIndependentOfOnlinePage(t *testing.T) {
	users := make([]OnlineUser, 51)
	for i := range users {
		users[i].UIN = uint32(1000001 + i)
	}
	server, store, _ := onlineTestServer(t, &users)
	for _, uin := range []uint32{1000051, 1000052} {
		if err := store.Save(context.Background(), uin, game.DefaultPlayerProfile()); err != nil {
			t.Fatal(err)
		}
	}
	response := httptest.NewRecorder()
	server.listAccounts(response, httptest.NewRequest("GET", "/gm/api/accounts", nil))
	var data struct {
		Accounts []struct {
			UIN    uint32 `json:"uin"`
			Online bool   `json:"online"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || len(data.Accounts) != 2 || !data.Accounts[0].Online || data.Accounts[1].Online {
		t.Fatalf("presence: %s", response.Body.String())
	}
}

func TestOnlineUsersOnlyReadsCurrentPageLabels(t *testing.T) {
	users := make([]OnlineUser, 51)
	for i := range users {
		users[i].UIN = uint32(1000001 + i)
	}
	server, _, path := onlineTestServer(t, &users)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Malformed JSON outside the first page must not affect its label query.
	if _, err := db.Exec(`INSERT INTO local_players(uin,profile_json,created_utc,updated_utc) VALUES(?,?,?,?)`, 1000051, "invalid JSON", "2026-10-02T00:00:00Z", "2026-10-02T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	for page, status := range map[int]int{1: http.StatusOK, 2: http.StatusInternalServerError} {
		response := httptest.NewRecorder()
		server.handleOnlineUsers(response, httptest.NewRequest("GET", fmt.Sprintf("/gm/api/online-users?page=%d", page), nil))
		if response.Code != status {
			t.Fatalf("page %d: %d, %s", page, response.Code, response.Body.String())
		}
	}
}

func BenchmarkOnlineUsers(b *testing.B) {
	for _, count := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			users := make([]OnlineUser, count)
			for i := range users {
				users[i].UIN = uint32(1000001 + i)
			}
			server, store, path := onlineTestServer(b, &users)
			db, err := sql.Open("sqlite", path)
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			encoded, err := json.Marshal(game.DefaultPlayerProfile())
			if err != nil {
				b.Fatal(err)
			}
			tx, err := db.Begin()
			if err != nil {
				b.Fatal(err)
			}
			defer tx.Rollback()
			for _, user := range users {
				if _, err := tx.Exec(`INSERT INTO local_players(uin,profile_json,created_utc,updated_utc) VALUES(?,?,?,?)`, user.UIN, string(encoded), "2026-10-02T00:00:00Z", "2026-10-02T00:00:00Z"); err != nil {
					b.Fatal(err)
				}
			}
			if err := tx.Commit(); err != nil {
				b.Fatal(err)
			}
			for _, legacy := range []bool{true, false} {
				b.Run(fmt.Sprintf("legacy=%t", legacy), func(b *testing.B) {
					b.ReportAllocs()
					for i := 0; i < b.N; i++ {
						response := httptest.NewRecorder()
						request := httptest.NewRequest("GET", "/gm/api/online-users", nil)
						if legacy {
							full := append([]OnlineUser(nil), users...)
							for index := range full {
								profile, err := store.Load(request.Context(), full[index].UIN)
								if err != nil {
									b.Fatal(err)
								}
								full[index].Nickname, full[index].PlayerID = profile.Nickname, profile.PlayerID
							}
							sort.Slice(full, func(i, j int) bool { return full[i].UIN < full[j].UIN })
							writeJSON(response, 200, map[string]any{"count": len(full), "users": full})
						} else {
							server.handleOnlineUsers(response, request)
						}
						if response.Code != 200 {
							b.Fatal(response.Body.String())
						}
						b.ReportMetric(float64(response.Body.Len()), "response-bytes")
					}
				})
			}
		})
	}
}

func TestOnlineUsersSearch(t *testing.T) {
	users := []OnlineUser{
		{UIN: 2000001, Nickname: "玩家甲"},
		{UIN: 2000042, Nickname: "测试乙", RoomID: 5},
		{UIN: 3000001, Nickname: "玩家丙", RoomID: 15},
		{UIN: 4000001, Nickname: "Alpha"},
	}
	server, _, _ := onlineTestServer(t, &users)
	for _, test := range []struct {
		query   string
		count   int
		pages   int
		length  int
		first   uint32
		missing bool
	}{
		{"?q=2000", 2, 1, 2, 2000001, false},
		{"?q=玩家", 2, 1, 2, 2000001, false},
		{"?q=测试乙", 1, 1, 1, 2000042, false},
		{"?q=15", 1, 1, 1, 3000001, false},
		{"?q=ALPHA", 1, 1, 1, 4000001, false},
		{"?q=99999", 0, 0, 0, 0, true},
		{"?q=2000&page=2&page_size=1", 2, 2, 1, 2000042, false},
	} {
		t.Run(test.query, func(t *testing.T) {
			response := httptest.NewRecorder()
			server.handleOnlineUsers(response, httptest.NewRequest(http.MethodGet, "/gm/api/online-users"+test.query, nil))
			var data struct {
				Count      int          `json:"count"`
				TotalPages int          `json:"total_pages"`
				Users      []OnlineUser `json:"users"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
			if response.Code != 200 || data.Count != test.count || data.TotalPages != test.pages || len(data.Users) != test.length {
				t.Fatalf("response: %s", response.Body.String())
			}
			if test.missing {
				return
			}
			if data.Users[0].UIN != test.first {
				t.Fatalf("first UIN = %d, want %d", data.Users[0].UIN, test.first)
			}
		})
	}
}
