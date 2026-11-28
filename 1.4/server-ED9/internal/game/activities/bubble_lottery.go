package activities

import (
	"fmt"
	"strconv"
)

const (
	BubbleLotteryKind           = "bubble_lottery"
	BubbleLotteryCardID  uint16 = 4237
	WingLotteryKind             = "wing_lottery"
	WingLotteryCardID    uint16 = 4238
	MaxBubbleLotteryDays        = 3650
)

var ErrCardLotteryClosed = fmt.Errorf("抽奖活动已关闭：%w", ErrClosed)

func CardLotteryItemID(kind string) uint16 {
	switch kind {
	case BubbleLotteryKind:
		return BubbleLotteryCardID
	case WingLotteryKind:
		return WingLotteryCardID
	default:
		return 0
	}
}

func IsCardLottery(kind string) bool { return CardLotteryItemID(kind) != 0 }

type BubbleLotteryState struct {
	RoundDraws  uint64            `json:"round_draws"`
	HasS        bool              `json:"has_s"`
	Guaranteed  bool              `json:"guaranteed"`
	Weights     map[string]uint32 `json:"weights"`
	TotalWeight uint32            `json:"total_weight"`
	Permanent   map[uint16]bool   `json:"permanent,omitempty"`
}

func (c Config) validateCardLottery() error {
	bad := func(message string) error { return fmt.Errorf("%s: %w", message, ErrInvalid) }
	if c.Login != nil || c.Buy != nil || c.Convert != nil || c.Adventure != nil ||
		c.BossDrops != nil || c.Carrier != nil || c.DropEnabled || len(c.Offers) != 0 ||
		len(c.DropSources) != 0 || len(c.CleanupItemIDs) != 0 {
		return bad("抽奖卡只允许配置抽奖")
	}
	// The wing template has known items but no historical rates or terms.
	incomplete := c.Kind == WingLotteryKind && c.Status == "draft"
	l := c.Lottery
	if l == nil || l.Price != 0 || (!incomplete && l.FirstRarePity == 0) || len(l.Prizes) == 0 || len(l.Prizes) > MaxLotteryPrizes {
		return bad("每抽消耗一张卡，发布时须配置保底抽数和奖池")
	}
	var total uint64
	sCount := 0
	items, ids := map[uint16]bool{}, map[string]bool{}
	for _, p := range l.Prizes {
		if !ValidID(p.ID) || ids[p.ID] || !validTitle(p.Title) || p.Weight > 10000 ||
			(!incomplete && (p.Weight == 0 || p.DurationDays == 0)) || p.DurationDays > MaxBubbleLotteryDays ||
			p.Reward.Money != 0 || len(p.Reward.Items) != 1 || p.Reward.Items[0].Quantity != 1 {
			return bad("奖项须为一件限时外观，发布时须填写正数权重和有效天数")
		}
		item := p.Reward.Items[0].ItemID
		if item == 0 || item == BubbleLotteryCardID || item == WingLotteryCardID || items[item] {
			return bad("同一外观只可在奖池登记一次")
		}
		switch p.Grade {
		case "S":
			if !p.UniquePerRound || p.ID != l.RarePrizeID {
				return bad("S 奖必须每轮唯一且为保底目标")
			}
			sCount++
		case "A", "B", "C", "D":
		case "":
			if !incomplete {
				return bad("请选择 S／A／B／C／D 档位")
			}
		default:
			return bad("请选择 S／A／B／C／D 档位")
		}
		items[item], ids[p.ID] = true, true
		total += uint64(p.Weight)
	}
	if !incomplete && (sCount != 1 || total != 10000) {
		return bad("发布时须有且仅有一款 S 奖，初始概率合计 100%")
	}
	return nil
}

func WingLotteryDraft() Config {
	prizes := []Prize{
		{ID: "wing-1863", Title: "六翼天使翅膀", Reward: Reward{Items: []ItemAmount{{ItemID: 1863, Quantity: 1}}}},
		{ID: "wing-2005", Title: "朱雀翅膀", Reward: Reward{Items: []ItemAmount{{ItemID: 2005, Quantity: 1}}}},
		{ID: "wing-84", Title: "搞鬼便便帽", Reward: Reward{Items: []ItemAmount{{ItemID: 84, Quantity: 1}}}},
	}
	return Config{ID: "wing-card-draft", Kind: WingLotteryKind, Status: "draft", Title: "翅膀卡",
		Lottery: &LotteryRule{Prizes: prizes}}
}

// BubbleLotteryTemplate is a GM draft only. It is never seeded into a database.
func BubbleLotteryTemplate() Config {
	l := &LotteryRule{FirstRarePity: 20, RarePrizeID: "bubble-1621"}
	add := func(id uint16, title, grade string, weight uint32, unique bool) {
		l.Prizes = append(l.Prizes, Prize{ID: "bubble-" + strconv.Itoa(int(id)), Title: title,
			Grade: grade, Weight: weight, UniquePerRound: unique, DurationDays: 180,
			Reward: Reward{Items: []ItemAmount{{ItemID: id, Quantity: 1}}}})
	}
	add(1621, "七星龙珠", "S", 200, true)
	add(1138, "可乐糖泡", "A", 800, true)
	for i, sign := range []string{"白羊", "金牛", "双子", "巨蟹", "狮子", "处女", "天秤", "天蝎", "射手", "摩羯", "水瓶", "双鱼"} {
		add(uint16(1690+i), sign+"座糖泡", []string{"B", "C", "D"}[i/4], []uint32{500, 750, 1000}[i/4], i < 4)
	}
	return Config{Kind: BubbleLotteryKind, Status: "draft", Title: "糖泡卡", Lottery: l}
}
