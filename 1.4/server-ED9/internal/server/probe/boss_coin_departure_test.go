package probe

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestBossCoinPickupForfeitedOnActiveDepartureAndRelogin(t *testing.T) {
	for _, exit := range []string{"logout", "leave-match", "disconnect"} {
		for _, playerID := range []uint16{1, 2} {
			t.Run(fmt.Sprintf("%s/player-%d", exit, playerID), func(t *testing.T) {
				server, owner, peer, battle := newBossCoinUDPFixture(t)
				path := filepath.Join(t.TempDir(), "players.sqlite")
				store, err := persistence.OpenPlayerStore(path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { store.Close() })
				server.playerStore = store
				server.authenticationState = newAuthenticationState()
				for _, member := range []*connectionSession{owner, peer} {
					member.Profile.Identity = 0
					member.Profile.Inventory = nil
					member.Profile.GameInfo.Money = 625
					if err := store.Save(t.Context(), member.UIN, member.Profile); err != nil {
						t.Fatal(err)
					}
				}
				_, receipt := coinUDPBatch(t, 77, 1, playerID, game.NotifyPlayerGetItem, 101)
				server.observeBossCoinUDPPickups(owner, 7, receipt)
				server.observeBossCoinUDPPickups(owner, 7, receipt)
				if got := battle.SceneRewards()[playerID].Money; got != 100 {
					t.Fatalf("recorded coin = %d, want 100", got)
				}
				departing, remaining := peer, owner
				if playerID == 1 {
					departing, remaining = owner, peer
				}
				var work departureWork
				departing.departureWork = &work
				uin := departing.UIN
				switch exit {
				case "logout":
					if err := server.logoutSession(departing, "boss-coin-exit"); err != nil {
						t.Fatal(err)
					}
				case "leave-match":
					if err := server.handleActiveAdventureExitToLobby(departing, "boss-coin-exit"); err != nil {
						t.Fatal(err)
					}
					if err := server.logoutSession(departing, "boss-coin-lobby-logout"); err != nil {
						t.Fatal(err)
					}
				case "disconnect":
					server.handleConnectionDeparture(departing, "boss-coin-disconnect")
					server.unregisterLiveSession(departing.connection)
				}
				departing.departureWork = nil
				if len(work.callbacks) != 1 {
					t.Fatalf("queued personal settlements = %d", len(work.callbacks))
				}
				work.drain()
				work.drain() // a repeated drain cannot replay an account reward
				stored, err := store.Load(t.Context(), uin)
				if err != nil || stored.GameInfo.Money != 625 {
					t.Fatalf("active exit incorrectly credited coin on %s: stored money %d, want 625; err %v", exit, stored.GameInfo.Money, err)
				}
				if _, concluded := battle.ConcludedResolution(); concluded {
					t.Fatal("leaving player ended the surviving player's Boss round")
				}
				other, err := store.Load(t.Context(), remaining.UIN)
				if err != nil || other.GameInfo.Money != 625 {
					t.Fatalf("coin credited to remaining player: %d / %v", other.GameInfo.Money, err)
				}
				server.grantAccountAuth(departing.remoteAddress, uin)
				next := &connectionSession{Profile: game.DefaultPlayerProfile(), remoteAddress: departing.remoteAddress}
				result := server.handleLoginRequest(next, "boss-coin-relogin", next.remoteAddress, welcomeLoginRequestPacket(t, uin))
				if !result.handled || !result.keepConnection || len(result.response) == 0 {
					t.Fatalf("relogin rejected: %+v", result)
				}
				wire := welcomeLoginResponse(t, result.response)
				if wire.GameInfo.Money != 625 || next.Profile.GameInfo.Money != 625 {
					t.Fatalf("relogin restored forfeited coin: wire %d, session %d", wire.GameInfo.Money, next.Profile.GameInfo.Money)
				}
				// The surviving teammate's eventual settlement must not replay the
				// departed account's pickup, even after that account logs back in.
				resolution, err := battle.RecordCompetitiveBossDeathEvent(30001, 200, nil)
				if err != nil || !resolution.NewlyConcluded {
					t.Fatalf("remaining Boss conclusion: %+v / %v", resolution, err)
				}
				battle.CompleteBossVictoryGrace()
				if err := server.completeCompetitiveRoomMatch(remaining, "boss-coin-remaining", competitiveRoomSettlementCommit{
					GameOver: competitiveGameOverData(200, resolution), Battle: battle,
				}); err != nil {
					t.Fatal(err)
				}
				stored, err = store.Load(t.Context(), uin)
				if err != nil || stored.GameInfo.Money != 625 {
					t.Fatalf("remaining settlement repeated departed reward: %d / %v", stored.GameInfo.Money, err)
				}
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				reopened, err := persistence.OpenPlayerStore(path)
				if err != nil {
					t.Fatal(err)
				}
				defer reopened.Close()
				stored, err = reopened.Load(context.Background(), uin)
				if err != nil || stored.GameInfo.Money != 625 {
					t.Fatalf("reopened database restored forfeited coin: %d / %v", stored.GameInfo.Money, err)
				}
			})
		}
	}
}
