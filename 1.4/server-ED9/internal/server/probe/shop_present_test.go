package probe

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func shopPresentTestFixture(t *testing.T) (*Server, *connectionSession, *connectionSession, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sessions := make([]*connectionSession, 0, 2)
	for index, uin := range []uint32{1_000_001, 1_000_002} {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.Money = uint32(5_000 + 500*index)
		profile.Inventory = []game.ItemInfo{
			game.NewPermanentItemInfo(20_044, uint32(3+index)),
			{ItemID: 2067, NumOfItem: 1, BuyTime: uint32(time.Now().Unix() - 1000), AvailPeriod: 86400},
		}
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
		profile, err = store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		session := &connectionSession{UIN: uin, Profile: profile}
		session.liveUIN.Store(uin)
		sessions = append(sessions, session)
	}
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 20_043, Category: "bomb", ResourceID: 1, Name: "测试泡泡"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 90_001, Category: "bomb", ResourceID: 1, Name: "测试泡泡[5个"}},
		shopcatalog.DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, shopCatalog: catalog, logWriter: io.Discard,
		liveSessions: make(map[net.Conn]*connectionSession), serverLifecycle: newServerLifecycle()}
	// The dispatcher is exercised without socket delivery; suppress unrelated
	// delayed inventory pushes while checking the synchronous self-purchase ACK.
	server.closed = true
	return server, sessions[0], sessions[1], dbPath
}

func shopPresentTestPayload(uin, recipient, commodity uint32, pay game.ShopPaymentMethod, mixed uint16) []byte {
	note := []byte("raw-gift-request")
	payload := make([]byte, 27+len(note))
	binary.BigEndian.PutUint32(payload[0:4], uin)
	binary.BigEndian.PutUint32(payload[4:8], 0x11223344)
	binary.BigEndian.PutUint32(payload[8:12], commodity)
	binary.BigEndian.PutUint16(payload[12:14], 2)
	binary.BigEndian.PutUint16(payload[14:16], uint16(pay))
	binary.BigEndian.PutUint32(payload[16:20], recipient)
	payload[20] = byte(len(note))
	copy(payload[21:], note)
	binary.BigEndian.PutUint32(payload[21+len(note):25+len(note)], 0x00520001)
	binary.BigEndian.PutUint16(payload[25+len(note):], mixed)
	return payload
}

