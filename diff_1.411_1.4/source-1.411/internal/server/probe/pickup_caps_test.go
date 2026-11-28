package probe

import (
	"bytes"
	"errors"
	"fmt"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func TestStartPickupCapsSnapshotIndependentBucketsAndNextDay(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	s := f.server
	ctx := t.Context()
	at := time.Date(2026, 10, 22, 12, 0, 0, 0, workbookExperienceLocation)
	service, err := application.NewPlayerService(s.playerStore, nil)
	if err != nil {
		t.Fatal(err)
	}
	award := persistence.CompetitiveExperienceAward{At: at, Bucket: persistence.CompetitiveExperienceBucketOrdinary, Limit: 100}
	if _, err = service.ApplyCompetitiveSettlements(ctx, []application.CompetitiveSettlementRequest{{UIN: f.owner.UIN, Settlement: application.CompetitiveSettlement{Result: game.GameResultWin, Points: 1000, ExperienceAward: &award, PetRound: application.PetRoundSettlement{GameID: 12345}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.playerStore.ReserveDailyMoney(ctx, f.owner.UIN, at.Format("2006-01-02"), competitiveDailyMoneyCap, competitiveDailyMoneyCap); err != nil {
		t.Fatal(err)
	}
	create := func(id uint32, day time.Time, featured bool) *match.CompetitiveBattle {
		b, e := match.NewCompetitiveBattle(id, 1, 1, f.round.battle.Participants())
		if e != nil {
			t.Fatal(e)
		}
		b.PinExperiencePolicy(day, func(now time.Time, _ uint32, _ []match.CompetitiveParticipant) match.CompetitiveExperiencePolicySnapshot {
			return match.CompetitiveExperiencePolicySnapshot{At: now, BeijingDay: now.Format("2006-01-02"), DailyLimit: 100, Featured: featured}
		})
		if e = s.freezePickupCaps(b); e != nil {
			t.Fatal(e)
		}
		return b
	}
	ordinary := create(88, at, false)
	if ordinary.PickupCaps(1) != 3 || ordinary.PickupCaps(2) != 0 || ordinary.PickupCaps(3) != 0 {
		t.Fatalf("wrong frozen flags %d/%d/%d", ordinary.PickupCaps(1), ordinary.PickupCaps(2), ordinary.PickupCaps(3))
	}
	featured := create(89, at, true)
	if featured.PickupCaps(1) != match.PickupCapMoney {
		t.Fatal("ordinary XP leaked into featured bucket")
	}
	// A different settlement can fill the peer's ledger after start. This round
	// keeps its initial mask; the next round must observe the new daily ledger.
	if _, err = s.playerStore.ReserveDailyMoney(ctx, f.peer.UIN, at.Format("2006-01-02"), competitiveDailyMoneyCap, competitiveDailyMoneyCap); err != nil {
		t.Fatal(err)
	}
	if err = s.freezePickupCaps(ordinary); err != nil {
		t.Fatal(err)
	}
	if ordinary.PickupCaps(2) != 0 {
		t.Fatal("mid-round cap changed")
	}
	if create(90, at, false).PickupCaps(2)&match.PickupCapMoney == 0 {
		t.Fatal("next round missed full quota")
	}
	tomorrow := create(91, at.AddDate(0, 0, 1), false)
	if tomorrow.PickupCaps(1) != 0 || tomorrow.PickupCaps(2) != 0 {
		t.Fatal("yesterday's mask leaked")
	}
}

func TestStartPickupCapsBlockReliableFastAndUDPAccounting(t *testing.T) {
	s, owner, _, battle := newBossCoinUDPFixture(t)
	battle.PinPickupCaps(map[uint16]match.PickupCaps{2: match.PickupCapMoney})
	batch, encrypted := coinUDPBatch(t, 77, 1, 2, game.NotifyPlayerGetItem, 101)
	s.observeBossCoinUDPPickups(owner, 7, encrypted)
	if got, err := normalizeCompetitiveNativeRelayFastPackages([]game.GameplayDataPackage{batch.Entries[0].Package}, battle, nil); err != nil || len(got) != 0 {
		t.Fatalf("fast relay not blocked: %v %v", got, err)
	}
	result := sendReliableBossRuleEvent(t, s, owner, 1, game.NotifyPlayerGetItem, batch.Entries[0].Package.Messages[0].Data)
	if result.result != "qqt_pickup_start_cap_blocked" || len(result.response) == 0 {
		t.Fatalf("reliable path: %+v", result)
	}
	if battle.SceneRewards()[2].Money != 0 {
		t.Fatal("capped accounting increased")
	}
	_, allowed := coinUDPBatch(t, 77, 1, 1, game.NotifyPlayerGetItem, 102)
	s.observeBossCoinUDPPickups(owner, 7, allowed)
	if battle.SceneRewards()[1].Money != 100 {
		t.Fatal("uncapped peer lost object")
	}
}

func TestPickupCapActivityRejectionKeepsQuotaAndNotifiesWholeRoom(t *testing.T) {
	for _, tc := range []struct{ boss, source, name string }{{"", activities.SourceCompetitive, "万圣节糖果"}, {"ghost_griffin", activities.SourceBossHigh, "万圣南瓜礼盒"}} {
		t.Run(tc.source, func(t *testing.T) {
			f := newActivityProbeFixture(t, tc.boss)
			s := f.server
			cleanupTestTCPSenders(t, s)
			cfg, err := s.playerStore.GetActivityConfig(t.Context(), activities.HalloweenID)
			if err != nil {
				t.Fatal(err)
			}
			for i := range cfg.DropSources {
				if cfg.DropSources[i].Source == tc.source {
					cfg.DropSources[i].DailyLimit = 1
				}
			}
			if _, err = s.playerStore.SaveActivityConfig(t.Context(), cfg, "test"); err != nil {
				t.Fatal(err)
			}
			items := f.drop(t, tc.source)
			if len(items) != 2 {
				t.Fatal(items)
			}
			if err = f.pickup(t, f.owner, items[0], "first"); err != nil {
				t.Fatal(err)
			}
			before := f.state(t, f.owner)
			wires := []*roundDispatchWrittenConn{recordMatchStartDelivery(t, s, f.owner), recordMatchStartDelivery(t, s, f.peer)}
			for _, p := range []*connectionSession{f.owner, f.peer} {
				p.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, p.Profile.SectionID, p.UIN, nil))
			}
			for i := 0; i < 3; i++ {
				if err = f.pickup(t, f.owner, items[1], fmt.Sprintf("full-%d", i)); !errors.Is(err, activities.ErrDailyLimit) {
					t.Fatal(err)
				}
			}
			after := f.state(t, f.owner)
			if !reflect.DeepEqual(before.DailyCounts, after.DailyCounts) || !reflect.DeepEqual(before.Inventory, after.Inventory) {
				t.Fatal("rejected pickups changed quota or inventory")
			}
			for i, p := range []*connectionSession{f.owner, f.peer} {
				wire, err := game.BuildLocalRoomChatNotification(p.packetTemplate(), game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: p.Profile.PlayerID, Content: fmt.Sprintf("玩家%s：%s已达到今日获取上限，无法拾取。", f.owner.Profile.Nickname, tc.name)})
				if err != nil {
					t.Fatal(err)
				}
				want, _ := game.InspectLocalPacket(wire)
				count := 0
				for _, got := range matchStartDeliveredPackets(t, s, p, wires[i]) {
					if got.Command == want.Command && bytes.Equal(got.Payload, want.Payload) {
						count++
					}
				}
				if count != 1 {
					t.Fatalf("activity warning player %d count %d", p.UIN, count)
				}
			}
			if err = f.pickup(t, f.peer, items[1], "peer"); err != nil {
				t.Fatalf("peer cannot collect rejected item: %v", err)
			}
		})
	}
}

func TestPickupCapNoticeAllRoomMembersAndDeduplication(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	s := f.server
	cleanupTestTCPSenders(t, s)
	ownerWire := recordMatchStartDelivery(t, s, f.owner)
	peerWire := recordMatchStartDelivery(t, s, f.peer)
	f.round.battle.PinPickupCaps(map[uint16]match.PickupCaps{1: match.PickupCapMoney})
	for _, p := range []*connectionSession{f.owner, f.peer} {
		p.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, p.Profile.SectionID, p.UIN, nil))
	}
	args := []string{"pickup-cap", strconv.Itoa(int(f.round.matchID)), "1", "81"}
	for i := 0; i < 3; i++ {
		if got := s.handlePickupCapCommand(f.owner, nil, args); got.result != "qqt_pickup_cap_blocked" {
			t.Fatal(got.result)
		}
	}
	for _, p := range []struct {
		s *connectionSession
		w *roundDispatchWrittenConn
	}{{f.owner, ownerWire}, {f.peer, peerWire}} {
		expected, err := game.BuildLocalRoomChatNotification(p.s.packetTemplate(), game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: p.s.Profile.PlayerID, Content: fmt.Sprintf("玩家%s：糖币已达到今日获取上限，无法拾取。", f.owner.Profile.Nickname)})
		if err != nil {
			t.Fatal(err)
		}
		want, _ := game.InspectLocalPacket(expected)
		count := 0
		for _, packet := range matchStartDeliveredPackets(t, s, p.s, p.w) {
			if packet.Command == want.Command && bytes.Equal(packet.Payload, want.Payload) {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("player %d received %d notices", p.s.UIN, count)
		}
	}
	if got := s.handlePickupCapCommand(f.peer, nil, args); got.result != "qqt_pickup_cap_ignored" {
		t.Fatal("forged peer warning accepted")
	}
	if rewards := f.round.battle.SceneRewards(); len(rewards) != 0 {
		t.Fatalf("notice changed rewards %+v", rewards)
	}
}

