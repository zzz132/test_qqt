package shopcatalog

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"qqtang/internal/game/itemcatalog"
)

var commodityBundleQuantityPattern = regexp.MustCompile(`[\[\(（]\s*([0-9]+)\s*个`)
var commodityDurationSuffixPattern = regexp.MustCompile(`[\[［（(]\s*[0-9]+\s*(?:天|日|月|年)\s*[\]］）)]?\s*$`)

const (
	LocalQPrice                   uint32 = 10
	LocalQQPointPrice             uint32 = 10
	LocalSugarPrice               uint32 = 1000
	CosmeticPurchasePeriodSeconds uint32 = 180 * 24 * 60 * 60
	VIPOneDayStockItemID          uint32 = 30121
	VIPSevenDayStockItemID        uint32 = 30122
	VIPThreeDayStockItemID        uint32 = 30123
)

// Only one-piece appearance offers are rentals. Quantity packs, pet cards,
// pet food and other consumables remain permanent account inventory items.
var cosmeticCategories = map[string]bool{
	"bomb": true, "blastwave": true, "huanying": true, "footprint": true,
	"bg": true, "frame": true, "enter": true,
	"namecard": true, "namecardbound": true,
	"thadorn": true, "cap": true, "hair": true,
	"eye": true, "mouth": true, "fpack": true,
	"npack": true, "ear": true, "cladorn": true,
}

func cosmeticPurchasePeriod(itemID uint32, category string, quantity uint32) uint32 {
	if itemID >= 9021 && itemID <= 9026 {
		return 0 // Marriage rings are permanent, including older rental offers.
	}
	if quantity == 1 && cosmeticCategories[strings.ToLower(strings.TrimSpace(category))] {
		return CosmeticPurchasePeriodSeconds
	}
	return 0
}

func displayNameForPurchasePeriod(name string, period uint32) string {
	if period == 0 {
		return name
	}
	base := strings.TrimSpace(commodityDurationSuffixPattern.ReplaceAllString(name, ""))
	return base + "[180天"
}

// Product is the server-authoritative counterpart of one Commodity.ini row.
// CommodityID identifies the storefront offer; ItemID is the canonical item
// granted to the account. They are intentionally separate types and fields.
type Product struct {
	CommodityID uint32
	ItemID      uint16
	Category    string
	Name        string
	Description string
	Type        uint16
	Quantity    uint32
	// AvailablePeriod uses durable-profile seconds, not native ITEM_INFO days. Zero means
	// the purchased inventory item is permanent; it is not a zero-day item.
	AvailablePeriod uint32
	QPrice          uint32
	QQPointPrice    uint32
	SugarPrice      uint32
}

// Catalog contains exactly the products published in the generated
// Commodity.ini, so a visible product can never be absent from settlement.
type Catalog struct {
	version  uint32
	products []Product
	byID     map[uint32]Product
}

func NewCatalog(version uint32, items []itemcatalog.RegistryEntry, commodities []itemcatalog.CommodityEntry, limit int) (*Catalog, error) {
	rows, err := buildRows(items, commodities, limit)
	if err != nil {
		return nil, err
	}
	if version == 0 {
		return nil, fmt.Errorf("commodity version must be non-zero")
	}
	products := make([]Product, 0, len(rows))
	byID := make(map[uint32]Product, len(rows))
	for _, row := range rows {
		if row.ItemID == 0 || row.ItemID > math.MaxUint16 {
			return nil, fmt.Errorf("commodity %d canonical item ID %d is outside account inventory range", row.Commodity.CommodityID, row.ItemID)
		}
		product := Product{
			CommodityID:     row.Commodity.CommodityID,
			ItemID:          uint16(row.ItemID),
			Category:        strings.ToLower(strings.TrimSpace(row.Commodity.Category)),
			Name:            row.DisplayName,
			Description:     row.Commodity.Description,
			Type:            row.Type,
			Quantity:        row.Quantity,
			AvailablePeriod: row.AvailablePeriod,
			QPrice:          row.QPrice,
			QQPointPrice:    row.QQPointPrice,
			SugarPrice:      row.SugarPrice,
		}
		products = append(products, product)
		byID[product.CommodityID] = product
	}
	return &Catalog{version: version, products: products, byID: byID}, nil
}

