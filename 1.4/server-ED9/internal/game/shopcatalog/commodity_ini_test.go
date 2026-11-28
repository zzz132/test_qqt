package shopcatalog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petplan"
)

func TestBossCardPublishesOneSugarPermanentOfferWithoutChangingAdventureCard(t *testing.T) {
	// Both cards reuse resource 99. Their canonical identity must remain distinct.
	items := []itemcatalog.RegistryEntry{
		{ItemID: 99, Category: "item", ResourceID: 99, Name: "单人探险卡"},
		{ItemID: 30098, Category: "item", ResourceID: 99, Name: "单人BOSS卡"},
	}
	commodities := []itemcatalog.CommodityEntry{
		{CommodityID: 99, Category: "item", ResourceID: 99, Name: "单人探险卡[1日"},
	}
	catalog, err := NewCatalog(848, items, commodities, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	boss, found := catalog.Lookup(30098)
	if !found || boss.ItemID != 30098 || boss.SugarPrice != 1 || boss.Quantity != 1 || boss.AvailablePeriod != 0 {
		t.Fatalf("Boss-card product = %+v, found=%t", boss, found)
	}
	adventure, found := catalog.Lookup(99)
	if !found || adventure.ItemID != 99 || adventure.SugarPrice != 1000 {
		t.Fatalf("adventure card changed: %+v, found=%t", adventure, found)
	}
	data, summary, err := BuildCommodityINI(848, items, commodities)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := transform.String(simplifiedchinese.GBK.NewDecoder(), string(data))
	if err != nil {
		t.Fatal(err)
	}
	var bossRow string
	for _, row := range strings.Split(decoded, "[COMMODITY.") {
		if strings.Contains(row, "COMMODITYID = 30098\r") {
			if bossRow != "" {
				t.Fatal("Boss card published twice")
			}
			bossRow = row
		}
	}
	if summary.CommodityCount != 2 || !strings.Contains(bossRow, "QQTANGPRICE = 1\r") ||
		!strings.Contains(bossRow, "ITEM.1.ID = 30098\rITEM.1.NUM = 1\rITEM.1.AVAILPERIOD = 0\r") {
		t.Fatalf("client catalog does not match server offer: %+v / %s", summary, bossRow)
	}
}

func TestBuildCommodityINIUsesCanonicalItemIDAndPackedType(t *testing.T) {
	items := []itemcatalog.RegistryEntry{{ItemID: 2067, Category: "cladorn", ResourceID: 187, Name: "中山装"}}
	commodities := []itemcatalog.CommodityEntry{{CommodityID: 912067, Category: "cladorn", ResourceID: 187, Name: "中山装[30天]"}}
	data, summary, err := BuildCommodityINI(848, items, commodities)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "\n") {
		t.Fatal("Commodity.ini must use the legacy client's CR-only record separator")
	}
	if !strings.Contains(string(data), "\r") {
		t.Fatal("Commodity.ini contains no CR record separators")
	}
	decoded, _, err := transform.String(simplifiedchinese.GBK.NewDecoder(), string(data))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"version = 848", "COMMODITYCOUNT = 1", "[COMMODITY.1]", "COMMODITYID = 912067",
		"COMMODITYNAME = 中山装[180天", "COMMODITYTYPE = 1028", "QPRICE = 10", "QQPOINTPRICE = 10", "QQTANGPRICE = 1000",
		"ITEM.1.ID = 2067", "ITEM.1.NUM = 1", "ITEM.1.AVAILPERIOD = 180",
		"[comment]", "count = 4", "[comment.1]", "item.1 = 912067",
	} {
		if !strings.Contains(decoded, want) {
			t.Fatalf("Commodity.ini does not contain %q:\n%s", want, decoded)
		}
	}
	if summary.CommodityCount != 1 || summary.ItemCount != 1 || summary.Version != 848 {
		t.Fatalf("summary = %+v", summary)
	}
}

