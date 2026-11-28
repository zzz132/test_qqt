package probe

import (
	"context"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/protocol/game"
)

func TestContestPersonalRecordV2KeepsOwnerSeparateFromViewedPlayer(t *testing.T) {
	server, _ := personalContestFixture(t)
	now := time.Now()
	owner := bestProtocolResult(t, server, 1000001, 1, contests.Speedrun, 1649, 60000, 0, true, now)
	faster := bestProtocolResult(t, server, owner.UIN, 2, contests.Speedrun, 1649, 30000, 0, false, now.Add(24*time.Hour))
	peer := bestProtocolResult(t, server, 1000002, 1, contests.Speedrun, 1649, 90000, 0, false, now)
	session := bestProtocolSession(owner.UIN)
	args := []string{"events", "list2", "history", "speedrun", "1649", "0", "peer_best", "1000002"}
	frames := bestProtocolFrames(t, server.executeContestCommand(session, args), owner.UIN, "history", "speedrun", "1649", "0", "peer_best")
	self, target := frames["MYRECORD2"], frames["TARGETRECORD2"]
	if len(self) != 1 || len(self[0]) != 28 || self[0][8] != "saved" || self[0][10] != faster.ID || self[0][11] != "1000001" || self[0][9] != "0" {
		t.Fatalf("saved personal performance was replaced by a peer or qualified rank: %v", self)
	}
	if len(target) != 1 || len(target[0]) != 29 || target[0][8] != "1000002" || target[0][9] != "saved" || target[0][11] != peer.ID || target[0][12] != "1000002" {
		t.Fatalf("target record did not stay separately tagged: %v", target)
	}
	if frames["MYBEST2"][0][10] != owner.ID {
		t.Fatal("personal record changed the existing official best")
	}
}

func TestContestPersonalRecordV2MissingArchiveAndReadErrors(t *testing.T) {
	server, _ := personalContestFixture(t)
	result := bestProtocolResult(t, server, 1000001, 1, contests.Speedrun, 1649, 60000, 0, false, time.Now())
	// Missing replay evidence must not erase the saved-performance frame.
	request := contestListRequest{Source: "best", Kind: result.Kind, MapID: result.MapID, Token: "record_read"}
	messages := server.contestPersonalRecordMessages(t.Context(), result.UIN, request)
	frames := bestProtocolFrames(t, messages, result.UIN, "best", "speedrun", "1649", "0", "record_read")
	if row := frames["MYRECORD2"]; len(row) != 1 || row[0][10] != result.ID || row[0][9] != "0" {
		t.Fatalf("missing archive hid or ranked the saved record: %v", messages)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	frames = bestProtocolFrames(t, server.contestPersonalRecordMessages(ctx, result.UIN, request), result.UIN, "best", "speedrun", "1649", "0", "record_read")
	if len(frames["RECORDERR2"]) != 1 || len(frames["MYRECORD2"]) != 0 {
		t.Fatal("record query error was advertised as no personal result")
	}
}

func TestContestPersonalRecordV2DamageKeepsUint64AndRetailEnvelope(t *testing.T) {
	server, _ := personalContestFixture(t)
	result := bestProtocolResult(t, server, 1000001, 1, contests.Damage, 1650, 300000, ^uint64(0), false, time.Now())
	request := contestListRequest{Source: "history", Kind: result.Kind, MapID: result.MapID, Target: result.UIN, Token: strings.Repeat("t", 32)}
	messages := server.contestPersonalRecordMessages(t.Context(), result.UIN, request)
	frames := bestProtocolFrames(t, messages, result.UIN, "history", "damage", "1650", "0", request.Token)
	if frames["MYRECORD2"][0][16] != "18446744073709551615" || len(frames["TARGETRECORD2"]) != 0 {
		t.Fatal("personal damage overflowed or self-history generated a peer frame")
	}
	template := taskPacketForTest(t, game.TaskActionCommand, result.UIN, 2, 2)
	for _, message := range messages {
		if _, err := game.BuildLocalRawSectionChatNotification(template, message); err != nil {
			t.Fatalf("personal record cannot use the existing retail notification: %v", err)
		}
	}
}
