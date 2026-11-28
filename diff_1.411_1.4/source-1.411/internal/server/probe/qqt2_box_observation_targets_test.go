package probe

import (
	"encoding/binary"
	"fmt"
	"testing"

	"qqtang/internal/protocol/game"
)

// Registered targets are identity checks only, not collision or damage proof.
func TestNightInputBoxObservationTargets(t *testing.T) {
	for _, schema := range []uint32{game.NotifyPlayerKnocked, game.NotifyPlayerTrapped} {
		for _, senderID := range []uint16{1, 2} {
			for _, targetID := range []uint16{1, 2, 30001, 999, 65535} {
				for _, boundary := range []string{"fast", "udp"} {
					t.Run(fmt.Sprintf("%x/sender_%d/target_%d/%s", schema, senderID, targetID, boundary), func(t *testing.T) {
						server, host, peer, battle := qqt2RuleTestRoom(t, nil, 1401)
						sender, recipient := host, peer
						if senderID == 2 {
							sender, recipient = peer, host
						}
						size := 6
						if schema == game.NotifyPlayerKnocked {
							size = 11
						}
						body := make([]byte, size)
						binary.BigEndian.PutUint16(body, targetID)
						binary.BigEndian.PutUint32(body[2:], 1000)
						if size == 11 {
							binary.BigEndian.PutUint16(body[6:], 65535)
							binary.BigEndian.PutUint16(body[8:], 65535)
						}
						message := game.BattleMessageData{DataID: schema, Data: body, Sequence: 1, Time: 1000, GameTime: 1000}
						packet := game.GameplayDataPackage{PlayerID: senderID, GameID: 77, Messages: []game.BattleMessageData{message}, MessageIndexes: []uint32{1}}
						allow := targetID == 1 || targetID == 2 || targetID == 30001
						if boundary == "udp" {
							qqt2RuleUDP(t, server, sender, recipient, packet, allow)
							return
						}
						err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, senderID, 77, battle, nil)
						if (err == nil) != allow {
							t.Fatalf("allow=%t err=%v", allow, err)
						}
					})
				}
			}
		}
	}
}

func TestNightInputBoxObservationNativeProxy(t *testing.T) {
	server, host, peer, battle := qqt2RuleTestRoom(t, nil, 1401)
	body := make([]byte, 11)
	binary.BigEndian.PutUint16(body, 30001)
	binary.BigEndian.PutUint32(body[2:], 1000)
	message := game.BattleMessageData{DataID: game.NotifyPlayerKnocked, Data: body, Sequence: 1, Time: 1000, GameTime: 1000}
	packet := game.GameplayDataPackage{PlayerID: 30001, GameID: 77, Messages: []game.BattleMessageData{message}, MessageIndexes: []uint32{1}}
	if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, 1, 77, battle, nil); err != nil {
		t.Fatal(err)
	}
	qqt2RuleUDP(t, server, host, peer, packet, true)
}
