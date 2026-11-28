package game

import (
	"bytes"
	"encoding/hex"
	"sync"
	"testing"
)

func archiveAuthFixture() ([]byte, [16]byte, []byte) {
	key := make([]byte, 32)
	var identity [16]byte
	for i := range key {
		key[i] = byte(i)
	}
	for i := range identity {
		identity[i] = byte(0xa0 + i)
	}
	return key, identity, []byte{'N', 'J', 'R', '1', 0, 1, 0xf0, 0xff, 0, 'c', 'h', 'u', 'n', 'k'}
}

func TestNativeArchiveAuthIndependentBinaryGoldens(t *testing.T) {
	key, identity, binary := archiveAuthFixture()
	limit := make([]byte, 65536)
	for i := range limit {
		limit[i] = byte(i*29 + 7)
	}
	// Exact independent Python hmac/hashlib values, including NUL domain and
	// binary bytes; the JSON generation script is retained with the review.
	for _, tc := range []struct {
		name           string
		body           []byte
		upload, notice string
	}{
		{"binary", binary, "4716952d5a909794da54488be54538d2bada1d77b13d21c057e0a090fb6ab29f", "69dc23bdb1905f5304f49a927da4b0035e15509b665f80481b7a09d4701cde16"},
		{"limit", limit, "2263d5bf01fc480255ba5c6d7d9dbfb8080700ead66b0ed75e3ba05ab51b62d6", "90e90a54727e34d7eaf5724bab6b24ae8b5a02fccbebada6d24cd987396fc85c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upload, err := NativeArchiveUploadMAC(key, identity, tc.body)
			if err != nil || hex.EncodeToString(upload[:]) != tc.upload {
				t.Fatalf("upload vector %x %v", upload, err)
			}
			notice, err := NativeArchiveNoticeMAC(key, identity, tc.body)
			if err != nil || hex.EncodeToString(notice[:]) != tc.notice {
				t.Fatalf("notice vector %x %v", notice, err)
			}
			login, err := NewSecureNextMapSession(key, identity)
			if err != nil || !login.VerifyNativeArchiveUpload(identity, tc.body, upload[:]) || login.VerifyNativeArchiveUpload(identity, tc.body, notice[:]) {
				t.Fatal("login authentication/direction separation", err)
			}
			got, err := login.SignNativeArchiveNotice(identity, tc.body)
			if err != nil || got != notice {
				t.Fatal("login notice differs from independent vector", err)
			}
		})
	}
}

func TestNativeArchiveAuthRejectsModifiedBinaryAndRevokedLogin(t *testing.T) {
	key, identity, payload := archiveAuthFixture()
	login, _ := NewSecureNextMapSession(key, identity)
	tag, _ := NativeArchiveUploadMAC(key, identity, payload)
	for i := range payload {
		changed := bytes.Clone(payload)
		changed[i] ^= 1
		if login.VerifyNativeArchiveUpload(identity, changed, tag[:]) {
			t.Fatalf("modified byte %d authenticated", i)
		}
	}
	foreign := identity
	foreign[15] ^= 1
	if login.VerifyNativeArchiveUpload(foreign, payload, tag[:]) {
		t.Fatal("foreign login identity authenticated")
	}
	if _, err := login.SignNativeArchiveNotice(foreign, payload); err == nil {
		t.Fatal("foreign login signed")
	}
	otherKey := bytes.Clone(key)
	otherKey[0] ^= 1
	otherLogin, _ := NewSecureNextMapSession(otherKey, identity)
	if otherLogin.VerifyNativeArchiveUpload(identity, payload, tag[:]) {
		t.Fatal("old key authenticated after key replacement")
	}
	legacyTag, _ := Integrity15CommandMAC(key, identity, string(payload))
	legacy, _ := hex.DecodeString(legacyTag)
	if login.VerifyNativeArchiveUpload(identity, payload, legacy) {
		t.Fatal("another command domain authenticated an archive")
	}
	login.received, login.udpReceived, login.udpTransport = 11, 12, 13
	login.peerReceived, login.peerResponse, login.relayCodecReceived = 14, 15, 16
	if !login.VerifyNativeArchiveUpload(identity, payload, tag[:]) {
		t.Fatal("valid retransmission did not authenticate")
	}
	if _, err := login.SignNativeArchiveNotice(identity, payload); err != nil {
		t.Fatal(err)
	}
	if login.received != 11 || login.udpReceived != 12 || login.udpTransport != 13 || login.peerReceived != 14 || login.peerResponse != 15 || login.relayCodecReceived != 16 {
		t.Fatal("archive authentication changed existing replay/transport counters")
	}
	login.Close()
	if login.VerifyNativeArchiveUpload(identity, payload, tag[:]) {
		t.Fatal("revoked login authenticated")
	}
	if _, err := login.SignNativeArchiveNotice(identity, payload); err == nil {
		t.Fatal("revoked login signed")
	}
	if login.key != ([32]byte{}) {
		t.Fatal("Close did not retain its existing key erasure")
	}
}

func TestNativeArchiveAuthBoundsAndNil(t *testing.T) {
	key, identity, payload := archiveAuthFixture()
	login, _ := NewSecureNextMapSession(key, identity)
	for _, tc := range []struct {
		key      []byte
		identity [16]byte
		body     []byte
	}{
		{nil, identity, payload}, {key[:31], identity, payload}, {append(bytes.Clone(key), 1), identity, payload},
		{key, [16]byte{}, payload}, {key, identity, nil}, {key, identity, make([]byte, NativeArchiveAuthenticatedMaxBytes+1)},
	} {
		if tag, err := NativeArchiveUploadMAC(tc.key, tc.identity, tc.body); err == nil || tag != ([32]byte{}) {
			t.Fatal("invalid upload returned a usable tag")
		}
		if tag, err := NativeArchiveNoticeMAC(tc.key, tc.identity, tc.body); err == nil || tag != ([32]byte{}) {
			t.Fatal("invalid notice returned a usable tag")
		}
	}
	for _, bad := range [][]byte{nil, make([]byte, 31), make([]byte, 32), make([]byte, 33)} {
		if login.VerifyNativeArchiveUpload(identity, payload, bad) {
			t.Fatal("invalid tag authenticated")
		}
	}
	var absent *SecureNextMapSession
	if absent.VerifyNativeArchiveUpload(identity, payload, make([]byte, 32)) {
		t.Fatal("nil login authenticated")
	}
	if _, err := absent.SignNativeArchiveNotice(identity, payload); err == nil {
		t.Fatal("nil login signed")
	}
}

func TestNativeArchiveAuthConcurrentClose(t *testing.T) {
	key, identity, payload := archiveAuthFixture()
	login, _ := NewSecureNextMapSession(key, identity)
	tag, _ := NativeArchiveUploadMAC(key, identity, payload)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			for j := 0; j < 64; j++ {
				login.VerifyNativeArchiveUpload(identity, payload, tag[:])
				login.SignNativeArchiveNotice(identity, payload)
			}
		}()
	}
	close(start)
	login.Close()
	workers.Wait()
	if login.VerifyNativeArchiveUpload(identity, payload, tag[:]) {
		t.Fatal("authentication after Close returned")
	}
	if _, err := login.SignNativeArchiveNotice(identity, payload); err == nil {
		t.Fatal("signing after Close returned")
	}
}
