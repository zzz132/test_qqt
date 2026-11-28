package game

import (
	"bytes"
	"testing"
)

func TestIntegrity15HMACMatchesIndependentGoldenAndSeparatesDirectionAndLogin(t *testing.T) {
	key := bytes.Repeat([]byte{0x51}, 32)
	identity := [16]byte{1}
	command := "integrity15 report bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb 1000001 77 78 1 7fff 7532740f7e0f32006a2b34740f0f7e"
	notice := "QQT_I15|1000001|ACK|bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb|1|no_confirmed_change|"
	// Independently generated with Python's standard hmac/hashlib, then
	// cross-checked by the native CNG fixture, including the domain's NUL.
	const commandMAC = "a54ab91cec7ccbc106557f9bacb381d1d20bc762ec062d552e977cf848a523b1"
	const noticeMAC = "a58b22ab7a15e6490263a6f69857712fa4bef4c5a0330f82c3dc4512448dc553"
	if got, err := Integrity15CommandMAC(key, identity, command); err != nil || got != commandMAC {
		t.Fatal(got, err)
	}
	if got, err := Integrity15NoticeMAC(key, identity, notice); err != nil || got != noticeMAC {
		t.Fatal(got, err)
	}
	session, err := NewSecureNextMapSession(key, identity)
	if err != nil || !session.VerifyIntegrity15Command(identity, command, commandMAC) {
		t.Fatal("real login key did not authenticate the native report", err)
	}
	if session.VerifyIntegrity15Command(identity, command+"0", commandMAC) ||
		session.VerifyIntegrity15Command([16]byte{2}, command, commandMAC) ||
		session.VerifyIntegrity15Command(identity, notice, noticeMAC) ||
		session.VerifyIntegrity15Command(identity, command, "") {
		t.Fatal("modified content, foreign login, reflected notice or unsigned report accepted")
	}
	if got, err := session.SignIntegrity15Notice(identity, notice); err != nil || got != noticeMAC {
		t.Fatal(got, err)
	}
	if session.received != 0 || session.udpReceived != 0 || session.peerReceived != 0 || session.relayCodecReceived != 0 {
		t.Fatal("new HMAC path changed an existing next-map/UDP/relay replay counter")
	}
	session.Close()
	if session.VerifyIntegrity15Command(identity, command, commandMAC) {
		t.Fatal("revoked login continued authenticating evidence")
	}
	if _, err = session.SignIntegrity15Notice(identity, notice); err == nil {
		t.Fatal("revoked login continued signing ACK")
	}
}
