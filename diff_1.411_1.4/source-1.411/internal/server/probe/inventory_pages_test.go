package probe

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func inventoryTestProfile(count int) game.PlayerProfile {
	profile := game.DefaultPlayerProfile()
	for i := range count {
		profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(uint16(1000+i), uint32(i+1)))
	}
	if count > 0 {
		profile.Inventory[count-1].ItemStatus = game.ItemStatusActive
		profile.Inventory[count-1].ItemRoleID = profile.GameInfo.RoleID
	}
	return profile
}

func inventoryTestFrames(t *testing.T, stream []byte) []game.LocalPacketInspection {
	t.Helper()
	var packets []game.LocalPacketInspection
	for len(stream) > 0 {
		if len(stream) < 4 {
			t.Fatal("partial frame header")
		}
		size := int(binary.BigEndian.Uint32(stream[:4]))
		if size < 4 || size > len(stream) {
			t.Fatal("partial frame")
		}
		packet, err := game.InspectLocalPacket(stream[:size])
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, packet)
		stream = stream[size:]
	}
	return packets
}

func inventoryTestReceipt(t *testing.T, frame []byte) string {
	t.Helper()
	packet, err := game.InspectLocalPacket(frame)
	if err != nil {
		t.Fatal(err)
	}
	if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 {
		t.Fatal("not a private receipt")
	}
	size := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
	if size > len(packet.Payload)-6 {
		t.Fatal("short receipt")
	}
	meta := packet.Payload[6+size:]
	if len(meta) != 24 || binary.BigEndian.Uint32(meta[:4]) != 0 || binary.BigEndian.Uint32(meta[4:8]) != game.SectionChatSmallBugleIdentity {
		t.Fatal("receipt not authenticated server-only")
	}
	return string(packet.Payload[6 : 6+size])
}

