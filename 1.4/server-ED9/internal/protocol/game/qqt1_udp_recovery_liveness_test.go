package game

import "testing"

func TestQQT1UDPRecoveryIdentityLiveness(t *testing.T) {
	var absent *SecureNextMapSession
	identity := [16]byte{3, 8, 7}
	if absent.UDPRecoveryIdentityActive(identity) {
		t.Fatal("nil identity is live")
	}
	session, err := NewSecureNextMapSession(make([]byte, 32), identity)
	if err != nil {
		t.Fatal(err)
	}
	if !session.UDPRecoveryIdentityActive(identity) || session.UDPRecoveryIdentityActive([16]byte{1}) {
		t.Fatal("identity check failed")
	}
	if session.received != 0 || session.udpReceived != 0 || session.udpTransport != 0 {
		t.Fatal("liveness check advanced a counter")
	}
	session.Close()
	if session.UDPRecoveryIdentityActive(identity) {
		t.Fatal("revoked identity remained live")
	}
}
