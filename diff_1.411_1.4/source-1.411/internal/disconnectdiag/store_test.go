//go:build windows

package disconnectdiag

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreBudgetStopsWithExplicitError(t *testing.T) {
	root := fixtureInstall(t)
	cfg := &Config{Root: root, Output: filepath.Join(root, "out"), BudgetBytes: MinBudget}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	defer cfg.Close()
	store, err := openStore(cfg, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.WriteJSON("session.json", map[string]string{"test": "budget"}); err != nil {
		t.Fatal(err)
	}
	payload := map[string]string{"data": strings.Repeat("x", 900)}
	for i := 0; i < 100; i++ {
		err = store.Event(Record{Schema: 1, Seq: int64(i), Event: "test", Info: payload})
		if errors.Is(err, ErrBudget) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !errors.Is(err, ErrBudget) {
		t.Fatalf("expected ErrBudget, got %v", err)
	}
	if store.Written() > cfg.BudgetBytes {
		t.Fatalf("written %d exceeds budget %d", store.Written(), cfg.BudgetBytes)
	}
}
