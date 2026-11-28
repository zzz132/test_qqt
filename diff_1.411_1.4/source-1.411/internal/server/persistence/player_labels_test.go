package persistence

import (
	"context"
	"path/filepath"
	"testing"
)

func TestLoadPlayerLabels(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// Minimal JSON deliberately cannot supply a complete, valid player profile.
	for i, encoded := range []string{`{"nickname":"轻量查询","player_id":23}`, `{}`} {
		if _, err := store.db.Exec(`INSERT INTO local_players(uin,profile_json,created_utc,updated_utc) VALUES(?,?,?,?)`, i+1, encoded, "2026-10-02T00:00:00Z", "2026-10-02T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	labels, err := store.LoadPlayerLabels(context.Background(), []uint32{1, 2, 3, 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(labels) != 2 || labels[1].Nickname != "轻量查询" || labels[1].PlayerID != 23 || labels[2] != (PlayerLabel{}) {
		t.Fatalf("labels: %+v", labels)
	}
	labels, err = store.LoadPlayerLabels(context.Background(), nil)
	if err != nil || len(labels) != 0 {
		t.Fatalf("empty labels: %+v, %v", labels, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.LoadPlayerLabels(ctx, []uint32{1}); err == nil {
		t.Fatal("canceled query succeeded")
	}
}
