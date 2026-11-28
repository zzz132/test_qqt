package probe

import (
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Pure Go callback regression: a synthetic cooperative Boss has concluded.
// The producer can leave during the preceding TCP ACK, before the deferred
// scheduler is called. No native Boss hook, BossCoin, SQLite or player DB runs.
func TestQQT4DeferredCompetitiveVictoryKeepsCapturedRoom(t *testing.T) {
	for _, destination := range []string{"current_unpinned", "lobby", "new_match"} {
		t.Run(destination, func(t *testing.T) {
			t.Parallel()
			server, owner, peer, started := qqt4HeroServer(t)
			server.serverLifecycle = newServerLifecycle()
			t.Cleanup(func() { close(server.done); server.wg.Wait() })
			roomID, gameID := owner.RoomID, started.GameID()
			if err := server.replaceCompetitiveBattle(gameID, 702, owner.Profile.PlayerID,
				[]match.CompetitiveParticipant{
					{UIN: owner.UIN, PlayerID: owner.Profile.PlayerID, RoleID: 7, TeamID: 1},
					{UIN: peer.UIN, PlayerID: peer.Profile.PlayerID, RoleID: 8, TeamID: 1},
				}, match.CompetitiveRuleConfig{
					ConclusionPolicy: match.CompetitiveConclusionClientRule,
					PlayerLifecycle:  match.CompetitivePlayerPermanentElimination,
					Objective:        match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative,
					BossEntityIDs: []uint16{30001}, BossID: "cristiano",
				}); err != nil {
				t.Fatal(err)
			}
			battle, err := server.competitiveBattle(gameID)
			if err != nil {
				t.Fatal(err)
			}
			resolution, err := battle.RecordBossDeath(30001)
			if err != nil || !resolution.NewlyConcluded {
				t.Fatalf("synthetic Boss did not conclude: %+v err=%v", resolution, err)
			}
			commit := competitiveRoomSettlementCommit{
				RoomID: roomID, Battle: battle, GameOver: competitiveGameOverData(90000, resolution), BossVictory: true,
			}
			var fresh *match.CompetitiveBattle
			if destination == "current_unpinned" {
				commit.RoomID = 0 // Retain the synchronous internal-call fallback.
			} else {
				qqt4HeroLeave(t, server, owner)
				if owner.RoomID != 0 || owner.CurrentGameID != 0 {
					t.Fatal("producer did not leave before scheduling")
				}
			}
			if destination == "new_match" {
				if err := server.createSessionRoom(owner, 8, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
					t.Fatal(err)
				}
				third := game.DefaultPlayerProfile()
				third.PlayerID = 3
				if err := server.worldState().EnterLobby(1_000_003, third); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().JoinRoom(1_000_003, third, 8, 8, 2); err != nil {
					t.Fatal(err)
				}
				state, _ := server.worldState().Room(8)
				if _, err := state.SetReady(3, true); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().StartMatchWithID(owner.UIN, 122); err != nil {
					t.Fatal(err)
				}
				owner.CurrentGameID, owner.CurrentMapID = 122, 1210
				if err := server.replaceCompetitiveBattle(122, 1210, owner.Profile.PlayerID,
					[]match.CompetitiveParticipant{
						{UIN: owner.UIN, PlayerID: owner.Profile.PlayerID, RoleID: 7, TeamID: 1},
						{UIN: 1_000_003, PlayerID: 3, RoleID: 8, TeamID: 2},
					}, match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule}); err != nil {
					t.Fatal(err)
				}
				fresh, err = server.competitiveBattle(122)
				if err != nil {
					t.Fatal(err)
				}
			}
			beforeOwner := clonePlayerProfile(owner.Profile)
			// Use the same post-ACK branch as ordered TCP delivery. Preserve its
			// normal native conclusion interval; no test-only timer or direct completion.
			if !server.deliverTCPSequence(tcpSequenceDelivery{
				connection: owner.connection, session: owner, response: []byte("ack"),
				connectionID: "qqt4-deferred-original-room", local: "local", remote: "remote",
				startFollowUpDelay:  competitiveBossVictoryConclusionDelay,
				completeCompetitive: true, competitiveRoomSettlement: &commit,
			}) {
				t.Fatal("post-ACK scheduling failed")
			}
			// The server wait group also owns persistent TCP writers. Wait for
			// this battle's callback, then serialize with its original room; the
			// cleanup closes the synthetic lifecycle before draining writers.
			deadline := time.Now().Add(competitiveBossVictoryConclusionDelay + 5*time.Second)
			for {
				if _, err := server.competitiveBattle(gameID); err != nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("deferred callback never completed")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := runRoomActor(server, roomID, "qqt4-deferred-callback-barrier", func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			state, exists := server.worldState().Room(roomID)
			if !exists || peer.CurrentGameID != 0 || state.Snapshot().Phase != roomstate.PhasePreparing {
				t.Errorf("captured room was stranded after grace: game=%d room_exists=%t", peer.CurrentGameID, exists)
			}
			if destination != "current_unpinned" && !reflect.DeepEqual(beforeOwner, owner.Profile) {
				t.Error("departed producer received a second old settlement")
			}
			if fresh != nil {
				newRoom, exists := server.worldState().Room(8)
				registered, err := server.competitiveBattle(122)
				if !exists || newRoom.Snapshot().Phase != roomstate.PhaseInMatch || owner.CurrentGameID != 122 || err != nil || registered != fresh {
					t.Error("deferred old completion consumed the new match")
				}
			}
		})
	}
}
