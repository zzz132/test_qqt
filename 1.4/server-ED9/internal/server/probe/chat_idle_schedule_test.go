package probe

import (
	"net"
	"path/filepath"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/server/persistence"
)

func chatIdleScheduleFixture(t *testing.T) (*Server, *connectionSession, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	member := newChatSession(1_000_001, 1, 1, 0, nil, nil)
	member.Profile.Identity = 0
	if err := store.Save(t.Context(), member.UIN, member.Profile); err != nil {
		store.Close()
		t.Fatal(err)
	}
	server := newChatTestServer(t, map[net.Conn]*connectionSession{nil: member})
	server.playerStore = store
	t.Cleanup(func() { _ = server.playerStore.Close() })
	if _, err := server.players(); err != nil {
		t.Fatal(err)
	}
	if err := server.createSessionRoom(member, 1, byte(roomstate.GameTypeChat)); err != nil {
		t.Fatal(err)
	}
	return server, member, path
}

func TestChatIdleScheduleBoundariesUseBeijing(t *testing.T) {
	for _, test := range []struct {
		name string
		at   string
		want uint32
	}{
		{"before_midnight_utc", "2026-10-17T15:59:59.999999999Z", 0},
		{"midnight_utc", "2026-10-17T16:00:00Z", 18},
		{"before_noon_utc", "2026-10-18T03:59:59.999999999Z", 18},
		{"noon_utc", "2026-10-18T04:00:00Z", 0},
		{"afternoon_beijing", "2026-10-18T15:30:00+08:00", 0},
		{"before_midnight_tokyo", "2026-10-18T00:59:59+09:00", 0},
		{"midnight_tokyo", "2026-10-18T01:00:00+09:00", 18},
		{"before_noon_tokyo", "2026-10-18T12:59:59+09:00", 18},
		{"noon_tokyo", "2026-10-18T13:00:00+09:00", 0},
		{"next_midnight", "2026-10-19T00:00:00+08:00", 18},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, member, _ := chatIdleScheduleFixture(t)
			before := member.Profile.GameInfo
			at, err := time.Parse(time.RFC3339Nano, test.at)
			if err != nil {
				t.Fatal(err)
			}
			server.grantChatIdleTick(at)
			after, err := server.playerStore.Load(t.Context(), member.UIN)
			if err != nil {
				t.Fatal(err)
			}
			if got := after.GameInfo.Point - before.Point; got != test.want {
				t.Errorf("competitive experience at %s = %d, want %d", test.at, got, test.want)
			}
			if got := after.GameInfo.ExtPoint - before.ExtPoint; got != int64(test.want) {
				t.Errorf("adventure courage at %s = %d, want %d", test.at, got, test.want)
			}
			// Runtime role/scene fields are deliberately not persisted. Compare
			// the reward balances rather than requiring identical scene state.
			if after.GameInfo.Money != before.Money || member.Profile.GameInfo.Point != after.GameInfo.Point || member.Profile.GameInfo.ExtPoint != after.GameInfo.ExtPoint {
				t.Fatal("schedule changed money or left the online balance stale")
			}
		})
	}
}

func TestChatIdleScheduleRestartAndMidnightDoNotPayClosedHours(t *testing.T) {
	server, member, path := chatIdleScheduleFixture(t)
	before := member.Profile.GameInfo
	for index, tick := range []struct {
		at   string
		want uint32
	}{
		{"2026-10-18T11:59:30+08:00", 18},
		{"2026-10-18T12:00:00+08:00", 18},
		{"2026-10-18T23:59:30+08:00", 18},
		{"2026-10-19T00:00:00+08:00", 36},
		{"2026-10-19T00:00:30+08:00", 54},
	} {
		if index == 2 {
			if err := server.playerStore.Close(); err != nil {
				t.Fatal(err)
			}
			store, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			server.playerStore, server.playerService = store, nil
			if _, err := server.players(); err != nil {
				t.Fatal(err)
			}
		}
		at, err := time.Parse(time.RFC3339, tick.at)
		if err != nil {
			t.Fatal(err)
		}
		server.grantChatIdleTick(at)
		after, err := server.playerStore.Load(t.Context(), member.UIN)
		if err != nil || after.GameInfo.Point-before.Point != tick.want || after.GameInfo.ExtPoint-before.ExtPoint != int64(tick.want) {
			t.Fatalf("tick %s: stored rewards %+v, want cumulative %d/%d, error %v", tick.at, after.GameInfo, tick.want, tick.want, err)
		}
	}
	// The hourly board counts unboosted rewards, not the new 2x payment.
	rankings, err := server.playerStore.PlayerRankings(t.Context(), time.Now().Add(time.Second), 10)
	if err != nil {
		t.Fatal(err)
	}
	var points, courage int64
	for _, hour := range rankings.Hourly {
		for _, entry := range hour.Points {
			if entry.UIN == member.UIN {
				points += entry.Change
			}
		}
		for _, entry := range hour.Courage {
			if entry.UIN == member.UIN {
				courage += entry.Change
			}
		}
	}
	if points != 27 || courage != 27 {
		t.Fatalf("three paid ticks credited boosted hourly rankings: %d/%d, want 27/27", points, courage)
	}
}
