package accountauth

import (
	"bytes"
	"testing"
)

func TestRegistrationMessageRoundTrip(t *testing.T) {
	verifier, err := NewVerifierWithReader("register8", bytes.NewReader(bytes.Repeat([]byte{0x3a}, SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := Marshal(Message{
		Type: MessageRegister, UIN: 1_234_567, Nickname: "糖糖", Gender: 1,
		LauncherVersion: 1,
		Iterations:      verifier.Iterations, Salt: verifier.Salt, StoredKey: verifier.StoredKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(frame, []byte("register8")) {
		t.Fatal("registration frame contains plaintext password")
	}
	message, err := Unmarshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	if message.Type != MessageRegister || message.UIN != 1_234_567 || message.Nickname != "糖糖" || message.Gender != 1 || message.LauncherVersion != 1 ||
		message.Iterations != verifier.Iterations || !bytes.Equal(message.Salt, verifier.Salt) || !bytes.Equal(message.StoredKey, verifier.StoredKey) {
		t.Fatalf("registration round trip = %+v", message)
	}
}
