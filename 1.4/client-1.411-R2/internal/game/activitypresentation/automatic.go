package activitypresentation

import (
	"fmt"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/mapdata"
	"strconv"
	"strings"
	"time"
)

func automaticLines(c activities.Config, name func(uint16) string) []Line {
	var out []Line
	module := "time"
	add := func(heading bool, text string) {
		style := 0
		if heading {
			style = 1
		}
		out = append(out, wrap(text, style, module)...)
	}
	stamp := func(t time.Time) string { return t.In(activities.Beijing).Format("2006/01/02 15:04") }
	chance := func(b uint32) string { return strconv.FormatFloat(float64(b)/100, 'f', -1, 64) + "%" }
	quantityText := func(d activities.DropRule) string {
		if d.SaturdayQuantity == nil && d.SundayQuantity == nil {
			return fmt.Sprintf("%d个", d.Quantity)
		}
		saturday, sunday := d.Quantity, d.Quantity
		if d.SaturdayQuantity != nil {
			saturday = *d.SaturdayQuantity
		}
		if d.SundayQuantity != nil {
			sunday = *d.SundayQuantity
		}
		return fmt.Sprintf("平日%d个、周六%d个、周日%d个", d.Quantity, saturday, sunday)
	}
	hasQuantity := func(d activities.DropRule) bool {
		return d.Quantity > 0 || d.SaturdayQuantity != nil && *d.SaturdayQuantity > 0 || d.SundayQuantity != nil && *d.SundayQuantity > 0
	}
	amounts := func(items []activities.ItemAmount) string {
		var parts []string
		for _, i := range items {
			parts = append(parts, fmt.Sprintf("%s×%d", name(i.ItemID), i.Quantity))
		}
		return strings.Join(parts, "、")
	}
	reward := func(r activities.Reward) string {
		s := amounts(r.Items)
		if r.Money > 0 {
			if s != "" {
				s += "、"
			}
			s += fmt.Sprintf("糖币×%d", r.Money)
		}
		return s
	}
	if l := c.Lottery; c.Kind == "lottery" && l != nil {
		add(true, "活动时间（北京时间）")
		add(false, stamp(c.StartsAt)+" 至 "+stamp(c.ClaimEndsAt))
		if !c.ClaimEnabled {
			add(false, "抽奖当前已暂停。")
		}
		module = "lottery"
		add(true, "抽取与奖励")
		add(false, fmt.Sprintf("单抽%d糖币，十连%d糖币。", l.Price, uint64(l.Price)*10))
		add(false, "每抽1项奖励，单抽与十连共用保底。")
		module = "pity"
		add(true, "首次保底")
		target := "保底奖励"
		for _, p := range l.Prizes {
			if p.ID == l.RarePrizeID {
				target = p.Title
				if strings.TrimSpace(target) == "" {
					target = reward(p.Reward)
				}
				break
			}
		}
		if l.FirstRarePity > 1 {
			add(false, fmt.Sprintf("本期前%d抽未获得%s，", l.FirstRarePity-1, target))
		}
		add(false, fmt.Sprintf("第%d抽必得%s。", l.FirstRarePity, target))
		add(false, "提前获得即完成本期首次保底。")
		if l.HasUniquePrizes() {
			add(false, "每轮唯一奖抽中后退出本轮奖池。")
			add(false, "本轮唯一奖全部抽齐后自动开启下一轮。")
			add(false, "可重复奖每抽正常发放，不影响轮次完成。")
			add(false, "剩余奖项按原权重重新分配概率。")
			add(false, "换轮不重置本期首次保底。")
		} else {
			add(false, "保底完成后仍可重复抽中奖池奖励。")
		}
		// Derive authoritative rules from effective fields. Legacy descriptions
		// can contain outdated prices/targets, so never substitute them here.
		if c.Notice != nil || c.NoticeDraft != nil {
			module = "prizes"
			add(true, "本期奖池")
			for _, p := range l.Prizes {
				add(false, fmt.Sprintf("%s奖：%s；初始概率%s。", p.DisplayGrade(), reward(p.Reward), chance(p.Weight)))
				if p.UniquePerRound {
					add(false, "该奖项每轮限中一次。")
				}
			}
		}
		return out
	}
	add(true, "活动时间（北京时间）")
	add(false, "开始："+stamp(c.StartsAt))
	add(false, "获取截止："+stamp(c.EarnEndsAt))
	add(false, "兑换截止："+stamp(c.ClaimEndsAt))
	if !c.ClaimEnabled {
		add(false, "领取、购买及兑换当前已暂停。")
	}
	if !c.DropEnabled {
		add(false, "对局掉落当前已暂停。")
	}
	// Rules are generated from effective fields, not the legacy free-form
	// description (which may still mention dates or prices from an earlier revision).
	module = "daily"
	if c.Login != nil || c.Buy != nil {
		add(true, "每日领取与购买")
		if r := c.Login; r != nil {
			add(false, fmt.Sprintf("每日手动领取%s×%d，掉落截止前可领。", name(r.ItemID), r.Quantity))
		}
		if r := c.Buy; r != nil {
			add(false, fmt.Sprintf("%s每个%d糖币，每日额外限购%d个，兑换截止前可购买。", name(r.ItemID), r.UnitPrice, r.DailyLimit))
		}
		add(false, "每日次数按北京时间零点重置；领取、购买不占对局掉落额度。")
	}
	module = "drops"
	for _, d := range c.DropSources {
		if c.BossDrops != nil && (d.Source == activities.SourceBoss5 || d.Source == activities.SourceBossHigh) {
			add(true, c.PoolLabel(d.Source))
			if d.DailyLimit == 0 {
				add(false, "此池不限个人每日拾取数量。")
			} else {
				add(false, fmt.Sprintf("个人每日最多拾取%d个；此池下所有BOSS条目与对应探险掉落共用额度，换BOSS不重置。", d.DailyLimit))
			}
			continue
		}
		label := map[string]string{"competitive": "普通竞技", "boss5": "五格 BOSS", "boss_high": "指定高阶 BOSS"}[d.Source]
		if label == "" {
			label = d.Source
		}
		if !hasQuantity(d) || d.ChanceBPS == 0 {
			continue
		}
		add(true, label)
		limit := "个人每日不限拾取数量"
		if d.QuotaSource != "" {
			limit = "计入" + c.PoolLabel(d.QuotaSource)
		} else if d.DailyLimit > 0 {
			limit = fmt.Sprintf("个人每日上限%d个", d.DailyLimit)
		}
		if d.SaturdayQuantity == nil && d.SundayQuantity == nil {
			add(false, fmt.Sprintf("每次%s概率，全队共掉%s×%d；%s。", chance(d.ChanceBPS), name(d.ItemID), d.Quantity, limit))
		} else {
			add(false, fmt.Sprintf("每次%s概率，全队%s掉落%s；%s。", chance(d.ChanceBPS), quantityText(d), name(d.ItemID), limit))
		}
		add(false, fmt.Sprintf("开局及掉落判定时至少%d名真人；留在本局的观战玩家计入，AI不计入。", d.MinRealPlayers))
		if d.Source == activities.SourceCompetitive {
			add(false, fmt.Sprintf("开局满%d秒判定一次，有机会由彩雀投放；谁拾取归谁，提前结束不补发，BOSS房不叠加。", c.CarrierSettings().CompetitiveDelaySeconds))
		} else {
			add(false, "击杀符合条件的 BOSS 时判定。")
			if d.MinElapsedSeconds > 0 {
				add(false, fmt.Sprintf("本局必须超过%d秒；按服务端耗时校验，恰好%d秒不掉落。", d.MinElapsedSeconds, d.MinElapsedSeconds))
			}
		}
		if len(d.BossIDs) > 0 {
			var bosses []string
			for _, id := range d.BossIDs {
				label := id
				if b, ok := mapdata.LookupCompetitiveBossCandidate(id); ok {
					label = b.Name
				}
				bosses = append(bosses, label)
			}
			add(false, "适用 BOSS："+strings.Join(bosses, "、"))
		}
	}
	if c.BossDrops != nil {
		add(true, "竞技BOSS独立掉落")
		if c.BossDrops.Ground {
			add(false, "击杀符合条件的BOSS后判定，命中直接落地。")
		}
		add(false, "按下列地图和BOSS判定；每局每条材料判定一次。")
		for _, b := range c.BossDrops.Bosses {
			if !b.Enabled {
				continue
			}
			label := b.BossID
			if info, ok := mapdata.LookupCompetitiveBossCandidate(b.BossID); ok {
				label = info.Name
			}
			add(true, label)
			if b.MinElapsedSeconds > 0 {
				add(false, fmt.Sprintf("本局必须超过%d秒才可掉落。", b.MinElapsedSeconds))
			}
			for _, e := range b.Drops {
				d, ok := c.Drop(activities.BossDropSource(b.BossID, e.ID))
				if !ok || !hasQuantity(d) || d.ChanceBPS == 0 {
					continue
				}
				label := name(d.ItemID)
				if e.MapID != 0 {
					mapNames := map[uint32]string{217: "黄金甲外城", 218: "黄金甲内城", 310: "沙漠10", 311: "爱的考验"}
					mapName := mapNames[e.MapID]
					if mapName == "" {
						mapName = fmt.Sprintf("地图%d", e.MapID)
					}
					label = mapName + " " + label
				}
				add(false, fmt.Sprintf("%s：%s概率，全队%s；开局及判定时至少%d名真人；计入%s。", label, chance(d.ChanceBPS), quantityText(d), d.MinRealPlayers, c.PoolLabel(e.QuotaSource)))
			}
		}
	}
	module = "adventure"
	if a := c.Adventure; a != nil && a.Enabled {
		add(true, "探险最终关")
		add(false, fmt.Sprintf("整条路线最终关成功通关时，仅判定一次该路线配置的材料；至少%d名真人。", a.MinRealPlayers))
		if c.BossDrops != nil {
			pools := c.PoolLabel(activities.SourceBoss5)
			if _, ok := c.Drop(activities.SourceBossHigh); ok {
				pools += "、" + c.PoolLabel(activities.SourceBossHigh)
			}
			add(false, fmt.Sprintf("探险材料计入%s，与同池对局掉落共用每日额度。", pools))
		} else {
			add(false, "糖果与五格 BOSS、礼盒与高阶 BOSS 共用对应材料的每日额度。")
		}
		names := map[uint32]string{}
		for _, r := range activities.AdventureRoutes() {
			names[r.ID] = r.Name
		}
		for _, r := range a.Routes {
			if !r.Enabled {
				continue
			}
			first := true
			for _, source := range []string{activities.SourceAdventureCandy, activities.SourceAdventureBox} {
				if d, ok := c.AdventureDrop(r.RouteID, source); ok && d.ChanceBPS > 0 && hasQuantity(d) {
					if first {
						add(true, names[r.RouteID])
						first = false
					}
					add(false, fmt.Sprintf("%s：%s概率，全队%s。", name(d.ItemID), chance(d.ChanceBPS), quantityText(d)))
				}
			}
		}
	}
	module = "pickup"
	if len(c.DropSources) > 0 {
		add(true, "拾取规则")
		add(false, "全队共享地面掉落，谁拾取归谁；数量不受宠物、图鉴材料加成。")
		add(false, "服务器确认拾取即入账，死亡、退出或掉线仍保留。")
		for _, source := range c.DropSources {
			if source.DailyLimit > 0 {
				add(false, "达到对应每日拾取上限后停止领取。 ")
				break
			}
		}
		add(false, "被炸消失不补发；按正常结束时机结算，不为拾取延长对局。")
	}
	module = "offers"
	for _, o := range c.Offers {
		add(true, o.Title)
		cost := amounts(o.Costs)
		if cost == "" {
			cost = "免费"
		}
		add(false, "消耗："+cost)
		add(false, "获得："+reward(o.Reward))
		if c.ID == activities.HalloweenID && len(o.Reward.Items) == 1 {
			if grade := map[uint16]string{28081: "B", 28082: "A", 28083: "S"}[o.Reward.Items[0].ItemID]; grade != "" {
				add(false, "宠物等级："+grade+"级")
			}
		}
		if limit := o.PeriodLimit(); limit == 1 {
			add(false, "每账号本期限兑换一次。")
		} else if limit > 1 {
			add(false, fmt.Sprintf("每账号本期限兑换%d次。", limit))
		}
		if o.DurationDays > 0 {
			add(false, fmt.Sprintf("奖励道具有效期%d天。", o.DurationDays))
		}
	}
	module = "convert"
	if r := c.Convert; r != nil {
		add(true, "材料换糖币")
		add(false, stamp(r.StartsAt)+" 至 "+stamp(r.EndsAt))
		add(false, fmt.Sprintf("玩家手动兑换，每个%s换%d糖币，零头可兑换。", name(r.ItemID), r.UnitMoney))
	}
	module = "cleanup"
	if !c.CleanupAt.IsZero() && len(c.CleanupItemIDs) > 0 {
		add(true, "活动材料清理")
		add(false, "清理时间："+stamp(c.CleanupAt))
		var parts []string
		for _, id := range c.CleanupItemIDs {
			parts = append(parts, name(id))
		}
		add(false, "清理："+strings.Join(parts, "、"))
	}
	return out
}
