package persistence

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"qqtang/internal/accountauth"
	"qqtang/internal/protocol/game"
)

func TestRegistrationIPLimitAndReview(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	verifier, err := accountauth.NewVerifierWithReader("register8", bytes.NewReader(bytes.Repeat([]byte{1}, accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "测试注册"
	submit := func(uin uint32, approval bool) error {
		return store.SubmitRegistration(t.Context(), uin, "192.0.2.1", profile, verifier, 1, approval)
	}
	if err := submit(1001, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PasswordParameters(t.Context(), 1001); err == nil {
		t.Fatal("pending account can log in")
	}
	if err := submit(1002, false); !errors.Is(err, ErrRegistrationLimit) {
		t.Fatalf("limit result: %v", err)
	}
	requests, err := store.PendingRegistrations(t.Context())
	if err != nil || len(requests) != 1 || requests[0].UIN != 1001 {
		t.Fatalf("pending: %+v, %v", requests, err)
	}
	if err := store.ReviewRegistration(t.Context(), 1001, false); err != nil {
		t.Fatal(err)
	}
	if err := submit(1002, true); err != nil {
		t.Fatalf("rejection did not release slot: %v", err)
	}
	if err := store.ReviewRegistration(t.Context(), 1002, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PasswordParameters(t.Context(), 1002); err != nil {
		t.Fatalf("approved account cannot log in: %v", err)
	}
	if err := submit(1003, false); !errors.Is(err, ErrRegistrationLimit) {
		t.Fatalf("approved slot not counted: %v", err)
	}
	if err := store.ReviewRegistration(t.Context(), 1002, true); !errors.Is(err, ErrRegistrationNotPending) {
		t.Fatalf("double review: %v", err)
	}
}
