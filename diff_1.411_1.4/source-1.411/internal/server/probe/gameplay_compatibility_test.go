package probe

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

func TestGameplayCompatibilityConfigDefaultsToStrict(t *testing.T) {
	var config Config
	if err := json.Unmarshal([]byte(`{}`), &config); err != nil || config.EnableGameplayCompatibilityMode {
		t.Fatalf("omitted compatibility flag changed strict defaults: %+v %v", config, err)
	}
	if err := json.Unmarshal([]byte(`{"enable_gameplay_compatibility_mode":true}`), &config); err != nil || !config.EnableGameplayCompatibilityMode {
		t.Fatalf("explicit compatibility flag not loaded: %+v %v", config, err)
	}
}

// These are real dispatcher and loopback-UDP entry tests. The same assertions
// distinguish the retained strict policy from the operator-selected rollback.
func TestGameplayCompatibilityReliableNativeLifecycle(t *testing.T) {
	catalog := pairRule7Catalog(t)
	for _, compatibility := range []bool{false, true} {
		for _, operation := range []string{"pickup", "push", "death", "relive"} {
			t.Run(fmt.Sprintf("compat_%t/%s", compatibility, operation), func(t *testing.T) {
				f := v2CombatRoom(t, catalog, 1001)
				f.server.config.EnableGameplayCompatibilityMode = compatibility
				var message game.BattleMessageData
				switch operation {
				case "pickup":
					message = adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{PlayerID: 2, ClientTime: 100, ItemID: 1})
				case "push":
					body := make([]byte, 16)
					binary.BigEndian.PutUint16(body, 2)
					body[2] = 1
					message = game.BattleMessageData{DataID: game.RequestPushMapElement, Data: body}
				case "death":
					message = v2CombatMessage(game.NotifyPlayerDieEvent, 3, 0, 100)
				case "relive":
					death := v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 100)
					if _, _, err := f.battle.RecordTimedPlayerDeath(2, death.Data); err != nil {
						t.Fatal(err)
					}
					message = v2Relive(t, 2, 200)
				}
				outcome := f.tcp(t, 1, message, compatibility && operation != "pickup")
				if compatibility && (len(outcome.followUp) != 0 || len(outcome.startFollowUp) != 0) {
					t.Fatal("native reliable mirror manufactured an extra scene notification")
				}
				if compatibility && operation == "relive" {
					f.tcp(t, 1, v2CombatMessage(game.PlayerBeExploded, 2, 0, 300), true)
					f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 301), true)
					statistics, err := f.battle.PlayerStatistics(1)
					if err != nil || statistics.RescueCount != 1 {
						t.Fatalf("respawn was ACKed without restoring real state: %+v %v", statistics, err)
					}
				}
			})
		}
	}
}

func TestGameplayCompatibilityNativeUDPAndOldRoundBoundary(t *testing.T) {
	catalog := pairRule7Catalog(t)
	for _, compatibility := range []bool{false, true} {
		t.Run(fmt.Sprintf("compat_%t", compatibility), func(t *testing.T) {
			f := v2CombatRoom(t, catalog, 1001)
			f.server.config.EnableGameplayCompatibilityMode = compatibility
			// Warm the real sequence anchor with a known current-stage action.
			f.udp(t, 1, v2CombatMessage(game.PlayerBeExploded, 2, 0, 90), 77, true)
			f.udp(t, 1, qqt2AuthorityBomb(t, 1, game.PlayerUseBomb), 77, compatibility)
			unknownLayout := game.BattleMessageData{DataID: uint32(game.PlayerMoveSchema), Data: []byte{1, 2}}
			f.udp(t, 1, unknownLayout, 77, compatibility)
			f.udp(t, 1, v2CombatMessage(game.PlayerBeExploded, 2, 0, 110), 76, false)
		})
	}
}

