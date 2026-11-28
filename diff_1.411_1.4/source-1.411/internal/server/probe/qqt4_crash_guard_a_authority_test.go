package probe

import (
	"reflect"
	"testing"

	"qqtang/internal/protocol/game"
)

// This file uses only synthetic, registered sessions and the existing loopback
// fixture. Every delivery assertion calls the production UDP dispatcher through
// f.send; no game process or sample executable is started.
func qqt4CrashGuardAActorBatch(t *testing.T, stage uint32, packages ...game.GameplayDataPackage) []byte {
	t.Helper()
	entries := make([]game.GameplayBatchEntry, len(packages))
	for i := range packages {
		packages[i].GameID = stage
		packages[i].MessageIndexes = make([]uint32, len(packages[i].Messages))
		for j := range packages[i].Messages {
			packages[i].MessageIndexes[j] = uint32(j + 5)
		}
		entries[i] = game.GameplayBatchEntry{Index: uint16(i + 5), Package: packages[i]}
	}
	wire, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: stage, Entries: entries})
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func qqt4CrashGuardAExplosion(t *testing.T, player uint16) game.BattleMessageData {
	t.Helper()
	body, err := (game.PlayerExplodedEvent{PlayerID: player, ClientTime: 1000, PosX: 128, PosY: 160}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return game.BattleMessageData{DataID: game.PlayerBeExploded, Sequence: 5, Time: 1000, GameTime: 1000, Data: body}
}

func qqt4CrashGuardAOutputHighWater(f *qqt4WaitingFixture) uint32 {
	f.server.roomPeerUDPMu.Lock()
	defer f.server.roomPeerUDPMu.Unlock()
	return f.server.roomPeerUDPSequences[f.sender.UIN].OutputHighWater
}

func TestQQT4CrashGuardAUDPPackageAuthorBeforeRelay(t *testing.T) {
	for _, tc := range []struct {
		name           string
		sender, author uint16
		allow          bool
	}{
		{"host_self", 1, 1, true},
		{"host_participant_proxy", 1, 2, true},
		{"host_native_namespace_proxy", 1, 30001, true},
		{"host_unregistered_human_proxy", 1, 3, false},
		{"secondary_self", 2, 2, true},
		{"secondary_forged_host_author", 2, 1, false},
		{"secondary_forged_native_author", 2, 30001, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, battle := qqt4LeaveFixture(t)
			if tc.sender == 2 {
				f.sender, f.peer = f.peer, f.sender
				f.source, f.target = f.target, f.source
			}
			room, _ := f.server.worldState().Room(7)
			before := room.Snapshot()
			good, _ := qqt4LeaveBatch(t, tc.sender, qqt2AuthorityBomb(t, tc.sender, game.PlayerUseBomb))
			f.send(t, good, 10)
			f.read(t, good, true)
			message := qqt4CrashGuardAExplosion(t, tc.sender)
			if tc.sender == 1 {
				message = qqt2AuthoritySkill(t)
			}
			wire, pkg := qqt4LeaveBatch(t, tc.author, message)
			// The existing TCP audit contract is the policy oracle, while the
			// actual assertion below crosses the production UDP relay boundary.
			err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{pkg}, tc.sender, 77, nil, battle)
			if (err == nil) != tc.allow {
				t.Fatalf("existing package-author contract: allow=%t err=%v", tc.allow, err)
			}
			f.send(t, wire, 11)
			f.read(t, wire, tc.allow)
			next := uint32(12)
			if !tc.allow {
				next = 11
				if high := qqt4CrashGuardAOutputHighWater(f); high != 10 {
					t.Fatalf("rejected author consumed output sequence: %d", high)
				}
			}
			if !reflect.DeepEqual(room.Snapshot(), before) || !battle.HasParticipant(1) || !battle.HasParticipant(2) || !battle.IsArbitrator(1) {
				t.Fatal("relay admission changed room membership or current arbitrator")
			}
			// The rejected sequence remains usable; byte-identical retransmits
			// are not suppressed and the established connection stays usable.
			f.send(t, good, next)
			f.read(t, good, true)
			f.send(t, good, next)
			f.read(t, good, true)
		})
	}
}

