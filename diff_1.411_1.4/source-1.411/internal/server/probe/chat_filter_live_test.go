package probe

import (
	"bytes"
	"encoding/binary"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/chatfilter"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestLiveChatFilterMasksEveryDeliveredChatChannel(t *testing.T) {
	const actorUIN, peerUIN uint32 = 1000001, 1000002
	for _, channel := range []string{"room", "lobby", "bugle", "whisper", "kin"} {
		t.Run(channel, func(t *testing.T) {
			command := uint16(game.SectionChatCommand)
			payload := make([]byte, game.SectionChatHeaderSize+5)
			binary.BigEndian.PutUint16(payload[8:10], game.SectionChatBroadcastPlayerID)
			binary.BigEndian.PutUint16(payload[14:16], 5)
			copy(payload[16:], "hello")
			roomID := uint16(0)
			peerSection := uint16(1)
			switch channel {
			case "room":
				roomID, command = 1, game.RoomChatCommand
				payload = make([]byte, game.RoomChatHeaderSize+5)
				binary.BigEndian.PutUint16(payload[10:12], 5)
				copy(payload[12:], "hello")
			case "bugle":
				binary.BigEndian.PutUint32(payload[10:14], game.SectionChatSmallBugleUIN)
			case "whisper":
				command, peerSection = game.ChatAcrossSectionCommand, 2
				payload = make([]byte, game.AcrossSectionChatHeaderSize+5)
				binary.BigEndian.PutUint32(payload[8:12], 1)
				binary.BigEndian.PutUint16(payload[12:14], 2)
				binary.BigEndian.PutUint32(payload[14:18], peerUIN)
				binary.BigEndian.PutUint16(payload[18:20], 5)
				copy(payload[20:], "hello")
			case "kin":
				command = game.KinChatCommand
				payload = make([]byte, 21)
				binary.BigEndian.PutUint32(payload[8:12], 9)
				binary.BigEndian.PutUint32(payload[12:16], 5)
				copy(payload[16:], "hello")
			}
			binary.BigEndian.PutUint32(payload[:4], actorUIN)
			request := testLocalRoutedPacketWithPayload(t, command, 3, 0xffff, 1, actorUIN, payload)
			binary.BigEndian.PutUint32(payload[:4], peerUIN)
			template := testLocalRoutedPacketWithPayload(t, command, 3, 0xffff, 2, peerUIN, payload)
			actorServer, actorClient := net.Pipe()
			peerServer, peerClient := net.Pipe()
			defer actorServer.Close()
			defer actorClient.Close()
			defer peerServer.Close()
			defer peerClient.Close()
			_ = actorClient.SetReadDeadline(time.Now().Add(5 * time.Second))
			_ = peerClient.SetReadDeadline(time.Now().Add(5 * time.Second))
			actor := newChatSession(actorUIN, 1, 1, roomID, actorServer, request)
			peer := newChatSession(peerUIN, 2, peerSection, roomID, peerServer, template)
			actor.Profile.KinIndex, peer.Profile.KinIndex = 9, 9
			actor.liveKinIndex.Store(9)
			peer.liveKinIndex.Store(9)
			server := newChatTestServer(t, map[net.Conn]*connectionSession{actorServer: actor, peerServer: peer})
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			server.playerStore = store
			actor.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(game.SmallBugleItemID, 2)}
			if err := store.Save(t.Context(), actorUIN, actor.Profile); err != nil {
				t.Fatal(err)
			}
			filter, err := chatfilter.New(chatfilter.Dictionary{})
			if err != nil {
				t.Fatal(err)
			}
			server.config.ChatFilter = filter
			// Mutate the already-shared object, exactly as the GM API does.
			if err := filter.Update(chatfilter.Dictionary{Custom: []string{"ELL"}}); err != nil {
				t.Fatal(err)
			}
			var result protocolMessageResult
			if channel == "kin" {
				result = server.handleKinMessage(actor, "live-filter", request)
			} else {
				result = server.handleChatMessage(actor, "live-filter", request)
			}
			if !result.handled || result.postResponse == nil {
				t.Fatalf("chat rejected: %+v", result)
			}
			selfCount := 1
			if channel == "whisper" {
				selfCount = 0
			}
			if channel == "bugle" {
				selfCount = 2
			}
			self, other := readChatPackets(actorClient, selfCount), readChatPacket(peerClient)
			result.postResponse()
			check := func(read chatPacketRead) {
				t.Helper()
				if read.err != nil {
					t.Fatal(read.err)
				}
				inspection, err := game.InspectLocalPacket(read.packet)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Contains(inspection.Payload, []byte("h***o")) || bytes.Contains(inspection.Payload, []byte("hello")) {
					t.Fatalf("unmoderated notification: %x", inspection.Payload)
				}
			}
			check(<-other)
			if channel == "bugle" {
				if read := <-self; read.err != nil {
					t.Fatal(read.err)
				}
			}
			if selfCount > 0 {
				check(<-self)
			}
		})
	}
}
