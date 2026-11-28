package probe

import (
	"bytes"
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func newBossCoinUDPFixture(t testing.TB) (*Server, *connectionSession, *connectionSession, *match.CompetitiveBattle) {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().StartMatchWithID(owner.UIN, 77); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID, peer.CurrentGameID = 77, 77
	battle, err := match.NewCompetitiveBattleWithRuleConfig(77, 906, 1, []match.CompetitiveParticipant{
		{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1},
	}, match.CompetitiveRuleConfig{
		ConclusionPolicy: match.CompetitiveConclusionClientRule, Objective: match.CompetitiveObjectiveBoss,
		TeamTopology: match.CompetitiveTeamsCooperative, BossEntityIDs: []uint16{30001}, BossID: "christmas_griffin",
		BossSceneItems: map[uint16]map[uint32]uint32{30001: {uint32(sceneelement.SugarCoin100): 2}},
		BossDeathItems: map[uint16]map[uint32]uint32{30001: {uint32(sceneelement.SugarCoin100): 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	server.competitiveBattles = map[uint32]*match.CompetitiveBattle{77: battle}
	// A production StartMatch also creates the settlement gate. Keep this
	// fixture's reward write on that lifecycle instead of waiting for a balance
	// packet after an admission rejection.
	if err := server.ensureRoomSettlementGate(77); err != nil {
		t.Fatal(err)
	}
	return server, owner, peer, battle
}

func coinUDPBatch(t testing.TB, gameID uint32, source, collector uint16, schema uint16, clientTime uint32) (game.GameplayBatch, []byte) {
	t.Helper()
	body, err := (game.PlayerItemEvent{PlayerID: collector, ClientTime: clientTime,
		ItemID: uint32(sceneelement.SugarCoin100), PosX: 40, PosY: 80}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	batch := game.GameplayBatch{GameID: gameID, Entries: []game.GameplayBatchEntry{{Index: 1,
		Package: game.GameplayDataPackage{PlayerID: source, GameID: gameID, MessageIndexes: []uint32{1},
			Messages: []game.BattleMessageData{{DataID: uint32(schema), Data: body}}},
	}}}
	ciphertext, err := game.EncodeQQTPPPGameplayBatch(batch)
	if err != nil {
		t.Fatal(err)
	}
	return batch, ciphertext
}

func TestBossCoinUDPOnlyPickupIsAccountedAndRelayUnchanged(t *testing.T) {
	server, owner, peer, battle := newBossCoinUDPFixture(t)
	serverSocket, ownerSocket, peerSocket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	defer serverSocket.Close()
	defer ownerSocket.Close()
	defer peerSocket.Close()
	for _, entry := range []struct {
		session *connectionSession
		socket  *net.UDPConn
	}{{owner, ownerSocket}, {peer, peerSocket}} {
		request := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{
			PlayerID: entry.session.routingPlayerID(), UIN: entry.session.UIN, Type: game.LegacyUDPPresenceType},
			Presence: &game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: uint16(entry.socket.LocalAddr().(*net.UDPAddr).Port)}}
		packet, err := request.Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(serverSocket, "game-udp", "presence", serverSocket.LocalAddr().String(), entry.socket.LocalAddr().(*net.UDPAddr), packet)
		expectLegacyUDPPresenceObserved(t, entry.socket, serverSocket, request)
	}
	batch, ciphertext := coinUDPBatch(t, 77, 1, 2, game.NotifyPlayerGetItem, 101)
	for sequence := uint32(1); sequence <= 2; sequence++ {
		packet, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{
			PlayerID: 1, UIN: owner.UIN, Type: game.LegacyUDPMulticastType, PacketNumber: sequence},
			Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{PlayerID: 2, UIN: peer.UIN}}, Data: ciphertext}}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(serverSocket, "game-udp", "pickup", serverSocket.LocalAddr().String(), ownerSocket.LocalAddr().(*net.UDPAddr), packet)
		_ = peerSocket.SetReadDeadline(time.Now().Add(time.Second))
		got := make([]byte, game.LegacyUDPMaxDatagramSize)
		n, _, err := peerSocket.ReadFromUDP(got)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got[:n], packet) {
			t.Fatal("accounting changed native relay bytes")
		}
		if reward := battle.SceneRewards()[2].Money; reward != 100 {
			t.Fatalf("UDP-only coin reward = %d, want 100", reward)
		}
	}
	// A later 0x0065 or reliable 0x0FAD copy must not pay twice.
	if _, err := normalizeCompetitiveNativeRelayFastPackages([]game.GameplayDataPackage{batch.Entries[0].Package}, battle, nil); err != nil {
		t.Fatal(err)
	}
	result := sendReliableBossRuleEvent(t, server, owner, 1, game.NotifyPlayerGetItem, batch.Entries[0].Package.Messages[0].Data)
	if !result.handled || len(result.response) == 0 {
		t.Fatalf("reliable duplicate was not acknowledged: %+v", result)
	}
	if battle.SceneRewards()[1].Money != 0 || battle.SceneRewards()[2].Money != 100 {
		t.Fatalf("coin attributed incorrectly: %+v", battle.SceneRewards())
	}
}

