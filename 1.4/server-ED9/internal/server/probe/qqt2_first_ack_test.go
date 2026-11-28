package probe

import (
	"bytes"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

// Only the ordinary anchor, envelope codec and sequence allocator run here.
// No handler, socket, game scene, account database or protected native code.
func firstAckEncrypt(t *testing.T, plaintext []byte) []byte {
	t.Helper()
	b, err := qqtea.EncryptWithReader(plaintext, []byte("qqt is the best!"), bytes.NewReader(make([]byte, 16)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func firstAckHeader(t *testing.T, token byte) []byte {
	return firstAckEncrypt(t, []byte{0, token, 0x12, 0x34, 0x13, 0x57, 0xa5})
}

func firstAckData(t *testing.T, id uint32) []byte {
	t.Helper()
	move, err := (game.PlayerMove{PlayerID: 1, Entries: []game.PlayerMoveEntry{{PlayerID: 1, Move: game.PlayerMoveSequence{Sequence: 1, TimeStamp: 100, CurrentPosX: 40, CurrentPosY: 80, CornerPosX: 40, CornerPosY: 80, EndPosX: 40, EndPosY: 80, WalkAndDirection: 0x10, Speed: 5}}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	b, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: id, Entries: []game.GameplayBatchEntry{{Index: 1, Package: game.GameplayDataPackage{PlayerID: 1, Time: 100, GameID: id, MessageIndexes: []uint32{1}, Messages: []game.BattleMessageData{{Time: 100, DataID: uint32(game.PlayerMoveSchema), Sequence: 1, GameTime: 100, Data: move}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func firstAckServer(previous uint32) *Server {
	s := &roomPeerUDPSequence{Generation: 2, GameID: previous, Active: true, HasOutput: true, OutputHighWater: 700}
	if previous != 0 {
		s.NativeInitialized, s.NativePacket, s.OutputPacket = true, 500, 700
		s.Recent, s.RecentOrder = map[uint32]uint32{500: 700}, []uint32{500}
	}
	return &Server{roomPeerUDPSequences: map[uint32]*roomPeerUDPSequence{1: s}}
}

func firstAckSnapshot(s *roomPeerUDPSequence) roomPeerUDPSequence {
	v := *s
	if s.Recent != nil {
		v.Recent = make(map[uint32]uint32, len(s.Recent))
		for k, n := range s.Recent {
			v.Recent[k] = n
		}
	}
	v.RecentOrder = append([]uint32(nil), s.RecentOrder...)
	return v
}

// This is the handler's pure helper order, with routing/authority/business
// consumers deliberately excluded. The baseline-only adapter calls its original
// ForGame normalizer; the candidate calls the new production payload normalizer.
func firstAckStep(s *Server, uin, current, outer uint32, payload []byte) (roomPeerUDPSequenceRewrite, error) {
	mu := s.roomPeerUDPSenderMutex(uin)
	mu.Lock()
	defer mu.Unlock()
	_, ready, err := s.inspectRoomPeerUDPSequenceAnchor(uin, current, payload)
	if err != nil {
		return roomPeerUDPSequenceRewrite{}, err
	}
	if !ready {
		if _, _, err = game.InspectQQTPPPGameplayEnvelope(payload); err != nil {
			return roomPeerUDPSequenceRewrite{}, err
		}
	}
	rewrite, err := s.normalizeRoomPeerUDPPacketNumberForPayload(uin, outer, current, payload)
	if err != nil {
		return rewrite, err
	}
	p := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType, UIN: uin, PlayerID: 1, PacketNumber: rewrite.Normalized}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{PlayerID: 2, UIN: 2}}, Data: payload}}
	wire, err := p.Encode()
	if err != nil {
		return rewrite, err
	}
	decoded, err := game.DecodeLegacyUDPControlPacket(wire)
	if err != nil {
		return rewrite, err
	}
	if !bytes.Equal(decoded.Multicast.Data, payload) || decoded.Header.PacketNumber != rewrite.Normalized || decoded.Header.UIN != uin || decoded.Multicast.Targets[0] != p.Multicast.Targets[0] {
		return rewrite, fmt.Errorf("ordinary Type2 codec changed payload, ACK or identity")
	}
	return rewrite, nil
}

func TestQQT2FirstAckKeepsGameIdentity(t *testing.T) {
	for _, round := range []struct {
		name         string
		old, current uint32
	}{{"initial", 0, 333}, {"cross-round", 99, 102}, {"same-low-byte", 77, 333}} {
		for _, token := range []byte{0, 77, 102, 255} {
			t.Run(fmt.Sprintf("%s/token_%d", round.name, token), func(t *testing.T) {
				s := firstAckServer(round.old)
				before := firstAckSnapshot(s.roomPeerUDPSequences[1])
				ack := firstAckHeader(t, token)
				original := bytes.Clone(ack)
				r, err := firstAckStep(s, 1, round.current, 1, ack)
				if err != nil {
					t.Fatalf("LEGAL_EXACT_ACK_REJECTED: %v", err)
				}
				after := firstAckSnapshot(s.roomPeerUDPSequences[1])
				if after.GameID != before.GameID {
					t.Fatalf("ACK_ESTABLISHED_UNPROVEN_GAME: before=%d after=%d", before.GameID, after.GameID)
				}
				if r.Normalized != 701 || r.Detected || r.PreviouslySeen {
					t.Fatalf("boundary ACK transport allocation = %+v", r)
				}
				after.OutputHighWater = before.OutputHighWater
				if !reflect.DeepEqual(before, after) || !bytes.Equal(ack, original) {
					t.Fatal("ACK mutated data anchor, generation, recent mapping or ciphertext")
				}
			})
		}
	}
}

func TestQQT2FirstAckAfterPresenceRegistration(t *testing.T) {
	s := &Server{}
	s.roomPeerUDPMu.Lock()
	s.beginRoomPeerUDPSequenceGenerationLocked(1, 45)
	s.roomPeerUDPMu.Unlock()
	before := firstAckSnapshot(s.roomPeerUDPSequences[1])
	if !before.Active || !before.HasOutput || before.GameID != 0 || before.NativeInitialized {
		t.Fatalf("ordinary registration did not create an unanchored sequence: %+v", before)
	}
	rewrite, err := firstAckStep(s, 1, 333, 1, firstAckHeader(t, 77))
	if err != nil || rewrite.Normalized != 46 {
		t.Fatalf("first ACK after actual registration helper: %+v %v", rewrite, err)
	}
	after := firstAckSnapshot(s.roomPeerUDPSequences[1])
	after.OutputHighWater = before.OutputHighWater
	if !reflect.DeepEqual(before, after) {
		t.Fatal("registration's first ACK established native data identity")
	}
	data, err := firstAckStep(s, 1, 333, 2, firstAckData(t, 333))
	if err != nil || data.Normalized != 47 || !data.Detected || s.roomPeerUDPSequences[1].GameID != 333 {
		t.Fatalf("current data after registration and ACK: %+v %v", data, err)
	}
}

func TestQQT2FirstAckCannotHideKnownOldData(t *testing.T) {
	for _, previous := range []uint32{0, 77} {
		t.Run(fmt.Sprint(previous), func(t *testing.T) {
			s := firstAckServer(previous)
			if _, err := firstAckStep(s, 1, 333, 1, firstAckHeader(t, 77)); err != nil {
				t.Fatalf("legal ACK before old data: %v", err)
			}
			before := firstAckSnapshot(s.roomPeerUDPSequences[1])
			if _, err := firstAckStep(s, 1, 333, 2, firstAckData(t, 77)); err == nil {
				t.Fatal("ACK_MADE_OLD_FULL_GAME_ID_ELIGIBLE")
			}
			if !reflect.DeepEqual(before, firstAckSnapshot(s.roomPeerUDPSequences[1])) {
				t.Fatal("known old data changed sequence state")
			}
		})
	}
}

func TestQQT2FirstAckThenCurrentDataAndRetry(t *testing.T) {
	for _, previous := range []uint32{0, 77} {
		t.Run(fmt.Sprint(previous), func(t *testing.T) {
			s := firstAckServer(previous)
			ack := firstAckHeader(t, 77)
			for n, outer := range []uint32{1, 1, 2} {
				r, err := firstAckStep(s, 1, 333, outer, ack)
				if err != nil || r.Normalized != uint32(701+n) {
					t.Fatalf("ACK transport before anchor %d: %+v %v", n, r, err)
				}
			}
			data := firstAckData(t, 333)
			first, err := firstAckStep(s, 1, 333, 1, data)
			if err != nil || first.Normalized != 704 || !first.Detected {
				t.Fatalf("current data anchor: %+v %v", first, err)
			}
			second, err := firstAckStep(s, 1, 333, 2, data)
			if err != nil || second.Normalized != 705 {
				t.Fatalf("current data continuation: %+v %v", second, err)
			}
			retry, err := firstAckStep(s, 1, 333, 1, data)
			if err != nil || !retry.PreviouslySeen || retry.Normalized != first.Normalized {
				t.Fatalf("native retransmit mapping changed: %+v %v", retry, err)
			}
			state := s.roomPeerUDPSequences[1]
			wantGeneration := uint64(2)
			if previous != 0 {
				wantGeneration++
			}
			if state.GameID != 333 || state.Generation != wantGeneration || state.OutputHighWater != 705 {
				t.Fatalf("current match state %+v", state)
			}
		})
	}
}

func TestQQT2FirstAckPreservesOpaqueContracts(t *testing.T) {
	for name, payload := range map[string][]byte{"ACK": firstAckHeader(t, 77), "opaque": {1, 2, 3}, "zero-count-tail": firstAckEncrypt(t, []byte{0, 77, 0, 1, 0, 1, 0, 9}), "zero-count-short": firstAckEncrypt(t, []byte{0, 77, 0, 1, 0, 1}), "old-data-after-anchor": firstAckData(t, 77)} {
		t.Run("established/"+name, func(t *testing.T) {
			s := firstAckServer(333)
			r, err := firstAckStep(s, 1, 333, 501, payload)
			if err != nil || r.Normalized != 701 {
				t.Fatalf("established opaque contract narrowed: %+v %v", r, err)
			}
			retry, err := firstAckStep(s, 1, 333, 501, payload)
			if err != nil || !retry.PreviouslySeen || retry.Normalized != r.Normalized {
				t.Fatalf("established retry changed: %+v %v", retry, err)
			}
		})
	}
	for name, payload := range map[string][]byte{"opaque": {1, 2, 3}, "zero-count-tail": firstAckEncrypt(t, []byte{0, 77, 0, 1, 0, 1, 0, 9})} {
		t.Run("initial-existing-contract/"+name, func(t *testing.T) {
			s := firstAckServer(0)
			if _, err := firstAckStep(s, 1, 333, 1, payload); err != nil || s.roomPeerUDPSequences[1].GameID != 333 {
				t.Fatalf("unrelated original initial opaque contract changed: %v", err)
			}
		})
	}
	t.Run("no-current-game", func(t *testing.T) {
		s := firstAckServer(77)
		if _, err := firstAckStep(s, 1, 0, 501, firstAckHeader(t, 77)); err != nil || s.roomPeerUDPSequences[1].GameID != 77 {
			t.Fatalf("no-current-game behavior changed: %v", err)
		}
	})
}

func TestQQT2FirstAckKeepsMalformedAndOldBoundary(t *testing.T) {
	current := firstAckData(t, 333)
	plain, err := qqtea.Decrypt(current, []byte("qqt is the best!"))
	if err != nil {
		t.Fatal(err)
	}
	for name, payload := range map[string][]byte{"opaque": {1, 2, 3}, "ACK-short": firstAckEncrypt(t, []byte{0, 77, 0, 1, 0, 1}), "ACK-tail": firstAckEncrypt(t, []byte{0, 77, 0, 1, 0, 1, 0, 9}), "nonzero-count-short": firstAckEncrypt(t, []byte{1, 77, 0, 1, 0, 1, 0}), "known-data-tail": firstAckEncrypt(t, append(bytes.Clone(plain), 9)), "old-same-token-data": firstAckData(t, 77), "bad-ciphertext": append(bytes.Clone(current), 9)} {
		t.Run(name, func(t *testing.T) {
			s := firstAckServer(77)
			before := firstAckSnapshot(s.roomPeerUDPSequences[1])
			if _, err := firstAckStep(s, 1, 333, 1, payload); err == nil {
				t.Fatal("cross-round rejection became an ACK exception")
			}
			if !reflect.DeepEqual(before, firstAckSnapshot(s.roomPeerUDPSequences[1])) {
				t.Fatal("rejection changed sequence state")
			}
		})
	}
	for _, previous := range []uint32{0, 333} {
		t.Run(fmt.Sprintf("recognized-damage/%d", previous), func(t *testing.T) {
			s := firstAckServer(previous)
			if _, err := firstAckStep(s, 1, 333, 1, firstAckEncrypt(t, append(bytes.Clone(plain), 9))); err == nil {
				t.Fatal("recognized damaged batch lost its original rejection")
			}
		})
	}
}

func TestQQT2FirstAckCannotCreateSequenceIdentity(t *testing.T) {
	for _, name := range []string{"missing", "inactive", "no-output"} {
		t.Run(name, func(t *testing.T) {
			s := firstAckServer(77)
			switch name {
			case "missing":
				delete(s.roomPeerUDPSequences, 1)
			case "inactive":
				s.roomPeerUDPSequences[1].Active = false
			case "no-output":
				s.roomPeerUDPSequences[1].HasOutput = false
			}
			if _, err := firstAckStep(s, 1, 333, 1, firstAckHeader(t, 77)); err == nil {
				t.Fatal("ACK created usable mode1 sequence")
			}
			if name == "missing" && len(s.roomPeerUDPSequences) != 0 {
				t.Fatal("ACK allocated sender identity")
			}
		})
	}
}

func TestQQT2FirstAckBoundedConcurrentTransportOnly(t *testing.T) {
	s := firstAckServer(77)
	s.roomPeerUDPSequences[2] = &roomPeerUDPSequence{GameID: 99, Active: true, HasOutput: true, OutputHighWater: 8000}
	before := firstAckSnapshot(s.roomPeerUDPSequences[1])
	other := firstAckSnapshot(s.roomPeerUDPSequences[2])
	ack := firstAckHeader(t, 77)
	const workers, each = 8, 64
	var wg sync.WaitGroup
	results := make(chan uint32, workers*each)
	errors := make(chan error, workers)
	for n := 0; n < workers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				r, err := firstAckStep(s, 1, 333, 1, ack)
				if err != nil {
					errors <- err
					return
				}
				results <- r.Normalized
			}
		}()
	}
	wg.Wait()
	close(results)
	close(errors)
	for err := range errors {
		t.Errorf("legal repeated boundary ACK: %v", err)
	}
	seen := make(map[uint32]bool)
	for n := range results {
		if seen[n] {
			t.Errorf("boundary ACK reused output %d", n)
		}
		seen[n] = true
	}
	if len(seen) != workers*each {
		t.Fatalf("transport allocations %d", len(seen))
	}
	after := firstAckSnapshot(s.roomPeerUDPSequences[1])
	if after.OutputHighWater != 700+workers*each {
		t.Fatalf("high water %d", after.OutputHighWater)
	}
	after.OutputHighWater = before.OutputHighWater
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(other, firstAckSnapshot(s.roomPeerUDPSequences[2])) {
		t.Fatal("ACK allocated per-packet state, changed data anchor or touched another sender")
	}
}
