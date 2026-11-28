package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestAdventurePenaltySilentlyRefreshesBalancesWithoutPlayerNotice(t *testing.T) {
	for _, roomID := range []uint16{0, 7} {
		for _, legacy := range []bool{false, true} {
			t.Run(fmt.Sprintf("room_%d_legacy_%t", roomID, legacy), func(t *testing.T) {
				serverEnd, clientEnd := net.Pipe()
				defer serverEnd.Close()
				defer clientEnd.Close()
				profile := game.DefaultPlayerProfile()
				profile.PlayerID = 1
				profile.GameInfo.ExtPoint = -1200
				session := &connectionSession{UIN: 1000001, Profile: profile, RoomID: roomID, connection: serverEnd}
				session.adventureStateReady.Store(true)
				session.notePacket(testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, roomID, session.UIN, nil))
				server := &Server{logWriter: io.Discard}
				reward := persistence.AdventureReward{UIN: session.UIN, GameID: 77, Final: true, Won: true, ClearTimeViolated: !legacy, ExperienceMultiplier: 10, DeductedExperience: 1500}
				if legacy {
					reward.ExperienceMultiplier, reward.CourageMultiplier = 0, 100
				}
				clientEnd.SetReadDeadline(time.Now().Add(2 * time.Second))
				reads := readChatPackets(clientEnd, 2)
				server.writeAdventureRewardNotifications(session, &reward, roomID, 77)
				first, second := <-reads, <-reads
				if first.err != nil || second.err != nil {
					t.Fatal(first.err, second.err)
				}
				refresh, err := game.InspectLocalPacket(first.packet)
				if err != nil || refresh.Command != game.PointsRefreshNotifyCommand {
					t.Fatal("missing balance synchronization", err)
				}
				want, err := (game.PointsRefreshNotification{UIN: session.UIN, Time: binary.BigEndian.Uint32(refresh.Payload[4:8]), GameInfo: profile.GameInfo, Identity: profile.Identity, Honor: profile.Honor, Patterns: profile.PatternPoints}).MarshalNetworkBinary()
				if err != nil || string(refresh.Payload) != string(want) {
					t.Fatal("balance refresh changed", err)
				}
				progress, err := game.InspectLocalPacket(second.packet)
				if err != nil || progress.Command != game.SectionChatNotifyCommand {
					t.Fatal("missing precise courage state", err)
				}
				clientEnd.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
				var extra [1]byte
				if n, err := clientEnd.Read(extra[:]); n != 0 || err == nil {
					t.Fatal("penalized player received an extra notification", n, err)
				} else if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
					t.Fatal(err)
				}
			})
		}
	}
}