func TestGameplayCompatibilityFastPickupRejectsSecondaryAwards(t *testing.T) {
	for _, compatibility := range []bool{false, true} {
		t.Run(fmt.Sprintf("compat_%t", compatibility), func(t *testing.T) {
			server, host, peer := newRoomPeerUDPTestServer(t)
			server.config.EnableGameplayCompatibilityMode = compatibility
			server.config.AdventureRewards.ItemPickupScore = 7
			if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
				t.Fatal(err)
			}
			if _, err := server.worldState().StartMatchWithID(host.UIN, 8); err != nil {
				t.Fatal(err)
			}
			host.CurrentGameID, peer.CurrentGameID = 8, 8
			battle := newAdventurePickupTestBattle(t)
			server.battles = map[uint32]*match.AdventureBattle{8: battle}
			message := adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{PlayerID: 2, ClientTime: 100, ItemID: 30058, PosX: 40, PosY: 80})
			packet := adventurePickupTestPackage(2, 8, message)
			wire := encodeAdventurePickupFastTest(t, peer.UIN, host.Profile.PlayerID, packet)
			for range 2 {
				if !server.handleRoomFastPacket(peer, "compat-pickup", wire) {
					t.Fatal("mirror closed current connection")
				}
			}
			wantCount, wantScore := uint32(0), uint32(0)
			wantItems := map[uint32]uint32{}
			assertAdventurePickupTestItems(t, battle, wantItems, wantCount, wantScore)
			peer.transportClosed.Store(true)
			if server.handleRoomFastPacket(peer, "compat-closed", wire) {
				t.Fatal("closed producer retained authority")
			}
		})
	}
}

func TestGameplayCompatibilityInputBudgetObservation(t *testing.T) {
	server := &Server{}
	server.config.RoomPeerInputPacketsPerMinute = 1
	server.config.EnableGameplayCompatibilityMode = true
	var logs bytes.Buffer
	server.logWriter = &logs
	now := time.Now()
	if !server.allowRoomPeerInputPacket(1, 7, 100, now) || !server.allowRoomPeerInputPacket(1, 7, 100, now) {
		t.Fatal("compatibility mode still drops authenticated gameplay by rate")
	}
}

func TestGameplayCompatibilityAcceptedFastDeathKeepsOriginalLife(t *testing.T) {
	f := v2CombatRoom(t, pairRule7Catalog(t), 1001)
	f.server.config.EnableGameplayCompatibilityMode = true
	oldDeath := v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 100)
	// The accepted observing member is neither the victim nor the host.
	f.fast(t, 2, oldDeath, true)
	f.tcp(t, 0, v2CombatMessage(game.NotifyPlayerKilled, 3, 2, 101), true)
	f.tcp(t, 1, v2Relive(t, 2, 200), true)
	f.tcp(t, 2, oldDeath, true)
	f.tcp(t, 1, v2CombatMessage(game.PlayerBeExploded, 2, 0, 300), true)
	f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 301), true)
	statistics, err := f.battle.PlayerStatistics(1)
	if err != nil || statistics.RescueCount != 1 {
		t.Fatalf("accepted old fast observation killed the restored life: %+v %v", statistics, err)
	}
}

func TestGameplayCompatibilityReliableACKAndOuterBoundaries(t *testing.T) {
	for _, boundary := range []string{"current", "closed", "room", "envelope", "body", "unknown_server_actor"} {
		t.Run(boundary, func(t *testing.T) {
			f := v2CombatRoom(t, pairRule7Catalog(t), 1001)
			f.server.config.EnableGameplayCompatibilityMode = true
			// An ACKable pickup result must come from the actual host. Outer
			// identity/shape failures below still exercise this same valid source.
			p := f.players[0]
			message := adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{PlayerID: 2, ClientTime: 100, ItemID: 1})
			if boundary == "unknown_server_actor" {
				body, err := (game.EatBombAction{PlayerID: 99, BombPlayerID: 1, BombRow: 2, BombCol: 3}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				message = game.BattleMessageData{DataID: game.RequestEatBomb, Data: body}
			}
			if boundary == "body" {
				message.Data = message.Data[:1]
			}
			payload, err := game.MarshalGameEventPayload(p.UIN, 42, uint16(message.DataID), message.Data)
			if err != nil {
				t.Fatal(err)
			}
			uin := p.UIN
			if boundary == "envelope" {
				uin++
			}
			wire := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, p.Profile.PlayerID, uin, payload)
			if boundary == "closed" {
				p.transportClosed.Store(true)
			}
			if boundary == "room" {
				p.RoomID++
			}
			p.mu.Lock()
			result := f.server.dispatchTCPMessage(ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTGameEventRelay: true}}, p, "compat-boundary", "local", "remote", wire)
			p.mu.Unlock()
			if boundary == "current" {
				wantACK, _, err := game.BuildLocalGameEventRelay(wire)
				if err != nil {
					t.Fatal(err)
				}
				want, err := game.InspectLocalPacket(wantACK)
				if err != nil {
					t.Fatal(err)
				}
				got, err := game.InspectLocalPacket(result.response)
				if err != nil || got.Command != want.Command || got.Route != want.Route || !bytes.Equal(got.Payload, want.Payload) || len(result.followUp) != 0 || len(result.startFollowUp) != 0 {
					t.Fatalf("native ACK bytes/delivery contract changed: %+v", result)
				}
			} else if len(result.response) != 0 || len(result.followUp) != 0 || len(result.startFollowUp) != 0 {
				t.Fatalf("outer/structural boundary accepted: %+v", result)
			}
		})
	}
}

