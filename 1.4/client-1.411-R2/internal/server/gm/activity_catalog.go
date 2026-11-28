package gm

import (
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/functionitem"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/mapdata"
	"sort"
)

func (s *Server) knownItem(id uint32) (itemcatalog.Entry, bool) {
	if item, ok := s.itemByID[id]; ok {
		return item, true
	}
	if s.activityContent != nil {
		return s.activityContent.KnownItem(id)
	}
	return itemcatalog.Entry{}, false
}
func (s *Server) allItems() []itemcatalog.Entry {
	out := append([]itemcatalog.Entry(nil), s.items...)
	if s.activityContent != nil {
		out = append(out, s.activityContent.Items()...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (s *Server) activityMaterial(id uint16) bool {
	return activities.IsBuiltInMaterial(id) || s.activityContent != nil && s.activityContent.IsMaterial(id)
}
func (s *Server) validateActivityItems(c activities.Config) error {
	if activities.IsCardLottery(c.Kind) {
		if err := c.Validate(); err != nil {
			return err
		}
		for _, prize := range c.Lottery.Prizes {
			id := prize.Reward.Items[0].ItemID
			entry, ok := s.knownItem(uint32(id))
			if c.Kind == activities.BubbleLotteryKind && (!ok || entry.RegistryCategory != "bomb") {
				return fmt.Errorf("物品 %d 不是已登记的可穿戴糖泡", id)
			}
			if c.Kind == activities.WingLotteryKind {
				switch entry.RegistryCategory {
				case "fpack", "cap", "huanying", "footprint":
					if ok {
						continue
					}
				}
				return fmt.Errorf("物品 %d 不是已登记的翅膀、帽子、幻影或脚印", id)
			}
		}
	}
	if err := s.validateActivityNotice(c); err != nil {
		return err
	}
	// Bound the actual legacy client payload, including item names in bundle
	// descriptions. The client reassembles at most 64 fragments of 160 bytes.
	budget := 1400
	text := func(value string) error {
		b, e := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(value))
		if e != nil {
			return fmt.Errorf("活动文字含旧客户端无法显示的字符")
		}
		budget += len(b)
		return nil
	}
	for _, v := range []string{c.ID, c.Title, c.Description} {
		if err := text(v); err != nil {
			return err
		}
	}
	for _, o := range c.Offers {
		budget += 200
		if err := text(o.Title); err != nil {
			return err
		}
		budget += len(o.ID)
		for _, items := range [][]activities.ItemAmount{o.Costs, o.Reward.Items} {
			for _, v := range items {
				budget += 24
				if x, ok := s.knownItem(uint32(v.ItemID)); ok {
					if err := text(x.Name); err != nil {
						return err
					}
				}
			}
		}
	}
	if c.Lottery != nil {
		for _, p := range c.Lottery.Prizes {
			budget += 140 + len(p.ID)
			if err := text(p.Title); err != nil {
				return err
			}
			for _, v := range p.Reward.Items {
				budget += 24
				if x, ok := s.knownItem(uint32(v.ItemID)); ok {
					if err := text(x.Name); err != nil {
						return err
					}
				}
			}
		}
	}
	if c.BossDrops != nil {
		ids := map[uint16]bool{}
		for _, b := range c.BossDrops.Bosses {
			for _, e := range b.Drops {
				ids[e.ItemID] = true
			}
		}
		budget += len(ids) * 40 // additional balance rows; rule text is independently paginated
	}
	budget += len(c.DropSources) * 160
	if budget > 10000 {
		return fmt.Errorf("单个活动的显示内容过多，请拆分为多个活动")
	}
	check := func(id uint16) error {
		if err := functionitem.ValidateStockReward(id); err != nil {
			return err
		}
		if _, ok := s.knownItem(uint32(id)); !ok {
			return fmt.Errorf("物品 %d 尚未注册或发布资源", id)
		}
		return nil
	}
	for _, id := range c.CleanupItemIDs {
		if !s.activityMaterial(id) {
			return fmt.Errorf("限时清理仅允许专用活动材料：%d", id)
		}
	}
	for _, d := range c.DropSources {
		if d.Quantity > 32 {
			return fmt.Errorf("每次活动投放最多32个材料")
		}
		if !s.activityMaterial(d.ItemID) {
			return fmt.Errorf("对局掉落必须选择已发布的活动材料：%d", d.ItemID)
		}
		switch d.Source {
		case activities.SourceCompetitive:
			if d.DelayMinSeconds < 1 || d.DelayMaxSeconds > 3600 {
				return fmt.Errorf("飞鸟投放时间必须在1至3600秒内")
			}
		case activities.SourceBoss5, activities.SourceBossHigh:
			if c.BossDrops == nil && len(d.BossIDs) == 0 {
				return fmt.Errorf("BOSS掉落需要指定BOSS")
			}
		default:
			return fmt.Errorf("当前客户端不支持掉落来源 %s", d.Source)
		}
	}
	if c.BossDrops != nil {
		for _, b := range c.BossDrops.Bosses {
			if _, ok := mapdata.LookupCompetitiveBossCandidate(b.BossID); !ok {
				return fmt.Errorf("未知竞技BOSS：%s", b.BossID)
			}
			for _, e := range b.Drops {
				if e.MapID != 0 {
					bound := false
					for _, candidate := range mapdata.LookupCompetitiveBossCandidates(e.MapID) {
						bound = bound || candidate.ID == b.BossID
					}
					if !bound {
						return fmt.Errorf("地图 %d 未绑定 BOSS %s", e.MapID, b.BossID)
					}
				}
				if !s.activityMaterial(e.ItemID) {
					return fmt.Errorf("BOSS掉落必须选择已发布的活动材料：%d", e.ItemID)
				}
			}
		}
	}
	if c.Login != nil {
		if err := check(c.Login.ItemID); err != nil {
			return err
		}
	}
	if c.Buy != nil {
		if err := check(c.Buy.ItemID); err != nil {
			return err
		}
	}
	if c.Convert != nil {
		if err := check(c.Convert.ItemID); err != nil {
			return err
		}
	}
	for _, o := range c.Offers {
		for _, v := range o.Costs {
			if err := check(v.ItemID); err != nil {
				return err
			}
		}
		for _, v := range o.Reward.Items {
			if err := check(v.ItemID); err != nil {
				return err
			}
		}
	}
	if c.Lottery != nil {
		for _, p := range c.Lottery.Prizes {
			for _, v := range p.Reward.Items {
				if err := check(v.ItemID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
