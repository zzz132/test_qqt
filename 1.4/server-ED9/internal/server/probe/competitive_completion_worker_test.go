package probe

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestCompetitiveCompletionDoesNotHoldRoomActorDuringAccountWait(t *testing.T) {
	s, sessions, battle, _, delivery, packet := retryCompetitiveFixture(t)
	wires := retryTimerRecordWires(s, sessions)
	delivery.connection = sessions[0].connection
	players, err := s.players()
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	accountDone := make(chan error, 1)
	go func() {
		accountDone <- players.ReadProfileSnapshot(context.Background(), sessions[0].UIN, func(game.PlayerProfile) error { close(entered); <-release; return nil })
	}()
	<-entered
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	delivered := make(chan bool, 1)
	go func() {
		handled, ok := s.deliverCompletedRoomGameOver(delivery, packet, "qqt_competitive_game_over_worker_test")
		delivered <- handled && ok
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := s.competitiveCompletions.Load(battle.GameID()); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no captured worker")
		}
		time.Sleep(time.Millisecond)
	}
	for _, roomID := range []uint16{sessions[0].RoomID, sessions[0].RoomID + roomActorShardCount} {
		marker := make(chan error, 1)
		go func() { marker <- runRoomActor(s, roomID, "settlement-unrelated-command", func() error { return nil }) }()
		select {
		case err := <-marker:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(300 * time.Millisecond):
			t.Fatal("reward persistence blocked a room executor")
		}
	}
	for _, w := range wires {
		stream, _ := w.snapshot()
		if len(retryGameOvers(t, stream)) != 0 {
			t.Fatal("uncommitted result escaped")
		}
	}
	select {
	case <-delivered:
		t.Fatal("terminal completed before commit")
	default:
	}
	close(release)
	released = true
	if err = <-accountDone; err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-delivered:
		if !ok {
			t.Fatal("completion failed")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("completion did not resume")
	}
	s.competitiveCompletionWG.Wait()
	for i, session := range sessions {
		if !s.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "receipt-test-barrier") {
			t.Fatal("writer stopped")
		}
		stored, err := s.playerStore.Load(t.Context(), session.UIN)
		if err != nil {
			t.Fatal(err)
		}
		points, ok := battle.CommittedExperience(session.Profile.PlayerID)
		if !ok || stored.GameInfo.Point != 1000000+points {
			t.Fatal("stored delta differs from receipt", stored.GameInfo.Point, points)
		}
		stream, _ := wires[i].snapshot()
		tables := retryGameOvers(t, stream)
		if len(tables) != 1 {
			t.Fatal("expected one terminal", len(tables))
		}
		found := false
		for _, row := range tables[0].Results {
			if row.PlayerID == session.Profile.PlayerID {
				found = true
				if row.Point != points || row.TotalFieldScore() != points {
					t.Fatal("dropdown differs from commit", row, points)
				}
			}
		}
		if !found {
			t.Fatal("player absent from terminal table")
		}
		var notice string
		for _, raw := range frameLocalPackets(stream) {
			p, _ := game.InspectLocalPacket(raw)
			if p.Command == game.RoomChatNotifyCommand && len(p.Payload) >= 6 {
				content, _ := simplifiedchinese.GBK.NewDecoder().Bytes(p.Payload[6:])
				if strings.HasPrefix(string(content), "本局获得积分") {
					notice = string(content)
				}
			}
		}
		if notice != competitivePointsMessage(points, stored.GameInfo.Point, false) {
			t.Fatal("notice differs from commit", notice)
		}
	}
	events, err := s.playerStore.PendingMatchTasks(t.Context())
	if err != nil || len(events) != 2 {
		t.Fatal("post-commit outbox missing", len(events), err)
	}
	if err = s.drainMatchTaskOutbox(t.Context()); err != nil {
		t.Fatal(err)
	}
	if remaining, err := s.playerStore.PendingMatchTasks(t.Context()); err != nil || len(remaining) != 0 {
		t.Fatal("postwork not retired", remaining, err)
	}
	t.Log(fmt.Sprintf("validated committed table and notices for %d players", len(sessions)))
}

type failCommittedReload struct {
	*persistence.PlayerStore
	failed atomic.Bool
}

func (repo *failCommittedReload) Load(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	p, err := repo.PlayerStore.Load(ctx, uin)
	if err == nil && p.GameInfo.Point > 1000000 && repo.failed.CompareAndSwap(false, true) {
		return game.PlayerProfile{}, errors.New("injected failure after successful COMMIT")
	}
	return p, err
}

