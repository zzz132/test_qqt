package application

import (
	"context"
	"time"
)

type staffPolicyRepository interface {
	StaffPolicyAccounts(context.Context) ([]uint32, error)
	ReconcileStaffPolicyAccount(context.Context, uint32, time.Time) (bool, error)
}

// Share the same account locks as purchases, GM edits and match settlement.
// No profile remains locked while another account is reconciled.
func (service *PlayerService) ReconcileStaffPolicies(ctx context.Context, at time.Time) ([]uint32, error) {
	repository, ok := service.repository.(staffPolicyRepository)
	if !ok {
		return nil, nil
	}
	uins, err := repository.StaffPolicyAccounts(ctx)
	if err != nil {
		return nil, err
	}
	var changed []uint32
	for _, uin := range uins {
		unlock := service.lockPlayer(uin)
		updated, err := repository.ReconcileStaffPolicyAccount(ctx, uin, at)
		unlock()
		if err != nil {
			return changed, err
		}
		if updated {
			changed = append(changed, uin)
		}
	}
	return changed, nil
}
