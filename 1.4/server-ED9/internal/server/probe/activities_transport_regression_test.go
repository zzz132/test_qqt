package probe

import (
	"context"
	"fmt"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Movement observation remains useful for drop placement, but is no longer
// prerequisite evidence for a native-confirmed pickup (especially with no peers).
func TestActivityMovementTransportIndependentOfPickup(t *testing.T) {
	for _, transport := range []string{"fast", "reliable"} {
		for _, solo := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/solo_%t", transport, solo), func(t *testing.T) {
				f := newActivityProbeFixture(t, "sailor")
				cleanupTestTCPSenders(t, f.server)
				if solo {
					if _, err := f.server.worldState().LeaveRoom(f.peer.UIN, roomstate.LeaveEliminatedBetweenStages); err != nil {
						t.Fatal(err)
					}
					f.peer.setRoomID(0)
					delete(f.round.humans, f.peer.Profile.PlayerID)
				}
				cfg, err := f.server.playerStore.GetActivityConfig(context.Background(), activities.HalloweenID)
				if err != nil {
					t.Fatal(err)
				}
				for i := range cfg.DropSources {
					cfg.DropSources[i].MinRealPlayers = 1
				}
				if _, err := f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "test"); err != nil {
					t.Fatal(err)
				}
				items := f.drop(t, activities.SourceBoss5)
				if len(items) != 2 {
					t.Fatalf("items=%v", items)
				}
				item := items[0]
				x, y := uint16(item.Col)*40+20, uint16(item.Row)*40+20
				f.round.positions[1] = activityPosition{X: 2000, Y: 2000}
				args := []string{fmt.Sprint(f.round.wireID()), fmt.Sprint(item.ItemID), fmt.Sprint(x), fmt.Sprint(y), "101"}
				if _, err := f.server.pickupActivityCommand(f.owner, "retry", args, time.Now()); err != nil {
					t.Fatalf("native-confirmed pickup without movement: %v", err)
				}
				send := func(player uint16, gameID uint32, stamp uint32, seq uint16, px, py uint16) {
					body, err := (game.PlayerMove{PlayerID: player, Entries: []game.PlayerMoveEntry{{PlayerID: player, Move: game.PlayerMoveSequence{TimeStamp: stamp, Sequence: seq, CurrentPosX: px, CurrentPosY: py, EndPosX: px, EndPosY: py}}}}).MarshalNetworkBinary()
					if err != nil {
						t.Fatal(err)
					}
					if transport == "fast" {
						pkg := game.GameplayDataPackage{PlayerID: player, GameID: gameID, MessageIndexes: []uint32{stamp}, Messages: []game.BattleMessageData{{DataID: uint32(game.PlayerMoveSchema), Data: body}}}
						wire := encodeAdventurePickupFastTest(t, f.owner.UIN, 2, pkg)
						if !f.server.handleRoomFastPacket(f.owner, "activity-movement", wire) {
							t.Fatal("connection closed")
						}
					} else {
						payload, err := game.MarshalGameEventPayload(f.owner.UIN, stamp, game.PlayerMoveSchema, body)
						if err != nil {
							t.Fatal(err)
						}
						wire := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, f.owner.UIN, payload)
						result := f.server.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, f.owner, "activity-movement", "local", "remote", wire)
						if player == 1 && len(result.response) == 0 {
							t.Fatalf("move rejected: %+v", result)
						}
					}
				}
				send(2, f.round.wireID(), 100, 1, x, y)
				if f.round.positions[1].X != 2000 {
					t.Fatal("foreign player updated collector")
				}
				if transport == "fast" {
					send(1, f.round.wireID()+1, 100, 1, x, y)
					if f.round.positions[1].X != 2000 {
						t.Fatal("wrong round updated collector")
					}
				}
				send(1, f.round.wireID(), 100, 2, x, y)
				send(1, f.round.wireID(), 99, 9, 2000, 2000)
				send(1, f.round.wireID(), 100, 1, 2000, 2000)
				p := f.round.positions[1]
				if p.X != x || p.Y != y || p.ObservedAt.IsZero() {
					t.Fatalf("accepted move lost/rewound: %+v", p)
				}
				// The other client has not acknowledged landing. Its absence must not
				// prevent this collector from earning the already-authorized object.
				delete(f.round.items[activitySceneKey{item.ItemID, item.Row, item.Col}].Landed, f.peer.UIN)
				for i := 0; i < 2; i++ {
					if _, err := f.server.pickupActivityCommand(f.owner, "retry", args, time.Now()); err != nil {
						t.Fatalf("pickup after %s: %v", transport, err)
					}
				}
				state := f.state(t, f.owner)
				if state.Inventory[activities.CandyID] != 1 || state.DailyCounts["drop:boss5"] != 1 {
					t.Fatalf("duplicate or missing award: %+v", state)
				}
			})
		}
	}
}

func TestActivityBossVictoryUsesNormalAsyncConclusion(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	cleanupTestTCPSenders(t, f.server)
	body, err := (game.PlayerDeathEvent{PlayerID: 30001, ClientTime: 1000}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := game.MarshalGameEventPayload(f.owner.UIN, 1, game.NotifyPlayerDieEvent, body)
	if err != nil {
		t.Fatal(err)
	}
	wire := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, f.owner.UIN, payload)
	result, err := f.server.handleCompetitiveDeath(f.owner, wire)
	if err != nil {
		t.Fatal(err)
	}
	if result.startFollowUpDelay != 10*time.Second || result.roomSettlement == nil || !result.roomSettlement.BossVictory {
		t.Fatalf("boss native countdown was shortened or extended: %+v", result)
	}
}

