//go:build qqt_effect_test

package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func qqt4EffectFixture(t *testing.T, single bool) (*Server, *connectionSession, func() []byte) {
	t.Helper()
	t.Setenv("QQT_LOCAL_EFFECTS_TEST", "1")
	s, actor, peer := newRoomPeerUDPTestServer(t)
	s.config.Listeners = []ListenerConfig{{Network: "tcp", Address: "127.0.0.1:0"}}
	room, _ := s.worldState().Room(7)
	if single {
		if _, err := room.Leave(peer.routingPlayerID(), roomstate.LeaveVoluntary); err != nil {
			t.Fatal(err)
		}
		peer.setRoomID(0)
	}
	if _, err := room.StartMatch(77); err != nil {
		t.Fatal(err)
	}
	actor.CurrentGameID, peer.CurrentGameID = 77, 77
	serverSide, clientSide := net.Pipe()
	t.Cleanup(func() { serverSide.Close(); clientSide.Close() })
	delete(s.liveSessions, actor.connection)
	actor.connection = serverSide
	s.liveSessions[serverSide] = actor
	packet := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, actor.UIN, make([]byte, 16))
	actor.notePacket(packet)
	read := make(chan []byte, 1)
	go func() { raw, _ := io.ReadAll(clientSide); read <- raw }()
	qqt4EffectTestBudget.Lock()
	qqt4EffectTestBudget.next = time.Time{}
	qqt4EffectTestBudget.ready = time.Time{}
	qqt4EffectTestBudget.Unlock()
	return s, actor, func() []byte {
		if actor.transportClosed.Load() {
			serverSide.Close()
		} else {
			s.closeTCPAfterFlush(serverSide)
		}
		select {
		case raw := <-read:
			return raw
		case <-time.After(3 * time.Second):
			t.Fatal("test output did not drain")
			return nil
		}
	}
}

func TestQQT4LocalEffectSimulationChannels(t *testing.T) {
	for _, single := range []bool{false, true} {
		for _, kind := range []string{"tab", "kill"} {
			t.Run(kind+map[bool]string{false: "_room", true: "_single_bugle"}[single], func(t *testing.T) {
				s, actor, read := qqt4EffectFixture(t, single)
				args := []string{"effect-test", kind}
				if kind == "tab" {
					args = append(args, "80", "120", "3000")
				}
				message, run := s.executeLocalEffectTest(actor, args)
				if run == nil {
					t.Fatal(message)
				}
				run()
				// Replaying the callback cannot flood the room or marquee.
				run()
				var banana, roomLine, bugle int
				for _, frame := range frameLocalPackets(read()) {
					packet, err := game.InspectLocalPacket(frame)
					if err != nil {
						t.Fatal(err)
					}
					switch packet.Command {
					case game.GameEventNotifyCommand:
						event, err := game.ParseNotifyGameEventPayload(packet.Payload)
						if err != nil {
							t.Fatal(err)
						}
						if event.Schema != game.NotifyPlayerGetItem {
							t.Fatalf("unexpected effect %x", event.Schema)
						}
						item, err := game.ParsePlayerItemEvent(game.GameEvent{Schema: event.Schema, Body: event.Body})
						if err != nil || item.ItemID != 42 || item.PlayerID != actor.routingPlayerID() || item.PosX != 80 || item.PosY != 120 {
							t.Fatalf("item=%+v err=%v", item, err)
						}
						banana++
					case game.RoomChatNotifyCommand:
						if binary.BigEndian.Uint16(packet.Payload[:2]) != game.RoomChatSystemSourcePlayerID || !bytes.Contains(packet.Payload, gbkChatBytes(t, "仅测试，不代表检测到作弊")) {
							t.Fatal("notice impersonated an account or lost its test marker")
						}
						roomLine++
					case game.SectionChatNotifyCommand:
						if len(packet.Payload) < 24 || binary.BigEndian.Uint32(packet.Payload[len(packet.Payload)-20:len(packet.Payload)-16])&game.SectionChatSmallBugleIdentity == 0 {
							t.Fatal("single-room notice lost bugle identity")
						}
						bugle++
					}
				}
				wantLine, wantBugle := 0, 0
				if kind == "kill" {
					wantLine = 1
					if single {
						wantBugle = 1
					}
				}
				if banana != 0 || bugle != wantBugle || roomLine != wantLine {
					t.Fatalf("banana=%d bugle=%d room=%d", banana, bugle, roomLine)
				}
				if s.playerStore != nil {
					t.Fatal("test unexpectedly needed a player database")
				}
			})
		}
	}
}