// Compare the actual persisted rows, including JSON, timestamps and item expiry
// metadata, rather than relying on an unchanged cached session profile.
func shopPresentPersistedRows(t *testing.T, dbPath string) string {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var snapshot []any
	for _, query := range []string{"SELECT * FROM local_players ORDER BY uin", "SELECT * FROM player_inventory ORDER BY uin, item_id", "SELECT * FROM player_loadouts ORDER BY uin"} {
		rows, err := db.QueryContext(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(columns))
			targets := make([]any, len(columns))
			for i := range values {
				targets[i] = &values[i]
			}
			if err := rows.Scan(targets...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			snapshot = append(snapshot, values)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		rows.Close()
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func assertShopPresentFailure(t *testing.T, outcome tcpDispatchOutcome) {
	t.Helper()
	if outcome.result != "qqt_shop_present_disabled" || !outcome.keepConnection || len(outcome.response) == 0 || len(outcome.followUp) != 0 || len(outcome.additionalFollowUps) != 0 || len(outcome.startFollowUp) != 0 || outcome.postResponse != nil {
		t.Fatalf("gift rejection transport = %+v", outcome)
	}
	inspection, err := game.InspectLocalPacket(outcome.response)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Command != game.ShopPresentCommand || len(inspection.Payload) != 138 || binary.BigEndian.Uint16(inspection.Payload[0:2]) != game.ShopPresentResultFailed || binary.BigEndian.Uint32(inspection.Payload[134:138]) != 0 {
		t.Fatalf("gift rejection response = %+v", inspection)
	}
	message, err := simplifiedchinese.GBK.NewDecoder().Bytes(bytes.TrimRight(inspection.Payload[2:130], "\x00"))
	if err != nil || string(message) != game.ShopPresentDisabledMessage {
		t.Fatalf("gift rejection message = %q, %v", message, err)
	}
}

func TestShopPresentAllPaymentsAndRecipientsLeaveBothAccountsUnchanged(t *testing.T) {
	server, sender, recipient, dbPath := shopPresentTestFixture(t)
	beforeDB := shopPresentPersistedRows(t, dbPath)
	senderProfile, recipientProfile := sender.Profile, recipient.Profile
	config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTShopType2Session: true}}
	for _, pay := range []game.ShopPaymentMethod{1, 3, 4, 6, 7, 0xffff} {
		for _, mixed := range []uint16{0, 1, 5, 0xffff} {
			for _, target := range []uint32{0, sender.UIN, recipient.UIN, 0xffffffff} {
				for _, commodity := range []uint32{0, 90_001, 0xffffffff} {
					name := fmt.Sprintf("pay_%d_mixed_%d_recipient_%d_product_%d", pay, mixed, target, commodity)
					t.Run(name, func(t *testing.T) {
						payload := shopPresentTestPayload(sender.UIN, target, commodity, pay, mixed)
						packet := testLocalRoutedPacketWithPayload(t, game.ShopPresentCommand, 4, 0xffff, 1, sender.UIN, payload)
						for range 2 {
							sender.mu.Lock()
							outcome := server.dispatchTCPMessage(config, sender, "gift", "127.0.0.1:18001", "192.0.2.10:40001", packet)
							sender.mu.Unlock()
							assertShopPresentFailure(t, outcome)
							if !reflect.DeepEqual(sender.Profile, senderProfile) || !reflect.DeepEqual(recipient.Profile, recipientProfile) {
								t.Fatal("rejected gift changed a live account")
							}
						}
					})
				}
			}
		}
	}
	if afterDB := shopPresentPersistedRows(t, dbPath); afterDB != beforeDB {
		t.Fatal("gift attempts changed persisted account, inventory, expiry or loadout rows")
	}
}

func TestShopPresentRejectsBeforeStoreAccessOrSessionBinding(t *testing.T) {
	server, sender, _, dbPath := shopPresentTestFixture(t)
	beforeDB := shopPresentPersistedRows(t, dbPath)
	// A closed store would make any attempted purchase or recipient lookup fail;
	// denial must still return the explicit disabled ACK without binding the UIN.
	if err := server.playerStore.Close(); err != nil {
		t.Fatal(err)
	}
	server.shopCatalog = nil
	valid := shopPresentTestPayload(sender.UIN, 1_000_002, 90_001, game.ShopPayTypeGameMoney, 5)
	wrongCount := append([]byte(nil), valid...)
	wrongCount[20] = 255
	mismatch := append([]byte(nil), valid...)
	binary.BigEndian.PutUint32(mismatch[:4], 1_000_002)
	for _, mode := range []ResponseConfig{{QQTShopType2Session: true}, {QQTShopCatalog: true}, {QQTLoginSuccess: true}} {
		for _, payload := range [][]byte{valid, nil, valid[:26], wrongCount, mismatch, append(append([]byte(nil), valid...), 0)} {
			fresh := &connectionSession{}
			packet := testLocalRoutedPacketWithPayload(t, game.ShopPresentCommand, 4, 0xffff, 1, sender.UIN, payload)
			outcome := server.dispatchTCPMessage(ListenerConfig{Response: mode}, fresh, "raw-gift", "127.0.0.1:18001", "192.0.2.10:40001", packet)
			assertShopPresentFailure(t, outcome)
			if !outcome.closeAfterResponse {
				t.Fatal("disposable unbound shop socket did not close after its failure ACK")
			}
			if fresh.UIN != 0 || fresh.boundUIN.Load() != 0 || fresh.liveUIN.Load() != 0 || fresh.auxiliary || !reflect.DeepEqual(fresh.Profile, game.PlayerProfile{}) {
				t.Fatal("gift denial authenticated or altered a fresh connection")
			}
		}
	}
	if afterDB := shopPresentPersistedRows(t, dbPath); afterDB != beforeDB {
		t.Fatal("malformed or unbound gift changed persistent player data")
	}
}

func TestShopPresentDisabledKeepsNormalSelfPurchaseWorking(t *testing.T) {
	server, sender, recipient, _ := shopPresentTestFixture(t)
	recipientBefore := recipient.Profile
	config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTShopType2Session: true}}
	gift := testLocalRoutedPacketWithPayload(t, game.ShopPresentCommand, 4, 0xffff, 1, sender.UIN,
		shopPresentTestPayload(sender.UIN, recipient.UIN, 90_001, game.ShopPayTypeGameMoney, 2))
	denial := server.dispatchTCPMessage(config, sender, "gift", "", "", gift)
	assertShopPresentFailure(t, denial)
	if denial.closeAfterResponse {
		t.Fatal("rejected gift disconnected the authenticated hall connection")
	}

	payload := make([]byte, 26)
	binary.BigEndian.PutUint32(payload[0:4], sender.UIN)
	binary.BigEndian.PutUint32(payload[8:12], 90_001)
	binary.BigEndian.PutUint16(payload[12:14], 2)
	binary.BigEndian.PutUint16(payload[14:16], 3)
	binary.BigEndian.PutUint32(payload[20:24], 848)
	binary.BigEndian.PutUint16(payload[24:26], 2)
	packet := testLocalRoutedPacketWithPayload(t, game.ShopBuyCommand, 4, 0xffff, 1, sender.UIN, payload)
	sender.mu.Lock()
	outcome := server.dispatchTCPMessage(config, sender, "purchase", "", "", packet)
	sender.mu.Unlock()
	inspection, err := game.InspectLocalPacket(outcome.response)
	if err != nil || inspection.Command != game.ShopBuyCommand || binary.BigEndian.Uint16(inspection.Payload[:2]) != uint16(game.ShopBuyResultSuccess) {
		t.Fatalf("self-purchase failed after gift denial: %+v, %v", outcome, err)
	}
	loaded, err := server.playerStore.Load(t.Context(), sender.UIN)
	if err != nil {
		t.Fatal(err)
	}
	item, ok := inventoryItemByID(loaded.Inventory, 20_043)
	if loaded.GameInfo.Money != 3_000 || !ok || item.NumOfItem != 10 {
		t.Fatalf("self-purchase did not debit and grant normally: money=%d, item=%+v", loaded.GameInfo.Money, item)
	}
	loadedRecipient, err := server.playerStore.Load(t.Context(), recipient.UIN)
	if err != nil || !reflect.DeepEqual(loadedRecipient, recipientBefore) {
		t.Fatal("self-purchase altered the previous gift's recipient")
	}
}
