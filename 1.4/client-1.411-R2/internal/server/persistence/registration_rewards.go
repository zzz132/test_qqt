package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// RegistrationRewardClaimID is stable across template edits. The existing
// welcome-claim ledger survives account deletion, so a reused UIN cannot claim
// another new-registration reward. It is separate from opening campaigns.
const RegistrationRewardClaimID = "qqt-new-registration-v1"

type RegistrationRewardTemplate struct {
	Enabled bool         `json:"enabled"`
	Money   uint32       `json:"money"`
	Items   []RewardItem `json:"items"`
}

func (reward RegistrationRewardTemplate) Clone() RegistrationRewardTemplate {
	reward.Items = append([]RewardItem(nil), reward.Items...)
	return reward
}

func (reward RegistrationRewardTemplate) Validate() error {
	if !reward.Enabled && reward.Money == 0 && len(reward.Items) == 0 {
		return nil
	}
	return (RewardGrant{Money: reward.Money, Items: reward.Items}).ValidateContents()
}

// Embedding preserves the old profile JSON shape. Old pending requests have no
// reward metadata and never gain rewards retroactively when approved.
type registrationProfileSnapshot struct {
	game.PlayerProfile
	RegistrationReward *RegistrationRewardTemplate `json:"registration_reward,omitempty"`
}

func applyRegistrationRewardTx(ctx context.Context, tx *sql.Tx, uin uint32, reward RegistrationRewardTemplate) error {
	if err := reward.Validate(); err != nil {
		return err
	}
	// Record disabled snapshots too: later template changes must not turn a
	// delete/recreate of this registration into a first reward claim.
	claim, err := tx.ExecContext(ctx, `INSERT INTO player_welcome_claims(uin,campaign_id,claimed_unix) VALUES(?,?,?) ON CONFLICT(uin,campaign_id) DO NOTHING`, uin, RegistrationRewardClaimID, time.Now().Unix())
	if err != nil {
		return err
	}
	inserted, err := claim.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 0 || !reward.Enabled {
		return nil
	}
	profile, err := readProfileRecordTx(ctx, tx, uin)
	if err != nil {
		return err
	}
	if profile.GameInfo.Money > game.MaxGameMoney-reward.Money {
		return fmt.Errorf("new-registration money exceeds account limit: %w", ErrRewardLimitReached)
	}
	if reward.Money != 0 {
		profile.GameInfo.Money += reward.Money
		if err := writeProfileRecordTx(ctx, tx, uin, profile); err != nil {
			return err
		}
	}
	ids := make([]uint16, 0, len(reward.Items))
	for _, item := range reward.Items {
		ids = append(ids, item.ItemID)
	}
	if err := validateInventoryKindLimitTx(ctx, tx, uin, ids); err != nil {
		return err
	}
	details := GMHistoryDetails{Scope: "new_registration", RecipientCount: 1, Money: reward.Money}
	for _, item := range reward.Items {
		if err := grantWelcomeItemTx(ctx, tx, uin, game.NewPermanentItemInfo(item.ItemID, item.Quantity)); err != nil {
			return err
		}
		details.Items = append(details.Items, GMHistoryItem{RewardItem: item})
	}
	return insertGMHistoryTx(ctx, tx, "rewards", "new-registration", details, []uint32{uin})
}
