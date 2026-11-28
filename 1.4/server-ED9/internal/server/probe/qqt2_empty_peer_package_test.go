package probe

import (
	"bytes"
	"encoding/binary"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

func qqt2EmptyPeerWire(t *testing.T, player uint16, gameID uint32, index uint16) []byte {
	t.Helper()
	plain := []byte{1, byte(gameID), 0, 9, 0, 12, 0x93}
	plain = binary.BigEndian.AppendUint16(plain, index)
	plain = binary.BigEndian.AppendUint16(plain, 11)
	plain = binary.BigEndian.AppendUint16(plain, player)
	plain = binary.BigEndian.AppendUint32(plain, 0x11223344)
	plain = binary.BigEndian.AppendUint32(plain, gameID)
	plain = append(plain, 0)
	wire, err := qqtea.EncryptWithReader(plain, []byte("qqt is the best!"), bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestQQT2EmptyPeerEntryActualRelayPreservesBytes(t *testing.T) {
	for _, peer := range []bool{false, true} {
		name := "host"
		if peer {
			name = "secondary"
		}
		t.Run(name, func(t *testing.T) {
			f, _ := qqt4LeaveFixture(t)
			if peer {
				f.sender, f.peer = f.peer, f.sender
				f.source, f.target = f.target, f.source
			}
			empty := qqt2EmptyPeerWire(t, f.sender.routingPlayerID(), 77, 1)
			f.send(t, empty, 10)
			f.read(t, empty, true)
			f.send(t, empty, 10) // Native retransmission must stay byte-exact.
			f.read(t, empty, true)
			good, _ := qqt4LeaveBatch(t, f.sender.routingPlayerID(), qqt2AuthorityBomb(t, f.sender.routingPlayerID(), game.PlayerUseBomb))
			f.send(t, good, 11)
			f.read(t, good, true)
		})
	}
}

func TestQQT2EmptyPeerEntryStaleMatchAndTailStillRejected(t *testing.T) {
	f, _ := qqt4LeaveFixture(t)
	old := qqt2EmptyPeerWire(t, f.sender.routingPlayerID(), 333, 1) // Same low byte as 77.
	f.send(t, old, 10)
	f.read(t, nil, false)
	empty := qqt2EmptyPeerWire(t, f.sender.routingPlayerID(), 77, 1)
	plain, err := qqtea.Decrypt(empty, []byte("qqt is the best!"))
	if err != nil {
		t.Fatal(err)
	}
	binary.BigEndian.PutUint16(plain[9:11], 12)
	bad, err := qqtea.EncryptWithReader(append(plain, 0), []byte("qqt is the best!"), bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f.send(t, bad, 10)
	f.read(t, nil, false)
	f.send(t, empty, 10)
	f.read(t, empty, true)
}
