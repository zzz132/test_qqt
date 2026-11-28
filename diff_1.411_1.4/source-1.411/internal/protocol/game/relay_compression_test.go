package game

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func relayCompressionFixture() (RelayCompressionControl, []byte) {
	p := RelayCompressionControl{Kind: RelayCompressionHello, UIN: 12345, PlayerID: 11, GameID: 77, Counter: 1}
	for i := range p.Identity {
		p.Identity[i] = byte(i + 1)
		p.Nonce[i] = byte(0x80 + i)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(0x40 + i)
	}
	return p, key
}

func TestRelayCompressionControlAuthentication(t *testing.T) {
	p, key := relayCompressionFixture()
	raw, err := SealRelayCompressionControl(p, key)
	if err != nil || len(raw) != RelayCompressionControlSize {
		t.Fatalf("seal: %x %v", raw, err)
	}
	got, err := OpenRelayCompressionControl(raw, key)
	if err != nil || got != p {
		t.Fatalf("open: %+v %v", got, err)
	}
	for i := range raw {
		bad := bytes.Clone(raw)
		bad[i] ^= 1
		if _, err := OpenRelayCompressionControl(bad, key); err == nil {
			t.Fatalf("accepted mutation at %d", i)
		}
	}
	for n := 0; n < len(raw); n++ {
		if _, err := OpenRelayCompressionControl(raw[:n], key); err == nil {
			t.Fatalf("accepted truncation %d", n)
		}
	}
	if _, err := OpenRelayCompressionControl(append(bytes.Clone(raw), 0), key); err == nil {
		t.Fatal("accepted trailing byte")
	}
	other := bytes.Clone(key)
	other[0] ^= 1
	if _, err := OpenRelayCompressionControl(raw, other); err == nil {
		t.Fatal("accepted other login key")
	}
}

func TestRelayCompressionDataAuthenticationBeforeDecode(t *testing.T) {
	p, key := relayCompressionFixture()
	encoded := bytes.Repeat([]byte{0x80, 1}, 40)
	raw, selected, err := sealRelayCompressedDataWithReader(p, key, encoded, 600, bytes.NewReader(bytes.Repeat([]byte{7}, 12)))
	if err != nil || !selected || len(raw) != len(encoded)+RelayCompressionOverhead {
		t.Fatalf("seal len=%d selected=%v err=%v", len(raw), selected, err)
	}
	// Transport does not reinterpret or suppress identical native retries.
	for i := 0; i < 3; i++ {
		got, original, err := OpenRelayCompressedData(p, key, raw)
		if err != nil || original != 600 || !bytes.Equal(got, encoded) {
			t.Fatalf("open=%x original=%d err=%v", got, original, err)
		}
	}
	for i := range raw {
		bad := bytes.Clone(raw)
		bad[i] ^= 1
		if _, _, err := OpenRelayCompressedData(p, key, bad); err == nil {
			t.Fatalf("accepted mutation at %d", i)
		}
	}
	for n := 0; n < len(raw); n++ {
		if _, _, err := OpenRelayCompressedData(p, key, raw[:n]); err == nil {
			t.Fatalf("accepted truncation %d", n)
		}
	}
	for _, name := range []string{"login", "uin", "player", "stage", "socket_nonce"} {
		t.Run(name, func(t *testing.T) {
			other := p
			switch name {
			case "login":
				other.Identity[0]++
			case "uin":
				other.UIN++
			case "player":
				other.PlayerID++
			case "stage":
				other.GameID++
			case "socket_nonce":
				other.Nonce[0]++
			}
			if _, _, err := OpenRelayCompressedData(other, key, raw); err == nil {
				t.Fatal("accepted wrong context")
			}
		})
	}
	refresh := p
	refresh.Counter++
	if _, _, err := OpenRelayCompressedData(refresh, key, raw); err != nil {
		t.Fatalf("heartbeat invalidated inflight native retry: %v", err)
	}
	for _, original := range []int{0, 33, 34, 64, 114, 1025} {
		_, selected, _ := SealRelayCompressedData(p, key, encoded, original)
		if selected {
			t.Fatalf("selected non-saving or oversized original %d", original)
		}
	}
	if _, _, err := sealRelayCompressedDataWithReader(p, key, encoded, 600, bytes.NewReader(nil)); err == nil {
		t.Fatal("ignored random failure")
	}
}