func TestQQT4LocalEffectRejectsRemoteAndStaleSession(t *testing.T) {
	for _, change := range []string{"disabled", "public_bind", "remote_player", "revoked", "new_stage", "new_room", "new_game"} {
		t.Run(change, func(t *testing.T) {
			s, actor, read := qqt4EffectFixture(t, true)
			_, run := s.executeLocalEffectTest(actor, []string{"effect-test", "kill"})
			if run == nil {
				t.Fatal("fixture rejected")
			}
			switch change {
			case "disabled":
				t.Setenv("QQT_LOCAL_EFFECTS_TEST", "0")
			case "public_bind":
				s.config.Listeners[0].Address = "0.0.0.0:8000"
			case "remote_player":
				actor.remoteAddress = "192.0.2.10:4000"
			case "revoked":
				actor.liveUIN.Store(0)
			case "new_stage":
				actor.CurrentStageGameID = 78
			case "new_room":
				actor.setRoomID(8)
			case "new_game":
				actor.CurrentGameID = 78
			}
			run()
			if raw := read(); len(raw) != 0 {
				t.Fatal("stale or nonlocal test reached a client")
			}
		})
	}
}

func TestQQT4LocalEffectRejectsTargetAndMalformedArguments(t *testing.T) {
	s, actor, read := qqt4EffectFixture(t, true)
	for _, line := range []string{"effect-test", "effect-test kill 1000002", "effect-test tab", "effect-test tab -1 20 30", "effect-test tab 20 99999 30", "effect-test other"} {
		_, run := s.executeLocalEffectTest(actor, strings.Fields(line))
		if run != nil {
			t.Fatalf("accepted %q", line)
		}
	}
	if raw := read(); len(raw) != 0 {
		t.Fatal("invalid arguments produced frames")
	}
}

