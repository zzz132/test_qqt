package probe

import (
	"encoding/binary"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestC12PetCardSaleRealChatRouteAndAbsoluteRefresh(t *testing.T) {
	testC12PetCardSaleWire(t, false)
}

func TestPetCardSaleCountWireAndReplay(t *testing.T) {
	testC12PetCardSaleWire(t, true)
}

func testC12PetCardSaleWire(t *testing.T, counted bool) {
	stock, count := uint32(1), uint32(1)
	quoteCommand := "/qqt petsell quote 28047"
	if counted {
		stock, count = 5, 3
		quoteCommand = "/qqt petsell quote-count 28047 3"
	}
	const uin uint32 = 1000120
	template := codexRouteRequest(t, uin, false, 0xffff, "/qqt petsell quote 28047")
	a, client := net.Pipe()
	defer a.Close()
	defer client.Close()
	actor := newChatSession(uin, 1, 1, 0, a, template)
	actor.Profile.GameInfo.Money = 0
	actor.Profile.GameInfo.Point = 8900
	actor.Profile.GameInfo.ExtPoint = 18000
	actor.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28047, stock)}
	server := newChatTestServer(t, map[net.Conn]*connectionSession{a: actor})
	store, e := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "sales.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	server.playerStore = store
	if e = store.Save(t.Context(), uin, actor.Profile); e != nil {
		t.Fatal(e)
	}
	run := func(command string, count int) []game.LocalPacketInspection {
		t.Helper()
		packet := codexRouteRequest(t, uin, false, 0xffff, command)
		actor.mu.Lock()
		outcome := server.dispatchTCPMessage(ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}}, actor, "pet-sale", "", "", packet)
		actor.mu.Unlock()
		if outcome.postResponse == nil || !outcome.keepConnection || outcome.result != "qqt_pet_card_sale" {
			t.Fatalf("route result %+v", outcome)
		}
		if e := client.SetReadDeadline(time.Now().Add(2 * time.Second)); e != nil {
			t.Fatal(e)
		}
		reads := readChatPackets(client, count)
		outcome.postResponse()
		result := make([]game.LocalPacketInspection, 0, count)
		for i := 0; i < count; i++ {
			r := <-reads
			if r.err != nil {
				t.Fatal(r.err)
			}
			inspection, e := game.InspectLocalPacket(r.packet)
			if e != nil {
				t.Fatal(e)
			}
			result = append(result, inspection)
		}
		return result
	}
	raw := func(n game.LocalPacketInspection) string {
		t.Helper()
		if n.Command != game.SectionChatNotifyCommand || len(n.Payload) < 30 {
			t.Fatalf("not raw server notice: %+v", n)
		}
		end := 6 + int(binary.BigEndian.Uint16(n.Payload[4:6]))
		if len(n.Payload) != end+24 || binary.BigEndian.Uint32(n.Payload[end:]) != 0 || binary.BigEndian.Uint32(n.Payload[end+4:]) != game.SectionChatSmallBugleIdentity {
			t.Fatal("untrusted raw source")
		}
		return string(n.Payload[6:end])
	}
	quote := raw(run(quoteCommand, 1)[0])
	parts := strings.Split(quote, "|")
	kind, fields := "quote", 8
	if counted {
		kind, fields = "quote_count", 9
	}
	if len(parts) != fields || parts[0] != "QQT_PET_SALE" || parts[2] != kind || parts[3] != "28047" || parts[5] != "40000" || parts[6] != fmt.Sprint(stock) {
		t.Fatal("bad quote", quote)
	}
	command := fmt.Sprintf("/qqt petsell sell 28047 %s", parts[4])
	if counted {
		if parts[8] != "3" {
			t.Fatal("quoted count missing", quote)
		}
		wrong := raw(run(fmt.Sprintf("/qqt petsell sell-count 28047 2 %s", parts[4]), 1)[0])
		if !strings.Contains(wrong, "|error|28047|"+parts[4]+"|quote_invalid") {
			t.Fatal("changed count accepted", wrong)
		}
		command = fmt.Sprintf("/qqt petsell sell-count 28047 3 %s", parts[4])
	}
	for i := 0; i < 2; i++ {
		notices := run(command, 4)
		money, e := game.ParseGameMoneyNotification(notices[0].Payload)
		if e != nil || money.Money != 40000*count || money.UIN != uin {
			t.Fatalf("money refresh %+v %v", money, e)
		}
		items, e := game.ParsePlayerItemAddNotification(notices[1].Payload)
		if e != nil || len(items.Items) != 1 || items.Items[0].ItemID != 28047 || items.Items[0].NumOfItem != stock-count {
			t.Fatalf("inventory refresh %+v %v", items, e)
		}
		receipt := raw(notices[2])
		wantReceipt := fmt.Sprintf("|sold|28047|%s|40000|%d|%d", parts[4], stock-count, 40000*count)
		if counted {
			wantReceipt = fmt.Sprintf("|sold_count|28047|%s|40000|%d|%d|%d", parts[4], stock-count, 40000*count, count)
		}
		if !strings.Contains(receipt, wantReceipt) {
			t.Fatal("bad sale receipt", receipt)
		}
		refresh := notices[3]
		if refresh.Command != game.PointsRefreshNotifyCommand || len(refresh.Payload) < 60 ||
			binary.BigEndian.Uint32(refresh.Payload[:4]) != uin ||
			binary.BigEndian.Uint32(refresh.Payload[32:36]) != 40000*count ||
			binary.BigEndian.Uint32(refresh.Payload[24:28]) != 8900 ||
			binary.BigEndian.Uint32(refresh.Payload[52:56]) != 18000 {
			t.Fatalf("native wallet/profile refresh missing or stale: %+v", refresh)
		}
	}
	p, e := store.Load(t.Context(), uin)
	if e != nil || p.GameInfo.Money != 40000*count {
		t.Fatal("replayed sale changed balance", e)
	}
}

func TestC12PetCardSaleRejectsRoomAndMalformedRequests(t *testing.T) {
	for _, command := range []string{"/qqt petsell", "/qqt petsell sell 28047 bad", "/qqt petsell quote 65536", "/qqt petsell quote 28047 extra",
		"/qqt petsell quote-count 28047 0", "/qqt petsell quote-count 28047 -1", "/qqt petsell quote-count 28047 100000",
		"/qqt petsell sell-count 28047 3 bad", "/qqt petsell quote-count 28047 4294967296"} {
		template := codexRouteRequest(t, 1000120, false, 0xffff, command)
		actor := newChatSession(1000120, 1, 1, 0, nil, template)
		server := newChatTestServer(t, map[net.Conn]*connectionSession{})
		result, ok := server.handlePlayerFeatureCommand(actor, template, command, false)
		if !ok || !result.handled || result.result != "qqt_pet_card_sale" {
			t.Fatal("malformed request escaped private route")
		}
	}
	// No store is present: room rejection must happen before accessing it.
	server := &Server{}
	actor := &connectionSession{UIN: 1000120, RoomID: 1}
	result := server.handlePetCardSaleCommand(actor, nil, []string{"petsell", "quote", "28047"}, true)
	if result.result != "qqt_pet_card_sale" || result.postResponse == nil {
		t.Fatal("room was not rejected")
	}
}
