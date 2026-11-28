package persistence

import (
	"bytes"
	"path/filepath"
	"testing"

	"qqtang/internal/accountauth"
	"qqtang/internal/protocol/game"
)

func TestCreateAccountWithClientVerifierCanLogin(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_321
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "注册玩家"
	profile.Gender = 1
	verifier, err := accountauth.NewVerifierWithReader("register8", bytes.NewReader(bytes.Repeat([]byte{0x42}, accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateAccountWithVerifier(t.Context(), uin, profile, verifier); err != nil {
		t.Fatal(err)
	}
	iterations, salt, err := store.PasswordParameters(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	nonce := bytes.Repeat([]byte{0x5c}, accountauth.NonceSize)
	proof, err := accountauth.ClientProof([]byte("register8"), salt, iterations, nonce, uin)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := store.VerifyPasswordProof(t.Context(), uin, nonce, proof)
	if err != nil || !accepted {
		t.Fatalf("registered password login accepted=%v err=%v", accepted, err)
	}
}
