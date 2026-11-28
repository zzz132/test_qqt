package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"qqtang/internal/protocol/game"
)

func nightMachineMessage(schema uint32, target uint16, count int) game.BattleMessageData {
	body := make([]byte, 7+count*7)
	binary.BigEndian.PutUint16(body, target)
	binary.BigEndian.PutUint32(body[2:], 1000)
	body[6] = byte(count)
	for i := 0; i < count; i++ {
		at := 7 + i*7
		binary.BigEndian.PutUint32(body[at:], uint32(i+1))
		body[at+4] = 255
		body[at+5] = 12
		body[at+6] = 14
	}
	return game.BattleMessageData{DataID: schema, Data: body, Sequence: 1, Time: 1000, GameTime: 1000}
}
func TestNightMachineKnownProducerAcrossTransports(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, schema := range []uint32{game.NotifyMachineFree, game.NotifyMachineAngry, game.NotifyMachineGrace, game.NotifyMachineCool, game.NotifyMachineMove} {
		maximum := 10
		if schema == game.NotifyMachineAngry || schema == game.NotifyMachineCool {
			maximum = 1
		}
		if schema == game.NotifyMachineGrace {
			maximum = 9
		}
		for _, tc := range []struct {
			name                      string
			sender, target            uint16
			mapID                     uint32
			count                     int
			missing, truncated, allow bool
		}{
			{"host_self_empty", 1, 1, 1301, 0, false, false, true},
			{"host_peer_max", 1, 2, 1301, maximum, false, false, true},
			{"peer_self", 2, 2, 1301, 1, false, false, false},
			{"peer_other", 2, 1, 1301, 1, false, false, false},
			{"unknown_target", 1, 65535, 1301, 1, false, false, false},
			{"wrong_box_rule", 1, 2, 1401, 1, false, false, false},
			{"missing_catalog", 1, 2, 1301, 1, true, false, false},
			{"over_array_max", 1, 2, 1301, maximum + 1, false, false, false},
			{"truncated_array", 1, 2, 1301, 1, false, true, false},
		} {
			for _, channel := range []string{"TCP", "fast", "UDP"} {
				t.Run(fmt.Sprintf("%x/%s/%s", schema, tc.name, channel), func(t *testing.T) {
					server, host, peer, _ := qqt2RuleTestRoom(t, catalog, tc.mapID)
					if tc.missing {
						server.mapCatalog = nil
					}
					sender, recipient := host, peer
					if tc.sender == 2 {
						sender, recipient = peer, host
					}
					message := nightMachineMessage(schema, tc.target, tc.count)
					if tc.truncated {
						message.Data = message.Data[:len(message.Data)-1]
					}
					packet := adventurePickupTestPackage(tc.sender, 77, message)
					switch channel {
					case "TCP":
						result := qqt2RuleTCP(t, server, sender, message)
						if (len(result.response) > 0) != tc.allow {
							t.Fatalf("allow=%t result=%+v", tc.allow, result)
						}
					case "fast":
						var log bytes.Buffer
						server.config.LogLevel = "debug"
						server.logWriter = &log
						wire := encodeAdventurePickupFastTest(t, sender.UIN, recipient.Profile.PlayerID, packet)
						for range 2 {
							log.Reset()
							if !server.handleRoomFastPacket(sender, "machine-test", wire) {
								t.Fatal("closed connection")
							}
							if bytes.Contains(log.Bytes(), []byte("room_fast_gameplay_accounted")) != tc.allow {
								t.Fatalf("allow=%t log=%s", tc.allow, log.String())
							}
						}
					case "UDP":
						qqt2RuleUDP(t, server, sender, recipient, packet, tc.allow)
					}
				})
			}
		}
	}
}

func TestNightMachineFrozenMapAndOpaqueCompatibility(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, schema := range []uint32{game.NotifyMachineFree, game.NotifyMachineAngry, game.NotifyMachineGrace, game.NotifyMachineCool, game.NotifyMachineMove} {
		for _, opaque := range []bool{false, true} {
			for _, channel := range []string{"fast", "UDP"} {
				t.Run(fmt.Sprintf("%x/opaque_%t/%s", schema, opaque, channel), func(t *testing.T) {
					server, host, peer, _ := qqt2RuleTestRoom(t, catalog, 1301)
					// TCP projection is deliberately stale; the live battle remains machine.
					host.CurrentMapID = 1401
					message := nightMachineMessage(schema, 2, 1)
					sender, recipient := host, peer
					if opaque {
						message.DataID |= 0x1000000
						message.Data = []byte{255}
						sender, recipient = peer, host
					}
					packet := adventurePickupTestPackage(sender.Profile.PlayerID, 77, message)
					if channel == "UDP" {
						qqt2RuleUDP(t, server, sender, recipient, packet, true)
						return
					}
					var log bytes.Buffer
					server.config.LogLevel = "debug"
					server.logWriter = &log
					if !server.handleRoomFastPacket(sender, "machine-compat", encodeAdventurePickupFastTest(t, sender.UIN, recipient.Profile.PlayerID, packet)) || !bytes.Contains(log.Bytes(), []byte("room_fast_gameplay_accounted")) {
						t.Fatalf("compatible event rejected: %s", log.String())
					}
				})
			}
		}
	}
}