func TestActivityBossVictoryDurationDoesNotBlockTCP(t *testing.T) {
	for _, failedACK := range []bool{false, true} {
		t.Run(fmt.Sprint(failedACK), func(t *testing.T) {
			f := newActivityProbeFixture(t, "sailor")
			cleanupTestTCPSenders(t, f.server)
			f.server.serverLifecycle = newServerLifecycle()
			t.Cleanup(func() { close(f.server.done); f.server.wg.Wait() })
			resolution, err := f.round.battle.RecordBossDeath(30001)
			if err != nil {
				t.Fatal(err)
			}
			delivery := tcpSequenceDelivery{session: f.owner, connection: f.owner.connection, response: []byte("ack"), startFollowUp: []byte("deferred"), startFollowUpDelay: 20 * time.Second, completeCompetitive: true, competitiveRoomSettlement: &competitiveRoomSettlementCommit{RoomID: f.owner.RoomID, Battle: f.round.battle, GameOver: competitiveGameOverData(1000, resolution), BossVictory: true}}
			done := make(chan bool, 1)
			go func() {
				if failedACK {
					done <- f.server.failDeliveredTCPSequence(delivery, "ack_failed")
				} else {
					done <- f.server.deliverTCPSequence(delivery)
				}
			}()
			select {
			case ok := <-done:
				if ok == failedACK {
					t.Fatalf("transport result=%t failed=%t", ok, failedACK)
				}
			case <-time.After(time.Second):
				t.Fatal("non-default boss grace blocked TCP dispatcher")
			}
			if _, active := f.round.battle.BossVictoryGraceSignal(); !active {
				t.Fatal("settled before loot window")
			}
			f.server.dropBossActivity(f.owner.RoomID, f.round.matchID, game.PlayerDeathEvent{PlayerID: 30001, ClientTime: 1000})
			f.landItems(t)
			var items []game.GameItem
			for _, entry := range f.round.items {
				items = append(items, entry.Item)
			}
			if len(items) != 2 {
				t.Fatalf("drops=%v", items)
			}
			item := items[0]
			x, y := uint16(item.Col)*40+20, uint16(item.Row)*40+20
			body, err := (game.PlayerMove{PlayerID: 1, Entries: []game.PlayerMoveEntry{{PlayerID: 1, Move: game.PlayerMoveSequence{TimeStamp: 1001, CurrentPosX: x, CurrentPosY: y, EndPosX: x, EndPosY: y}}}}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			wire := encodeAdventurePickupFastTest(t, f.owner.UIN, 2, game.GameplayDataPackage{PlayerID: 1, GameID: f.round.wireID(), MessageIndexes: []uint32{1001}, Messages: []game.BattleMessageData{{DataID: uint32(game.PlayerMoveSchema), Data: body}}})
			if !f.server.handleRoomFastPacket(f.owner, "boss-grace-move", wire) {
				t.Fatal("grace closed movement")
			}
			args := []string{fmt.Sprint(f.round.wireID()), fmt.Sprint(item.ItemID), fmt.Sprint(x), fmt.Sprint(y), "1002"}
			if _, err := f.server.pickupActivityCommand(f.owner, "grace-pickup", args, time.Now()); err != nil {
				t.Fatalf("grace pickup=%v", err)
			}
			if f.state(t, f.owner).Inventory[activities.CandyID] != 1 {
				t.Fatal("grace award missing")
			}
		})
	}
}

func TestActivityBossNormalGameOverClosesPickupAndLateDrops(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	cleanupTestTCPSenders(t, f.server)
	items := f.drop(t, activities.SourceBoss5)
	if len(items) != 2 {
		t.Fatalf("drops=%v", items)
	}
	if err := f.pickup(t, f.owner, items[0], "before-end"); err != nil {
		t.Fatal(err)
	}
	resolution, err := f.round.battle.RecordBossDeath(30001)
	if err != nil {
		t.Fatal(err)
	}
	base := competitiveGameOverData(1000, resolution)
	send := func(data game.GameOverData) error {
		body, err := data.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := game.MarshalGameEventPayload(f.owner.UIN, 1, game.NotifyGameOverEvent, body)
		if err != nil {
			t.Fatal(err)
		}
		wire := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, f.owner.UIN, payload)
		_, err = f.server.handleMatchGameOver(f.owner, wire, game.GameEvent{UIN: f.owner.UIN, Schema: game.NotifyGameOverEvent, Body: body})
		return err
	}
	invalid := base
	invalid.Results = invalid.Results[:1]
	if err := send(invalid); err == nil {
		t.Fatal("incomplete result accepted")
	}
	if _, active := f.round.battle.BossVictoryGraceSignal(); !active {
		t.Fatal("invalid result closed pickups")
	}
	if err := send(base); err != nil {
		t.Fatal(err)
	}
	if err := f.pickup(t, f.owner, items[1], "after-end"); err == nil {
		t.Fatal("post-end pickup accepted")
	}
	state := f.state(t, f.owner)
	if state.Inventory[activities.CandyID] != 1 || state.DailyCounts["drop:boss5"] != 1 {
		t.Fatalf("earned reward lost or late reward credited: %+v", state)
	}
	// Simulate a Boss drop timer that arrives after normal conclusion, before
	// the asynchronous persistence/cleanup has removed this round.
	clear(f.round.items)
	f.round.rolled = make(map[string]bool)
	f.server.dropBossActivity(f.owner.RoomID, f.round.matchID, game.PlayerDeathEvent{PlayerID: 30001})
	if len(f.round.items) != 0 || len(f.round.rolled) != 0 {
		t.Fatal("late Boss timer reopened drops")
	}
}
