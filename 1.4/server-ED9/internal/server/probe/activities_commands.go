package probe

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"sort"
	"strconv"
	"strings"
	"time"
)

// activityActionReason keeps the machine error type for the server log while
// giving the native activity page a short Chinese reason. Only the two known
// business failures are translated; every other error keeps its own text so an
// unexpected internal failure is never hidden.
func activityActionReason(err error) string {
	switch {
	case errors.Is(err, persistence.ErrInsufficientGameMoney):
		return "糖币不足"
	case errors.Is(err, persistence.ErrInventoryItemMissing):
		return "活动材料不足"
	default:
		return err.Error()
	}
}

func activityText(s string) string {
	return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(s)
}
func activityRow(values ...any) string {
	ss := make([]string, len(values))
	for i, v := range values {
		ss[i] = activityText(fmt.Sprint(v))
	}
	return strings.Join(ss, "\t")
}
func flag(v bool) int {
	if v {
		return 1
	}
	return 0
}
func activityPackets(uin uint32, rid, text string) ([]string, error) {
	b, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
	if err != nil {
		return nil, err
	}
	const size = 160
	count := (len(b) + size - 1) / size
	if count == 0 {
		count = 1
	}
	if count > 64 {
		return nil, fmt.Errorf("活动内容超过客户端显示容量")
	}
	out := make([]string, 0, count)
	for n := 0; n < count; n++ {
		start := n * size
		end := min(start+size, len(b))
		out = append(out, fmt.Sprintf("QQTACT1|%d|%s|%d|%d|%s", uin, rid, n+1, count, hex.EncodeToString(b[start:end])))
	}
	return out, nil
}
func (server *Server) sendActivityRows(session *connectionSession, uin uint32, rid string, rows []string) {
	packets, err := activityPackets(uin, rid, strings.Join(rows, "\n"))
	if err != nil {
		packets, _ = activityPackets(uin, rid, activityRow("result", 0, err.Error(), 0, 0))
	}
	for _, message := range packets {
		server.sendChatNotifications([]*connectionSession{session}, "qqt_activity_state", func(template []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(template, message)
		})
	}
	server.log(logEvent{Level: "info", Event: "activity_result_dispatched", AccountID: fmt.Sprint(uin), MessageID: rid,
		Result: fmt.Sprintf("fragments=%d", len(packets))})
}
func activityRewardFirst(r activities.Reward) (uint16, uint32) {
	if len(r.Items) > 0 {
		return r.Items[0].ItemID, r.Items[0].Quantity
	}
	return 0, r.Money
}
func activityListRows(configs []activities.Config, at time.Time, offset int) []string {
	return activityChannelRows(configs, at, offset, false)
}

