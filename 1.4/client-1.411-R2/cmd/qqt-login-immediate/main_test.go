package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
	"qqtang/internal/shopauth"
	"qqtang/internal/tooling/winlaunch"
)

func TestAuthenticateLocalAccountChallengeResponse(t *testing.T) {
	for _, test := range []struct {
		name     string
		password string
		wantOK   bool
		version  uint32
		badTag   bool
	}{
		{name: "correct", password: accountauth.DefaultPassword, wantOK: true},
		{name: "signed", password: accountauth.DefaultPassword, wantOK: true, version: 1},
		{name: "tampered", password: accountauth.DefaultPassword, version: 1, badTag: true},
		{name: "wrong", password: "654321", wantOK: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			verifier, err := accountauth.NewVerifier(accountauth.DefaultPassword)
			if err != nil {
				t.Fatal(err)
			}
			nonce := bytes.Repeat([]byte{0x71}, accountauth.NonceSize)
			serverErr := make(chan error, 1)
			serverKeys := make(chan []byte, 1)
			go func() {
				connection, acceptErr := acceptProbeVersion(listener, test.version)
				if acceptErr != nil {
					serverErr <- acceptErr
					return
				}
				defer connection.Close()
				hello, readErr := readAuthMessage(connection)
				if readErr != nil || hello.Type != accountauth.MessageHello {
					serverErr <- readErr
					return
				}
				if hello.ShopAuthVersion != test.version {
					serverErr <- fmt.Errorf("unexpected Hello version")
					return
				}
				var epoch int64
				if test.version != 0 {
					epoch = 1234567890
				}
				challenge, marshalErr := accountauth.Marshal(accountauth.Message{Type: accountauth.MessageChallenge, ShopAuthVersion: test.version, ShopAuthServerTime: epoch, UIN: hello.UIN, Iterations: verifier.Iterations, Salt: verifier.Salt, Nonce: nonce})
				if marshalErr != nil {
					serverErr <- marshalErr
					return
				}
				if _, writeErr := connection.Write(challenge); writeErr != nil {
					serverErr <- writeErr
					return
				}
				proof, readErr := readAuthMessage(connection)
				if readErr != nil {
					serverErr <- readErr
					return
				}
				sessionKey, accepted := accountauth.VerifyProofWithSessionKey(verifier, nonce, hello.UIN, proof.Proof)
				serverKeys <- sessionKey
				message := accountauth.Message{Type: accountauth.MessageResult, Accepted: accepted, Reason: "账号或密码错误"}
				if accepted {
					if test.version != 0 {
						accept, _ := shopauth.NegotiationTag(sessionKey, hello.UIN, 1, epoch, "accept")
						if proof.ShopAuthServerTime != epoch || proof.ShopAuthVersion != 1 || !bytes.Equal(proof.ShopAuthTag, accept) {
							serverErr <- fmt.Errorf("invalid client acceptance")
							return
						}
						message.ShopAuthVersion = 1
						message.ShopAuthServerTime = epoch
						message.ShopAuthTag, _ = shopauth.NegotiationTag(sessionKey, hello.UIN, 1, epoch, "offer")
						if test.badTag {
							message.ShopAuthTag[0] ^= 1
						}
					}
					message.Nickname = "权威昵称"
					message.Gender = 1
				}
				result, marshalErr := accountauth.Marshal(message)
				if marshalErr == nil {
					_, marshalErr = connection.Write(result)
				}
				serverErr <- marshalErr
			}()
			started := time.Now()
			profile, authErr := authenticateLocalAccount(listener.Addr().String(), winlaunch.LocalLoginCredential{UIN: 1_000_001, Password: []byte(test.password)})
			defer clear(profile.sessionKey)
			elapsed := time.Since(started)
			if err := <-serverErr; err != nil {
				t.Fatal(err)
			}
			if (authErr == nil) != test.wantOK {
				t.Fatalf("authenticate error = %v, wantOK=%v", authErr, test.wantOK)
			}
			serverKey := <-serverKeys
			defer clear(serverKey)
			if test.wantOK && (len(profile.sessionKey) != 32 || !bytes.Equal(profile.sessionKey, serverKey)) {
				t.Fatal("launcher and server did not derive the same private session key")
			}
			if !test.wantOK && (len(profile.sessionKey) != 0 || (!test.badTag && len(serverKey) != 0)) {
				t.Fatal("rejected authentication retained a session key")
			}
			if test.wantOK && (profile.Nickname != "权威昵称" || profile.Gender != 1) {
				t.Fatalf("authenticated profile = %+v", profile)
			}
			if !test.wantOK && elapsed >= 5*time.Second {
				t.Fatalf("wrong password result took %s; rejection must not use the legacy 30-second timeout", elapsed)
			}
		})
	}
}

func TestLoadFailurePayloadSelectsLastComplete1980Call(t *testing.T) {
	trace := winlaunch.SSOMessageCapture{Calls: []winlaunch.SSOMessageCall{
		{CopyDataID: 0x1980, DataLength: 3, CapturedLength: 2, PayloadHex: "0102"},
		{CopyDataID: 0x2000, DataLength: 2, CapturedLength: 2, PayloadHex: "aabb"},
		{CopyDataID: 0x1980, DataLength: 2, CapturedLength: 2, PayloadHex: "1020"},
		{CopyDataID: 0x1980, DataLength: 3, CapturedLength: 3, PayloadHex: "304050"},
	}}
	path := filepath.Join(t.TempDir(), "trace.json")
	data, err := json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	id, payload, err := loadFailurePayload(path)
	if err != nil {
		t.Fatal(err)
	}
	if id != 0x1980 || string(payload) != string([]byte{0x30, 0x40, 0x50}) {
		t.Fatalf("id=0x%X payload=%X", id, payload)
	}
}

func TestLoadFailurePayloadRejectsIncompleteTrace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.json")
	if err := os.WriteFile(path, []byte(`{"calls":[{"copy_data_id":6528,"data_length":3,"captured_length":2,"payload_hex":"0102"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadFailurePayload(path); err == nil {
		t.Fatal("expected incomplete-trace error")
	}
}

func TestStableProjectSSOReplayPayload(t *testing.T) {
	path := filepath.Join("..", "..", "configs", "sso-message-trace-stable.json")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("stable project SSO payload is not present")
	}
	copyDataID, payload, err := loadFailurePayload(path)
	if err != nil {
		t.Fatal(err)
	}
	if copyDataID != 0x1980 || len(payload) != 571 {
		t.Fatalf("stable SSO payload = id 0x%X, length %d", copyDataID, len(payload))
	}
}

func acceptAfterProbe(l net.Listener) (net.Conn, error) {
	return acceptProbeVersion(l, 0)
}
func acceptProbeVersion(l net.Listener, version uint32) (net.Conn, error) {
	c, e := l.Accept()
	if e != nil {
		return nil, e
	}
	defer c.Close()
	m, e := readAuthMessage(c)
	if e != nil {
		return nil, e
	}
	if m.Type != accountauth.MessageCompatibility || m.LauncherVersion != (launchercompat.CurrentVersion|shopauth.CapabilityProbeFlag) {
		return nil, fmt.Errorf("expected compatibility probe")
	}
	reason := "legacy"
	if version != 0 {
		reason = shopauth.CapabilityReason
	}
	b, e := accountauth.Marshal(accountauth.Message{Type: accountauth.MessageResult, Reason: reason})
	if e != nil {
		return nil, e
	}
	if _, e = c.Write(b); e != nil {
		return nil, e
	}
	return l.Accept()
}
