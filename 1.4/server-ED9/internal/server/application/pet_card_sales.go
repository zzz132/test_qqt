package application

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type petCardSaleRepository interface {
	QuotePetCardSale(context.Context, uint32, uint16, time.Time) (persistence.PetCardSaleQuote, error)
	SellPetCard(context.Context, uint32, uint16, string, time.Time) (persistence.PetCardSaleResult, error)
}

type petCardSaleCountRepository interface {
	QuotePetCardSaleCount(context.Context, uint32, uint16, uint32, time.Time) (persistence.PetCardSaleQuote, error)
	SellPetCardCount(context.Context, uint32, uint16, uint32, string, time.Time) (persistence.PetCardSaleResult, error)
}

func (service *PlayerService) QuotePetCardSaleCount(ctx context.Context, uin uint32, itemID uint16, count uint32) (persistence.PetCardSaleQuote, error) {
	repository, ok := service.repository.(petCardSaleCountRepository)
	if !ok {
		return persistence.PetCardSaleQuote{}, fmt.Errorf("pet card quantity sales unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	return repository.QuotePetCardSaleCount(ctx, uin, itemID, count, time.Now())
}

func (service *PlayerService) SellPetCardCount(ctx context.Context, uin uint32, itemID uint16, count uint32, token string) (persistence.PetCardSaleResult, game.PlayerProfile, error) {
	repository, ok := service.repository.(petCardSaleCountRepository)
	if !ok {
		return persistence.PetCardSaleResult{}, game.PlayerProfile{}, fmt.Errorf("pet card quantity sales unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	result, err := repository.SellPetCardCount(ctx, uin, itemID, count, token, time.Now())
	if err != nil {
		return result, game.PlayerProfile{}, err
	}
	return service.petCardSaleCurrentLocked(ctx, uin, itemID, result)
}

func (service *PlayerService) QuotePetCardSale(ctx context.Context, uin uint32, itemID uint16) (persistence.PetCardSaleQuote, error) {
	repository, ok := service.repository.(petCardSaleRepository)
	if !ok {
		return persistence.PetCardSaleQuote{}, fmt.Errorf("pet card sales unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	return repository.QuotePetCardSale(ctx, uin, itemID, time.Now())
}

func (service *PlayerService) SellPetCard(ctx context.Context, uin uint32, itemID uint16, token string) (persistence.PetCardSaleResult, game.PlayerProfile, error) {
	repository, ok := service.repository.(petCardSaleRepository)
	if !ok {
		return persistence.PetCardSaleResult{}, game.PlayerProfile{}, fmt.Errorf("pet card sales unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	result, err := repository.SellPetCard(ctx, uin, itemID, token, time.Now())
	if err != nil {
		return result, game.PlayerProfile{}, err
	}
	return service.petCardSaleCurrentLocked(ctx, uin, itemID, result)
}

func (service *PlayerService) petCardSaleCurrentLocked(ctx context.Context, uin uint32, itemID uint16, result persistence.PetCardSaleResult) (persistence.PetCardSaleResult, game.PlayerProfile, error) {
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		return result, game.PlayerProfile{}, err
	}
	result.Balance = profile.GameInfo.Money
	result.Item = game.NewPermanentItemInfo(itemID, 0)
	for _, item := range profile.Inventory {
		if item.ItemID == itemID {
			result.Item = item
			break
		}
	}
	return result, profile, nil
}

// WithPetCardSaleProjection holds the same account lock through notification
// enqueueing. A delayed post-response callback must publish the current wallet
// and inventory, never overwrite a later purchase/sale with its old receipt.
func (service *PlayerService) WithPetCardSaleProjection(ctx context.Context, uin uint32, itemID uint16, publish func(game.PlayerProfile, game.ItemInfo)) error {
	unlock := service.lockPlayer(uin)
	defer unlock()
	profile, err := service.repository.Load(ctx, uin)
	if err != nil {
		return err
	}
	item := game.NewPermanentItemInfo(itemID, 0)
	for _, candidate := range profile.Inventory {
		if candidate.ItemID == itemID {
			item = candidate
			break
		}
	}
	publish(profile, item)
	return nil
}
