package probe

import (
	"encoding/binary"
	"net"
	"path/filepath"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"testing"
)

func TestBackgroundControlAcknowledgementsNeverConsumeStoredBugles(t *testing.T) {
	const uin uint32 = 1000001
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	payload := make([]byte, game.SectionChatHeaderSize)
	binary.BigEndian.PutUint32(payload, uin)
	binary.BigEndian.PutUint16(payload[8:10], game.SectionChatBroadcastPlayerID)
	template := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, uin, payload)
	session := newChatSession(uin, 1, 1, 0, a, template)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{a: session})
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "audit.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server.playerStore = store
	session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(game.SmallBugleItemID, 20)}
	if err = store.Save(t.Context(), uin, session.Profile); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"/qqt adventure-icons ready", "/qqt activities aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa lottery-entry", "/qqt adventure-icons ready"} {
		body := append([]byte(nil), payload...)
		binary.BigEndian.PutUint16(body[14:16], uint16(len(cmd)))
		body = append(body, cmd...)
		request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, uin, body)
		r := server.handleChatMessage(session, "analysis", request)
		if !r.handled {
			t.Fatal("not handled", cmd)
		}
		packet, err := game.InspectLocalPacket(r.response)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		item, ok := inventoryItemByID(saved.Inventory, game.SmallBugleItemID)
		if !ok || item.NumOfItem != 20 {
			t.Fatal("durable horn changed", saved.Inventory)
		}
		if packet.Command != game.SectionChatCommand || binary.BigEndian.Uint16(packet.Payload) != 0 {
			t.Fatal("unexpected ack", packet)
		}
		t.Logf("command=%s reply=0x%04x result=0 durable_horns=%d", cmd, packet.Command, item.NumOfItem)
	}
}
