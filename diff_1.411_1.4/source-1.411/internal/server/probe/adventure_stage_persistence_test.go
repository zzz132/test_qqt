package probe

import (
	"database/sql"
	"encoding/binary"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// The old stage-only tests had no player store. Production computes durable
// ranking rewards after publishing the next stage, which removes dead players
// from that stage's statistics table.
func TestAdventureStageEliminationWithStoreAfterStageAdvance(t *testing.T) {
	for _, deadOwner := range []bool{false, true} {
		name := "peer_died"
		if deadOwner {
			name = "owner_died"
		}
		t.Run(name, func(t *testing.T) {
			server, owner, peer, battle := newAdventureKillTransitionFixture(t)
			dbPath := filepath.Join(t.TempDir(), "stage.sqlite")
			store, err := persistence.OpenPlayerStore(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			server.playerStore = store
			server.done = make(chan struct{})
			t.Cleanup(func() { close(server.done); server.wg.Wait() })
			cleanupTestTCPSenders(t, server)
			for _, session := range []*connectionSession{owner, peer} {
				if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
					t.Fatal(err)
				}
			}
			if err := server.registerAdventureParticipants(owner.CurrentGameID, battle.Participants()); err != nil {
				t.Fatal(err)
			}
			dead, survivor := peer, owner
			if deadOwner {
				dead, survivor = owner, peer
			}
			// Observe the eliminated player's actual TCP result and delayed scene
			// close, rather than relying only on the in-memory room projection.
			left, right := net.Pipe()
			t.Cleanup(func() { left.Close(); right.Close() })
			delete(server.liveSessions, dead.connection)
			dead.connection = left
			server.liveSessions[left] = dead
			if err := right.SetReadDeadline(time.Now().Add(8 * time.Second)); err != nil {
				t.Fatal(err)
			}
			packets := readChatPackets(right, 32)
			if _, err := battle.RecordDeath(dead.Profile.PlayerID); err != nil {
				t.Fatal(err)
			}
			if _, err := battle.RecordNPCDeath(100); err != nil {
				t.Fatal(err)
			}
			transition, err := battle.PrepareNextStage(survivor.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			body := binary.BigEndian.AppendUint16(nil, survivor.Profile.PlayerID)
			body = binary.BigEndian.AppendUint32(body, 1000)
			body = binary.BigEndian.AppendUint32(body, game.NoRemoteContinueFileIDWire)
			body = binary.BigEndian.AppendUint32(body, 1602)
			payload, err := game.MarshalGameEventPayload(survivor.UIN, 1, game.RequestGameNextMap, body)
			if err != nil {
				t.Fatal(err)
			}
			roomID, gameID := survivor.RoomID, survivor.CurrentGameID
			packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, roomID, survivor.UIN, payload)
			plan, err := server.prepareAdventureStageEliminations(packet, roomID, gameID, 1000,
				transition.ArbitratorPlayerID, battle, transition.SettledOut)
			if err != nil {
				t.Fatal(err)
			}
			// This fixture has no account-calendar clock seam. Use the same
			// captured projection instant instead of a second time.Now(): the
			// paid courage is doubled on Beijing weekends, while ranking stays 70.
			if len(plan.players) != 1 || plan.players[0].session != dead || plan.players[0].settlement.CodexAt.IsZero() {
				t.Fatal("missing eliminated player's captured settlement clock")
			}
			wantCourage := 70
			switch plan.players[0].settlement.CodexAt.In(adventureExperienceLocation).Weekday() {
			case time.Saturday, time.Sunday:
				wantCourage *= 2
			}
			if err := battle.AdvanceStageWithRule(1602, 2, 1, transition.ArbitratorPlayerID, transition.Survivors); err != nil {
				t.Fatal(err)
			}
			server.projectRoomAdventureStageFromLockedSession(nil, roomID, gameID, 78, 1602, adventureParticipantIDs(transition.Survivors))
			if err := server.applyAdventureStageEliminations(plan); err != nil {
				t.Fatalf("dead client stranded after survivor advanced: %v", err)
			}
			if dead.RoomID != 0 || dead.CurrentGameID != 0 || dead.detachedRoomID != roomID {
				t.Fatalf("dead client did not reach personal result/scene close: %+v", dead)
			}
			if survivor.CurrentMapID != 1602 || survivor.CurrentGameID != gameID || survivor.CurrentStageGameID != 78 {
				t.Fatal("survivor lost next-stage identity")
			}
			state, active := server.worldState().Room(roomID)
			if !active || len(state.Snapshot().Members) != 1 || state.Snapshot().OwnerID != survivor.Profile.PlayerID {
				t.Fatal("eliminated member remained in next-stage room")
			}
			location, err := server.findFriendResponse(survivor, dead.UIN)
			if err != nil || location.Status != game.FindFriendStatusOnline || location.RoomID != 0 || location.RoomName != "" {
				t.Fatalf("other players still see eliminated player in game/room: %+v / %v", location, err)
			}
			// Repeating a pending callback must not settle or close the player twice.
			if err := server.applyAdventureStageEliminations(plan); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var ready, finalized, courage, ranking int
			if err := db.QueryRowContext(t.Context(), `SELECT ready, finalized, base_courage, ranking_base_courage
				FROM adventure_reward_ledger WHERE uin=? AND game_id=?`, dead.UIN, gameID).
				Scan(&ready, &finalized, &courage, &ranking); err != nil || ready != 1 || finalized != 0 || courage != wantCourage || ranking != 70 {
				t.Fatalf("old stage reward lost or finalized early: %d/%d/%d/%d err=%v", ready, finalized, courage, ranking, err)
			}
			seenResult := false
			for {
				frame := <-packets
				if frame.err != nil {
					t.Fatalf("dead client did not receive result and close: %v", frame.err)
				}
				notice, err := game.InspectLocalPacket(frame.packet)
				if err != nil {
					t.Fatal(err)
				}
				if notice.Command == game.GameEventNotifyCommand {
					event, err := game.ParseNotifyGameEventPayload(notice.Payload)
					if err != nil {
						t.Fatal(err)
					}
					if event.Schema == game.NotifyGameOverEvent {
						result, err := game.ParseGameOverData(event.Body)
						if err != nil || result.GameMode != game.SettlementGameModeAdventure || len(result.Results) != 1 || result.Results[0].PlayerID != dead.Profile.PlayerID || result.Results[0].Result != game.GameResultLoss || seenResult {
							t.Fatalf("invalid or duplicated personal result: %+v / %v", result, err)
						}
						if stats, complete := result.Results[0].AdventureStatistics(); !complete || stats.KillCount != 1 || stats.RescueCount != 0 {
							t.Fatalf("incomplete or wrong player's adventure result fields: %+v", result)
						}
						seenResult = true
					}
				}
				if notice.Command == game.KickOffRoomNotifyCommand {
					if !seenResult || len(notice.Payload) < 2 || binary.BigEndian.Uint16(notice.Payload[:2]) != game.KickOffRoomReasonCloseGameScene {
						t.Fatal("scene close overtook personal result or used wrong reason")
					}
					break
				}
			}
		})
	}
}
