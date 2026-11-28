package persistence

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"qqtang/internal/game/chatfilter"
	"qqtang/internal/protocol/game"
)

func TestChatFilterMigrationRestartAndEmptyDBAuthority(t *testing.T) {
	root := t.TempDir()
	path, legacy := filepath.Join(root, "players.sqlite"), filepath.Join(root, "chat-filter.json")
	data := []byte(`{"insults":["旧分类新增"],"custom":[" 迁移词 ","ÄBC","äbc","微信"]}`)
	if err := os.WriteFile(legacy, data, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	if err = store.Save(t.Context(), 123, profile); err != nil {
		t.Fatal(err)
	}
	filter := chatfilter.Default()
	if err = store.InitializeChatFilter(t.Context(), filter, legacy, true); err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.ChatFilterSnapshot(t.Context())
	if err != nil || len(snapshot.Custom) != 3 || snapshot.Revision != 1 || snapshot.Storage != "sqlite" {
		t.Fatal(snapshot, err)
	}
	if snapshot.Entries[0].CreatedBy != "migration:legacy-json" || filter.Mask("迁移词äBc") != "******" {
		t.Fatal("migration or shared filter lost", snapshot)
	}
	if got, _ := os.ReadFile(legacy); string(got) != string(data) {
		t.Fatal("migration rewrote legacy source")
	}
	change, err := store.ChangeChatFilter(t.Context(), false, []string{"数据库新增", "迁移词", "äbc", "微信", "数据库新增"}, nil, "GM-test")
	if err != nil || change.Added != 1 || change.Skipped != 4 {
		t.Fatal(change, err)
	}
	if err = store.validatePublicName("数据库新增玩家"); err == nil {
		t.Fatal("name checks missed live words")
	}
	if _, err = store.Load(t.Context(), 123); err != nil {
		t.Fatal("migration changed player data", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	// An overwritten, corrupt file must not prevent a migrated database boot.
	if err = os.WriteFile(legacy, []byte("{ broken package file"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	filter = chatfilter.Default()
	if err = store.InitializeChatFilter(t.Context(), filter, legacy, true); err != nil {
		t.Fatal(err)
	}
	snapshot, err = store.ChatFilterSnapshot(t.Context())
	if err != nil || len(snapshot.Custom) != 4 || filter.Mask("数据库新增") != "*****" {
		t.Fatal(snapshot, err)
	}
	change, err = store.ChangeChatFilter(t.Context(), true, snapshot.Custom, &snapshot.Revision, "GM-test")
	if err != nil || change.Removed != 4 {
		t.Fatal(change, err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(legacy, data, 0600); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	filter = chatfilter.Default()
	if err = store.InitializeChatFilter(t.Context(), filter, legacy, true); err != nil {
		t.Fatal(err)
	}
	snapshot, err = store.ChatFilterSnapshot(t.Context())
	if err != nil || len(snapshot.Custom) != 0 || snapshot.Revision != change.Revision {
		t.Fatal("deleted words resurrected", snapshot, err)
	}
	if filter.Mask("迁移词") != "迁移词" || filter.Mask("微信") != "**" {
		t.Fatal("empty custom DB lost authority or builtins")
	}
}

func TestChatFilterFailedMigrationIsAtomicAndRetryable(t *testing.T) {
	root := t.TempDir()
	store, err := OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	legacy := filepath.Join(root, "chat-filter.json")
	filter := chatfilter.Default()
	if err = store.InitializeChatFilter(t.Context(), filter, legacy, true); err == nil {
		t.Fatal("missing explicit file accepted")
	}
	if err = os.WriteFile(legacy, []byte("{ invalid JSON"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = store.InitializeChatFilter(t.Context(), filter, legacy, true); err == nil {
		t.Fatal("corrupt first import silently replaced by defaults")
	}
	if err = os.WriteFile(legacy, []byte(`{"custom":["测试迁移词"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec(`CREATE TRIGGER reject_filter_migration BEFORE INSERT ON chat_filter_state BEGIN SELECT RAISE(ABORT,'injected migration failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = store.InitializeChatFilter(t.Context(), filter, legacy, true); err == nil {
		t.Fatal("failed migration reported success")
	}
	for _, table := range []string{"chat_filter_terms", "chat_filter_state"} {
		var count int
		if err = store.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil || count != 0 {
			t.Fatal("partial import", table, count, err)
		}
	}
	if filter.Mask("测试迁移词") != "测试迁移词" {
		t.Fatal("failed migration changed memory")
	}
	if _, err = store.db.Exec(`DROP TRIGGER reject_filter_migration`); err != nil {
		t.Fatal(err)
	}
	if err = store.InitializeChatFilter(t.Context(), filter, legacy, true); err != nil {
		t.Fatal(err)
	}
	if filter.Mask("测试迁移词") != "*****" {
		t.Fatal("migration retry failed")
	}
}

func TestChatFilterConcurrentAddRevisionAndFailureIsolation(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	filter := chatfilter.Default()
	if err = store.InitializeChatFilter(t.Context(), filter, "", false); err != nil {
		t.Fatal(err)
	}
	initial, _ := store.ChatFilterSnapshot(t.Context())
	var wg sync.WaitGroup
	errorsSeen := make(chan error, 24)
	for i := range 24 {
		wg.Go(func() {
			_, e := store.ChangeChatFilter(t.Context(), false, []string{fmt.Sprintf("并发词%02d", i)}, nil, "concurrent")
			errorsSeen <- e
		})
	}
	wg.Wait()
	close(errorsSeen)
	for e := range errorsSeen {
		if e != nil {
			t.Fatal(e)
		}
	}
	snapshot, err := store.ChatFilterSnapshot(t.Context())
	if err != nil || len(snapshot.Custom) != 24 {
		t.Fatal("lost concurrent words", snapshot, err)
	}
	noop, err := store.ChangeChatFilter(t.Context(), false, snapshot.Custom, nil, "retry")
	if err != nil || noop.Added != 0 || noop.Skipped != 24 || noop.Revision != snapshot.Revision {
		t.Fatal("repeated add was not idempotent", noop, err)
	}
	for _, word := range snapshot.Custom {
		if filter.Mask(word) == word {
			t.Fatal("commit publication order lost", word)
		}
	}
	if _, err = store.ChangeChatFilter(t.Context(), true, []string{snapshot.Custom[0]}, &initial.Revision, "stale"); !errors.Is(err, ErrChatFilterRevision) {
		t.Fatal("stale deletion", err)
	}
	if _, err = store.ChangeChatFilter(t.Context(), true, []string{snapshot.Custom[0]}, nil, "unversioned"); !errors.Is(err, ErrChatFilterRevision) {
		t.Fatal("unversioned deletion", err)
	}
	if _, err = store.ChangeChatFilter(t.Context(), false, []string{"合法新增", "\n"}, nil, "invalid"); !errors.Is(err, chatfilter.ErrInvalidDictionary) {
		t.Fatal(err)
	}
	if filter.Mask("合法新增") != "合法新增" {
		t.Fatal("invalid batch partially published")
	}
	if _, err = store.db.Exec(`CREATE TRIGGER reject_filter_revision BEFORE UPDATE ON chat_filter_state BEGIN SELECT RAISE(ABORT,'injected commit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ChangeChatFilter(t.Context(), false, []string{"不能保存"}, nil, "failed"); err == nil {
		t.Fatal("failed DB write reported success")
	}
	if filter.Mask("不能保存") != "不能保存" {
		t.Fatal("DB failure changed live filter")
	}
	after, err := store.ChatFilterSnapshot(t.Context())
	if err != nil || !reflect.DeepEqual(snapshot, after) {
		t.Fatal("transaction leaked terms or version", err)
	}
	if _, err = store.db.Exec(`DROP TRIGGER reject_filter_revision`); err != nil {
		t.Fatal(err)
	}
	change, err := store.ChangeChatFilter(t.Context(), true, []string{snapshot.Custom[0]}, &snapshot.Revision, "delete")
	if err != nil || change.Removed != 1 || filter.Mask(snapshot.Custom[0]) != snapshot.Custom[0] {
		t.Fatal(change, err)
	}
	if _, err = store.ChangeChatFilter(t.Context(), false, []string{strings.Repeat("长", 65)}, nil, "invalid"); !errors.Is(err, chatfilter.ErrInvalidDictionary) {
		t.Fatal(err)
	}
}

func TestChatFilterCapacityIsCheckedAgainstExistingDB(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.InitializeChatFilter(t.Context(), nil, "", false); err != nil {
		t.Fatal(err)
	}
	b := chatfilter.Builtin()
	capacity := 5000 - len(b.Political) - len(b.Sexual) - len(b.Insults) - len(b.Advertising)
	words := make([]string, capacity)
	for i := range words {
		words[i] = fmt.Sprintf("容量词%04d", i)
	}
	full, err := store.ChangeChatFilter(t.Context(), false, words, nil, "capacity")
	if err != nil || full.Added != capacity {
		t.Fatal(full.Added, err)
	}
	if _, err = store.ChangeChatFilter(t.Context(), false, []string{"额外词"}, nil, "capacity"); !errors.Is(err, chatfilter.ErrInvalidDictionary) {
		t.Fatal(err)
	}
	after, err := store.ChatFilterSnapshot(t.Context())
	if err != nil || after.Revision != full.Revision || len(after.Custom) != capacity {
		t.Fatal("capacity failure changed DB", err)
	}
}
