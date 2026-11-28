package itemeffect

import (
	"testing"

	"qqtang/internal/game/itemcatalog"
)

func TestEquipmentRewardsUseEveryCanonicalSlotAndRegistryOnlyEntries(t *testing.T) {
	for _, category := range []string{"cap", "fhadorn", "bhadorn", "thadorn", "hair", "mask", "eye", "mouth", "ear", "cloth", "cladorn", "fpack", "npack", "leg", "foot", "bomb", "huanying", "footprint", "bg", "frame", "enter", "namecard", "namecardbound"} {
		t.Run(category, func(t *testing.T) {
			for _, registryOnly := range []bool{false, true} {
				entry := itemcatalog.Entry{ID: 55000, Description: "携带此道具，所获积分增加5%。所获勇气增加2%。"}
				if registryOnly {
					entry.RegistryCategory = category
				} else {
					entry.Categories = []string{category}
				}
				got := Discover([]itemcatalog.Entry{entry})
				if len(got) != 1 || got[0].Source != SourceEquipment || len(got[0].Rules) != 2 {
					t.Fatalf("equipped rewards not discovered: %+v", got)
				}
				points, courage := got[0].Rules[0], got[0].Rules[1]
				if points.Kind != KindPointsPercent || points.Trigger != TriggerCompetitiveSettlement || points.Percent != 5 ||
					courage.Kind != KindCouragePercent || courage.Trigger != TriggerAdventureSettlement || courage.Percent != 2 ||
					points.Status != StatusImplemented || courage.Status != StatusImplemented {
					t.Fatalf("wrong currency/mode: %+v", got[0].Rules)
				}
			}
		})
	}
}

func TestEquipmentRewardDescriptionVariantsDoNotInventBonuses(t *testing.T) {
	for _, description := range []string{"所获经验增加3%", "获得的积分增加 3％", "所获 积分 增加 3 %"} {
		got := Discover([]itemcatalog.Entry{{ID: 55000, RegistryCategory: "cloth", Description: description}})
		if len(got) != 1 || got[0].Rules[0].Kind != KindPointsPercent || got[0].Rules[0].Percent != 3 {
			t.Fatalf("%q: %+v", description, got)
		}
	}
	for _, entry := range []itemcatalog.Entry{
		{ID: 1537, RegistryCategory: "eye", Description: "极大的会增强探险的勇气"},
		{ID: 2778, RegistryCategory: "ear", Description: "经验丰富的车队"},
		{ID: 55000, RegistryCategory: "cloth", Description: "所获声望增加5%，所获糖币增加3%"},
		{ID: 55001, RegistryCategory: "platform", Description: "所获积分增加5%"},
	} {
		if got := Discover([]itemcatalog.Entry{entry}); len(got) != 0 {
			t.Fatalf("invented equipment experience from %+v: %+v", entry, got)
		}
	}
}