func TestCompetitiveCompletionRecoversExactReceiptAfterCommittedReloadFailure(t *testing.T) {
	s, sessions, battle, _, delivery, packet := retryCompetitiveFixture(t)
	before := make([]uint32, len(sessions))
	for i, p := range sessions {
		before[i] = p.Profile.GameInfo.Money
		award := s.competitiveMoneyAward(p, battle.PetCodexSettlementTime(time.Now()), 0)
		if _, err := s.playerStore.ReserveDailyMoney(t.Context(), p.UIN, award.Day, 1000, award.DailyLimit); err != nil {
			t.Fatal(err)
		}
	}
	wires := retryTimerRecordWires(s, sessions)
	delivery.connection = sessions[0].connection
	repo := &failCommittedReload{PlayerStore: s.playerStore}
	players, err := application.NewPlayerService(repo, s.equipmentCatalog)
	if err != nil {
		t.Fatal(err)
	}
	s.playerService = players
	if handled, ok := s.deliverCompletedRoomGameOver(delivery, packet, "qqt_competitive_game_over_recovered_receipt"); !handled || ok {
		t.Fatal("failed reload was published", handled, ok)
	}
	waitRetryState(t, s, sessions[0].RoomID, roomstate.PhasePreparing)
	s.competitiveCompletionWG.Wait()
	for i, p := range sessions {
		if !s.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "recovered-receipt-barrier") {
			t.Fatal("sender failed")
		}
		stored, err := s.playerStore.Load(t.Context(), p.UIN)
		if err != nil {
			t.Fatal(err)
		}
		points, exists := battle.CommittedExperience(p.Profile.PlayerID)
		want := []uint32{100, 60}[i]
		if !exists || points != want || stored.GameInfo.Point != 1000000+want {
			t.Fatal("recovery changed original award", points, stored.GameInfo.Point)
		}
		stream, _ := wires[i].snapshot()
		money := stored.GameInfo.Money - before[i]
		wantMoney := fmt.Sprintf("本次竞技获得糖币 +%d（今日 %d/50000）", money, 1000+money)
		if notices := competitiveMoneyNotices(t, stream, p.Profile.PlayerID); len(notices) != 1 || notices[0] != wantMoney {
			t.Fatalf("recovery money notice = %q, want %q", notices, wantMoney)
		}
		tables := retryGameOvers(t, stream)
		if len(tables) != 1 {
			t.Fatal("recovery must emit one terminal", len(tables))
		}
		for _, r := range tables[0].Results {
			if r.PlayerID == p.Profile.PlayerID && r.Point != want {
				t.Fatal("recovered dropdown lost the original delta", r)
			}
		}
	}
}

func TestCompetitiveCompletionMoneyCapsMatchPrivateNotice(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		balance, remaining, want uint32
		capped                   bool
	}{
		{"daily-one-left", 1000000, 1, 1, true},
		{"wallet-two-left", game.MaxGameMoney - 2, 50000, 2, false},
		{"daily-exhausted", 1000000, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, sessions, battle, db, delivery, packet := retryCompetitiveFixture(t)
			for _, p := range sessions {
				p.Profile.GameInfo.Money = tc.balance
				if err := s.playerStore.Save(t.Context(), p.UIN, p.Profile); err != nil {
					t.Fatal(err)
				}
			}
			at := battle.PetCodexSettlementTime(time.Now())
			for _, p := range sessions {
				a := s.competitiveMoneyAward(p, at, 0)
				if _, err := db.Exec(`INSERT INTO player_daily_money(uin,day,money) VALUES(?,?,?) ON CONFLICT(uin,day) DO UPDATE SET money=excluded.money`, p.UIN, a.Day, a.DailyLimit-tc.remaining); err != nil {
					t.Fatal(err)
				}
			}
			wires := retryTimerRecordWires(s, sessions)
			delivery.connection = sessions[0].connection
			if handled, ok := s.deliverCompletedRoomGameOver(delivery, packet, "qqt_competitive_game_over_money_caps"); !handled || !ok {
				t.Fatal("completion failed")
			}
			s.competitiveCompletionWG.Wait()
			for i, p := range sessions {
				if !s.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "money-cap-barrier") {
					t.Fatal("sender failed")
				}
				stored, err := s.playerStore.Load(t.Context(), p.UIN)
				if err != nil || stored.GameInfo.Money != tc.balance+tc.want {
					t.Fatal("wrong committed money", stored.GameInfo.Money, tc.want, err)
				}
				stream, _ := wires[i].snapshot()
				award := s.competitiveMoneyAward(p, at, 0)
				daily, err := s.playerStore.DailyMoneyEarned(t.Context(), p.UIN, award.Day)
				if err != nil || daily != 50000-tc.remaining+tc.want {
					t.Fatal("wrong daily total", daily, err)
				}
				want := fmt.Sprintf("本次竞技获得糖币 +%d（今日 %d/50000）", tc.want, daily)
				if tc.capped {
					want += "，超出今日剩余额度的部分未发放。"
				}
				if notices := competitiveMoneyNotices(t, stream, p.Profile.PlayerID); len(notices) != 1 || notices[0] != want {
					t.Fatalf("money notice = %q, want %q", notices, want)
				}
			}
		})
	}
}

