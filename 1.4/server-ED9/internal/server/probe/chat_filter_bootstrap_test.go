package probe

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChatFilterBootstrapImportsOnceAndIgnoresOverwrittenLegacy(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "server.json")
	legacy := filepath.Join(root, "chat-filter.json")
	if err := os.WriteFile(path, []byte(`{"database_path":"players.sqlite","chat_filter_path":"chat-filter.json","listeners":[{"name":"game","network":"tcp","address":"127.0.0.1:18000","response":{}}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte(`{"custom":["启动迁移词"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := loadServerPlayerRuntime(config, serverStaticResources{})
	if err != nil {
		t.Fatal(err)
	}
	if config.ChatFilter.Mask("启动迁移词") != "*****" {
		t.Fatal("bootstrap replaced rather than updated shared filter")
	}
	if _, err = runtime.store.ChangeChatFilter(t.Context(), false, []string{"后续新增词"}, nil, "bootstrap-test"); err != nil {
		t.Fatal(err)
	}
	if err = runtime.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(legacy, []byte("invalid legacy json"), 0600); err != nil {
		t.Fatal(err)
	}
	config, err = LoadConfig(path)
	if err != nil {
		t.Fatal("config read stale legacy JSON before checking DB", err)
	}
	runtime, err = loadServerPlayerRuntime(config, serverStaticResources{})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.store.Close()
	if config.ChatFilter.Mask("后续新增词") != "*****" {
		t.Fatal("database words lost after package update")
	}
}

func TestChatFilterBootstrapRejectsBadFirstImport(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "server.json")
	if err := os.WriteFile(path, []byte(`{"database_path":"players.sqlite","chat_filter_path":"missing.json","listeners":[{"name":"game","network":"tcp","address":"127.0.0.1:18000","response":{}}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime, err := loadServerPlayerRuntime(config, serverStaticResources{}); err == nil {
		runtime.store.Close()
		t.Fatal("missing explicit first import silently replaced by defaults")
	}
}
