package probe

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	lobbystate "qqtang/internal/game/lobby"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLocalLobbyConcurrentDiagnostic(t *testing.T) {
	sizes, concurrencies := []int{30, 100}, []int{30, 100}
	if os.Getenv("QQT_DIAG_CALIBRATE") == "1" {
		sizes, concurrencies = []int{226}, []int{4}
	}
	for _, n := range sizes {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ctx := context.Background()
			store, e := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "fictional.sqlite"))
			if e != nil {
				t.Fatal(e)
			}
			defer store.Close()
			catalog, e := equipment.NewCatalog([]itemcatalog.Entry{{ID: 1000, Index: 4, Name: "hat", Categories: []string{"cap"}}})
			if e != nil {
				t.Fatal(e)
			}
			s := &Server{equipmentCatalog: catalog, playerStore: store, liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
			sec, e := s.worldState().Section(1)
			if e != nil {
				t.Fatal(e)
			}
			sessions := []*connectionSession{}
			for i := 1; i <= n; i++ {
				p := game.DefaultPlayerProfile()
				p.PlayerID = uint16(i)
				p.SectionID = 1
				p.Nickname = "fictional"
				p.Inventory = nil
				items := 500
				if os.Getenv("QQT_DIAG_ITEMS") == "10" {
					items = 10
				}
				for j := 0; j < items; j++ {
					p.Inventory = append(p.Inventory, game.NewPermanentItemInfo(uint16(1000+j), 1))
				}
				uin := uint32(9900000 + i)
				if e = store.Save(ctx, uin, p); e != nil {
					t.Fatal(e)
				}
				session := &connectionSession{UIN: uin, Profile: p}
				session.setUIN(uin)
				a, b := net.Pipe()
				defer a.Close()
				defer b.Close()
				s.liveSessions[a] = session
				sessions = append(sessions, session)
				if e = sec.UpsertPlayer(lobbystate.Presence{UIN: uin, PlayerID: p.PlayerID, SectionID: 1, Nickname: p.Nickname}); e != nil {
					t.Fatal(e)
				}
			}
			mode, _ := strconv.Atoi(os.Getenv("QQT_DIAG_READ_POOL"))
			if mode != 0 {
				if err := store.EnableLobbyReadPool(ctx, mode); err != nil {
					t.Fatal(err)
				}
			}
			for _, concurrency := range concurrencies {
				// Independent synthetic connection-session objects, cycling over the n fictional
				// accounts when concurrency>n. No session mutation or mirrored queue algorithm.
				start := make(chan struct{})
				durations := make(chan time.Duration, concurrency)
				errs := make(chan error, concurrency+1)
				load := make(chan time.Duration, 1)
				for i := 0; i < concurrency; i++ {
					p := sessions[i%n]
					session := &connectionSession{UIN: p.UIN, Profile: p.Profile}
					go func() {
						<-start
						at := time.Now()
						var err error
						if os.Getenv("QQT_DIAG_LEGACY") == "1" {
							_, err = s.legacyPlayerListEntriesOracle(session, game.PlayerListRequest{Number: 30})
						} else {
							_, err = s.playerListEntries(session, game.PlayerListRequest{Number: 30})
						}
						errs <- err
						durations <- time.Since(at)
					}()
				}
				go func() {
					<-start
					at := time.Now()
					_, err := store.Load(ctx, 9900001)
					errs <- err
					load <- time.Since(at)
				}()
				probeDone := make(chan string, 6)
				for _, delay := range []time.Duration{100 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond} {
					go func(delay time.Duration) {
						<-start
						time.Sleep(delay)
						at := time.Now()
						profile := sessions[0].Profile
						err := store.Save(ctx, sessions[0].UIN, profile)
						if err != nil {
							probeDone <- "Save failed"
						} else {
							probeDone <- fmt.Sprintf("save_delay_ms=%d Save_ms=%.3f", delay.Milliseconds(), float64(time.Since(at).Microseconds())/1000)
						}
					}(delay)
				}
				for _, delay := range []time.Duration{100 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond} {
					go func(delay time.Duration) {
						<-start
						time.Sleep(delay)
						at := time.Now()
						_, err := store.Load(ctx, 9900001)
						if err != nil {
							probeDone <- "failed"
						} else {
							probeDone <- fmt.Sprintf("delay_ms=%d Load_ms=%.3f", delay.Milliseconds(), float64(time.Since(at).Microseconds())/1000)
						}
					}(delay)
				}
				before := store.DiagnosticDBStats()
				var readBefore = before
				if v := store.LobbyReadView(); v != nil {
					readBefore = v.Stats()
				}
				at := time.Now()
				close(start)
				values := []time.Duration{}
				deadline := time.NewTimer(30 * time.Second)
				for i := 0; i < concurrency; i++ {
					select {
					case v := <-durations:
						values = append(values, v)
					case <-deadline.C:
						t.Fatal("diagnostic round exceeded30s; test process must be stopped")
					}
				}
				deadline.Stop()
				loadTime := <-load
				elapsed := time.Since(at)
				after := store.DiagnosticDBStats()
				readAfter := readBefore
				if v := store.LobbyReadView(); v != nil {
					readAfter = v.Stats()
				}
				t.Logf("read_pool=%d items=%s read_wait_count=%d read_wait_ms=%.3f read_open=%d", mode, os.Getenv("QQT_DIAG_ITEMS"), readAfter.WaitCount-readBefore.WaitCount, float64((readAfter.WaitDuration-readBefore.WaitDuration).Microseconds())/1000, readAfter.OpenConnections)
				for i := 0; i < concurrency+1; i++ {
					if err := <-errs; err != nil {
						t.Fatal(err)
					}
				}
				for i := 0; i < 6; i++ {
					r := <-probeDone
					t.Log(r)
					if strings.Contains(r, "failed") {
						t.Error(r)
					}
				}
				sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
				t.Logf("players=%d items_each=%s concurrent=%d p50_ms=%.3f p95_ms=%.3f max_ms=%.3f whole_round_ms=%.3f independent_Load_ms=%.3f db_wait_count=%d db_wait_ms=%.3f", n, os.Getenv("QQT_DIAG_ITEMS"), concurrency, float64(values[(concurrency-1)/2].Microseconds())/1000, float64(values[(concurrency*95+99)/100-1].Microseconds())/1000, float64(values[concurrency-1].Microseconds())/1000, float64(elapsed.Microseconds())/1000, float64(loadTime.Microseconds())/1000, after.WaitCount-before.WaitCount, float64((after.WaitDuration-before.WaitDuration).Microseconds())/1000)
			}
		})
	}
}