// commodityBundleQuantity extracts the storefront bundle count used by the
// original commodity table (for example "大体力药水[100个"). It deliberately
// requires an opening delimiter before the number, so names such as
// "10格宠物栏" and descriptions mentioning recipe requirements remain one
// purchased inventory item.
func commodityBundleQuantity(name string) uint32 {
	match := commodityBundleQuantityPattern.FindStringSubmatch(name)
	if len(match) != 2 {
		return 1
	}
	quantity, err := strconv.ParseUint(match[1], 10, 32)
	if err != nil || quantity == 0 {
		return 1
	}
	return uint32(quantity)
}

func (catalog *Catalog) Version() uint32 {
	if catalog == nil {
		return 0
	}
	return catalog.version
}

func (catalog *Catalog) Lookup(commodityID uint32) (Product, bool) {
	if catalog == nil {
		return Product{}, false
	}
	product, ok := catalog.byID[commodityID]
	return product, ok
}

func (catalog *Catalog) Products() []Product {
	if catalog == nil {
		return nil
	}
	return append([]Product(nil), catalog.products...)
}

func buildRows(items []itemcatalog.RegistryEntry, commodities []itemcatalog.CommodityEntry, limit int) ([]Row, error) {
	items = appendSevenDayLoveCard(items)
	items = appendVIPStockCards(items)
	bonusReasons := bonusPriceReasons(items)
	type resourceKey struct {
		category string
		id       uint32
	}
	itemByResource := make(map[resourceKey][]uint32, len(items))
	for _, item := range items {
		key := resourceKey{category: strings.ToLower(strings.TrimSpace(item.Category)), id: item.ResourceID}
		itemByResource[key] = append(itemByResource[key], item.ItemID)
	}
	commodities = appendLocalCommodityOffers(items, commodities)
	rows := make([]Row, 0, len(commodities))
	seenCommodity := make(map[uint32]struct{}, len(commodities))
	for _, commodity := range commodities {
		if _, duplicate := seenCommodity[commodity.CommodityID]; duplicate {
			return nil, fmt.Errorf("duplicate commodity ID %d", commodity.CommodityID)
		}
		seenCommodity[commodity.CommodityID] = struct{}{}
		category := strings.ToLower(strings.TrimSpace(commodity.Category))
		packedType, known := categoryTypes[category]
		if !known {
			return nil, fmt.Errorf("commodity %d uses unknown category %q", commodity.CommodityID, commodity.Category)
		}
		matches := itemByResource[resourceKey{category: category, id: commodity.ResourceID}]
		itemID := uint32(0)
		if category == "card" && (commodity.CommodityID == 121 || commodity.CommodityID == 100121) {
			stockID := VIPOneDayStockItemID
			if commodity.CommodityID == 100121 {
				stockID = VIPSevenDayStockItemID
			}
			for _, candidate := range matches {
				if candidate == stockID {
					itemID = candidate
					break
				}
			}
			if itemID == 0 {
				return nil, fmt.Errorf("VIP stock card item %d is absent from the client registry", stockID)
			}
		} else if commodity.CommodityID == 104061 && category == "card" {
			// The original seven-day offer shares resource 319 and item 4061
			// with the one-day card. Give it a separate inventory identity so
			// activation can preserve the purchased duration after checkout.
			for _, candidate := range matches {
				if candidate == 4062 {
					itemID = candidate
					break
				}
			}
			if itemID == 0 {
				return nil, fmt.Errorf("seven-day love card item 4062 is absent from the client registry")
			}
		} else if len(matches) == 1 {
			itemID = matches[0]
		} else if len(matches) > 1 {
			// Local extension items may deliberately share an original resource
			// image. An exact commodity/item identity disambiguates that case;
			// historical bundle commodities without such an identity remain an
			// error instead of silently granting the wrong canonical item.
			for _, candidate := range matches {
				if candidate == commodity.CommodityID {
					itemID = candidate
					break
				}
			}
			if itemID == 0 {
				// Original duration bundles use a different CommodityID while
				// retaining the canonical item name as a prefix (for example
				// 单人探险卡[7日). Use that proven identity only when unique.
				for _, item := range items {
					if item.Category != commodity.Category || item.ResourceID != commodity.ResourceID || item.Name == "" || !strings.HasPrefix(commodity.Name, item.Name) {
						continue
					}
					if itemID != 0 {
						itemID = 0
						break
					}
					itemID = item.ItemID
				}
			}
		}
		if itemID == 0 {
			return nil, fmt.Errorf("commodity %d resource %s/%d maps to %d canonical items", commodity.CommodityID, category, commodity.ResourceID, len(matches))
		}
		policy := storefrontPolicyFor(itemID, commodity.CommodityID, category, commodity.Name)
		if !policy.Available {
			continue
		}
		reason := bonusReasons[itemID]
		// Use the pre-c503 pricing path for every offer. In particular, books
		// and rings retain their original final price instead of a later /10
		// exception or the flat 10000 skill-book override.
		sugarPrice := policy.SugarPrice
		qPrice, qqPointPrice := LocalQPrice, LocalQQPointPrice
		if policy.FinalPrice {
			// The reviewed final price is not a bonus-price adjustment, so it
			// must not appear in the price audit as a changed offer.
			reason = ""
		} else {
			multiplied, err := bonusPrice(policy.SugarPrice, reason)
			if err != nil {
				return nil, fmt.Errorf("commodity %d: %w", commodity.CommodityID, err)
			}
			sugarPrice = multiplied
			qPrice, _ = bonusPrice(LocalQPrice, reason)
			qqPointPrice, _ = bonusPrice(LocalQQPointPrice, reason)
		}
		period := policy.PeriodSeconds
		if period == 0 {
			period = cosmeticPurchasePeriod(itemID, category, policy.Quantity)
		}
		displayName := displayNameForPurchasePeriod(policy.DisplayName, period)
		if policy.PeriodSeconds != 0 {
			// Reviewed explicit-period offers already carry their final [N天
			// name; keep every other storefront row on the original display
			// behavior.
			displayName = policy.DisplayName
		}
		rows = append(rows, Row{
			Commodity: commodity, ItemID: itemID, Type: packedType,
			DisplayName: displayName,
			Quantity:    policy.Quantity, SugarPrice: sugarPrice, AvailablePeriod: period,
			QPrice: qPrice, QQPointPrice: qqPointPrice,
			BaseSugarPrice: policy.SugarPrice, BonusPriceReason: reason,
		})
	}
	rows = selectEvenlyByCategory(rows, limit)
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Type != rows[j].Type {
			return rows[i].Type < rows[j].Type
		}
		a, b := rows[i], rows[j]
		if pinnedA, pinnedB := isTigerArmorOffer(a), isTigerArmorOffer(b); pinnedA || pinnedB {
			if pinnedA != pinnedB {
				return pinnedB // The native shop reads each type from the end.
			}
			return a.Commodity.CommodityID > b.Commodity.CommodityID
		}
		return a.Commodity.CommodityID < b.Commodity.CommodityID
	})
	return rows, nil
}

