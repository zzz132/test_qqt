package shopcatalog

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
)

// BonusItemPriceMultiplier is applied once to the unchanged base offer policy.
// It never uses a previously generated Commodity.ini as its price input.
const BonusItemPriceMultiplier uint32 = 10

// Reputation is a legacy equipment bonus even where settlement no longer uses
// that currency. Do not mistake ordinary flavour text such as 闪耀 for a bonus.
var legacyEquipmentBonusPattern = regexp.MustCompile(`(?:所获|获得的)\s*(?:声望|糖币|材料|亲密度?)\s*增加\s*[1-9][0-9]*\s*[%％]`)

var legacySkillBonusPattern = regexp.MustCompile(`增加[^。]*所获得的(?:糖币|声望|积分|勇气|材料|亲密)\s*[1-9][0-9]*\s*[%％]`)
var unnumberedPetTalentPattern = regexp.MustCompile(`(?:糖币|声望|积分|勇气|材料|亲密)(?:之光|闪耀)(?:[，。、]|$)`)

func bonusPriceReasons(items []itemcatalog.RegistryEntry) map[uint32]string {
	entries := make([]itemcatalog.Entry, 0, len(items))
	reasons := make(map[uint32]string)
	for _, item := range items {
		if authoreditems.UsesReferenceText(item.ItemID) {
			continue
		}
		if itemeffect.EquipmentRewardDisabled(item.ItemID) {
			reasons[item.ItemID] = "reviewed_equipment_price"
			continue
		}
		entries = append(entries, itemcatalog.Entry{
			ID: item.ItemID, RegistryCategory: item.Category,
			Name: item.Name, Description: item.Description,
		})
		if cosmeticCategories[strings.ToLower(strings.TrimSpace(item.Category))] && legacyEquipmentBonusPattern.MatchString(item.Description) {
			reasons[item.ItemID] = "equipment_reward_percent"
		}
		if strings.EqualFold(item.Category, "skill") && legacySkillBonusPattern.MatchString(item.Description) {
			reasons[item.ItemID] = "pet_skill_reward_percent"
		}
		if strings.EqualFold(item.Category, "petcard") && unnumberedPetTalentPattern.MatchString(item.Description) {
			reasons[item.ItemID] = "pet_innate_reward_talent"
		}
	}
	for _, definition := range itemeffect.Discover(entries) {
		for _, rule := range definition.Rules {
			positive := false
			switch rule.Kind {
			case itemeffect.KindPointsPercent, itemeffect.KindCouragePercent:
				positive = rule.Percent > 0
			case itemeffect.KindPointsMultiplier, itemeffect.KindExperienceMultiplier, itemeffect.KindIntimacyMultiplier:
				positive = rule.Multiplier > 1
			case itemeffect.KindIntimacyFlat:
				positive = rule.Amount > 0
			case itemeffect.KindPetTalent:
				positive = rule.Percent > 0 || rule.Chance > 0
			}
			if positive {
				reasons[definition.ItemID] = string(rule.Kind)
				break
			}
		}
	}
	// Stock cards may describe only activation/duration. These canonical IDs
	// have server-defined reward effects even with a legacy short description.
	for _, id := range []uint32{121, VIPOneDayStockItemID, VIPSevenDayStockItemID, VIPThreeDayStockItemID, 4052, 4055, 4058, 4061, 4062} {
		reasons[id] = "reward_bonus_card"
	}
	return reasons
}

func bonusPrice(base uint32, reason string) (uint32, error) {
	if reason == "" {
		return base, nil
	}
	price := uint64(base) * uint64(BonusItemPriceMultiplier)
	if price > math.MaxUint32 {
		return 0, fmt.Errorf("bonus item price %d exceeds supported currency range after multiplying by %d", base, BonusItemPriceMultiplier)
	}
	return uint32(price), nil
}

// PriceChange records only prices, never sale-back quotes, rewards or inventory.
type PriceChange struct {
	CommodityID   uint32 `json:"commodity_id"`
	ItemID        uint32 `json:"item_id"`
	Name          string `json:"name"`
	Category      string `json:"category"`
	Quantity      uint32 `json:"quantity"`
	Reason        string `json:"reason"`
	BeforeSugar   uint32 `json:"before_sugar"`
	AfterSugar    uint32 `json:"after_sugar"`
	BeforeQ       uint32 `json:"before_q"`
	AfterQ        uint32 `json:"after_q"`
	BeforeQQPoint uint32 `json:"before_qqpoint"`
	AfterQQPoint  uint32 `json:"after_qqpoint"`
}

func PriceChanges(items []itemcatalog.RegistryEntry, commodities []itemcatalog.CommodityEntry, limit int) ([]PriceChange, error) {
	rows, err := buildRows(items, commodities, limit)
	if err != nil {
		return nil, err
	}
	changes := make([]PriceChange, 0)
	for _, row := range rows {
		if row.BonusPriceReason == "" {
			continue
		}
		changes = append(changes, PriceChange{
			CommodityID: row.Commodity.CommodityID, ItemID: row.ItemID,
			Name: row.DisplayName, Category: row.Commodity.Category, Quantity: row.Quantity,
			Reason: row.BonusPriceReason, BeforeSugar: row.BaseSugarPrice, AfterSugar: row.SugarPrice,
			BeforeQ: LocalQPrice, AfterQ: row.QPrice,
			BeforeQQPoint: LocalQQPointPrice, AfterQQPoint: row.QQPointPrice,
		})
	}
	return changes, nil
}
