package probe

import (
	"math"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestEquipmentRewardRequiresWornActiveRoleAndCountsEachItemOnce(t *testing.T) {
	entries := []itemcatalog.Entry{
		{ID: 55000, RegistryCategory: "bomb", Description: "所获积分增加5%"},
		{ID: 55001, RegistryCategory: "thadorn", Description: "所获积分增加1%"},
		{ID: 55002, RegistryCategory: "npack", Description: "所获勇气增加5%"},
	}
	server := &Server{itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries))}
	worn := func(id uint16, status, role byte) game.ItemInfo {
		item := game.NewPermanentItemInfo(id, 1)
		item.ItemStatus, item.ItemRoleID = status, role
		return item
	}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{
		worn(55000, game.ItemStatusActive, 7), worn(55000, game.ItemStatusActive, 7),
		worn(55001, game.ItemStatusActive, 7), worn(55001, game.ItemStatusActive, 8),
		worn(55002, game.ItemStatusActive, 7),
	}
	got := server.applyCompetitiveItemPointEffects(profile, 7, game.GameResultWin, 101)
	if got.EquipmentPercent != 6 || got.FinalPoints != 107 {
		t.Fatalf("duplicate/other-role/other-currency bonus: %+v", got)
	}
	for _, state := range []string{"available", "collected", "other-role", "role-zero", "expired", "empty"} {
		t.Run(state, func(t *testing.T) {
			item := worn(55000, game.ItemStatusActive, 7)
			switch state {
			case "available":
				item.ItemStatus = game.ItemStatusAvailable
			case "collected":
				item.ItemStatus = game.ItemStatusCollected
			case "other-role":
				item.ItemRoleID = 8
			case "role-zero":
				item.ItemRoleID = 0
			case "expired":
				item.BuyTime = uint32(time.Now().Add(-time.Hour).Unix())
				item.AvailPeriod = 1
			case "empty":
				item.NumOfItem = 0
			}
			profile.Inventory = []game.ItemInfo{item}
			if got := server.applyCompetitiveItemPointEffects(profile, 7, game.GameResultWin, 100); got.FinalPoints != 100 {
				t.Fatalf("%s awarded unworn equipment: %+v", state, got)
			}
			item.ItemID = 55002
			profile.Inventory[0] = item
			if got := server.equipmentRewardPercent(profile, 7, itemeffect.KindCouragePercent, itemeffect.TriggerAdventureSettlement); got != 0 {
				t.Fatalf("%s awarded %d%% adventure equipment", state, got)
			}
		})
	}
	for _, test := range []struct{ base, percent, want uint32 }{
		{101, 5, 106}, {0, 5, 0}, {math.MaxUint32, 5, math.MaxUint32},
		{math.MaxUint32, math.MaxUint32, math.MaxUint32},
	} {
		if got := addEquipmentRewardPercent(test.base, test.percent); got != test.want {
			t.Fatalf("%+v: %d", test, got)
		}
	}
}