func isTigerArmorOffer(row Row) bool {
	return (row.ItemID >= 32990 && row.ItemID <= 32999 || row.ItemID == 34000 || row.ItemID == 34001) &&
		row.Commodity.CommodityID == row.ItemID
}

func appendVIPStockCards(items []itemcatalog.RegistryEntry) []itemcatalog.RegistryEntry {
	var source *itemcatalog.RegistryEntry
	for index := range items {
		if items[index].ItemID == 121 && strings.EqualFold(items[index].Category, "card") {
			source = &items[index]
			break
		}
	}
	if source == nil {
		return items
	}
	for _, variant := range []struct {
		id   uint32
		name string
	}{
		{VIPOneDayStockItemID, "VIP卡[1日"}, {VIPSevenDayStockItemID, "VIP卡[7日"}, {VIPThreeDayStockItemID, "VIP卡[3日"},
	} {
		found := false
		for _, item := range items {
			if item.ItemID == variant.id {
				found = true
				break
			}
		}
		if !found {
			items = append(items, itemcatalog.RegistryEntry{
				ItemID: variant.id, Category: "card", ResourceID: source.ResourceID,
				Name: variant.name, Description: "购买后在我的物品点击使用，激活VIP时效。",
			})
		}
	}
	return items
}

func appendSevenDayLoveCard(items []itemcatalog.RegistryEntry) []itemcatalog.RegistryEntry {
	var original *itemcatalog.RegistryEntry
	for index := range items {
		if items[index].ItemID == 4062 {
			return items
		}
		if items[index].ItemID == 4061 && strings.EqualFold(items[index].Category, "card") {
			original = &items[index]
		}
	}
	if original != nil {
		items = append(items, itemcatalog.RegistryEntry{
			ItemID: 4062, Category: "card", ResourceID: original.ResourceID,
			Name: "甜蜜爱情卡·七日", Description: "背包使用后七日内，夫妻同局竞技亲密度加倍。",
		})
	}
	return items
}