func TestGameplayCompatibilityQueuedSanctionsCannotCommit(t *testing.T) {
	t.Run("team_steps", func(t *testing.T) {
		server, owner, peer, stage := teamStepParty(t)
		if server.prepareTeamStepBossDeath(owner, game.PlayerDeathEvent{PlayerID: 30104, ClientTime: 200}) == nil {
			t.Fatal("fixture not cut")
		}
		for _, session := range []*connectionSession{owner, peer} {
			if result := server.handleTeamStepCommand(session, nil, stepReportCommand(stage, session, 0, true)); result.result != "qqt_team_steps_recorded" {
				t.Fatal(result.result)
			}
		}
		// A decision already constructed before policy selection must recheck.
		server.config.EnableGameplayCompatibilityMode = true
		server.decideTeamStepStage(stage, false)
		for _, session := range []*connectionSession{owner, peer} {
			profile, err := server.playerStore.Load(t.Context(), session.UIN)
			if err != nil || profile.BanActive(time.Now()) {
				t.Fatalf("queued team penalty reached account: %d %v", session.UIN, err)
			}
		}
	})
	t.Run("clear_hp_sink", func(t *testing.T) {
		server, _, _ := guardTestServer(t)
		server.config.EnableGameplayCompatibilityMode = true
		roster := []game.AdventureCombatSelection{{UIN: 1, PlayerID: 1, SelectedHP: 1}, {UIN: 2, PlayerID: 2, SelectedHP: 1}}
		if err := server.applyAdventureClearBan(7, 77, 77, 1601, 1, 0, roster, "minimum_hp"); err != nil {
			t.Fatal(err)
		}
		for _, uin := range []uint32{1, 2} {
			profile, err := server.playerStore.Load(t.Context(), uin)
			if err != nil || profile.BanActive(time.Now()) {
				t.Fatalf("automatic HP penalty reached account: %d %v", uin, err)
			}
		}
	})
	t.Run("multi_client", func(t *testing.T) {
		server, owner, _, _ := teamStepParty(t)
		server.config.EnableGameplayCompatibilityMode = true
		server.config.MultiClientRules = MultiClientRules{Enabled: true, WarningsBeforeBan: 1, BanBase: 2}
		if text, allowed := server.enforceMultiClientPolicy(owner.remoteAddress, owner.UIN); !allowed {
			t.Fatalf("same-IP behavior still banned: %s", text)
		}
		state, err := server.playerStore.Moderation(t.Context(), owner.UIN)
		if err != nil || state.Warnings != 0 || state.BanCount != 0 || state.BannedUntil != 0 {
			t.Fatalf("compatibility still wrote warnings or ban: %+v %v", state, err)
		}
	})
}