// The client starts hidden. This short lease never exceeds the configured end.
func luckyStarEntryRow(configs []activities.Config, at time.Time) string {
	var remaining time.Duration
	for _, c := range configs {
		if c.Kind == "lottery" && c.Lottery != nil && c.Visible(at) {
			remaining = max(remaining, c.ClaimEndsAt.Sub(at))
		}
	}
	ms := min(remaining, 30*time.Second).Milliseconds()
	return activityRow("lottery-entry", flag(ms > 0), ms)
}
func activityChannelRows(configs []activities.Config, at time.Time, offset int, lottery bool) []string {
	visible := []activities.Config{}
	for _, c := range configs {
		if !activities.IsCardLottery(c.Kind) && c.Visible(at) && (c.Kind == "lottery") == lottery {
			visible = append(visible, c)
		}
	}
	rows := []string{}
	end := min(offset+16, len(visible))
	for i := offset; i < end; i++ {
		c := visible[i]
		summary := []rune(c.Description)
		if len(summary) > 48 {
			summary = append(summary[:48], '…')
		}
		rows = append(rows, activityRow("activity", c.ID, c.Revision, c.Title, string(summary)))
	}
	if end < len(visible) {
		rows = append(rows, activityRow("more", end))
	}
	if len(rows) == 0 {
		rows = append(rows, activityRow("result", 1, "暂无开放活动", 0, 0))
	}
	return rows
}
func activityStateRows(cfg activities.Config, s activities.State, at time.Time, names ...func(uint16) string) []string {
	name := func(id uint16) string {
		if len(names) > 0 {
			return names[0](id)
		}
		return fmt.Sprintf("物品%d", id)
	}
	rows := []string{activityRow("state", cfg.ID, cfg.Revision, at.Unix(), cfg.Title, cfg.StartsAt.In(activities.Beijing).Format("01月02日 15:04")+" 至 "+cfg.ClaimEndsAt.In(activities.Beijing).Format("01月02日 15:04"), cfg.Description), activityRow("wallet", s.Balance, s.Inventory[activities.CandyID], s.Inventory[activities.GiftBoxID])}
	if activities.IsCardLottery(cfg.Kind) {
		return append(rows, bubbleLotteryStateRows(cfg, s, at)...)
	}
	materialIDs := map[uint16]bool{}
	if cfg.Login != nil {
		materialIDs[cfg.Login.ItemID] = true
	}
	if cfg.Buy != nil {
		materialIDs[cfg.Buy.ItemID] = true
	}
	if cfg.Convert != nil {
		materialIDs[cfg.Convert.ItemID] = true
	}
	for _, d := range cfg.DropSources {
		materialIDs[d.ItemID] = true
	}
	for _, o := range cfg.Offers {
		for _, c := range o.Costs {
			materialIDs[c.ItemID] = true
		}
	}
	if cfg.BossDrops != nil {
		for _, b := range cfg.BossDrops.Bosses {
			for _, e := range b.Drops {
				materialIDs[e.ItemID] = true
			}
		}
	}
	ordered := make([]int, 0, len(materialIDs))
	for id := range materialIDs {
		ordered = append(ordered, int(id))
	}
	sort.Ints(ordered)
	for _, id := range ordered {
		rows = append(rows, activityRow("balance", id, s.Inventory[uint16(id)]))
	}
	open := cfg.ClaimOpen(at)
	action := func(key, label string, cost uint16, n uint32, reward uint16, q, used, limit uint32, enabled bool, note string) {
		rows = append(rows, activityRow("action", key, label, cost, n, reward, q, used, limit, flag(enabled), note))
	}
	if r := cfg.Login; r != nil {
		used := s.DailyCounts["login"]
		action("signin", "每日签到", 0, 0, r.ItemID, r.Quantity, used, 1, open && cfg.EarnOpen(at) && used == 0, "每日手动领取，独立于掉落额度")
	}
	if r := cfg.Buy; r != nil {
		used := s.DailyCounts["buy"]
		action("buy-candy", "购买"+name(r.ItemID), 0, r.UnitPrice, r.ItemID, 1, used, r.DailyLimit, open && used < r.DailyLimit, "按每份计价；购买额度独立计算")
	}
	for _, d := range cfg.DropSources {
		if d.DailyLimit == 0 {
			continue
		}
		label := map[string]string{"competitive": "普通竞技", "boss5": "五格 BOSS", "boss_high": "指定高阶 BOSS"}[d.Source]
		if cfg.Adventure != nil && cfg.Adventure.Enabled {
			if d.Source == activities.SourceBoss5 {
				label = "五格 BOSS / 探险糖果"
			}
			if d.Source == activities.SourceBossHigh {
				label = "高阶 BOSS / 探险礼盒"
			}
		}
		if cfg.BossDrops != nil && (d.Source == activities.SourceBoss5 || d.Source == activities.SourceBossHigh) {
			label = cfg.PoolLabel(d.Source)
		}
		if label == "" {
			label = d.Source
		}
		rows = append(rows, activityRow("quota", d.Source, label, s.DailyCounts["drop:"+d.Source], d.DailyLimit))
	}
	claimed := map[string]bool{}
	for _, id := range s.ClaimedOffers {
		claimed[id] = true
	}
	for _, o := range cfg.Offers {
		var cost uint16
		var n uint32
		if len(o.Costs) > 0 {
			cost, n = o.Costs[0].ItemID, o.Costs[0].Quantity
		}
		reward, q := activityRewardFirst(o.Reward)
		limit := o.PeriodLimit()
		used := s.OfferClaims[o.ID]
		if used == 0 && claimed[o.ID] {
			used = 1
		}
		note := "本账号本期限兑换一次"
		if limit != 1 {
			note = fmt.Sprintf("本账号本期限兑换%d次", limit)
		}
		if o.DurationDays != 0 {
			note += fmt.Sprintf("，有效期%d天", o.DurationDays)
		}
		amounts := func(items []activities.ItemAmount) string {
			values := make([]string, 0, len(items))
			for _, v := range items {
				values = append(values, fmt.Sprintf("%s×%d", name(v.ItemID), v.Quantity))
			}
			return strings.Join(values, "、")
		}
		if len(o.Costs) > 1 {
			note += "；消耗：" + amounts(o.Costs)
		}
		if len(o.Reward.Items) > 1 || o.Reward.Money > 0 {
			note += "；获得：" + amounts(o.Reward.Items)
			if o.Reward.Money > 0 {
				note += fmt.Sprintf(" 糖币×%d", o.Reward.Money)
			}
		}
		action("exchange-"+o.ID, o.Title, cost, n, reward, q, used, limit, open && used < limit, note)
	}
	if r := cfg.Convert; r != nil {
		enabled := open && !at.Before(r.StartsAt) && at.Before(r.EndsAt) && s.Inventory[r.ItemID] > 0
		action("cashout", name(r.ItemID)+"换糖币", r.ItemID, 1, 0, r.UnitMoney, 0, 0, enabled, "开放时间 "+r.StartsAt.In(activities.Beijing).Format("01/02 15:04")+" 至 "+r.EndsAt.In(activities.Beijing).Format("01/02 15:04")+"，按每个材料折算")
	}
	if l := cfg.Lottery; l != nil {
		won := map[string]bool{}
		for _, id := range s.RoundPrizes {
			won[id] = true
		}
		pool := l.RoundPool(won)
		round := s.LotteryRound
		if round == 0 {
			round = 1
		}
		rows = append(rows, activityRow("lottery-round", round))
		base := uint32(0)
		for _, p := range l.Prizes {
			if p.ID == l.RarePrizeID {
				base = p.Weight
			}
			id, q := activityRewardFirst(p.Reward)
			descriptions := []string{}
			for _, v := range p.Reward.Items {
				description := fmt.Sprintf("%s×%d", name(v.ItemID), v.Quantity)
				if p.DurationDays != 0 {
					description += fmt.Sprintf("（%d天）", p.DurationDays)
				} else if _, pet := petplan.ByCardItem(v.ItemID); pet {
					description += "（永久）"
				}
				descriptions = append(descriptions, description)
			}
			if p.Reward.Money > 0 {
				descriptions = append(descriptions, fmt.Sprintf("糖币×%d", p.Reward.Money))
			}
			rows = append(rows, activityRow("prize", p.ID, strings.Join(descriptions, "、"), id, q, p.Weight, p.DisplayGrade()))
			activeWeight := p.Weight
			if p.UniquePerRound && won[p.ID] {
				activeWeight = 0
			}
			rows = append(rows, activityRow("prize-state", p.ID, flag(p.UniquePerRound), flag(p.UniquePerRound && won[p.ID]), activeWeight, pool.TotalWeight()))
		}
		rows = append(rows, activityRow("lottery", l.Price, base, l.FirstRarePity, s.DrawCount, flag(s.FirstRareObtained), flag(open)))
		note := "首次保底完成后仍可自然重复获得宠物卡"
		if l.HasUniquePrizes() {
			note = "本轮唯一奖抽齐后自动进入下一轮，首次保底按本期累计"
		}
		if cfg.ID == activities.LuckyStarID {
			note += "；30天外观十连为180天"
		}
		action("draw", "抽取一次", 0, l.Price, 0, 0, 0, 0, open && pool.TotalWeight() > 0, note)
	}
	return rows
}
func (server *Server) handleActivitiesCommand(session *connectionSession, response []byte, args []string) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_activities"}
	if len(args) == 2 && args[1] == "pet-eggs-v1" {
		if session != nil && session.UIN != 0 && server.validateMatchInputConnection(session) == nil {
			session.petEggsReady.Store(true)
			result.result = "qqt_pet_egg_capability"
		}
		return result
	}
	if session == nil || session.UIN == 0 || len(args) < 3 || len(args[1]) != 32 {
		return result
	}
	if _, err := hex.DecodeString(args[1]); err != nil {
		return result
	}
	modern := ((args[2] == "view" && len(args) == 5) || (args[2] == "act" && len(args) == 8)) && args[len(args)-1] == "ui2"
	if modern {
		args = args[:len(args)-1]
	}
	uin, rid := session.UIN, args[1]
	now := time.Now()
	rows := []string{}
	var changed []uint16
	fail := func(err error) { rows = append(rows, activityRow("result", 0, activityActionReason(err), 0, 0)) }
	players, err := server.players()
	if err != nil {
		fail(err)
	} else {
		switch args[2] {
		case "bubble-lotteries", "wing-lotteries":
			if len(args) != 3 {
				fail(activities.ErrInvalid)
				break
			}
			kind := activities.BubbleLotteryKind
			if args[2] == "wing-lotteries" {
				kind = activities.WingLotteryKind
			}
			enabled, e := server.playerStore.CardLotteryEnabled(context.Background(), kind)
			if e != nil {
				fail(e)
				break
			}
			if !enabled {
				fail(activities.ErrCardLotteryClosed)
				break
			}
			cfgs, e := players.ListActivityConfigs(context.Background())
			if e != nil {
				fail(e)
				break
			}
			rows = cardLotteryEntryRows(kind, cfgs, now)
		case "lottery-entry":
			if len(args) != 3 {
				fail(activities.ErrInvalid)
				break
			}
			cfgs, e := players.ListActivityConfigs(context.Background())
			if e != nil {
				fail(e)
				break
			}
			rows = append(rows, luckyStarEntryRow(cfgs, now))
		case "list", "lotteries":
			if len(args) != 3 && len(args) != 4 {
				fail(activities.ErrInvalid)
				break
			}
			offset := uint64(0)
			if len(args) == 4 {
				offset, err = strconv.ParseUint(args[3], 10, 32)
				if err != nil || offset > 1000000 {
					fail(activities.ErrInvalid)
					break
				}
			}
			cfgs, e := players.ListActivityConfigs(context.Background())
			if e != nil {
				fail(e)
				break
			}
			rows = activityChannelRows(cfgs, now, int(offset), args[2] == "lotteries")
		case "view", "act", "rules":
			if len(args) < 4 || !activities.ValidID(args[3]) {
				fail(activities.ErrInvalid)
				break
			}
			cfg, e := players.GetActivityConfig(context.Background(), args[3])
			if e != nil {
				fail(e)
				break
			}
			cardID := activities.CardLotteryItemID(cfg.Kind)
			freeDraw := args[2] == "act" && len(args) == 7 && args[4] == "free-draw"
			if !cfg.Visible(now) && !(args[2] == "act" && (cardID != 0 || freeDraw)) {
				fail(activities.ErrClosed)
				break
			}
			if args[2] == "rules" {
				if cardID != 0 {
					enabled, e := server.playerStore.CardLotteryEnabled(context.Background(), cfg.Kind)
					if e != nil {
						fail(e)
						break
					}
					if !enabled {
						fail(activities.ErrCardLotteryClosed)
						break
					}
				}
				if len(args) != 6 && (len(args) != 7 || args[6] != "notice-v1") {
					fail(activities.ErrInvalid)
					break
				}
				offset, e := strconv.ParseUint(args[4], 10, 32)
				revision, re := strconv.ParseUint(args[5], 10, 64)
				if e != nil || re != nil || offset > 100000 {
					fail(activities.ErrInvalid)
					break
				}
				if revision != cfg.Revision {
					fail(activities.ErrRevisionConflict)
					break
				}
				rows = activityRulesPage(cfg, int(offset), server.activityItemName, len(args) == 7)
				break
			}
			if args[2] == "act" {
				if len(args) != 7 {
					fail(activities.ErrInvalid)
					break
				}
				if session.CurrentGameID != 0 {
					fail(fmt.Errorf("对局结束后可领取或兑换奖励"))
					break
				}
				quantity, e := strconv.ParseUint(args[5], 10, 32)
				if e != nil || quantity == 0 {
					fail(activities.ErrInvalid)
					break
				}
				revision, e := strconv.ParseUint(args[6], 10, 64)
				if e != nil || revision == 0 {
					fail(activities.ErrInvalid)
					break
				}
				req := activities.Request{ActivityID: cfg.ID, RequestID: rid, Quantity: uint32(quantity), ConfigRevision: revision}
				switch args[4] {
				case "signin":
					req.Action = "login"
				case "buy-candy":
					req.Action = "buy"
				case "cashout":
					req.Action = "convert"
				case "draw", "free-draw":
					req.Action = args[4]
				default:
					if strings.HasPrefix(args[4], "exchange-") {
						req.Action = "redeem"
						req.OfferID = strings.TrimPrefix(args[4], "exchange-")
					}
				}
				award, profile, e := players.ApplyActivityAction(context.Background(), uin, req, now)
				if e != nil {
					fail(e)
					server.log(logEvent{Level: "warn", Event: "activity_action_failed", AccountID: fmt.Sprint(uin), MessageID: rid,
						Result: req.Action, ErrorContext: e.Error()})
					if errors.Is(e, activities.ErrCardLotteryClosed) {
						break
					}
				} else {
					server.log(logEvent{Level: "info", Event: "activity_action_committed", AccountID: fmt.Sprint(uin), MessageID: rid,
						Result: fmt.Sprintf("action=%s activity=%s replay=%t elapsed_ms=%d", req.Action, cfg.ID, award.Replayed, time.Since(now).Milliseconds())})
					session.replaceProfile(profile)
					server.syncPrimarySessionProfile(session, uin, profile)
					id, n := activityRewardFirst(award.Reward)
					if req.Action == "draw" && len(award.Draws) == 10 {
						rows = append(rows, activityRow("result", 1, "十连抽完成", 0, 0))
					} else {
						rows = append(rows, activityRow("result", 1, "操作成功", id, n))
					}
					if req.Action == "draw" || freeDraw {
						rows = append(rows, activityDrawReceiptRows(award)...)
					}
					if cardID != 0 {
						ids := map[uint16]bool{cardID: true}
						for _, item := range award.Reward.Items {
							ids[item.ItemID] = true
						}
						for id := range ids {
							changed = append(changed, id)
						}
						rows = append(rows, bubbleLotteryReceiptRows(award)...)
						if cfg.Kind == activities.WingLotteryKind {
							rows = append(rows, activityRow("card-kind", "wing"))
						}
					} else {
						changed = activityConfigItems(cfg)
					}
				}
			} else if len(args) != 4 {
				fail(activities.ErrInvalid)
				break
			}
			s, e := players.ActivityState(context.Background(), uin, cfg.ID, now)
			if e != nil {
				if cardID == 0 || len(changed) == 0 {
					fail(e)
				}
			} else {
				if cardID != 0 && s.Revision != cfg.Revision {
					latest, readErr := players.GetActivityConfig(context.Background(), cfg.ID)
					if readErr != nil || latest.Revision != s.Revision {
						if args[2] != "act" {
							fail(activities.ErrRevisionConflict)
						}
						break
					}
					cfg = latest
				}
				rows = append(rows, activityStateRows(cfg, s, now, server.activityItemName)...)
				if modern {
					rows = append(rows, activityPresentationRows(cfg)...)
					if cfg.Kind == "lottery" && cfg.Lottery != nil && cfg.Visible(now) && cfg.ClaimOpen(now) {
						local := now.In(activities.Beijing)
						midnight := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, activities.Beijing)
						resetMS := (midnight.Sub(now) + time.Millisecond - 1).Milliseconds()
						rows = append(rows, activityRow("lottery-free", flag(s.DailyFreeDrawUsed), resetMS))
					}
				}
			}
		case "pickup":
			// Legacy five-field requests must not bypass native confirmation.
			err = server.requestActivityPickup(session, rid, args[3:], now)
			if err != nil {
				fail(err)
			} else {
				// No activity-page request is pending for a collision. Avoid an
				// empty UI response; native confirmation will deliver the result.
				return result
			}
		case "pickup-confirm":
			// Sender is the native arbitrator; inventory belongs to the collector.
			var recipient uint32
			recipient, changed, err = server.confirmActivityPickup(session, args[3:], now)
			result.postResponse = func() {
				if len(changed) > 0 {
					server.refreshActivityInventory(recipient, changed)
				}
			}
			return result
		case "landed":
			// A native scene acknowledgement; it never consumes quota or inventory.
			_ = server.recordActivityLanding(session, args[3:], now)
			return result
		default:
			fail(activities.ErrInvalid)
		}
	}
	result.postResponse = func() {
		// Confirmation releases the client's transaction gate. Inventory and
		// session projection must not delay it or the next inbound command.
		server.sendActivityRows(session, uin, rid, rows)
		if len(changed) > 0 {
			server.runAfter(0, func() { server.refreshActivityInventory(uin, changed) })
		}
	}
	return result
}
func (s *Server) activityItemName(id uint16) string {
	if id == activities.StarfleeceStarID {
		return "星星"
	}
	if s.activityContent != nil {
		if item, ok := s.activityContent.KnownItem(uint32(id)); ok {
			return item.Name
		}
	}
	if name := s.itemNamesByID[id]; name != "" {
		return name
	}
	return fmt.Sprintf("物品%d", id)
}
func activityConfigItems(cfg activities.Config) []uint16 {
	ids := map[uint16]bool{}
	for _, id := range cfg.CleanupItemIDs {
		ids[id] = true
	}
	if cfg.Login != nil {
		ids[cfg.Login.ItemID] = true
	}
	if cfg.Buy != nil {
		ids[cfg.Buy.ItemID] = true
	}
	if cfg.Convert != nil {
		ids[cfg.Convert.ItemID] = true
	}
	for _, r := range cfg.DropSources {
		ids[r.ItemID] = true
	}
	for _, o := range cfg.Offers {
		for _, v := range o.Costs {
			ids[v.ItemID] = true
		}
		for _, v := range o.Reward.Items {
			ids[v.ItemID] = true
		}
	}
	if cfg.Lottery != nil {
		for _, p := range cfg.Lottery.Prizes {
			for _, v := range p.Reward.Items {
				ids[v.ItemID] = true
			}
		}
	}
	out := make([]uint16, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	return out
}
func (server *Server) refreshActivityInventory(uin uint32, ids []uint16) {
	players, err := server.players()
	if err != nil {
		return
	}
	items := make([]game.ItemInfo, len(ids))
	for i, id := range ids {
		items[i].ItemID = id
	}
	var projection game.PlayerProfile
	err = players.ReadProfileSnapshot(context.Background(), uin, func(profile game.PlayerProfile) error {
		projection = profile
		// Already under the account lock: publish this snapshot directly. Calling
		// sendPrimaryInventoryItemsRefresh here would reacquire the same mutex and
		// block both the activity response and every subsequent login for this UIN.
		if err := server.enqueuePrimaryInventorySnapshot(uin, 0, items, profile); err != nil {
			return err
		}
		server.sendUINNotification(uin, "qqt_activity_balance", func(template []byte) ([]byte, error) {
			return game.BuildLocalGameMoneyNotificationFromRequest(template, game.GameMoneyNotification{Money: profile.GameInfo.Money, UIN: uin})
		})
		return nil
	})
	// Session synchronization can reload under the account lock; keep it outside
	// the snapshot publisher, as with the subsequent absolute balance refresh.
	if err == nil {
		server.syncPrimarySessionProfile(nil, uin, projection)
	} else {
		server.log(logEvent{Level: "warn", Event: "activity_inventory_refresh_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
	}
	server.scheduleCommittedCurrencyRefresh(uin)
}
