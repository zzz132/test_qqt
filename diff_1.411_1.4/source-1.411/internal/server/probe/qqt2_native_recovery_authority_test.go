package probe

import (
	"bytes"
	"testing"

	"qqtang/internal/protocol/game"
)

// Type-2 must use the same avatar producer rule as the fast path, before
// any ciphertext is forwarded. These sockets never connect to a game client.
func TestQQT2NativeRecoveryAuthorityAcrossTransports(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, tc := range []struct {
		name                   string
		sender, author, target uint16
		allow                  bool
	}{
		{"host_recovers_peer", 1, 1, 2, true},
		{"host_recovers_native_npc", 1, 1, 30001, true},
		{"native_npc_proxy", 1, 30001, 30001, true},
		{"secondary_cannot_recover_host", 2, 2, 1, false},
		{"secondary_cannot_recover_self", 2, 2, 2, false},
		{"host_unknown_target", 1, 1, 65535, false},
	} {
		for _, channel := range []string{"fast", "UDP"} {
			t.Run(tc.name+"/"+channel, func(t *testing.T) {
				server, host, peer, _ := qqt2RuleTestRoom(t, catalog, 1401)
				sender, destination := host, peer
				if tc.sender == 2 {
					sender, destination = peer, host
				}
				body, err := (game.AvatarRecoveryEvent{PlayerID: tc.target, Time: 1000, PosX: 65535, PosY: 65535}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				message := game.BattleMessageData{DataID: game.NotifyRecoverAvatar, Data: body, Sequence: 1, Time: 1000, GameTime: 1000}
				packet := adventurePickupTestPackage(tc.author, 77, message)
				if channel == "UDP" {
					qqt2RuleUDP(t, server, sender, destination, packet, tc.allow)
					return
				}
				var log bytes.Buffer
				server.config.LogLevel = "debug"
				server.logWriter = &log
				wire := encodeAdventurePickupFastTest(t, sender.UIN, destination.Profile.PlayerID, packet)
				if !server.handleRoomFastPacket(sender, "recovery-guard-test", wire) {
					t.Fatal("handler closed connection")
				}
				if bytes.Contains(log.Bytes(), []byte("room_fast_gameplay_accounted")) != tc.allow {
					t.Fatalf("allow=%v log=%s", tc.allow, log.Bytes())
				}
			})
		}
	}
}