func TestRelayCompressionLoginRevocationAndCounter(t *testing.T) {
	p, key := relayCompressionFixture()
	session, err := NewSecureNextMapSession(key, p.Identity)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := SealRelayCompressionControl(p, key)
	opened, err := session.OpenRelayCompressionControl(raw)
	if err != nil || !session.AcceptRelayCompressionControl(opened) {
		t.Fatalf("first hello: %v", err)
	}
	if session.AcceptRelayCompressionControl(opened) {
		t.Fatal("replayed hello refreshed lease")
	}
	ack, err := session.SealRelayCompressionAck(opened)
	if err != nil {
		t.Fatal(err)
	}
	a, err := OpenRelayCompressionControl(ack, key)
	if err != nil || a.Kind != RelayCompressionAck || a.Counter != p.Counter {
		t.Fatalf("ack %v %v", a, err)
	}
	changed := p
	changed.GameID++
	changed.Counter++
	if !session.AcceptRelayCompressionControl(changed) || session.AcceptRelayCompressionControl(p) {
		t.Fatal("counter did not survive stage change")
	}
	sealer, err := session.NewRelayCompressionSealer(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, chosen, err := sealer.Seal([]byte{1}, 600); err != nil || !chosen {
		t.Fatalf("cached encoder: chosen=%t err=%v", chosen, err)
	}
	session.Close()
	if _, err := session.OpenRelayCompressionControl(raw); err == nil {
		t.Fatal("revoked hello accepted")
	}
	if _, err := session.SealRelayCompressionAck(p); err == nil {
		t.Fatal("revoked ack emitted")
	}
	if _, chosen, err := session.SealRelayCompressedData(p, []byte{1}, 600); err == nil || chosen {
		t.Fatal("revoked data emitted")
	}
	if _, chosen, err := sealer.Seal([]byte{1}, 600); err == nil || chosen {
		t.Fatal("cached AES context escaped login revocation")
	}
}

// Optional exact cryptographic vectors consumed by the CNG x86 executable.
func TestRelayCompressionCrossLanguageVectors(t *testing.T) {
	p, key := relayCompressionFixture()
	hello, _ := SealRelayCompressionControl(p, key)
	ackp := p
	ackp.Kind = RelayCompressionAck
	for i := range ackp.Nonce {
		ackp.Nonce[i] = byte(0xC0 + i)
	}
	ack, _ := SealRelayCompressionControl(ackp, key)
	confirmp := ackp
	confirmp.Kind = RelayCompressionConfirm
	confirm, _ := SealRelayCompressionControl(confirmp, key)
	if _, chosen, err := SealRelayCompressedData(ackp, key, []byte{1}, 600); err == nil || chosen {
		t.Fatal("challenge was mistaken for client data context")
	}
	encoded := bytes.Repeat([]byte{0x80, 1}, 40)
	data, _, err := sealRelayCompressedDataWithReader(p, key, encoded, 600, bytes.NewReader(bytes.Repeat([]byte{7}, 12)))
	if err != nil {
		t.Fatal(err)
	}
	out := os.Getenv("QQT_RELAY_VECTOR_OUT")
	if out == "" {
		return
	}
	if err := os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	vector := map[string]string{"key": hex.EncodeToString(key), "hello": hex.EncodeToString(hello), "ack": hex.EncodeToString(ack), "confirm": hex.EncodeToString(confirm), "data": hex.EncodeToString(data), "encoded": hex.EncodeToString(encoded)}
	content, err := json.MarshalIndent(vector, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "go-wire-vectors.json"), content, 0600); err != nil {
		t.Fatal(err)
	}
}
