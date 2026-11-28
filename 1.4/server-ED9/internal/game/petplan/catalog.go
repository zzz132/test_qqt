// Package petplan contains the reviewed BOSS pet-card plan. It is deliberately
// independent from the legacy client registry: ItemID is the inventory/drop
// identity, while PetTypeID selects the model created when the card is used.
package petplan

type Rank string

const LittleLoliCardItemID = 28085
const StarfleeceCardItemID = 28086
const StarfleecePetTypeID = 25920

const (
	RankS Rank = "S"
	RankA Rank = "A"
	RankB Rank = "B"
	RankC Rank = "C"
	RankD Rank = "D"
)

type TalentKind string

const (
	TalentLight TalentKind = "light"
	TalentShine TalentKind = "shine"
)

type Talent struct {
	Target  string
	Kind    TalentKind
	Percent uint16
}

type Pet struct {
	CardItemID uint16
	PetTypeID  uint32
	Name       string
	Rank       Rank
	Talents    []Talent
}

func light(target string, percent uint16) Talent {
	return Talent{Target: target, Kind: TalentLight, Percent: percent}
}

func shine(target string, percent uint16) Talent {
	return Talent{Target: target, Kind: TalentShine, Percent: percent}
}

// catalog follows 宠物方案(6)(1).xls. The fixed 糖币闪耀 selection is the
// persisted result of the requested one-time random replacement: exactly six
// of the twelve 糖币之光 entries are converted and therefore do not reshuffle
// when the server restarts.
var catalog = []Pet{
	{28047, 25909, "圣诞老人", RankS, []Talent{shine("积分", 10), shine("亲密", 10), shine("糖币", 10)}},
	{28048, 25912, "寒光马", RankA, []Talent{shine("积分", 7), shine("亲密", 7), shine("材料", 7)}},
	{28049, 25906, "九尾狐", RankS, []Talent{shine("积分", 10), shine("勇气", 10), shine("亲密", 10)}},
	{28042, 25030, "至尊火麒麟", RankS, []Talent{light("勇气", 10), light("糖币", 10), shine("材料", 10)}},
	{28026, 25015, "熊猫大宝", RankS, []Talent{shine("积分", 10), shine("亲密", 10), shine("糖币", 10)}},
	{28050, 25042, "雪人", RankS, []Talent{shine("勇气", 10), shine("积分", 10), light("积分", 10)}},
	{28051, 25043, "白光虎", RankS, []Talent{shine("材料", 10), light("勇气", 10), shine("积分", 10)}},
	{28041, 25029, "神龙", RankS, []Talent{shine("积分", 10), shine("亲密", 10), shine("材料", 10)}},
	{28052, 25904, "海豚", RankS, []Talent{shine("材料", 10), light("勇气", 10), shine("勇气", 10)}},

	{28017, 25006, "光明火精灵", RankA, []Talent{shine("亲密", 7), shine("积分", 7), light("糖币", 7)}},
	{28023, 25012, "紫光龙", RankA, []Talent{light("勇气", 7), shine("勇气", 7), shine("材料", 7)}},
	{28031, 25020, "圣诞麋鹿", RankA, []Talent{shine("材料", 7), shine("积分", 7), light("勇气", 7)}},
	{28032, 25021, "机甲蝎", RankA, []Talent{shine("亲密", 7), shine("积分", 7), light("糖币", 7)}},
	{28033, 25022, "幸运牛娃娃", RankA, []Talent{light("糖币", 7), shine("积分", 7), shine("亲密", 7)}},
	{28034, 25023, "丘比特", RankA, []Talent{shine("亲密", 7), shine("积分", 7), light("积分", 7)}},
	{28053, 25040, "嫦娥玉兔", RankA, []Talent{shine("亲密", 7), shine("积分", 7), shine("亲密", 7)}},
	{28054, 25044, "乖乖虎", RankA, []Talent{shine("糖币", 7), shine("积分", 7), shine("亲密", 7)}},
	{28055, 25050, "格里芬", RankA, []Talent{shine("亲密", 7), light("勇气", 7), light("糖币", 7)}},
	{28056, 25054, "肥胖龙", RankA, []Talent{light("积分", 7), shine("勇气", 7), shine("材料", 7)}},
	{28057, 25057, "独角兽", RankS, []Talent{shine("材料", 10), light("积分", 10), light("勇气", 10)}},

	{28029, 25018, "梦想宝宝", RankB, []Talent{light("勇气", 5), light("积分", 5)}},
	{28058, 25053, "贵妇犬", RankB, []Talent{shine("材料", 5), light("勇气", 5)}},
	{28024, 25013, "陆行鸟", RankB, []Talent{shine("糖币", 5), shine("勇气", 5)}},
	{28016, 25005, "黑暗火精灵", RankB, []Talent{light("积分", 5), light("亲密", 5)}},
	{28019, 25008, "流光龙", RankB, []Talent{light("勇气", 5), shine("勇气", 5)}},
	{28045, 25033, "饲养快女", RankB, []Talent{shine("积分", 5), light("勇气", 5)}},
	{28018, 25007, "小菜娃", RankB, []Talent{shine("亲密", 5), light("积分", 5)}},
	{28025, 25014, "粉便便", RankB, []Talent{shine("积分", 5), light("勇气", 5)}},
	{28028, 25017, "爱心宝宝", RankB, []Talent{shine("亲密", 5), shine("积分", 5)}},
	{28059, 25913, "孙小圣", RankB, []Talent{shine("积分", 5), shine("勇气", 5)}},
	{28060, 25911, "龙宝宝", RankB, []Talent{light("亲密", 5), light("积分", 5)}},
	{28061, 25903, "帝黑星", RankB, []Talent{light("积分", 5), shine("糖币", 5)}},
	{28062, 25041, "彩雀", RankB, []Talent{shine("糖币", 5), light("勇气", 5)}},
	{28063, 25910, "胖小丁", RankB, []Talent{shine("材料", 5), light("积分", 5)}},

	{28064, 25908, "宝石小鬼", RankC, []Talent{light("积分", 3)}},
	{28027, 25016, "咪咪猫", RankC, []Talent{light("勇气", 3)}},
	{28040, 25028, "No.1神兽", RankC, []Talent{shine("材料", 3)}},
	{28044, 25032, "螃蟹", RankC, []Talent{shine("积分", 3)}},
	{28046, 25034, "暗夜使者", RankC, []Talent{light("糖币", 3)}},
	{28065, 25045, "小蝴蝶", RankC, []Talent{light("积分", 3)}},
	{28066, 25047, "肥松鼠", RankC, []Talent{light("勇气", 3)}},
	{28067, 25052, "外星人", RankC, []Talent{shine("材料", 3)}},
	{28068, 25056, "龙猫", RankC, []Talent{light("积分", 3)}},
	{28069, 25058, "幽灵王子", RankC, []Talent{light("勇气", 3)}},
	{28070, 25901, "毛毛兽", RankC, []Talent{light("积分", 3)}},
	{28071, 25902, "树苗", RankC, []Talent{shine("勇气", 3)}},
	{28072, 25905, "酷比兔子", RankC, []Talent{shine("材料", 3)}},
	{28073, 25907, "糖果国王", RankC, []Talent{light("积分", 3)}},

	{28074, 25055, "新年兔子", RankD, []Talent{light("勇气", 3)}},
	{28014, 25004, "爱情酷比", RankD, nil},
	{28043, 25031, "红包Q", RankD, nil},
	{28008, 25114, "布鲁斯", RankD, nil},
	{28013, 25096, "恩佐", RankD, nil},
	{28010, 25072, "善战的恶魔", RankD, nil},
	{28075, 25051, "私房猫", RankD, nil},
	{28076, 25048, "飞骷髅", RankD, nil},
	{28077, 25046, "小雪兔", RankD, nil},
	{28078, 25035, "炯炯有神", RankD, nil},
	{28038, 25026, "爱情Q哥", RankD, nil},
	{28039, 25027, "爱情Q妹", RankD, nil},
	{28006, 25038, "勤劳米多", RankD, nil},
	{28036, 25024, "旺旺狗", RankD, nil},
	// Authored Hellfire Dragon: availability is GM gifting until a drop/shop
	// rule is reviewed. Keep the historical BOSS pools unchanged.
	{28079, 25914, "地狱火龙", RankS, []Talent{shine("糖币", 10), light("勇气", 10), shine("勇气", 10)}},
	// Exclusive drops: stage-five Desert Knight 1%, Water 11 sailor 0.1%.
	{28080, 25915, "沙漠乔驼", RankS, []Talent{light("积分", 10), light("糖币", 10), shine("糖币", 10)}},
	// Authored cats are GM-preview pets; no automatic drops or release bonuses yet.
	{28081, 25916, "幽糖巫喵", RankB, []Talent{light("糖币", 5), shine("亲密", 5)}},
	{28082, 25917, "绯月魅喵", RankA, []Talent{shine("亲密", 7), shine("糖币", 7), light("积分", 7)}},
	{28083, 25918, "霜月猫爵", RankS, []Talent{shine("积分", 10), shine("勇气", 10), shine("材料", 10)}},
	{28084, 25919, "夜幕猫爵", RankA, []Talent{shine("积分", 7), light("勇气", 7), shine("材料", 7)}},
	{LittleLoliCardItemID, 25049, "小萝莉", RankA, []Talent{shine("积分", 7), shine("亲密", 7), light("糖币", 7)}},
	{StarfleeceCardItemID, StarfleecePetTypeID, "缀夜星", RankS, []Talent{shine("亲密", 10), light("积分", 10), shine("糖币", 10)}},
}

