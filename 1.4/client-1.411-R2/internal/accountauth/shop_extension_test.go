package accountauth

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestShopBinaryExtensionRoundTripAndTruncation(t *testing.T) {
	for _, m := range []Message{
		{Type: MessageHello, UIN: 1000001, LauncherVersion: 12, ShopAuthVersion: 1},
		{Type: MessageChallenge, UIN: 1000001, Iterations: 100000, Salt: bytes.Repeat([]byte{1}, SaltSize), Nonce: bytes.Repeat([]byte{2}, NonceSize), ShopAuthVersion: 1, ShopAuthServerTime: 1795590000},
		{Type: MessageProof, UIN: 1000001, Proof: bytes.Repeat([]byte{3}, KeySize), ShopAuthVersion: 1, ShopAuthServerTime: 1795590000, ShopAuthTag: bytes.Repeat([]byte{4}, KeySize)},
		{Type: MessageResult, Accepted: true, Nickname: "synthetic", ShopAuthVersion: 1, ShopAuthServerTime: 1795590000, ShopAuthTag: bytes.Repeat([]byte{4}, KeySize)},
	} {
		frame, err := Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Unmarshal(frame)
		if err != nil || got.ShopAuthVersion != 1 || got.ShopAuthServerTime != m.ShopAuthServerTime || !bytes.Equal(got.ShopAuthTag, m.ShopAuthTag) {
			t.Fatalf("type%d roundtrip: %+v %v", m.Type, got, err)
		}
		for cut := 1; cut < shopAuthExtensionSize; cut++ {
			bad := append([]byte(nil), frame[:len(frame)-cut]...)
			binary.BigEndian.PutUint32(bad, uint32(len(bad)))
			if _, err = Unmarshal(bad); err == nil {
				t.Fatalf("type%d accepted extension truncated by %d", m.Type, cut)
			}
		}
		m.ShopAuthVersion = 0
		m.ShopAuthServerTime = 0
		m.ShopAuthTag = nil
		legacy, err := Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if len(frame) != len(legacy)+shopAuthExtensionSize || !bytes.Equal(frame[4:12], legacy[4:12]) || frame[12] != legacy[12]|shopAuthExtendedTypeFlag || !bytes.Equal(frame[13:len(legacy)], legacy[13:]) {
			t.Fatal("legacy payload changed")
		}
	}
}
