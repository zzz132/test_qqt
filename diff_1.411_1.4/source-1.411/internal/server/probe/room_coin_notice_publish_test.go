package probe

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/game/moneyreward"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func waitRoomCoinPublications(s *Server) {
	s.roomCoinNotices.Range(func(_, v any) bool { v.(*roomCoinPublication).work.Wait(); return true })
}

func TestRoomCoinNoticeCompetitiveCommittedSyncAsync(t *testing.T) {
	for _, syncMode := range []bool{true, false} {
		t.Run(fmt.Sprint(syncMode), func(t *testing.T) {
			s, members, b, _, delivery, packet := retryCompetitiveFixtureWithRule(t, match.CompetitiveRuleConfig{TeamCoinsDirect: true, TeamCoinPool: 3}, 4)
			s.config.DisableCompetitiveSettlementWorkers = syncMode
			for i, m := range members {
				m.Profile.Nickname = fmt.Sprintf("真名%d", i+1)
				if i == 1 {
					m.Profile.Nickname = ""
				}
				m.Profile.GameInfo.Money = 100
				if err := s.playerStore.Save(t.Context(), m.UIN, m.Profile); err != nil {
					t.Fatal(err)
				}
			}
			var mu sync.Mutex
			refused := false
			calls := 0
			var got []struct {
				uin  uint32
				rows []roomCoinNoticeRow
			}
			signal := make(chan bool, 32)
			s.roomCoinQueueTestHook = func(r completedRoomRecipient, id uint32, rows []roomCoinNoticeRow) bool {
				if id != 77 || !r.current() {
					t.Error("wrong recipient generation")
				}
				mu.Lock()
				calls++
				if r.uin == members[0].UIN && !refused {
					refused = true
					mu.Unlock()
					return false
				}
				got = append(got, struct {
					uin  uint32
					rows []roomCoinNoticeRow
				}{r.uin, rows})
				mu.Unlock()
				signal <- true
				return true
			}
			for attempt := 0; attempt < 2; attempt++ {
				s.deliverCompletedRoomGameOver(delivery, packet, "coin-notice-test")
				s.competitiveCompletionWG.Wait()
			}
			for i := 0; i < 4; i++ {
				select {
				case <-signal:
				case <-time.After(3 * time.Second):
					t.Fatal("missing committed notice")
				}
			}
			mu.Lock()
			if len(got) != 4 {
				t.Fatalf("duplicate publications %d", len(got))
			}
			expected := []roomCoinNoticeRow{{Nickname: "真名1", Amount: 2}, {Nickname: "玩家2", Amount: 2}, {Nickname: "真名3", Amount: 1}, {Nickname: "真名4", Amount: 1}}
			for _, batch := range got {
				if !reflect.DeepEqual(batch.rows, expected) {
					t.Fatalf("not actual direct allocation: %+v", batch.rows)
				}
			}
			mu.Unlock()
			// Recovered publication uses the same batch and cannot announce twice.
			s.publishCompetitiveRoomCoins(members[0].RoomID, 77, b, nil, members)
			waitRoomCoinPublications(s)
			mu.Lock()
			if len(got) != 4 {
				t.Fatal("recovery duplicated notices")
			}
			if calls != 5 {
				t.Fatalf("queue retry did not remain bounded/once: %d", calls)
			}
			mu.Unlock()
		})
	}
}

func TestRoomCoinNoticeRecoveryLateNameRetryAndNewGame(t *testing.T) {
	s, members, b, _, delivery, packet := retryCompetitiveFixtureWithRule(t, match.CompetitiveRuleConfig{TeamCoinsDirect: true, TeamCoinPool: 3}, 4)
	roomID := members[0].RoomID
	for i, m := range members {
		m.Profile.Nickname = fmt.Sprintf("原名%d", i+1)
		m.Profile.GameInfo.Money = 100
		if err := s.playerStore.Save(t.Context(), m.UIN, m.Profile); err != nil {
			t.Fatal(err)
		}
	}
	// A queue refusal must not consume the publication identity.
	s.roomCoinQueueTestHook = func(completedRoomRecipient, uint32, []roomCoinNoticeRow) bool { return false }
	s.deliverCompletedRoomGameOver(delivery, packet, "coin-notice-recovery")
	s.competitiveCompletionWG.Wait()
	waitRoomCoinPublications(s)
	// Simulate committed recovery without any in-memory credit or name cache.
	s.roomCoinNotices.Store(roomID, &roomCoinPublication{gameID: 77, sent: make(map[uint32]bool)})
	members[3].publishLiveRoomID(0)
	members[3].Profile.Nickname = "错误会话昵称"
	var mu sync.Mutex
	var saved []completedRoomRecipient
	var rowsGot [][]roomCoinNoticeRow
	s.roomCoinQueueTestHook = func(r completedRoomRecipient, _ uint32, rows []roomCoinNoticeRow) bool {
		mu.Lock()
		defer mu.Unlock()
		saved = append(saved, r)
		rowsGot = append(rowsGot, rows)
		return true
	}
	s.publishCompetitiveRoomCoins(roomID, 77, b, nil, members)
	waitRoomCoinPublications(s)
	mu.Lock()
	if len(saved) != 3 {
		t.Fatalf("targets include departed player or lost originals: %d", len(saved))
	}
	for _, rows := range rowsGot {
		if len(rows) != 4 || rows[3].Nickname != "原名4" || rows[3].Amount != 1 {
			t.Fatalf("departed real name/credit lost: %+v", rows)
		}
	}
	old := saved[0]
	mu.Unlock()
	// READY changes room revision but not the match generation.
	if _, err := s.worldState().SetReady(members[1].UIN, true); err != nil {
		t.Fatal(err)
	}
	if !old.current() {
		t.Fatal("ready incorrectly invalidated old terminal notice")
	}
	s.startRoomCoinNotices(roomID, 78)
	if old.current() {
		t.Fatal("queued old notice crossed into new game")
	}
	s.publishCompetitiveRoomCoins(roomID, 77, b, nil, members)
	waitRoomCoinPublications(s)
	mu.Lock()
	if len(saved) != 3 {
		t.Fatal("old completion replaced new publication generation")
	}
	mu.Unlock()
	count := 0
	s.roomCoinNotices.Range(func(_, _ any) bool { count++; return true })
	if count != 1 {
		t.Fatal("per-game state leak", count)
	}
	if _, ok := s.roomCoinPendingRooms.Load(uint32(77)); ok {
		t.Fatal("completed/replaced pending index retained")
	}
}