func compatibilityRawUDP(t *testing.T, r *pairStartupChain, payload []byte, sequence uint32, allowed, badIdentity, truncated bool) {
	t.Helper()
	sender, target := r.f.players[0], r.f.players[1]
	uin, playerID := sender.UIN, sender.routingPlayerID()
	if badIdentity {
		uin, playerID = target.UIN, target.routingPlayerID()
	}
	wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: uin, PlayerID: playerID, PacketNumber: sequence}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: target.UIN, PlayerID: target.routingPlayerID()}}, Data: payload}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		wire = wire[:len(wire)-1]
	}
	if _, err := r.mode1[0].WriteToUDP(wire, r.f.listener.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	if err := r.f.listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
	n, remote, err := r.f.listener.ReadFromUDP(buffer)
	if err != nil || !bytes.Equal(buffer[:n], wire) {
		t.Fatalf("real UDP ingress failed: %v", err)
	}
	handled := r.f.server.handleLegacyUDPControl(r.f.listener, "compat-udp", "compat-outer", r.f.listener.LocalAddr().String(), remote, buffer[:n])
	if !handled && !truncated {
		t.Fatal("valid outer frame was not recognized")
	}
	got := r.f.collect(t)
	if !allowed {
		if len(got) != 0 {
			t.Fatalf("bad outer identity/length reached peer: %v", got)
		}
		return
	}
	if len(got) != 1 || len(got[r.mode1[1]]) != 1 {
		t.Fatalf("native packet missing or duplicated: %v log=%s", got, r.log.String())
	}
	packet, err := game.DecodeLegacyUDPControlPacket(got[r.mode1[1]][0])
	if err != nil || packet.Multicast == nil || !bytes.Equal(packet.Multicast.Data, payload) || packet.Header.UIN != sender.UIN {
		t.Fatalf("native ciphertext/ACK/source changed: %v", err)
	}
}

func TestGameplayCompatibilityNativeACKUncoveredAndOuterContracts(t *testing.T) {
	ack, err := qqtea.Encrypt([]byte{0, 77, 0, 1, 0, 1, 0}, []byte("qqt is the best!"))
	if err != nil {
		t.Fatal(err)
	}
	for _, compatibility := range []bool{false, true} {
		for _, preparing := range []bool{false, true} {
			t.Run(fmt.Sprintf("compat_%t/preparing_%t", compatibility, preparing), func(t *testing.T) {
				var r *pairStartupChain
				if preparing {
					r = pairNewStartupChain(t, false)
					for i := 0; i < 2; i++ {
						r.type1(t, i, r.mode1[i], true)
					}
				} else {
					r = pairRule7Room(t, 1001)
				}
				r.f.server.config.EnableGameplayCompatibilityMode = compatibility
				uncovered := pickupAuthorityBatch(t, pickupAuthorityPackage(1, 0x7777, []byte{1, 2, 3}, 5))
				for i, payload := range [][]byte{ack, {1, 2, 3}, uncovered} {
					for range 2 {
						compatibilityRawUDP(t, r, payload, 10+uint32(i), true, false, false)
					}
				}
				compatibilityRawUDP(t, r, ack, 20, false, true, false)
				compatibilityRawUDP(t, r, ack, 21, false, false, true)
				if !preparing {
					unknownLayout, err := qqtea.Encrypt([]byte{1, 77, 0, 0, 0, 1, 0}, []byte("qqt is the best!"))
					if err != nil {
						t.Fatal(err)
					}
					compatibilityRawUDP(t, r, unknownLayout, 22, false, false, false)
				}
			})
		}
	}
}

func TestGameplayCompatibilitySequenceBoundaryKeepsExistingContract(t *testing.T) {
	ack, err := qqtea.Encrypt([]byte{0, 77, 0, 1, 0, 1, 0}, []byte("qqt is the best!"))
	if err != nil {
		t.Fatal(err)
	}
	for _, compatibility := range []bool{false, true} {
		server := &Server{roomPeerUDPSequences: map[uint32]*roomPeerUDPSequence{1000001: {GameID: 77, Active: true, HasOutput: true}}}
		server.config.EnableGameplayCompatibilityMode = compatibility
		if _, _, err := server.inspectRoomPeerUDPSequenceAnchor(1000001, 88, qqt1AnchorBatch(t, 77)); err == nil {
			t.Fatal("fully decoded old-stage batch bypassed original sequence boundary")
		}
		server.roomPeerUDPSequences[1000001].GameID = 0
		if _, ready, err := server.inspectRoomPeerUDPSequenceAnchor(1000001, 88, ack); err != nil || ready {
			t.Fatalf("initial native ACK contract changed: %t %v", ready, err)
		}
	}
}

