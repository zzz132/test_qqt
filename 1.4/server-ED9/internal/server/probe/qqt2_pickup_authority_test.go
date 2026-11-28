package probe

// Ordinary competitive Go ingress + real loopback UDP. Native code is read
// statically, never executed. No DB, reward settlement or Boss/adventure run.
// Depends on committed qqt2_pair_startup_test.go and qqt2_machine_skill_test.go.
import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

func pickupAuthorityBody(t *testing.T, player uint16, item uint32) []byte {
	t.Helper()
	b, err := (game.PlayerItemEvent{PlayerID: player, ClientTime: 900, ItemID: item, PosX: 60, PosY: 100}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func pickupAuthorityPackage(author uint16, schema uint32, body []byte, index uint32) game.GameplayDataPackage {
	return game.GameplayDataPackage{PlayerID: author, GameID: 77, Time: 900, MessageIndexes: []uint32{index},
		Messages: []game.BattleMessageData{{DataID: schema, Data: body, Sequence: index, Time: 900, GameTime: 900}}}
}

func pickupAuthorityBatch(t *testing.T, pkg game.GameplayDataPackage) []byte {
	t.Helper()
	wire, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: pkg.GameID,
		AckFirstIndex: 1, AckLastIndex: 5, AckMask: 0x93,
		Entries: []game.GameplayBatchEntry{{Index: uint16(pkg.MessageIndexes[0]), Package: pkg}}})
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func pickupAuthorityUDP(t *testing.T, r *pairStartupChain, from int, pkg game.GameplayDataPackage, allow bool) {
	t.Helper()
	sender, target := r.f.players[from], r.f.players[1-from]
	payload := pickupAuthorityBatch(t, pkg)
	wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2,
		UIN: sender.UIN, PlayerID: sender.routingPlayerID(), PacketNumber: 20 + pkg.MessageIndexes[0]},
		Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: target.UIN, PlayerID: target.routingPlayerID()}}, Data: payload}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		r.f.dispatch(t, r.mode1[from], wire)
		got := r.f.collect(t)
		if !allow {
			if len(got) != 0 {
				t.Fatalf("rejected FAD reached actual UDP peer: attempt=%d payloadSHA=%x from=%d author=%d log=%s", attempt, sha256.Sum256(payload), sender.Profile.PlayerID, pkg.PlayerID, r.log.String())
			}
			continue
		}
		if len(got) != 1 || len(got[r.mode1[1-from]]) != 1 {
			t.Fatalf("legal pickup missing: attempt=%d got=%v log=%s", attempt, got, r.log.String())
		}
		decoded, err := game.DecodeLegacyUDPControlPacket(got[r.mode1[1-from]][0])
		if err != nil || decoded.Multicast == nil || !bytes.Equal(decoded.Multicast.Data, payload) || decoded.Header.UIN != sender.UIN {
			t.Fatalf("native bytes, ACK fields or source identity changed: %v", err)
		}
	}
	t.Logf("real UDP: allow=%t source=%s sink=%s author=%d entry=%d copies=2 payloadSHA=%x", allow, r.mode1[from].LocalAddr(), r.mode1[1-from].LocalAddr(), pkg.PlayerID, pkg.MessageIndexes[0], sha256.Sum256(payload))
}

