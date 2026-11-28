package persistence

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/functionitem"
	"qqtang/internal/protocol/game"
)

// No activity config can use this ID. The quota is shared by all lucky star periods.
const luckyStarDailyScope = "@lucky-star"

func activityStateTx(ctx context.Context, tx *sql.Tx, uin uint32, cfg activities.Config, at time.Time) (activities.State, error) {
	out := activities.State{ActivityID: cfg.ID, Revision: cfg.Revision, Day: activities.DayKey(at), Inventory: map[uint16]uint32{}, DailyCounts: map[string]uint32{}, ClaimedOffers: []string{}}
	profile, err := readProfileRecordTx(ctx, tx, uin)
	if err != nil {
		return out, err
	}
	out.Balance = profile.GameInfo.Money
	rows, err := tx.QueryContext(ctx, `SELECT item_id,quantity FROM player_inventory WHERE uin=? AND quantity>0`, uin)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id uint16
		var qty uint32
		if err = rows.Scan(&id, &qty); err != nil {
			rows.Close()
			return out, err
		}
		out.Inventory[id] = qty
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT counter,count FROM activity_daily WHERE activity_id=? AND uin=? AND day_key=?`, cfg.ID, uin, out.Day)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var key string
		var qty uint32
		if err = rows.Scan(&key, &qty); err != nil {
			rows.Close()
			return out, err
		}
		out.DailyCounts[key] = qty
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT offer_id,claim_count FROM activity_claims WHERE activity_id=? AND uin=? ORDER BY offer_id`, cfg.ID, uin)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id string
		var count uint32
		if err = rows.Scan(&id, &count); err != nil {
			rows.Close()
			return out, err
		}
		out.ClaimedOffers = append(out.ClaimedOffers, id)
		if out.OfferClaims == nil {
			out.OfferClaims = make(map[string]uint32)
		}
		out.OfferClaims[id] = count
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, `SELECT draw_count,first_rare_obtained FROM activity_progress WHERE activity_id=? AND uin=?`, cfg.ID, uin).Scan(&out.DrawCount, &out.FirstRareObtained)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if cardID := activities.CardLotteryItemID(cfg.Kind); err == nil && cardID != 0 {
		var round bubbleLotteryRound
		round, err = readBubbleLotteryRoundTx(ctx, tx, uin, cfg, at)
		if err == nil {
			_, bubble := round.pool(cfg.Lottery)
			out.BubbleLottery, out.LotteryRound = &bubble, round.number
			for _, p := range cfg.Lottery.Prizes {
				if p.UniquePerRound && round.Won[p.Reward.Items[0].ItemID] {
					out.RoundPrizes = append(out.RoundPrizes, p.ID)
				}
			}
			card, cardErr := petCardSaleItemTx(ctx, tx, uin, cardID)
			if cardErr != nil {
				return out, cardErr
			}
			if !card.ActiveAt(at) {
				delete(out.Inventory, cardID)
			}
		}
	} else if err == nil && cfg.Lottery != nil {
		var won map[string]bool
		out.LotteryRound, won, err = readLotteryRoundTx(ctx, tx, uin, cfg.ID, *cfg.Lottery)
		for id, yes := range won {
			if yes {
				out.RoundPrizes = append(out.RoundPrizes, id)
			}
		}
		sort.Strings(out.RoundPrizes)
		if err == nil && cfg.Kind == "lottery" {
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM activity_daily WHERE activity_id=? AND uin=? AND day_key=? AND counter='free-draw')`,
				luckyStarDailyScope, uin, out.Day).Scan(&out.DailyFreeDrawUsed)
		}
	}
	return out, err
}
func (store *PlayerStore) ActivityState(ctx context.Context, uin uint32, id string, at time.Time) (activities.State, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return activities.State{}, err
	}
	defer tx.Rollback()
	cfg, err := readActivityConfigTx(ctx, tx, id)
	if err != nil {
		return activities.State{}, err
	}
	if err = requireCardLotteryEnabled(ctx, tx, cfg.Kind); err != nil {
		return activities.State{}, err
	}
	state, err := activityStateTx(ctx, tx, uin, cfg, at)
	if err != nil {
		return state, err
	}
	return state, tx.Commit()
}
func (store *PlayerStore) ApplyActivityAction(ctx context.Context, uin uint32, req activities.Request, at time.Time) (activities.Result, error) {
	if req.Action == "pickup" {
		return activities.Result{}, activities.ErrInvalid
	}
	return store.applyActivityAction(ctx, uin, req, at, nil)
}

// PickupActivityItem is a server-only boundary. The scene adapter must verify
// object identity, start/current real-human count, range and AI restrictions.
// Each physical piece carries a unique, restart-safe PickupID and quantity one.
func (store *PlayerStore) PickupActivityItem(ctx context.Context, uin uint32, req activities.Request, at time.Time) (activities.Result, error) {
	if req.Action != "pickup" {
		return activities.Result{}, activities.ErrInvalid
	}
	return store.applyActivityAction(ctx, uin, req, at, nil)
}

// CommitSceneActivityPickup writes the same durable receipt as PickupActivityItem,
// without constructing the activity page's full inventory projection.
func (store *PlayerStore) CommitSceneActivityPickup(ctx context.Context, uin uint32, req activities.Request, at time.Time) error {
	if req.Action != "pickup" {
		return activities.ErrInvalid
	}
	_, err := store.applyActivityActionProjection(ctx, uin, req, at, nil, false)
	return err
}

func activityRandom() (uint32, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return 0, err
	}
	return uint32(n.Uint64()), nil
}

// random is a private test seam, never supplied by player/API input.
func (store *PlayerStore) applyActivityAction(ctx context.Context, uin uint32, req activities.Request, at time.Time, random func() (uint32, error)) (activities.Result, error) {
	return store.applyActivityActionProjection(ctx, uin, req, at, random, true)
}

func (store *PlayerStore) applyActivityActionProjection(ctx context.Context, uin uint32, req activities.Request, at time.Time, random func() (uint32, error), projectState bool) (activities.Result, error) {
	var result activities.Result
	if uin == 0 || at.IsZero() {
		return result, activities.ErrInvalid
	}
	if err := req.Validate(); err != nil {
		return result, err
	}
	if req.Action == "login" || (req.Action == "draw" && req.Quantity == 0) || req.Action == "redeem" {
		req.Quantity = 1
	}
	requestJSON, err := json.Marshal(req)
	if err != nil {
		return result, err
	}
	logicalRequest := req
	logicalRequest.ConfigRevision = 0 // Retries remain identical across configuration edits.
	logicalJSON, err := json.Marshal(logicalRequest)
	if err != nil {
		return result, err
	}
	hash := sha256.Sum256(logicalJSON)
	fingerprint := hex.EncodeToString(hash[:])
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// Replays remain safe after switches, revisions and period boundaries change.
	var storedHash, encodedResult string
	err = tx.QueryRowContext(ctx, `SELECT fingerprint,result_json FROM activity_receipts WHERE activity_id=? AND uin=? AND request_id=?`, req.ActivityID, uin, req.RequestID).Scan(&storedHash, &encodedResult)
	if err == nil {
		if storedHash != fingerprint {
			return result, activities.ErrRequestConflict
		}
		if !projectState {
			return result, tx.Commit()
		}
		if err = json.Unmarshal([]byte(encodedResult), &result); err != nil {
			return result, err
		}
		cfg, err := readActivityConfigTx(ctx, tx, req.ActivityID)
		if err != nil {
			return result, err
		}
		result.State, err = activityStateTx(ctx, tx, uin, cfg, at)
		if err != nil {
			return result, err
		}
		result.Replayed = true
		return result, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	cfg, err := readActivityConfigTx(ctx, tx, req.ActivityID)
	if err != nil {
		return result, err
	}
	// Read the global switch in the same transaction as a new award. Replays
	// above remain available after the switch closes or the period expires.
	if err = requireCardLotteryEnabled(ctx, tx, cfg.Kind); err != nil {
		return result, err
	}
	if req.ConfigRevision != 0 && req.ConfigRevision != cfg.Revision {
		return result, activities.ErrRevisionConflict
	}
	freeDraw := req.Action == "free-draw"
	if freeDraw && (cfg.Kind != "lottery" || !cfg.Visible(at)) {
		return result, activities.ErrClosed
	}
	if req.Action == "pickup" {
		if !cfg.EarnOpen(at) {
			return result, activities.ErrClosed
		}
	} else if !cfg.ClaimOpen(at) || (activities.IsCardLottery(cfg.Kind) && !cfg.Visible(at)) {
		return result, activities.ErrClosed
	}
	state := activities.State{Day: activities.DayKey(at)}
	if req.Action != "pickup" {
		state, err = activityStateTx(ctx, tx, uin, cfg, at)
		if err != nil {
			return result, err
		}
	}
	result = activities.Result{ActivityID: cfg.ID, RequestID: req.RequestID, Action: req.Action, Revision: cfg.Revision}
	var costs []activities.ItemAmount
	var moneyCost uint64
	var counter string
	var counterIncrease uint32
	var claimedOffer string
	// grantDays carries the *total* term for one item kind, already summed over
	// every drawn copy (DurationDays × quantity). The inventory helper therefore
	// multiplies only by one day and never again by the granted quantity. A kind
	// that any prize grants permanently wins over a timed grant of the same ID.
	grantDays := map[uint16]uint32{}
	permanentGrant := map[uint16]bool{}
	newDraws, newRare := state.DrawCount, state.FirstRareObtained
	newRound, roundWon := state.LotteryRound, map[string]bool{}
	for _, id := range state.RoundPrizes {
		roundWon[id] = true
	}
	switch req.Action {
	case "login":
		if cfg.Login == nil || !cfg.EarnOpen(at) {
			return result, activities.ErrClosed
		}
		if state.DailyCounts["login"] != 0 {
			return result, activities.ErrDailyLimit
		}
		counter, counterIncrease = "login", 1
		result.Reward.Items = []activities.ItemAmount{{ItemID: cfg.Login.ItemID, Quantity: cfg.Login.Quantity}}
	case "buy":
		if cfg.Buy == nil {
			return result, activities.ErrClosed
		}
		if uint64(state.DailyCounts["buy"])+uint64(req.Quantity) > uint64(cfg.Buy.DailyLimit) {
			return result, activities.ErrDailyLimit
		}
		counter, counterIncrease = "buy", req.Quantity
		moneyCost = uint64(cfg.Buy.UnitPrice) * uint64(req.Quantity)
		result.Reward.Items = []activities.ItemAmount{{ItemID: cfg.Buy.ItemID, Quantity: req.Quantity}}
	case "convert":
		if cfg.Convert == nil || at.Before(cfg.Convert.StartsAt) || !at.Before(cfg.Convert.EndsAt) {
			return result, activities.ErrClosed
		}
		amount := uint64(cfg.Convert.UnitMoney) * uint64(req.Quantity)
		if amount > uint64(game.MaxGameMoney) {
			return result, ErrRewardLimitReached
		}
		costs = []activities.ItemAmount{{ItemID: cfg.Convert.ItemID, Quantity: req.Quantity}}
		result.Reward.Money = uint32(amount)
	case "redeem":
		var offer *activities.Offer
		for i := range cfg.Offers {
			if cfg.Offers[i].ID == req.OfferID {
				offer = &cfg.Offers[i]
				break
			}
		}
		if offer == nil {
			return result, activities.ErrInvalid
		}
		if state.OfferClaims[offer.ID] >= offer.PeriodLimit() {
			return result, activities.ErrAlreadyClaimed
		}
		costs = offer.Costs
		result.Reward = offer.Reward
		if offer.DurationDays != 0 {
			for _, item := range offer.Reward.Items {
				days := uint64(offer.DurationDays) * uint64(item.Quantity)
				if uint64(grantDays[item.ItemID])+days > math.MaxUint32 {
					return result, ErrRewardLimitReached
				}
				grantDays[item.ItemID] += uint32(days)
			}
		} else {
			for _, item := range offer.Reward.Items {
				permanentGrant[item.ItemID] = true
			}
		}
		claimedOffer = offer.ID
	case "draw", "free-draw":
		if cfg.Lottery == nil {
			return result, activities.ErrClosed
		}
		if newDraws > math.MaxInt64-uint64(req.Quantity) {
			return result, ErrRewardLimitReached
		}
		if activities.IsCardLottery(cfg.Kind) {
			if err = drawCardLotteryTx(ctx, tx, uin, cfg, req, at, random, &result); err != nil {
				return result, err
			}
			newDraws += uint64(req.Quantity)
			break
		}
		if freeDraw {
			claim, e := tx.ExecContext(ctx, `INSERT INTO activity_daily(activity_id,uin,day_key,counter,count) VALUES(?,?,?,'free-draw',1) ON CONFLICT DO NOTHING`,
				luckyStarDailyScope, uin, state.Day)
			if e != nil {
				return result, e
			}
			claimed, e := claim.RowsAffected()
			if e != nil {
				return result, e
			}
			if claimed == 0 {
				return result, activities.ErrDailyLimit
			}
		} else {
			moneyCost = uint64(cfg.Lottery.Price) * uint64(req.Quantity)
		}
		if moneyCost > uint64(state.Balance) {
			return result, ErrInsufficientGameMoney
		}
		// Preflight all possible outcomes before consuming RNG. A failed grant
		// must never let a full bag filter the pool or reroll a partial batch.
		if cfg.Lottery.RoundComplete(roundWon) {
			if newRound >= math.MaxInt64 {
				return result, ErrRewardLimitReached
			}
			newRound++
			roundWon = map[string]bool{}
		}
		pool := cfg.Lottery.RoundPool(roundWon)
		if req.Quantity == 1 {
			pool.Price = uint32(moneyCost)
			guaranteed := false
			for _, p := range pool.Prizes {
				if p.ID == pool.RarePrizeID {
					guaranteed = !newRare && newDraws >= uint64(pool.FirstRarePity-1)
				}
			}
			err = preflightActivityLotteryTx(ctx, tx, uin, pool, state.Balance, at, guaranteed)
		} else {
			remaining := uint32(0)
			for _, p := range cfg.Lottery.Prizes {
				if p.UniquePerRound && !roundWon[p.ID] {
					remaining++
				}
			}
			// A later draw in this batch can enter a new round only after
			// winning every remaining unique prize at least once.
			if remaining > 0 && remaining < req.Quantity {
				pool = *cfg.Lottery
			}
			err = preflightActivityTenDrawTx(ctx, tx, uin, activities.LotteryForDraw(cfg.ID, req.Quantity, pool), state.Balance, at)
		}
		if err != nil {
			return result, err
		}
		for i := uint32(0); i < req.Quantity; i++ {
			value, e := lotteryRoundRandom(cfg.Lottery.RoundPool(roundWon).TotalWeight(), random)
			if e != nil {
				return result, e
			}
			prize, guaranteed, e := cfg.Lottery.RoundPrizeAt(value, newDraws, newRare, roundWon)
			if e != nil {
				return result, e
			}
			prize = activities.PrizeForDraw(cfg.ID, req.Quantity, prize)
			if req.Quantity == 10 {
				result.Draws = append(result.Draws, activities.DrawAward{Round: newRound, PrizeID: prize.ID, Title: prize.Title, DurationDays: prize.DurationDays, Reward: prize.Reward, Guaranteed: guaranteed})
			}
			result.Reward.Items = append(result.Reward.Items, prize.Reward.Items...)
			for _, item := range prize.Reward.Items {
				if prize.DurationDays == 0 {
					permanentGrant[item.ItemID] = true
					continue
				}
				// Accumulate each copy's effective term exactly once.
				days := uint64(prize.DurationDays) * uint64(item.Quantity)
				if uint64(grantDays[item.ItemID])+days > math.MaxUint32 {
					return result, ErrRewardLimitReached
				}
				grantDays[item.ItemID] += uint32(days)
			}
			money := uint64(result.Reward.Money) + uint64(prize.Reward.Money)
			if money > math.MaxUint32 {
				return result, ErrRewardLimitReached
			}
			result.Reward.Money = uint32(money)
			// The machine reveals the last draw; the modal shows all ten.
			result.PrizeID, result.Guaranteed = prize.ID, guaranteed
			result.DurationDays = prize.DurationDays
			result.DrawRound = newRound
			newDraws++
			newRare = newRare || prize.ID == cfg.Lottery.RarePrizeID
			roundWon[prize.ID] = true
			if cfg.Lottery.RoundComplete(roundWon) {
				if newRound >= math.MaxInt64 {
					return result, ErrRewardLimitReached
				}
				newRound++
				roundWon = map[string]bool{}
			}
		}
		result.MoneyCost = moneyCost
	case "pickup":
		source, ok := cfg.Drop(req.Source)
		if !ok || source.ItemID != req.ExpectedItemID {
			return result, activities.ErrInvalid
		}
		counter, counterIncrease = "drop:"+cfg.QuotaSource(req.Source), 1
		if source.DailyLimit != 0 {
			var earned uint32
			err := tx.QueryRowContext(ctx, "SELECT count FROM activity_daily WHERE activity_id=? AND uin=? AND day_key=? AND counter=?", cfg.ID, uin, state.Day, counter).Scan(&earned)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return result, err
			}
			if earned >= source.DailyLimit {
				return result, activities.ErrDailyLimit
			}
		}
		var owner uint32
		err := tx.QueryRowContext(ctx, `SELECT uin FROM activity_pickups WHERE activity_id=? AND pickup_id=?`, cfg.ID, req.PickupID).Scan(&owner)
		if err == nil {
			return result, activities.ErrPickupClaimed
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
		result.Reward.Items = []activities.ItemAmount{{ItemID: source.ItemID, Quantity: 1}}
	default:
		return result, activities.ErrInvalid
	}
	profile, err := readProfileRecordTx(ctx, tx, uin)
	if err != nil {
		return result, err
	}
	if moneyCost > uint64(profile.GameInfo.Money) {
		return result, ErrInsufficientGameMoney
	}
	balance := uint64(profile.GameInfo.Money) - moneyCost + uint64(result.Reward.Money)
	if balance > uint64(game.MaxGameMoney) {
		return result, ErrRewardLimitReached
	}
	if !activities.IsCardLottery(cfg.Kind) {
		// A permanent prize for the same item ID always wins: a timed bonus can
		// never shorten real permanent ownership.
		for id := range permanentGrant {
			delete(grantDays, id)
		}
		if err = applyActivityInventoryTermsTx(ctx, tx, uin, costs, result.Reward.Items, at, grantDays); err != nil {
			return result, err
		}
	}
	profile.GameInfo.Money = uint32(balance)
	if err = writeProfileRecordTxAt(ctx, tx, uin, profile, at); err != nil {
		return result, err
	}
	if counter != "" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO activity_daily(activity_id,uin,day_key,counter,count) VALUES(?,?,?,?,?) ON CONFLICT(activity_id,uin,day_key,counter) DO UPDATE SET count=count+excluded.count`, cfg.ID, uin, state.Day, counter, counterIncrease); err != nil {
			return result, err
		}
	}
	if claimedOffer != "" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO activity_claims(activity_id,uin,offer_id,request_id,claimed_at) VALUES(?,?,?,?,?) ON CONFLICT(activity_id,uin,offer_id) DO UPDATE SET claim_count=claim_count+1`, cfg.ID, uin, claimedOffer, req.RequestID, at.Format(time.RFC3339Nano)); err != nil {
			return result, err
		}
	}
	if req.Action == "draw" || freeDraw {
		if !activities.IsCardLottery(cfg.Kind) {
			wonJSON, e := json.Marshal(roundWon)
			if e != nil {
				return result, e
			}
			if _, e = tx.ExecContext(ctx, `INSERT INTO activity_lottery_rounds(activity_id,uin,round_number,won_json) VALUES(?,?,?,?) ON CONFLICT(activity_id,uin) DO UPDATE SET round_number=excluded.round_number,won_json=excluded.won_json`, cfg.ID, uin, newRound, string(wonJSON)); e != nil {
				return result, e
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO activity_progress(activity_id,uin,draw_count,first_rare_obtained) VALUES(?,?,?,?) ON CONFLICT(activity_id,uin) DO UPDATE SET draw_count=excluded.draw_count,first_rare_obtained=excluded.first_rare_obtained`, cfg.ID, uin, newDraws, newRare); err != nil {
			return result, err
		}
	}
	if req.Action == "pickup" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO activity_pickups(activity_id,pickup_id,uin,request_id) VALUES(?,?,?,?)`, cfg.ID, req.PickupID, uin, req.RequestID); err != nil {
			return result, err
		}
	}
	if projectState {
		result.State, err = activityStateTx(ctx, tx, uin, cfg, at)
		if err != nil {
			return result, err
		}
	} else {
		result.State = activities.State{ActivityID: cfg.ID, Revision: cfg.Revision, Day: state.Day, Balance: uint32(balance)}
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO activity_receipts(activity_id,uin,request_id,fingerprint,request_json,result_json,created_at) VALUES(?,?,?,?,?,?,?)`, cfg.ID, uin, req.RequestID, fingerprint, string(requestJSON), string(resultJSON), at.Format(time.RFC3339Nano)); err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