func TestBossCoinUDPReliableFirstDoesNotCreditTwice(t *testing.T) {
	server, owner, _, battle := newBossCoinUDPFixture(t)
	batch, ciphertext := coinUDPBatch(t, 77, 1, 2, game.NotifyPlayerGetItem, 101)
	result := sendReliableBossRuleEvent(t, server, owner, 1, game.NotifyPlayerGetItem, batch.Entries[0].Package.Messages[0].Data)
	if !result.handled || len(result.response) == 0 {
		t.Fatalf("reliable coin receipt = %+v", result)
	}
	server.observeBossCoinUDPPickups(owner, 7, ciphertext)
	if got := battle.SceneRewards()[2].Money; got != 100 {
		t.Fatalf("reliable-first reward = %d, want 100", got)
	}
}

func BenchmarkBossCoinUDPReceiptObservation(b *testing.B) {
	server, owner, _, _ := newBossCoinUDPFixture(b)
	_, ciphertext := coinUDPBatch(b, 77, 1, 2, game.NotifyPlayerGetItem, 101)
	server.observeBossCoinUDPPickups(owner, 7, ciphertext)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		server.observeBossCoinUDPPickups(owner, 7, ciphertext)
	}
}

func TestBossCoinUDPRejectsUnconfirmedOrForeignReceipts(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		gameID                    uint32
		source, collector, schema uint16
		peerSender                bool
	}{
		{"request_only", 77, 1, 2, game.RequestGetItem, false},
		{"old_game", 76, 1, 2, game.NotifyPlayerGetItem, false},
		{"unrelated_package", 77, 3, 2, game.NotifyPlayerGetItem, false},
		{"NPC_collector", 77, 1, 30001, game.NotifyPlayerGetItem, false},
		{"absent_collector", 77, 1, 3, game.NotifyPlayerGetItem, false},
		{"non_arbitrator_sender", 77, 2, 2, game.NotifyPlayerGetItem, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, owner, peer, battle := newBossCoinUDPFixture(t)
			_, ciphertext := coinUDPBatch(t, tc.gameID, tc.source, tc.collector, tc.schema, 101)
			sender := owner
			if tc.peerSender {
				sender = peer
			}
			server.observeBossCoinUDPPickups(sender, 7, ciphertext)
			if len(battle.SceneRewards()) != 0 {
				t.Fatalf("untrusted receipt credited: %+v", battle.SceneRewards())
			}
		})
	}
}

