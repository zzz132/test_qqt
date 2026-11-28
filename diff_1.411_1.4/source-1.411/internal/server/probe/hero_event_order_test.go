package probe

import (
	"fmt"
	"reflect"
	"testing"

	"qqtang/internal/protocol/game"
)

// Exercise the actual 0x0065 dispatch, not just the objective normalizer:
// a separate explosion pre-pass can otherwise reorder an entire batch.
func TestHeroFastDepositExplosionOrder(t *testing.T) {
	for _, playerID := range []uint16{1, 2} {
		for _, split := range []bool{false, true} {
			for _, depositFirst := range []bool{true, false} {
				t.Run(fmt.Sprintf("team_%d/split_%t/deposit_first_%t", playerID, split, depositFirst), func(t *testing.T) {
					server, owner, peer, battle := qqt4HeroServer(t)
					for piece := 0; piece < 3; piece++ {
						qqt4HeroFast(t, server, owner, peer, battle.GameID(), uint32(piece+1), qqt4HeroAction(playerID, piece, false), false)
					}
					selected, _ := server.mapCatalog.CompetitiveMap(battle.MapID())
					base := selected.ObjectiveCells[int(playerID)-1]
					explosion := game.BombExplodeEvent{PlayerID: owner.Profile.PlayerID, ClientTime: 1001,
						Bombs: []game.ExplodedBomb{{PlayerID: owner.Profile.PlayerID, ClientTime: 900, BombID: 9,
							Row: base.Row, Column: base.Col}},
					}
					body, err := explosion.MarshalNetworkBinary()
					if err != nil {
						t.Fatal(err)
					}
					action := qqt4HeroAction(playerID, 3, false)
					action.ClientTime = 1000
					if !depositFirst {
						action.ClientTime = 1002
					}
					deposit := qqt4HeroPackage(t, owner.Profile.PlayerID, battle.GameID(), 4, action, false)
					blast := game.GameplayDataPackage{PlayerID: owner.Profile.PlayerID, GameID: battle.GameID(), Time: 1001,
						MessageIndexes: []uint32{5}, Messages: []game.BattleMessageData{{Time: 1001, DataID: game.NotifyBombExplode, Sequence: 5, Data: body}}}
					packets := []game.GameplayDataPackage{deposit, blast}
					if !depositFirst {
						packets[0], packets[1] = packets[1], packets[0]
					}
					// Index and timestamp order follow the native event order in both cases.
					for i := range packets {
						packets[i].MessageIndexes[0] = uint32(4 + i)
						packets[i].Messages[0].Sequence = uint32(4 + i)
					}
					if !split {
						packets[0].MessageIndexes = append(packets[0].MessageIndexes, packets[1].MessageIndexes...)
						packets[0].Messages = append(packets[0].Messages, packets[1].Messages...)
						packets = packets[:1]
					}
					wire := encodeAdventurePickupFastTest(t, owner.UIN, peer.Profile.PlayerID, packets...)
					if !server.handleRoomFastPacket(owner, "hero-event-order", wire) {
						t.Fatal("fast dispatch closed the session")
					}
					resolution, concluded := battle.ConcludedResolution()
					if concluded != depositFirst {
						t.Fatalf("after batch: concluded=%t, want %t; result=%+v", concluded, depositFirst, resolution)
					}
					if !depositFirst {
						// The base really lost a fragment before receiving this deposit.
						// Replaying the batch and its reliable explosion audit must not
						// change progress a second time; one replacement must complete it.
						if !server.handleRoomFastPacket(owner, "hero-event-order-retry", wire) {
							t.Fatal("retry closed the session")
						}
						if _, done := battle.ConcludedResolution(); done {
							t.Fatal("duplicate batch credited another deposit")
						}
						if removed, fresh, err := recordCompetitiveSculptureExplosion(battle, owner.Profile.PlayerID, explosion); err != nil || fresh || removed != 0 {
							t.Fatalf("reliable explosion copy: removed=%d fresh=%t err=%v", removed, fresh, err)
						}
						qqt4HeroFast(t, server, owner, peer, battle.GameID(), 6, qqt4HeroAction(playerID, 4, false), false)
						resolution, concluded = battle.ConcludedResolution()
					}
					if !concluded || resolution.WinnerTeamID != byte(playerID) {
						t.Fatalf("expected team %d completion: %+v concluded=%t", playerID, resolution, concluded)
					}
					qqt4AssertHeroPreparing(t, server, owner, peer)
					beforeOwner, beforePeer := clonePlayerProfile(owner.Profile), clonePlayerProfile(peer.Profile)
					server.handleRoomFastPacket(owner, "hero-event-order-late", wire)
					server.completeCompetitiveTimeoutOnRoomActor(competitiveTimeoutSchedule{RoomID: owner.RoomID, GameID: battle.GameID()})
					if !reflect.DeepEqual(owner.Profile, beforeOwner) || !reflect.DeepEqual(peer.Profile, beforePeer) {
						t.Fatal("late batch or timeout awarded the completed round twice")
					}
				})
			}
		}
	}
}
