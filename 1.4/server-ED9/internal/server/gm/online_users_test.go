package gm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMOnlineUsersEndpoint(t *testing.T) {
	root := t.TempDir()
	store, err := persistence.OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	profile := game.DefaultPlayerProfile()
	profile.Nickname = "在线糖糖"
	profile.PlayerID = 23
	if err := store.Save(context.Background(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	catalog, _ := equipment.NewCatalog(nil)
	connectedAt := time.Date(2026, 9, 13, 1, 2, 3, 0, time.UTC)
	server, err := New(store, nil, catalog, root, func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() },
		WithOnlineUsers(func() []OnlineUser {
			return []OnlineUser{{UIN: 1000001, PlayerID: 23, RoomID: 7, RemoteAddress: "203.0.113.9:4567", ConnectedAt: connectedAt}}
		}))
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/gm/api/online-users", nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		Count int          `json:"count"`
		Users []OnlineUser `json:"users"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Count != 1 || len(payload.Users) != 1 {
		t.Fatalf("online payload = %+v", payload)
	}
	user := payload.Users[0]
	if user.UIN != 1000001 || user.Nickname != "在线糖糖" || user.PlayerID != 23 || user.RoomID != 7 ||
		user.RemoteAddress != "203.0.113.9:4567" || !user.ConnectedAt.Equal(connectedAt) {
		t.Fatalf("online user = %+v", user)
	}
}
