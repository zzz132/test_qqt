package game

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
)

// NativeArchiveAuthenticatedMaxBytes is an authentication work bound. The wire
// parser must independently enforce its smaller complete-frame/body limits.
const NativeArchiveAuthenticatedMaxBytes = 64 * 1024

const nativeArchiveUploadDomain = "QQTang native archive upload command v1\x00"
const nativeArchiveNoticeDomain = "QQTang native archive upload notice v1\x00"

func nativeArchiveMAC(key []byte, identity [16]byte, payload []byte, domain string) ([sha256.Size]byte, error) {
	var tag [sha256.Size]byte
	if len(key) != 32 || identity == ([16]byte{}) || len(payload) == 0 || len(payload) > NativeArchiveAuthenticatedMaxBytes {
		return tag, fmt.Errorf("invalid native archive authenticated content")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(domain))
	mac.Write(identity[:])
	mac.Write(payload)
	copy(tag[:], mac.Sum(nil))
	return tag, nil
}

// NativeArchiveUploadMAC authenticates exact binary upload bytes, including
// their canonical scope/header and payload, with a password-derived login key.
// It does not authenticate the producer's gameplay, source inventory or Apply.
func NativeArchiveUploadMAC(key []byte, identity [16]byte, payload []byte) ([sha256.Size]byte, error) {
	return nativeArchiveMAC(key, identity, payload, nativeArchiveUploadDomain)
}

// NativeArchiveNoticeMAC has a separate direction domain for server notices.
func NativeArchiveNoticeMAC(key []byte, identity [16]byte, payload []byte) ([sha256.Size]byte, error) {
	return nativeArchiveMAC(key, identity, payload, nativeArchiveNoticeDomain)
}

// VerifyNativeArchiveUpload borrows the live login's existing key without
// exposing or copying it into an upload registry. The caller still validates
// its current authenticated UIN/socket generation and registered archive scope.
// Upload retransmission/order rules belong to that bounded archive assembler;
// no existing next-map/UDP/replay counter is read or changed here.
func (session *SecureNextMapSession) VerifyNativeArchiveUpload(identity [16]byte, payload, tag []byte) bool {
	if session == nil || len(tag) != sha256.Size {
		return false
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || identity != session.identity {
		return false
	}
	want, err := NativeArchiveUploadMAC(session.key[:], identity, payload)
	return err == nil && hmac.Equal(want[:], tag)
}

// SignNativeArchiveNotice signs exact bounded response bytes until this login
// is revoked. Closing/replacing the login and signing share the existing lock.
func (session *SecureNextMapSession) SignNativeArchiveNotice(identity [16]byte, payload []byte) ([sha256.Size]byte, error) {
	if session == nil {
		return [sha256.Size]byte{}, fmt.Errorf("native archive login unavailable")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || identity != session.identity {
		return [sha256.Size]byte{}, fmt.Errorf("native archive login revoked")
	}
	return NativeArchiveNoticeMAC(session.key[:], identity, payload)
}