func TestBossCoinUDPBoundedInventoryAndVictoryGrace(t *testing.T) {
	server, owner, _, battle := newBossCoinUDPFixture(t)
	// Four distinct receipts cannot exceed the combined three-coin BOSS_INFO
	// pool, even if its drop announcements travel on another transport.
	for tick := uint32(100); tick < 104; tick++ {
		_, ciphertext := coinUDPBatch(t, 77, 2, 2, game.NotifyPlayerGetItem, tick)
		server.observeBossCoinUDPPickups(owner, 7, ciphertext)
	}
	if got := battle.SceneRewards()[2].Money; got != 300 {
		t.Fatalf("bounded pool credited %d, want 300", got)
	}
	server, owner, _, battle = newBossCoinUDPFixture(t)
	if _, err := battle.RecordCompetitiveBossDeathEvent(30001, 200, []uint32{uint32(sceneelement.SugarCoin100)}); err != nil {
		t.Fatal(err)
	}
	// An old in-flight pickup must not consume the final death-only coin.
	for _, tick := range []uint32{199, 200, 200, 201} {
		_, ciphertext := coinUDPBatch(t, 77, 1, 2, game.NotifyPlayerGetItem, tick)
		server.observeBossCoinUDPPickups(owner, 7, ciphertext)
		want := uint32(100)
		if tick == 199 {
			want = 0
		}
		if got := battle.SceneRewards()[2].Money; got != want {
			t.Fatalf("victory receipt time %d credited %d, want %d", tick, got, want)
		}
	}
	battle.CompleteBossVictoryGrace()
	_, ciphertext := coinUDPBatch(t, 77, 1, 1, game.NotifyPlayerGetItem, 202)
	server.observeBossCoinUDPPickups(owner, 7, ciphertext)
	if got := battle.SceneRewards()[1].Money; got != 0 {
		t.Fatalf("post-settlement receipt credited %d", got)
	}
}

func TestBossCoinUDPRewardPersistsAndNotifiesBalance(t *testing.T) {
	server, owner, peer, battle := newBossCoinUDPFixture(t)
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server.playerStore = store
	peer.Profile.GameInfo.Money = 625
	peer.Profile.Identity = 0
	peer.Profile.Inventory = nil
	if err := store.Save(context.Background(), peer.UIN, peer.Profile); err != nil {
		t.Fatal(err)
	}
	_, ciphertext := coinUDPBatch(t, 77, 1, 2, game.NotifyPlayerGetItem, 101)
	server.observeBossCoinUDPPickups(owner, 7, ciphertext)
	// Use the actual settlement, SQLite transaction, and online balance packet.
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	if err := serverSide.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := clientSide.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	peer.connection = serverSide
	peer.notePacket(taskPacketForTest(t, game.TaskActionCommand, peer.UIN, 2, 2))
	packet := readChatPacket(clientSide)
	done := make(chan error, 1)
	go func() {
		done <- server.commitCompetitiveSettlement(peer, competitiveSettlementCommit{
			Result: game.GameResultWin, BossRound: true, MoneyReward: battle.SceneRewards()[2].Money,
		}, "boss-coin-test")
	}()
	got := <-packet
	if got.err != nil {
		t.Fatal(got.err)
	}
	inspection, err := game.InspectLocalPacket(got.packet)
	if err != nil || inspection.Command != game.GameMoneyNotifyCommand {
		t.Fatalf("balance packet = %+v, %v", inspection, err)
	}
	notice, err := game.ParseGameMoneyNotification(inspection.Payload)
	if err != nil || notice.UIN != peer.UIN || notice.Money != 725 {
		t.Fatalf("balance notice = %+v, %v", notice, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if peer.Profile.GameInfo.Money != 725 {
		t.Fatalf("session balance = %d", peer.Profile.GameInfo.Money)
	}
	// A match settlement retry cannot credit the same reward again.
	if err := server.commitCompetitiveSettlement(peer, competitiveSettlementCommit{
		Result: game.GameResultWin, BossRound: true, MoneyReward: 100,
	}, "boss-coin-retry"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reloaded, err := reopened.Load(context.Background(), peer.UIN)
	if err != nil || reloaded.GameInfo.Money != 725 {
		t.Fatalf("relogin balance = %d, %v", reloaded.GameInfo.Money, err)
	}
}