func TestRoomCoinNoticeMissingProofAndZeroPool(t *testing.T) {
	s, members, b, _, _, _ := retryCompetitiveFixtureWithRule(t, match.CompetitiveRuleConfig{TeamCoinsDirect: true, TeamCoinPool: 3}, 4)
	calls := 0
	s.roomCoinQueueTestHook = func(completedRoomRecipient, uint32, []roomCoinNoticeRow) bool { calls++; return true }
	s.publishCompetitiveRoomCoins(members[0].RoomID, 77, b, nil, members)
	waitRoomCoinPublications(s)
	if calls != 0 {
		t.Fatal("missing receipt fabricated zero")
	}
	s2, members2, b2, _, _, _ := retryCompetitiveFixtureWithRule(t, match.CompetitiveRuleConfig{TeamCoinsDirect: true}, 4)
	s2.roomCoinQueueTestHook = s.roomCoinQueueTestHook
	s2.publishCompetitiveRoomCoins(members2[0].RoomID, 77, b2, map[uint32]roomCoinProof{}, members2)
	waitRoomCoinPublications(s2)
	if calls != 0 {
		t.Fatal("zero original pool spammed")
	}
}

func TestRoomCoinNoticeAdventureDeadAndTargetDeparture(t *testing.T) {
	s, members, b, _ := adventureItemUseParty(t, 4)
	b.PinMoneyPolicy(moneyreward.Adventure{N: 4, CoinValue: 100, DailyLimit: 50000, RoundLimit: 5000})
	for i, m := range members {
		m.Profile.Nickname = fmt.Sprintf("探险真名%d", i+1)
		m.Profile.GameInfo.Money = 10
		if i == 3 {
			m.Profile.GameInfo.Money = game.MaxGameMoney
		}
		if err := s.playerStore.Save(t.Context(), m.UIN, m.Profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if err := b.AdvanceStageWithRule(1650, 2, 1, 1, b.Participants()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RecordDeath(4); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err := b.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	// Drive the real deferred departure entry after target capture.
	if err := s.deferAdventureDepartureReward(members[1], b, "coin-notice-departure"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.leaveSessionRoom(members[1], roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	b.RemoveParticipant(2, match.AdventureDepartureDisconnected)
	resolution, err := b.FinalizePendingVictory()
	if err != nil {
		t.Fatal(err)
	}
	data, err := adventureFinalGameOverData(b, resolution, 0)
	if err != nil {
		t.Fatal(err)
	}
	var prepared []preparedAdventureRoomSettlement
	for _, index := range []int{0, 2, 3} {
		m := members[index]
		settlement, err := adventureSettlementForPlayer(data, m.Profile.PlayerID)
		if err != nil {
			t.Fatal(err)
		}
		item, err := s.prepareAdventureRoomSettlement(m, settlement)
		if err != nil {
			t.Fatal(err)
		}
		prepared = append(prepared, item)
	}
	var mu sync.Mutex
	calls := 0
	got := map[uint32][]roomCoinNoticeRow{}
	s.roomCoinQueueTestHook = func(r completedRoomRecipient, _ uint32, rows []roomCoinNoticeRow) bool {
		mu.Lock()
		defer mu.Unlock()
		calls++
		got[r.uin] = rows
		return true
	}
	for i := 0; i < 2; i++ {
		if err := s.persistAdventureRoomSettlements(prepared); err != nil {
			t.Fatal(err)
		}
		waitRoomCoinPublications(s)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 || calls != 3 {
		t.Fatalf("only three original retained transports should receive: %d", len(got))
	}
	expected := []roomCoinNoticeRow{{Nickname: "探险真名1", Amount: 800}, {Nickname: "探险真名2", Amount: 800}, {Nickname: "探险真名3", Amount: 800}, {Nickname: "探险真名4", Amount: 0}}
	for uin, rows := range got {
		if uin == members[1].UIN || !reflect.DeepEqual(rows, expected) {
			t.Fatalf("bad recipient or lost departed/dead row: %d %+v", uin, rows)
		}
	}
}
