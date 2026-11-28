package itemeffect

import (
	"encoding/json"
	"testing"

	"qqtang/internal/game/itemcatalog"
)

func TestShopEquipmentRewardsAreDisabledForOldDescriptions(t *testing.T) {
	var items []struct {
		ID       uint32 `json:"item_id"`
		Category string `json:"category"`
		Legacy   []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"legacy_text"`
	}
	if err := json.Unmarshal(cosmeticEquipmentJSON, &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 143 || EquipmentRewardDisabled(32010) {
		t.Fatal("unexpected cosmetic equipment policy")
	}
	for _, item := range items {
		for _, legacy := range item.Legacy {
			definitions := Discover([]itemcatalog.Entry{{ID: item.ID, RegistryCategory: item.Category, Name: legacy.Name, Description: legacy.Description}})
			for _, definition := range definitions {
				for _, rule := range definition.Rules {
					if rule.Kind != KindMarriageRingProjection {
						t.Fatalf("cosmetic equipment %d retains a reward from old text: %+v", item.ID, rule)
					}
				}
			}
		}
	}
	got := Discover([]itemcatalog.Entry{{ID: 32010, RegistryCategory: "bomb", Name: "撒旦之链", Description: "所获积分增加5%。"}})
	if len(got) != 1 || len(got[0].Rules) != 1 || got[0].Rules[0].Kind != KindPointsPercent || got[0].Rules[0].Percent != 5 {
		t.Fatalf("Satan's Chain lost its approved reward: %+v", got)
	}
}
