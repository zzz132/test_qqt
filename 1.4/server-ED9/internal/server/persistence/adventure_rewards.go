package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
	"strings"
	"time"
)

// AdventureReward holds one account's award until the whole party finishes.
// Final rows are a once-per-match audit of the observed IP and actual charges.
type AdventureReward struct {
	// A server-authorized per-member final-target payment. Won and XP tiers do
	// not decide eligibility. Nonfinal escrow retains it but never pays it.
	MoneyAward                              *MoneyAward
	MoneyCredit                             *MoneyCredit // In-memory committed receipt only.
	UIN, GameID                             uint32
	RouteID                                 uint32 // Server-frozen original route; zero keeps legacy/unknown rows ineligible for the new time bonus.
	RemoteIP                                string
	BaseCourage                             uint32
	AwardMultiplier                         float64 // Normal reward multiplier; also used by the replacement clear-time penalty.
	ClearTimeViolated                       bool
	RankingBaseCourage                      *uint32
	Won, Ready, Final                       bool
	WholeElapsedMS, ShortestStageMS         uint32
	ExperienceMultiplier, CourageMultiplier uint32
	DeductedExperience, DeductedCourage     uint64
	AwardedExperience                       uint32
	// New narrow minimum-time evidence is committed into enforcement_evidence
	// atomically with the final reward. Ordinary legacy ledger rows are unchanged.
	MinimumVictoryEvidence []securityaudit.MinimumVictoryEvidence
	// Whole-party active-item experience snapshot. ItemUseRuleVersion zero is a
	// legacy row (registration, departure escrow, or any settlement written
	// before the 2026-11-17 rule) and never receives a retroactive multiplier.
	ItemUseRuleVersion uint32
	ItemUseCount       uint32
	ItemUsePercent     uint32
	// Per-account final-settlement contribution tier. Version zero is a legacy
	// row or unavailable evidence and keeps the original ordinary award; it is
	// never treated as measured zero damage. The tier is applied after every
	// positive experience multiplier, including the item-use snapshot above.
	ContributionRuleVersion     uint32
	ContributionPercent         uint32
	NormalFinalExperience       uint32
	RequestedDeduction          uint64
	BalanceBefore, BalanceAfter int64
}

// A registration row may acquire its first route on capture. A ready escrow
// (including an old unknown route0) cannot acquire a different original route.
type AdventureRewardRouteMismatchError struct {
	GameID, UIN, Previous, Incoming uint32
}

func (err *AdventureRewardRouteMismatchError) Error() string {
	return fmt.Sprintf("adventure game %d account %d original route is immutable (%d -> %d)", err.GameID, err.UIN, err.Previous, err.Incoming)
}

