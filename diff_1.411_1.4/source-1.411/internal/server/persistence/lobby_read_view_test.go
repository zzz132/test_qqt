package persistence

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"qqtang/internal/protocol/game"
	"reflect"
	"testing"
	"time"
)

func TestLobbyReadViewDiskLifecycle(t *testing.T) {
	for _, size := range []int{2, 4} {
		t.Run(fmt.Sprint(size), func(t *testing.T) { testLobbyReadViewDiskLifecycle(t, size) })
	}
}
func testLobbyReadViewDiskLifecycle(t *testing.T, size int) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "中文 space#fixture.sqlite")
	s, e := OpenPlayerStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	p := game.DefaultPlayerProfile()
	p.Nickname = "fictional"
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(1000, 2)}
	if e = s.Save(ctx, 9900001, p); e != nil {
		t.Fatal(e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if e = s.EnableLobbyReadPool(cancelled, size); e == nil {
		t.Fatal("cancelled pool enabled")
	}
	if s.LobbyReadView() != nil {
		t.Fatal("failed pool published")
	}
	if e = s.EnableLobbyReadPool(ctx, size); e != nil {
		t.Fatal(e)
	}
	v := s.LobbyReadView()
	if v == nil || v.Stats().MaxOpenConnections != size || s.db.Stats().MaxOpenConnections != 1 {
		t.Fatal("pool bounds")
	}
	a, e := s.LoadPublicProfile(ctx, 9900001)
	if e != nil {
		t.Fatal(e)
	}
	b, e := v.LoadPublicProfile(ctx, 9900001)
	if e != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("view differs %v", e)
	}
	if _, e = v.db.ExecContext(ctx, "UPDATE local_players SET profile_json=profile_json"); e == nil {
		t.Fatal("read pool accepted write")
	}
	// Prove mode=ro independently of the query_only guard.
	c, err := v.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.ExecContext(ctx, "PRAGMA query_only=0"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.ExecContext(ctx, "UPDATE local_players SET profile_json=profile_json"); err == nil {
		t.Fatal("mode=ro did not reject write")
	}
	if _, err = c.ExecContext(ctx, "PRAGMA query_only=1"); err != nil {
		t.Fatal(err)
	}
	c.Close()
	conns := []interface{ Close() error }{}
	for i := 0; i < size; i++ {
		c, e := v.db.Conn(ctx)
		if e != nil {
			t.Fatal(e)
		}
		conns = append(conns, c)
		var busy, ro int
		c.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy)
		c.QueryRowContext(ctx, "PRAGMA query_only").Scan(&ro)
		if busy != 5000 || ro != 1 {
			t.Fatal("connection pragmas")
		}
	}
	for _, c := range conns {
		c.Close()
	}
	// WAL readers see a completed write without persistent snapshots or TTL cache.
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = tx.ExecContext(ctx, "UPDATE local_players SET profile_json=profile_json WHERE uin=?", 9900001); e != nil {
		t.Fatal(e)
	}
	at := time.Now()
	if _, e = v.LoadPublicProfile(ctx, 9900001); e != nil {
		t.Fatal(e)
	}
	if time.Since(at) > time.Second {
		t.Fatal("WAL reader blocked behind writer")
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	p.Nickname = "afterwrite"
	if e = s.Save(ctx, 9900001, p); e != nil {
		t.Fatal(e)
	}
	b, e = v.LoadPublicProfile(ctx, 9900001)
	if e != nil || b.Nickname != p.Nickname {
		t.Fatal("committed write invisible", e)
	}
	if info, err := os.Stat(path + "-wal"); err == nil {
		t.Logf("wal_bytes_before_checkpoint=%d", info.Size())
	}
	var busy, frames, done int
	if e = s.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &done); e != nil || busy != 0 {
		t.Fatalf("idle readers pinned WAL: %d %v", busy, e)
	}
	if info, err := os.Stat(path + "-wal"); err == nil && info.Size() != 0 {
		t.Fatalf("WAL not truncated: %d", info.Size())
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	if v.Stats().OpenConnections != 0 || s.db.Stats().OpenConnections != 0 {
		t.Fatal("pool leaked")
	}
	if e = s.EnableLobbyReadPool(ctx, size); e == nil {
		t.Fatal("closed store reopened")
	}
}
func TestLobbyReadViewMemoryFallback(t *testing.T) {
	s, e := OpenPlayerStore(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.EnableLobbyReadPool(context.Background(), 2); e != nil || s.LobbyReadView() != nil {
		t.Fatal("memory fixture behavior changed", e)
	}
}
