package persistence

import (
	"path/filepath"
	"testing"
	"time"
)

func TestIPBanNormalizationPersistenceExpiryAndAudit(t *testing.T) {
	for input, want := range map[string]string{
		"203.0.113.7:54321": "203.0.113.7", "::ffff:203.0.113.7": "203.0.113.7",
		"[2001:db8::7]:1234": "2001:db8::7", "FE80::7%ethernet": "fe80::7",
	} {
		got, err := NormalizeBanIP(input)
		if err != nil || got != want {
			t.Fatalf("normalize %q = %q, %v", input, got, err)
		}
	}
	for _, input := range []string{"", "example.com", "203.0.113.0/24", "0.0.0.0", "::", "224.1.1.1", "ff02::1", "203.0.113.999"} {
		if _, err := NormalizeBanIP(input); err == nil {
			t.Fatalf("accepted invalid address %q", input)
		}
	}
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	ban, err := store.SetIPBan(t.Context(), IPBan{IP: "::ffff:203.0.113.7", Until: now.Add(time.Hour).Unix(), Reason: " 测试封禁 "}, "test-gm", now)
	if err != nil || ban.IP != "203.0.113.7" || ban.Reason != "测试封禁" {
		t.Fatalf("ban=%+v err=%v", ban, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries, err := store.ActiveIPBans(t.Context(), now)
	if err != nil || len(entries) != 1 {
		t.Fatalf("reopened bans=%+v err=%v", entries, err)
	}
	entries, err = store.ActiveIPBans(t.Context(), now.Add(time.Hour))
	if err != nil || len(entries) != 0 {
		t.Fatalf("expired bans=%+v err=%v", entries, err)
	}
	ban, err = store.SetIPBan(t.Context(), IPBan{IP: "203.0.113.7:22", Permanent: true}, "test-gm", now.Add(2*time.Hour))
	if err != nil || !ban.Active(now.Add(20*365*24*time.Hour)) || ban.Until != 0 || ban.CreatedUnix != now.Unix() {
		t.Fatalf("permanent=%+v err=%v", ban, err)
	}
	if _, err = store.LiftIPBan(t.Context(), "::ffff:203.0.113.7", "test-gm", now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	entries, err = store.ActiveIPBans(t.Context(), now)
	if err != nil || len(entries) != 0 {
		t.Fatalf("lifted bans=%+v err=%v", entries, err)
	}
	var count int
	if err = store.db.QueryRow(`SELECT COUNT(*) FROM ip_ban_actions WHERE ip='203.0.113.7' AND actor='test-gm'`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("audit count=%d err=%v", count, err)
	}
}

func TestIPBanAuditFailureRollsBack(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.db.Exec(`CREATE TRIGGER reject_ip_audit BEFORE INSERT ON ip_ban_actions BEGIN SELECT RAISE(ABORT, 'test audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetIPBan(t.Context(), IPBan{IP: "203.0.113.7", Permanent: true}, "test", time.Now()); err == nil {
		t.Fatal("expected failed audit")
	}
	entries, err := store.ActiveIPBans(t.Context(), time.Now())
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed write left a ban: %+v %v", entries, err)
	}
}
