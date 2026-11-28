package probe

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
)

func lostForestEntryParty(t *testing.T) (*Server, []*connectionSession) {
	return lostForestEntryPartyWithCount(t, 2)
}

func lostForestEntryPartyWithCount(t *testing.T, count int) (*Server, []*connectionSession) {
	t.Helper()
	server, sessions, _, _ := adventurePenaltyParty(t, count)
	owner := sessions[0]
	if _, err := server.worldState().CompleteMatch(owner.UIN, 88); err != nil {
		t.Fatal(err)
	}
	server.removeAdventureBattle(88)
	for _, session := range sessions {
		session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID = 0, 0, 0
	}
	root := t.TempDir()
	assets := filepath.Join("..", "..", "..", "assets", "adventure", "lost-forest")
	for target, source := range map[string]string{
		"map/mapDesc.py": "mapDesc.rows.gbk.txt", "config/Continue.ini": "Continue.section.ini",
	} {
		data, err := os.ReadFile(filepath.Join(assets, source))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, target)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"map", "config"} {
		files, err := os.ReadDir(filepath.Join(assets, dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			data, err := os.ReadFile(filepath.Join(assets, dir, file.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(root, dir, file.Name()), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "object", "mapElem"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "object", "mapElem", "mapElem.py"), []byte("class QQTMapElem1(QQTMapElem):\n    imageID = 1\n    GridAttr = (0,)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var err error
	server.mapCatalog, err = mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	server.adventureRules, err = mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = server.updateSessionRoomSettings(owner, 1800, 2, 13); err != nil {
		t.Fatal(err)
	}
	for _, peer := range sessions[1:] {
		if _, err = server.worldState().SetReady(peer.UIN, true); err != nil {
			t.Fatal(err)
		}
	}
	return server, sessions
}

func TestLostForestEntryChargesOnlyOwnerOnceAndKeepsRoute(t *testing.T) {
	server, sessions := lostForestEntryParty(t)
	owner, peer := sessions[0], sessions[1]
	if err := server.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(473, 2)); err != nil {
		t.Fatal(err)
	}
	if err := server.playerStore.SetInventoryItem(t.Context(), peer.UIN, game.NewPermanentItemInfo(473, 1)); err != nil {
		t.Fatal(err)
	}
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil)
	prepared, err := server.prepareAdventureRoomMatchStart(owner, request)
	if err != nil {
		t.Fatal(err)
	}
	if owner.CurrentMapID != 1800 || len(prepared.bossSummonRefreshes) != 1 {
		t.Fatalf("start/refresh=%+v owner=%+v", prepared.bossSummonRefreshes, owner)
	}
	item, found, err := server.playerStore.InventoryItem(t.Context(), owner.UIN, 473)
	if err != nil || !found || item.NumOfItem != 1 {
		t.Fatalf("owner debit=%+v %v", item, err)
	}
	item, found, err = server.playerStore.InventoryItem(t.Context(), peer.UIN, 473)
	if err != nil || !found || item.NumOfItem != 1 {
		t.Fatal("peer feather was consumed")
	}
	refreshByUIN := make(map[uint32]uint32)
	for _, refresh := range prepared.bossSummonRefreshes {
		if refresh.CommodityID != uint32(lostForestFeatherItemID) {
			t.Fatalf("wrong item refresh: %+v", refresh)
		}
		refreshByUIN[refresh.UIN] = refresh.Item.NumOfItem
	}
	if value, ok := refreshByUIN[owner.UIN]; !ok || value != 1 {
		t.Fatalf("owner refresh: %v", refreshByUIN)
	}
	if _, ok := refreshByUIN[peer.UIN]; ok {
		t.Fatalf("peer refresh: %v", refreshByUIN)
	}
	room, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	if err = server.validateSessionRoomStart(owner, room); err == nil {
		t.Fatal("duplicate start admitted")
	}
	for id := uint32(1800); id < 1804; id++ {
		next, ok := server.mapCatalog.Next(id)
		if !ok || next.ID != id+1 || next.SequenceID != 13 {
			t.Fatalf("route jumps away from forest: %+v", next)
		}
	}
	if _, ok := server.mapCatalog.Next(1804); ok {
		t.Fatal("forest final stage linked to snow")
	}
}

func TestLostForestMissingFeatherOrFailedStartDoesNotDebit(t *testing.T) {
	for _, notReady := range []bool{false, true} {
		server, sessions := lostForestEntryParty(t)
		owner, peer := sessions[0], sessions[1]
		if err := server.playerStore.SetInventoryItem(t.Context(), peer.UIN, game.NewPermanentItemInfo(473, 3)); err != nil {
			t.Fatal(err)
		}
		if notReady {
			if err := server.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(473, 1)); err != nil {
				t.Fatal(err)
			}
			if _, err := server.worldState().SetReady(peer.UIN, false); err != nil {
				t.Fatal(err)
			}
		}
		request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil)
		_, err := server.prepareAdventureRoomMatchStart(owner, request)
		if err == nil {
			t.Fatal("invalid start admitted")
		}
		if !notReady && (!errors.Is(err, errLostForestFeatherRequired) || classifyStartGameRejection(err).ResultID != game.StartGameResultItemRequired) {
			t.Fatal(err)
		}
		item, _, err := server.playerStore.InventoryItem(t.Context(), peer.UIN, 473)
		if err != nil || item.NumOfItem != 3 {
			t.Fatal("failed entry consumed peer feather")
		}
		if notReady {
			item, _, err = server.playerStore.InventoryItem(t.Context(), owner.UIN, 473)
			if err != nil || item.NumOfItem != 1 {
				t.Fatal("failed start consumed owner feather")
			}
		}
		if owner.CurrentGameID != 0 {
			t.Fatal("failed entry left active game")
		}
		if refresh, err := server.consumeAdventureEntry(owner, 1649, nil); err != nil || len(refresh) != 0 {
			t.Fatal("snow route charges a feather")
		}
	}
}
