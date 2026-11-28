package application

import (
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMBatchesSerializeWithProfileUpdates(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, uin := range []uint32{1000001, 1000002} {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.Money = 100
		profile.Identity = uint32(game.IdentityPurpleDiamond)
		profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20043, 7)}
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 5)
	go func() {
		<-start
		for range 30 {
			_, err := service.GrantRewardsToAll(t.Context(), persistence.RewardGrant{Money: 1, Items: []persistence.RewardItem{{ItemID: 20043, Quantity: 1}}})
			if err != nil {
				results <- err
				return
			}
		}
		results <- nil
	}()
	for _, uins := range [][]uint32{{1000001, 1000002}, {1000002, 1000001}} {
		go func() {
			<-start
			for range 30 {
				err := service.GrantRewards(t.Context(), persistence.RewardGrant{UINs: uins, Money: 1, Items: []persistence.RewardItem{{ItemID: 20043, Quantity: 1}}})
				if err != nil {
					results <- err
					return
				}
			}
			results <- nil
		}()
	}
	go func() {
		<-start
		for range 30 {
			err := service.SetIdentities(t.Context(), persistence.IdentityBatch{UINs: []uint32{1000002, 1000001}})
			if err != nil {
				results <- err
				return
			}
		}
		results <- nil
	}()
	go func() {
		<-start
		for range 30 {
			err := service.UpdateStoredProfile(t.Context(), 1000001, func(profile *game.PlayerProfile) error {
				profile.Nickname = "edited during reward"
				profile.GameInfo.Money++
				return nil
			})
			if err != nil {
				results <- err
				return
			}
		}
		results <- nil
	}()
	close(start)
	for range 5 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("overlapping reward batches did not finish")
		}
	}
	for uin, money := range map[uint32]uint32{1000001: 220, 1000002: 190} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.Identity != 0 || profile.GameInfo.Money != money || len(profile.Inventory) != 1 || profile.Inventory[0].NumOfItem != 97 {
			t.Fatalf("concurrent changes lost for %d: %+v, %v", uin, profile, err)
		}
		if uin == 1000001 && profile.Nickname != "edited during reward" {
			t.Fatalf("profile edit lost: %+v", profile)
		}
	}
}
