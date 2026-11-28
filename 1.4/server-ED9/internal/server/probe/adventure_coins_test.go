package probe

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"io"
	"net"
	"os"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/game/moneyreward"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"strings"
	"testing"
	"time"
)

// Coin tests need room, account and transport fixtures, but no seasonal
// activity configuration. In release builds Halloween is deliberately closed.
func newAdventureCoinProbeFixture(t *testing.T) *activityProbeFixture {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	t.Cleanup(server.roomActors.close)
	t.Cleanup(server.roomReadyTimeouts.close)
	t.Cleanup(server.roomLobbyPushes.close)
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "adventure-coins.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server.playerStore = store
	server.mapCatalog = footballDurationCatalog(t)
	for _, p := range []*connectionSession{owner, peer} {
		p.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, p.Profile.SectionID, p.UIN, nil))
		p.Profile.Inventory = nil
		p.Profile.GameInfo.Money = 100000
		p.temporaryPlayerID = p.Profile.PlayerID
		if err := store.Save(context.Background(), p.UIN, p.Profile); err != nil {
			t.Fatal(err)
		}
	}
	f := &activityProbeFixture{server: server, owner: owner, peer: peer}
	f.startRound(t, 77, 1, "")
	return f
}

func TestAdventureCoinsAllThirteenRoutesMaximumGeometry(t *testing.T) {
	root := os.Getenv("QQT_ACTIVITY_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("set QQT_ACTIVITY_TEST_CLIENT_ROOT to validate shipped route geometry")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	f := newAdventureCoinProbeFixture(t)
	cleanupTestTCPSenders(t, f.server)
	f.server.mapCatalog = catalog
	participants := []match.AdventureParticipant{}
	for id := uint16(1); id <= 8; id++ {
		participants = append(participants, match.AdventureParticipant{UIN: 1000000 + uint32(id), PlayerID: id, TeamID: 1})
	}
	for _, route := range activities.AdventureRoutes() {
		t.Run(route.Name, func(t *testing.T) {
			b, e := match.NewAdventureBattleWithStage(77, route.LastMap, 1, 1, 1, participants)
			if e != nil {
				t.Fatal(e)
			}
			policy := moneyreward.Default().Adventure(route.ID)
			policy.Ground = true // Explicit legacy ground mode.
			policy.N = 8         // Exercise the native maximum independently of configured N.
			b.PinMoneyPolicy(policy)
			f.server.initializeAdventureActivity(f.owner.RoomID, 77, route.FirstMap, b)
			f.round = f.server.activityRound(77)
			if _, e = b.RecordNPCDeath(0); e != nil {
				t.Fatal(e)
			}
			if _, e = b.BeginFinalStageVictory(); e != nil {
				t.Fatal(e)
			}
			sc := adventureFinalVictorySchedule{gameID: 77, roomID: f.owner.RoomID, battle: b, x: 200, y: 200}
			f.server.dropAdventureCoins(sc)
			if len(f.round.items) != 64 {
				t.Fatalf("%s expected 64 coins, got %d", route.Name, len(f.round.items))
			}
			wantID := moneyreward.GroundCoinID
			if route.ID == 4 || route.ID == 13 {
				wantID = moneyreward.GroundGoldCoinID
			}
			for _, item := range f.round.items {
				if item.Item.ItemID != wantID {
					t.Fatalf("%s scene %d, want %d", route.Name, item.Item.ItemID, wantID)
				}
			}
			// An absent original player does not shrink or regenerate the frozen pool.
			b.RemoveParticipant(8, match.AdventureDepartureDisconnected)
			f.server.dropAdventureCoins(sc)
			if len(f.round.items) != 64 {
				t.Fatal("departure changed pool")
			}
		})
	}
}

func TestAdventureCoinsClientGameOverWaitsForPickupWindow(t *testing.T) {
	server, sessions, battle, _ := adventurePenaltyParty(t, 1)
	session := sessions[0]
	battle.PinMoneyPolicy(moneyreward.Adventure{Ground: true, N: 1, DailyLimit: 50000, RoundLimit: 5000})
	if _, err := battle.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	body, err := (game.GameOverData{Time: 123, GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{PlayerID: session.Profile.PlayerID, Result: game.GameResultWin}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := game.MarshalGameEventPayload(session.UIN, uint32(session.Profile.PlayerID), game.NotifyGameOverEvent, body)
	if err != nil {
		t.Fatal(err)
	}
	frame := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, session.RoomID, session.UIN, payload)
	output, err := server.handleMatchGameOver(session, frame, game.GameEvent{Schema: game.NotifyGameOverEvent, Body: body})
	if err != nil || !output.handledWithoutResponse || output.adventureRoomSettlement != nil || !battle.FinalLootWindowOpen(adventureFinalConclusionDelay) {
		t.Fatalf("premature settlement %+v %v", output, err)
	}
}

func adventureCoinFixture(t *testing.T, n uint32, value ...uint32) (*activityProbeFixture, adventureFinalVictorySchedule) {
	t.Helper()
	f := newAdventureCoinProbeFixture(t)
	cleanupTestTCPSenders(t, f.server)
	participants := []match.AdventureParticipant{{UIN: f.owner.UIN, PlayerID: 1, TeamID: 1}, {UIN: f.peer.UIN, PlayerID: 2, TeamID: 1}}
	b, err := match.NewAdventureBattleWithStage(77, 1, 1, 1, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	policy := moneyreward.Adventure{Ground: true, N: n, DailyLimit: 50000, RoundLimit: 5000}
	if len(value) > 0 {
		policy.CoinValue = value[0]
	}
	b.PinMoneyPolicy(policy)
	f.server.battles = map[uint32]*match.AdventureBattle{77: b}
	delete(f.server.competitiveBattles, 77)
	f.server.initializeAdventureActivity(f.owner.RoomID, 77, 1, b)
	f.round = f.server.activityRound(77)
	f.round.adventureRoute = activities.AdventureRouteInfo{ID: 1, FirstMap: 1, LastMap: 1}
	schedule := adventureFinalVictorySchedule{gameID: 77, roomID: f.owner.RoomID, battle: b, x: 140, y: 100, deathItems: []game.GameItem{{ItemID: 28001, Row: 2, Col: 3}}}
	return f, schedule
}

func TestAdventureCoinsFinalDropPickupDurableSummaryAndNoAutoReward(t *testing.T) {
	f, sc := adventureCoinFixture(t, 3)
	f.server.dropAdventureCoins(sc)
	if len(f.round.items) != 0 {
		t.Fatal("early drop")
	}
	if _, err := sc.battle.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		f.server.dropAdventureCoins(sc)
	}
	if len(f.round.items) != 6 {
		t.Fatal("headcount, N or duplicate", len(f.round.items))
	}
	if !sc.battle.FinalLootWindowOpen(adventureFinalConclusionDelay) {
		t.Fatal("missing pickup grace period")
	}
	var entry *activitySceneItem
	for _, v := range f.round.items {
		if v.Item.ItemID != moneyreward.GroundCoinID || v.Item.Row == 2 && v.Item.Col == 3 {
			t.Fatal("ordinary loot overwritten")
		}
		entry = v
	}
	args := nativePickupArgs(f, entry.Item)
	for _, player := range []*connectionSession{f.owner, f.peer} {
		f.recordEarlyActivityLanding(t, player, entry)
	}
	for _, player := range []*connectionSession{f.owner, f.peer} {
		if err := f.server.requestActivityPickup(player, fmt.Sprint(player.UIN), args, entry.NotBefore); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "2"), entry.NotBefore); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), entry.NotBefore); !errors.Is(err, activities.ErrPickupClaimed) {
		t.Fatal("double winner", err)
	}
	p, err := f.server.playerStore.Load(t.Context(), f.peer.UIN)
	if err != nil || p.GameInfo.Money != 100100 {
		t.Fatal(p.GameInfo.Money, err)
	}
	for _, item := range p.Inventory {
		if uint32(item.ItemID) == moneyreward.GroundCoinID {
			t.Fatal("coin entered bag")
		}
	}
	noticeSession, noticePeer := competitiveMoneyNoticeSession(t, f.server, f.peer.UIN, 2)
	if !f.server.writeAdventureCoinSummary(noticeSession, f.peer.RoomID, 77) {
		t.Fatal("missing summary")
	}
	read := <-readChatPacket(noticePeer)
	if read.err != nil {
		t.Fatal(read.err)
	}
	packet, err := game.InspectLocalPacket(read.packet)
	if err != nil || packet.Command != game.RoomChatNotifyCommand || len(packet.Payload) < 6 {
		t.Fatal("missing settlement summary", err)
	}
	text, err := simplifiedchinese.GBK.NewDecoder().Bytes(packet.Payload[6:])
	if err != nil || string(text) != "本次探险拾取糖币 +100（已到账）" {
		t.Fatalf("summary %q %v", text, err)
	}
	if _, err = sc.battle.FinalizePendingVictory(); err != nil {
		t.Fatal(err)
	}
	for _, v := range f.round.items {
		if v.ClaimedBy == 0 {
			if err = f.server.requestActivityPickup(f.peer, "after-end", nativePickupArgs(f, v.Item), time.Now()); err == nil {
				t.Fatal("late pickup")
			}
			break
		}
	}
	// Actual durable wallet remains credited after the scene has ended.
	p, err = f.server.playerStore.Load(t.Context(), f.peer.UIN)
	if err != nil || p.GameInfo.Money != 100100 {
		t.Fatal(p.GameInfo.Money, err)
	}
}

