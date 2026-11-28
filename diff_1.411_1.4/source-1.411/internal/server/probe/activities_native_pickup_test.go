package probe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func nativePickupArgs(f *activityProbeFixture, item game.GameItem) []string {
	e := f.round.items[activitySceneKey{item.ItemID, item.Row, item.Col}]
	return []string{fmt.Sprint(f.round.wireID()), fmt.Sprint(item.ItemID), fmt.Sprint(int(item.Col)*40 + 20), fmt.Sprint(int(item.Row)*40 + 20), "101", fmt.Sprint(e.DispatchTime)}
}

func TestActivityNativePickupRecoversAfterLandingRetry(t *testing.T) {
	for _, landed := range []bool{false, true} {
		t.Run(fmt.Sprint("landing_recorded=", landed), func(t *testing.T) {
			f := newActivityProbeFixture(t, "")
			cleanupTestTCPSenders(t, f.server)
			item := f.drop(t, activities.SourceCompetitive)[0]
			entry := f.round.items[activitySceneKey{item.ItemID, item.Row, item.Col}]
			args := nativePickupArgs(f, item)
			at := time.Now()
			wait := int64(0)
			if landed {
				entry.NotBefore = at.Add(1200 * time.Millisecond)
				wait = 1200
			} else {
				delete(entry.Landed, f.owner.UIN)
			}
			var logs bytes.Buffer
			f.server.logMu.Lock()
			f.server.logWriter = &logs
			f.server.logMu.Unlock()
			if err := f.server.requestActivityPickup(f.owner, "landing-retry", args, at); !errors.Is(err, errActivityPickupNotLanded) {
				t.Fatalf("premature pickup: %v", err)
			}
			for _, field := range []string{fmt.Sprintf("item=%d x=%s y=%s instance=%s", item.ItemID, args[2], args[3], args[5]), fmt.Sprintf("landing_recorded=%t wait_ms=%d", landed, wait)} {
				if !strings.Contains(logs.String(), field) {
					t.Fatalf("missing pickup diagnostic %q: %s", field, logs.String())
				}
			}
			if entry.ClaimedBy != 0 || len(entry.Candidates) != 0 {
				t.Fatal("rejected attempt consumed the item or queued arbitration")
			}
			if err := f.server.recordActivityLanding(f.owner, activityLandingArgs(f.round, entry), at); err != nil {
				t.Fatal(err)
			}
			at = at.Add(2 * time.Second)
			if err := f.server.requestActivityPickup(f.owner, "landing-retry", args, at); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), at); err != nil {
					t.Fatal(err)
				}
			}
			if f.state(t, f.owner).Inventory[uint16(item.ItemID)] != 1 {
				t.Fatal("landing recovery did not award exactly once")
			}
		})
	}
}

func TestActivityNativePickupSoloNoMovementOrPeers(t *testing.T) {
	for _, tc := range []struct{ boss, source string }{{"", activities.SourceCompetitive}, {"sailor", activities.SourceBoss5}, {"ghost_griffin", activities.SourceBossHigh}} {
		t.Run(tc.source, func(t *testing.T) {
			f := newActivityProbeFixture(t, tc.boss)
			cleanupTestTCPSenders(t, f.server)
			cfg, _ := f.server.playerStore.GetActivityConfig(context.Background(), activities.HalloweenID)
			for i := range cfg.DropSources {
				cfg.DropSources[i].MinRealPlayers = 1
			}
			if _, err := f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "test"); err != nil {
				t.Fatal(err)
			}
			if _, err := f.server.worldState().LeaveRoom(f.peer.UIN, roomstate.LeaveEliminatedBetweenStages); err != nil {
				t.Fatal(err)
			}
			f.peer.setRoomID(0)
			delete(f.round.humans, 2)
			item := f.drop(t, tc.source)[0]
			f.round.positions = nil
			args := nativePickupArgs(f, item)
			if err := f.server.requestActivityPickup(f.owner, "native-solo", args, time.Now()); err != nil {
				t.Fatal(err)
			}
			entry := f.round.items[activitySceneKey{item.ItemID, item.Row, item.Col}]
			if entry.ClaimedBy != 0 || f.state(t, f.owner).Inventory[uint16(item.ItemID)] != 0 {
				t.Fatal("candidate consumed before confirmation")
			}
			for i := 0; i < 2; i++ {
				uin, changed, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now())
				if err != nil || uin != f.owner.UIN || len(changed) != 1 {
					t.Fatalf("confirm: %d %v %v", uin, changed, err)
				}
			}
			if err := f.server.requestActivityPickup(f.owner, "native-solo-replay", args, time.Now()); err != nil {
				t.Fatal(err)
			}
			if f.state(t, f.owner).Inventory[uint16(item.ItemID)] != 1 {
				t.Fatal("replay duplicated reward")
			}
		})
	}
}

