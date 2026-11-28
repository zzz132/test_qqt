package game

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func rendezvousFixture(t *testing.T) (*SecureNextMapSession, []byte, UDPRendezvousRecoveryPacket, time.Time) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	p := UDPRendezvousRecoveryPacket{UDPRecoveryPacket: UDPRecoveryPacket{Kind: UDPRecoveryProbe,
		Identity: [16]byte{1, 2, 3}, UIN: 1000001, PlayerID: 1, Counter: 1, Nonce: [16]byte{7: 1}}, TargetUIN: 1000002, TargetPlayerID: 2}
	s, err := NewSecureNextMapSession(key, p.Identity)
	if err != nil {
		t.Fatal(err)
	}
	return s, key, p, time.Unix(1000, 0)
}

func rendezvousSeal(t *testing.T, p UDPRendezvousRecoveryPacket, key []byte) []byte {
	t.Helper()
	b, err := SealUDPRendezvousRecovery(p, key)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func rendezvousConfirm(t *testing.T, b, key []byte) []byte {
	t.Helper()
	p, err := OpenUDPRendezvousRecovery(b, key)
	if err != nil || p.Kind != UDPRecoveryChallenge {
		t.Fatalf("challenge: %v", err)
	}
	p.Kind = UDPRecoveryConfirm
	return rendezvousSeal(t, p, key)
}

func TestUDPRendezvousIndependentPairAndGameplayNamespaces(t *testing.T) {
	s, key, p, now := rendezvousFixture(t)
	s.received, s.udpReceived, s.udpTransport, s.peerReceived, s.relayCodecReceived = 100, 200, 300, 400, 500
	s.udpNextProbe = now.Add(time.Hour)
	commits := 0
	commit := func(got UDPRendezvousRecoveryPacket) bool {
		if got.TargetUIN != p.TargetUIN || got.TargetPlayerID != p.TargetPlayerID {
			t.Fatal("lost target binding")
		}
		commits++
		return true
	}
	probe := rendezvousSeal(t, p, key)
	if _, err := OpenUDPRecovery(probe[10:], key); err == nil {
		t.Fatal("mode-0 accepted in gameplay key domain")
	}
	challenge, accepted, err := s.RecoverUDPRendezvous(probe, "listener-A|third-IP:4100", "room1/owner1/target2", now, commit)
	if err != nil || accepted || commits != 0 {
		t.Fatalf("probe mutated routing: %v", err)
	}
	confirm := rendezvousConfirm(t, challenge, key)
	for _, endpoint := range []string{"listener-A|third-IP:4101", "listener-B|third-IP:4100"} {
		if _, ok, e := s.RecoverUDPRendezvous(confirm, endpoint, "room1/owner1/target2", now, commit); e == nil || ok {
			t.Fatal("changed return path accepted")
		}
	}
	ack, accepted, err := s.RecoverUDPRendezvous(confirm, "listener-A|third-IP:4100", "room1/owner1/target2", now, commit)
	if err != nil || !accepted || commits != 1 {
		t.Fatalf("proof failed: %v", err)
	}
	got, err := OpenUDPRendezvousRecovery(ack, key)
	if err != nil || got.Kind != UDPRecoveryAck {
		t.Fatal("ack missing")
	}
	if s.received != 100 || s.udpReceived != 200 || s.udpTransport != 300 || s.peerReceived != 400 || s.relayCodecReceived != 500 || s.udpNextProbe != now.Add(time.Hour) {
		t.Fatal("mode-0 changed another namespace")
	}
	// A separate peer has its own exact socket and counter=1 flight.
	p.TargetUIN++
	p.TargetPlayerID++
	if _, accepted, err = s.RecoverUDPRendezvous(rendezvousSeal(t, p, key), "listener-A|third-IP:4200", "room1/owner1/target3", now, commit); err != nil || accepted {
		t.Fatalf("parallel peer counter collided: %v", err)
	}
}

func TestUDPRendezvousAuthenticatedBoundsAndDomainSeparation(t *testing.T) {
	s, key, p, now := rendezvousFixture(t)
	probe := rendezvousSeal(t, p, key)
	for _, index := range []int{4, 8, 10 + 5, 10 + 25, 10 + 35, 10 + 51} {
		bad := append([]byte(nil), probe...)
		bad[index] ^= 1
		if _, _, err := s.RecoverUDPRendezvous(bad, "ep", "ctx", now, nil); err == nil {
			t.Fatalf("tampered byte %d accepted", index)
		}
	}
	for _, slot := range s.udpRendezvous {
		if slot.replay != nil {
			t.Fatal("forgery allocated peer state")
		}
	}
	for i := 0; i < UDPRendezvousRecoveryLimit; i++ {
		p.TargetUIN = 2000000 + uint32(i)
		p.TargetPlayerID = 10 + uint16(i)
		if _, _, err := s.RecoverUDPRendezvous(rendezvousSeal(t, p, key), "ep", "ctx", now, nil); err != nil {
			t.Fatal(err)
		}
	}
	p.TargetUIN++
	p.TargetPlayerID++
	if _, _, err := s.RecoverUDPRendezvous(rendezvousSeal(t, p, key), "ep", "ctx", now, nil); err == nil {
		t.Fatal("unbounded peer allocation")
	}
	if _, _, err := s.RecoverUDPRendezvous(rendezvousSeal(t, p, key), "ep", "ctx", now.Add(16*time.Second), nil); err != nil {
		t.Fatalf("expired slot not reclaimed: %v", err)
	}
}

func TestUDPRendezvousCurrentContextDepartureAndRevocation(t *testing.T) {
	for _, change := range []string{"room", "sender-owner", "target-owner", "target-login", "source-role", "target-role", "target-left", "sender-left", "login-closed"} {
		t.Run(change, func(t *testing.T) {
			s, key, p, now := rendezvousFixture(t)
			probe := rendezvousSeal(t, p, key)
			challenge, _, err := s.RecoverUDPRendezvous(probe, "ep", "current", now, nil)
			if err != nil {
				t.Fatal(err)
			}
			confirm := rendezvousConfirm(t, challenge, key)
			context := "current"
			switch change {
			case "target-left":
				s.ClearUDPRendezvous(p.TargetUIN)
			case "sender-left":
				s.ClearUDPRendezvous(0)
			case "login-closed":
				s.Close()
			case "source-role", "target-role":
				q, _ := OpenUDPRendezvousRecovery(confirm, key)
				if change == "source-role" {
					q.PlayerID = 3
				} else {
					q.TargetPlayerID = 3
				}
				confirm = rendezvousSeal(t, q, key)
			default:
				context = change
			}
			if _, ok, e := s.RecoverUDPRendezvous(confirm, "ep", context, now, func(UDPRendezvousRecoveryPacket) bool { t.Fatal("old proof committed"); return true }); e == nil || ok {
				t.Fatal("stale confirm accepted")
			}
		})
	}
}

func TestUDPRendezvousRetryLossDeadlineAndOwnerCommit(t *testing.T) {
	s, key, p, now := rendezvousFixture(t)
	probe := rendezvousSeal(t, p, key)
	challenge, _, err := s.RecoverUDPRendezvous(probe, "ep", "ctx", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.RecoverUDPRendezvous(probe, "ep", "ctx", now, nil); err == nil {
		t.Fatal("unbounded probe responses")
	}
	retry, _, err := s.RecoverUDPRendezvous(probe, "ep", "ctx", now.Add(time.Second), nil)
	if err != nil || !bytes.Equal(retry, challenge) {
		t.Fatal("lost challenge did not retry original nonce")
	}
	confirm := rendezvousConfirm(t, challenge, key)
	commits := 0
	commit := func(UDPRendezvousRecoveryPacket) bool { commits++; return true }
	ack, ok, err := s.RecoverUDPRendezvous(confirm, "ep", "ctx", now.Add(time.Second), commit)
	if err != nil || !ok {
		t.Fatal(err)
	}
	retry, ok, err = s.RecoverUDPRendezvous(confirm, "ep", "ctx", now.Add(2*time.Second), commit)
	if err != nil || ok || commits != 1 || !bytes.Equal(retry, ack) {
		t.Fatal("lost ACK recommitted or failed retry")
	}
	if _, _, err = s.RecoverUDPRendezvous(probe, "ep", "ctx", now.Add(8*time.Second), commit); err == nil {
		t.Fatal("retry extended flight deadline")
	}
	p.Counter++
	challenge, _, err = s.RecoverUDPRendezvous(rendezvousSeal(t, p, key), "new-ep", "ctx", now.Add(9*time.Second), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err = s.RecoverUDPRendezvous(rendezvousConfirm(t, challenge, key), "new-ep", "ctx", now.Add(9*time.Second), func(UDPRendezvousRecoveryPacket) bool { return false }); err == nil || ok {
		t.Fatal("changed owner committed")
	}
}

func TestUDPRendezvousNativeVector(t *testing.T) {
	_, key, p, _ := rendezvousFixture(t)
	expected := []string{
		"51525631000f42420002515552310101020300000000000000000000000000000f42410001000000000000000100000000000000010000000000000000cf6e10a94e9505bcbfa894fcf7f46af28b279d1a4795da694010cc29a02693b7",
		"51525631000f42420002515552310201020300000000000000000000000000000f424100010000000000000001a500000000000000000000000000005a1618342b0458dbf2c48f4db299a5022724d333e36e5d1fb371a74fe8b737236c",
		"51525631000f42420002515552310301020300000000000000000000000000000f424100010000000000000001a500000000000000000000000000005ae8ed55f63c0ca340d80f237fe192c1c46fa058fd8c2e37e37144a1e25f839981",
		"51525631000f42420002515552310401020300000000000000000000000000000f424100010000000000000001a500000000000000000000000000005aa1dca7e7110bfdb6e7f3011c30a48d6ec048dc9a5f326872143736422721d29e",
	}
	for i, want := range expected {
		p.Kind = byte(i + 1)
		if i > 0 {
			p.Nonce = [16]byte{0: 0xa5, 15: 0x5a}
		}
		b := rendezvousSeal(t, p, key)
		t.Logf("QRV_GO_VECTOR kind=%d hex=%x", p.Kind, b)
		if hex.EncodeToString(b) != want {
			t.Fatalf("kind %d native wire disagreement: %x", p.Kind, b)
		}
		if len(b) != 93 || !IsUDPRendezvousRecovery(b) {
			t.Fatal("wire shape changed")
		}
		opened, err := OpenUDPRendezvousRecovery(b, key)
		if err != nil || opened != p {
			t.Fatalf("kind %d native vector rejected: %v", p.Kind, err)
		}
	}
	// The Windows ordinary-network verification records actual CNG output.
	// When supplied, authenticate those bytes with Go as a second, independent
	// consumer rather than only checking our own Seal/Open round trip.
	if path := os.Getenv("QQT_RENDEZVOUS_NATIVE_VECTORS"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var artifact struct {
			Vectors []struct {
				Kind byte   `json:"kind"`
				Hex  string `json:"hex"`
			} `json:"vectors"`
		}
		if err = json.Unmarshal(data, &artifact); err != nil || len(artifact.Vectors) != 4 {
			t.Fatalf("native vector artifact: %v", err)
		}
		for i, vector := range artifact.Vectors {
			b, err := hex.DecodeString(vector.Hex)
			if err != nil {
				t.Fatal(err)
			}
			opened, err := OpenUDPRendezvousRecovery(b, key)
			if err != nil || opened.Kind != byte(i+1) || vector.Kind != opened.Kind || vector.Hex != expected[i] {
				t.Fatalf("CNG output %d rejected or changed: %v", i, err)
			}
		}
	}
}

func TestUDPRendezvousExpiredSlotRequiresFreshNonce(t *testing.T) {
	s, key, p, now := rendezvousFixture(t)
	probe := rendezvousSeal(t, p, key)
	challenge, _, err := s.RecoverUDPRendezvous(probe, "ep", "ctx", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	oldConfirm := rendezvousConfirm(t, challenge, key)
	newChallenge, _, err := s.RecoverUDPRendezvous(probe, "ep", "ctx", now.Add(16*time.Second), nil)
	if err != nil || bytes.Equal(challenge, newChallenge) {
		t.Fatalf("expired slot did not create fresh nonce: %v", err)
	}
	if _, ok, err := s.RecoverUDPRendezvous(oldConfirm, "ep", "ctx", now.Add(16*time.Second), func(UDPRendezvousRecoveryPacket) bool { return true }); err == nil || ok {
		t.Fatal("expired slot accepted old confirm")
	}
}

func TestUDPRendezvousCloseSerializesCommit(t *testing.T) {
	s, key, p, now := rendezvousFixture(t)
	challenge, _, err := s.RecoverUDPRendezvous(rendezvousSeal(t, p, key), "ep", "ctx", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	confirm := rendezvousConfirm(t, challenge, key)
	entered, release, finished, closed := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		s.RecoverUDPRendezvous(confirm, "ep", "ctx", now, func(UDPRendezvousRecoveryPacket) bool { close(entered); <-release; return true })
	}()
	<-entered
	go func() { s.Close(); close(closed) }()
	close(release)
	for _, done := range []chan struct{}{finished, closed} {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("close/commit deadlock")
		}
	}
	if _, ok, err := s.RecoverUDPRendezvous(confirm, "ep", "ctx", now, nil); err == nil || ok {
		t.Fatal("closed login accepted")
	}
}

func TestUDPRendezvousNativeSlotChurnRetainsServerHighWater(t *testing.T) {
	// Actual CNG probe bytes from the native 8-slot churn regression: a peer
	// completed 32 flights, replaced its socket, was evicted, and returned.
	traces := []string{
		"51525631000f42420002515552310101020300000000000000000000000000000f42410001000000000000002100000000000000020000000000000000bade3c73f296f7e6d6a8a71f527885a4be325d64decf53a4bf4337649a24f71b",
		"51525631000f42420002515552310101020300000000000000000000000000000f42410001000000000000002a000000000000000b00000000000000004024a3386f5a1152675e7220ea6c650a7235e26a95e98ee75f0c3100a278792a",
	}
	if path := os.Getenv("QQT_RENDEZVOUS_NATIVE_CHURN"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var artifact struct {
			Churn []struct {
				Index int    `json:"index"`
				Hex   string `json:"hex"`
			} `json:"churn"`
		}
		if err = json.Unmarshal(data, &artifact); err != nil || len(artifact.Churn) != 2 {
			t.Fatalf("native churn artifact: %v", err)
		}
		for i, row := range artifact.Churn {
			if row.Index != i {
				t.Fatal("churn ordering changed")
			}
			traces[i] = row.Hex
		}
	}
	s, key, _, now := rendezvousFixture(t)
	var retired []byte
	commits := 0
	for i, encoded := range traces {
		probe, err := hex.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		p, err := OpenUDPRendezvousRecovery(probe, key)
		if err != nil {
			t.Fatalf("CNG probe %d failed authentication: %v", i, err)
		}
		endpoint := []string{"relay|old-socket", "relay|returned-socket"}[i]
		challenge, _, err := s.RecoverUDPRendezvous(probe, endpoint, "same-room-and-owner", now.Add(time.Duration(i)*2*time.Second), nil)
		if err != nil {
			t.Fatalf("CNG return to same peer counter=%d rejected against retained server state: %v", p.Counter, err)
		}
		confirm := rendezvousConfirm(t, challenge, key)
		if _, ok, err := s.RecoverUDPRendezvous(confirm, endpoint, "same-room-and-owner", now.Add(time.Duration(i)*2*time.Second), func(UDPRendezvousRecoveryPacket) bool { commits++; return true }); err != nil || !ok {
			t.Fatalf("CNG flight %d failed return path: %v", i, err)
		}
		if i == 0 {
			retired = confirm
		}
	}
	if commits != 2 {
		t.Fatal("returned peer did not commit exactly once")
	}
	if _, ok, err := s.RecoverUDPRendezvous(retired, "relay|old-socket", "same-room-and-owner", now.Add(3*time.Second), func(UDPRendezvousRecoveryPacket) bool { t.Fatal("retired confirm revived"); return true }); err == nil || ok {
		t.Fatal("retired confirm accepted after slot return")
	}
}
