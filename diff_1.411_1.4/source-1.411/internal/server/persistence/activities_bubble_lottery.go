package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

type bubbleLotteryRound struct {
	Draws     uint64          `json:"draws"`
	Won       map[uint16]bool `json:"won"`
	number    uint64
	permanent map[uint16]bool
	items     map[uint16]game.ItemInfo
}

func readBubbleLotteryRoundTx(ctx context.Context, tx *sql.Tx, uin uint32, cfg activities.Config, at time.Time) (bubbleLotteryRound, error) {
	round := bubbleLotteryRound{number: 1, Won: map[uint16]bool{}, permanent: map[uint16]bool{}, items: map[uint16]game.ItemInfo{}}
	var encoded string
	err := tx.QueryRowContext(ctx, `SELECT round_number,won_json FROM activity_lottery_rounds WHERE activity_id=? AND uin=?`, cfg.ID, uin).Scan(&round.number, &encoded)
	if err == nil {
		if err = json.Unmarshal([]byte(encoded), &round); err != nil || round.number == 0 || round.Won == nil {
			return round, activities.ErrInvalid
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return round, err
	}
	for _, prize := range cfg.Lottery.Prizes {
		id := prize.Reward.Items[0].ItemID
		item, err := petCardSaleItemTx(ctx, tx, uin, id)
		if err != nil {
			return round, err
		}
		round.items[id] = item
		if item.ActiveAt(at) && (item.BuyTime == 0 || item.AvailPeriod == game.LocalPermanentAvailablePeriod) {
			round.permanent[id] = true
		}
	}
	err = round.advance(cfg.Lottery)
	return round, err
}

func (r *bubbleLotteryRound) advance(l *activities.LotteryRule) error {
	hasUnique := false
	for _, prize := range l.Prizes {
		id := prize.Reward.Items[0].ItemID
		if prize.UniquePerRound && !r.permanent[id] {
			hasUnique = true
			if !r.Won[id] {
				return nil
			}
		}
	}
	if hasUnique {
		if r.number >= math.MaxInt64 {
			return ErrRewardLimitReached
		}
		r.number++
		r.Draws = 0
		clear(r.Won)
	}
	return nil
}

func (r bubbleLotteryRound) pool(l *activities.LotteryRule) (activities.LotteryRule, activities.BubbleLotteryState) {
	pool := *l
	pool.Prizes = nil
	state := activities.BubbleLotteryState{RoundDraws: r.Draws, Weights: map[string]uint32{}, Permanent: r.permanent}
	for _, p := range l.Prizes {
		id := p.Reward.Items[0].ItemID
		if p.Grade == "S" {
			state.HasS = r.permanent[id] || r.Won[id]
			if !state.HasS && r.Draws >= uint64(l.FirstRarePity-1) {
				state.Guaranteed = true
				state.Weights = map[string]uint32{p.ID: 10000}
				state.TotalWeight = 10000
				pool.Prizes = []activities.Prize{p}
				return pool, state
			}
		}
		if !r.permanent[id] && !(p.UniquePerRound && r.Won[id]) {
			pool.Prizes = append(pool.Prizes, p)
			state.Weights[p.ID] = p.Weight
			state.TotalWeight += p.Weight
		}
	}
	return pool, state
}

func drawCardLotteryTx(ctx context.Context, tx *sql.Tx, uin uint32, cfg activities.Config, req activities.Request, at time.Time, random func() (uint32, error), result *activities.Result) error {
	round, err := readBubbleLotteryRoundTx(ctx, tx, uin, cfg, at)
	if err != nil {
		return err
	}
	pool, state := round.pool(cfg.Lottery)
	if len(pool.Prizes) == 0 {
		return fmt.Errorf("奖池中的奖品均已永久拥有")
	}
	cost := activities.ItemAmount{ItemID: activities.CardLotteryItemID(cfg.Kind), Quantity: req.Quantity}
	if err = applyActivityInventoryTx(ctx, tx, uin, []activities.ItemAmount{cost}, nil, at, 0); err != nil {
		return err
	}
	result.ItemCost = &cost

	// Reserve enough bag kinds for any outcome before drawing. Each roll
	// adds at most one kind, and a batch may continue into a new round.
	candidates := pool.Prizes
	if req.Quantity > 1 {
		candidates = cfg.Lottery.Prizes
	}
	var incoming []uint16
	for _, prize := range candidates {
		id := prize.Reward.Items[0].ItemID
		if round.permanent[id] {
			continue
		}
		item := round.items[id]
		term := prize.DurationDays * game.ItemPeriodSecondsPerDay
		_, afterOne, e := gmRewardTerm(item, term, at)
		if e != nil {
			return e
		}
		if uint64(afterOne)+uint64(term)*uint64(req.Quantity-1) >= math.MaxUint32 {
			return ErrRewardLimitReached
		}
		if !item.ActiveAt(at) && len(incoming) < int(req.Quantity) {
			incoming = append(incoming, id)
		}
	}
	if err = validateInventoryKindLimitAtTx(ctx, tx, uin, incoming, at); err != nil {
		return err
	}
	for i := uint32(0); i < req.Quantity; i++ {
		pool, state = round.pool(cfg.Lottery)
		var prize activities.Prize
		if state.Guaranteed {
			prize = pool.Prizes[0]
		} else {
			value, e := lotteryRoundRandom(state.TotalWeight, random)
			if e != nil {
				return e
			}
			prize, _, e = pool.PrizeAt(value, 0, true)
			if e != nil {
				return e
			}
		}
		id := prize.Reward.Items[0].ItemID
		item := round.items[id]
		buyTime, period, e := gmRewardTerm(item, prize.DurationDays*game.ItemPeriodSecondsPerDay, at)
		if e != nil {
			return e
		}
		item.BuyTime, item.AvailPeriod = buyTime, period
		if item.NumOfItem == 0 {
			item.NumOfItem = 1
		}
		round.items[id] = item
		if _, e = tx.ExecContext(ctx, `INSERT INTO player_inventory(uin,item_id,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period)
			VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(uin,item_id) DO UPDATE SET quantity=excluded.quantity,buy_time=excluded.buy_time,available_period=excluded.available_period`,
			uin, id, item.NumOfItem, item.ItemStatus, item.ItemRoleID, item.ItemEffect, item.ItemColor, item.BuyTime, item.AvailPeriod); e != nil {
			return e
		}
		result.Draws = append(result.Draws, activities.DrawAward{Round: round.number, PrizeID: prize.ID, Title: prize.Title,
			Grade: prize.Grade, DurationDays: prize.DurationDays, Reward: prize.Reward, Guaranteed: state.Guaranteed})
		result.Reward.Items = append(result.Reward.Items, prize.Reward.Items...)
		result.PrizeID, result.DrawRound, result.Guaranteed = prize.ID, round.number, state.Guaranteed
		round.Won[id] = true
		round.Draws++
		if e = round.advance(cfg.Lottery); e != nil {
			return e
		}
	}
	encoded, err := json.Marshal(round)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO activity_lottery_rounds(activity_id,uin,round_number,won_json)
		VALUES(?,?,?,?) ON CONFLICT(activity_id,uin) DO UPDATE SET round_number=excluded.round_number,won_json=excluded.won_json`,
		cfg.ID, uin, round.number, string(encoded))
	return err
}
