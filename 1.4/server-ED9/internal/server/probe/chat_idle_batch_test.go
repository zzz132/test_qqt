package probe

import (
	"bytes"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

type chatIdleWriteCounter struct {
	net.Conn
	writes atomic.Uint32
}

func (connection *chatIdleWriteCounter) Write(data []byte) (int, error) {
	connection.writes.Add(1)
	return connection.Conn.Write(data)
}

func TestChatIdleBatchKeepsFramingAndOneWrite(t *testing.T) {
	for _, scenario := range []string{"legacy_low", "legacy_high", "extended", "unchanged_progress"} {
		t.Run(scenario, func(t *testing.T) {
			raw, client := net.Pipe()
			connection := &chatIdleWriteCounter{Conn: raw}
			t.Cleanup(func() { connection.Close(); client.Close() })
			client.SetReadDeadline(time.Now().Add(3 * time.Second))
			const uin = uint32(1_000_001)
			session := newChatSession(uin, 1, 1, 1, connection, testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, 1, uin))
			server := newChatTestServer(t, map[net.Conn]*connectionSession{connection: session})
			profile := session.Profile
			profile.GameInfo.Point = 123456
			profile.GameInfo.Money = 67890
			profile.GameInfo.ExtPoint = 100
			commands := []uint16{game.RoomChatNotifyCommand}
			if scenario != "legacy_low" {
				profile.GameInfo.ExtPoint = 4_500_097_925
				commands = append(commands, game.PointsRefreshNotifyCommand)
			}
			if scenario == "extended" || scenario == "unchanged_progress" {
				session.adventureStateReady.Store(true)
			}
			if scenario == "extended" {
				commands = append(commands, game.SectionChatNotifyCommand)
			}
			if scenario == "unchanged_progress" {
				session.adventureProgressSent, session.adventureProgressPoints = true, profile.GameInfo.ExtPoint
			}
			now := time.Unix(1_800_000_000, 0)
			read := readChatPackets(client, len(commands))
			server.sendChatIdleRewardBatch(uin, profile.PlayerID, profile, 72, 72, now)
			for _, command := range commands {
				got := <-read
				if got.err != nil {
					t.Fatal(got.err)
				}
				wire, err := game.InspectLocalPacket(got.packet)
				if err != nil || wire.Command != command {
					t.Fatalf("stream framing or order changed: %+v %v", wire, err)
				}
				if command == game.RoomChatNotifyCommand && !bytes.Contains(wire.Payload, gbkChatBytes(t, "您刻苦的思考，使您获得了 72 点经验值和 72 点勇气值")) {
					t.Fatal("award text changed")
				}
				if command == game.PointsRefreshNotifyCommand {
					expected, err := game.BuildLocalPointsRefreshNotification(session.packetTemplate(), game.PointsRefreshNotification{
						UIN: uin, Time: uint32(now.Unix()), GameInfo: profile.GameInfo, Identity: profile.Identity, Honor: profile.Honor, Patterns: profile.PatternPoints})
					if err != nil {
						t.Fatal(err)
					}
					old, err := game.InspectLocalPacket(expected)
					if err != nil || !bytes.Equal(old.Payload, wire.Payload) {
						t.Fatal("committed balances changed")
					}
				}
				if command == game.SectionChatNotifyCommand && !bytes.Contains(wire.Payload, []byte("QQT_ADVENTURE_PROGRESS|1000001|4500097925|")) {
					t.Fatal("full courage truncated")
				}
			}
			if connection.writes.Load() != 1 {
				t.Fatalf("expected one TCP write, got %d", connection.writes.Load())
			}
			if scenario == "extended" && (!session.adventureProgressSent || session.adventureProgressPoints != profile.GameInfo.ExtPoint) {
				t.Fatal("accepted progress was not remembered")
			}
		})
	}
}

func TestChatIdleBatchDoesNotMarkProgressWhenQueueRejects(t *testing.T) {
	raw, client := net.Pipe()
	t.Cleanup(func() { raw.Close(); client.Close() })
	const uin = uint32(1_000_001)
	session := newChatSession(uin, 1, 1, 1, raw, testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, 1, uin))
	server := newChatTestServer(t, map[net.Conn]*connectionSession{raw: session})
	session.adventureStateReady.Store(true)
	server.done = make(chan struct{})
	close(server.done)
	server.sendChatIdleRewardBatch(uin, 1, session.Profile, 9, 9, time.Now())
	if session.adventureProgressSent {
		t.Fatal("rejected batch suppressed a later progress refresh")
	}
}
