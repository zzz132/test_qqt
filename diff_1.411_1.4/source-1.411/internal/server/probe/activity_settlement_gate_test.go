package probe

import (
	"context"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/game/petegg"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type activityGateBranch struct {
	name string
	run  func(t *testing.T, state roomstate.MatchSettlementState) (f *activityProbeFixture, entry *activitySceneItem, err error)
}

func activityGateFixtureForState(t *testing.T, state roomstate.MatchSettlementState) *activityProbeFixture {
	t.Helper()
	f := newActivityProbeFixture(t, "")
	cleanupTestTCPSenders(t, f.server)
	gate := f.server.settlementGate(77)
	gate.mu.Lock()
	gate.state = state
	if state == roomstate.MatchSettlementClaimed {
		gate.owner = "forged-independent-owner"
	} else {
		gate.owner = ""
	}
	gate.mu.Unlock()
	return f
}

func activityBefore(t *testing.T, f *activityProbeFixture) (activities.State, game.PlayerProfile) {
	t.Helper()
	profile, err := f.server.playerStore.Load(context.Background(), f.owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	return f.state(t, f.owner), profile
}

func assertActivityNoReward(t *testing.T, f *activityProbeFixture, beforeState activities.State, beforeProfile game.PlayerProfile, entry *activitySceneItem) {
	t.Helper()
	afterState, afterProfile := activityBefore(t, f)
	if entry.ClaimedBy != 0 {
		t.Fatalf("denied pickup claimed the scene item: %d", entry.ClaimedBy)
	}
	if !reflect.DeepEqual(beforeState, afterState) {
		t.Fatalf("denied pickup changed activity ledger: %+v -> %+v", beforeState, afterState)
	}
	if !reflect.DeepEqual(beforeProfile.Inventory, afterProfile.Inventory) ||
		beforeProfile.GameInfo.Money != afterProfile.GameInfo.Money ||
		beforeProfile.GameInfo.Point != afterProfile.GameInfo.Point ||
		beforeProfile.GameInfo.ExtPoint != afterProfile.GameInfo.ExtPoint {
		t.Fatalf("denied pickup changed profile: %+v -> %+v", beforeProfile, afterProfile)
	}
}

func runActivityPickupBranch(t *testing.T, next func(t *testing.T, f *activityProbeFixture) (*activitySceneItem, []string, error)) (*activityProbeFixture, *activitySceneItem, []string, error) {
	t.Helper()
	f := activityGateFixtureForState(t, roomstate.MatchSettlementPending)
	entry, args, err := next(t, f)
	return f, entry, args, err
}

func TestActivityPickupPendingStillPaysAllThreeBranches(t *testing.T) {
	t.Run("normal-item", func(t *testing.T) {
		f := activityGateFixtureForState(t, roomstate.MatchSettlementPending)
		item := f.drop(t, activities.SourceCompetitive)[0]
		entry := f.round.items[activitySceneKey{item.ItemID, item.Row, item.Col}]
		args := nativePickupArgs(f, item)
		if err := f.server.requestActivityPickup(f.owner, "pending-item", args, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); err != nil {
			t.Fatal(err)
		}
		if entry.ClaimedBy != f.owner.UIN || f.state(t, f.owner).Inventory[uint16(item.ItemID)] != 1 {
			t.Fatal("pending normal item was not paid once")
		}
	})
	t.Run("pet-egg", func(t *testing.T) {
		f := activityGateFixtureForState(t, roomstate.MatchSettlementPending)
		f.round.petEggPlans = map[uint16]uint16{30001: 28047}
		f.server.dropBossPetEggs(f.round, game.PlayerDeathEvent{PlayerID: 30001, PosX: 20, PosY: 20})
		f.landItems(t)
		var entry *activitySceneItem
		for _, candidate := range f.round.items {
			if candidate.Item.ItemID == petegg.SceneID {
				entry = candidate
				break
			}
		}
		if entry == nil {
			t.Fatal("no pet egg generated")
		}
		args := nativePickupArgs(f, entry.Item)
		if err := f.server.requestActivityPickup(f.owner, "pending-egg", args, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); err != nil {
			t.Fatal(err)
		}
		if entry.ClaimedBy != f.owner.UIN {
			t.Fatal("pending pet egg was not claimed once")
		}
	})
	t.Run("ground-coin", func(t *testing.T) {
		f, sc := adventureCoinFixture(t, 1)
		if _, err := sc.battle.RecordNPCDeath(0); err != nil {
			t.Fatal(err)
		}
		if _, err := sc.battle.BeginFinalStageVictory(); err != nil {
			t.Fatal(err)
		}
		f.server.dropAdventureCoins(sc)
		f.landItems(t)
		var entry *activitySceneItem
		for _, candidate := range f.round.items {
			if candidate.Item.ItemID == moneyreward.GroundCoinID {
				entry = candidate
				break
			}
		}
		if entry == nil {
			t.Fatal("no ground coin generated")
		}
		args := nativePickupArgs(f, entry.Item)
		if err := f.server.requestActivityPickup(f.owner, "pending-coin", args, time.Now()); err != nil {
			t.Fatal(err)
		}
		before, _ := f.server.playerStore.Load(context.Background(), f.owner.UIN)
		if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); err != nil {
			t.Fatal(err)
		}
		after, _ := f.server.playerStore.Load(context.Background(), f.owner.UIN)
		if entry.ClaimedBy != f.owner.UIN || after.GameInfo.Money != before.GameInfo.Money+100 {
			t.Fatalf("pending ground coin not paid once: %d -> %d", before.GameInfo.Money, after.GameInfo.Money)
		}
	})
}

