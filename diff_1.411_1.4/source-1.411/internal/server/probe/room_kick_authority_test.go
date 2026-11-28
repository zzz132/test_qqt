package probe

import (
	"encoding/binary"
	"fmt"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Exercise both authenticated entry points and the actual room mutation. The
// policy must not depend on the target being ready or carrying a purple title.
func TestRoomKickAuthorityMatrix(t *testing.T) {
	roles := []game.PlayerIdentity{0, game.IdentityPurpleDiamond, game.IdentityStreamer,
		game.IdentityReferee, game.IdentityPatrol, game.IdentityNetAdmin,
		game.IdentityNetAdmin | game.IdentityPatrol}
	for _, actorIdentity := range roles {
		for _, targetIdentity := range roles {
			for _, placement := range []string{"owner", "member", "target-owner"} {
				for _, ready := range []bool{false, true} {
					for _, private := range []bool{false, true} {
						name := fmt.Sprintf("actor_%x_target_%x_%s_ready_%t_private_%t", actorIdentity, targetIdentity, placement, ready, private)
						t.Run(name, func(t *testing.T) {
							server, sessions, _ := newStaffKickRoom(t, 0, byte(roomstate.GameTypeCompetitiveNoItem))
							actor, target := sessions[3], sessions[2]
							if placement == "owner" {
								actor = sessions[4]
							} else if placement == "target-owner" {
								target = sessions[4]
							}
							actor.Profile.Identity = uint32(actorIdentity)
							target.Profile.Identity = uint32(targetIdentity)
							if ready {
								if _, err := server.worldState().SetReady(target.UIN, true); err != nil {
									t.Fatal(err)
								}
							}
							// An administrator can remove all target roles. Patrols can
							// remove the owner and other roles, except administrators.
							want := actorIdentity&game.IdentityNetAdmin != 0 ||
								(actorIdentity&game.IdentityPatrol != 0 && targetIdentity&game.IdentityNetAdmin == 0) ||
								(placement == "owner" && targetIdentity&(game.IdentityStreamer|game.IdentityPatrol|game.IdentityNetAdmin) == 0)
							request := kickOffRequestPacket(t, actor, target)
							var result protocolMessageResult
							if private {
								request = staffKickChatPacket(t, actor, fmt.Sprintf("/qqt staff-kick %d", target.UIN))
								result = server.handleChatMessage(actor, actor.connectionID, request)
							} else {
								result = server.handleKickOffPlayerMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, actor, actor.connectionID, request)
							}
							if !result.handled || (result.result == "qqt_room_kick_success") != want {
								t.Fatalf("want allowed=%t, result=%+v", want, result)
							}
							ack, err := game.InspectLocalPacket(result.response)
							if err != nil || len(ack.Payload) != 2 {
								t.Fatalf("invalid acknowledgement: %+v, %v", ack, err)
							}
							if !private && (binary.BigEndian.Uint16(ack.Payload) == uint16(game.KickOffPlayerSuccess)) != want {
								t.Fatalf("native acknowledgement disagrees with authority: %x", ack.Payload)
							}
							state, _ := server.worldState().Room(1)
							members, ownerID := 4, uint16(4)
							if want {
								members = 3
								if placement == "target-owner" {
									ownerID = 1
								}
							}
							if snapshot := state.Snapshot(); len(snapshot.Members) != members || snapshot.OwnerID != ownerID {
								t.Fatalf("wrong membership/owner: %+v", snapshot)
							}
							if (target.liveRoomID.Load() == 0) != want {
								t.Fatalf("target room routing disagrees with authority: %d", target.liveRoomID.Load())
							}
						})
					}
				}
			}
		}
	}
}

func TestRoomKickOwnerUsesStoredProtectedIdentity(t *testing.T) {
	for _, identity := range []game.PlayerIdentity{game.IdentityStreamer, game.IdentityPatrol, game.IdentityNetAdmin} {
		for _, storedProtected := range []bool{false, true} {
			t.Run(fmt.Sprintf("role_%x_stored_%t", identity, storedProtected), func(t *testing.T) {
				server, sessions, _ := newStaffKickRoom(t, 0, byte(roomstate.GameTypeCompetitiveNoItem))
				actor, target := sessions[4], sessions[2]
				store, err := persistence.OpenPlayerStore(t.TempDir() + "/players.sqlite")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = store.Close() })
				server.playerStore = store
				stored := target.Profile
				stored.Identity = uint32(game.IdentityPurpleDiamond)
				target.Profile.Identity = uint32(identity | game.IdentityPurpleDiamond)
				if storedProtected {
					stored.Identity = uint32(identity | game.IdentityPurpleDiamond)
					target.Profile.Identity = uint32(game.IdentityPurpleDiamond)
				}
				if err := store.Save(t.Context(), target.UIN, stored); err != nil {
					t.Fatal(err)
				}
				result := server.handleKickOffPlayerMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, actor, actor.connectionID, kickOffRequestPacket(t, actor, target))
				if (result.result == "qqt_room_kick_success") == storedProtected {
					t.Fatalf("ignored stored identity: %+v", result)
				}
			})
		}
	}
}

func TestRoomKickModeratorBypassesReadyAntiKickCard(t *testing.T) {
	for _, identity := range []game.PlayerIdentity{game.IdentityPatrol, game.IdentityNetAdmin} {
		for _, private := range []bool{false, true} {
			t.Run(fmt.Sprintf("%x_private_%t", identity, private), func(t *testing.T) {
				server, sessions, _ := newStaffKickRoom(t, identity, byte(roomstate.GameTypeCompetitiveNoItem))
				actor, target := sessions[3], sessions[2]
				target.Profile.Identity = uint32(game.IdentityPurpleDiamond)
				target.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(antiKickCardItemID, 1)}
				if _, err := server.worldState().SetReady(target.UIN, true); err != nil {
					t.Fatal(err)
				}
				var result protocolMessageResult
				if private {
					result = server.handleChatMessage(actor, actor.connectionID, staffKickChatPacket(t, actor, fmt.Sprintf("/qqt staff-kick %d", target.UIN)))
				} else {
					result = server.handleKickOffPlayerMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, actor, actor.connectionID, kickOffRequestPacket(t, actor, target))
				}
				if result.result != "qqt_room_kick_success" {
					t.Fatalf("moderator blocked by ready card protection: %+v", result)
				}
			})
		}
	}
}
