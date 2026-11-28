package registrationreview

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMembershipDecisionsRequireAllFreshNegativeGroups(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	knownAbsent := snapshot{observed: now, members: map[uint64]bool{9001: true}}
	knownMember := snapshot{observed: now, members: map[uint64]bool{9001: true, 2001: true}}
	stale := snapshot{observed: now.Add(-61 * time.Second), members: map[uint64]bool{9001: true}}
	future := snapshot{observed: now.Add(time.Second), members: map[uint64]bool{9001: true}}
	r := &Reviewer{groups: []uint64{10001, 10002}, now: func() time.Time { return now }}
	for _, tc := range []struct {
		name string
		data map[uint64]snapshot
		want string
	}{
		{"member_with_unknown_other_group", map[uint64]snapshot{10001: knownMember}, "approve"},
		{"both_absent", map[uint64]snapshot{10001: knownAbsent, 10002: knownAbsent}, "delete"},
		{"missing_group", map[uint64]snapshot{10001: knownAbsent}, "retain"},
		{"stale_group", map[uint64]snapshot{10001: knownAbsent, 10002: stale}, "retain"},
		{"clock_moved_back", map[uint64]snapshot{10001: knownAbsent, 10002: future}, "retain"},
		{"no_snapshot", nil, "retain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := r.decision(2001, tc.data)
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestWireIDsNeverUseFloatingPointOrAcceptNull(t *testing.T) {
	for _, raw := range []string{`10001`, `"10001"`, `4294967295`, `"9223372036854775807"`} {
		var id wireID
		if err := json.Unmarshal([]byte(raw), &id); err != nil || id == 0 {
			t.Fatalf("valid ID %s rejected", raw)
		}
	}
	for _, raw := range []string{`null`, `0`, `-1`, `1.1`, `1e3`, `"1e3"`, `"01"`, `" 10"`, `"9223372036854775808"`, `true`} {
		var id wireID
		if json.Unmarshal([]byte(raw), &id) == nil {
			t.Fatalf("invalid ID %s accepted", raw)
		}
	}
}

func TestUnsafeOriginsCannotReceiveCredentials(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1:3000", "http://[::1]:3000/", "http://localhost:3000", "https://example.invalid"} {
		if err := validateOrigin(raw); err != nil {
			t.Fatalf("valid origin rejected: %s", raw)
		}
	}
	for _, raw := range []string{"http://example.invalid", "http://192.0.2.1:3000", "https://user:password@example.invalid", "http://127.0.0.1/path", "http://127.0.0.1?token=secret", "file:///tmp/a", "https://example.invalid#token"} {
		if validateOrigin(raw) == nil {
			t.Fatalf("unsafe origin accepted: %s", raw)
		}
	}
}

func newFixtureDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture # with spaces.sqlite")
	db, err := sql.Open("sqlite", "file:"+url.PathEscape(filepath.ToSlash(path))+"?mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`CREATE TABLE registration_requests(uin INTEGER PRIMARY KEY,status TEXT,created_utc TEXT)`,
		`CREATE TABLE local_players(uin INTEGER PRIMARY KEY)`,
	} {
		if _, err := db.Exec(query); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

func TestConditionalDeleteProtectsAccountAndRequestGeneration(t *testing.T) {
	db, path := newFixtureDB(t)
	for _, query := range []string{
		`INSERT INTO registration_requests VALUES(2001,'pending','first'),(2002,'approved','first'),(2003,'pending','first')`,
		`INSERT INTO local_players VALUES(2003)`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	opened, err := openStore(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	r := &Reviewer{db: opened}
	for _, p := range []Pending{{2001, "second"}, {2002, "first"}, {2003, "first"}} {
		deleted, err := r.deletePending(context.Background(), p)
		if err != nil || deleted {
			t.Fatalf("protected request %#v was deleted or failed: %v", p, err)
		}
	}
	for index, want := range []bool{true, false} {
		deleted, err := r.deletePending(context.Background(), Pending{2001, "first"})
		if err != nil || deleted != want {
			t.Fatalf("delete attempt %d: got %v err=%v", index, deleted, err)
		}
	}
	var players, requests int
	db.QueryRow(`SELECT COUNT(*) FROM local_players`).Scan(&players)
	db.QueryRow(`SELECT COUNT(*) FROM registration_requests`).Scan(&requests)
	if players != 1 || requests != 2 {
		t.Fatalf("unexpected changes: players=%d requests=%d", players, requests)
	}
}

func TestOpeningMissingDatabaseDoesNotCreateIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.sqlite")
	db, err := openStore(context.Background(), path)
	if err == nil {
		db.Close()
		t.Fatal("missing database accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("missing database was created")
	}
}

func TestConfigRejectsUnknownFieldWithoutEchoingValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"unexpected":"must-never-echo"}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadConfig(path)
	if err == nil || strings.Contains(err.Error(), "must-never-echo") {
		t.Fatalf("invalid config handling: %v", err)
	}
}

func TestQueryBotIdentityUsesOneBotInt64RatherThanGameUINWidth(t *testing.T) {
	cfg := Config{
		DatabasePath:       filepath.Join(t.TempDir(), "existing.sqlite"),
		GMBaseURL:          "http://127.0.0.1:18100",
		GMUsernameEnv:      "QQT_TEST_USER",
		GMPasswordEnv:      "QQT_TEST_PASSWORD",
		Groups:             []string{"10001"},
		Bots:               []BotConfig{{BaseURL: "http://127.0.0.1:3000", ExpectedQQ: "5000000001", TokenEnv: "QQT_TEST_TOKEN"}},
		PollSeconds:        60,
		HTTPTimeoutSeconds: 10,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("query bot should support OneBot's int64 identity: %v", err)
	}
}