// The optional artifact is fed to the original retail x86 updater fixture;
// these are decoded production frames, not a separately implemented pager.
func TestInventoryPageOrderedBatchesAndNativeVectors(t *testing.T) {
	type vector struct {
		Name     string            `json:"name"`
		Initial  []game.ItemInfo   `json:"initial"`
		Batches  [][]game.ItemInfo `json:"batches"`
		Expected []game.ItemInfo   `json:"expected"`
	}
	var vectors []vector
	for _, count := range []int{499, 500, 501, 799, 800, 999, 1000} {
		profile := inventoryTestProfile(count)
		native := map[uint16]game.ItemInfo{}
		current := profile.ClientInventoryPage(0)
		for _, item := range current.Items {
			native[item.ItemID] = item
		}
		template := combineBatchChatPacket(t, 1000001, "/qqt inventory page 0 0123456789abcdef")
		// Back and forth twice: full pages, a short final page and replays.
		pages := []int{0, 1, 2, 1, 0, 0, 2, 0}
		for turn, index := range pages {
			stream, view, err := inventoryPageFrames(template, 1000001, profile, current.Items, index, true)
			if err != nil {
				t.Fatal(err)
			}
			v := vector{Name: fmt.Sprintf("%d-turn-%d-page-%d", count, turn, view.Index), Initial: current.Items, Expected: view.Items, Batches: make([][]game.ItemInfo, 0)}
			adding := false
			for _, packet := range inventoryTestFrames(t, stream) {
				if packet.Command != game.PlayerItemAddNotifyCommand {
					t.Fatal("non inventory frame")
				}
				notification, err := game.ParsePlayerItemAddNotification(packet.Payload)
				if err != nil {
					t.Fatal(err)
				}
				if notification.UIN != 1000001 || notification.SourceUIN != 1000001 || len(notification.Items) > 20 {
					t.Fatal("wrong native route or batch size")
				}
				v.Batches = append(v.Batches, notification.Items)
				for _, item := range notification.Items {
					if item.NumOfItem == 0 {
						if adding {
							t.Fatal("removal after additions")
						}
						delete(native, item.ItemID)
					} else {
						adding = true
						native[item.ItemID] = item
					}
					if len(native) > game.MaxItemInfoCount {
						t.Fatal("native cache overflow")
					}
				}
			}
			if len(native) != len(view.Items) {
				t.Fatalf("page contains stale kinds: %d vs %d", len(native), len(view.Items))
			}
			for _, item := range view.Items {
				if native[item.ItemID] != item {
					t.Fatalf("page row changed: %+v vs %+v", native[item.ItemID], item)
				}
			}
			vectors = append(vectors, v)
			current = view
		}
	}
	if destination := os.Getenv("QQT_INVENTORY_NATIVE_VECTORS"); destination != "" {
		data, err := json.MarshalIndent(vectors, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(destination, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInventoryPageAuthenticatedCommandAndPersistentOwnership(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inventory.db")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	profile := inventoryTestProfile(1000)
	if err = store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	template := combineBatchChatPacket(t, 1000001, "/qqt inventory page 2 0123456789abcdef")
	actor := newChatSession(1000001, 1, 1, 0, nil, template)
	actor.Profile = profile
	left, right := net.Pipe()
	conn := &handoffRecordingConn{Conn: left, frames: make(chan []byte, 16)}
	if !server.registerLiveSession(actor, conn, "paging", "", "") {
		t.Fatal("register paging session")
	}
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	cleanupTestTCPSenders(t, server)
	if err = server.worldState().EnterLobby(actor.UIN, profile); err != nil {
		t.Fatal(err)
	}
	listener := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}}
	for _, index := range []int{2, 1, 0, 2} {
		actor.inventoryPageNext = time.Time{}
		command := fmt.Sprintf("/qqt inventory flow %d 0123456789abcdef", index)
		packet := combineBatchChatPacket(t, actor.UIN, command)
		result := server.dispatchTCPMessage(listener, actor, "paging", "", "", packet)
		if result.result != "inventory_page_ok" || result.postResponse != nil {
			t.Fatalf("not private paging: %+v", result)
		}
		expected := profile.ClientInventoryPage(index)
		want := fmt.Sprintf("QQT_INVENTORY|1000001|0123456789abcdef|ok|%d|%d|1000|1000", expected.Index, expected.Pages)
		if text := inventoryTestReceipt(t, result.followUp); text != want {
			t.Fatalf("receipt %q want %q", text, want)
		}
		if len(result.beforeResponse) != 0 || !result.requiresOrderedDelivery() {
			t.Fatal("page rows escaped the account-locked publication")
		}
		select {
		case stream := <-conn.frames:
			if len(inventoryTestFrames(t, stream)) == 0 {
				t.Fatal("page rows were not queued")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("page rows were not queued before returning its ACK")
		}
		if len(actor.Profile.Inventory) != 1000 {
			t.Fatal("paging truncated actor ownership")
		}
		saved, err := store.Load(t.Context(), actor.UIN)
		if err != nil || !reflect.DeepEqual(saved.Inventory, profile.Inventory) {
			t.Fatal("paging mutated stored ownership", err)
		}
	}
	// Throttle and active-game refusals must never replace native rows.
	for _, scenario := range []string{"busy", "room", "game"} {
		actor.inventoryPageNext = time.Now().Add(time.Minute)
		actor.RoomID = 0
		actor.CurrentGameID = 0
		if scenario == "room" {
			actor.RoomID = 1
		}
		if scenario == "game" {
			actor.CurrentGameID = 1
		}
		result, _ := server.handlePlayerFeatureCommand(actor, template, "/qqt inventory page 0 0123456789abcdef", false)
		want := "busy"
		if scenario != "busy" {
			want = "lobby_only"
		}
		if result.result != "inventory_page_"+want || len(result.beforeResponse) != 0 {
			t.Fatal("unsafe page accepted", result.result)
		}
	}
	actor.RoomID = 0
	actor.CurrentGameID = 0
	actor.inventoryPageNext = time.Time{}
	countCommand := "/qqt inventory count 0 0123456789abcdea"
	count := server.handleChatMessage(actor, "count", combineBatchChatPacket(t, actor.UIN, countCommand))
	if count.result != "inventory_page_ok" || len(count.beforeResponse) != 0 ||
		inventoryTestReceipt(t, count.followUp) != "QQT_INVENTORY|1000001|0123456789abcdea|ok|0|1|1000|1000" {
		t.Fatalf("count touched native cache or returned the wrong total: %+v", count)
	}
	actor.inventoryPageNext = time.Time{}
	forged := server.handleChatMessage(actor, "forged", combineBatchChatPacket(t, 1000002, "/qqt inventory page 0 0123456789abcdef"))
	if len(forged.beforeResponse) != 0 || strings.HasPrefix(forged.result, "inventory_page_ok") {
		t.Fatal("forged identity changed cache")
	}
	for _, command := range []string{"/qqt inventory page -1 0123456789abcdef", "/qqt inventory page 256 0123456789abcdef", "/qqt inventory page 0 xyz", "/qqt inventory page 0 0123456789abcdeg"} {
		result, _ := server.handlePlayerFeatureCommand(actor, template, command, false)
		if result.result != "inventory_page_invalid" || len(result.beforeResponse) != 0 {
			t.Fatal("malformed request accepted")
		}
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	saved, err := store.Load(t.Context(), 1000001)
	if err != nil || !reflect.DeepEqual(saved.Inventory, profile.Inventory) {
		t.Fatal("full inventory lost after reopen", err)
	}
}