func TestActivityPickupTerminalStatesNeverPayAllThreeBranches(t *testing.T) {
	for _, state := range []roomstate.MatchSettlementState{roomstate.MatchSettlementClaimed, roomstate.MatchSettlementAbandoned, roomstate.MatchSettlementUnresolved} {
		name := map[roomstate.MatchSettlementState]string{
			roomstate.MatchSettlementClaimed:    "claimed-unknown",
			roomstate.MatchSettlementAbandoned:  "abandoned",
			roomstate.MatchSettlementUnresolved: "unresolved",
		}[state]
		t.Run(name+"/normal-item", func(t *testing.T) {
			f := activityGateFixtureForState(t, state)
			item := f.drop(t, activities.SourceCompetitive)[0]
			entry := f.round.items[activitySceneKey{item.ItemID, item.Row, item.Col}]
			beforeState, beforeProfile := activityBefore(t, f)
			args := nativePickupArgs(f, item)
			if err := f.server.requestActivityPickup(f.owner, "denied-item", args, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); err == nil {
				t.Fatal("terminal settlement paid a normal activity item")
			}
			assertActivityNoReward(t, f, beforeState, beforeProfile, entry)
		})
		t.Run(name+"/pet-egg", func(t *testing.T) {
			f := activityGateFixtureForState(t, state)
			f.round.petEggPlans = map[uint16]uint16{30001: 28047}
			f.server.dropBossPetEggs(f.round, game.PlayerDeathEvent{PlayerID: 30001, PosX: 20, PosY: 20})
			f.landItems(t)
			var entry *activitySceneItem
			for _, candidate := range f.round.items {
				if candidate.Item.ItemID == petegg.SceneID {
					entry = candidate
					break
				}
			}
			if entry == nil {
				t.Fatal("no pet egg generated")
			}
			beforeState, beforeProfile := activityBefore(t, f)
			args := nativePickupArgs(f, entry.Item)
			if err := f.server.requestActivityPickup(f.owner, "denied-egg", args, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); err == nil {
				t.Fatal("terminal settlement paid a pet egg")
			}
			assertActivityNoReward(t, f, beforeState, beforeProfile, entry)
		})
		t.Run(name+"/ground-coin", func(t *testing.T) {
			f, sc := adventureCoinFixture(t, 1)
			if _, err := sc.battle.RecordNPCDeath(0); err != nil {
				t.Fatal(err)
			}
			if _, err := sc.battle.BeginFinalStageVictory(); err != nil {
				t.Fatal(err)
			}
			f.server.dropAdventureCoins(sc)
			f.landItems(t)
			var entry *activitySceneItem
			for _, candidate := range f.round.items {
				if candidate.Item.ItemID == moneyreward.GroundCoinID {
					entry = candidate
					break
				}
			}
			if entry == nil {
				t.Fatal("no ground coin generated")
			}
			gate := f.server.settlementGate(77)
			gate.mu.Lock()
			gate.state = state
			if state == roomstate.MatchSettlementClaimed {
				gate.owner = "forged-independent-owner"
			}
			gate.mu.Unlock()
			beforeState, beforeProfile := activityBefore(t, f)
			args := nativePickupArgs(f, entry.Item)
			if err := f.server.requestActivityPickup(f.owner, "denied-coin", args, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); err == nil {
				t.Fatal("terminal settlement paid a ground coin")
			}
			assertActivityNoReward(t, f, beforeState, beforeProfile, entry)
		})
	}
}
