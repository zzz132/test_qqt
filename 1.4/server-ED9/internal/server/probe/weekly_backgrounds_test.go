package probe

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// Use an explicit synthetic five-percent item to exercise the combined cap.
// Version 1.4 deliberately disables rewards on the old shop item 3913; using
// its ID here would test that retirement instead of the equipment-group cap.
const weeklyBackgroundCapFixtureBubble uint32 = 55000

// weeklyBackgroundInstalledEntries mirrors the patched Python 2.3 itemCFG rows
// (the two definitions stay) plus the original bg7/bg9 items that keep both
// their own item row and their own shop row in 1.4.
func weeklyBackgroundInstalledEntries(t *testing.T) (shopcatalog.WeeklyBackgroundOptions, []itemcatalog.RegistryEntry, []itemcatalog.CommodityEntry, []itemcatalog.Entry) {
	t.Helper()
	options := shopcatalog.MustLoadWeeklyBackgroundOptions()
	items := make([]itemcatalog.RegistryEntry, 0, 2*len(options.Items))
	commodities := make([]itemcatalog.CommodityEntry, 0, len(options.Items))
	effects := make([]itemcatalog.Entry, 0, 2*len(options.Items)+2)
	for _, item := range options.Items {
		items = append(items,
			itemcatalog.RegistryEntry{ItemID: item.SourceItemID, Category: item.Category, ResourceID: item.ResourceID,
				Name: item.SourceName, Description: "原始背景，可装饰自己的背景。"},
			itemcatalog.RegistryEntry{ItemID: item.ItemID, Category: item.Category, ResourceID: item.ResourceID,
				Name: item.Name, Description: item.Description},
		)
		commodities = append(commodities,
			itemcatalog.CommodityEntry{CommodityID: item.SourceItemID, Category: item.Category, ResourceID: item.ResourceID,
				Name: item.SourceName, Description: "原始背景"},
		)
		effects = append(effects,
			itemcatalog.Entry{ID: item.ItemID, RegistryCategory: item.Category, Name: item.Name, Description: item.Description},
		)
	}
	effects = append(effects,
		itemcatalog.Entry{ID: weeklyBackgroundCapFixtureBubble, RegistryCategory: "bomb",
			Name: "测试5%糖泡", Description: "携带此道具，所获积分增加5%，所获勇气增加5%。"},
		// VIP stock card: an independent account layer, never part of the
		// equipment/background cap.
		itemcatalog.Entry{ID: 121, RegistryCategory: "card", Name: "VIP卡",
			Description: "拥有此卡在QQ堂游戏中。获胜奖励积分加倍。"},
	)
	return options, items, commodities, effects
}

