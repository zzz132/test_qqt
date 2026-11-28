package probe

import (
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestPrivateFeatureControlsNeverEchoOrNotifyPlayers(t *testing.T) {
	for _, muted := range []bool{false, true} {
		for _, content := range []string{
			"/qqt pve-tier sync", "/qqt pve-tier status", "/qqt pve-tier 9",
			"/qqt events status", "/qqt petcodex 3 0 raw", "/qqt vip use 30121",
			"/qqt team-steps ready", "/qqt combine start 1 10", "/qqt unknown-control", "/qqt",
		} {
			t.Run(content+map[bool]string{true: "/muted", false: "/ordinary"}[muted], func(t *testing.T) {
				const actorUIN, peerUIN uint32 = 1_000_001, 1_000_002
				actorServer, actorClient := net.Pipe()
				peerServer, peerClient := net.Pipe()
				t.Cleanup(func() { actorServer.Close(); actorClient.Close(); peerServer.Close(); peerClient.Close() })
				packet := spectatorWhisperRequest(t, actorUIN, peerUIN, content)
				actor := newChatSession(actorUIN, 1, 1, 0, actorServer, packet)
				peer := newChatSession(peerUIN, 2, 2, 0, peerServer, spectatorWhisperRequest(t, peerUIN, actorUIN, "hello"))
				server := newChatTestServer(t, map[net.Conn]*connectionSession{actorServer: actor, peerServer: peer})
				server.playerStore = openStaffMuteStore(t)
				if muted {
					actor.Profile.MutedUntil = time.Now().Add(time.Hour).Unix()
				}
				if err := server.playerStore.Save(t.Context(), actorUIN, actor.Profile); err != nil {
					t.Fatal(err)
				}
				result := server.handleChatMessage(actor, "private-feature", packet)
				// Native success responses render the retained request on the sender.
				// Hiding just the destination notification still leaks the command.
				if !result.handled || len(result.response) != 0 || len(result.followUp) != 0 || result.postResponse != nil {
					t.Fatalf("private control must be silent on both clients: handled=%t response=%d follow=%d post=%t result=%s",
						result.handled, len(result.response), len(result.followUp), result.postResponse != nil, result.result)
				}
				if actor.adventureStateReady.Load() {
					t.Fatal("wrong-route text must not opt in to raw machine notices")
				}
				expectNoAdventurePacket(t, actorClient)
				expectNoAdventurePacket(t, peerClient)
			})
		}
	}
}

func TestPrivateOrdinaryTextContainingControlWordsStillReachesPeer(t *testing.T) {
	for _, text := range []string{"hello", "quoted /qqt pve-tier sync", "/qqthing is ordinary text"} {
		t.Run(text, func(t *testing.T) {
			const actorUIN, peerUIN uint32 = 1_000_001, 1_000_002
			actorServer, actorClient := net.Pipe()
			peerServer, peerClient := net.Pipe()
			t.Cleanup(func() { actorServer.Close(); actorClient.Close(); peerServer.Close(); peerClient.Close() })
			packet := spectatorWhisperRequest(t, actorUIN, peerUIN, text)
			actor := newChatSession(actorUIN, 1, 1, 0, actorServer, packet)
			peer := newChatSession(peerUIN, 2, 2, 0, peerServer, spectatorWhisperRequest(t, peerUIN, actorUIN, "hello"))
			server := newChatTestServer(t, map[net.Conn]*connectionSession{actorServer: actor, peerServer: peer})
			result := server.handleChatMessage(actor, "private-human", packet)
			if !result.handled || len(result.response) == 0 || result.postResponse == nil {
				t.Fatal("ordinary whisper was suppressed")
			}
			if err := peerClient.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			read := readChatPacket(peerClient)
			result.postResponse()
			got := <-read
			if got.err != nil {
				t.Fatal(got.err)
			}
			decoded, err := game.InspectLocalPacket(got.packet)
			if err != nil || decoded.Command != game.AcrossSectionChatNotifyCommand || string(decoded.Payload[6:6+len(text)]) != text {
				t.Fatalf("ordinary whisper changed: %x / %v", got.packet, err)
			}
		})
	}
}
