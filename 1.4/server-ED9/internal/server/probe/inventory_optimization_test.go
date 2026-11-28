package probe

import (
	"context"
	"database/sql"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

type inventoryReadCounter struct {
	application.PlayerRepository
	loads int
}

func (r *inventoryReadCounter) Load(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	r.loads++
	return r.PlayerRepository.Load(ctx, uin)
}

func TestInventoryCountDoesNotLoadFullProfile(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const uin = 1000001
	profile := inventoryTestProfile(1000)
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	repo := &inventoryReadCounter{PlayerRepository: store}
	players, err := application.NewPlayerService(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, playerService: players, logWriter: io.Discard}
	packet := combineBatchChatPacket(t, uin, "/qqt inventory count 0 0123456789abcdef")
	session := newChatSession(uin, 1, 1, 0, nil, packet)
	session.Profile = profile
	if err := server.worldState().EnterLobby(uin, profile); err != nil {
		t.Fatal(err)
	}
	result := server.handleChatMessage(session, "count", packet)
	if result.result != "inventory_page_ok" {
		t.Fatalf("count failed: %s", result.result)
	}
	if repo.loads != 0 {
		t.Fatalf("count loaded the complete profile %d times", repo.loads)
	}
	if len(result.beforeResponse) != 0 {
		t.Fatal("count published inventory rows")
	}
}

func TestMuteStatusDoesNotReadInventory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.db")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const uin = 1000001
	profile := game.DefaultPlayerProfile()
	profile.MutedUntil = time.Now().Add(time.Hour).Unix()
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	// An unrelated broken inventory must not turn an authoritative online mute
	// into the stale, unmuted session snapshot.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(t.Context(), "DROP TABLE player_inventory"); err != nil {
		t.Fatal(err)
	}
	session := newChatSession(uin, 1, 1, 0, nil, nil)
	server := &Server{playerStore: store, logWriter: io.Discard}
	if status := server.muteStatusForSession(session); !status.Active || status.Permanent {
		t.Fatalf("inventory failure hid live mute: %+v", status)
	}
}

func TestShopPurchaseRefreshSharesOneFreshRead(t *testing.T) {
	server, session, peer := committedCurrencyFixture(t)
	repo := &inventoryReadCounter{PlayerRepository: server.playerStore}
	players, err := application.NewPlayerService(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	server.playerService = players
	latest := game.NewPermanentItemInfo(9013, 7)
	if err := players.SetInventoryItem(t.Context(), session.UIN, latest); err != nil {
		t.Fatal(err)
	}
	server.sendPrimaryShopRefresh(session.UIN, 0, []game.ItemInfo{game.NewPermanentItemInfo(9013, 1)})
	reads := readChatPackets(peer, 2)
	for i := range 2 {
		read := <-reads
		if read.err != nil {
			t.Fatal(read.err)
		}
		packet, err := game.InspectLocalPacket(read.packet)
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			notice, err := game.ParsePlayerItemAddNotification(packet.Payload)
			if err != nil || len(notice.Items) != 1 || notice.Items[0] != latest {
				t.Fatalf("stale purchase refresh: %+v, %v", notice, err)
			}
		}
	}
	if repo.loads != 1 {
		t.Fatalf("balance/item refresh used %d complete reads", repo.loads)
	}
}

func inventoryPageRecorder(t *testing.T, server *Server, session *connectionSession) *handoffRecordingConn {
	t.Helper()
	left, right := net.Pipe()
	conn := &handoffRecordingConn{Conn: left, frames: make(chan []byte, 64)}
	if !server.registerLiveSession(session, conn, "inventory-publish", "", "") {
		t.Fatal("register page session")
	}
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	cleanupTestTCPSenders(t, server)
	return conn
}

func TestInventoryPageQueuesBeforeNewerCommittedUpdate(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const uin = 1000001
	profile := inventoryTestProfile(20)
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	packet := combineBatchChatPacket(t, uin, "/qqt inventory page 0 0123456789abcdef")
	session := newChatSession(uin, 1, 1, 0, nil, packet)
	session.Profile = profile
	if err := server.worldState().EnterLobby(uin, profile); err != nil {
		t.Fatal(err)
	}
	conn := inventoryPageRecorder(t, server, session)
	config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}}
	outcome := server.dispatchTCPMessage(config, session, "inventory-publish", "", "", packet)
	if outcome.result != "inventory_page_ok" {
		t.Fatal(outcome.result)
	}
	players, _ := server.players()
	latest := game.NewPermanentItemInfo(profile.Inventory[0].ItemID, 777)
	if err := players.SetInventoryItem(t.Context(), uin, latest); err != nil {
		t.Fatal(err)
	}
	server.sendPrimaryInventoryItemRefresh(uin, 0, latest)
	if !server.deliverTCPSequence(tcpSequenceDelivery{
		connection: conn, session: session, config: config, connectionID: "inventory-publish", request: packet,
		beforeResponse: outcome.beforeResponse, beforeResponseResult: outcome.beforeResponseResult,
		response: outcome.response, result: outcome.result, followUp: outcome.followUp, followUpResult: outcome.followUpResult,
	}) {
		t.Fatal("deliver page ACK/receipt")
	}
	var quantity uint32
	for {
		select {
		case stream := <-conn.frames:
			for _, frame := range inventoryTestFrames(t, stream) {
				if frame.Command == game.PlayerItemAddNotifyCommand {
					notice, err := game.ParsePlayerItemAddNotification(frame.Payload)
					if err != nil {
						t.Fatal(err)
					}
					for _, item := range notice.Items {
						if item.ItemID == latest.ItemID {
							quantity = item.NumOfItem
						}
					}
				}
				if frame.Command == game.SectionChatNotifyCommand {
					if quantity != 777 {
						t.Fatalf("older page overwrote committed stock: %d", quantity)
					}
					return
				}
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing page receipt")
		}
	}
}

