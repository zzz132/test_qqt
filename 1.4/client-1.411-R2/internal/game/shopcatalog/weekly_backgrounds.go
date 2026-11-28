package shopcatalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// Weekly backgrounds are ordinary 7-day cosmetic rentals whose equipment
// description promises competitive points / adventure courage percentages.
// The reviewed data lives beside this package so the Python 2.3 client table
// builder and the Go storefront policy cannot drift apart.
//
//go:embed weekly_backgrounds.json
var weeklyBackgroundsJSON []byte

// WeeklyBackground is one reviewed weekly-background offer.
type WeeklyBackground struct {
	ItemID           uint32 `json:"item_id"`
	CommodityID      uint32 `json:"commodity_id"`
	Category         string `json:"category"`
	ResourceID       uint32 `json:"resource_id"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	CommodityName    string `json:"commodity_name"`
	SugarPrice       uint32 `json:"sugar_price"`
	PointsPercent    uint32 `json:"points_percent"`
	CouragePercent   uint32 `json:"courage_percent"`
	SourceItemID     uint32 `json:"source_item_id"`
	SourceName       string `json:"source_name"`
	SourceArt        string `json:"source_art"`
	SourceArtSHA256  string `json:"source_art_sha256"`
	SourceIcon       string `json:"source_icon"`
	SourceIconSHA256 string `json:"source_icon_sha256"`
}

type weeklyBackgroundDocument struct {
	SchemaVersion int                `json:"schema_version"`
	Review        string             `json:"review"`
	RentalDays    uint32             `json:"rental_days"`
	Items         []WeeklyBackground `json:"items"`
}

// WeeklyBackgroundOptions is the reviewed set the storefront and the Python
// 2.3 registry patch share.
type WeeklyBackgroundOptions struct {
	SchemaVersion int
	Review        string
	RentalDays    uint32
	Items         []WeeklyBackground
}

// RentalSeconds converts the reviewed rental days into durable-profile
// seconds. The equipment bonus itself is evaluated from the item description
// and stops as soon as the durable term expires.
func (options WeeklyBackgroundOptions) RentalSeconds() uint32 {
	return options.RentalDays * uint32(24*time.Hour/time.Second)
}

// LoadWeeklyBackgroundOptions parses the embedded reviewed data. A malformed
// or inconsistent review is a build error, not a silent storefront omission.
func LoadWeeklyBackgroundOptions() (WeeklyBackgroundOptions, error) {
	var document weeklyBackgroundDocument
	if err := json.Unmarshal(weeklyBackgroundsJSON, &document); err != nil {
		return WeeklyBackgroundOptions{}, fmt.Errorf("parse embedded weekly backgrounds: %w", err)
	}
	options := WeeklyBackgroundOptions{
		SchemaVersion: document.SchemaVersion,
		Review:        document.Review,
		RentalDays:    document.RentalDays,
		Items:         append([]WeeklyBackground(nil), document.Items...),
	}
	if options.SchemaVersion != 1 {
		return WeeklyBackgroundOptions{}, fmt.Errorf("unsupported weekly background schema %d", options.SchemaVersion)
	}
	if options.RentalDays == 0 || options.RentalDays > 28 {
		return WeeklyBackgroundOptions{}, fmt.Errorf("weekly background rental days %d is outside the reviewed range", options.RentalDays)
	}
	if len(options.Items) != 2 {
		return WeeklyBackgroundOptions{}, fmt.Errorf("weekly background count %d, want exactly 2", len(options.Items))
	}
	seenItem := make(map[uint32]bool, len(options.Items))
	seenCommodity := make(map[uint32]bool, len(options.Items))
	seenResource := make(map[string]bool, len(options.Items))
	for _, item := range options.Items {
		if item.ItemID == 0 || item.ItemID > 0xffff || item.CommodityID == 0 {
			return WeeklyBackgroundOptions{}, fmt.Errorf("weekly background %d has an invalid item/commodity identity", item.ItemID)
		}
		if seenItem[item.ItemID] || seenCommodity[item.CommodityID] || seenResource[item.Category+"/"+fmt.Sprint(item.ResourceID)] {
			return WeeklyBackgroundOptions{}, fmt.Errorf("weekly background %d duplicates an item, commodity or resource", item.ItemID)
		}
		seenItem[item.ItemID] = true
		seenCommodity[item.CommodityID] = true
		seenResource[item.Category+"/"+fmt.Sprint(item.ResourceID)] = true
		if item.Category != "bg" || item.ResourceID == 0 || item.Name == "" || item.Description == "" {
			return WeeklyBackgroundOptions{}, fmt.Errorf("weekly background %d is not a reviewed background offer", item.ItemID)
		}
		if item.SugarPrice == 0 || item.PointsPercent == 0 || item.CouragePercent == 0 {
			return WeeklyBackgroundOptions{}, fmt.Errorf("weekly background %d has an empty price or bonus", item.ItemID)
		}
		if item.PointsPercent != item.CouragePercent {
			return WeeklyBackgroundOptions{}, fmt.Errorf("weekly background %d must promise the same points and courage percent", item.ItemID)
		}
		if item.SourceItemID == 0 || item.SourceArt == "" || item.SourceArtSHA256 == "" || item.SourceIcon == "" || item.SourceIconSHA256 == "" {
			return WeeklyBackgroundOptions{}, fmt.Errorf("weekly background %d is missing its reviewed artwork source", item.ItemID)
		}
	}
	sort.Slice(options.Items, func(i, j int) bool { return options.Items[i].ItemID < options.Items[j].ItemID })
	return options, nil
}

// MustLoadWeeklyBackgroundOptions is used only by package initialization and
// tests: the embedded review is compiled into the binary.
func MustLoadWeeklyBackgroundOptions() WeeklyBackgroundOptions {
	options, err := LoadWeeklyBackgroundOptions()
	if err != nil {
		panic(err)
	}
	return options
}

func init() {
	// Existing rentals still depend on the embedded terms.
	MustLoadWeeklyBackgroundOptions()
}
