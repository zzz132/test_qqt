package game

// UDPRecoveryIdentityActive checks whether an already proved UDP endpoint is
// still backed by its original login. It neither authenticates a new endpoint
// nor advances any gameplay, recovery or replay counter.
func (session *SecureNextMapSession) UDPRecoveryIdentityActive(identity [16]byte) bool {
	if session == nil {
		return false
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	return !session.closed && session.identity == identity
}