func TestWeeklyBackgroundOffersStayClosedWhileOwnedCopiesKeepTheirBonus(t *testing.T) {
	ctx := context.Background()
	options, registryItems, commodities, effectEntries := weeklyBackgroundInstalledEntries(t)
	basic, full := options.Items[0], options.Items[1]
	if basic.PointsPercent != 15 || full.PointsPercent != 20 {
		t.Fatalf("reviewed percents changed: %+v", options.Items)
	}
	catalog, err := shopcatalog.NewCatalog(848, registryItems, commodities, shopcatalog.DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	equipmentCatalog, err := equipment.NewCatalog(effectEntries)
	if err != nil {
		t.Fatal(err)
	}
	itemEffects := itemeffect.NewCatalog(itemeffect.Discover(effectEntries))
	path := filepath.Join(t.TempDir(), "weekly-backgrounds.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1_000_321
	seed := game.DefaultPlayerProfile()
	seed.Inventory = nil
	seed.GameInfo.Money = 1_000_000
	if err = store.Save(ctx, uin, seed); err != nil {
		t.Fatal(err)
	}
	service, err := application.NewPlayerService(store, equipmentCatalog)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, shopCatalog: catalog, equipmentCatalog: equipmentCatalog,
		itemEffectCatalog: itemEffects, playerService: service}
	session := &connectionSession{UIN: uin, Profile: seed}
	purchase := func(commodityID, clientTime uint32) (game.ShopBuyResponse, string) {
		t.Helper()
		response, outcome, err := settleShopPurchaseUnderConnectionLock(t, server, session, game.ShopBuyRequest{
			UIN: uin, ClientTime: clientTime, CommodityID: commodityID,
			DealType: game.ShopDealTypePurchase, PayType: game.ShopPayTypeGameMoney,
		})
		if err != nil {
			t.Fatalf("purchase commodity %d at %d: %v", commodityID, clientTime, err)
		}
		return response, outcome
	}
	equip := func(itemID uint16, slot equipment.Slot, enabled bool) {
		t.Helper()
		if err := service.ApplyEquipmentChanges(ctx, uin, []equipment.Change{{ItemID: itemID, RoleID: 7, Slot: slot, Equipped: enabled}}); err != nil {
			t.Fatalf("equip %d: %v", itemID, err)
		}
	}
	worn := func(profile game.PlayerProfile) uint32 {
		t.Helper()
		return server.equipmentRewardPercent(profile, 7, itemeffect.KindPointsPercent, itemeffect.TriggerCompetitiveSettlement)
	}
	courage := func(profile game.PlayerProfile) uint32 {
		t.Helper()
		return server.equipmentRewardPercent(profile, 7, itemeffect.KindCouragePercent, itemeffect.TriggerAdventureSettlement)
	}

	// 1) 1.4 closed both offers. A legacy client request for either commodity
	// must be rejected without touching the wallet or the inventory, exactly
	// like the delisted blast waves.
	for _, reviewed := range options.Items {
		response, outcome := purchase(reviewed.CommodityID, 1_000)
		if response.ResultID != game.ShopBuyResultFailed || outcome != "unknown_commodity" {
			t.Fatalf("retired weekly background %d purchase = %+v outcome=%s", reviewed.ItemID, response, outcome)
		}
	}
	rejectedState, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if rejectedState.GameInfo.Money != 1_000_000 {
		t.Fatalf("rejected purchase debited money: %d", rejectedState.GameInfo.Money)
	}
	for _, visible := range rejectedState.Inventory {
		if uint32(visible.ItemID) == basic.ItemID || uint32(visible.ItemID) == full.ItemID {
			t.Fatalf("rejected purchase granted item %d: %+v", visible.ItemID, visible)
		}
	}

	// 2) Copies bought before the retirement keep their durable seven-day
	// term. Seed them through the same purchase store path a sale used.
	for _, owned := range []struct {
		itemID uint32
		price  uint32
	}{{basic.ItemID, basic.SugarPrice}, {full.ItemID, full.SugarPrice}} {
		item := game.NewPermanentItemInfo(uint16(owned.itemID), 1)
		item.AvailPeriod = options.RentalSeconds()
		if _, err = store.PurchaseInventoryItem(ctx, uin, item, owned.price, false); err != nil {
			t.Fatalf("seed owned weekly background %d: %v", owned.itemID, err)
		}
	}
	ownedBasic, found, err := store.InventoryItem(ctx, uin, uint16(basic.ItemID))
	if err != nil || !found || ownedBasic.NumOfItem != 1 || ownedBasic.AvailPeriod != options.RentalSeconds() || ownedBasic.BuyTime == 0 {
		t.Fatalf("owned basic rental = %+v found=%t err=%v", ownedBasic, found, err)
	}
	if ownedBasic.ExpiredAt(time.Now()) {
		t.Fatal("fresh weekly rental is already expired")
	}

	// 3) The owned 15% background still equips and contributes to the reviewed
	// 20% points/courage equipment cap.
	equip(uint16(basic.ItemID), equipment.SlotBackground, true)
	loaded, err := service.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if percent := worn(loaded); percent != 15 {
		t.Fatalf("worn basic background percent = %d", percent)
	}
	if effects := server.applyCompetitiveItemPointEffects(loaded, 7, game.GameResultWin, 100); effects.FinalPoints != 115 || effects.EquipmentPercent != 15 {
		t.Fatalf("competitive points with basic background = %+v", effects)
	}
	if percent := courage(loaded); percent != 15 {
		t.Fatalf("adventure courage with basic background = %d", percent)
	}
	if err = store.SetInventoryItem(ctx, uin, game.NewPermanentItemInfo(uint16(weeklyBackgroundCapFixtureBubble), 1)); err != nil {
		t.Fatal(err)
	}
	equip(uint16(weeklyBackgroundCapFixtureBubble), equipment.SlotBubble, true)
	loaded, err = service.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if percent := worn(loaded); percent != 20 {
		t.Fatalf("15%% background plus 5%% equipment = %d, want 20", percent)
	}
	if percent := courage(loaded); percent != 20 {
		t.Fatalf("15%% background plus 5%% equipment courage = %d, want 20", percent)
	}
	if effects := server.applyCompetitiveItemPointEffects(loaded, 7, game.GameResultWin, 100); effects.FinalPoints != 120 {
		t.Fatalf("capped competitive points = %+v", effects)
	}
	// The separate layers above the cap are untouched: the VIP card's
	// independent win multiplier still doubles the already-capped result.
	vipProfile := loaded
	vipProfile.Inventory = append(append([]game.ItemInfo(nil), loaded.Inventory...), game.NewPermanentItemInfo(121, 1))
	if effects := server.applyCompetitiveItemPointEffects(vipProfile, 7, game.GameResultWin, 100); effects.FinalPoints != 240 {
		t.Fatalf("independent layers were folded into the equipment cap: %+v", effects)
	}

	// 4) Restart: the owned rentals and their loadout survive SQLite reopen
	// even though no shop offer exists any more.
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	service, err = application.NewPlayerService(store, equipmentCatalog)
	if err != nil {
		t.Fatal(err)
	}
	server = &Server{playerStore: store, shopCatalog: catalog, equipmentCatalog: equipmentCatalog,
		itemEffectCatalog: itemEffects, playerService: service}
	session = &connectionSession{UIN: uin, Profile: game.DefaultPlayerProfile()}
	loaded, err = service.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.GameInfo.Money != 620_000 || worn(loaded) != 20 {
		t.Fatalf("restart projection = money:%d percent:%d", loaded.GameInfo.Money, worn(loaded))
	}

	// 5) Simulate the passage of the full seven days: the rental disappears
	// from the client projection, its loadout stops applying and its bonus is 0.
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	expireWeeklyRental(t, path, uint16(basic.ItemID))
	store, err = persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	service, err = application.NewPlayerService(store, equipmentCatalog)
	if err != nil {
		t.Fatal(err)
	}
	server = &Server{playerStore: store, shopCatalog: catalog, equipmentCatalog: equipmentCatalog,
		itemEffectCatalog: itemEffects, playerService: service}
	session = &connectionSession{UIN: uin, Profile: game.DefaultPlayerProfile()}
	// Remove the still-active 5% bubble so the expired rental is the only
	// remaining candidate; its stale loadout row must be filtered on load.
	equip(uint16(weeklyBackgroundCapFixtureBubble), equipment.SlotBubble, false)
	loaded, err = service.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, visible := range loaded.Inventory {
		if visible.ItemID == uint16(basic.ItemID) {
			t.Fatalf("expired rental is still projected: %+v", visible)
		}
	}
	if percent := worn(loaded); percent != 0 {
		t.Fatalf("expired background still contributes: percent=%d", percent)
	}
	if effects := server.applyCompetitiveItemPointEffects(loaded, 7, game.GameResultWin, 100); effects.FinalPoints != 100 {
		t.Fatalf("expired background changed the award: %+v", effects)
	}
	assignments, err := store.LoadEquipment(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, assignment := range assignments {
		if assignment.ItemID == uint16(basic.ItemID) {
			t.Fatalf("expired rental remains equipped: %+v", assignment)
		}
	}
	durable := weeklyRentalRow(t, path, uint16(basic.ItemID))
	if durable.NumOfItem != 1 {
		t.Fatalf("expired rental row was deleted instead of kept: %+v", durable)
	}
	if durable.ActiveAt(time.Now()) {
		t.Fatalf("expired rental still reports ActiveAt: %+v", durable)
	}

	// 6) The still-active 20% copy works on its own after the 15% rental expired.
	equip(uint16(full.ItemID), equipment.SlotBackground, true)
	loaded, err = service.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if percent := worn(loaded); percent != 20 {
		t.Fatalf("full background percent = %d", percent)
	}
	if percent := courage(loaded); percent != 20 {
		t.Fatalf("full background courage = %d", percent)
	}
	if effects := server.applyCompetitiveItemPointEffects(loaded, 7, game.GameResultWin, 100); effects.FinalPoints != 120 {
		t.Fatalf("full background competitive points = %+v", effects)
	}
	equip(uint16(full.ItemID), equipment.SlotBackground, false)

	// 7) Renewal is no longer possible: the shop rejects the request and the
	// expired durable row must stay untouched instead of being extended.
	session = &connectionSession{UIN: uin, Profile: game.DefaultPlayerProfile()}
	beforeRenewal, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	response, outcome := purchase(basic.CommodityID, 4_000)
	if response.ResultID != game.ShopBuyResultFailed || outcome != "unknown_commodity" {
		t.Fatalf("post-expiry renewal = %+v outcome=%s", response, outcome)
	}
	afterRenewal, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if afterRenewal.GameInfo.Money != beforeRenewal.GameInfo.Money {
		t.Fatalf("rejected renewal changed the balance: %d -> %d", beforeRenewal.GameInfo.Money, afterRenewal.GameInfo.Money)
	}
	if renewedRow := weeklyRentalRow(t, path, uint16(basic.ItemID)); renewedRow != durable {
		t.Fatalf("rejected renewal changed the durable rental: %+v", renewedRow)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
}

// expireWeeklyRental rewrites the durable purchase time after the store is
// closed, which is exactly what the wall clock does between sessions.
func expireWeeklyRental(t *testing.T, path string, itemID uint16) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	expired := uint32(time.Now().Add(-8 * 24 * time.Hour).Unix())
	result, err := db.Exec(`UPDATE player_inventory SET buy_time = ?, available_period = ? WHERE item_id = ?`,
		expired, 7*24*60*60, itemID)
	if err != nil {
		t.Fatal(err)
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		t.Fatalf("expired %d weekly rentals, want 1", affected)
	}
}

// weeklyRentalRow reads the durable row without the client-facing expiry
// projection, proving that renewal can still find the expired rental.
func weeklyRentalRow(t *testing.T, path string, itemID uint16) game.ItemInfo {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var quantity, buyTime, availablePeriod int64
	if err = db.QueryRow(`SELECT quantity, buy_time, available_period FROM player_inventory WHERE item_id = ?`, itemID).
		Scan(&quantity, &buyTime, &availablePeriod); err != nil {
		t.Fatalf("read durable weekly rental %d: %v", itemID, err)
	}
	return game.ItemInfo{ItemID: itemID, NumOfItem: uint32(quantity), BuyTime: uint32(buyTime), AvailPeriod: uint32(availablePeriod)}
}

// The original TCP purchase path has no ClientTime replay cache. Repeated
// requests must remain real purchases; this guards ordinary shop behavior
// against reintroducing a store-wide suppression.
func TestOrdinaryShopPurchaseRepeatedClientTimeStillDebitsTwice(t *testing.T) {
	ctx := context.Background()
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 9001, Category: "platform", ResourceID: 9001, Name: "铁蛋", Description: "普通的平台道具"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 9001, Category: "platform", ResourceID: 9001, Name: "铁蛋", Description: "普通的平台道具"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "ordinary-shop.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_432
	profile := game.DefaultPlayerProfile()
	profile.Inventory = nil
	profile.GameInfo.Money = 2_000
	if err = store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	service, err := application.NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, shopCatalog: catalog, playerService: service}
	session := &connectionSession{UIN: uin, Profile: profile}
	request := game.ShopBuyRequest{UIN: uin, ClientTime: 7_777, CommodityID: 9001,
		DealType: game.ShopDealTypePurchase, PayType: game.ShopPayTypeGameMoney}
	for purchase := uint32(1); purchase <= 2; purchase++ {
		response, outcome, err := settleShopPurchaseUnderConnectionLock(t, server, session, request)
		if err != nil || response.ResultID != game.ShopBuyResultSuccess || response.TicketLeft != 2_000-500*purchase {
			t.Fatalf("ordinary purchase %d response=%+v outcome=%s err=%v", purchase, response, outcome, err)
		}
		if strings.Contains(outcome, "duplicate") {
			t.Fatalf("ordinary purchase %d was treated as a duplicate: %s", purchase, outcome)
		}
	}
	persisted, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	item, found := inventoryItemByID(persisted.Inventory, 9001)
	if !found || item.NumOfItem != 2 || persisted.GameInfo.Money != 1_000 {
		t.Fatalf("ordinary repeated purchase durable state = money:%d item:%+v found=%t err=%v", persisted.GameInfo.Money, item, found, err)
	}
}
