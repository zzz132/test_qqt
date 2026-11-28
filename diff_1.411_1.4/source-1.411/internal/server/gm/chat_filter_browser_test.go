package gm

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/chatfilter"
	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Opt-in browser fixture uses only a temporary DB and a loopback HTTP server.
func TestChatFilterBrowserFixture(t *testing.T) {
	file := os.Getenv("QQT_CHAT_FILTER_BROWSER_FIXTURE")
	if file == "" {
		t.Skip("opt-in browser fixture")
	}
	root := t.TempDir()
	legacy := filepath.Join(root, "chat-filter.json")
	custom := []string{}
	for i := range 30 {
		custom = append(custom, fmt.Sprintf("历史测试词%02d", i))
	}
	data, _ := json.Marshal(chatfilter.Dictionary{Custom: custom})
	if err := os.WriteFile(legacy, data, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	filter := chatfilter.Default()
	if err = store.InitializeChatFilter(t.Context(), filter, legacy, true); err != nil {
		t.Fatal(err)
	}
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, nil, catalog, "", func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() }, WithChatFilter(filter))
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	data, _ = json.Marshal(map[string]string{"url": httpServer.URL})
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(180 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(file + ".stop"); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("browser fixture timed out")
}