func TestExperienceCapNoticeIncludesPickerAndPeers(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	s := f.server
	cleanupTestTCPSenders(t, s)
	ownerWire := recordMatchStartDelivery(t, s, f.owner)
	peerWire := recordMatchStartDelivery(t, s, f.peer)
	f.round.battle.PinPickupCaps(map[uint16]match.PickupCaps{1: match.PickupCapExperience})
	for _, p := range []*connectionSession{f.owner, f.peer} {
		p.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, p.Profile.SectionID, p.UIN, nil))
	}
	args := []string{"pickup-cap", strconv.Itoa(int(f.round.matchID)), "1", "86"}
	for i := 0; i < 3; i++ {
		if got := s.handlePickupCapCommand(f.owner, nil, args); got.result != "qqt_pickup_cap_blocked" {
			t.Fatal(got.result)
		}
	}
	for _, p := range []struct {
		s *connectionSession
		w *roundDispatchWrittenConn
	}{{f.owner, ownerWire}, {f.peer, peerWire}} {
		expected, err := game.BuildLocalRoomChatNotification(p.s.packetTemplate(), game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: p.s.Profile.PlayerID, Content: fmt.Sprintf("玩家%s：积分已达到今日获取上限，无法拾取。", f.owner.Profile.Nickname)})
		if err != nil {
			t.Fatal(err)
		}
		want, _ := game.InspectLocalPacket(expected)
		count := 0
		for _, packet := range matchStartDeliveredPackets(t, s, p.s, p.w) {
			if packet.Command == want.Command && bytes.Equal(packet.Payload, want.Payload) {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("player %d received %d notices", p.s.UIN, count)
		}
	}
	if got := s.handlePickupCapCommand(f.peer, nil, args); got.result != "qqt_pickup_cap_ignored" {
		t.Fatal("forged peer warning accepted")
	}
	if rewards := f.round.battle.SceneRewards(); len(rewards) != 0 {
		t.Fatalf("notice changed rewards %+v", rewards)
	}
}