func TestCompetitiveCompletionQueueSaturationRetainsAutomaticRecovery(t *testing.T) {
	s, sessions, _, _, delivery, _ := retryCompetitiveFixture(t)
	s.competitiveCompletionOnce.Do(func() { s.competitiveCompletionSlots = make(chan struct{}, 1) })
	s.competitiveCompletionSlots <- struct{}{}
	err := runRoomActor(s, sessions[0].RoomID, "fill-settlement-workers", func() error {
		return s.completeRoomResultOnRoomActor(sessions[0].RoomID, 77, delivery.competitiveRoomSettlement, nil, "qqt_competitive_game_over_queue_recovery", false)
	})
	if !retryableRoomRewardWrite(err) {
		t.Fatal("queue saturation was not retryable", err)
	}
	<-s.competitiveCompletionSlots
	waitRetryState(t, s, sessions[0].RoomID, roomstate.PhasePreparing)
	s.competitiveCompletionWG.Wait()
	for _, p := range sessions {
		stored, err := s.playerStore.Load(t.Context(), p.UIN)
		if err != nil || stored.GameInfo.Point <= 1000000 {
			t.Fatal("timer result lost after queue saturation", stored.GameInfo, err)
		}
	}
}

func TestCompetitiveCompletionConcurrentGrantAndDeparture(t *testing.T) {
	for _, departure := range []bool{false, true} {
		t.Run(fmt.Sprintf("departure_%t", departure), func(t *testing.T) {
			s, sessions, battle, _, delivery, packet := retryCompetitiveFixture(t)
			for _, p := range sessions {
				p.Profile.GameInfo.Money = 1000000
				if err := s.playerStore.Save(t.Context(), p.UIN, p.Profile); err != nil {
					t.Fatal(err)
				}
			}
			wires := retryTimerRecordWires(s, sessions)
			delivery.connection = sessions[0].connection
			players, err := s.players()
			if err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			accountDone := make(chan error, 1)
			go func() {
				accountDone <- players.ReadProfileSnapshot(context.Background(), sessions[0].UIN, func(game.PlayerProfile) error { close(entered); <-release; return nil })
			}()
			<-entered
			released := false
			defer func() {
				if !released {
					close(release)
				}
			}()
			completed := make(chan bool, 1)
			go func() {
				handled, ok := s.deliverCompletedRoomGameOver(delivery, packet, "qqt_competitive_game_over_concurrent")
				completed <- handled && ok
			}()
			deadline := time.Now().Add(2 * time.Second)
			for {
				if _, ok := s.competitiveCompletions.Load(battle.GameID()); ok {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("worker capture timed out")
				}
				time.Sleep(time.Millisecond)
			}
			if departure {
				err = runRoomActor(s, sessions[0].RoomID, "leave-during-settlement", func() error {
					sessions[0].mu.Lock()
					defer sessions[0].mu.Unlock()
					return s.handleActiveAdventureExitToLobby(sessions[0], "leave-during-settlement")
				})
				if err != nil {
					t.Fatal(err)
				}
				if err = s.createSessionRoom(sessions[0], 9, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
					t.Fatal(err)
				}
			} else {
				if err = s.playerStore.GrantRewards(t.Context(), persistence.RewardGrant{UINs: []uint32{sessions[0].UIN}, Money: 777}); err != nil {
					t.Fatal(err)
				}
			}
			close(release)
			released = true
			if err = <-accountDone; err != nil {
				t.Fatal(err)
			}
			select {
			case ok := <-completed:
				if !ok {
					t.Fatal("completion failed")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("completion did not resume")
			}
			s.competitiveCompletionWG.Wait()
			for i, p := range sessions {
				if !s.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "concurrent-barrier") {
					t.Fatal("writer stopped")
				}
				receipt, ok, err := players.CompetitiveSettlementReceipt(t.Context(), p.UIN, 77)
				if err != nil || !ok {
					t.Fatal("missing durable receipt", err)
				}
				stored, err := s.playerStore.Load(t.Context(), p.UIN)
				if err != nil {
					t.Fatal(err)
				}
				grant := uint32(0)
				if !departure && i == 0 {
					grant = 777
				}
				if stored.GameInfo.Money != 1000000+grant+receipt.Money || stored.GameInfo.Point != 1000000+receipt.Points {
					t.Fatal("concurrent grant/old result overwritten", stored.GameInfo, receipt, grant)
				}
				stream, _ := wires[i].snapshot()
				want := 1
				if departure && i == 0 {
					want = 0
				}
				if len(retryGameOvers(t, stream)) != want {
					t.Fatal("terminal reached wrong room", i)
				}
			}
			if departure && sessions[0].RoomID != 9 {
				t.Fatal("completion reset the departed player's new room")
			}
		})
	}
}

