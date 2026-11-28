package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"qqtang/internal/protocol/game"
	"time"
)

type MoneyAward struct {
	Bucket     string `json:"bucket"`
	Day        string `json:"day"`
	DailyLimit uint32 `json:"daily_limit"`
	Requested  uint32 `json:"requested"`
	// Included in Requested after the personal round cap, before daily/wallet
	// caps. Other rewards consume available allowance before this direct share.
	DirectRequested uint32 `json:"direct_requested,omitempty"`
}
type MoneyCredit struct {
	Awarded         uint32
	Capped          uint32
	DailyTotal      uint32
	DirectRequested uint32
	DirectAwarded   uint32
}

func (a MoneyAward) validate() error {
	if a.DirectRequested > a.Requested {
		return fmt.Errorf("direct money share exceeds total requested")
	}
	if a.Bucket != "competitive" && a.Bucket != "adventure" {
		return fmt.Errorf("unknown money bucket %q", a.Bucket)
	}
	if _, err := time.Parse("2006-01-02", a.Day); err != nil {
		return err
	}
	if a.DailyLimit > 1000000000 {
		return fmt.Errorf("invalid money limit")
	}
	return nil
}
func (s *PlayerStore) AdventureDailyMoneyEarned(ctx context.Context, uin uint32, day string) (uint32, error) {
	var n uint32
	err := s.db.QueryRowContext(ctx, `SELECT money FROM player_daily_adventure_money WHERE uin=? AND day=?`, uin, day).Scan(&n)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return n, err
}

// The quota, wallet and match event are committed together. A failed/replayed
// settlement rolls back all three. Existing competitive counters stay intact.
func capMoneyRewardTx(ctx context.Context, tx *sql.Tx, uin uint32, p game.PlayerProfile, a MoneyAward) (game.PlayerProfile, MoneyCredit, error) {
	if err := a.validate(); err != nil {
		return p, MoneyCredit{}, err
	}
	table := "player_daily_money"
	if a.Bucket == "adventure" {
		table = "player_daily_adventure_money"
	}
	var earned uint32
	err := tx.QueryRowContext(ctx, "SELECT money FROM "+table+" WHERE uin=? AND day=?", uin, a.Day).Scan(&earned)
	if err != nil && err != sql.ErrNoRows {
		return p, MoneyCredit{}, err
	}
	var raw string
	if err = tx.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=?`, uin).Scan(&raw); err != nil {
		return p, MoneyCredit{}, err
	}
	var stored game.PlayerProfile
	if err = json.Unmarshal([]byte(raw), &stored); err != nil {
		return p, MoneyCredit{}, err
	}
	granted := uint32(0)
	if earned < a.DailyLimit {
		granted = min(a.Requested, a.DailyLimit-earned)
	}
	dailyCapped := a.Requested - granted
	if stored.GameInfo.Money >= game.MaxGameMoney {
		granted = 0
	} else {
		granted = min(granted, game.MaxGameMoney-stored.GameInfo.Money)
	}
	p.GameInfo.Money = stored.GameInfo.Money + granted
	if granted != 0 {
		_, err = tx.ExecContext(ctx, "INSERT INTO "+table+"(uin,day,money) VALUES(?,?,?) ON CONFLICT(uin,day) DO UPDATE SET money=money+excluded.money", uin, a.Day, granted)
		if err != nil {
			return p, MoneyCredit{}, err
		}
	}
	direct := uint32(0)
	ordinary := a.Requested - a.DirectRequested
	if granted > ordinary {
		direct = min(a.DirectRequested, granted-ordinary)
	}
	return p, MoneyCredit{Awarded: granted, Capped: dailyCapped, DailyTotal: earned + granted,
		DirectRequested: a.DirectRequested, DirectAwarded: direct}, nil
}
func (s *PlayerStore) SaveMoneyMatchProfilesWithPetGrowth(ctx context.Context, profiles map[uint32]game.PlayerProfile, growth map[uint32]PetGrowth, stages map[uint32]uint32, nonce string, rewards []AdventureReward, bases map[uint32]BaseRankingChange, xp map[uint32]CompetitiveExperienceAward, revisions map[uint32]uint64, money map[uint32]MoneyAward) (map[uint32]uint32, map[uint32]MoneyCredit, error) {
	if len(nonce) != 32 {
		return nil, nil, fmt.Errorf("money settlement requires process nonce")
	}
	events := make(map[uint32]uint32)
	for uin, a := range money {
		if a.Bucket == "adventure" {
			matched := false
			for _, reward := range rewards {
				if reward.UIN == uin && reward.Final && reward.MoneyAward != nil && *reward.MoneyAward == a {
					matched = true
					break
				}
			}
			if !matched {
				return nil, nil, fmt.Errorf("adventure money requires matching final team authorization")
			}
			if err := ValidateAdventureTeamMoneyAward(&a); err != nil {
				return nil, nil, err
			}
		}
		events[uin] = stages[uin]
		if events[uin] == 0 {
			for _, reward := range rewards {
				if reward.UIN == uin && reward.Final {
					events[uin] = reward.GameID
					break
				}
			}
		}
		if events[uin] == 0 {
			return nil, nil, fmt.Errorf("money settlement requires event for UIN %d", uin)
		}
		if _, ok := profiles[uin]; !ok {
			return nil, nil, fmt.Errorf("missing money profile")
		}
		if err := a.validate(); err != nil {
			return nil, nil, err
		}
	}
	applied := make(map[uint32]uint32)
	credits := make(map[uint32]MoneyCredit)
	err := s.saveProfilesWithPetGrowth(ctx, profiles, growth, stages, nonce, rewards, []map[uint32]BaseRankingChange{bases}, competitiveExperienceCommit{awards: xp, revisions: revisions, applied: applied, money: money, credits: credits, moneyEventIDs: events})
	if err != nil {
		return nil, nil, err
	}
	return applied, credits, nil
}
