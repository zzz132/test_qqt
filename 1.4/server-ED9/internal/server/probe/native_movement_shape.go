package probe

import "qqtang/internal/protocol/game"

// Check the wire layout before any route applies or forwards the batch. Values
// inside a well-formed movement remain opaque: this is not a speed, collision,
// actor-authority or cheating verdict. Keep DWORD IDs intact before comparison.
type nativeMovementShapeError byte

func (e nativeMovementShapeError) Error() string {
	if e == 1 {
		return "malformed PLAYER_MOVE parallel arrays"
	}
	return "malformed MOVE_BOMB fixed body"
}

func validateNativeMovementShape(dataID uint32, body []byte) error {
	switch dataID {
	case uint32(game.PlayerMoveSchema):
		if len(body) < 7 {
			return nativeMovementShapeError(1)
		}
		n := int(body[2])
		if n > 16 || len(body) != 7+22*n {
			return nativeMovementShapeError(1)
		}
	case uint32(game.RequestMoveBomb), uint32(game.NotifyPlayerMoveBomb):
		if len(body) != 20 {
			return nativeMovementShapeError(2)
		}
	}
	return nil
}