func TestAdventureEquipmentDisplayMatchesCreditAndSurvivesReloadWithoutReplay(t *testing.T) {
	server, sessions, battle, path := adventurePenaltyParty(t, 2)
	entries := []itemcatalog.Entry{
		{ID: 55002, RegistryCategory: "npack", Description: "所获勇气增加5%"},
		{ID: 55000, RegistryCategory: "bomb", Description: "所获积分增加5%"},
	}
	catalog, err := equipment.NewCatalog(entries)
	if err != nil {
		t.Fatal(err)
	}
	server.equipmentCatalog = catalog
	server.itemEffectCatalog = itemeffect.NewCatalog(itemeffect.Discover(entries))
	players, err := application.NewPlayerService(server.playerStore, catalog)
	if err != nil {
		t.Fatal(err)
	}
	server.playerService = players
	owner, peer := sessions[0], sessions[1]
	owner.SelectedRoleID, peer.SelectedRoleID = 7, 7
	for _, id := range []uint16{55002, 55000} {
		if err := server.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(id, 1)); err != nil {
			t.Fatal(err)
		}
	}
	if err := players.ApplyEquipmentChanges(t.Context(), owner.UIN, []equipment.Change{
		{ItemID: 55002, RoleID: 7, Slot: equipment.SlotBackPack, Equipped: true},
		{ItemID: 55000, RoleID: 7, Slot: equipment.SlotBubble, Equipped: true},
	}); err != nil {
		t.Fatal(err)
	}
	owner.Profile, err = players.Load(t.Context(), owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	peer.Profile.Inventory = nil
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
		{PlayerID: 1, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 200}).GameResultFields()},
		{PlayerID: 2, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 200}).GameResultFields()},
	}}
	owner.Profile.PlayerID = 1
	server.applyAdventurePetCourageBonus(&data, sessions)
	want := uint32(210) * ordinaryAdventureCalendarBonus()
	if data.Results[0].TotalFieldScore() != want || data.Results[1].TotalFieldScore() != 200*ordinaryAdventureCalendarBonus() {
		t.Fatalf("wrong equipment/currency/teammate projection: %+v", data.Results)
	}
	before := owner.Profile.GameInfo
	peerBefore := peer.Profile.GameInfo
	// Every round in this fixture is a new journey with no prepared prop, so the
	// whole-party snapshot scales the ordinary doubled credit by the same 130%.
	roundCredit := adventureItemUseSnapshotFor(battle).apply(want * 2)
	peerCredit := adventureItemUseSnapshotFor(battle).apply(200 * ordinaryAdventureCalendarBonus() * 2)
	for round := uint32(0); round < 3; round++ {
		if round != 0 {
			gameID := uint32(88) + round
			if err := server.replaceAdventureBattleWithStage(gameID, 1649, 1, 1, 1, battle.Participants()); err != nil {
				t.Fatal(err)
			}
			server.projectRoomMatch(owner.RoomID, gameID, 1649)
			data = game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
				{PlayerID: 1, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 200}).GameResultFields()},
				{PlayerID: 2, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 200}).GameResultFields()},
			}}
			server.applyAdventurePetCourageBonus(&data, sessions)
			if data.Results[0].TotalFieldScore() != want || data.Results[1].TotalFieldScore() != 200*ordinaryAdventureCalendarBonus() {
				t.Fatalf("round %d lost equipment bonus without a shop visit: %+v", round+1, data.Results)
			}
		}
		members := make([]preparedAdventureRoomSettlement, 0, len(sessions))
		for _, session := range sessions {
			settlement, err := adventureSettlementForPlayer(data, session.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := server.prepareAdventureRoomSettlement(session, settlement)
			if err != nil {
				t.Fatal(err)
			}
			prepared.settlement.Reward.WholeElapsedMS = 90_000
			members = append(members, prepared)
		}
		for attempt := 0; attempt < 2; attempt++ {
			if err := server.persistAdventureRoomSettlements(members); err != nil {
				t.Fatal(err)
			}
			server.applyAdventureRoomSettlementProfiles(members, nil)
			loaded, err := server.playerStore.Load(t.Context(), owner.UIN)
			if err != nil || loaded.GameInfo.ExtPoint != before.ExtPoint+int64(round+1)*int64(roundCredit) || loaded.GameInfo.Point != before.Point {
				t.Fatalf("round %d display/credit/replay mismatch: %+v / %v, want %d courage per round", round+1, loaded.GameInfo, err, roundCredit)
			}
			if owner.Profile.GameInfo.ExtPoint != loaded.GameInfo.ExtPoint || owner.Profile.GameInfo.Point != loaded.GameInfo.Point || owner.Profile.GameInfo.Money != loaded.GameInfo.Money {
				t.Fatal("live session differs from the committed balances")
			}
			peerLoaded, err := server.playerStore.Load(t.Context(), peer.UIN)
			if err != nil || peerLoaded.GameInfo.ExtPoint != peerBefore.ExtPoint+int64(round+1)*int64(peerCredit) {
				t.Fatalf("round %d changed the unequipped teammate's courage: %+v / %v", round+1, peerLoaded.GameInfo, err)
			}
			if got := server.equipmentRewardPercent(owner.Profile, 7, itemeffect.KindCouragePercent, itemeffect.TriggerAdventureSettlement); got != 5 {
				t.Fatalf("round %d attempt %d lost worn courage equipment in the live session: %d%%", round+1, attempt+1, got)
			}
			if got := server.applyCompetitiveItemPointEffects(owner.Profile, 7, game.GameResultWin, 200); got.EquipmentPercent != 5 || got.FinalPoints != 210 {
				t.Fatalf("adventure settlement cleared competitive equipment too: %+v", got)
			}
		}
	}
	// Reopen the actual SQLite file and rebuild the client equipment view.
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reloadedPlayers, err := application.NewPlayerService(reopened, catalog)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := reloadedPlayers.Load(t.Context(), owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	if got := server.equipmentRewardPercent(reloaded, 7, itemeffect.KindCouragePercent, itemeffect.TriggerAdventureSettlement); got != 5 {
		t.Fatalf("reloaded equipment lost its bonus: %d", got)
	}
	if err := reloadedPlayers.ApplyEquipmentChanges(t.Context(), owner.UIN, []equipment.Change{
		{ItemID: 55002, RoleID: 7, Slot: equipment.SlotBackPack, Equipped: false},
	}); err != nil {
		t.Fatal(err)
	}
	reloaded, err = reloadedPlayers.Load(t.Context(), owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	if got := server.equipmentRewardPercent(reloaded, 7, itemeffect.KindCouragePercent, itemeffect.TriggerAdventureSettlement); got != 0 {
		t.Fatalf("unequipped item still granted %d%%", got)
	}
}
