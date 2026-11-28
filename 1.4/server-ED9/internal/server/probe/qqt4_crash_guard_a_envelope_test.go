package probe

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

// These inputs contain only synthetic participants and a loopback destination.
// They compile against the unmodified baseline as well as the candidate: all
// admission assertions enter the existing handleLegacyUDPControl dispatcher.
func qqt4CrashGuardAEncrypted(t *testing.T, plain []byte) []byte {
	t.Helper()
	wire, err := qqtea.EncryptWithReader(plain, []byte("qqt is the best!"), bytes.NewReader(make([]byte, 64)))
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func qqt4CrashGuardALeavePlain(t *testing.T) []byte {
	t.Helper()
	wire, _ := qqt4LeaveBatch(t, 1, game.BattleMessageData{DataID: game.NotifyPlayerLeave, Sequence: 6, Data: qqt4ForgedLeaveBody(2)})
	plain, err := qqtea.Decrypt(wire, []byte("qqt is the best!"))
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

func TestQQT4CrashGuardAUDPRecognizedMalformedEnvelopeCannotBecomeOpaque(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"outer_trailing_byte", func(p []byte) []byte { return append(p, 0) }},
		{"inner_trailing_byte", func(p []byte) []byte {
			binary.BigEndian.PutUint16(p[9:11], binary.BigEndian.Uint16(p[9:11])+1)
			return append(p, 0)
		}},
		{"known_body_and_trailer_truncated", func(p []byte) []byte {
			// Remove one payload byte plus the two trailing DWORD fields. The
			// exact known DataID remains present, so this is not an opaque ACK.
			p = p[:len(p)-9]
			binary.BigEndian.PutUint16(p[9:11], uint16(len(p)-11))
			return p
		}},
		{"outer_count_exceeds_entries", func(p []byte) []byte {
			p[0] = 2
			return p
		}},
		{"known_body_length_ffff", func(p []byte) []byte {
			// 7-byte batch header + 4-byte entry header + 11-byte package
			// header + one 4-byte index + Time/DataID (8 bytes).
			const dataLengthOffset = 7 + 4 + 11 + 4 + 8
			binary.BigEndian.PutUint16(p[dataLengthOffset:dataLengthOffset+2], 0xffff)
			return p
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, battle := qqt4LeaveFixture(t)
			room, _ := f.server.worldState().Room(7)
			before := room.Snapshot()
			good, _ := qqt4LeaveBatch(t, 1, qqt2AuthorityBomb(t, 1, game.PlayerUseBomb))
			f.send(t, good, 10)
			f.read(t, good, true)
			bad := qqt4CrashGuardAEncrypted(t, tc.mutate(qqt4CrashGuardALeavePlain(t)))
			if _, err := game.DecodeQQTPPPGameplayBatch(bad); err == nil {
				t.Fatal("fixture did not reach the strict decoder's malformed branch")
			}
			f.send(t, bad, 11)
			// Existing f.read waits for an actual UDP socket timeout. A single
			// immediate nonblocking read would not prove pre-delivery rejection.
			f.read(t, bad, false)
			if high := qqt4CrashGuardAOutputHighWater(f); high != 10 {
				t.Fatalf("malformed envelope consumed output sequence: %d", high)
			}
			if !reflect.DeepEqual(room.Snapshot(), before) || !battle.HasParticipant(1) || !battle.HasParticipant(2) || !battle.IsArbitrator(1) {
				t.Fatal("malformed envelope changed authoritative room membership")
			}
			f.send(t, good, 11)
			f.read(t, good, true)
			f.send(t, good, 11)
			f.read(t, good, true)
			f.send(t, good, 12)
			f.read(t, good, true)
		})
	}
}

func TestQQT4CrashGuardAUDPMalformedBurstKeepsSequenceAndHealthyPeers(t *testing.T) {
	f, battle := qqt4LeaveFixture(t)
	room, _ := f.server.worldState().Room(7)
	before := room.Snapshot()
	good, _ := qqt4LeaveBatch(t, 1, qqt2AuthorityBomb(t, 1, game.PlayerUseBomb))
	f.send(t, good, 10)
	f.read(t, good, true)
	bad := qqt4CrashGuardAEncrypted(t, append(qqt4CrashGuardALeavePlain(t), 0))
	f.log.Reset()
	const attempts = 128
	for range attempts {
		f.send(t, bad, 11)
	}
	f.read(t, bad, false)
	if high := qqt4CrashGuardAOutputHighWater(f); high != 10 {
		t.Fatalf("rejected burst consumed output sequence: %d", high)
	}
	f.server.roomPeerRejections.mu.Lock()
	rejected := f.server.roomPeerRejections.counts[roomPeerUDPRejectUnauthorizedMulticast]
	f.server.roomPeerRejections.mu.Unlock()
	if rejected != attempts {
		t.Fatalf("processed rejection count=%d, want %d", rejected, attempts)
	}
	if lines := bytes.Count(f.log.Bytes(), []byte{'\n'}); lines > 1 {
		t.Fatalf("bounded rejection burst emitted %d synchronous log lines", lines)
	}
	if !reflect.DeepEqual(room.Snapshot(), before) || !battle.HasParticipant(2) || !battle.IsArbitrator(1) {
		t.Fatal("rejected burst changed room membership or authority")
	}
	f.send(t, good, 11)
	f.read(t, good, true)
	// The other current participant still reaches the first participant.
	f.sender, f.peer = f.peer, f.sender
	f.source, f.target = f.target, f.source
	peerGood, _ := qqt4LeaveBatch(t, 2, qqt2AuthorityBomb(t, 2, game.PlayerUseBomb))
	f.send(t, peerGood, 10)
	f.read(t, peerGood, true)
}

func TestQQT4CrashGuardAUDPEncryptedACKAndOpaqueRemainExact(t *testing.T) {
	f, battle := qqt4LeaveFixture(t)
	room, _ := f.server.worldState().Room(7)
	before := room.Snapshot()
	good, _ := qqt4LeaveBatch(t, 1, qqt2AuthorityBomb(t, 1, game.PlayerUseBomb))
	f.send(t, good, 10)
	f.read(t, good, true)
	entropy := []byte{0, 0, 1, 0x73, 0x97, 0, 0, 0, 0, 0}
	ack, err := qqtea.EncryptWithReader([]byte{0, 77, 0, 1, 0, 7, 0x93}, []byte("qqt is the best!"), bytes.NewReader(entropy))
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint16(ack[4:6]) != uint16(game.RoomPlayerPutBombEvent) {
		t.Fatal("fixture lost the encrypted ACK's 0x0BB9 byte collision")
	}
	for index, payload := range [][]byte{
		ack,
		{1, 2, 3, 4},
		qqt4CrashGuardAEncrypted(t, []byte{0xf1, 0x77, 0x22}),
	} {
		sequence := uint32(index + 11)
		f.send(t, payload, sequence)
		f.read(t, payload, true)
		f.send(t, payload, sequence)
		f.read(t, payload, true)
	}
	if !reflect.DeepEqual(room.Snapshot(), before) || !battle.HasParticipant(2) || !battle.IsArbitrator(1) {
		t.Fatal("ACK/opaque compatibility path changed authoritative room state")
	}
	f.send(t, good, 14)
	f.read(t, good, true)
}
