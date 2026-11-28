package game

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// Independent domains reuse the existing password-authenticated session key,
// never its next-map/UDP nonce counters. Neither player-authored chat nor an
// unauthenticated transport edit is evidence of client-memory modification.
func integrity15MAC(key []byte, identity [16]byte, domain, content string) (string, error) {
	if len(key) != 32 || identity == ([16]byte{}) || content == "" || len(content) > 500 {
		return "", fmt.Errorf("invalid integrity15 authenticated content")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(domain))
	mac.Write(identity[:])
	mac.Write([]byte(content))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func Integrity15CommandMAC(key []byte, identity [16]byte, command string) (string, error) {
	return integrity15MAC(key, identity, "QQTang integrity15 command v1\x00", command)
}

func Integrity15NoticeMAC(key []byte, identity [16]byte, notice string) (string, error) {
	return integrity15MAC(key, identity, "QQTang integrity15 notice v1\x00", notice)
}

func (session *SecureNextMapSession) VerifyIntegrity15Command(identity [16]byte, command, tag string) bool {
	if session == nil {
		return false
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || identity != session.identity || len(tag) != 64 {
		return false
	}
	want, err := Integrity15CommandMAC(session.key[:], identity, command)
	return err == nil && hmac.Equal([]byte(want), []byte(tag))
}

func (session *SecureNextMapSession) SignIntegrity15Notice(identity [16]byte, notice string) (string, error) {
	if session == nil {
		return "", fmt.Errorf("integrity15 login unavailable")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || identity != session.identity {
		return "", fmt.Errorf("integrity15 login revoked")
	}
	return Integrity15NoticeMAC(session.key[:], identity, notice)
}