func pickupAuthorityFast(t *testing.T, r *pairStartupChain, from int, pkg game.GameplayDataPackage, allow bool, messages int) {
	t.Helper()
	plain := make([]byte, 14)
	binary.BigEndian.PutUint16(plain[6:], 1)
	binary.BigEndian.PutUint16(plain[8:], 1)
	binary.BigEndian.PutUint16(plain[10:], 0xffff)
	binary.BigEndian.PutUint16(plain[12:], 1)
	compact, err := pkg.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	plain = append(plain, 1)
	plain = binary.BigEndian.AppendUint32(plain, 100)
	plain = binary.BigEndian.AppendUint32(plain, 0)
	plain = binary.BigEndian.AppendUint16(plain, uint16(len(compact)))
	plain = append(plain, compact...)
	cipher, err := qqtea.EncryptWithReader(plain, directory.LocalKey, bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	wire := make([]byte, 23)
	binary.BigEndian.PutUint32(wire, uint32(23+len(cipher)))
	binary.BigEndian.PutUint16(wire[8:], 1)
	binary.BigEndian.PutUint16(wire[10:], 0xffff)
	binary.BigEndian.PutUint32(wire[12:], r.f.players[from].UIN)
	wire[16], wire[17] = 1, 5
	binary.BigEndian.PutUint16(wire[18:], 0x0065)
	wire[20] = 1
	binary.BigEndian.PutUint16(wire[21:], r.f.players[1-from].Profile.PlayerID)
	wire = append(wire, cipher...)
	r.log.Reset()
	if !r.f.server.handleRoomFastPacket(r.f.players[from], "pickup-authority-followup", wire) {
		t.Fatal("mirror disconnected current producer")
	}
	log := r.log.String()
	if allow {
		want := fmt.Sprintf("packages_1_messages_%d", messages)
		if messages == 0 {
			want = "packages_0_messages_0"
		}
		if !strings.Contains(log, "room_fast_gameplay_accounted") || strings.Contains(log, "rejected") || !strings.Contains(log, want) {
			t.Fatalf("legal mirror not accounted: want=%s log=%s", want, log)
		}
	} else if !strings.Contains(log, "rejected") || strings.Contains(log, "room_fast_gameplay_accounted") {
		t.Fatalf("unauthorized mirror accepted: %s", log)
	}
	if len(r.f.collect(t)) != 0 {
		t.Fatal("audit mirror unexpectedly added a scene delivery")
	}
}

func TestPickupAuthorityFollowupLegalNative(t *testing.T) {
	for _, mapID := range []uint32{13, 819, 1001, 1302, 1401} {
		for _, tc := range []struct {
			name   string
			from   int
			schema uint32
			target uint16
			item   uint32
		}{
			{"peer_self_request", 1, game.RequestGetItem, 2, 1},
			{"host_self_notify", 0, game.NotifyPlayerGetItem, 1, 1},
			{"host_other_notify", 0, game.NotifyPlayerGetItem, 2, 1},
			{"host_cascade_other_request", 0, game.RequestGetItem, 2, 110},
			{"host_FFFF_cleanup", 0, game.NotifyPlayerGetItem, 0xffff, 21},
			{"host_map_object_notify", 0, game.NotifyPlayerGetItem, 2, 21001},
		} {
			t.Run(fmt.Sprintf("map%d_%s", mapID, tc.name), func(t *testing.T) {
				r := pairRule7Room(t, mapID)
				r.f.server.config.LogLevel = "debug"
				body := pickupAuthorityBody(t, tc.target, tc.item)
				if tc.name == "host_cascade_other_request" {
					binary.BigEndian.PutUint32(body[2:], 1_000_900)
				}
				pkg := pickupAuthorityPackage(uint16(tc.from+1), tc.schema, body, 3)
				pickupAuthorityUDP(t, r, tc.from, pkg, true)
				messages := 1
				if tc.name == "host_cascade_other_request" {
					messages = 0
				}
				pickupAuthorityFast(t, r, tc.from, pkg, true, messages)
			})
		}
	}
}

func TestPickupAuthorityFollowupRejectsNonhost(t *testing.T) {
	for _, mapID := range []uint32{13, 1302} {
		for _, target := range []uint16{1, 2, 0xffff} {
			t.Run(fmt.Sprintf("map%d_target%d", mapID, target), func(t *testing.T) {
				r := pairRule7Room(t, mapID)
				r.f.server.config.LogLevel = "debug"
				pkg := pickupAuthorityPackage(2, game.NotifyPlayerGetItem, pickupAuthorityBody(t, target, 1), 3)
				pickupAuthorityUDP(t, r, 1, pkg, false)
				pickupAuthorityFast(t, r, 1, pkg, false, 0)
				result := sendReliableBossRuleEvent(t, r.f.server, r.f.players[1], 4, game.NotifyPlayerGetItem, pkg.Messages[0].Data)
				if len(result.response) != 0 || result.afterResponse != nil || len(result.followUp) != 0 {
					t.Fatal("nonhost reliable copy gained ACK or scene action")
				}
				if !r.f.server.competitiveBattles[77].RecordNativeRelay(game.NotifyPlayerGetItem, pkg.Messages[0].Data) {
					t.Fatal("rejected notify polluted pickup audit identity")
				}
			})
		}
	}
}

func TestPickupAuthorityFollowupShapeAndGame(t *testing.T) {
	for _, name := range []string{"short", "trailing", "zero_target", "zero_item", "wrong_game"} {
		t.Run(name, func(t *testing.T) {
			r := pairRule7Room(t, 13)
			body := pickupAuthorityBody(t, 2, 1)
			pkg := pickupAuthorityPackage(1, game.NotifyPlayerGetItem, body, 3)
			switch name {
			case "short":
				pkg.Messages[0].Data = body[:13]
			case "trailing":
				pkg.Messages[0].Data = append(body, 0)
			case "zero_target":
				binary.BigEndian.PutUint16(body, 0)
			case "zero_item":
				binary.BigEndian.PutUint32(body[6:], 0)
			case "wrong_game":
				pkg.GameID = 76
			}
			pickupAuthorityUDP(t, r, 0, pkg, false)
		})
	}
}

func TestPickupAuthorityFollowupRegisteredNPC(t *testing.T) {
	for _, tc := range []struct {
		name           string
		from           int
		author, target uint16
		allow          bool
	}{
		{"host_package_for_npc", 0, 1, 20001, true},
		{"registered_npc_package", 0, 20001, 20001, true},
		{"peer_cannot_proxy_npc", 1, 20001, 20001, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := pairRule7Room(t, 1401)
			r.f.server.config.LogLevel = "debug"
			if err := r.f.server.competitiveBattles[77].RegisterNativeNPCEntities([]uint16{20001}); err != nil {
				t.Fatal(err)
			}
			pkg := pickupAuthorityPackage(tc.author, game.NotifyPlayerGetItem, pickupAuthorityBody(t, tc.target, 161), 3)
			pickupAuthorityUDP(t, r, tc.from, pkg, tc.allow)
			pickupAuthorityFast(t, r, tc.from, pkg, tc.allow, 1)
		})
	}
}