func TestValidateCommodityINIRejectsAStalePublishedFile(t *testing.T) {
	items := []itemcatalog.RegistryEntry{{ItemID: 2067, Category: "cladorn", ResourceID: 187, Name: "中山装"}}
	commodities := []itemcatalog.CommodityEntry{{CommodityID: 912067, Category: "cladorn", ResourceID: 187, Name: "中山装[30天]"}}
	data, _, err := BuildCommodityINIWithLimit(848, items, commodities, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Commodity.ini")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCommodityINI(path, 848, items, commodities, DefaultCommodityLimit); err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCommodityINI(path, 848, items, commodities, DefaultCommodityLimit); err == nil || !strings.Contains(err.Error(), "does not match published catalog") {
		t.Fatalf("stale catalog validation error = %v", err)
	}
}

func TestBuildCommodityINIRejectsAmbiguousResource(t *testing.T) {
	items := []itemcatalog.RegistryEntry{
		{ItemID: 1, Category: "cap", ResourceID: 3},
		{ItemID: 2, Category: "cap", ResourceID: 3},
	}
	_, _, err := BuildCommodityINI(848, items, []itemcatalog.CommodityEntry{{CommodityID: 9, Category: "cap", ResourceID: 3}})
	if err == nil || !strings.Contains(err.Error(), "maps to 2 canonical items") {
		t.Fatalf("error = %v", err)
	}
}

