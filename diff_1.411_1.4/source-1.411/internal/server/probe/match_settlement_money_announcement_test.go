package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func competitiveMoneyNoticeSession(t *testing.T, server *Server, uin uint32, playerID uint16) (*connectionSession, net.Conn) {
	t.Helper()
	left, right := net.Pipe()
	t.Cleanup(func() { left.Close(); right.Close() })
	cleanupTestTCPSenders(t, server)
	if err := right.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = playerID
	profile.GameInfo.Money = 100
	session := &connectionSession{UIN: uin, Profile: profile, connection: left, connectionID: fmt.Sprint(uin)}
	session.notePacket(taskPacketForTest(t, game.TaskActionCommand, uin, 2, 2))
	return session, right
}

func requireCompetitiveMoneyNotice(t *testing.T, peer net.Conn, playerID uint16, want string) {
	t.Helper()
	read := <-readChatPacket(peer)
	if read.err != nil {
		t.Fatal(read.err)
	}
	packet, err := game.InspectLocalPacket(read.packet)
	if err != nil || packet.Command != game.RoomChatNotifyCommand || len(packet.Payload) < 6 {
		t.Fatalf("missing private system line: %+v err=%v", packet, err)
	}
	content, err := simplifiedchinese.GBK.NewDecoder().Bytes(packet.Payload[6:])
	if err != nil || string(content) != want ||
		binary.BigEndian.Uint16(packet.Payload[:2]) != game.RoomChatSystemSourcePlayerID ||
		binary.BigEndian.Uint16(packet.Payload[2:4]) != playerID ||
		int(binary.BigEndian.Uint16(packet.Payload[4:6])) != len(packet.Payload)-6 {
		t.Fatalf("private system line: content=%q payload=%x err=%v", content, packet.Payload, err)
	}
}

func competitiveMoneyNotices(t *testing.T, stream []byte, playerID uint16) []string {
	t.Helper()
	var notices []string
	for _, raw := range frameLocalPackets(stream) {
		packet, err := game.InspectLocalPacket(raw)
		if err != nil {
			t.Fatal(err)
		}
		if packet.Command != game.RoomChatNotifyCommand || len(packet.Payload) < 6 {
			continue
		}
		content, err := simplifiedchinese.GBK.NewDecoder().Bytes(packet.Payload[6:])
		if err == nil && strings.HasPrefix(string(content), "本次竞技获得糖币") {
			if binary.BigEndian.Uint16(packet.Payload[:2]) != game.RoomChatSystemSourcePlayerID ||
				binary.BigEndian.Uint16(packet.Payload[2:4]) != playerID {
				t.Fatalf("competitive money notice sent to wrong player: %x", packet.Payload)
			}
			notices = append(notices, string(content))
		}
	}
	return notices
}

func TestCompetitiveMoneyRewardRoomNoticeUsesCommittedCredit(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	first, firstPeer := competitiveMoneyNoticeSession(t, server, 1_000_001, 1)
	second, secondPeer := competitiveMoneyNoticeSession(t, server, 1_000_002, 2)
	prepared := []preparedCompetitiveRoomSettlement{
		{session: first, baseProfile: first.Profile, profile: first.Profile, moneyReceipt: &persistence.CompetitiveMoneyReceipt{
			MoneyCredit: persistence.MoneyCredit{Awarded: 120, DailyTotal: 1120}, DailyLimit: 50000,
		}},
		{session: second, baseProfile: second.Profile, profile: second.Profile, moneyReceipt: &persistence.CompetitiveMoneyReceipt{
			MoneyCredit: persistence.MoneyCredit{Awarded: 2, DailyTotal: 2}, DailyLimit: 60000,
		}},
	}
	want := []string{"本次竞技获得糖币 +120（今日 1120/50000）", "本次竞技获得糖币 +2（今日 2/60000）"}
	prepared[0].profile.GameInfo.Money = 4500
	prepared[1].profile.GameInfo.Money = game.MaxGameMoney
	server.writeCompetitiveRoomMoneyNotifications(prepared, 1, 42)
	for index, peer := range []net.Conn{firstPeer, secondPeer} {
		read := <-readChatPacket(peer)
		if read.err != nil {
			t.Fatal(read.err)
		}
		packet, err := game.InspectLocalPacket(read.packet)
		if err != nil || packet.Command != game.GameMoneyNotifyCommand {
			t.Fatalf("committed balance notification lost: %+v err=%v", packet, err)
		}
		balance, err := game.ParseGameMoneyNotification(packet.Payload)
		if err != nil || balance.Money != prepared[index].profile.GameInfo.Money || balance.UIN != prepared[index].session.UIN {
			t.Fatalf("wrong account balance: %+v err=%v", balance, err)
		}
		requireCompetitiveMoneyNotice(t, peer, prepared[index].session.Profile.PlayerID, want[index])
		// An accidental room broadcast would leave another player's line here.
		if err := peer.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		var extra [1]byte
		if n, err := peer.Read(extra[:]); n != 0 || err == nil {
			t.Fatal("another player's reward was broadcast to this connection")
		}
	}
}

