package gm

import (
	"bytes"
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

// penaltyTestServer builds a GM server over a fresh store with 1000001 recorded
// as online, so the roster marks exactly one of the punished accounts.
func penaltyTestServer(t *testing.T, reload func(uint32)) (*Server, *persistence.PlayerStore) {
	t.Helper()
	root := t.TempDir()
	store, err := persistence.OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	options := []Option{WithOnlineUsers(func() []OnlineUser {
		return []OnlineUser{{UIN: 1000001, PlayerID: 23}}
	})}
	if reload != nil {
		options = append(options, WithProfileReload(reload))
	}
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, nil, catalog, root, func(uint32) game.PlayerProfile {
		return game.DefaultPlayerProfile()
	}, options...)
	if err != nil {
		t.Fatal(err)
	}
	return server, store
}

func penaltyCall(t *testing.T, server *Server, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	var request *http.Request
	if body == "" {
		request = httptest.NewRequest(method, "http://127.0.0.1/gm/api/penalties", nil)
	} else {
		request = httptest.NewRequest(method, "http://127.0.0.1/gm/api/penalties", bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

// TestGMPenaltyRosterListsAndLifts covers the three verbs the panel uses. The
// roster must project exactly the fields the game server enforces (禁言 由聊天
// 闸门逐个数据包读取，拉黑 在登录握手时读取), and a lift must clear them.
func TestGMPenaltyRosterListsAndLifts(t *testing.T) {
	var reloaded []uint32
	server, store := penaltyTestServer(t, func(uin uint32) { reloaded = append(reloaded, uin) })

	now := time.Now()
	muted := game.DefaultPlayerProfile()
	muted.Nickname = "被禁言的糖糖"
	muted.MutedUntil = now.Add(2 * time.Hour).Unix()
	muted.MutedReason = "刷屏"
	if err := store.Save(context.Background(), 1000001, muted); err != nil {
		t.Fatal(err)
	}
	banned := game.DefaultPlayerProfile()
	banned.Nickname = "被拉黑的糖糖"
	banned.BannedUntil = now.AddDate(0, 0, 7).Unix()
	banned.BanReason = "挂机"
	if err := store.Save(context.Background(), 1000002, banned); err != nil {
		t.Fatal(err)
	}
	clean := game.DefaultPlayerProfile()
	clean.Nickname = "正常玩家"
	if err := store.Save(context.Background(), 1000003, clean); err != nil {
		t.Fatal(err)
	}

	response := penaltyCall(t, server, http.MethodGet, "")
	if response.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", response.Code, response.Body.String())
	}
	var roster struct {
		Entries []penaltyEntry `json:"entries"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &roster); err != nil {
		t.Fatal(err)
	}
	if len(roster.Entries) != 2 {
		t.Fatalf("roster = %+v, want the mute and the ban only", roster.Entries)
	}
	byKind := map[string]penaltyEntry{}
	for _, entry := range roster.Entries {
		byKind[entry.Kind] = entry
	}
	muteEntry, ok := byKind[string(penaltyKindMute)]
	if !ok {
		t.Fatalf("roster is missing the mute entry: %+v", roster.Entries)
	}
	if muteEntry.UIN != 1000001 || muteEntry.Nickname != "被禁言的糖糖" || muteEntry.Permanent ||
		muteEntry.Remaining != "2 小时" || muteEntry.Reason != "刷屏" || !muteEntry.Online {
		t.Fatalf("mute entry = %+v", muteEntry)
	}
	banEntry, ok := byKind[string(penaltyKindBan)]
	if !ok {
		t.Fatalf("roster is missing the ban entry: %+v", roster.Entries)
	}
	if banEntry.UIN != 1000002 || banEntry.Permanent || banEntry.Remaining != "7 天" || banEntry.Reason != "挂机" || banEntry.Online {
		t.Fatalf("ban entry = %+v", banEntry)
	}

	// 延长禁言并改写原因：存档必须立刻带上新时长，在线会话也要收到刷新通知。
	response = penaltyCall(t, server, http.MethodPut,
		`{"uin":1000001,"kind":"mute","permanent":false,"hours":5,"days":0,"reason":"二次刷屏"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("mute update status = %d: %s", response.Code, response.Body.String())
	}
	stored, err := store.Load(context.Background(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	wantUntil := time.Now().Add(5 * time.Hour).Unix()
	if stored.MutedUntil < wantUntil-60 || stored.MutedUntil > wantUntil+60 {
		t.Fatalf("muted until = %d, want about %d", stored.MutedUntil, wantUntil)
	}
	if stored.MutedReason != "二次刷屏" || !stored.MuteActive(time.Now()) {
		t.Fatalf("stored mute = %+v", stored)
	}
	if len(reloaded) != 1 || reloaded[0] != 1000001 {
		t.Fatalf("reload calls = %v, want [1000001]", reloaded)
	}

	// 面板可以下发永久拉黑，游戏内命令刻意拒绝这种处罚。
	response = penaltyCall(t, server, http.MethodPut,
		`{"uin":1000002,"kind":"ban","permanent":true,"hours":0,"days":0,"reason":"多次挂机"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("ban update status = %d: %s", response.Code, response.Body.String())
	}
	stored, err = store.Load(context.Background(), 1000002)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.BanPermanent() || stored.BannedUntil != game.BannedUntilForever || stored.BanReason != "多次挂机" {
		t.Fatalf("stored permanent ban = %+v", stored)
	}

	// 解除禁言：字段必须成对清空，否则聊天闸门会继续拦人。
	response = penaltyCall(t, server, http.MethodDelete, `{"uin":1000001,"kind":"mute"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("lift status = %d: %s", response.Code, response.Body.String())
	}
	stored, err = store.Load(context.Background(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	if stored.MutedUntil != 0 || stored.MutedReason != "" || stored.MuteActive(time.Now()) {
		t.Fatalf("lifted profile still muted: %+v", stored)
	}
	if len(reloaded) != 3 || reloaded[2] != 1000001 {
		t.Fatalf("reload calls = %v, want the mute, the ban and then the lift", reloaded)
	}
}

// TestGMPenaltyRejectsInvalidEdits keeps the panel from writing a punishment the
// game server would have to interpret defensively.
func TestGMPenaltyRejectsInvalidEdits(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "糖糖"
	if err := store.Save(context.Background(), 1000001, profile); err != nil {
		t.Fatal(err)
	}

	for name, body := range map[string]string{
		"unknown kind":       `{"uin":1000001,"kind":"warn","permanent":false,"hours":2,"days":0,"reason":""}`,
		"zero hour mute":     `{"uin":1000001,"kind":"mute","permanent":false,"hours":0,"days":0,"reason":""}`,
		"excessive ban days": `{"uin":1000001,"kind":"ban","permanent":false,"hours":0,"days":99999,"reason":""}`,
		"missing uin":        `{"uin":0,"kind":"mute","permanent":false,"hours":2,"days":0,"reason":""}`,
		"unknown field":      `{"uin":1000001,"kind":"mute","permanent":false,"hours":2,"days":0,"reason":"","forever":true}`,
	} {
		response := penaltyCall(t, server, http.MethodPut, body)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (%s)", name, response.Code, response.Body.String())
		}
	}

	response := penaltyCall(t, server, http.MethodDelete, `{"uin":1000001,"kind":"kick"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("lift with unknown kind status = %d, want 400", response.Code)
	}
	stored, err := store.Load(context.Background(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	if stored.MuteActive(time.Now()) || stored.BanActive(time.Now()) {
		t.Fatalf("a rejected edit must not punish the account: %+v", stored)
	}

	response = penaltyCall(t, server, http.MethodPost, `{"uin":1000001,"kind":"mute"}`)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", response.Code)
	}
}