func TestPickupAuthorityFollowupRawAuthorBoundary(t *testing.T) {
	// The authenticated UDP sender has a proven arbitrator contract. The
	// queued package's actor field is a different native context. Preserve the
	// existing raw contract; do not silently grant it on the audited TCP path.
	for _, author := range []uint16{2, 20002} {
		t.Run(fmt.Sprintf("host_author%d", author), func(t *testing.T) {
			r := pairRule7Room(t, 1401)
			r.f.server.config.LogLevel = "debug"
			pkg := pickupAuthorityPackage(author, game.NotifyPlayerGetItem, pickupAuthorityBody(t, 2, 1), 3)
			pickupAuthorityUDP(t, r, 0, pkg, true)
			pickupAuthorityFast(t, r, 0, pkg, false, 0)
			t.Log("retained boundary: host raw package author is not newly constrained; existing audit author rejection is not widened")
		})
	}
}

func TestPickupAuthorityFollowupNextMatch(t *testing.T) {
	r := pairRule7Room(t, 1302)
	r.f.server.config.LogLevel = "debug"
	body := pickupAuthorityBody(t, 2, 1)
	old := pickupAuthorityPackage(1, game.NotifyPlayerGetItem, body, 3)
	pickupAuthorityUDP(t, r, 0, old, true)
	pickupAuthorityFast(t, r, 0, old, true, 1)
	state, ok := r.f.server.worldState().Room(7)
	if !ok {
		t.Fatal("room missing")
	}
	if _, err := state.CompleteMatch(77); err != nil {
		t.Fatal(err)
	}
	if _, err := state.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.server.worldState().StartMatchWithID(r.f.players[0].UIN, 78); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(78, 1302, 1,
		[]match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}},
		match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerNativeDurability, NativeHitLimit: 4})
	if err != nil {
		t.Fatal(err)
	}
	r.f.server.competitiveBattles[78] = battle
	for _, p := range r.f.players {
		p.CurrentGameID = 78
	}
	pickupAuthorityUDP(t, r, 0, old, false)
	pickupAuthorityFast(t, r, 0, old, false, 0)
	current := old
	current.GameID = 78
	pickupAuthorityUDP(t, r, 0, current, true)
	pickupAuthorityFast(t, r, 0, current, true, 1)
	t.Log("real CompleteMatch77→StartMatch78: old-game notification rejected; same native body in new game preserved")
}

func TestPickupAuthorityFollowupStaleRoomSnapshot(t *testing.T) {
	r := pairRule7Room(t, 1302)
	state, ok := r.f.server.worldState().Room(7)
	if !ok {
		t.Fatal("room missing")
	}
	oldStage := state.Snapshot().ActiveGameID
	if _, err := state.CompleteMatch(oldStage); err != nil {
		t.Fatal(err)
	}
	pkg := pickupAuthorityPackage(1, game.NotifyPlayerGetItem, pickupAuthorityBody(t, 2, 1), 3)
	batch := game.GameplayBatch{GameID: oldStage, Entries: []game.GameplayBatchEntry{{Index: 3, Package: pkg}}}
	t.Run("closed_round", func(t *testing.T) {
		if err := r.f.server.validateNativeActorRelayBatch(batch, 1, 7, oldStage); err == nil {
			t.Fatal("closed ordinary round accepted its old FAD via stale caller snapshot")
		}
	})
	t.Run("closed_round_real_udp", func(t *testing.T) {
		pickupAuthorityUDP(t, r, 0, pkg, false)
		pickupAuthorityFast(t, r, 0, pkg, false, 0)
	})
	if _, err := state.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.server.worldState().StartMatchWithID(r.f.players[0].UIN, 78); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(78, 1302, 1,
		[]match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}},
		match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerNativeDurability, NativeHitLimit: 4})
	if err != nil {
		t.Fatal(err)
	}
	r.f.server.competitiveBattles[78] = battle
	// Simulate validation resuming with its earlier caller snapshot after the
	// room started78, keeping the same host. Never hand-edit room internals.
	t.Run("new_round_same_host", func(t *testing.T) {
		if err := r.f.server.validateNativeActorRelayBatch(batch, 1, 7, oldStage); err == nil {
			t.Fatal("new active battle authorized old-game FAD using stale caller snapshot")
		}
	})
}

