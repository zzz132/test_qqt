package probe

import (
	"encoding/binary"
	"fmt"
	"net"
	"reflect"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Exercise the complete dispatch pipeline and actual notification transport,
// including replies. This deliberately does not claim to run the native UI.
func TestPrivateChatDispatchPreservesLobbyAndRoomMembership(t *testing.T) {
	for _, scene := range []string{"lobby", "competitive", "adventure"} {
		for _, crossSection := range []bool{false, true} {
			for _, identity := range []uint32{0, uint32(game.IdentityNetAdmin)} {
				t.Run(fmt.Sprintf("%s/cross=%t/identity=%d", scene, crossSection, identity), func(t *testing.T) {
					ac, ar := net.Pipe()
					pc, pr := net.Pipe()
					t.Cleanup(func() { ac.Close(); ar.Close(); pc.Close(); pr.Close() })
					peerSection := uint16(1)
					if crossSection {
						peerSection = 2
					}
					actor := newChatSession(1_000_001, 1, 1, 0, ac, nil)
					peer := newChatSession(1_000_002, 2, peerSection, 0, pc, nil)
					actor.Profile.Identity = identity
					actor.Profile.Nickname, peer.Profile.Nickname = "Actor", "Peer"
					server := newChatTestServer(t, map[net.Conn]*connectionSession{ac: actor, pc: peer})
					if scene != "lobby" {
						gameType := roomstate.GameTypeCompetitiveNoItem
						if scene == "adventure" {
							gameType = roomstate.GameTypeAdventure
						}
						if err := server.createSessionRoom(actor, 7, byte(gameType)); err != nil {
							t.Fatal(err)
						}
						if crossSection {
							if err := server.createSessionRoom(peer, 8, byte(gameType)); err != nil {
								t.Fatal(err)
							}
						} else {
							if _, err := server.worldState().JoinRoom(peer.UIN, peer.Profile, actor.RoomID, peer.selectedRoleID(), 1); err != nil {
								t.Fatal(err)
							}
							peer.setRoomID(actor.RoomID)
						}
						if scene == "adventure" {
							room, err := server.sessionRoom(actor)
							if err != nil {
								t.Fatal(err)
							}
							if _, err := room.UpdateMatchSettings(actor.Profile.PlayerID, roomstate.MatchSettings{
								Map: roomstate.FixedMapSelection(1623), GameType: gameType, AdventureDifficulty: 7,
							}); err != nil {
								t.Fatal(err)
							}
						}
					}
					actor.lobbyGameType.Store(uint32(roomstate.GameTypeAdventure))
					peer.lobbyGameType.Store(uint32(roomstate.GameTypeAdventure))
					actor.notePacket(privateMembershipPacket(t, actor, peer, "initial"))
					peer.notePacket(privateMembershipPacket(t, peer, actor, "initial"))
					assertUnchanged := privateMembershipAssertion(t, server, actor, peer)
					config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTRoomList: true, QQTPlayerList: true}}
					for _, step := range []struct {
						from, to *connectionSession
						reader   net.Conn
						text     string
					}{{actor, peer, pr, "hello"}, {peer, actor, ar, "reply"}, {actor, peer, pr, "another message"}} {
						packet := privateMembershipPacket(t, step.from, step.to, step.text)
						step.from.notePacket(packet)
						result := server.dispatchTCPMessage(config, step.from, "private-membership", "local", "remote", packet)
						if result.result != "qqt_cross_section_chat" || !result.keepConnection || result.closeAfterResponse || result.postResponse == nil {
							t.Fatalf("private message changed route/lifetime: %+v", result)
						}
						ack, err := game.InspectLocalPacket(result.response)
						if err != nil || ack.Command != game.ChatAcrossSectionCommand {
							t.Fatalf("private response: %+v / %v", ack, err)
						}
						if len(result.beforeResponse)+len(result.followUp)+len(result.startFollowUp)+len(result.additionalFollowUps) != 0 || result.completeAdventureAfterSend || result.completeCompetitiveAfterSend {
							t.Fatalf("chat produced unrelated room/scene work: %+v", result)
						}
						if err := step.reader.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
							t.Fatal(err)
						}
						read := readChatPacket(step.reader)
						result.postResponse()
						got := <-read
						if got.err != nil {
							t.Fatal(got.err)
						}
						notice, err := game.InspectLocalPacket(got.packet)
						if err != nil || notice.Command != game.AcrossSectionChatNotifyCommand || binary.BigEndian.Uint32(notice.Payload[:4]) != step.from.UIN {
							t.Fatalf("private delivery: %+v / %v", notice, err)
						}
						assertUnchanged()
					}
					// Opening a friend's profile is a separate read-only path used
					// before the profile's private-chat button.
					payload := binary.BigEndian.AppendUint32(nil, actor.UIN)
					payload = binary.BigEndian.AppendUint32(payload, 1)
					payload = binary.BigEndian.AppendUint32(payload, peer.UIN)
					query := testLocalRoutedPacketWithPayload(t, game.FindFriendCommand, 3, 0xffff, actor.Profile.SectionID, actor.UIN, payload)
					result := server.dispatchTCPMessage(config, actor, "private-profile", "local", "remote", query)
					response, err := game.InspectLocalPacket(result.response)
					if err != nil || response.Command != game.FindFriendCommand || !result.keepConnection || result.closeAfterResponse {
						t.Fatalf("profile route: %+v / %v", result, err)
					}
					if result.postResponse != nil {
						result.postResponse()
					}
					assertUnchanged()
				})
			}
		}
	}
}

func privateMembershipPacket(t *testing.T, from, to *connectionSession, text string) []byte {
	t.Helper()
	payload := binary.BigEndian.AppendUint32(nil, from.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 1)
	payload = binary.BigEndian.AppendUint32(payload, 1)
	payload = binary.BigEndian.AppendUint16(payload, to.Profile.PlayerID)
	payload = binary.BigEndian.AppendUint32(payload, to.UIN)
	payload = binary.BigEndian.AppendUint16(payload, uint16(len(text)))
	payload = append(payload, text...)
	routeID := from.RoomID
	if routeID == 0 {
		routeID = from.Profile.SectionID
	}
	return testLocalRoutedPacketWithPayload(t, game.ChatAcrossSectionCommand, 3, 0xffff, routeID, from.UIN, payload)
}

func privateMembershipAssertion(t *testing.T, server *Server, sessions ...*connectionSession) func() {
	t.Helper()
	type state struct {
		room, section                    uint16
		liveRoom, currentGame, lobbyType uint32
		mapID                            uint32
		joined                           bool
		roomSnapshot                     roomstate.Snapshot
	}
	read := func(session *connectionSession) state {
		_, snapshot, joined := server.worldState().PlayerRoom(session.UIN)
		return state{session.RoomID, session.Profile.SectionID, session.liveRoomID.Load(), session.CurrentGameID, session.lobbyGameType.Load(), session.CurrentMapID, joined, snapshot}
	}
	before := make([]state, len(sessions))
	for i, session := range sessions {
		before[i] = read(session)
	}
	return func() {
		t.Helper()
		for i, session := range sessions {
			if after := read(session); !reflect.DeepEqual(before[i], after) {
				t.Fatalf("chat changed account %d room/mode: before=%+v after=%+v", session.UIN, before[i], after)
			}
		}
	}
}