// applyActivityInventoryTermsTx grants each item kind with its own term. terms
// holds the *total* days already summed over every granted copy, so the period
// is computed once as days × one day and never multiplied by the quantity a
// second time. A kind absent from terms (or mapped to zero) keeps the
// historical permanent grant, so money, consumables and the VIP card are
// unchanged. Timed rewards extend an active rental instead of replacing it and
// never shorten a permanent ownership.
func applyActivityInventoryTermsTx(ctx context.Context, tx *sql.Tx, uin uint32, costs, rewards []activities.ItemAmount, at time.Time, terms map[uint16]uint32) error {
	// Merge first, validate uint32 bounds, consume before checking capacity, and
	// commit all effects together. Cost/reward overlap never loses an increment.
	deltas := map[uint16]int64{}
	rewarded := make(map[uint16]bool, len(rewards))
	for _, i := range costs {
		deltas[i.ItemID] -= int64(i.Quantity)
	}
	for _, i := range rewards {
		if err := functionitem.ValidateStockReward(i.ItemID); err != nil {
			return fmt.Errorf("%s: %w", err, activities.ErrInvalid)
		}
		deltas[i.ItemID] += int64(i.Quantity)
		rewarded[i.ItemID] = true
	}
	ids := make([]uint16, 0, len(deltas))
	for id := range deltas {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	items := map[uint16]game.ItemInfo{}
	for _, id := range ids {
		item, err := petCardSaleItemTx(ctx, tx, uin, id)
		if err != nil {
			return err
		}
		if !item.ActiveAt(at) {
			item = game.NewPermanentItemInfo(id, 0)
		}
		for _, cost := range costs {
			if cost.ItemID == id && item.NumOfItem < cost.Quantity {
				return ErrInventoryItemMissing
			}
		}
		quantity := int64(item.NumOfItem) + deltas[id]
		if quantity < 0 {
			return ErrInventoryItemMissing
		}
		if quantity > math.MaxUint32 {
			return ErrRewardLimitReached
		}
		if rewarded[id] {
			if totalDays := terms[id]; totalDays != 0 {
				// Stacking a timed prize: keep real permanent ownership, otherwise
				// add the unused remaining seconds plus the accumulated term.
				permanent := item.NumOfItem > 0 && (item.BuyTime == 0 || item.AvailPeriod == game.LocalPermanentAvailablePeriod)
				if !permanent {
					start := at.Unix()
					period := int64(totalDays) * int64(game.ItemPeriodSecondsPerDay)
					if item.NumOfItem > 0 && item.ActiveAt(at) {
						period += int64(item.BuyTime) + int64(item.AvailPeriod) - start
					}
					if start <= 0 || start > math.MaxUint32 || period <= 0 || period >= int64(game.LocalPermanentAvailablePeriod) {
						return ErrRewardLimitReached
					}
					item.BuyTime, item.AvailPeriod = uint32(start), uint32(period)
				}
			} else {
				item.BuyTime, item.AvailPeriod = 0, game.LocalPermanentAvailablePeriod
			}
		}
		item.NumOfItem = uint32(quantity)
		items[id] = item
	}
	// Remove exhausted kinds before capacity accounting.
	for _, id := range ids {
		if items[id].NumOfItem == 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM player_loadouts WHERE uin=? AND item_id=?`, uin, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM player_inventory WHERE uin=? AND item_id=?`, uin, id); err != nil {
				return err
			}
		}
	}
	incoming := []uint16{}
	for _, id := range ids {
		if items[id].NumOfItem > 0 {
			incoming = append(incoming, id)
		}
	}
	if err := validateInventoryKindLimitTx(ctx, tx, uin, incoming); err != nil {
		return err
	}
	for _, id := range incoming {
		item := items[id]
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_inventory(uin,item_id,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(uin,item_id) DO UPDATE SET quantity=excluded.quantity,buy_time=excluded.buy_time,available_period=excluded.available_period`,
			uin, id, item.NumOfItem, item.ItemStatus, item.ItemRoleID, item.ItemEffect, item.ItemColor, item.BuyTime, item.AvailPeriod); err != nil {
			return fmt.Errorf("activity inventory %d: %w", id, err)
		}
	}
	return nil
}

// applyActivityInventoryTx keeps the historical single-term API used by the
// bubble/card lotteries, where the same term applies to every granted kind.
func applyActivityInventoryTx(ctx context.Context, tx *sql.Tx, uin uint32, costs, rewards []activities.ItemAmount, at time.Time, durationDays uint32) error {
	terms := map[uint16]uint32{}
	if durationDays != 0 {
		for _, i := range rewards {
			terms[i.ItemID] = durationDays
		}
	}
	return applyActivityInventoryTermsTx(ctx, tx, uin, costs, rewards, at, terms)
}

func preflightActivityLotteryTx(ctx context.Context, tx *sql.Tx, uin uint32, lottery activities.LotteryRule, balance uint32, at time.Time, guaranteed bool) error {
	if balance < lottery.Price {
		return ErrInsufficientGameMoney
	}
	for _, prize := range lottery.Prizes {
		if guaranteed && prize.ID != lottery.RarePrizeID {
			continue
		}
		if uint64(balance-lottery.Price)+uint64(prize.Reward.Money) > uint64(game.MaxGameMoney) {
			return ErrRewardLimitReached
		}
		ids := make([]uint16, 0, len(prize.Reward.Items))
		for _, reward := range prize.Reward.Items {
			if err := functionitem.ValidateStockReward(reward.ItemID); err != nil {
				return fmt.Errorf("%s: %w", err, activities.ErrInvalid)
			}
			ids = append(ids, reward.ItemID)
			item, err := petCardSaleItemTx(ctx, tx, uin, reward.ItemID)
			if err != nil {
				return err
			}
			if !item.ActiveAt(at) {
				item = game.NewPermanentItemInfo(reward.ItemID, 0)
			}
			if uint64(item.NumOfItem)+uint64(reward.Quantity) > math.MaxUint32 {
				return ErrRewardLimitReached
			}
		}
		if err := validateInventoryKindLimitTx(ctx, tx, uin, ids); err != nil {
			return err
		}
	}
	return nil
}

// Reserve room for any ten-draw sequence, not just the sampled sequence.
// This is deliberately conservative for multi-item GM prizes.
func preflightActivityTenDrawTx(ctx context.Context, tx *sql.Tx, uin uint32, lottery activities.LotteryRule, balance uint32, at time.Time) error {
	cost := uint64(lottery.Price) * 10
	if uint64(balance) < cost {
		return ErrInsufficientGameMoney
	}
	maximum := map[uint16]uint32{}
	maximumDays := map[uint16]uint64{}
	var maxMoney uint32
	for _, prize := range lottery.Prizes {
		maxMoney = max(maxMoney, prize.Reward.Money)
		for _, r := range prize.Reward.Items {
			if err := functionitem.ValidateStockReward(r.ItemID); err != nil {
				return fmt.Errorf("%s: %w", err, activities.ErrInvalid)
			}
			maximum[r.ItemID] = max(maximum[r.ItemID], r.Quantity)
			maximumDays[r.ItemID] = max(maximumDays[r.ItemID], uint64(prize.DurationDays)*uint64(r.Quantity))
		}
	}
	if uint64(maxMoney)*10 > math.MaxUint32 || uint64(balance)-cost+uint64(maxMoney)*10 > uint64(game.MaxGameMoney) {
		return ErrRewardLimitReached
	}
	ids := make([]uint16, 0, len(maximum))
	for id, quantity := range maximum {
		ids = append(ids, id)
		item, err := petCardSaleItemTx(ctx, tx, uin, id)
		if err != nil {
			return err
		}
		if !item.ActiveAt(at) {
			item = game.NewPermanentItemInfo(id, 0)
		}
		if uint64(item.NumOfItem)+uint64(quantity)*10 > math.MaxUint32 {
			return ErrRewardLimitReached
		}
		if days := maximumDays[id] * 10; days != 0 {
			if days > uint64(math.MaxUint32)/uint64(game.ItemPeriodSecondsPerDay) {
				return ErrRewardLimitReached
			}
			if _, _, err := gmRewardTerm(item, uint32(days*uint64(game.ItemPeriodSecondsPerDay)), at); err != nil {
				return err
			}
		}
	}
	return validateInventoryKindLimitTx(ctx, tx, uin, ids)
}
