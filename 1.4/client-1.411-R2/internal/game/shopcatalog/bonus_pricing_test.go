package shopcatalog

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
	"qqtang/internal/game/itemcatalog"
)

func TestBonusPriceUsesPositiveRewardRulesRatherThanFlavourText(t *testing.T) {
	items := []itemcatalog.RegistryEntry{
		{ItemID: 3913, Category: "bomb", Description: "携带此道具，所获积分增加5%。"},
		{ItemID: 3658, Category: "ear", Description: "所获勇气增加2%。"},
		{ItemID: 3964, Category: "npack", Description: "所获声望增加1%。"},
		{ItemID: 27001, Category: "skill", Description: "增加所获得的糖币6%"},
		{ItemID: 27080, Category: "skill", Description: "有3%的概率使得获得的亲密翻倍"},
		{ItemID: 27031, Category: "skill", Description: "增加购买道具和比赛时所获得的声望3%"},
		{ItemID: 28021, Category: "petcard", Description: "具有天赋：声望之光，积分之光，勇气之光。"},
		{ItemID: 28082, Category: "petcard", Description: "积分之光10%、勇气闪耀10%"},
		{ItemID: 28083, Category: "petcard", Description: "勇气之光-100%"},
		{ItemID: 1240, Category: "eye", Description: "将增加你的舞会人气哦。"},
		{ItemID: 1690, Category: "bomb", Description: "闪耀七彩光芒，真正的极品糖果。"},
		{ItemID: 26002, Category: "food", Description: "增加宠物体力400点，增加宠物成长值20点。"},
		{ItemID: 24039, Category: "item", Description: "学习后可以制作力量药水，增加糖泡威力。"},
		{ItemID: 20044, Category: "item", Description: "恢复体力。"},
		{ItemID: 121, Category: "card"}, {ItemID: 4052, Category: "card", Description: "获得2倍经验"},
		{ItemID: 4061, Category: "card"}, {ItemID: 4062, Category: "card"}, {ItemID: 9021, Category: "card"},
	}
	got := bonusPriceReasons(items)
	for _, id := range []uint32{3913, 3658, 3964, 27001, 27031, 27080, 28021, 28082, 121, 4052, 4061, 4062, 9021, VIPOneDayStockItemID, VIPSevenDayStockItemID} {
		if got[id] == "" {
			t.Errorf("bonus item %d was missed", id)
		}
	}
	for _, id := range []uint32{28083, 1240, 1690, 26002, 24039, 20044} {
		if got[id] != "" {
			t.Errorf("non-bonus item %d was repriced as %s", id, got[id])
		}
	}
}

func TestBonusPriceZeroAndOverflow(t *testing.T) {
	for _, fixture := range []struct {
		base, want uint32
		reason     string
		fail       bool
	}{
		{0, 0, "points_percent", false}, {1000, 10000, "points_percent", false},
		{math.MaxUint32 / 10, (math.MaxUint32 / 10) * 10, "points_percent", false},
		{math.MaxUint32/10 + 1, 0, "points_percent", true},
		{math.MaxUint32, math.MaxUint32, "", false},
	} {
		got, err := bonusPrice(fixture.base, fixture.reason)
		if (err != nil) != fixture.fail || got != fixture.want {
			t.Errorf("bonusPrice(%d,%q)=%d,%v", fixture.base, fixture.reason, got, err)
		}
	}
}

