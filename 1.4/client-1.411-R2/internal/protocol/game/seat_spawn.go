package game

// Competitive games with no remote continuation use the otherwise empty
// continuation hash to carry versioned map point indices in Players order.
// The native GAME_BEGIN and replay layouts keep their original size.
const seatSpawnSignature = "QQTSPWN1"

func (data *GameBeginData) SetSeatSpawns(points []byte) {
	copy(data.FileHash[:8], seatSpawnSignature)
	copy(data.FileHash[8:], points)
}

func (data GameBeginData) SeatSpawns() []byte {
	if data.ContinueID != NoRemoteContinueFileID || string(data.FileHash[:8]) != seatSpawnSignature {
		return nil
	}
	return data.FileHash[8 : 8+len(data.Players)]
}