func TestInventoryPageDeltaAndUnknownCacheFallback(t *testing.T) {
	profile := inventoryTestProfile(1000)
	current := profile.ClientInventoryPage(2)
	packet := combineBatchChatPacket(t, 1000001, "/qqt inventory page 2 0123456789abcdef")
	frames, _, err := inventoryPageFrames(packet, 1000001, profile, current.Items, 2, true)
	if err != nil || len(frames) != 0 {
		t.Fatalf("unchanged page resent %d bytes: %v", len(frames), err)
	}
	// A delayed purchase/GM/activity refresh can add an item outside a short
	// page. An unknown native view must clear that row even without a new DB
	// mutation, then rebuild the intended window within the 500-slot bound.
	frames, view, err := inventoryPageFrames(packet, 1000001, profile, current.Items, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	cache := map[uint16]game.ItemInfo{}
	for _, item := range current.Items {
		cache[item.ItemID] = item
	}
	cache[profile.Inventory[250].ItemID] = profile.Inventory[250]
	for _, frame := range inventoryTestFrames(t, frames) {
		notice, err := game.ParsePlayerItemAddNotification(frame.Payload)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range notice.Items {
			if item.NumOfItem == 0 {
				delete(cache, item.ItemID)
			} else {
				cache[item.ItemID] = item
			}
		}
		if len(cache) > game.MaxItemInfoCount {
			t.Fatal("native cache overflow")
		}
	}
	if len(cache) != len(view.Items) {
		t.Fatalf("untracked native row survived: %d vs %d", len(cache), len(view.Items))
	}
}

func TestInventoryPageTracksOtherNotifications(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const uin = 1000001
	profile := inventoryTestProfile(1000)
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	packet := combineBatchChatPacket(t, uin, "/qqt inventory page 2 0123456789abcdef")
	session := newChatSession(uin, 1, 1, 0, nil, packet)
	session.Profile = profile
	if err := server.worldState().EnterLobby(uin, profile); err != nil {
		t.Fatal(err)
	}
	conn := inventoryPageRecorder(t, server, session)
	config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}}
	cache := map[uint16]game.ItemInfo{}
	page := func() int {
		session.inventoryPageNext = time.Time{}
		out := server.dispatchTCPMessage(config, session, "page-tracking", "", "", packet)
		if out.result != "inventory_page_ok" {
			t.Fatal(out.result)
		}
		if !server.deliverTCPSequence(tcpSequenceDelivery{connection: conn, session: session, config: config, request: packet,
			response: out.response, result: out.result, followUp: out.followUp, followUpResult: out.followUpResult}) {
			t.Fatal("page delivery")
		}
		rows := 0
		for {
			select {
			case stream := <-conn.frames:
				for _, frame := range inventoryTestFrames(t, stream) {
					if frame.Command == game.SectionChatNotifyCommand {
						return rows
					}
					if frame.Command != game.PlayerItemAddNotifyCommand {
						continue
					}
					notice, err := game.ParsePlayerItemAddNotification(frame.Payload)
					if err != nil {
						t.Fatal(err)
					}
					rows += len(notice.Items)
					for _, item := range notice.Items {
						if item.NumOfItem == 0 {
							delete(cache, item.ItemID)
						} else {
							cache[item.ItemID] = item
						}
					}
					if len(cache) > game.MaxItemInfoCount {
						t.Fatal("native overflow")
					}
				}
			case <-time.After(2 * time.Second):
				t.Fatal("missing receipt")
			}
		}
	}
	if page() != 1000 {
		t.Fatal("first page did not calibrate native cache")
	}
	if page() != 0 {
		t.Fatal("unchanged page resent inventory rows")
	}
	outside := profile.Inventory[250]
	server.sendPrimaryInventoryItemRefresh(uin, 0, outside)
	if page() <= 1 {
		t.Fatal("external refresh did not invalidate the remembered window")
	}
	want := profile.ClientInventoryPage(2)
	if len(cache) != len(want.Items) {
		t.Fatalf("outside-page grant remained in native view: %d vs %d", len(cache), len(want.Items))
	}
	if _, ok := cache[outside.ItemID]; ok {
		t.Fatal("outside-page row was not cleared")
	}
	if page() != 0 {
		t.Fatal("page ACK/receipt invalidated the newly calibrated window")
	}
}
