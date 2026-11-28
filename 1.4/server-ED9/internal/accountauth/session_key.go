package accountauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
)

// ClientProofWithSessionKey derives a domain-separated per-login key without
// transmitting it. The existing proof wire format is unchanged. The random
// challenge binds the key to this login; neither public proof nor the database
// verifier can be used as the encryption key.
func ClientProofWithSessionKey(password, salt []byte, iterations uint32, nonce []byte, uin uint32) (proof, sessionKey []byte, err error) {
	if len(password) < 6 || len(password) > 16 || iterations < 100_000 || iterations > 2_000_000 || len(salt) < SaltSize || len(salt) > 64 || len(nonce) != NonceSize || uin == 0 {
		return nil, nil, fmt.Errorf("local account proof parameters are invalid")
	}
	for _, value := range password {
		if value < 0x21 || value > 0x7e {
			return nil, nil, fmt.Errorf("local account password must contain printable ASCII characters only")
		}
	}
	salted := DeriveKey(password, salt, iterations)
	defer clear(salted)
	clientKey := hmacBytes(salted, []byte("Client Key"))
	defer clear(clientKey)
	stored := sha256.Sum256(clientKey)
	signature := authSignature(stored[:], nonce, uin)
	defer clear(signature)
	proof = make([]byte, KeySize)
	for index := range proof {
		proof[index] = clientKey[index] ^ signature[index]
	}
	return proof, deriveAdventureSessionKey(clientKey, nonce, uin), nil
}

// VerifyProofWithSessionKey recovers Client Key solely to validate the existing
// SCRAM-style proof and derive the same session key. Invalid proofs return no
// material. Callers must clear a returned key when its lifetime ends and must
// never log it or serialize it in login results.
func VerifyProofWithSessionKey(verifier Verifier, nonce []byte, uin uint32, proof []byte) (sessionKey []byte, accepted bool) {
	if verifier.Validate() != nil || len(nonce) != NonceSize || len(proof) != KeySize || uin == 0 {
		return nil, false
	}
	signature := authSignature(verifier.StoredKey, nonce, uin)
	defer clear(signature)
	clientKey := make([]byte, KeySize)
	defer clear(clientKey)
	for index := range clientKey {
		clientKey[index] = proof[index] ^ signature[index]
	}
	stored := sha256.Sum256(clientKey)
	if subtle.ConstantTimeCompare(stored[:], verifier.StoredKey) != 1 {
		return nil, false
	}
	return deriveAdventureSessionKey(clientKey, nonce, uin), true
}

func deriveAdventureSessionKey(clientKey, nonce []byte, uin uint32) []byte {
	mac := hmac.New(sha256.New, clientKey)
	mac.Write([]byte("QQTang adventure transport v1\x00"))
	var identity [4]byte
	binary.BigEndian.PutUint32(identity[:], uin)
	mac.Write(identity[:])
	mac.Write(nonce)
	return mac.Sum(nil)
}

// AdventureSessionID identifies a login without disclosing its secret key.
func AdventureSessionID(sessionKey []byte) ([16]byte, error) {
	var identity [16]byte
	if len(sessionKey) != KeySize {
		return identity, fmt.Errorf("adventure session key must have %d bytes", KeySize)
	}
	mac := hmac.New(sha256.New, sessionKey)
	mac.Write([]byte("QQTang adventure session id v1\x00"))
	copy(identity[:], mac.Sum(nil))
	return identity, nil
}