func TestCatalogMatchesPublishedCommodityRows(t *testing.T) {
	items := []itemcatalog.RegistryEntry{
		{ItemID: 2067, Category: "cladorn", ResourceID: 187, Name: "中山装"},
		{ItemID: 20043, Category: "bomb", ResourceID: 15, Name: "测试泡泡"},
	}
	commodities := []itemcatalog.CommodityEntry{
		{CommodityID: 912067, Category: "cladorn", ResourceID: 187, Name: "中山装[30天]"},
		{CommodityID: 920043, Category: "bomb", ResourceID: 15, Name: "测试泡泡"},
	}
	catalog, err := NewCatalog(848, items, commodities, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	product, ok := catalog.Lookup(912067)
	if !ok || product.ItemID != 2067 || product.Type != 0x0404 || product.SugarPrice != 1000 || catalog.Version() != 848 {
		t.Fatalf("product/catalog = %+v, found=%v, version=%d", product, ok, catalog.Version())
	}
	if len(catalog.Products()) != 2 {
		t.Fatalf("products = %d", len(catalog.Products()))
	}
	if product.AvailablePeriod != CosmeticPurchasePeriodSeconds || product.Name != "中山装[180天" {
		t.Fatalf("cosmetic purchase duration = %+v", product)
	}
}

func TestCosmeticDurationLeavesPetAndQuantityConsumablesPermanent(t *testing.T) {
	for _, fixture := range []struct {
		itemID   uint32
		category string
		quantity uint32
		want     uint32
	}{
		{1, "bomb", 1, CosmeticPurchasePeriodSeconds},
		{1, "huanying", 1, CosmeticPurchasePeriodSeconds},
		{1, "footprint", 1, CosmeticPurchasePeriodSeconds},
		{1, "bg", 1, CosmeticPurchasePeriodSeconds},
		{1, "cladorn", 1, CosmeticPurchasePeriodSeconds},
		{9021, "card", 1, 0}, // wedding ring equipment
		{9026, "card", 1, 0},
		{1, "bomb", 100, 0}, // quantity-style bubble pack, not a rented appearance
		{1, "petcard", 1, 0},
		{1, "skill", 1, 0},
		{1, "food", 25, 0},
		{1, "item", 100, 0},
	} {
		if got := cosmeticPurchasePeriod(fixture.itemID, fixture.category, fixture.quantity); got != fixture.want {
			t.Errorf("%d/%s x%d period = %d, want %d", fixture.itemID, fixture.category, fixture.quantity, got, fixture.want)
		}
	}
	if got := displayNameForPurchasePeriod("福袋糖泡[1月", CosmeticPurchasePeriodSeconds); got != "福袋糖泡[180天" {
		t.Fatalf("old rental name = %q", got)
	}
}

func TestWeddingRingsArePublishedAsPermanentEquipment(t *testing.T) {
	items := []itemcatalog.RegistryEntry{{ItemID: 9021, Category: "card", ResourceID: 21, Name: "水晶戒指"}}
	commodities := []itemcatalog.CommodityEntry{{CommodityID: 9021, Category: "card", ResourceID: 21, Name: "水晶戒指"}}
	catalog, err := NewCatalog(849, items, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	product, found := catalog.Lookup(9021)
	if !found || product.AvailablePeriod != 0 || product.Name != "水晶戒指" || product.SugarPrice != 80000 {
		t.Fatalf("wedding ring offer = %+v, found=%t", product, found)
	}
	data, _, err := BuildCommodityINI(849, items, commodities)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := transform.String(simplifiedchinese.GBK.NewDecoder(), string(data))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(decoded, "COMMODITYNAME = 水晶戒指\r") || !strings.Contains(decoded, "ITEM.1.ID = 9021\rITEM.1.NUM = 1\rITEM.1.AVAILPERIOD = 0\r") {
		t.Fatalf("published ring offer has no 180-day period:\n%s", decoded)
	}
}

func TestCommodityBundleQuantityMatchesPublishedINIAndSettlementCatalog(t *testing.T) {
	items := []itemcatalog.RegistryEntry{{ItemID: 20043, Category: "bomb", ResourceID: 20043, Name: "测试泡泡"}}
	commodities := []itemcatalog.CommodityEntry{{CommodityID: 20043, Category: "bomb", ResourceID: 20043, Name: "测试泡泡[100个"}}
	data, _, err := BuildCommodityINI(848, items, commodities)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := transform.String(simplifiedchinese.GBK.NewDecoder(), string(data))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(decoded, "ITEM.1.NUM = 100") {
		t.Fatalf("published bundle quantity missing:\n%s", decoded)
	}
	catalog, err := NewCatalog(848, items, commodities, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	product, found := catalog.Lookup(20043)
	if !found || product.Quantity != 100 {
		t.Fatalf("bundle product = %+v, found=%t", product, found)
	}
	if got := commodityBundleQuantity("10格宠物栏"); got != 1 {
		t.Fatalf("ordinary numeric product name quantity = %d, want 1", got)
	}
}

func TestDefaultCommodityLimitKeepsCompleteRegistry(t *testing.T) {
	if DefaultCommodityLimit != 0 {
		t.Fatalf("default commodity limit = %d, want unlimited", DefaultCommodityLimit)
	}
	rows := make([]Row, 0, 1200)
	for index := 0; index < 400; index++ {
		for categoryOffset, category := range []string{"cap", "item", "petcard"} {
			rows = append(rows, Row{Commodity: itemcatalog.CommodityEntry{
				CommodityID: uint32(categoryOffset*10000 + index + 1),
				Category:    category,
			}})
		}
	}
	selected := selectEvenlyByCategory(rows, DefaultCommodityLimit)
	if len(selected) != len(rows) {
		t.Fatalf("selected rows = %d, want complete registry %d", len(selected), len(rows))
	}
}

func TestStorefrontPolicyUsesReviewedPricesAndDelistsBossDrops(t *testing.T) {
	type fixture struct {
		id       uint32
		category string
		name     string
	}
	fixtures := []fixture{
		{460, "platform", "藏宝图[3个"},
		{450, "platform", "藏宝图碎片"},
		{1077, "platform", "盟约书"},
		{9001, "platform", "铁蛋"},
		{9003, "platform", "金蛋"},
		{9011, "platform", "铁锤"},
		{9012, "platform", "银锤"},
		{9013, "platform", "金锤"},
		{451, "platform", "BOSS掉落材料"},
		{28047, "petcard", "圣诞老人宠物卡"},
		{999, "bomb", "普通商品[5个"},
	}
	items := make([]itemcatalog.RegistryEntry, 0, len(fixtures))
	commodities := make([]itemcatalog.CommodityEntry, 0, len(fixtures))
	for _, fixture := range fixtures {
		items = append(items, itemcatalog.RegistryEntry{
			ItemID: fixture.id, Category: fixture.category, ResourceID: fixture.id, Name: fixture.name,
		})
		commodities = append(commodities, itemcatalog.CommodityEntry{
			CommodityID: fixture.id, Category: fixture.category, ResourceID: fixture.id, Name: fixture.name,
		})
	}
	catalog, err := NewCatalog(848, items, commodities, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []uint32{451, 28047} {
		if _, found := catalog.Lookup(hidden); found {
			t.Fatalf("Boss drop %d remains purchasable", hidden)
		}
	}
	want := map[uint32]struct {
		name     string
		quantity uint32
		price    uint32
	}{
		460:  {"藏宝图", 1, 1000},
		450:  {"藏宝图碎片", 1, 350},
		1077: {"盟约书", 1, 200},
		9001: {"铁蛋", 1, 500},
		9003: {"金蛋", 1, 2500},
		9011: {"铁锤", 1, 400},
		9012: {"银锤", 1, 750},
		9013: {"金锤", 1, 1500},
		999:  {"普通商品[5个", 5, 1000},
	}
	for id, expected := range want {
		product, found := catalog.Lookup(id)
		if !found || product.Name != expected.name || product.Quantity != expected.quantity || product.SugarPrice != expected.price {
			t.Fatalf("product %d = %+v, found=%t, want name=%q quantity=%d price=%d", id, product, found, expected.name, expected.quantity, expected.price)
		}
	}
	data, summary, err := BuildCommodityINI(848, items, commodities)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := transform.String(simplifiedchinese.GBK.NewDecoder(), string(data))
	if err != nil {
		t.Fatal(err)
	}
	if summary.CommodityCount != len(want) || strings.Contains(decoded, "COMMODITYID = 451\r") || strings.Contains(decoded, "COMMODITYID = 28047\r") {
		t.Fatalf("published storefront summary=%+v contains hidden Boss drops:\n%s", summary, decoded)
	}
	for _, text := range []string{
		"COMMODITYNAME = 藏宝图\r", "QQTANGPRICE = 350\r", "QQTANGPRICE = 200\r", "QQTANGPRICE = 500\r",
		"QQTANGPRICE = 2500\r", "QQTANGPRICE = 400\r", "QQTANGPRICE = 750\r", "QQTANGPRICE = 1500\r",
		"ITEM.1.ID = 460\rITEM.1.NUM = 1\r",
	} {
		if !strings.Contains(decoded, text) {
			t.Fatalf("published storefront does not contain %q:\n%s", text, decoded)
		}
	}
}

func TestExplicitStorefrontOffersMatchReviewedPricing(t *testing.T) {
	want := map[uint32]storefrontPolicy{
		450:    {Available: true, DisplayName: "藏宝图碎片", Quantity: 1, SugarPrice: 350},
		2235:   {Available: true, DisplayName: "超级盟约书", Quantity: 1, SugarPrice: 16000},
		100294: {Available: true, DisplayName: "小喇叭[20个", Quantity: 20, SugarPrice: 50000},
		200294: {Available: true, DisplayName: "小喇叭[100个", Quantity: 100, SugarPrice: 200000},
		20051:  {Available: true, DisplayName: "赤水晶", Quantity: 1, SugarPrice: 200},
		120057: {Available: true, DisplayName: "紫水晶[5个", Quantity: 5, SugarPrice: 5400},
		4052:   {Available: true, DisplayName: "糖泡天书[1日", Quantity: 1, SugarPrice: 600},
		104061: {Available: true, DisplayName: "甜蜜爱情卡[7日", Quantity: 1, SugarPrice: 10000},
		9026:   {Available: true, DisplayName: "永恒爱神之戒", Quantity: 1, SugarPrice: 52000},
		26001:  {Available: true, DisplayName: "宠物体力药水[5个", Quantity: 5, SugarPrice: 3500},
		126010: {Available: true, DisplayName: "榛子仁巧克力[10个", Quantity: 10, SugarPrice: 200000},
		601800: {Available: true, DisplayName: "酷比宝石", Quantity: 1, SugarPrice: 10},
		301800: {Available: true, DisplayName: "酷比宝石[2000个", Quantity: 2000, SugarPrice: 8000},
		99:     {Available: true, DisplayName: "单人探险卡[1日", Quantity: 1, SugarPrice: 1000},
		473:    {Available: true, DisplayName: "精灵之羽", Quantity: 1, SugarPrice: 1000},
		477:    {Available: true, DisplayName: "时空之沙[4个", Quantity: 4, SugarPrice: 1000},
	}
	for id, expected := range want {
		if actual, found := explicitCommodityOffers[id]; !found || actual != expected {
			t.Fatalf("explicit offer %d = %+v, found=%t, want %+v", id, actual, found, expected)
		}
	}
}

func TestReviewedCategoriesAreClosedAndPetSkillsUseTenthPriceBase(t *testing.T) {
	for _, fixture := range []struct {
		itemID      uint32
		commodityID uint32
		category    string
		available   bool
		price       uint32
	}{
		{403, 403, "platform", false, 0},    // 未保留的功能道具
		{30121, 121, "card", true, 1000},    // VIP 1日卡需在仓库使用
		{30122, 100121, "card", true, 5000}, // VIP 7日卡需在仓库使用
		{1800, 201800, "kubi", false, 0},    // 1000 个宝石档已删除
		{26001, 26001, "food", true, 3500},  // 宠物食品已按工单定价
		{20043, 20043, "item", true, 3000},  // 大体力药水单瓶
		{100099, 100099, "item", false, 0},  // 七日单人卡档位已删除
		{100477, 100477, "item", false, 0},  // 20 个时空之沙档位已删除
		{120050, 120050, "item", false, 0},  // 60 个医疗包档位已删除
		{20044, 20044, "item", true, 10000}, // 小体力药水500瓶
		{99, 99, "item", true, 1000},        // 单人探险卡一日保留
		{473, 473, "item", true, 1000},      // 精灵之羽保留
		{477, 477, "item", true, 1000},      // 时空之沙 4 个保留
		{20050, 20050, "item", true, 250},   // 医疗包单个
		{20058, 20058, "item", true, 3000},  // 其余探险消耗品单个
		{20064, 20064, "item", true, 3000},
		{27001, 27001, "skill", true, 500}, // 最终糖币售价5000，统一加价仅计算一次
		{27080, 27080, "skill", true, 500},
	} {
		policy := storefrontPolicyFor(fixture.itemID, fixture.commodityID, fixture.category, "legacy")
		if policy.Available != fixture.available || policy.SugarPrice != fixture.price {
			t.Fatalf("policy %+v = %+v, want available=%t price=%d", fixture, policy, fixture.available, fixture.price)
		}
	}
}

func TestSingleCrystalAndSingleKubiOffersAreAddedToBothCatalogs(t *testing.T) {
	items := []itemcatalog.RegistryEntry{
		{ItemID: 20051, Category: "forge", ResourceID: 1, Name: "赤水晶"},
		{ItemID: 1800, Category: "kubi", ResourceID: 1, Name: "酷比宝石"},
	}
	catalog, err := NewCatalog(848, items, nil, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	for id, expected := range map[uint32]struct {
		item            uint16
		quantity, price uint32
	}{
		20051:  {20051, 1, 200},
		601800: {1800, 1, 10},
	} {
		product, found := catalog.Lookup(id)
		if !found || product.ItemID != expected.item || product.Quantity != expected.quantity || product.SugarPrice != expected.price {
			t.Fatalf("local offer %d = %+v, found=%t", id, product, found)
		}
	}
}

func TestProductionRegistryMatchesShopWorkOrder(t *testing.T) {
	clientRoot := filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
	itemVersion, items, err := itemcatalog.LoadItemRegistry(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	commodityVersion, commodities, err := itemcatalog.LoadCommodityRegistry(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	if itemVersion != commodityVersion {
		t.Fatalf("registry versions item=%d commodity=%d", itemVersion, commodityVersion)
	}
	catalog, err := NewCatalog(commodityVersion, items, commodities, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	if oneDay, ok := catalog.Lookup(4061); !ok || oneDay.ItemID != 4061 {
		t.Fatalf("one-day love card = %+v, found=%t", oneDay, ok)
	}
	if sevenDay, ok := catalog.Lookup(104061); !ok || sevenDay.ItemID != 4062 {
		t.Fatalf("seven-day love card = %+v, found=%t", sevenDay, ok)
	}
	for _, sample := range []struct {
		offer uint32
		item  uint16
		price uint32
	}{
		{121, uint16(VIPOneDayStockItemID), 10000},
		{100121, uint16(VIPSevenDayStockItemID), 50000},
	} {
		product, found := catalog.Lookup(sample.offer)
		if !found || product.ItemID != sample.item || product.SugarPrice != sample.price || product.AvailablePeriod != 0 {
			t.Fatalf("VIP stock offer %d = %+v, found=%t", sample.offer, product, found)
		}
	}
	counts := make(map[string]int)
	for _, product := range catalog.Products() {
		counts[product.Category]++
	}
	for category, want := range map[string]int{
		"platform": 15, "card": 13, "item": 37, "kubi": 4, "forge": 14, "food": 15, "skill": 80,
	} {
		if counts[category] != want {
			t.Fatalf("production %s offers = %d, want %d", category, counts[category], want)
		}
	}
	for _, removed := range []uint32{403, 9002, 340, 201800, 401800, 501800} {
		if product, found := catalog.Lookup(removed); found {
			t.Fatalf("removed commodity %d remains published: %+v", removed, product)
		}
	}
	adventureOffers := map[uint32]storefrontPolicy{
		99: explicitCommodityOffers[99], 473: explicitCommodityOffers[473], 477: explicitCommodityOffers[477],
	}
	for id, policy := range adventureConsumableOffers {
		adventureOffers[id] = policy
	}
	// The pinned deployment registry contains these four implemented books.
	// Keep them distinct from the consumable products they teach how to forge.
	books := map[uint32]bool{24042: true, 24052: true, 24056: true, 24057: true}
	for _, product := range catalog.Products() {
		if product.Category != "item" {
			continue
		}
		if product.CommodityID == 30098 {
			if product.ItemID != 30098 || product.SugarPrice != 1 || product.Quantity != 1 || product.AvailablePeriod != 0 {
				t.Fatalf("unexpected Boss-card offer: %+v", product)
			}
			continue
		}
		if books[product.CommodityID] {
			if uint32(product.ItemID) != product.CommodityID || product.Quantity != 1 || product.SugarPrice != 1000 || product.AvailablePeriod != 0 || product.Type != 0x0203 {
				t.Fatalf("unexpected recipe-book offer: %+v", product)
			}
			delete(books, product.CommodityID)
			continue
		}
		policy, wanted := adventureOffers[product.CommodityID]
		if !wanted || product.Quantity != policy.Quantity || product.SugarPrice != policy.SugarPrice {
			t.Fatalf("unexpected adventure offer: %+v", product)
		}
		delete(adventureOffers, product.CommodityID)
	}
	if len(adventureOffers) != 0 {
		t.Fatalf("retained adventure commodities missing: %+v", adventureOffers)
	}
	if len(books) != 0 {
		t.Fatalf("implemented registry books missing: %+v", books)
	}
	for commodityID, price := range map[uint32]uint32{
		26001: 3500, 126001: 16500, 26010: 42000, 126010: 200000,
		27001: 5000, 27080: 5000,
	} {
		product, found := catalog.Lookup(commodityID)
		if !found || product.SugarPrice != price {
			t.Fatalf("pet commodity %d = %+v, found=%t, want price=%d", commodityID, product, found, price)
		}
	}
}

func TestConfiguredCompetitiveBossDropsAreHiddenUnlessExplicitlySold(t *testing.T) {
	type reward struct {
		ItemID uint32 `json:"item_id"`
	}
	type config struct {
		Rewards map[string][]reward `json:"competitive_boss_rewards"`
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "server-directory-local-ui.json"))
	if err != nil {
		t.Fatal(err)
	}
	var configured config
	if err = json.Unmarshal(data, &configured); err != nil {
		t.Fatal(err)
	}
	if len(configured.Rewards) == 0 {
		t.Fatal("competitive Boss reward config is empty")
	}
	for boss, rewards := range configured.Rewards {
		for _, reward := range rewards {
			policy := storefrontPolicyFor(reward.ItemID, reward.ItemID, "platform", "legacy")
			_, explicit := explicitCommodityOffers[reward.ItemID]
			if policy.Available != explicit {
				t.Fatalf("Boss %s reward %d storefront available=%t, explicit offer=%t", boss, reward.ItemID, policy.Available, explicit)
			}
		}
	}
	for _, pet := range petplan.All() {
		if policy := storefrontPolicyFor(uint32(pet.CardItemID), uint32(pet.CardItemID), "petcard", pet.Name); policy.Available {
			t.Fatalf("Boss pet card %d (%s) remains purchasable", pet.CardItemID, pet.Name)
		}
	}
}

func TestAdventureConsumablesPublishExactReviewedBundles(t *testing.T) {
	wantPrices := map[uint32]uint32{
		20020: 3000, 20027: 3000, 20028: 3000, 20030: 3000, 20032: 3000,
		20033: 3000, 20034: 3000, 20035: 3000, 20036: 500, 20037: 3000,
		20038: 3000, 20039: 3000, 20040: 3000, 20042: 3000, 20043: 3000,
		20044: 10000, 20045: 1000, 20047: 6000, 20048: 3000, 20050: 250,
		20058: 3000, 20059: 3000, 20060: 3000, 20061: 3000, 20062: 3000,
		20063: 3000, 20064: 3000, 20100: 5000, 20101: 7000,
	}
	if len(adventureConsumableOffers) != len(wantPrices) {
		t.Fatalf("consumable count=%d", len(adventureConsumableOffers))
	}
	var items []itemcatalog.RegistryEntry
	for id, price := range wantPrices {
		policy := storefrontPolicyFor(id, id, "item", "legacy bundle[50个")
		quantity := uint32(1)
		if id == 20044 {
			quantity = 500
		}
		if !policy.Available || policy.Quantity != quantity || policy.SugarPrice != price {
			t.Fatalf("consumable %d=%+v, want %d for%d", id, policy, quantity, price)
		}
		items = append(items, itemcatalog.RegistryEntry{ItemID: id, Category: "item", ResourceID: id, Name: policy.DisplayName})
		if storefrontPolicyFor(id, id+100000, "item", "unreviewed bundle").Available {
			t.Fatalf("unreviewed bundle for %d published", id)
		}
	}
	// Include a stale legacy small-potion bundle row: its canonical offer is
	// rewritten to the reviewed 500-potion offer; absent consumables are added.
	commodities := []itemcatalog.CommodityEntry{{CommodityID: 20044, Category: "item", ResourceID: 20044, Name: "小体力药水[50瓶"}}
	catalog, err := NewCatalog(848, items, commodities, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	data, summary, err := BuildCommodityINI(848, items, commodities)
	if err != nil {
		t.Fatal(err)
	}
	if summary.CommodityCount != len(wantPrices) {
		t.Fatalf("published count=%d", summary.CommodityCount)
	}
	decoded, _, err := transform.String(simplifiedchinese.GBK.NewDecoder(), string(data))
	if err != nil {
		t.Fatal(err)
	}
	for id, price := range wantPrices {
		product, found := catalog.Lookup(id)
		quantity := uint32(1)
		if id == 20044 {
			quantity = 500
		}
		if !found || uint32(product.ItemID) != id || product.Quantity != quantity || product.SugarPrice != price || product.AvailablePeriod != 0 {
			t.Fatalf("catalog product %d=%+v, %t", id, product, found)
		}
		matched := false
		for _, row := range strings.Split(decoded, "[COMMODITY.") {
			if !strings.Contains(row, fmt.Sprintf("COMMODITYID = %d\r", id)) {
				continue
			}
			matched = strings.Contains(row, fmt.Sprintf("QQTANGPRICE = %d\r", price)) && strings.Contains(row, fmt.Sprintf("ITEM.1.ID = %d\rITEM.1.NUM = %d\rITEM.1.AVAILPERIOD = 0\r", id, quantity))
		}
		if !matched {
			t.Fatalf("published row %d does not match authoritative bundle", id)
		}
	}
	for id, price := range map[uint32]uint32{99: 1000, 30098: 1, 473: 1000, 477: 1000} {
		if got := storefrontPolicyFor(id, id, "item", "preserved"); !got.Available || got.SugarPrice != price {
			t.Fatalf("access/material offer changed: %d=%+v", id, got)
		}
	}
}
