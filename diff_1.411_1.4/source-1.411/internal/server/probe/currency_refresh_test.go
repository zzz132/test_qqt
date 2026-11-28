package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

func committedCurrencyFixture(t *testing.T) (*Server, *connectionSession, net.Conn) {
	t.Helper()
	server, session, _ := sugarCacheFixture(t)
	for conn := range server.liveSessions {
		conn.Close()
	}
	left, right := net.Pipe()
	session.connection = left
	session.connectionID = "currency-refresh-test"
	session.notePacket(taskPacketForTest(t, game.TaskActionCommand, session.UIN, 2, 2))
	server.liveSessions = map[net.Conn]*connectionSession{left: session}
	if _, err := server.players(); err != nil {
		t.Fatal(err)
	}
	cleanupTestTCPSenders(t, server)
	t.Cleanup(func() { right.Close(); left.Close() })
	if err := right.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return server, session, right
}

func TestCommittedCurrencySettlementReconcilesLatestProfile(t *testing.T) {
	for _, category := range []string{"competitive", "adventure"} {
		for _, unchanged := range []bool{false, true} {
			t.Run(category+map[bool]string{false: "_award", true: "_zero_award"}[unchanged], func(t *testing.T) {
				server, session, peer := committedCurrencyFixture(t)
				players, _ := server.players()
				// The notice belongs to an older reward. A newer reward and purchase
				// finish while the primary actor holds its session mutex.
				session.Profile.PlayerID = 7
				session.Profile.GameInfo.RoleID = 9
				session.RoomID, session.CurrentGameID, session.CurrentMapID = 66, 987, 1602
				beforeSession := clonePlayerProfile(session.Profile)
				pending := clonePlayerProfile(session.Profile)
				session.pendingProfile.Store(&pending)
				session.mu.Lock()
				after := uint32(725)
				if unchanged {
					after = 625
				}
				server.writeSettlementMoneyNotification(session, 625, after, 66, 987, category)
				latest, err := players.UpdateProfile(context.Background(), session.UIN, func(profile *game.PlayerProfile) error {
					profile.GameInfo.Money = 625 + 600 - 150
					profile.GameInfo.Point, profile.GameInfo.ExtPoint = 8900, 4_500_000_001
					profile.GameInfo.WinNum, profile.GameInfo.ExtWinNum = 22, 33
					profile.GameInfo.PetID, profile.GameInfo.OrgID = 44, 55
					profile.Honor = 77
					profile.PatternPoints = []game.PatternPoint{{GameMode: game.PatternGameModeMatch, PatternPoint: 211, PatternLevel: 2, LevelValue: 2000}}
					return nil
				})
				session.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				count := 2
				if unchanged {
					count = 1
				}
				reads := readChatPackets(peer, count)
				if !unchanged {
					read := <-reads
					if read.err != nil {
						t.Fatal(read.err)
					}
					legacy, err := game.InspectLocalPacket(read.packet)
					if err != nil || legacy.Command != game.GameMoneyNotifyCommand {
						t.Fatalf("legacy compatibility lost: %v", err)
					}
				}
				read := <-reads
				if read.err != nil {
					t.Fatal(read.err)
				}
				packet, err := game.InspectLocalPacket(read.packet)
				if err != nil || packet.Command != game.PointsRefreshNotifyCommand || len(packet.Payload) < 60 {
					t.Fatalf("missing native balance refresh: %+v %v", packet, err)
				}
				view, err := server.effectivePublicProfile(context.Background(), session.UIN, latest, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				want, err := (game.PointsRefreshNotification{UIN: session.UIN, Time: binary.BigEndian.Uint32(packet.Payload[4:8]), GameInfo: view.GameInfo, Identity: view.Identity, Honor: view.Honor, Patterns: view.PatternPoints}).MarshalNetworkBinary()
				if err != nil || !bytes.Equal(want, packet.Payload) {
					t.Fatalf("stale/truncated profile: got=%x want=%x err=%v", packet.Payload, want, err)
				}
				session.mu.Lock()
				preserved := reflect.DeepEqual(session.Profile, beforeSession) && session.pendingProfile.Load() == &pending && session.RoomID == 66 && session.CurrentGameID == 987 && session.CurrentMapID == 1602
				session.mu.Unlock()
				if !preserved {
					t.Fatal("refresh changed live battle/profile/pending state")
				}
				stored, err := server.playerStore.Load(context.Background(), session.UIN)
				if err != nil || stored.GameInfo.Money != 1075 || stored.GameInfo.ExtPoint != 4_500_000_001 {
					t.Fatalf("refresh changed account: %+v %v", stored.GameInfo, err)
				}
			})
		}
	}
}

func TestCommittedCurrencyRefreshSkipsClosedOrReboundConnection(t *testing.T) {
	for _, state := range []string{"closed", "kicked", "rebound", "no_template"} {
		t.Run(state, func(t *testing.T) {
			server, session, _ := committedCurrencyFixture(t)
			uin := session.UIN
			switch state {
			case "closed":
				session.transportClosed.Store(true)
			case "kicked":
				session.moderationKicked.Store(true)
			case "rebound":
				session.liveUIN.Store(uin + 1)
			case "no_template":
				session = &connectionSession{UIN: uin, connection: session.connection}
				session.liveUIN.Store(uin)
				server.liveSessions[session.connection] = session
			}
			server.sendCommittedCurrencyRefresh(uin)
			if len(server.tcpSenders) != 0 {
				t.Fatal("invalid connection was sent account data")
			}
		})
	}
}

func TestCommittedCurrencyRefreshReadFailureNeverUsesStaleSession(t *testing.T) {
	server, session, _ := committedCurrencyFixture(t)
	repository := &adventureRewardNotificationRepository{err: errors.New("read unavailable")}
	players, err := application.NewPlayerService(repository, nil)
	if err != nil {
		t.Fatal(err)
	}
	server.playerService = players
	server.sendCommittedCurrencyRefresh(session.UIN)
	if len(server.tcpSenders) != 0 {
		t.Fatal("failed read fell back to stale session balance")
	}
	if len(repository.loaded) != 1 || repository.loaded[0] != session.UIN {
		t.Fatalf("read unexpected account: %v", repository.loaded)
	}
}
