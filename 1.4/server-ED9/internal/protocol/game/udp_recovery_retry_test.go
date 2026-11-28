package game

import (
	"bytes"
	"testing"
	"time"
)

func TestUDPRecoveryDelayedChallengeSurvivesRetry(t *testing.T) {
	key := make([]byte, 32)
	p := UDPRecoveryPacket{Kind: UDPRecoveryProbe, Identity: [16]byte{1}, UIN: 1000001, PlayerID: 1, Counter: 1, Nonce: [16]byte{7: 1}}
	session, err := NewSecureNextMapSession(key, p.Identity)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	probe, _ := SealUDPRecovery(p, key)
	challenge, _, err := session.RecoverUDPEndpoint(probe, "relay|source", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	retried, changed, err := session.RecoverUDPEndpoint(probe, "relay|source", now.Add(3*time.Second), nil)
	if err != nil || changed || !bytes.Equal(challenge, retried) {
		t.Fatalf("lost/delayed challenge retry was not idempotent: changed=%v err=%v", changed, err)
	}
	confirmation, _ := OpenUDPRecovery(challenge, key)
	confirmation.Kind = UDPRecoveryConfirm
	confirm, _ := SealUDPRecovery(confirmation, key)
	commits := 0
	_, changed, err = session.RecoverUDPEndpoint(confirm, "relay|source", now.Add(6*time.Second), func(UDPRecoveryPacket, bool) bool { commits++; return true })
	if err != nil || !changed || commits != 1 {
		t.Fatalf("delayed return path did not recover: changed=%v commits=%d err=%v", changed, commits, err)
	}
}

func TestUDPRecoveryLostControlPacketsDoNotRecommit(t *testing.T) {
	for _, loss := range []string{"probe", "challenge", "confirmation", "ack", "ack_then_confirmation_retry"} {
		t.Run(loss, func(t *testing.T) {
			key := make([]byte, 32)
			p := UDPRecoveryPacket{Kind: UDPRecoveryProbe, Identity: [16]byte{1}, UIN: 1000001, PlayerID: 1, Counter: 1, Nonce: [16]byte{7: 1}}
			session, err := NewSecureNextMapSession(key, p.Identity)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Unix(1000, 0)
			commits := 0
			commit := func(UDPRecoveryPacket, bool) bool { commits++; return true }
			probe, _ := SealUDPRecovery(p, key)
			var challenge, confirm []byte
			if loss != "probe" {
				challenge, _, err = session.RecoverUDPEndpoint(probe, "relay|source", now, commit)
				if err != nil {
					t.Fatal(err)
				}
				ch, _ := OpenUDPRecovery(challenge, key)
				ch.Kind = UDPRecoveryConfirm
				confirm, _ = SealUDPRecovery(ch, key)
			}
			if loss == "ack" || loss == "ack_then_confirmation_retry" {
				// Endpoint committed, but the client did not receive its ACK.
				_, changed, err := session.RecoverUDPEndpoint(confirm, "relay|source", now.Add(time.Second), commit)
				if err != nil || !changed || commits != 1 {
					t.Fatal("initial confirmation did not commit")
				}
			}
			retry := probe
			if loss == "ack_then_confirmation_retry" {
				retry = confirm
			}
			reply, changed, err := session.RecoverUDPEndpoint(retry, "relay|source", now.Add(3*time.Second), commit)
			if err != nil || changed {
				t.Fatalf("retry unexpectedly changed routing: %v", err)
			}
			parsed, err := OpenUDPRecovery(reply, key)
			if err != nil {
				t.Fatal(err)
			}
			if commits == 1 {
				if parsed.Kind != UDPRecoveryAck {
					t.Fatal("lost ACK was not recovered")
				}
			} else {
				if parsed.Kind != UDPRecoveryChallenge || (len(challenge) != 0 && !bytes.Equal(reply, challenge)) {
					t.Fatal("retry replaced the pending challenge")
				}
				parsed.Kind = UDPRecoveryConfirm
				confirm, _ = SealUDPRecovery(parsed, key)
				_, changed, err = session.RecoverUDPEndpoint(confirm, "relay|source", now.Add(4*time.Second), commit)
				if err != nil || !changed || commits != 1 {
					t.Fatal("lost control packet prevented recovery")
				}
			}
			// Even a valid repeated confirmation only resends an ACK. A burst is
			// rate limited, and neither retry can reset the gameplay generation.
			_, changed, err = session.RecoverUDPEndpoint(confirm, "relay|source", now.Add(5*time.Second), commit)
			if err != nil || changed || commits != 1 {
				t.Fatal("idempotent confirmation changed the endpoint twice")
			}
			if _, _, err = session.RecoverUDPEndpoint(confirm, "relay|source", now.Add(5*time.Second), commit); err == nil {
				t.Fatal("confirmation retries were not rate limited")
			}
			p.Counter++
			fresh, _ := SealUDPRecovery(p, key)
			if _, _, err = session.RecoverUDPEndpoint(fresh, "relay|new-source", now.Add(6*time.Second), commit); err != nil {
				t.Fatal(err)
			}
			if _, _, err = session.RecoverUDPEndpoint(confirm, "relay|source", now.Add(7*time.Second), commit); err == nil || commits != 1 {
				t.Fatal("superseded confirmation revived an old flight")
			}
		})
	}
}

func TestUDPRecoveryRetriesCannotExtendOrMoveAChallenge(t *testing.T) {
	key := make([]byte, 32)
	p := UDPRecoveryPacket{Kind: UDPRecoveryProbe, Identity: [16]byte{1}, UIN: 1000001, PlayerID: 1, Counter: 1, Nonce: [16]byte{7: 1}}
	session, err := NewSecureNextMapSession(key, p.Identity)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	probe, _ := SealUDPRecovery(p, key)
	challenge, _, err := session.RecoverUDPEndpoint(probe, "relay|source", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"relay|other-source", "other-relay|source"} {
		if _, _, err := session.RecoverUDPEndpoint(probe, endpoint, now.Add(time.Second), nil); err == nil {
			t.Fatal("retry moved a challenge to a different return path")
		}
	}
	for _, seconds := range []int{3, 6} {
		got, _, err := session.RecoverUDPEndpoint(probe, "relay|source", now.Add(time.Duration(seconds)*time.Second), nil)
		if err != nil || !bytes.Equal(got, challenge) || !session.udpPending.expires.Equal(now.Add(8*time.Second)) {
			t.Fatal("retry changed nonce or extended challenge lifetime")
		}
	}
	if _, _, err := session.RecoverUDPEndpoint(probe, "relay|source", now.Add(8*time.Second), nil); err == nil {
		t.Fatal("expired retry was accepted")
	}
	p.Counter++
	probe, _ = SealUDPRecovery(p, key)
	if _, _, err := session.RecoverUDPEndpoint(probe, "relay|new-source", now.Add(9*time.Second), nil); err != nil {
		t.Fatal("new authenticated flight could not recover a changed NAT source")
	}
}
