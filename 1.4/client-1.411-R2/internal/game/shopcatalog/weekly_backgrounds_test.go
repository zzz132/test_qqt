package shopcatalog

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
)

func decodeCommodityINI(t *testing.T, data []byte) string {
	t.Helper()
	text, _, err := transform.String(simplifiedchinese.GBK.NewDecoder(), string(data))
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// liveWeeklyBackgroundFixture rebuilds the installed-client registry shape:
// the itemCFG rows of retired offers plus their original source items share the
// same background artwork resources, exactly like the patched Python 2.3
// tables. Only the four original bg7/bg9 shop rows remain, because 1.4 closed
// the 32810/32811 purchase entries.
func liveWeeklyBackgroundFixture(t *testing.T) (WeeklyBackgroundOptions, []itemcatalog.RegistryEntry, []itemcatalog.CommodityEntry) {
	t.Helper()
	options, err := LoadWeeklyBackgroundOptions()
	if err != nil {
		t.Fatal(err)
	}
	items := make([]itemcatalog.RegistryEntry, 0, 2*len(options.Items))
	commodities := make([]itemcatalog.CommodityEntry, 0, len(options.Items))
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
	}
	return options, items, commodities
}

func TestWeeklyBackgroundsDoNotReuseImportedItemIDs(t *testing.T) {
	options := MustLoadWeeklyBackgroundOptions()
	for _, imported := range authoreditems.List() {
		for _, background := range options.Items {
			if imported.ID == background.ItemID || imported.ID == background.CommodityID {
				t.Fatalf("weekly background %d collides with imported %s %q", background.ItemID, imported.Category, imported.Name)
			}
		}
	}
}

