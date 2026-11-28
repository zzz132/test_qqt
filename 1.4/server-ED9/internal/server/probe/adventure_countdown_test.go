package probe

import (
	"fmt"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestAdventureFinalCountdownAllowsPickupsWithoutExtendingEnd(t *testing.T) {
	for _, players := range []int{1, 2} {
		t.Run(fmt.Sprint(players), func(t *testing.T) {
			t.Parallel()
			server, sessions, battle, _ := adventurePenaltyParty(t, players)
			server.serverLifecycle = newServerLifecycle()
			t.Cleanup(func() { close(server.done); server.wg.Wait() })
			if _, err := battle.RecordNPCDeath(100); err != nil {
				t.Fatal(err)
			}
			if _, err := battle.BeginFinalStageVictory(); err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			server.scheduleAdventureFinalVictory(adventureFinalVictorySchedule{gameID: 88, roomID: sessions[0].RoomID, clientTime: 90000, battle: battle})
			time.Sleep(150 * time.Millisecond)
			if !battle.ReplaySnapshot().FinalVictoryPending || !battle.CanCollectActivity(1, sessions[0].UIN) {
				t.Fatal("final clear immediately closed normal countdown/pickups")
			}
			time.Sleep(time.Until(started.Add(8 * time.Second)))
			packet := adventurePickupTestPackage(1, 88, adventurePickupTestMessage(t, game.NotifyPlayerGetItem,
				game.PlayerItemEvent{PlayerID: 1, ClientTime: 98000, ItemID: 28057, PosX: 40, PosY: 80}))
			if err := consumeAdventureItemPickupFastPackages([]game.GameplayDataPackage{packet}, 1, battle, 7, nil); err != nil {
				t.Fatal(err)
			}
			deadline := started.Add(13 * time.Second)
			for battle.ReplaySnapshot().FinalVictoryPending && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			elapsed := time.Since(started)
			if battle.ReplaySnapshot().FinalVictoryPending || elapsed < 10*time.Second || elapsed >= 13*time.Second {
				t.Fatalf("countdown shortened or pickup extended deadline: %s", elapsed)
			}
			if battle.CanCollectActivity(1, sessions[0].UIN) {
				t.Fatal("activity pickup stayed open after normal end")
			}
			if err := consumeAdventureItemPickupFastPackages([]game.GameplayDataPackage{packet}, 1, battle, 7, nil); err == nil {
				t.Fatal("ordinary pickup accepted after normal end")
			}
			items, err := battle.CollectedItems(1)
			if err != nil || len(items) != 1 || items[28057] != 1 {
				t.Fatalf("pre-end pickup lost or duplicated: %v, %v", items, err)
			}
			stats, err := battle.PlayerStatistics(1)
			if err != nil || stats.RewardCount != 1 || stats.RewardScore != 7 {
				t.Fatalf("pre-end pickup statistics: %+v, %v", stats, err)
			}
		})
	}
}
