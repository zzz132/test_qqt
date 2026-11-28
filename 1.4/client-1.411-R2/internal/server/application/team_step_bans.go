package application

import (
	"context"
	"fmt"
	"qqtang/internal/server/persistence"
	"sort"
	"time"
)

// Serialize the entire frozen roster against ordinary settlement/GM/profile
// writes in the same order as existing multi-account application operations.
func (service *PlayerService) ApplyTeamStepBan(ctx context.Context, request persistence.TeamStepBan, now time.Time) (persistence.TeamStepBanReceipt, error) {
	if service == nil || len(request.UINs) == 0 || len(request.UINs) > 8 {
		return persistence.TeamStepBanReceipt{}, fmt.Errorf("player service unavailable")
	}
	repository, ok := service.repository.(interface {
		ApplyTeamStepBan(context.Context, persistence.TeamStepBan, time.Time) (persistence.TeamStepBanReceipt, error)
	})
	if !ok {
		return persistence.TeamStepBanReceipt{}, fmt.Errorf("team-step atomic store unavailable")
	}
	uins := append([]uint32(nil), request.UINs...)
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	for i, uin := range uins {
		if i > 0 && uins[i-1] == uin {
			continue
		}
		unlock := service.lockPlayer(uin)
		defer unlock()
	}
	return repository.ApplyTeamStepBan(ctx, request, now)
}