func TestCompetitiveMoneyRewardMissingReceiptOrTemplateSkipNotice(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	session := &connectionSession{UIN: 1_000_001}
	session.notePacket(taskPacketForTest(t, game.TaskActionCommand, session.UIN, 2, 2))
	receipt := &persistence.CompetitiveMoneyReceipt{MoneyCredit: persistence.MoneyCredit{Awarded: 100, DailyTotal: 200}, DailyLimit: 50000}
	server.writeCompetitiveMoneyRewardAnnouncement(nil, receipt, 1, 42)
	server.writeCompetitiveMoneyRewardAnnouncement(session, nil, 1, 42)
	server.writeCompetitiveMoneyRewardAnnouncement(&connectionSession{}, receipt, 1, 42)
	if len(server.tcpSenders) != 0 {
		t.Fatal("uncommitted/invalid reward created a transport writer")
	}
}

func TestCompetitiveMoneyRewardPersistenceTracksCommittedDelta(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := &Server{playerStore: store, logWriter: io.Discard}
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 1000
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	profile.GameInfo.Money = 100 // Simulate a stale pre-purchase session snapshot.
	prepared := []preparedCompetitiveRoomSettlement{{uin: uin, playerID: 1, baseProfile: profile,
		petRound:   application.PetRoundSettlement{GameID: 80, RewardEventID: 80},
		settlement: competitiveSettlementCommit{Result: game.GameResultWin, MoneyReward: 120},
	}}
	if err := server.persistCompetitiveRoomSettlements(prepared); err != nil {
		t.Fatal(err)
	}
	receipt := prepared[0].moneyReceipt
	if receipt == nil || receipt.Awarded != 120 || receipt.DailyTotal != 120 || receipt.DailyLimit != 50000 || prepared[0].profile.GameInfo.Money != 1120 {
		t.Fatalf("stale session changed reported award: %+v", prepared[0])
	}
	if err := server.persistCompetitiveRoomSettlements(prepared); err != nil {
		t.Fatal(err)
	}
	if prepared[0].moneyReceipt != nil || prepared[0].profile.GameInfo.Money != 1120 {
		t.Fatalf("room replay announced projected credit: %+v", prepared[0])
	}
}

func TestCompetitiveMoneyRewardEarlyDepartureAnnouncesActualCredit(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := &Server{playerStore: store, logWriter: io.Discard}
	session, peer := competitiveMoneyNoticeSession(t, server, 1_000_001, 1)
	attachStartedCompetitiveMatch(t, server, session, 42)
	session.Profile.GameInfo.Money = game.MaxGameMoney - 2
	if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
		t.Fatal(err)
	}
	if err := server.commitCompetitiveSettlement(session, competitiveSettlementCommit{Result: game.GameResultLoss, MoneyReward: 120}, session.connectionID); err != nil {
		t.Fatal(err)
	}
	read := <-readChatPacket(peer)
	if read.err != nil {
		t.Fatal(read.err)
	}
	packet, err := game.InspectLocalPacket(read.packet)
	if err != nil || packet.Command != game.GameMoneyNotifyCommand {
		t.Fatalf("departure balance notification lost: %+v err=%v", packet, err)
	}
	requireCompetitiveMoneyNotice(t, peer, 1, "本次竞技获得糖币 +2（今日 2/50000）")
	requireCompetitivePointsNotice(t, peer, 1, competitivePointsMessage(0, session.Profile.GameInfo.Point, false))
}

func TestCompetitiveMoneyRewardEarlyDepartureStoredReplayAndFailure(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := &Server{playerStore: store, logWriter: io.Discard}
	session, peer := competitiveMoneyNoticeSession(t, server, 1_000_001, 1)
	attachStartedCompetitiveMatch(t, server, session, 42)
	stored := session.Profile
	stored.GameInfo.Money = 500
	if err := store.Save(t.Context(), session.UIN, stored); err != nil {
		t.Fatal(err)
	}
	settlement := competitiveSettlementCommit{Result: game.GameResultLoss, MoneyReward: 120}
	if err := server.commitCompetitiveSettlement(session, settlement, session.connectionID); err != nil {
		t.Fatal(err)
	}
	read := <-readChatPacket(peer)
	if read.err != nil {
		t.Fatal(read.err)
	}
	packet, err := game.InspectLocalPacket(read.packet)
	if err != nil || packet.Command != game.GameMoneyNotifyCommand || session.Profile.GameInfo.Money != 620 {
		t.Fatalf("stored departure balance: %+v money=%d err=%v", packet, session.Profile.GameInfo.Money, err)
	}
	requireCompetitiveMoneyNotice(t, peer, 1, "本次竞技获得糖币 +120（今日 120/50000）")
	requireCompetitivePointsNotice(t, peer, 1, competitivePointsMessage(0, session.Profile.GameInfo.Point, false))
	if err := server.commitCompetitiveSettlement(session, settlement, session.connectionID); err != nil {
		t.Fatal(err)
	}
	if session.Profile.GameInfo.Money != 620 {
		t.Fatal("replayed departure credited the reward twice")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := server.commitCompetitiveSettlement(session, settlement, session.connectionID); err == nil {
		t.Fatal("unavailable database accepted a settlement")
	}
	if err := peer.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var extra [1]byte
	if n, err := peer.Read(extra[:]); n != 0 || err == nil {
		t.Fatal("replayed or failed departure sent a reward announcement")
	}
}
