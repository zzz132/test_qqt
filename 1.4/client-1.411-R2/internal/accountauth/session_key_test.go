package accountauth

import (
	"bytes"
	"testing"
)

func TestAdventureSessionKeyMatchesVerifiedProofAndIsPerLogin(t *testing.T) {
	password := []byte("test-password")
	verifier, err := NewVerifier(string(password))
	if err != nil {
		t.Fatal(err)
	}
	nonce := bytes.Repeat([]byte{0x31}, NonceSize)
	proof, clientKey, err := ClientProofWithSessionKey(password, verifier.Salt, verifier.Iterations, nonce, 1000001)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := ClientProof(password, verifier.Salt, verifier.Iterations, nonce, 1000001)
	if err != nil || !bytes.Equal(legacy, proof) || !VerifyProof(verifier, nonce, 1000001, proof) {
		t.Fatal("session derivation changed the verified legacy proof")
	}
	serverKey, accepted := VerifyProofWithSessionKey(verifier, nonce, 1000001, proof)
	if !accepted || len(clientKey) != KeySize || !bytes.Equal(clientKey, serverKey) {
		t.Fatal("client/server session keys disagree")
	}
	if bytes.Equal(clientKey, verifier.StoredKey) || bytes.Equal(clientKey, proof) {
		t.Fatal("public proof or verifier was used as the session key")
	}
	first, err := AdventureSessionID(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	otherNonce := bytes.Repeat([]byte{0x32}, NonceSize)
	_, secondKey, err := ClientProofWithSessionKey(password, verifier.Salt, verifier.Iterations, otherNonce, 1000001)
	if err != nil || bytes.Equal(secondKey, clientKey) {
		t.Fatal("another login reuses the session key")
	}
	second, err := AdventureSessionID(secondKey)
	if err != nil || first == second {
		t.Fatal("another login reuses the session identity")
	}
	if key, ok := VerifyProofWithSessionKey(verifier, otherNonce, 1000001, proof); ok || key != nil {
		t.Fatal("another challenge accepted the old proof")
	}
	if key, ok := VerifyProofWithSessionKey(verifier, nonce, 1000002, proof); ok || key != nil {
		t.Fatal("another UIN accepted the old proof")
	}
	proof[0] ^= 1
	if key, ok := VerifyProofWithSessionKey(verifier, nonce, 1000001, proof); ok || key != nil {
		t.Fatal("tampered proof produced secret material")
	}
}
