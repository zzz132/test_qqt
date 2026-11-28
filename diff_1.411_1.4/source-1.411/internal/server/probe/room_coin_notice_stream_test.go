package probe

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestRoomCoinNoticeEveryConnectionReceivesItsCommittedRosterOnce(t *testing.T) {
	server, members, _, db, delivery, terminal := retryCompetitiveFixtureWithRule(t,
		match.CompetitiveRuleConfig{TeamCoinsDirect: true, TeamCoinPool: 300}, 4)
	names := []string{"甲", "B|2", "C:3", "D"}
	for i, player := range members {
		player.Profile.Nickname = names[i]
		player.Profile.GameInfo.Money = 100
		if i == 3 {
			player.Profile.GameInfo.Money = game.MaxGameMoney
		}
		if err := server.playerStore.Save(t.Context(), player.UIN, player.Profile); err != nil {
			t.Fatal(err)
		}
	}
	wires := retryTimerRecordWires(server, members)
	delivery.connection = members[0].connection
	for attempt := 0; attempt < 2; attempt++ {
		handled, ok := server.deliverCompletedRoomGameOver(delivery, terminal, "roster-transport-test")
		if attempt == 0 && (!handled || !ok) {
			t.Fatal("original settlement failed")
		}
		server.competitiveCompletionWG.Wait()
		waitRoomCoinPublications(server)
	}
	for i, player := range members {
		var credited uint32
		if err := db.QueryRow("SELECT direct_awarded FROM match_money_receipts WHERE uin=?", player.UIN).Scan(&credited); err != nil {
			t.Fatal(err)
		}
		if (i < 3 && credited != 150) || (i == 3 && credited != 0) {
			t.Fatalf("slot %d credited %d", i+1, credited)
		}
		want := fmt.Sprintf("QQT_EVENT|%d|ROOM_COINS|%d|77|150:bcd7|150:427c32|150:433a33|0:44", player.UIN, player.RoomID)
		count := 0
		for _, packet := range matchStartDeliveredPackets(t, server, player, wires[i]) {
			body := packet.Payload
			if packet.Command != game.SectionChatNotifyCommand || len(body) < 6 {
				continue
			}
			end := 6 + int(binary.BigEndian.Uint16(body[4:6]))
			if end > len(body) {
				t.Fatal("truncated section notice")
			}
			message := string(body[6:end])
			if !strings.Contains(message, "|ROOM_COINS|") {
				continue
			}
			count++
			if message != want || len(body) < end+8 || binary.BigEndian.Uint32(body[end:]) != 0 ||
				binary.BigEndian.Uint32(body[end+4:]) != game.SectionChatSmallBugleIdentity {
				t.Fatalf("slot %d received an unexpected roster or sender: %q", i+1, message)
			}
		}
		if count != 1 {
			t.Fatalf("slot %d received %d settlement summaries", i+1, count)
		}
	}
}