func TestAdventureCoinsEverwinterFinalDeathThroughRoomSettlement(t *testing.T) {
	root := os.Getenv("QQT_ACTIVITY_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("set QQT_ACTIVITY_TEST_CLIENT_ROOT to validate shipped route geometry")
	}
	s, players, battle, _ := adventurePenaltyParty(t, 2)
	var err error
	s.mapCatalog, err = mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	s.adventureRules, err = mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.serverLifecycle = newServerLifecycle()
	t.Cleanup(func() { close(s.done); s.wg.Wait() })
	cleanupTestTCPSenders(t, s)
	owner, collector := players[0], players[1]
	for _, session := range players {
		session.Profile.GameInfo.Money = 10
		if err = s.playerStore.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
		session.notePacket(testLocalRoutedPacketWithPayload(t, game.PlayerListCommand, 2, 0xffff, 1, session.UIN, make([]byte, 8)))
		serverConn, clientConn := net.Pipe()
		session.connection = serverConn
		go io.Copy(io.Discard, clientConn)
		t.Cleanup(func() { serverConn.Close(); clientConn.Close() })
		s.liveMu.Lock()
		for key, candidate := range s.liveSessions {
			if candidate == session {
				delete(s.liveSessions, key)
			}
		}
		s.liveSessions[serverConn] = session
		s.liveMu.Unlock()
	}
	wires := []*roundDispatchWrittenConn{recordMatchStartDelivery(t, s, owner), recordMatchStartDelivery(t, s, collector)}
	const gameID = 88
	if err = s.ensureRoomSettlementGate(gameID); err != nil {
		t.Fatal(err)
	}
	if err = s.registerAdventureParticipants(gameID, battle.Participants()); err != nil {
		t.Fatal(err)
	}
	legacyPolicy := s.adventureMoneyPolicyForMap(1649)
	legacyPolicy.Ground = true
	battle.PinMoneyPolicy(legacyPolicy)
	s.initializeAdventureActivity(owner.RoomID, gameID, 1649, battle)
	if _, err = battle.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	stage, ok := s.adventureRules.Stage(1650)
	if !ok {
		t.Fatal("missing Everwinter final stage")
	}
	if err = battle.AdvanceStageWithRule(1650, 2, stage.ExpectedNPCDeaths, owner.Profile.PlayerID, battle.Participants()); err != nil {
		t.Fatal(err)
	}
	s.projectRoomMatch(owner.RoomID, gameID, 1650)
	var schedule *adventureFinalVictorySchedule
	ordinal := uint32(0)
	for _, group := range stage.NPCDropGroups {
		for range group.BossCount {
			ordinal++
			body := adventureTransitionDeathBody(t, group.BossID, 1000+ordinal)
			result := sendAdventureTransitionEvent(t, s, owner, ordinal, game.NotifyPlayerDieEvent, body)
			if len(result.response) == 0 || (result.finalVictorySchedule != nil) != (ordinal == stage.ExpectedNPCDeaths) {
				t.Fatalf("NPC death %d did not follow final-clear boundary: %s", ordinal, result.result)
			}
			schedule = result.finalVictorySchedule
		}
	}
	if schedule == nil {
		t.Fatal("final death did not schedule the reward")
	}
	s.scheduleAdventureFinalVictory(*schedule)
	f := &activityProbeFixture{server: s, owner: owner, peer: collector, round: s.activityRound(gameID)}
	var coin *activitySceneItem
	count := 0
	for _, item := range f.round.items {
		if item.Item.ItemID == moneyreward.GroundCoinID {
			coin = item
			count++
		}
	}
	if count != 8 {
		t.Fatalf("two players at N=4 produced %d coins", count)
	}
	before := collector.Profile.GameInfo.Money
	f.recordEarlyActivityLanding(t, collector, coin)
	args := nativePickupArgs(f, coin.Item)
	if err = s.requestActivityPickup(collector, "everwinter", args, coin.NotBefore); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.confirmActivityPickup(owner, append(args, "2"), coin.NotBefore); err != nil {
		t.Fatal(err)
	}
	loadMoney := func() uint32 {
		t.Helper()
		p, err := s.playerStore.Load(t.Context(), collector.UIN)
		if err != nil {
			t.Fatal(err)
		}
		return p.GameInfo.Money
	}
	if got := loadMoney(); got != before+100 {
		t.Fatalf("wallet before settlement = %d, want %d", got, before+100)
	}
	deadline := time.Now().Add(adventureFinalConclusionDelay + 3*time.Second)
	for s.activityRound(gameID) != nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if s.activityRound(gameID) != nil || loadMoney() != before+100 {
		t.Fatal("room did not settle or awarded currency again")
	}
	for i, session := range players {
		want := "本次探险拾取糖币 +0（已到账）"
		if session == collector {
			want = "本次探险拾取糖币 +100（已到账）"
		}
		summaries := 0
		for _, packet := range matchStartDeliveredPackets(t, s, session, wires[i]) {
			if packet.Command != game.RoomChatNotifyCommand || len(packet.Payload) < 6 {
				continue
			}
			raw, _ := simplifiedchinese.GBK.NewDecoder().Bytes(packet.Payload[6:])
			message := string(raw)
			if strings.Contains(message, "本次探险获得糖币") {
				t.Fatal("old automatic payout notice survived", message)
			}
			if message == want {
				summaries++
			}
		}
		if summaries != 1 {
			t.Fatalf("account %d got %d matching private summaries", session.UIN, summaries)
		}
	}
}

