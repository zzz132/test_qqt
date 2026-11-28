package probe

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/contests"
	"qqtang/internal/game/equipment"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

const blastWaveNotice = "QQT_BLAST_WAVE|1"

// Role zero denotes an account-wide purchase snapshot. The normal status2
// record retains its selected role and doubles as the read-only fallback.
func blastWaveInventoryRecord(uin uint32, inventory []game.ItemInfo) string {
	var active uint8
	var wearers [2]byte
	now := time.Now()
	for _, item := range inventory {
		palette := authoreditems.BlastWavePalette(uint32(item.ItemID))
		if palette == 0 || !item.ActiveAt(now) {
			continue
		}
		active |= 1 << (palette - 1)
		if item.ItemStatus == game.ItemStatusActive {
			wearers[palette-1] = item.ItemRoleID
		}
	}
	return fmt.Sprintf("QQT_BLAST_WAVE_EQUIP|1|%d|0|0|%d|ok|%d|%d", uin, active, wearers[0], wearers[1])
}

func equippedBlastWave(assignments []equipment.Assignment, role byte) uint16 {
	for _, item := range assignments {
		if item.Slot == equipment.SlotBlastWave && item.RoleID == role && authoreditems.IsBlastWave(uint32(item.ItemID)) {
			return item.ItemID
		}
	}
	return 0
}

func (server *Server) matchBlastWaves(roster []contests.NativeDataPlayer) map[uint16]byte {
	if server.playerStore == nil {
		return nil
	}
	colors := make(map[uint16]byte)
	for _, player := range roster {
		if player.UIN == 0 {
			continue
		}
		assignments, err := server.playerStore.LoadEquipment(context.Background(), player.UIN)
		if err != nil {
			server.log(logEvent{Level: "warn", Event: "blast_wave_snapshot_failed", AccountID: fmt.Sprint(player.UIN), ErrorContext: err.Error()})
			continue
		}
		if id := equippedBlastWave(assignments, player.RoleID); id != 0 {
			colors[player.PlayerID] = authoreditems.BlastWavePalette(uint32(id))
		}
	}
	return colors
}

func (server *Server) blastWavePrefix(matchID uint32, recipient *connectionSession, template []byte) []byte {
	if recipient == nil || !recipient.blastWaveReady.Load() {
		return nil
	}
	round := server.activityRound(matchID)
	if round == nil {
		return nil
	}
	round.mu.Lock()
	defer round.mu.Unlock()
	if round.wireID() == 0 {
		return nil
	}
	var value strings.Builder
	fmt.Fprintf(&value, "%s|%d", blastWaveNotice, round.wireID())
	for player, color := range round.blastWaves {
		fmt.Fprintf(&value, "|%d:%d", player, color)
	}
	packet, err := game.BuildLocalRawSectionChatNotification(template, value.String())
	if err != nil {
		return nil
	}
	return packet
}

func (server *Server) roomBlastWaveRecord(snapshot roomstate.Snapshot) string {
	var record strings.Builder
	fmt.Fprintf(&record, "QQT_BLAST_WAVE_ROOM|1|%d", snapshot.RoomID)
	for _, member := range snapshot.Members {
		live := server.liveRoomSessionForPlayer(snapshot.RoomID, member.PlayerID)
		if live == nil || member.SeatID == 0 || member.SeatID > roomstate.RoomSeatCount {
			continue
		}
		uin := live.liveUIN.Load()
		assignments, err := server.playerStore.LoadEquipment(context.Background(), uin)
		if err != nil {
			continue
		}
		color := authoreditems.BlastWavePalette(uint32(equippedBlastWave(assignments, member.RoleID)))
		if color != 0 {
			fmt.Fprintf(&record, "|%d:%d:%d:%d", member.SeatID-1, uin, member.RoleID, color)
		}
	}
	return record.String()
}