// The recovered official commodity table contains only five-crystal bundles
// and starts the Kubi-gem category at 200. Add the design-requested single
// offers without mutating the preserved source registry. Both the generated
// client Commodity.ini and the server Catalog use this same expanded slice.
func appendLocalCommodityOffers(items []itemcatalog.RegistryEntry, commodities []itemcatalog.CommodityEntry) []itemcatalog.CommodityEntry {
	type itemKey struct {
		category string
		itemID   uint32
	}
	availableItems := make(map[itemKey]itemcatalog.RegistryEntry, len(items))
	for _, item := range items {
		availableItems[itemKey{category: strings.ToLower(strings.TrimSpace(item.Category)), itemID: item.ItemID}] = item
	}
	existing := make(map[uint32]bool, len(commodities))
	for _, commodity := range commodities {
		existing[commodity.CommodityID] = true
	}
	add := func(commodityID, itemID uint32, category, name string) {
		if existing[commodityID] {
			return
		}
		item, found := availableItems[itemKey{category: category, itemID: itemID}]
		if !found {
			return
		}
		commodities = append(commodities, itemcatalog.CommodityEntry{
			CommodityID: commodityID, Category: category, ResourceID: item.ResourceID,
			Name: name, Description: item.Description,
		})
		existing[commodityID] = true
	}
	for offset, name := range []string{"赤水晶", "橙水晶", "黄水晶", "绿水晶", "青水晶", "蓝水晶", "紫水晶"} {
		id := uint32(20051 + offset)
		add(id, id, "forge", name)
	}
	add(601800, 1800, "kubi", "酷比宝石")
	adventureIDs := make([]uint32, 0, len(adventureConsumableOffers))
	for id := range adventureConsumableOffers {
		adventureIDs = append(adventureIDs, id)
	}
	sort.Slice(adventureIDs, func(i, j int) bool { return adventureIDs[i] < adventureIDs[j] })
	for _, id := range adventureIDs {
		add(id, id, "item", adventureConsumableOffers[id].DisplayName)
	}
	// Book resources are registered in both native dictionaries by the
	// build-time item-registry patch. Keep client and settlement identities
	// identical; never substitute a finished potion for its learning book.
	for _, item := range items {
		if item.Category == "item" && recipeBookItems[item.ItemID] {
			add(item.ItemID, item.ItemID, "item", item.Name)
		}
	}
	add(30098, 30098, "item", "单人BOSS卡")
	// Purple Diamond stock cards are ordinary experience items. The client
	// item registry supplies the same IDs and the existing card artwork, so
	// the normal shop detail, warehouse and ITEM_USE flows stay in charge.
	add(30124, 30124, "card", "紫钻[7日")
	add(30125, 30125, "card", "紫钻[30日")
	return commodities
}