func TestBonusPricesMatchINIAndRemainIdempotentAcrossVariants(t *testing.T) {
	items := []itemcatalog.RegistryEntry{
		{ItemID: 3913, Category: "bomb", ResourceID: 3913, Name: "五叶草糖泡", Description: "所获积分增加5%"},
		{ItemID: 2067, Category: "cladorn", ResourceID: 2067, Name: "中山装"},
		{ItemID: 121, Category: "card", ResourceID: 1, Name: "VIP卡"},
		{ItemID: 27001, Category: "skill", ResourceID: 1, Name: "糖币加加1级", Description: "增加所获得的糖币6%"},
	}
	commodities := []itemcatalog.CommodityEntry{
		{CommodityID: 3913, Category: "bomb", ResourceID: 3913, Name: "五叶草糖泡[1月"},
		{CommodityID: 103913, Category: "bomb", ResourceID: 3913, Name: "五叶草糖泡[7日"},
		{CommodityID: 203913, Category: "bomb", ResourceID: 3913, Name: "五叶草糖泡[100个"},
		{CommodityID: 2067, Category: "cladorn", ResourceID: 2067, Name: "中山装[1月"},
		{CommodityID: 121, Category: "card", ResourceID: 1, Name: "VIP卡[1日"},
		{CommodityID: 100121, Category: "card", ResourceID: 1, Name: "VIP卡[7日"},
		{CommodityID: 27001, Category: "skill", ResourceID: 1, Name: "糖币加加1级"},
	}
	first, _, err := BuildCommodityINI(848, items, commodities)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := BuildCommodityINI(848, items, commodities)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatalf("repeat generation changed prices: %v", err)
	}
	catalog, err := NewCatalog(848, items, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	decoded, _, err := transform.String(simplifiedchinese.GBK.NewDecoder(), string(first))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range catalog.Products() {
		want := uint32(10000)
		if p.CommodityID == 2067 {
			want = 1000
		}
		if p.CommodityID == 100121 {
			want = 50000
		}
		if p.Category == "skill" {
			want = 5000
		}
		if p.SugarPrice != want {
			t.Errorf("offer %d price=%d want=%d", p.CommodityID, p.SugarPrice, want)
		}
		wantQ := uint32(100)
		if p.CommodityID == 2067 {
			wantQ = 10
		}
		if p.QPrice != wantQ || p.QQPointPrice != wantQ {
			t.Errorf("offer %d external price mismatch", p.CommodityID)
		}
		if !strings.Contains(decoded, fmt.Sprintf("COMMODITYID = %d\r", p.CommodityID)) {
			t.Errorf("offer %d missing", p.CommodityID)
		}
		for _, section := range strings.Split(decoded, "[COMMODITY.")[1:] {
			if !strings.Contains(section, fmt.Sprintf("COMMODITYID = %d\r", p.CommodityID)) {
				continue
			}
			for key, value := range map[string]uint32{"QQTANGPRICE": p.SugarPrice, "QPRICE": p.QPrice, "QQPOINTPRICE": p.QQPointPrice, "ITEM.1.NUM": p.Quantity} {
				if !strings.Contains(section, "\r"+key+" = "+strconv.FormatUint(uint64(value), 10)+"\r") {
					t.Errorf("offer %d mismatched %s", p.CommodityID, key)
				}
			}
		}
	}
	pack, _ := catalog.Lookup(203913)
	if pack.Quantity != 100 || pack.AvailablePeriod != 0 {
		t.Fatalf("pack grant changed: %+v", pack)
	}
	changes, err := PriceChanges(items, commodities, 0)
	if err != nil || len(changes) != 6 {
		t.Fatalf("price audit=%+v error=%v", changes, err)
	}
	if items[0].Description != "所获积分增加5%" || len(items) != 4 {
		t.Fatal("registry input was mutated")
	}
}

func TestBonusPriceRealRegistries(t *testing.T) {
	roots := []string{filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")}
	if root := os.Getenv("QQT_TEST_CLIENT_ROOT"); root != "" {
		roots = append(roots, root)
	}
	for i, root := range roots {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			version, items, err := itemcatalog.LoadItemRegistry(root)
			if err != nil {
				t.Fatal(err)
			}
			_, commodities, err := itemcatalog.LoadCommodityRegistry(root)
			if err != nil {
				t.Fatal(err)
			}
			catalog, err := NewCatalog(version, items, commodities, 0)
			if err != nil {
				t.Fatal(err)
			}
			for id, want := range map[uint32]uint32{121: 10000, 100121: 50000, 9021: 80000, 9026: 520000, 27001: 5000, 27031: 5000, 27080: 5000, 28021: 10000, 28022: 10000, 30098: 1, 99: 1000, 26001: 3500, 120057: 5400, 20044: 10000} {
				p, ok := catalog.Lookup(id)
				if !ok || p.SugarPrice != want {
					t.Errorf("real offer %d = %+v found=%t want=%d", id, p, ok, want)
				}
			}
			changes, err := PriceChanges(items, commodities, 0)
			if err != nil || len(changes) < 100 {
				t.Fatalf("real bonus offers %d error=%v", len(changes), err)
			}
			for _, c := range changes {
				wantSugar := uint64(c.BeforeSugar) * 10
				if uint64(c.AfterSugar) != wantSugar || c.AfterQ != c.BeforeQ*10 || c.AfterQQPoint != c.BeforeQQPoint*10 {
					t.Fatalf("bad adjusted offer %+v", c)
				}
			}
		})
	}
}
