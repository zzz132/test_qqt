package persistence

import (
	"path/filepath"
	"testing"

	"qqtang/internal/accountauth"
	"qqtang/internal/game/chatfilter"
	"qqtang/internal/protocol/game"
)

func TestPublicNamesRejectConfiguredTermsBeforeCreation(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	filter, err := chatfilter.New(chatfilter.Dictionary{Advertising: []string{"卖号"}})
	if err != nil {
		t.Fatal(err)
	}
	store.SetChatFilter(filter)
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "卖号玩家"
	if err := store.CreateAccount(t.Context(), 1000001, profile, accountauth.DefaultPassword); err == nil {
		t.Fatal("advertising nickname was accepted")
	}
	profile.Nickname = "糖果玩家"
	if err := store.CreateAccount(t.Context(), 1000001, profile, accountauth.DefaultPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateKin(t.Context(), 1000001, "卖号家族", "", 0, 1); err == nil {
		t.Fatal("advertising kin name was accepted")
	}
}
