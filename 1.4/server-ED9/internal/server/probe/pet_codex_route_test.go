package probe

import (
	"bytes"
	"encoding/binary"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func codexRouteRequest(t *testing.T, uin uint32, room bool, destination uint16, content string) []byte {
	t.Helper()
	command, header := uint16(game.SectionChatCommand), game.SectionChatHeaderSize
	if room {
		command, header = game.RoomChatCommand, game.RoomChatHeaderSize
	}
	payload := make([]byte, header+len(content))
	binary.BigEndian.PutUint32(payload, uin)
	binary.BigEndian.PutUint16(payload[8:10], destination)
	if !room {
		binary.BigEndian.PutUint32(payload[10:14], game.SectionChatPublicUIN)
	}
	binary.BigEndian.PutUint16(payload[header-2:header], uint16(len(content)))
	copy(payload[header:], content)
	return testLocalRoutedPacketWithPayload(t, command, 3, 0xffff, 1, uin, payload)
}

func TestPetCodexRoutePrivateAcrossInLobbyAndRoom(t *testing.T) {
	for _, step := range []struct {
		name        string
		room        bool
		destination uint16
		kin         bool
		content     string
		wantAcross  bool
	}{
		{"lobby", false, 0xffff, false, "/qqt petcodex 3 0", true},
		{"room", true, 0xffff, false, "/qqt petcodex 3 0", true},
		{"room-whisper-selector", true, 2, false, "/qqt petcodex 3 0", true},
		{"room-kin-membership", true, 0xffff, true, "/qqt petcodex 3 0", true},
		{"room-invalid-codex-query", true, 0xffff, false, "/qqt petcodex 3", true},
		{"room-other-command", true, 0xffff, false, "/qqt room-options", false},
		{"room-token-prefix", true, 0xffff, false, "/qqt petcodex-extra 3 0", false},
		{"lobby-native", false, 0xffff, false, "/qqt petcodex 3 0 raw", true},
		{"room-native", true, 0xffff, false, "/qqt petcodex 3 0 raw", true},
		{"room-native-whisper", true, 2, true, "/qqt petcodex 3 0 raw", true},
		{"room-native-invalid-page", true, 0xffff, false, "/qqt petcodex 3 bad raw", true},
	} {
		t.Run(step.name, func(t *testing.T) {
			const actorUIN, peerUIN uint32 = 1_000_201, 1_000_202
			request := codexRouteRequest(t, actorUIN, step.room, step.destination, step.content)
			peerTemplate := codexRouteRequest(t, peerUIN, step.room, 0xffff, "hello")
			a, ac := net.Pipe()
			p, pc := net.Pipe()
			defer a.Close()
			defer ac.Close()
			defer p.Close()
			defer pc.Close()
			roomID := uint16(0)
			if step.room {
				roomID = 21
			}
			actor := newChatSession(actorUIN, 1, 1, roomID, a, request)
			peer := newChatSession(peerUIN, 2, 1, roomID, p, peerTemplate)
			if step.kin {
				actor.Profile.KinIndex, peer.Profile.KinIndex = 9, 9
				actor.liveKinIndex.Store(9)
				peer.liveKinIndex.Store(9)
			}
			server := newChatTestServer(t, map[net.Conn]*connectionSession{a: actor, p: peer})
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			server.playerStore = store
			for _, session := range []*connectionSession{actor, peer} {
				if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
					t.Fatal(err)
				}
			}
			// The other player owns an effective entry. It must never appear in
			// this actor's query even when the request selects their room seat.
			releaseCodexProbePet(t, store, peerUIN, 25909)
			beforeActor, err := store.Load(t.Context(), actorUIN)
			if err != nil {
				t.Fatal(err)
			}
			beforePeer, err := store.Load(t.Context(), peerUIN)
			if err != nil {
				t.Fatal(err)
			}
			config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}}
			actor.mu.Lock()
			outcome := server.dispatchTCPMessage(config, actor, "codex-route", "", "", request)
			actor.mu.Unlock()
			var wantACK []byte
			if step.room {
				wantACK, err = game.BuildLocalRoomChatResponse(request, 0)
			} else {
				wantACK, err = game.BuildLocalSectionChatResponse(request, 0)
			}
			if err != nil || outcome.postResponse == nil || !outcome.keepConnection {
				t.Fatalf("original chat ACK/routing changed: %s, %v", outcome.result, err)
			}
			actualACK, err := game.InspectLocalPacket(outcome.response)
			if err != nil {
				t.Fatal(err)
			}
			expectedACK, err := game.InspectLocalPacket(wantACK)
			if err != nil || actualACK.Command != expectedACK.Command || actualACK.Route != expectedACK.Route || actualACK.EnvelopeUIN != expectedACK.EnvelopeUIN || !bytes.Equal(actualACK.Payload, expectedACK.Payload) {
				t.Fatalf("decoded original ACK changed: %+v, %v", actualACK, err)
			}
			if err := ac.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			selfRead := readChatPacket(ac)
			outcome.postResponse()
			got := <-selfRead
			if got.err != nil {
				t.Fatal(got.err)
			}
			notification, err := game.InspectLocalPacket(got.packet)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(step.content, " raw") {
				end := 6 + int(binary.BigEndian.Uint16(notification.Payload[4:6]))
				if notification.Command != game.SectionChatNotifyCommand || len(notification.Payload) != end+24 ||
					binary.BigEndian.Uint32(notification.Payload[end:]) != 0 ||
					binary.BigEndian.Uint32(notification.Payload[end+4:]) != game.SectionChatSmallBugleIdentity {
					t.Fatalf("native codex reply lacks reserved server identity: %+v", notification)
				}
				message, err := simplifiedchinese.GBK.NewDecoder().Bytes(notification.Payload[6:end])
				want := "QQT_PET_CODEX|1000201|宠物图鉴|3,0,65,0,0,0,0,0,0|"
				if strings.Contains(step.content, "bad") {
					want = "QQT_PET_CODEX|1000201|宠物图鉴读取失败：页码无效。"
				}
				if err != nil || !strings.HasPrefix(string(message), want) {
					t.Fatalf("invalid native codex body: %q, %v", message, err)
				}
			} else if step.wantAcross {
				if notification.Command != game.AcrossSectionChatNotifyCommand || binary.BigEndian.Uint32(notification.Payload[:4]) != actorUIN {
					t.Fatalf("codex reply did not use the actor's authenticated across callback: %+v", notification)
				}
				end := 6 + int(binary.BigEndian.Uint16(notification.Payload[4:6]))
				nickname, err := simplifiedchinese.GBK.NewDecoder().Bytes(bytes.TrimRight(notification.Payload[end:], "\x00"))
				if err != nil || string(nickname) != "系统" {
					t.Fatalf("untrusted codex reply nickname: %q, %v", nickname, err)
				}
				message, err := simplifiedchinese.GBK.NewDecoder().Bytes(notification.Payload[6:end])
				if err != nil || (strings.Contains(step.content, "3 0") && !strings.HasPrefix(string(message), "宠物图鉴|3,0,65,0,0,0,0,0,0|")) {
					t.Fatalf("query returned another player's activation: %q, %v", message, err)
				}
			} else if notification.Command != game.RoomChatNotifyCommand {
				t.Fatalf("ordinary room feature reply changed route: %+v", notification)
			}
			if err := pc.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			if peerRead := <-readChatPacket(pc); peerRead.err == nil {
				t.Fatal("private codex result was sent to another player")
			}
			for _, check := range []struct {
				uin     uint32
				profile game.PlayerProfile
			}{{actorUIN, beforeActor}, {peerUIN, beforePeer}} {
				stored, err := store.Load(t.Context(), check.uin)
				if err != nil || !reflect.DeepEqual(stored, check.profile) {
					t.Fatalf("query changed profile UIN %d: %+v, %v", check.uin, stored, err)
				}
			}
		})
	}
}

func TestPetCodexRouteRejectsForgedAccountBeforeQuery(t *testing.T) {
	const actorUIN, victimUIN uint32 = 1_000_211, 1_000_212
	for _, room := range []bool{false, true} {
		request := codexRouteRequest(t, victimUIN, room, 0xffff, "/qqt petcodex 3 0")
		session := &connectionSession{UIN: actorUIN, Profile: game.DefaultPlayerProfile(), RoomID: 21}
		session.liveUIN.Store(actorUIN)
		// A closed store makes a bypass visible: no read/write is authorized.
		store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		server := newChatTestServer(t, map[net.Conn]*connectionSession{})
		server.playerStore = store
		outcome := server.dispatchTCPMessage(ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}}, session, "forged-codex", "", "", request)
		if outcome.keepConnection || outcome.postResponse != nil || !outcome.handledWithoutResponse || len(outcome.response) != 0 {
			t.Fatalf("foreign account envelope reached codex query: %+v", outcome)
		}
	}
}
