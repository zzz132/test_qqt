package persistence

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
)

var ErrAdventureCoinCap = errors.New("探险糖币已达到单局、每日或余额上限，无法拾取。")

const adventureCoinClaimsSchema = `CREATE TABLE IF NOT EXISTS adventure_coin_claims (
 token TEXT PRIMARY KEY, journey TEXT NOT NULL, uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
 day TEXT NOT NULL, awarded INTEGER NOT NULL CHECK(awarded > 0 AND awarded <= 500)
); CREATE INDEX IF NOT EXISTS adventure_coin_journey ON adventure_coin_claims(journey,uin)`

// Only server-owned scene instances reach this operation. Token, recipient,
// wallet, round allowance and daily allowance commit in the same transaction.
func (s *PlayerStore) ClaimAdventureCoin(ctx context.Context, uin uint32, token, journey string, policy moneyreward.Adventure, at time.Time) (MoneyCredit, error) {
	for _, v := range []struct {
		text string
		size int
	}{{token, 64}, {journey, 32}} {
		if b, err := hex.DecodeString(v.text); err != nil || len(b)*2 != v.size {
			return MoneyCredit{}, fmt.Errorf("invalid adventure coin identity")
		}
	}
	if uin == 0 || !policy.Ground || !policy.ValidCoinValue() || policy.N > moneyreward.MaxGroundN || policy.N == 0 || policy.RoundLimit > 100000 || policy.DailyLimit > 1000000000 {
		return MoneyCredit{}, fmt.Errorf("invalid adventure coin policy")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MoneyCredit{}, err
	}
	defer tx.Rollback()
	var owner, prior uint32
	var priorJourney, day string
	err = tx.QueryRowContext(ctx, `SELECT uin,journey,day,awarded FROM adventure_coin_claims WHERE token=?`, token).Scan(&owner, &priorJourney, &day, &prior)
	if err == nil {
		if owner != uin || priorJourney != journey {
			return MoneyCredit{}, fmt.Errorf("adventure coin claim conflict")
		}
		var daily uint32
		if err = tx.QueryRowContext(ctx, `SELECT money FROM player_daily_adventure_money WHERE uin=? AND day=?`, uin, day).Scan(&daily); err != nil {
			return MoneyCredit{}, err
		}
		return MoneyCredit{Awarded: prior, DailyTotal: daily}, nil
	}
	if err != sql.ErrNoRows {
		return MoneyCredit{}, err
	}
	var earned uint32
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(awarded),0) FROM adventure_coin_claims WHERE journey=? AND uin=?`, journey, uin).Scan(&earned); err != nil {
		return MoneyCredit{}, err
	}
	if earned >= policy.RoundLimit {
		return MoneyCredit{}, ErrAdventureCoinCap
	}
	var raw string
	if err = tx.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=?`, uin).Scan(&raw); err != nil {
		return MoneyCredit{}, err
	}
	var p game.PlayerProfile
	if err = json.Unmarshal([]byte(raw), &p); err != nil {
		return MoneyCredit{}, err
	}
	day = moneyreward.Day(at)
	p, credit, err := capMoneyRewardTx(ctx, tx, uin, p, MoneyAward{Bucket: "adventure", Day: day, DailyLimit: policy.DailyLimit, Requested: min(policy.UnitValue(), policy.RoundLimit-earned)})
	if err != nil {
		return MoneyCredit{}, err
	}
	if credit.Awarded == 0 {
		return MoneyCredit{}, ErrAdventureCoinCap
	}
	// Patch just the wallet: preserve unknown profile fields and inventory.
	if _, err = tx.ExecContext(ctx, `UPDATE local_players SET profile_json=json_set(profile_json,'$.game_info.money',?),updated_utc=? WHERE uin=?`, p.GameInfo.Money, at.UTC().Format(time.RFC3339Nano), uin); err != nil {
		return MoneyCredit{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO adventure_coin_claims(token,journey,uin,day,awarded) VALUES(?,?,?,?,?)`, token, journey, uin, day, credit.Awarded); err != nil {
		return MoneyCredit{}, err
	}
	if err = tx.Commit(); err != nil {
		return MoneyCredit{}, err
	}
	return credit, nil
}

func (s *PlayerStore) AdventureCoinTotal(ctx context.Context, uin uint32, journey string) (uint32, error) {
	var n uint32
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(awarded),0) FROM adventure_coin_claims WHERE uin=? AND journey=?`, uin, journey).Scan(&n)
	return n, err
}

// Called inside startup normalization's transaction. Keep old receipts and
// their indexes/triggers while widening the denomination bound atomically.
func normalizeAdventureCoinClaimsTx(ctx context.Context, tx *sql.Tx) error {
	var schema string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='adventure_coin_claims'`).Scan(&schema); err != nil {
		return err
	}
	normal := strings.ToLower(strings.Join(strings.Fields(schema), ""))
	if strings.Contains(normal, "awarded<=500") {
		return nil
	}
	if !strings.Contains(normal, "awarded<=100") {
		return fmt.Errorf("unrecognized adventure coin receipt schema")
	}
	rows, err := tx.QueryContext(ctx, `SELECT sql FROM sqlite_master WHERE tbl_name='adventure_coin_claims' AND type IN ('index','trigger') AND sql IS NOT NULL`)
	if err != nil {
		return err
	}
	var objects []string
	for rows.Next() {
		var statement string
		if err = rows.Scan(&statement); err != nil {
			rows.Close()
			return err
		}
		objects = append(objects, statement)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, statement := range []string{
		`CREATE TABLE adventure_coin_claims_500 (token TEXT PRIMARY KEY, journey TEXT NOT NULL, uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE, day TEXT NOT NULL, awarded INTEGER NOT NULL CHECK(awarded > 0 AND awarded <= 500))`,
		`INSERT INTO adventure_coin_claims_500(token,journey,uin,day,awarded) SELECT token,journey,uin,day,awarded FROM adventure_coin_claims`,
		`DROP TABLE adventure_coin_claims`,
		`ALTER TABLE adventure_coin_claims_500 RENAME TO adventure_coin_claims`,
	} {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	for _, statement := range objects {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}