func TestPickupAuthorityFollowupIdenticalBodiesDistinctInstances(t *testing.T) {
	for _, target := range []uint16{2, 0xffff} {
		t.Run(fmt.Sprintf("target%d", target), func(t *testing.T) {
			r := pairRule7Room(t, 13)
			r.f.server.config.LogLevel = "debug"
			body := pickupAuthorityBody(t, target, 21)
			// Native body has only actor, scene/request time, kind and cell. It
			// contains no scene-object pointer/instance identity. Producer6177C9
			// reads one scene time and may process multiple item pointers; queue
			// 5C5819 appends on each invocation, without comparing body bytes.
			// These are two synthetic protocol instances with identical bodies,
			// not a claim that a retail scene or protected native code was run.
			for instance, index := range []uint32{3, 4} {
				pkg := pickupAuthorityPackage(1, game.NotifyPlayerGetItem, bytes.Clone(body), index)
				pickupAuthorityUDP(t, r, 0, pkg, true)
				messages := 1
				if instance == 1 {
					messages = 0
				} // existing audit dedupe only
				pickupAuthorityFast(t, r, 0, pkg, true, messages)
			}
			t.Log("two independent native-style entries and both retransmits arrived unchanged; same-body mirror dedupe never suppressed raw scene delivery")
		})
	}
}

func TestPickupAuthorityFollowupReliableCompatibility(t *testing.T) {
	r := pairRule7Room(t, 13)
	for _, target := range []uint16{1, 2, 0xffff} {
		body := pickupAuthorityBody(t, target, 21)
		for n := 0; n < 2; n++ {
			result := sendReliableBossRuleEvent(t, r.f.server, r.f.players[0], uint32(4+n), game.NotifyPlayerGetItem, body)
			if (len(result.response) > 0) != (target != 0xffff) {
				t.Fatalf("reliable ACK contract changed: target=%d log=%s", target, r.log.String())
			}
			if result.afterResponse != nil || len(result.followUp) != 0 || result.competitiveRoomSettlement != nil {
				t.Fatal("reliable copy generated another scene/reward/settlement path")
			}
		}
	}
}

func TestPickupAuthorityFollowupArbitratorMigration(t *testing.T) {
	battle, err := match.NewCompetitiveBattleWithRuleConfig(77, 1302, 1,
		[]match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}, {PlayerID: 3, RoleID: 7, TeamID: 1}},
		match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerNativeDurability, NativeHitLimit: 4})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordDeparture(1); err != nil {
		t.Fatal(err)
	}
	if battle.ArbitratorPlayerID() != 2 {
		t.Fatal("native arbitrator did not move to remaining player2")
	}
	for _, sender := range []uint16{1, 2, 3} {
		pkg := pickupAuthorityPackage(sender, game.NotifyPlayerGetItem, pickupAuthorityBody(t, 3, 1), 3)
		err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{pkg}, sender, 77, battle, nil)
		if (err == nil) != (sender == 2) {
			t.Fatalf("sender=%d error=%v", sender, err)
		}
	}
}

func TestPickupAuthorityFollowupClosedZeroStageRegistry(t *testing.T) {
	for _, registered := range []bool{true, false} {
		t.Run(fmt.Sprintf("registered_%t", registered), func(t *testing.T) {
			r := pairRule7Room(t, 1302)
			state, ok := r.f.server.worldState().Room(7)
			if !ok {
				t.Fatal("room absent")
			}
			if _, err := state.CompleteMatch(77); err != nil {
				t.Fatal(err)
			}
			for _, p := range r.f.players {
				p.mu.Lock()
				p.CurrentGameID, p.CurrentStageGameID = 0, 0
				p.mu.Unlock()
			}
			if !registered {
				r.f.server.removeCompetitiveBattle(77)
			}
			if current := r.f.server.currentNativeRelayGameID(7, r.f.players[0]); current != 0 {
				t.Fatalf("fixture stage=%d, want0", current)
			}
			pkg := pickupAuthorityPackage(1, game.NotifyPlayerGetItem, pickupAuthorityBody(t, 2, 1), 3)
			pickupAuthorityUDP(t, r, 0, pkg, !registered)
			pickupAuthorityFast(t, r, 0, pkg, false, 0)
			if !registered {
				t.Log("retained unknown boundary: no active game and old battle has been reclaimed; no blanket protocol classification")
			}
		})
	}
}