func TestQQT4CrashGuardAUDPMixedAuthorsRejectWholeBatch(t *testing.T) {
	f, battle := qqt4LeaveFixture(t)
	f.sender, f.peer = f.peer, f.sender
	f.source, f.target = f.target, f.source
	room, _ := f.server.worldState().Room(7)
	before := room.Snapshot()
	good, _ := qqt4LeaveBatch(t, 2, qqt2AuthorityBomb(t, 2, game.PlayerUseBomb))
	f.send(t, good, 10)
	f.read(t, good, true)
	bad := qqt4CrashGuardAActorBatch(t, 77,
		game.GameplayDataPackage{PlayerID: 2, Messages: []game.BattleMessageData{qqt2AuthorityBomb(t, 2, game.PlayerUseBomb)}},
		game.GameplayDataPackage{PlayerID: 1, Messages: []game.BattleMessageData{qqt4CrashGuardAExplosion(t, 2)}},
	)
	f.send(t, bad, 11)
	f.read(t, bad, false)
	if high := qqt4CrashGuardAOutputHighWater(f); high != 10 {
		t.Fatalf("mixed rejected batch consumed output sequence: %d", high)
	}
	if !reflect.DeepEqual(room.Snapshot(), before) || !battle.HasParticipant(1) || !battle.HasParticipant(2) || !battle.IsArbitrator(1) {
		t.Fatal("a valid prefix committed state before a rejected package author")
	}
	f.send(t, good, 11)
	f.read(t, good, true)
}

func TestQQT4CrashGuardAUDPAuthorUsesLiveStageDuringQueuedProjection(t *testing.T) {
	f, _ := qqt4LeaveFixture(t)
	f.server.projectRoomAdventureStageFromLockedSession(nil, 7, 77, 88, 1602, nil)
	good := qqt4CrashGuardAActorBatch(t, 88, game.GameplayDataPackage{PlayerID: 1, Messages: []game.BattleMessageData{qqt2AuthorityBomb(t, 1, game.PlayerUseBomb)}})
	f.send(t, good, 10)
	f.read(t, good, true)
	f.sender.mu.Lock()
	defer f.sender.mu.Unlock()
	f.server.projectRoomAdventureStageFromLockedSession(nil, 7, 77, 89, 1603, nil)
	if f.sender.CurrentStageGameID != 88 {
		t.Fatal("fixture did not preserve the queued old session projection")
	}
	proxy := game.GameplayDataPackage{PlayerID: 30001, Messages: []game.BattleMessageData{qqt2AuthoritySkill(t)}}
	current := qqt4CrashGuardAActorBatch(t, 89, proxy)
	f.send(t, current, 11)
	f.read(t, current, true)
	stale := qqt4CrashGuardAActorBatch(t, 88, proxy)
	f.send(t, stale, 12)
	f.read(t, stale, false)
	if high := qqt4CrashGuardAOutputHighWater(f); high != 11 {
		t.Fatalf("stale stage consumed output sequence: %d", high)
	}
	f.send(t, current, 12)
	f.read(t, current, true)
}

func TestQQT4CrashGuardAUDPHighDataIDIsNotTruncatedIntoCoveredSchema(t *testing.T) {
	f, _ := qqt4LeaveFixture(t)
	f.sender, f.peer = f.peer, f.sender
	f.source, f.target = f.target, f.source
	good, _ := qqt4LeaveBatch(t, 2, qqt2AuthorityBomb(t, 2, game.PlayerUseBomb))
	f.send(t, good, 10)
	f.read(t, good, true)
	unknown, _ := qqt4LeaveBatch(t, 2, game.BattleMessageData{DataID: uint32(game.NotifyPlayerLeave) | 0x01000000, Sequence: 5, Data: []byte{255}})
	f.send(t, unknown, 11)
	f.read(t, unknown, true)
	f.send(t, unknown, 11)
	f.read(t, unknown, true)
	f.send(t, good, 12)
	f.read(t, good, true)
}