func TestCompetitiveCompletionWorkerRollbackSwitch(t *testing.T) {
	s, _, _, _, delivery, packet := retryCompetitiveFixture(t)
	s.config.DisableCompetitiveSettlementWorkers = true
	if s.asyncCompetitiveCompletion(delivery.competitiveRoomSettlement) {
		t.Fatal("rollback switch ignored")
	}
	if handled, ok := s.deliverCompletedRoomGameOver(delivery, packet, "qqt_competitive_game_over_rollback"); !handled || !ok {
		t.Fatal("legacy synchronous delivery failed")
	}
}

func TestCompetitiveCompletionRoomReuseKeepsAwardAndSuppressesOldNotices(t *testing.T) {
	s, sessions, battle, _, delivery, packet := retryCompetitiveFixture(t)
	wires := retryTimerRecordWires(s, sessions)
	delivery.connection = sessions[0].connection
	roomID := sessions[0].RoomID
	players, err := s.players()
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	accountDone := make(chan error, 1)
	go func() {
		accountDone <- players.ReadProfileSnapshot(t.Context(), sessions[0].UIN, func(game.PlayerProfile) error { close(entered); <-release; return nil })
	}()
	<-entered
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	completed := make(chan bool, 1)
	go func() {
		handled, ok := s.deliverCompletedRoomGameOver(delivery, packet, "qqt_competitive_game_over_reused_room")
		completed <- handled && ok
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := s.competitiveCompletions.Load(battle.GameID()); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker capture timed out")
		}
		time.Sleep(time.Millisecond)
	}
	for _, session := range sessions {
		if err = runRoomActor(s, roomID, "leave-all-during-settlement", func() error {
			session.mu.Lock()
			defer session.mu.Unlock()
			return s.handleActiveAdventureExitToLobby(session, "leave-all-during-settlement")
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, exists := s.worldState().Room(roomID); exists {
		t.Fatal("empty original room was not removed")
	}
	if err = s.createSessionRoom(sessions[0], roomID, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	close(release)
	released = true
	if err = <-accountDone; err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-completed:
		if !ok {
			t.Fatal("captured completion failed after room reuse")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("completion did not resume")
	}
	s.competitiveCompletionWG.Wait()
	for i, session := range sessions {
		receipt, ok, err := players.CompetitiveSettlementReceipt(t.Context(), session.UIN, 77)
		if err != nil || !ok || receipt.Points == 0 {
			t.Fatal("room reuse lost committed original reward", receipt, err)
		}
		if !s.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "reused-room-barrier") {
			t.Fatal("writer stopped")
		}
		stream, _ := wires[i].snapshot()
		if len(retryGameOvers(t, stream)) != 0 {
			t.Fatal("old terminal reached a new room")
		}
		for _, raw := range frameLocalPackets(stream) {
			p, _ := game.InspectLocalPacket(raw)
			if p.Command == game.RoomChatNotifyCommand && len(p.Payload) >= 6 {
				content, _ := simplifiedchinese.GBK.NewDecoder().Bytes(p.Payload[6:])
				if strings.HasPrefix(string(content), "本局获得") || strings.HasPrefix(string(content), "本次竞技获得糖币") {
					t.Fatal("old reward notice reached a new room", string(content))
				}
			}
		}
	}
	room, _ := s.worldState().Room(roomID)
	if room.Snapshot().ActiveGameID != 0 || room.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatal("old completion mutated the reused room")
	}
}
