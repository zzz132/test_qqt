package persistence

import (
	"context"
	"encoding/json"
	"path/filepath"
	"qqtang/internal/protocol/game"
	"reflect"
	"strings"
	"testing"
	"time"
)

func teamStepStore(t *testing.T) (*PlayerStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "synthetic.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for _, uin := range []uint32{1000001, 1000002, 1000003} {
		if err = store.Save(t.Context(), uin, game.DefaultPlayerProfile()); err != nil {
			t.Fatal(err)
		}
	}
	return store, path
}
func TestTeamStepBanAtomicIdempotentAndRestart(t *testing.T) {
	store, path := teamStepStore(t)
	ctx := context.Background()
	now := time.Unix(1800000000, 0)
	before, err := store.Load(ctx, 1000001)
	if err != nil {
		t.Fatal(err)
	}
	request := TeamStepBan{Incident: strings.Repeat("a", 32), UINs: []uint32{1000002, 1000001}, Evidence: json.RawMessage(`{"policy":"under5","total_q1024":204799}`)}
	r, err := store.ApplyTeamStepBan(ctx, request, now)
	if err != nil || r.Duplicate || r.BannedUntil != now.Add(72*time.Hour).Unix() {
		t.Fatalf("receipt=%+v %v", r, err)
	}
	for _, uin := range request.UINs {
		profile, e := store.Load(ctx, uin)
		if e != nil || !profile.BanActive(now) {
			t.Fatalf("ban missing %d: %v", uin, e)
		}
	}
	after, _ := store.Load(ctx, 1000001)
	after.BannedUntil = before.BannedUntil
	after.BanReason = before.BanReason
	if !reflect.DeepEqual(before, after) {
		t.Fatal("unrelated profile/inventory/progression changed")
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	again, err := reopened.ApplyTeamStepBan(ctx, request, now.Add(48*time.Hour))
	if err != nil || !again.Duplicate || again.BannedUntil != r.BannedUntil {
		t.Fatalf("restart replay extended ban: %+v %v", again, err)
	}
	var actions int
	if err = reopened.db.QueryRow(`SELECT count(*) FROM moderation_actions WHERE action='team_step_ban'`).Scan(&actions); err != nil || actions != 2 {
		t.Fatalf("duplicate actions %d %v", actions, err)
	}
	request.UINs = []uint32{1000003}
	if _, err = reopened.ApplyTeamStepBan(ctx, request, now); err == nil {
		t.Fatal("incident roster changed")
	}
}
func TestTeamStepBanRollsBackWholeRoster(t *testing.T) {
	for _, mode := range []string{"missing", "trigger"} {
		t.Run(mode, func(t *testing.T) {
			store, _ := teamStepStore(t)
			uins := []uint32{1000001, 1000002}
			if mode == "missing" {
				uins[1] = 2000000
			} else {
				if _, err := store.db.Exec(`CREATE TRIGGER fail_step_ban BEFORE UPDATE ON local_players WHEN NEW.uin=1000002 BEGIN SELECT RAISE(ABORT,'synthetic rollback'); END`); err != nil {
					t.Fatal(err)
				}
			}
			_, err := store.ApplyTeamStepBan(t.Context(), TeamStepBan{Incident: strings.Repeat("b", 32), UINs: uins, Evidence: json.RawMessage(`{}`)}, time.Now())
			if err == nil {
				t.Fatal("expected transaction failure")
			}
			profile, _ := store.Load(t.Context(), 1000001)
			if profile.BannedUntil != 0 {
				t.Fatal("partial roster ban committed")
			}
			var count int
			if err = store.db.QueryRow(`SELECT count(*) FROM team_step_bans`).Scan(&count); err != nil || count != 0 {
				t.Fatal("incident persisted without whole roster", count, err)
			}
		})
	}
}
func TestTeamStepBanPreservesStrongerBanAndRejectsInvalid(t *testing.T) {
	store, _ := teamStepStore(t)
	now := time.Now()
	profile, _ := store.Load(t.Context(), 1000001)
	profile.BannedUntil = game.BannedUntilForever
	profile.BanReason = "original"
	if err := store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	request := TeamStepBan{Incident: strings.Repeat("c", 32), UINs: []uint32{1000001}, Evidence: json.RawMessage(`{}`)}
	if _, err := store.ApplyTeamStepBan(t.Context(), request, now); err != nil {
		t.Fatal(err)
	}
	profile, _ = store.Load(t.Context(), 1000001)
	if profile.BannedUntil != game.BannedUntilForever || profile.BanReason != "original" {
		t.Fatal("stronger ban reduced")
	}
	for _, uins := range [][]uint32{nil, {0}, {1000001, 1000001}} {
		request.UINs = uins
		if _, err := store.ApplyTeamStepBan(t.Context(), request, now); err == nil {
			t.Fatal("invalid roster accepted")
		}
	}
}