func TestAdventureCoinsZeroMaximumAndForgedPeerEvents(t *testing.T) {
	for _, n := range []uint32{0, moneyreward.MaxGroundN} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f, sc := adventureCoinFixture(t, n)
			sc.battle.RecordNPCDeath(0)
			sc.battle.BeginFinalStageVictory()
			f.server.dropAdventureCoins(sc)
			if len(f.round.items) != int(2*n) {
				t.Fatal(len(f.round.items))
			}
			for _, v := range f.round.items {
				body, e := (game.PlayerItemEvent{PlayerID: 1, ItemID: v.Item.ItemID}).MarshalNetworkBinary()
				if e != nil {
					t.Fatal(e)
				}
				if validateActivityPeerEvent(game.GameEvent{Schema: game.NotifyPlayerGetItem, Body: body}) == nil {
					t.Fatal("forged coin accepted")
				}
			}
		})
	}
}

func TestAdventureCoinsCapDoesNotConsumeAndQuotaIsIndependent(t *testing.T) {
	f, sc := adventureCoinFixture(t, 1)
	sc.battle.RecordNPCDeath(0)
	sc.battle.BeginFinalStageVictory()
	f.server.dropAdventureCoins(sc)
	f.landItems(t)
	p, _ := sc.battle.MoneyPolicy()
	// Fill the owner's adventure allowance via another durable journey.
	p.RoundLimit = 50000
	for i := 0; i < 500; i++ {
		if _, err := f.server.playerStore.ClaimAdventureCoin(t.Context(), f.owner.UIN, fmt.Sprintf("%064x", i+1000), strings.Repeat("d", 32), p, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	var entry *activitySceneItem
	for _, v := range f.round.items {
		entry = v
		break
	}
	args := nativePickupArgs(f, entry.Item)
	if err := f.server.requestActivityPickup(f.owner, "capped", args, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); !errors.Is(err, persistence.ErrAdventureCoinCap) {
		t.Fatal(err)
	}
	if entry.ClaimedBy != 0 {
		t.Fatal("capped collector consumed coin")
	}
	if err := f.server.requestActivityPickup(f.peer, "not-capped", args, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "2"), time.Now()); err != nil {
		t.Fatal(err)
	}
}
