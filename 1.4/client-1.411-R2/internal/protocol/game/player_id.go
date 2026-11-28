package game

// HumanPlayerIDMaximum is the largest temporary online actor identity that
// the legacy client treats as an ordinary human actor. Its bubble and pickup
// paths use 20000 as the first non-human boundary.
const HumanPlayerIDMaximum uint16 = 19_999

// VirtualPlayerIDMinimum is reserved for server-owned virtual actors. Keep a
// one-value gap at 20000 because the legacy client compares with >= 20000.
const VirtualPlayerIDMinimum uint16 = 20_001

// IsHumanPlayerID reports whether an ID is valid for a player-controlled room
// actor in the legacy client.
func IsHumanPlayerID(id uint16) bool {
	return id != 0 && id <= HumanPlayerIDMaximum
}

// NormalizeHumanPlayerID folds a nonzero legacy ID into the human-player
// range. It is used only for seed and offline projections. Durable accounts
// retain their legacy field, while online sessions allocate their own ID.
func NormalizeHumanPlayerID(id uint16) uint16 {
	if id == 0 {
		return 0
	}
	return uint16((uint32(id)-1)%uint32(HumanPlayerIDMaximum) + 1)
}
