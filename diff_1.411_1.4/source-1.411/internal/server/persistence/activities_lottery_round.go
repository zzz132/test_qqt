package persistence

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"qqtang/internal/game/activities"
)

func readLotteryRoundTx(ctx context.Context, tx *sql.Tx, uin uint32, id string, lottery activities.LotteryRule) (uint64, map[string]bool, error) {
	round, won := uint64(1), map[string]bool{}
	var encoded string
	err := tx.QueryRowContext(ctx, `SELECT round_number,won_json FROM activity_lottery_rounds WHERE activity_id=? AND uin=?`, id, uin).Scan(&round, &encoded)
	if errors.Is(err, sql.ErrNoRows) {
		// Legacy periods already have immutable single/ten-draw receipts. Credit
		// those awards to the initial round rather than allowing a previously
		// won unique prize to be won again merely because the server upgraded.
		rows, e := tx.QueryContext(ctx, `SELECT result_json FROM activity_receipts WHERE activity_id=? AND uin=? ORDER BY id`, id, uin)
		if e != nil {
			return 0, nil, e
		}
		defer rows.Close()
		for rows.Next() {
			var data string
			if e = rows.Scan(&data); e != nil {
				return 0, nil, e
			}
			var receipt activities.Result
			if e = json.Unmarshal([]byte(data), &receipt); e != nil {
				return 0, nil, e
			}
			if receipt.Action != "draw" {
				continue
			}
			if receipt.State.LotteryRound > 0 {
				round = receipt.State.LotteryRound
				won = map[string]bool{}
				for _, prizeID := range receipt.State.RoundPrizes {
					won[prizeID] = true
				}
				continue
			}
			if receipt.PrizeID != "" {
				won[receipt.PrizeID] = true
			}
			for _, draw := range receipt.Draws {
				won[draw.PrizeID] = true
			}
		}
		if e = rows.Err(); e != nil {
			return 0, nil, e
		}
		if lottery.RoundComplete(won) {
			round++
			won = map[string]bool{}
		}
		return round, won, nil
	}
	if err != nil {
		return 0, nil, err
	}
	if err = json.Unmarshal([]byte(encoded), &won); err != nil {
		return 0, nil, err
	}
	if round == 0 || won == nil {
		return 0, nil, activities.ErrInvalid
	}
	// A GM can enable uniqueness for prizes already credited in this round.
	// Expose the upcoming round if that makes the entire unique set complete;
	// otherwise an all-unique pool could incorrectly appear permanently empty.
	if lottery.RoundComplete(won) {
		round++
		won = map[string]bool{}
	}
	return round, won, nil
}

// Production samples directly from the remaining integer weight sum. The
// private 0..9999 test seam uses rejection, never biased modulo or rerolling a
// chosen/exhausted prize. No player can supply either source.
func lotteryRoundRandom(total uint32, test func() (uint32, error)) (uint32, error) {
	if total == 0 || total > 10000 {
		return 0, activities.ErrInvalid
	}
	if test == nil {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(total)))
		if err != nil {
			return 0, err
		}
		return uint32(n.Uint64()), nil
	}
	limit := uint32(10000) / total * total
	for attempt := 0; attempt < 1024; attempt++ {
		v, err := test()
		if err != nil {
			return 0, err
		}
		if v >= 10000 {
			return 0, activities.ErrInvalid
		}
		if v < limit {
			return v % total, nil
		}
	}
	return 0, activities.ErrInvalid
}