func TestQQT4RemoteSignatureEffectTest(t *testing.T) {
	for _, single := range []bool{false, true} {
		for _, signature := range []string{"tab-a", "tab-b", "tab-dinput"} {
			t.Run(signature+map[bool]string{false: "_room", true: "_bugle"}[single], func(t *testing.T) {
				s, actor, read := qqt4EffectFixture(t, single)
				t.Setenv("QQT_LOCAL_EFFECTS_TEST", "0")
				s.config.EnableSecurityEffectTest = true
				s.config.Listeners[0].Address = "0.0.0.0:18000"
				actor.remoteAddress = "192.0.2.10:4000"
				args := []string{"effect-test", "report", signature, "77", strconv.Itoa(int(actor.routingPlayerID())), "3000", "80", "120"}
				msg, run := s.executeLocalEffectTest(actor, args)
				if run == nil {
					t.Fatal(msg)
				}
				run()
				run()
				var effects, bugles, lines int
				for _, frame := range frameLocalPackets(read()) {
					pkt, err := game.InspectLocalPacket(frame)
					if err != nil {
						t.Fatal(err)
					}
					switch pkt.Command {
					case game.GameEventNotifyCommand:
						event, err := game.ParseNotifyGameEventPayload(pkt.Payload)
						if err != nil {
							t.Fatal(err)
						}
						item, err := game.ParsePlayerItemEvent(game.GameEvent{Schema: event.Schema, Body: event.Body})
						if err != nil || item.PlayerID != actor.routingPlayerID() || item.ItemID != 42 {
							t.Fatalf("%+v %v", item, err)
						}
						effects++
					case game.RoomChatNotifyCommand:
						if binary.BigEndian.Uint16(pkt.Payload[:2]) != game.RoomChatSystemSourcePlayerID || !bytes.Contains(pkt.Payload, gbkChatBytes(t, "客户端上报不是服务端独立确证")) {
							t.Fatal("test attribution missing")
						}
						lines++
					case game.SectionChatNotifyCommand:
						bugles++
					}
				}
				if effects != 0 || lines != 0 || bugles != 0 {
					t.Fatalf("effects %d lines %d bugles %d", effects, lines, bugles)
				}
			})
		}
	}
}
func TestQQT4SignatureRejectsForgedAndStaleReports(t *testing.T) {
	for _, mode := range []string{"disabled", "other_actor", "old_stage", "new_stage_callback", "closed", "revoked", "wrong_signature"} {
		t.Run(mode, func(t *testing.T) {
			s, a, read := qqt4EffectFixture(t, true)
			s.config.EnableSecurityEffectTest = true
			t.Setenv("QQT_LOCAL_EFFECTS_TEST", "0")
			args := []string{"effect-test", "report", "tab-a", "77", strconv.Itoa(int(a.routingPlayerID())), "3000", "80", "120"}
			switch mode {
			case "disabled":
				s.config.EnableSecurityEffectTest = false
			case "other_actor":
				args[4] = "20000"
			case "old_stage":
				args[3] = "76"
			case "wrong_signature":
				args[2] = "any-patch"
			}
			_, run := s.executeLocalEffectTest(a, args)
			switch mode {
			case "new_stage_callback":
				a.CurrentStageGameID = 78
			case "closed":
				a.transportClosed.Store(true)
			case "revoked":
				a.liveUIN.Store(0)
			}
			if run != nil {
				run()
			}
			if raw := read(); len(raw) != 0 {
				t.Fatal("untrusted report caused an effect")
			}
		})
	}
}
func TestQQT4SamplerReadyHasNoEffects(t *testing.T) {
	s, a, read := qqt4EffectFixture(t, true)
	s.config.EnableSecurityEffectTest = true
	_, run := s.executeLocalEffectTest(a, []string{"effect-test", "ready", "77", strconv.Itoa(int(a.routingPlayerID()))})
	if run == nil {
		t.Fatal("ready rejected")
	}
	run()
	if raw := read(); len(raw) != 0 {
		t.Fatal("ready acted as a positive detection")
	}
}

func TestQQT4SignatureRealTCPChatRoute(t *testing.T) {
	for _, tc := range []struct {
		signature string
		forged    bool
	}{{"tab-a", false}, {"tab-a", true}, {"tab-b", false}, {"tab-b", true}, {"tab-dinput", false}, {"tab-dinput", true}} {
		forged := tc.forged
		t.Run(tc.signature+"_"+map[bool]string{false: "authenticated", true: "forged_envelope"}[forged], func(t *testing.T) {
			s, a, read := qqt4EffectFixture(t, true)
			s.config.EnableSecurityEffectTest = true
			uin := a.UIN
			if forged {
				uin++
			}
			request := codexRouteRequest(t, uin, true, 0xffff, "/qqt effect-test report "+tc.signature+" 77 "+strconv.Itoa(int(a.routingPlayerID()))+" 3000 80 120")
			a.mu.Lock()
			outcome := s.dispatchTCPMessage(ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}}, a, "signature-test", "", "", request)
			a.mu.Unlock()
			if !forged && (!outcome.keepConnection || outcome.postResponse == nil) {
				t.Fatalf("route rejected: %s", outcome.result)
			}
			if outcome.postResponse != nil {
				outcome.postResponse()
			}
			effects := 0
			for _, frame := range frameLocalPackets(read()) {
				p, err := game.InspectLocalPacket(frame)
				if err != nil {
					t.Fatal(err)
				}
				if p.Command == game.GameEventNotifyCommand {
					effects++
				}
			}
			if effects != 0 {
				t.Fatalf("effects=%d forged=%t result=%s", effects, forged, outcome.result)
			}
		})
	}
}
