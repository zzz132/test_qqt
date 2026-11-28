package probe

import (
	"encoding/binary"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/craftcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func combineBatchChatPacket(t *testing.T, uin uint32, content string) []byte {
	t.Helper()
	payload := make([]byte, game.SectionChatHeaderSize+len(content))
	binary.BigEndian.PutUint32(payload[0:4], uin)
	binary.BigEndian.PutUint32(payload[4:8], 123)
	binary.BigEndian.PutUint16(payload[8:10], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint32(payload[10:14], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(payload[14:16], uint16(len(content)))
	copy(payload[16:], content)
	return testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, uin, payload)
}

func TestCombineBatchAuthenticatedChatAndInventoryBeforeReceipt(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "batch.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	catalog, err := craftcatalog.LoadCombineJSON(filepath.Join("..", "..", "..", "data", "qqt_combine_recipes.json"))
	if err != nil {
		t.Fatal(err)
	}
	recipe := catalog.Recipes[0]
	const token = "00000000000000000000000000000001"
	content := fmt.Sprintf("/qqt combine %d 10 %s", recipe.ProductItemID, token)
	packet := combineBatchChatPacket(t, 1000001, content)
	actorSocket, clientSocket := net.Pipe()
	defer actorSocket.Close()
	defer clientSocket.Close()
	actor := newChatSession(1000001, 1, 1, 0, actorSocket, packet)
	actor.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(recipe.BookItemID, 1)}
	for _, material := range recipe.Materials {
		actor.Profile.Inventory = append(actor.Profile.Inventory, game.NewPermanentItemInfo(material.ItemID, material.Quantity*20))
	}
	if err := store.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LearnCombineRecipe(t.Context(), actor.UIN, recipe); err != nil {
		t.Fatal(err)
	}
	server := newChatTestServer(t, map[net.Conn]*connectionSession{actorSocket: actor})
	server.playerStore, server.combineCatalog = store, catalog
	for i := 0; i < 2; i++ {
		result := server.handleChatMessage(actor, "batch", packet)
		if !result.handled || result.result != "combine_batch_ok" || result.postResponse != nil {
			t.Fatalf("batch leaked to public chat or failed: %+v", result)
		}
		items, err := game.InspectLocalPacket(result.beforeResponse)
		if err != nil || items.Command != game.PlayerItemAddNotifyCommand {
			t.Fatalf("inventory must precede response: %v %+v", err, items)
		}
		notice, err := game.InspectLocalPacket(result.followUp)
		if err != nil {
			t.Fatal(err)
		}
		length := int(binary.BigEndian.Uint16(notice.Payload[4:6]))
		if string(notice.Payload[6:6+length]) != fmt.Sprintf("QQT_COMBINE|1000001|%s|ok|%d|10", token, recipe.ProductItemID) {
			t.Fatalf("wrong receipt: %q", notice.Payload)
		}
		metadata := notice.Payload[6+length:]
		if len(metadata) != 24 || binary.BigEndian.Uint32(metadata[:4]) != 0 || binary.BigEndian.Uint32(metadata[4:8]) != game.SectionChatSmallBugleIdentity {
			t.Fatal("reply lacks authenticated native receiver identity")
		}
		product, found, err := store.InventoryItem(t.Context(), actor.UIN, recipe.ProductItemID)
		if err != nil || !found || product.NumOfItem != 10 {
			t.Fatalf("duplicate debit or wrong product: %+v %v", product, err)
		}
	}
	// An unknown recipe, out-of-range count and an active match cannot debit.
	for _, command := range []string{"/qqt combine 65535 1 ", fmt.Sprintf("/qqt combine %d 1001 ", recipe.ProductItemID), fmt.Sprintf("/qqt combine %d 0 ", recipe.ProductItemID)} {
		result := server.handleChatMessage(actor, "invalid-batch", combineBatchChatPacket(t, actor.UIN, command+token))
		if result.result != "combine_batch_invalid" || len(result.beforeResponse) != 0 {
			t.Fatalf("invalid request accepted: %+v", result)
		}
	}
	actor.CurrentGameID = 7
	result := server.handleChatMessage(actor, "playing", packet)
	if result.result != "combine_batch_in_game" {
		t.Fatal(result.result)
	}
	actor.CurrentGameID = 0
	actor.Profile.MutedUntil = time.Now().Add(time.Hour).Unix()
	result = server.handleChatMessage(actor, "muted-private-craft", packet)
	if result.result != "combine_batch_ok" || result.postResponse != nil {
		t.Fatalf("muting blocked private crafting or leaked chat: %+v", result)
	}
	// A different envelope/body UIN never reaches the crafting use case.
	result = server.handleChatMessage(actor, "forged", combineBatchChatPacket(t, 1000002, content))
	if strings.HasPrefix(result.result, "combine_batch_ok") || len(result.beforeResponse) != 0 {
		t.Fatal("wrong account accepted")
	}
}
