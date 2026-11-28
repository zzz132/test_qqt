package probe

import (
	"context"
	"encoding/hex"
	"fmt"
	"qqtang/internal/protocol/game"
)

type matchPetSnapshot struct {
	UIN      uint32
	PlayerID uint16
	Pet      [58]byte
}

// Run on the room actor before starting. A successful room pet operation has
// already committed; use that state, not a cached connection/old room model.
func (server *Server) roomMatchPets(session *connectionSession) ([]matchPetSnapshot, error) {
	if server.playerStore == nil {
		return nil, nil
	}
	state, err := server.sessionRoom(session)
	if err != nil {
		return nil, err
	}
	var result []matchPetSnapshot
	for _, member := range state.Snapshot().Members {
		peer := server.liveRoomSessionForPlayer(session.RoomID, member.PlayerID)
		if peer == nil {
			continue
		}
		uin := peer.liveUIN.Load()
		if uin == 0 {
			continue
		}
		profile, err := server.playerStore.Load(context.Background(), uin)
		if err != nil {
			return nil, err
		}
		row := game.PlayerInfoInRoomOld{}
		if err = server.projectRoomPlayerPet(context.Background(), uin, profile.GameInfo.PetID, &row); err != nil {
			return nil, err
		}
		result = append(result, matchPetSnapshot{UIN: uin, PlayerID: member.PlayerID, Pet: row.PetBaseInfo})
	}
	return result, nil
}

func (server *Server) matchPetsPrefix(gameID uint32, template []byte) []byte {
	r := server.activityRound(gameID)
	if r == nil {
		return nil
	}
	r.mu.Lock()
	rows := append([]matchPetSnapshot(nil), r.petSnapshots...)
	r.mu.Unlock()
	var prefix []byte
	for _, row := range rows {
		message := fmt.Sprintf("QQT_MATCH_PET|1|%d|%d|%d|%s", r.wireID(), row.UIN, row.PlayerID, hex.EncodeToString(row.Pet[:]))
		packet, err := game.BuildLocalRawSectionChatNotification(template, message)
		if err == nil {
			prefix = append(prefix, packet...)
		}
	}
	return prefix
}
