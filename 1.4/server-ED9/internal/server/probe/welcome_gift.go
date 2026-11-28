package probe

import (
	"context"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func (config WelcomeGiftConfig) campaign() persistence.WelcomeGiftCampaign {
	gift := persistence.WelcomeGiftCampaign{
		ID:                    config.CampaignID,
		Items:                 append([]game.ItemInfo(nil), config.Items...),
		Money:                 config.Money,
		PetTypeID:             config.PetTypeID,
		PetName:               config.PetName,
		PurpleDiamondDuration: time.Duration(config.PurpleDiamondDays) * 24 * time.Hour,
	}
	for _, item := range config.TimedItems {
		gift.TimedItems = append(gift.TimedItems, persistence.WelcomeTimedItem{
			ItemID: item.ItemID, DurationDays: item.DurationDays, DurationYears: item.DurationYears,
		})
	}
	return gift
}

// effectivePublicProfile is a view only. Never store this copy in a session or
// save it back to profile_json: the temporary VIP bit must expire naturally.
func (server *Server) effectivePublicProfile(ctx context.Context, uin uint32, stored game.PlayerProfile, now time.Time) (game.PlayerProfile, error) {
	if server == nil || server.playerStore == nil {
		return stored, nil
	}
	identity, err := server.playerStore.EffectiveIdentity(ctx, uin, stored.Identity, now)
	if err != nil {
		return stored, err
	}
	stored.Identity = identity
	return stored, nil
}