var sRankBossAssignments = map[string][]uint16{
	"first_mate":        {28052},
	"hook":              {28057, 28049},
	"great_nian":        {28047, 28042},
	"christmas_griffin": {28026},
	"ghost_griffin":     {28050},
	"rooney":            {28041, 28051},
	"golden_prince":     {StarfleeceCardItemID},
}

func All() []Pet {
	result := make([]Pet, len(catalog))
	for i := range catalog {
		result[i] = catalog[i]
		result[i].Talents = append([]Talent(nil), catalog[i].Talents...)
	}
	return result
}

func ByRank(rank Rank) []Pet {
	result := make([]Pet, 0)
	for _, pet := range catalog {
		if pet.Rank == rank {
			pet.Talents = append([]Talent(nil), pet.Talents...)
			result = append(result, pet)
		}
	}
	return result
}

func ByPetType(petTypeID uint32) (Pet, bool) {
	for _, pet := range catalog {
		if pet.PetTypeID == petTypeID {
			pet.Talents = append([]Talent(nil), pet.Talents...)
			return pet, true
		}
	}
	return Pet{}, false
}

func ByCardItem(itemID uint16) (Pet, bool) {
	for _, pet := range catalog {
		if pet.CardItemID == itemID {
			pet.Talents = append([]Talent(nil), pet.Talents...)
			return pet, true
		}
	}
	return Pet{}, false
}

func SRankForBoss(candidateID string) []Pet {
	itemIDs := sRankBossAssignments[candidateID]
	result := make([]Pet, 0, len(itemIDs))
	for _, itemID := range itemIDs {
		if pet, ok := ByCardItem(itemID); ok {
			result = append(result, pet)
		}
	}
	return result
}

func IsPlanCard(itemID uint32) bool {
	if itemID > 0xffff {
		return false
	}
	_, ok := ByCardItem(uint16(itemID))
	return ok
}

// IsPreviewCard marks pets held out of shared Boss pools and permanent codex
// rewards. A named Boss pool can still opt in to one of these pets.
func IsPreviewCard(id uint16) bool { return (id >= 28081 && id <= 28084) || id == StarfleeceCardItemID }

// BossPoolByRank preserves the reviewed historical BOSS distribution.
func BossPoolByRank(rank Rank) []Pet {
	result := make([]Pet, 0)
	for _, p := range ByRank(rank) {
		if !IsPreviewCard(p.CardItemID) && p.CardItemID != LittleLoliCardItemID {
			result = append(result, p)
		}
	}
	return result
}
