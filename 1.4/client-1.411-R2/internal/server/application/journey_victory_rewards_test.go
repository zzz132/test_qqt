package application

import (
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestJourneyWalletProjectionSerializesLaterPurchase(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	profile, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	profile.GameInfo.Money = 955
	if err = store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	projectionDone := make(chan error, 1)
	go func() {
		projectionDone <- service.WithAdventureRewardBalances(t.Context(), 1, func(info game.GameInfo) {
			if info.Money != 955 {
				t.Errorf("initial wallet=%d", info.Money)
			}
			close(entered)
			<-release
		})
	}()
	<-entered
	purchaseStarted := make(chan struct{})
	purchaseDone := make(chan error, 1)
	go func() {
		close(purchaseStarted)
		_, updateErr := service.UpdateProfile(t.Context(), 1, func(p *game.PlayerProfile) error { p.GameInfo.Money -= 700; return nil })
		purchaseDone <- updateErr
	}()
	<-purchaseStarted
	select {
	case updateErr := <-purchaseDone:
		close(release)
		<-projectionDone
		t.Fatalf("purchase escaped the account projection lock: %v", updateErr)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err = <-projectionDone; err != nil {
		t.Fatal(err)
	}
	if err = <-purchaseDone; err != nil {
		t.Fatal(err)
	}
	if err = service.WithAdventureRewardBalances(t.Context(), 1, func(info game.GameInfo) {
		if info.Money != 255 {
			t.Errorf("late projection resurrected spent coins: %d", info.Money)
		}
	}); err != nil {
		t.Fatal(err)
	}
}
