package probe

import (
	"encoding/binary"
	"golang.org/x/text/encoding/simplifiedchinese"
	"io"
	"net"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
	"time"
)

func requireCompetitivePointsNotice(t *testing.T, peer net.Conn, playerID uint16, want string) {
	t.Helper()
	read := <-readChatPacket(peer)
	if read.err != nil {
		t.Fatal(read.err)
	}
	p, err := game.InspectLocalPacket(read.packet)
	if err != nil || p.Command != game.RoomChatNotifyCommand || len(p.Payload) < 6 {
		t.Fatalf("missing points receipt: %+v %v", p, err)
	}
	content, err := simplifiedchinese.GBK.NewDecoder().Bytes(p.Payload[6:])
	if err != nil || string(content) != want || binary.BigEndian.Uint16(p.Payload[:2]) != game.RoomChatSystemSourcePlayerID || binary.BigEndian.Uint16(p.Payload[2:4]) != playerID {
		t.Fatalf("wrong private receipt: %q %x %v", content, p.Payload, err)
	}
}
func TestCompetitivePointsNoticePrivateZeroCapAndDuplicate(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	first, peer1 := competitiveMoneyNoticeSession(t, server, 1000001, 1)
	second, peer2 := competitiveMoneyNoticeSession(t, server, 1000002, 2)
	cases := []struct {
		awarded uint32
		capped  bool
		want    string
	}{
		{120, false, "本局获得积分 +120（当前总积分 12580）。"},
		{30, true, "本局获得积分 +30（当前总积分 12580），超出今日剩余额度的部分未发放。"},
		{0, true, "积分已达到今日获取上限，本局未获得积分。"},
		{0, false, "本局获得积分 +0（当前总积分 12580）。"},
	}
	for i, c := range cases {
		id := uint32(i + 1)
		server.writeCompetitivePointsAnnouncement(first, c.awarded, 12580, c.capped, 1, id)
		server.writeCompetitivePointsAnnouncement(first, 999, 999, true, 1, id)
		server.writeCompetitivePointsAnnouncement(second, 7, 1007, false, 1, id)
		requireCompetitivePointsNotice(t, peer1, 1, c.want)
		requireCompetitivePointsNotice(t, peer2, 2, "本局获得积分 +7（当前总积分 1007）。")
	}
	for _, peer := range []net.Conn{peer1, peer2} {
		peer.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		var extra [1]byte
		if n, err := peer.Read(extra[:]); n != 0 || err == nil {
			t.Fatal("duplicate or cross-player notice")
		}
	}
}
func TestDailyPointCapClippedExcludesDiminishingRate(t *testing.T) {
	rules := DailyPointRules{DailyCap: 100, FullRatePoints: 50, AboveRatePercent: 50}
	for _, c := range []struct {
		earned, requested uint32
		want              bool
	}{{50, 20, false}, {95, 20, true}, {100, 1, true}, {100, 0, false}, {90, 20, false}} {
		if got := dailyPointCapClipped(c.earned, c.requested, rules); got != c.want {
			t.Fatalf("%+v: %v", c, got)
		}
	}
}
func TestCompetitivePointsNoticeAfterGameOverMatchesReceipt(t *testing.T) {
	server, sessions, battle, _, delivery, packet := retryCompetitiveFixture(t)
	wires := retryTimerRecordWires(server, sessions)
	delivery.connection = sessions[0].connection
	handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "points-notice")
	if !handled || !ok {
		t.Fatal("completion failed")
	}
	for i, session := range sessions {
		if !server.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "notice-barrier") {
			t.Fatal("writer failed")
		}
		stream, _ := wires[i].snapshot()
		end, notice, count := -1, -1, 0
		for index, raw := range frameLocalPackets(stream) {
			p, err := game.InspectLocalPacket(raw)
			if err != nil {
				t.Fatal(err)
			}
			if p.Command == game.GameEventNotifyCommand {
				ev, err := game.ParseNotifyGameEventPayload(p.Payload)
				if err == nil && ev.Schema == game.NotifyGameOverEvent {
					end = index
				}
			}
			if p.Command == game.RoomChatNotifyCommand && len(p.Payload) >= 6 {
				content, _ := simplifiedchinese.GBK.NewDecoder().Bytes(p.Payload[6:])
				if strings.HasPrefix(string(content), "本局获得积分") {
					notice = index
					count++
					points, exists := battle.CommittedExperience(session.Profile.PlayerID)
					if !exists || string(content) != competitivePointsMessage(points, session.Profile.GameInfo.Point, false) || binary.BigEndian.Uint16(p.Payload[2:4]) != session.Profile.PlayerID {
						t.Fatalf("not committed private receipt: %q", content)
					}
				}
			}
		}
		if end < 0 || notice <= end || count != 1 {
			t.Fatalf("result=%d notice=%d count=%d", end, notice, count)
		}
	}
}