func (store *PlayerStore) normalizeAdventureRewards(ctx context.Context) error {
	_, err := store.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS adventure_reward_ledger (
		run_nonce TEXT NOT NULL, game_id INTEGER NOT NULL, uin INTEGER NOT NULL,
		remote_ip TEXT NOT NULL, base_courage INTEGER NOT NULL,
		won INTEGER NOT NULL, ready INTEGER NOT NULL, finalized INTEGER NOT NULL,
		whole_elapsed_ms INTEGER NOT NULL, shortest_stage_ms INTEGER NOT NULL,
		experience_multiplier INTEGER NOT NULL, courage_multiplier INTEGER NOT NULL,
		deducted_experience INTEGER NOT NULL, deducted_courage INTEGER NOT NULL, awarded_experience INTEGER NOT NULL,
		updated_unix INTEGER NOT NULL, ranking_base_courage INTEGER,
		award_multiplier REAL NOT NULL DEFAULT 1, clear_time_violated INTEGER NOT NULL DEFAULT 0, victory_money INTEGER NOT NULL DEFAULT 0, route_id INTEGER NOT NULL DEFAULT 0, voided INTEGER NOT NULL DEFAULT 0,
		item_use_rule_version INTEGER NOT NULL DEFAULT 0, item_use_count INTEGER NOT NULL DEFAULT 0, item_use_percent INTEGER NOT NULL DEFAULT 0,
		contribution_rule_version INTEGER NOT NULL DEFAULT 0, contribution_percent INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(run_nonce, game_id, uin))`)
	if err != nil {
		return err
	}
	rows, err := store.db.QueryContext(ctx, `PRAGMA table_info(adventure_reward_ledger)`)
	if err != nil {
		return err
	}
	found, foundAward, foundClear, foundMoney, foundRoute := false, false, false, false, false
	foundVoided := false
	// Each new snapshot column is tracked separately: an interrupted migration
	// can leave a prefix of them behind, and the restart must still add every
	// column the pending-row SELECT reads.
	foundItemRuleVersion, foundItemCount, foundItemPercent := false, false, false
	foundContributionRuleVersion, foundContributionPercent := false, false
	for rows.Next() {
		var id, notNull, primaryKey int
		var name, kind string
		var defaultValue any
		if err = rows.Scan(&id, &name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		found = found || name == "ranking_base_courage"
		foundAward = foundAward || name == "award_multiplier"
		foundClear = foundClear || name == "clear_time_violated"
		foundMoney = foundMoney || name == "victory_money"
		foundRoute = foundRoute || name == "route_id"
		foundVoided = foundVoided || name == "voided"
		foundItemRuleVersion = foundItemRuleVersion || name == "item_use_rule_version"
		foundItemCount = foundItemCount || name == "item_use_count"
		foundItemPercent = foundItemPercent || name == "item_use_percent"
		foundContributionRuleVersion = foundContributionRuleVersion || name == "contribution_rule_version"
		foundContributionPercent = foundContributionPercent || name == "contribution_percent"
	}
	rowErr := rows.Err()
	rows.Close()
	if rowErr != nil {
		return rowErr
	}
	if !found {
		_, err = store.db.ExecContext(ctx, `ALTER TABLE adventure_reward_ledger ADD COLUMN ranking_base_courage INTEGER`)
		if err != nil {
			return err
		}
	}
	if !foundAward {
		_, err = store.db.ExecContext(ctx, `ALTER TABLE adventure_reward_ledger ADD COLUMN award_multiplier REAL NOT NULL DEFAULT 1`)
		if err != nil {
			return err
		}
	}
	if !foundClear {
		_, err = store.db.ExecContext(ctx, `ALTER TABLE adventure_reward_ledger ADD COLUMN clear_time_violated INTEGER NOT NULL DEFAULT 0`)
		if err != nil {
			return err
		}
	}
	// These legacy columns remain readable for audit and unstarted-round cleanup.
	if !foundMoney {
		if _, err = store.db.ExecContext(ctx, `ALTER TABLE adventure_reward_ledger ADD COLUMN victory_money INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if !foundRoute {
		if _, err = store.db.ExecContext(ctx, `ALTER TABLE adventure_reward_ledger ADD COLUMN route_id INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if !foundVoided {
		if _, err = store.db.ExecContext(ctx, `ALTER TABLE adventure_reward_ledger ADD COLUMN voided INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	// The whole-party active-item rule is a new durable snapshot. Existing rows
	// keep version 0, count 0 and percent 0, which is the legacy award. Add each
	// column on its own so a partial/interrupted migration is completed instead
	// of being trusted because its first column already exists.
	for _, column := range []struct {
		present bool
		name    string
	}{
		{foundItemRuleVersion, "item_use_rule_version"},
		{foundItemCount, "item_use_count"},
		{foundItemPercent, "item_use_percent"},
		{foundContributionRuleVersion, "contribution_rule_version"},
		{foundContributionPercent, "contribution_percent"},
	} {
		if column.present {
			continue
		}
		if _, err = store.db.ExecContext(ctx, `ALTER TABLE adventure_reward_ledger ADD COLUMN `+column.name+` INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if err = store.normalizeAdventureMoneyColumn(ctx); err != nil {
		return err
	}
	return store.normalizeEnforcementEvidence(ctx)
}

func writeAdventureRewardTx(ctx context.Context, tx *sql.Tx, nonce string, reward AdventureReward) error {
	teamMoneyJSON, err := encodeAdventureTeamMoneyAward(reward.MoneyAward)
	if err != nil {
		return err
	}
	if len(nonce) != 32 || reward.GameID == 0 || reward.UIN == 0 {
		return fmt.Errorf("adventure reward requires process identity, game and account")
	}
	if reward.AwardMultiplier == 0 {
		reward.AwardMultiplier = 1
	}
	if !adventurereward.ValidMultiplier(reward.AwardMultiplier) {
		return fmt.Errorf("invalid adventure award multiplier %g", reward.AwardMultiplier)
	}
	if !adventurereward.ItemUseSnapshotValid(reward.ItemUseRuleVersion, reward.ItemUseCount, reward.ItemUsePercent) {
		return fmt.Errorf("invalid adventure item-use snapshot version=%d uses=%d percent=%d",
			reward.ItemUseRuleVersion, reward.ItemUseCount, reward.ItemUsePercent)
	}
	if !adventurereward.ContributionSnapshotValid(reward.ContributionRuleVersion, reward.ContributionPercent) {
		return fmt.Errorf("invalid adventure contribution snapshot version=%d percent=%d",
			reward.ContributionRuleVersion, reward.ContributionPercent)
	}
	ip := reward.RemoteIP
	if ip != "" {
		var err error
		ip, err = NormalizeBanIP(ip)
		if err != nil {
			return fmt.Errorf("adventure observed peer IP: %w", err)
		}
	}
	var rankingBase any
	if reward.RankingBaseCourage != nil {
		rankingBase = *reward.RankingBaseCourage
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO adventure_reward_ledger
		(run_nonce,game_id,uin,remote_ip,base_courage,won,ready,finalized,whole_elapsed_ms,shortest_stage_ms,
		experience_multiplier,courage_multiplier,deducted_experience,deducted_courage,awarded_experience,updated_unix,ranking_base_courage,award_multiplier,clear_time_violated,route_id,item_use_rule_version,item_use_count,item_use_percent,contribution_rule_version,contribution_percent,team_money_award_json)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(run_nonce,game_id,uin) DO UPDATE SET
		remote_ip=CASE WHEN excluded.remote_ip='' THEN adventure_reward_ledger.remote_ip ELSE excluded.remote_ip END,
		base_courage=excluded.base_courage,won=excluded.won,ready=excluded.ready,finalized=excluded.finalized,
		whole_elapsed_ms=excluded.whole_elapsed_ms,shortest_stage_ms=excluded.shortest_stage_ms,
		experience_multiplier=excluded.experience_multiplier,courage_multiplier=excluded.courage_multiplier,
		deducted_experience=excluded.deducted_experience,deducted_courage=excluded.deducted_courage,awarded_experience=excluded.awarded_experience,
		updated_unix=excluded.updated_unix,ranking_base_courage=excluded.ranking_base_courage,award_multiplier=excluded.award_multiplier,clear_time_violated=excluded.clear_time_violated,route_id=excluded.route_id,
		item_use_rule_version=excluded.item_use_rule_version,item_use_count=excluded.item_use_count,item_use_percent=excluded.item_use_percent,
		contribution_rule_version=excluded.contribution_rule_version,contribution_percent=excluded.contribution_percent,
		team_money_award_json=excluded.team_money_award_json WHERE adventure_reward_ledger.finalized=0
		AND adventure_reward_ledger.voided=0
		AND (adventure_reward_ledger.ready=0 OR adventure_reward_ledger.route_id=excluded.route_id)`,
		nonce, reward.GameID, reward.UIN, ip, reward.BaseCourage, reward.Won, reward.Ready, reward.Final,
		reward.WholeElapsedMS, reward.ShortestStageMS, reward.ExperienceMultiplier, reward.CourageMultiplier,
		reward.DeductedExperience, reward.DeductedCourage, reward.AwardedExperience, time.Now().Unix(), rankingBase, reward.AwardMultiplier, reward.ClearTimeViolated, reward.RouteID,
		reward.ItemUseRuleVersion, reward.ItemUseCount, reward.ItemUsePercent, reward.ContributionRuleVersion, reward.ContributionPercent, teamMoneyJSON)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		var original uint32
		var ready bool
		if err = tx.QueryRowContext(ctx, `SELECT route_id,ready FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? AND uin=?`, nonce, reward.GameID, reward.UIN).Scan(&original, &ready); err != nil {
			return err
		}
		if ready && original != reward.RouteID {
			return &AdventureRewardRouteMismatchError{GameID: reward.GameID, UIN: reward.UIN, Previous: original, Incoming: reward.RouteID}
		}
		return ErrMatchSettlementAlreadyApplied
	}
	return writeMinimumVictoryEvidenceTx(ctx, tx, nonce, reward)
}

func (store *PlayerStore) PendingAdventureRewards(ctx context.Context, nonce string, gameID uint32) ([]AdventureReward, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT uin,game_id,remote_ip,base_courage,won,ready,ranking_base_courage,award_multiplier,clear_time_violated,route_id,item_use_rule_version,item_use_count,item_use_percent,contribution_rule_version,contribution_percent,team_money_award_json
		FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? AND finalized=0 AND voided=0 ORDER BY uin`, nonce, gameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []AdventureReward
	for rows.Next() {
		var entry AdventureReward
		var teamMoneyJSON string
		var base sql.NullInt64
		if err = rows.Scan(&entry.UIN, &entry.GameID, &entry.RemoteIP, &entry.BaseCourage, &entry.Won, &entry.Ready, &base, &entry.AwardMultiplier, &entry.ClearTimeViolated, &entry.RouteID,
			&entry.ItemUseRuleVersion, &entry.ItemUseCount, &entry.ItemUsePercent, &entry.ContributionRuleVersion, &entry.ContributionPercent, &teamMoneyJSON); err != nil {
			return nil, err
		}
		if entry.MoneyAward, err = decodeAdventureTeamMoneyAward(teamMoneyJSON); err != nil {
			return nil, err
		}
		if base.Valid {
			value := uint32(base.Int64)
			entry.RankingBaseCourage = &value
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

// AdventureRewardLedgerState reports the durable escrow state of one game:
// total frozen rows, rows whose final settlement was applied, and rows already
// permanently voided. A departure-stage reward event is not proof that the
// final adventure ledger was paid, so a terminal recovery must consult this
// state instead of the generic per-stage receipt alone.
func (store *PlayerStore) AdventureRewardLedgerState(ctx context.Context, nonce string, gameID uint32) (total, finalized, voided int, err error) {
	if len(nonce) != 32 || gameID == 0 {
		return 0, 0, 0, fmt.Errorf("adventure reward ledger state requires process and game identity")
	}
	err = store.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=?`, nonce, gameID).Scan(&total, &finalized, &voided)
	return total, finalized, voided, err
}

// VoidUnpaidAdventureRewards permanently closes the unpaid escrow of a denied
// game. Already finalized rows and the rewards committed earlier in the same
// game are untouched, so this is a forward denial, never a clawback. The
// voided flag is durable: a later cleanup or retry cannot pay these rows.
// AdventureRewardRecipientState classifies exactly one frozen room-settlement
// recipient's durable ledger row. The final room transaction writes this row
// (finalized=1) in the same SQL statement batch as the account profile, so a
// finalized row is a durable room-batch credential for that account, while a
// departure-stage reward event alone is not.
const (
	AdventureRecipientAbsent    byte = 0
	AdventureRecipientFinalized byte = 1
	AdventureRecipientPending   byte = 2
	AdventureRecipientVoided    byte = 3
)

func (store *PlayerStore) AdventureRewardRecipientStates(ctx context.Context, nonce string, gameID uint32, uins []uint32) (map[uint32]byte, error) {
	if len(nonce) != 32 || gameID == 0 || len(uins) == 0 {
		return nil, fmt.Errorf("adventure recipient states require process, game and account identity")
	}
	placeholders := make([]string, len(uins))
	args := make([]any, 0, len(uins)+2)
	args = append(args, nonce, gameID)
	for index, uin := range uins {
		if uin == 0 {
			return nil, fmt.Errorf("adventure recipient state has a zero account")
		}
		placeholders[index] = "?"
		args = append(args, uin)
	}
	rows, err := store.db.QueryContext(ctx, `SELECT uin, finalized, voided FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? AND uin IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make(map[uint32]byte, len(uins))
	for rows.Next() {
		var uin uint32
		var finalized, voided int
		if err = rows.Scan(&uin, &finalized, &voided); err != nil {
			return nil, err
		}
		switch {
		case voided != 0:
			states[uin] = AdventureRecipientVoided
		case finalized != 0:
			states[uin] = AdventureRecipientFinalized
		default:
			states[uin] = AdventureRecipientPending
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return states, nil
}

func (store *PlayerStore) VoidUnpaidAdventureRewards(ctx context.Context, nonce string, gameID uint32) (int64, error) {
	if len(nonce) != 32 || gameID == 0 {
		return 0, fmt.Errorf("voided adventure rewards require process and game identity")
	}
	result, err := store.db.ExecContext(ctx, `UPDATE adventure_reward_ledger SET voided=1, updated_unix=? WHERE run_nonce=? AND game_id=? AND finalized=0 AND voided=0`, time.Now().Unix(), nonce, gameID)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (store *PlayerStore) InitializeAdventureRewards(ctx context.Context, nonce string, rewards []AdventureReward) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, reward := range rewards {
		var exists int
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? AND uin=?`, nonce, reward.GameID, reward.UIN).Scan(&exists)
		if err == nil {
			continue
		} // registration must never erase a held reward
		if err != sql.ErrNoRows {
			return err
		}
		if reward.Ready || reward.Final || reward.MoneyAward != nil {
			return fmt.Errorf("participant registration cannot settle a reward")
		}
		if err = writeAdventureRewardTx(ctx, tx, nonce, reward); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (store *PlayerStore) SaveAdventureMatchProfilesWithPetGrowth(ctx context.Context, profiles map[uint32]game.PlayerProfile,
	growth map[uint32]PetGrowth, stages map[uint32]uint32, nonce string, rewards []AdventureReward, baseRankings ...map[uint32]BaseRankingChange) error {
	if len(nonce) != 32 {
		return fmt.Errorf("adventure settlement requires process nonce")
	}
	return store.saveProfilesWithPetGrowth(ctx, profiles, growth, stages, nonce, rewards, baseRankings)
}