func TestActivityNativePickupRejectsUnsolicitedAndStaleConfirmation(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	cleanupTestTCPSenders(t, f.server)
	item := f.drop(t, activities.SourceCompetitive)[0]
	args := nativePickupArgs(f, item)
	confirm := append(append([]string{}, args...), "2")
	if _, _, err := f.server.confirmActivityPickup(f.owner, confirm, time.Now()); err == nil {
		t.Fatal("arbitrator minted without candidate")
	}
	if err := f.server.requestActivityPickup(f.peer, "peer", args, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.peer, confirm, time.Now()); err == nil {
		t.Fatal("non-arbitrator confirmed")
	}
	for _, index := range []int{0, 1, 2, 3, 4, 5, 6} {
		bad := append([]string{}, confirm...)
		bad[index] = "9999"
		if _, _, err := f.server.confirmActivityPickup(f.owner, bad, time.Now()); err == nil {
			t.Fatalf("changed field %d accepted", index)
		}
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, confirm, time.Now()); err != nil {
		t.Fatal(err)
	}
	if f.state(t, f.peer).Inventory[activities.CandyID] != 1 || f.state(t, f.owner).Inventory[activities.CandyID] != 0 {
		t.Fatal("reward went to arbitrator instead of collector")
	}
}

func TestActivityNativePickupHostTransferAndStaleTrapMirror(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	cleanupTestTCPSenders(t, f.server)
	item := f.drop(t, activities.SourceBoss5)[0]
	args := nativePickupArgs(f, item)
	if err := f.server.requestActivityPickup(f.peer, "peer", args, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.round.battle.RecordDeparture(1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.worldState().LeaveRoom(f.owner.UIN, roomstate.LeaveEliminatedBetweenStages); err != nil {
		t.Fatal(err)
	}
	f.owner.setRoomID(0)
	if !f.round.isArbitrator(2) {
		t.Fatal("host did not transfer")
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "2"), time.Now()); err == nil {
		t.Fatal("old arbitrator accepted")
	}
	if err := f.round.battle.RecordTrapped(2); err != nil {
		t.Fatal(err)
	}
	// Native self-rescue has already restored action. A stale server trap
	// mirror must not veto the next native-confirmed collision.
	f.round.positions = nil
	if err := f.server.requestActivityPickup(f.peer, "peer", args, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.peer, append(args, "2"), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestActivityNativePickupExplosionAndDeathBetweenHops(t *testing.T) {
	for _, reason := range []string{"explosion", "death"} {
		t.Run(reason, func(t *testing.T) {
			f := newActivityProbeFixture(t, "sailor")
			cleanupTestTCPSenders(t, f.server)
			item := f.drop(t, activities.SourceBoss5)[0]
			args := nativePickupArgs(f, item)
			if err := f.server.requestActivityPickup(f.owner, "pending", args, time.Now()); err != nil {
				t.Fatal(err)
			}
			if reason == "explosion" {
				body, err := (game.ItemsExplodedEvent{PlayerID: 1, Items: []game.GameItem{item}}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				f.server.observeActivityEvent(f.round, 1, game.GameEvent{Schema: game.NotifyItemExploded, Body: body})
			} else {
				if _, err := f.round.battle.RecordDeath(1); err != nil {
					t.Fatal(err)
				}
			}
			_, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now())
			if reason == "explosion" {
				if err != nil || f.state(t, f.owner).Inventory[activities.CandyID] != 1 {
					t.Fatalf("explosion invalidated pending pickup: %v", err)
				}
			} else {
				if !errors.Is(err, activities.ErrInvalid) {
					t.Fatalf("got %v want %v", err, activities.ErrInvalid)
				}
				if f.state(t, f.owner).Inventory[activities.CandyID] != 0 {
					t.Fatal("dead collector awarded")
				}
			}
		})
	}
}

func TestActivityNativePickupSoloAdventureFinalStage(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	cleanupTestTCPSenders(t, f.server)
	// Synthetic final-stage map 1 uses the same authoritative lifecycle without
	// requiring installation assets or injecting any movement messages.
	b, err := match.NewAdventureBattleWithStage(77, 1, 1, 1, 1, []match.AdventureParticipant{{UIN: f.owner.UIN, PlayerID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	if _, err = b.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	items := f.drop(t, activities.SourceBoss5)
	f.round.adventure = b
	f.round.positions = nil
	f.peer.setRoomID(0)
	delete(f.round.humans, 2)
	if err = f.pickup(t, f.owner, items[0], "adventure"); err != nil {
		t.Fatal(err)
	}
	if _, err = b.FinalizePendingVictory(); err != nil {
		t.Fatal(err)
	}
	if err = f.pickup(t, f.owner, items[1], "ended"); err == nil {
		t.Fatal("adventure extended beyond native end")
	}
	if f.state(t, f.owner).Inventory[activities.CandyID] != 1 {
		t.Fatal("normal end lost prior award")
	}
}

func TestActivityNativePickupReliableCommandRoundTrip(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	cleanupTestTCPSenders(t, f.server)
	item := f.drop(t, activities.SourceCompetitive)[0]
	args := nativePickupArgs(f, item)
	wires := []*roundDispatchWrittenConn{recordMatchStartDelivery(t, f.server, f.owner), recordMatchStartDelivery(t, f.server, f.peer)}
	request := append([]string{"activities", strings.Repeat("b", 32), "pickup"}, args...)
	result := f.server.handleActivitiesCommand(f.peer, nil, request)
	if result.postResponse != nil {
		result.postResponse()
	}
	events := func(p *connectionSession, wire *roundDispatchWrittenConn) []game.NotifyGameEvent {
		var out []game.NotifyGameEvent
		for _, packet := range matchStartDeliveredPackets(t, f.server, p, wire) {
			if event, err := game.ParseNotifyGameEventPayload(packet.Payload); err == nil {
				out = append(out, event)
			}
		}
		return out
	}
	ownerEvents := events(f.owner, wires[0])
	peerEvents := events(f.peer, wires[1])
	if len(ownerEvents) != 1 || ownerEvents[0].Schema != game.RequestGetItem || len(peerEvents) != 0 {
		t.Fatalf("candidate routing owner=%+v peer=%+v", ownerEvents, peerEvents)
	}
	receipt, err := game.ParsePlayerItemEvent(game.GameEvent{Schema: game.RequestGetItem, Body: ownerEvents[0].Body})
	if err != nil || receipt.PlayerID != 2 || receipt.ItemID != item.ItemID {
		t.Fatal(receipt, err)
	}
	if f.state(t, f.peer).Inventory[activities.CandyID] != 0 {
		t.Fatal("request awarded before native arbitration")
	}
	confirmation := append([]string{"activities", strings.Repeat("c", 32), "pickup-confirm"}, append(args, "2")...)
	// The collector may be busy processing another request. Arbitrator
	// confirmation must not acquire that second dispatcher lock or mutate it.
	f.peer.mu.Lock()
	done := make(chan protocolMessageResult, 1)
	go func() { done <- f.server.handleActivitiesCommand(f.owner, nil, confirmation) }()
	select {
	case result = <-done:
	case <-time.After(2 * time.Second):
		f.peer.mu.Unlock()
		t.Fatal("confirmation blocked on collector dispatcher")
	}
	if f.peer.pendingProfile.Load() == nil {
		f.peer.mu.Unlock()
		t.Fatal("missing collector profile mailbox")
	}
	f.peer.mu.Unlock()
	if result.postResponse != nil {
		result.postResponse()
	}
	ownerEvents = events(f.owner, wires[0])
	peerEvents = events(f.peer, wires[1])
	if len(ownerEvents) != 2 || ownerEvents[1].Schema != game.NotifyPlayerGetItem || len(peerEvents) != 1 || peerEvents[0].Schema != game.NotifyPlayerGetItem {
		t.Fatalf("final receipt routing owner=%+v peer=%+v", ownerEvents, peerEvents)
	}
	if f.state(t, f.peer).Inventory[activities.CandyID] != 1 {
		t.Fatal("confirmed reward missing")
	}
}

func TestActivityNativePickupCappedCollectorLeavesItemAndNotifiesRoom(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	cleanupTestTCPSenders(t, f.server)
	cfg, _ := f.server.playerStore.GetActivityConfig(context.Background(), activities.HalloweenID)
	cfg.DropSources[0].DailyLimit = 1
	if _, err := f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "test"); err != nil {
		t.Fatal(err)
	}
	items := f.drop(t, activities.SourceCompetitive)
	if err := f.pickup(t, f.peer, items[0], "first"); err != nil {
		t.Fatal(err)
	}
	wires := []*roundDispatchWrittenConn{recordMatchStartDelivery(t, f.server, f.owner), recordMatchStartDelivery(t, f.server, f.peer)}
	args := nativePickupArgs(f, items[1])
	if err := f.server.requestActivityPickup(f.peer, "full", args, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "2"), time.Now()); !errors.Is(err, activities.ErrDailyLimit) {
		t.Fatal(err)
	}
	entry := f.round.items[activitySceneKey{items[1].ItemID, items[1].Row, items[1].Col}]
	if entry.ClaimedBy != 0 {
		t.Fatal("capped collector consumed the ground item")
	}
	for i, p := range []*connectionSession{f.owner, f.peer} {
		wantWire, err := game.BuildLocalRoomChatNotification(p.packetTemplate(), game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: p.Profile.PlayerID, Content: fmt.Sprintf("玩家%s：万圣节糖果已达到今日获取上限，无法拾取。", f.peer.Profile.Nickname)})
		if err != nil {
			t.Fatal(err)
		}
		want, _ := game.InspectLocalPacket(wantWire)
		found := false
		for _, got := range matchStartDeliveredPackets(t, f.server, p, wires[i]) {
			if got.Command == want.Command && bytes.Equal(got.Payload, want.Payload) {
				found = true
			}
		}
		if !found {
			t.Fatalf("player %d missed full-room cap message", p.UIN)
		}
	}
	if err := f.pickup(t, f.owner, items[1], "available"); err != nil {
		t.Fatal(err)
	}
	if f.state(t, f.peer).Inventory[activities.CandyID] != 1 || f.state(t, f.owner).Inventory[activities.CandyID] != 1 {
		t.Fatal("failed claim consumed quota or reward")
	}
}

func TestActivityNativePickupTwoPendingCollectorsOneWinner(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	cleanupTestTCPSenders(t, f.server)
	item := f.drop(t, activities.SourceCompetitive)[0]
	args := nativePickupArgs(f, item)
	for _, p := range []*connectionSession{f.owner, f.peer} {
		if err := f.server.requestActivityPickup(p, fmt.Sprint(p.UIN), args, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "2"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); !errors.Is(err, activities.ErrPickupClaimed) {
		t.Fatal(err)
	}
	if f.state(t, f.peer).Inventory[activities.CandyID] != 1 || f.state(t, f.owner).Inventory[activities.CandyID] != 0 {
		t.Fatal("two pending candidates both awarded")
	}
}