func (server *Server) handleBlastWaveCommand(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_blast_wave"}
	if session == nil || session.UIN == 0 {
		return result
	}
	if len(args) == 3 && args[1] == "ready" && args[2] == "1" {
		session.blastWaveReady.Store(true)
		return result
	}
	if inRoom && len(args) == 3 && args[1] == "room" && server.playerStore != nil {
		roomID, err := strconv.ParseUint(args[2], 10, 16)
		if err != nil || roomID == 0 || uint16(roomID) != session.RoomID {
			return result
		}
		session.blastWaveReady.Store(true)
		result.postResponse = func() {
			_, snapshot, valid := server.confirmedPlayerRoom(session)
			if !valid || snapshot.RoomID != uint16(roomID) || snapshot.Phase != roomstate.PhasePreparing {
				return
			}
			record := server.roomBlastWaveRecord(snapshot)
			server.sendChatNotifications([]*connectionSession{session}, "qqt_blast_wave_room", func(template []byte) ([]byte, error) {
				return game.BuildLocalRawSectionChatNotification(template, record)
			})
		}
		return result
	}
	if inRoom || !session.blastWaveReady.Load() || server.playerStore == nil || len(args) < 3 {
		return result
	}
	role, err := strconv.ParseUint(args[2], 10, 8)
	if err != nil || role == 0 || role > 250 {
		return result
	}
	ctx := context.Background()
	status := "ok"
	action := args[1]
	extended := action == "status2" || action == "equip2" || action == "remove2"
	if extended {
		action = action[:len(action)-1]
	}
	switch {
	case len(args) == 3 && action == "status":
	case len(args) == 4 && action == "equip":
		item, err := strconv.ParseUint(args[3], 10, 16)
		if err != nil || !authoreditems.IsBlastWave(uint32(item)) || server.contest(session.CurrentGameID) != nil {
			status = "unavailable"
		} else if err := server.playerStore.ApplyEquipmentChanges(ctx, session.UIN, []equipment.Change{{
			RoleID: byte(role), Slot: equipment.SlotBlastWave, ItemID: uint16(item), Equipped: true,
		}}); err != nil {
			status = "unavailable"
		}
	case len(args) == 3 && action == "remove":
		assignments, err := server.playerStore.LoadEquipment(ctx, session.UIN)
		if err != nil || server.contest(session.CurrentGameID) != nil {
			status = "unavailable"
		} else if id := equippedBlastWave(assignments, byte(role)); id != 0 {
			if err := server.playerStore.ApplyEquipmentChanges(ctx, session.UIN, []equipment.Change{{
				RoleID: byte(role), Slot: equipment.SlotBlastWave, ItemID: id,
			}}); err != nil {
				status = "unavailable"
			}
		}
	default:
		return result
	}
	assignments, equipErr := server.playerStore.LoadEquipment(ctx, session.UIN)
	profile, profileErr := server.playerStore.Load(ctx, session.UIN)
	if equipErr != nil || profileErr != nil {
		status = "unavailable"
	}
	active := uint8(0)
	for _, item := range profile.Inventory {
		if item.ActiveAt(time.Now()) {
			if palette := authoreditems.BlastWavePalette(uint32(item.ItemID)); palette != 0 {
				active |= 1 << (palette - 1)
			}
		}
	}
	record := fmt.Sprintf("%s|%d|%d|%d|%d|%s", "QQT_BLAST_WAVE_EQUIP|1", session.UIN, role,
		equippedBlastWave(assignments, byte(role)), active, status)
	if extended {
		var wearers [2]byte
		for _, assignment := range assignments {
			if assignment.Slot != equipment.SlotBlastWave {
				continue
			}
			if palette := authoreditems.BlastWavePalette(uint32(assignment.ItemID)); palette != 0 && active&(1<<(palette-1)) != 0 {
				wearers[palette-1] = assignment.RoleID
			}
		}
		record += fmt.Sprintf("|%d|%d", wearers[0], wearers[1])
	}
	result.postResponse = func() {
		server.sendChatNotifications([]*connectionSession{session}, result.result, func(template []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(template, record)
		})
	}
	return result
}

func (server *Server) storeBlastWaves(matchID uint32, colors map[uint16]byte) {
	if round := server.activityRound(matchID); round != nil {
		round.mu.Lock()
		round.blastWaves = colors
		round.mu.Unlock()
	}
}
