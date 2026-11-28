package application

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

func (service *PlayerService) InventoryKindCount(ctx context.Context, uin uint32, at time.Time) (int, error) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	return service.repository.InventoryKindCount(ctx, uin, at)
}

// ReadProfileSnapshot keeps the account mutation lock through publication of a
// freshly loaded equipment projection. publish must only build/enqueue its
// response: it must not wait for network I/O or re-enter PlayerService. This
// prevents a delayed balance refresh from overtaking a newer account mutation.
// The projection is not saved, and changes to the callback value are view only.
func (service *PlayerService) ReadProfileSnapshot(ctx context.Context, uin uint32, publish func(game.PlayerProfile) error) error {
	if service == nil || service.repository == nil || uin == 0 || publish == nil {
		return fmt.Errorf("profile snapshot requires an account and publisher")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	profile, err := service.loadLocked(ctx, uin)
	if err != nil {
		return err
	}
	return publish(profile)
}

// ReadPublicProfileSnapshot publishes a display-only projection under the same
// account lock used by mutations. The callback must only build/enqueue a reply
// and must not re-enter PlayerService or retain this view as account state.
func (service *PlayerService) ReadPublicProfileSnapshot(ctx context.Context, uin uint32, publish func(game.PlayerProfile) error) error {
	if service == nil || service.repository == nil || uin == 0 || publish == nil {
		return fmt.Errorf("public profile snapshot requires an account and publisher")
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	var profile game.PlayerProfile
	var err error
	if reader, ok := service.repository.(interface {
		LoadPublicProfile(context.Context, uint32) (game.PlayerProfile, error)
	}); ok {
		profile, err = reader.LoadPublicProfile(ctx, uin)
	} else {
		profile, err = service.loadLocked(ctx, uin)
	}
	if err != nil {
		return err
	}
	return publish(profile)
}
