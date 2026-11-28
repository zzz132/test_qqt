package application

import (
	"context"
	"fmt"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"time"
)

func (s *PlayerService) ClaimAdventureCoin(ctx context.Context, uin uint32, token, journey string, policy moneyreward.Adventure, at time.Time) (game.PlayerProfile, persistence.MoneyCredit, error) {
	repo, ok := s.repository.(interface {
		ClaimAdventureCoin(context.Context, uint32, string, string, moneyreward.Adventure, time.Time) (persistence.MoneyCredit, error)
	})
	if !ok {
		return game.PlayerProfile{}, persistence.MoneyCredit{}, fmt.Errorf("adventure coin storage unavailable")
	}
	unlock := s.lockPlayer(uin)
	defer unlock()
	credit, err := repo.ClaimAdventureCoin(ctx, uin, token, journey, policy, at)
	if err != nil {
		return game.PlayerProfile{}, credit, err
	}
	p, err := s.loadLocked(ctx, uin)
	return p, credit, err
}