func TestGameplayCompatibilityRegisteredBossContract(t *testing.T) {
	for _, compatibility := range []bool{false, true} {
		for _, sender := range []uint16{1, 2} {
			for _, skillID := range []uint16{4, 5} {
				t.Run(fmt.Sprintf("compat_%t/sender_%d/skill_%d", compatibility, sender, skillID), func(t *testing.T) {
					server, host, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
					server.config.EnableGameplayCompatibilityMode = compatibility
					if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
						t.Fatal(err)
					}
					if _, err := server.worldState().StartMatchWithID(host.UIN, 8); err != nil {
						t.Fatal(err)
					}
					host.CurrentGameID, peer.CurrentGameID = 8, 8
					battle := newRoomFastBossBattle(t)
					server.competitiveBattles = map[uint32]*match.CompetitiveBattle{8: battle}
					body, err := (game.NPCUseSkillEvent{ObjectID: 2, Time: 1000, SkillID: skillID}).MarshalNetworkBinary()
					if err != nil {
						t.Fatal(err)
					}
					packet := adventurePickupTestPackage(30001, 8, game.BattleMessageData{DataID: game.NotifyNPCUseSkill, Data: body})
					allowed := sender == 1 && skillID == 4
					if err := server.validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, sender, 8, battle, nil); (err == nil) != allowed {
						t.Fatalf("fast Boss contract changed: %v", err)
					}
					batch := game.GameplayBatch{GameID: 8, Entries: []game.GameplayBatchEntry{{Index: 1, Package: packet}}}
					if err := server.validateNativeActorRelayBatch(batch, sender, 7, 8); (err == nil) != allowed {
						t.Fatalf("Type2 Boss contract changed: %v", err)
					}
					session := host
					if sender == 2 {
						session = peer
					}
					if err := server.requireNativeNPCEventAuthority(session, 2, skillID, "compat-boss"); (err == nil) != allowed {
						t.Fatalf("reliable Boss contract changed: %v", err)
					}
				})
			}
		}
	}
}

func TestGameplayCompatibilityPreparedInventoryKeepsAccountAuthority(t *testing.T) {
	for _, compatibility := range []bool{false, true} {
		for _, from := range []int{0, 1, 2} {
			t.Run(fmt.Sprintf("compat_%t/from_%d", compatibility, from+1), func(t *testing.T) {
				server, sessions, _, _ := adventurePenaltyParty(t, 3)
				server.config.EnableGameplayCompatibilityMode = compatibility
				target := sessions[2]
				item := game.NewPermanentItemInfo(game.LargeStaminaPotionItemID, 3)
				item.ItemStatus = game.ItemStatusActive
				target.Profile.Inventory = []game.ItemInfo{item}
				if err := server.playerStore.Save(t.Context(), target.UIN, target.Profile); err != nil {
					t.Fatal(err)
				}
				body, err := (game.PreparedUsePropEvent{PlayerID: target.Profile.PlayerID, ItemID: game.LargeStaminaPotionItemID}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				templatePayload, err := game.MarshalGameEventPayload(target.UIN, 1, game.RequestPreparedUseProp, body)
				if err != nil {
					t.Fatal(err)
				}
				target.notePacket(testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, target.Profile.PlayerID, target.UIN, templatePayload))
				result := sendReliableBossRuleEvent(t, server, sessions[from], 1, game.RequestPreparedUseProp, body)
				allowed := from == 0 || from == 2
				if (len(result.response) != 0) != allowed || (len(result.followUp) != 0) != allowed {
					t.Fatalf("persistent inventory authority/necessary notify changed: %+v", result)
				}
				stored, found, err := server.playerStore.InventoryItem(t.Context(), target.UIN, game.LargeStaminaPotionItemID)
				want := uint32(3)
				if allowed {
					want = 2
				}
				if err != nil || !found || stored.NumOfItem != want {
					t.Fatalf("another account's inventory was consumed: %+v want=%d %v", stored, want, err)
				}
			})
		}
	}
}