func TestWeeklyBackgroundsKeepItemsButStopPublishingOffers(t *testing.T) {
	options, items, commodities := liveWeeklyBackgroundFixture(t)
	catalog, err := NewCatalog(848, items, commodities, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	products := catalog.Products()
	if len(products) != 2 {
		t.Fatalf("published background offers = %+v, want only the two original rows", products)
	}
	for _, product := range products {
		source := product.CommodityID
		if source != 7 && source != 9 {
			t.Fatalf("reviewed weekly offer %d is still purchasable: %+v", source, product)
		}
	}
	for _, reviewed := range options.Items {
		if !StorefrontDelisted(reviewed.ItemID, reviewed.CommodityID) {
			t.Fatalf("weekly background %d is not marked delisted", reviewed.ItemID)
		}
		// A legacy request for the closed offer must not resolve a product even
		// while the itemCFG definition still exists for owned copies.
		if product, found := catalog.Lookup(reviewed.CommodityID); found {
			t.Fatalf("weekly background %d still has a product: %+v", reviewed.ItemID, product)
		}
		if policy := storefrontPolicyFor(reviewed.ItemID, reviewed.CommodityID, "bg", reviewed.CommodityName); policy.Available {
			t.Fatalf("weekly background %d policy = %+v", reviewed.ItemID, policy)
		}
		// The original bg7/bg9 items keep their ordinary shop offer.
		if source, found := catalog.Lookup(reviewed.SourceItemID); !found || uint32(source.ItemID) != reviewed.SourceItemID {
			t.Fatalf("original background %d lost its shop offer: %+v found=%t", reviewed.SourceItemID, source, found)
		}
	}

	data, summary, err := BuildCommodityINI(848, items, commodities)
	if err != nil {
		t.Fatal(err)
	}
	if summary.CommodityCount != len(commodities) {
		t.Fatalf("published commodity count = %d, want %d", summary.CommodityCount, len(commodities))
	}
	text := decodeCommodityINI(t, data)
	for _, fragment := range []string{"COMMODITYID = 7", "COMMODITYID = 9"} {
		if !strings.Contains(text, fragment) {
			t.Fatalf("original background row %q disappeared from Commodity.ini", fragment)
		}
	}
	for _, fragment := range []string{
		"COMMODITYID = 32810", "COMMODITYID = 32811",
		"云海幻境背景[7天", "未来纪元背景[7天",
	} {
		if strings.Contains(text, fragment) {
			t.Fatalf("retired weekly background data survived in Commodity.ini: %q", fragment)
		}
	}
}

// TestWeeklyBackgroundsKeepReviewedRentalTermForOwnedCopies pins the part of
// the plan that 1.4 keeps: owned or granted copies still settle their
// points/courage bonus against the reviewed seven-day term.
func TestWeeklyBackgroundsKeepReviewedRentalTermForOwnedCopies(t *testing.T) {
	options := MustLoadWeeklyBackgroundOptions()
	if options.RentalDays != 7 || options.RentalSeconds() != 7*24*60*60 {
		t.Fatalf("reviewed rental term = %d days / %d s", options.RentalDays, options.RentalSeconds())
	}
	if len(options.Items) != 2 {
		t.Fatalf("reviewed plan entries = %d, want 2", len(options.Items))
	}
}

func TestWeeklyBackgroundDescriptionsYieldOnlyPointsAndCourage(t *testing.T) {
	options, _, _ := liveWeeklyBackgroundFixture(t)
	entries := make([]itemcatalog.Entry, 0, len(options.Items))
	for _, item := range options.Items {
		entries = append(entries, itemcatalog.Entry{ID: item.ItemID, RegistryCategory: item.Category,
			Name: item.Name, Description: item.Description})
	}
	definitions := itemeffect.Discover(entries)
	if len(definitions) != len(options.Items) {
		t.Fatalf("weekly background effect definitions = %d, want %d", len(definitions), len(options.Items))
	}
	for index, definition := range definitions {
		reviewed := options.Items[index]
		if definition.Source != itemeffect.SourceEquipment {
			t.Fatalf("weekly background %d source = %q", reviewed.ItemID, definition.Source)
		}
		var points, courage int32
		for _, rule := range definition.Rules {
			switch rule.Kind {
			case itemeffect.KindPointsPercent:
				if rule.Trigger != itemeffect.TriggerCompetitiveSettlement || rule.Percent != int32(reviewed.PointsPercent) {
					t.Fatalf("weekly background %d points rule = %+v", reviewed.ItemID, rule)
				}
				points++
			case itemeffect.KindCouragePercent:
				if rule.Trigger != itemeffect.TriggerAdventureSettlement || rule.Percent != int32(reviewed.CouragePercent) {
					t.Fatalf("weekly background %d courage rule = %+v", reviewed.ItemID, rule)
				}
				courage++
			case itemeffect.KindExperienceMultiplier, itemeffect.KindPointsMultiplier, itemeffect.KindPetTalent:
				t.Fatalf("weekly background %d must not grant %s", reviewed.ItemID, rule.Kind)
			}
		}
		if points != 1 || courage != 1 {
			t.Fatalf("weekly background %d rules = %+v", reviewed.ItemID, definition.Rules)
		}
		for _, forbidden := range []string{"经验", "糖币", "声望", "材料"} {
			if strings.Contains(reviewed.Description, forbidden) {
				t.Fatalf("weekly background %d description unexpectedly promises %s: %s", reviewed.ItemID, forbidden, reviewed.Description)
			}
		}
	}
}

// TestWeeklyBackgroundsLoadFromPatchedInstalledClient is the bridge from the
// reviewed JSON and the Python 2.3 table patch back into the real server
// registry loader. It runs only when a patched client tree is provided:
//
//	QQT_WEEKLY_BG_CLIENT_ROOT=<staged client> go test ./internal/game/shopcatalog -run PatchedInstalledClient
func TestWeeklyBackgroundsLoadFromPatchedInstalledClient(t *testing.T) {
	clientRoot := os.Getenv("QQT_WEEKLY_BG_CLIENT_ROOT")
	if clientRoot == "" {
		t.Skip("set QQT_WEEKLY_BG_CLIENT_ROOT to a patched Python 2.3 client tree")
	}
	options := MustLoadWeeklyBackgroundOptions()
	itemVersion, items, err := itemcatalog.LoadItemRegistry(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	commodityVersion, commodities, err := itemcatalog.LoadCommodityRegistry(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	if itemVersion == 0 || itemVersion != commodityVersion {
		t.Fatalf("installed registry versions = item:%d commodity:%d", itemVersion, commodityVersion)
	}
	itemByID := make(map[uint32]itemcatalog.RegistryEntry, len(items))
	for _, item := range items {
		itemByID[item.ItemID] = item
	}
	commodityByID := make(map[uint32]itemcatalog.CommodityEntry, len(commodities))
	for _, commodity := range commodities {
		commodityByID[commodity.CommodityID] = commodity
	}
	for _, reviewed := range options.Items {
		item, found := itemByID[reviewed.ItemID]
		if !found || item.Category != "bg" || item.ResourceID != reviewed.ResourceID ||
			item.Name != reviewed.Name || item.Description != reviewed.Description {
			t.Fatalf("installed item %d = %+v found=%t", reviewed.ItemID, item, found)
		}
		// 1.4 closed the two purchase rows: the itemCFG definition survives but
		// the installed commodity table must not carry the offer any more.
		if commodity, found := commodityByID[reviewed.CommodityID]; found {
			t.Fatalf("installed commodity %d = %+v, want a retired offer", reviewed.CommodityID, commodity)
		}
		source, found := itemByID[reviewed.SourceItemID]
		if !found || source.Category != "bg" || source.ResourceID != reviewed.ResourceID || source.Name != reviewed.SourceName {
			t.Fatalf("original artwork owner %d = %+v found=%t", reviewed.SourceItemID, source, found)
		}
		if commodity, found := commodityByID[reviewed.SourceItemID]; !found || commodity.Category != "bg" ||
			commodity.ResourceID != reviewed.ResourceID || commodity.Name != reviewed.SourceName {
			t.Fatalf("original background commodity %d = %+v found=%t", reviewed.SourceItemID, commodity, found)
		}
		for _, asset := range []struct{ path, sha string }{
			{reviewed.SourceArt, reviewed.SourceArtSHA256},
			{reviewed.SourceIcon, reviewed.SourceIconSHA256},
		} {
			data, readErr := os.ReadFile(filepath.Join(clientRoot, filepath.FromSlash(asset.path)))
			if readErr != nil {
				t.Fatalf("read %s: %v", asset.path, readErr)
			}
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) != asset.sha {
				t.Fatalf("%s differs from the reviewed artwork", asset.path)
			}
			if err = itemcatalog.ValidateDIMG(data, false); err != nil {
				t.Fatalf("%s is not a decodable native image: %v", asset.path, err)
			}
		}
	}
	catalog, err := NewCatalog(commodityVersion, items, commodities, DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	for _, reviewed := range options.Items {
		if product, found := catalog.Lookup(reviewed.CommodityID); found {
			t.Fatalf("retired weekly background %d is still published: %+v", reviewed.CommodityID, product)
		}
		// Those items still own their loadout slot and effect, so the server
		// must keep projecting them for existing copies separately. The shop
		// table must not contain the closed offer at all.
		item, found := itemByID[reviewed.ItemID]
		if !found || item.Category != "bg" || item.ResourceID != reviewed.ResourceID {
			t.Fatalf("installed item definition %d = %+v found=%t", reviewed.ItemID, item, found)
		}
	}
	data, _, err := BuildCommodityINI(commodityVersion, items, commodities)
	if err != nil {
		t.Fatal(err)
	}
	iniPath := filepath.Join(t.TempDir(), "Commodity.ini")
	if err = os.WriteFile(iniPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err = ValidateCommodityINI(iniPath, commodityVersion, items, commodities, DefaultCommodityLimit); err != nil {
		t.Fatalf("generated Commodity.ini does not match the installed registry: %v", err)
	}
}
