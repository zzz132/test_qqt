package persistence

import (
	"context"

	"qqtang/internal/accountauth"
)

// VerifyPasswordProofWithSessionKey keeps verifier recovery inside the player
// store and returns only per-login material after an accepted proof. The key
// is transient: do not save it in SQLite, profile JSON, capture, or logging.
func (store *PlayerStore) VerifyPasswordProofWithSessionKey(ctx context.Context, uin uint32, nonce, proof []byte) ([]byte, bool, error) {
	verifier, err := store.loadPasswordVerifier(ctx, uin)
	if err != nil {
		return nil, false, err
	}
	key, accepted := accountauth.VerifyProofWithSessionKey(verifier, nonce, uin, proof)
	return key, accepted, nil
}
