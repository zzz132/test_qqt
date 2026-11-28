package application

import (
	"context"
	"fmt"
	"qqtang/internal/game/petegg"
	"qqtang/internal/protocol/game"
)

func (service *PlayerService) ClaimPetEgg(ctx context.Context, uin uint32, token string, reward petegg.Reward) (game.PlayerProfile, error) {
	repo, ok := service.repository.(interface {
		ClaimPetEgg(context.Context, uint32, string, petegg.Reward) error
	})
	if !ok {
		return game.PlayerProfile{}, fmt.Errorf("pet egg storage unavailable")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	if err := repo.ClaimPetEgg(ctx, uin, token, reward); err != nil {
		return game.PlayerProfile{}, err
	}
	return service.loadLocked(ctx, uin)
}
