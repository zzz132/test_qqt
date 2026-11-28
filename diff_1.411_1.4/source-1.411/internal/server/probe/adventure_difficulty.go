package probe

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

var errAdventureDifficultyClosed = errors.New("难度模式已取消，请使用普通探险。")

// Retain the old calendar API for wire compatibility; difficulty is retired.
func adventureDifficultyOpenAt(at time.Time) bool { return false }

func (server *Server) adventureDifficultyNow() time.Time {
	if server.adventureDifficultyClock != nil {
		return server.adventureDifficultyClock()
	}
	return time.Now()
}

func (server *Server) validateAdventureDifficultyStart(state roomstate.Snapshot) error {
	if state.Settings.GameType != roomstate.GameTypeAdventure {
		return nil
	}
	if state.Settings.AdventureDifficulty > roomstate.MaxAdventureDifficulty {
		return fmt.Errorf("探险难度无效。")
	}
	// Old cached values are neutralized by the room and start adapters, never
	// promoted to a match difficulty or a client ARM effect.
	return nil
}

func adventureDifficultyExperience(value uint32, level byte) uint32 { return value }

func (server *Server) handleAdventureDifficultyCommand(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_adventure_difficulty"}
	if !inRoom || session == nil || server.validateMatchInputConnection(session) != nil {
		return result
	}
	member, before, joined := server.worldState().PlayerRoom(sessionWorldUIN(session))
	if !joined || member.RoomID != session.RoomID || member.PlayerID != session.Profile.PlayerID {
		return result
	}
	message := ""
	if len(args) == 3 && args[1] == "sync" && args[2] == "1" {
		session.adventureDifficultyReady.Store(true)
	} else if !session.adventureDifficultyReady.Load() {
		return result
	} else if len(args) != 6 || args[1] != "set" {
		message = "难度请求无效，请刷新面板。"
	} else {
		roomID, e1 := strconv.ParseUint(args[2], 10, 16)
		instance, e2 := strconv.ParseUint(args[3], 10, 64)
		revision, e3 := strconv.ParseUint(args[4], 10, 64)
		level, e4 := strconv.ParseUint(args[5], 10, 8)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || uint16(roomID) != before.RoomID {
			message = "房间已变化，请重新打开难度面板。"
		} else if server.contestPlanForRoom(session.RoomID) != nil {
			message = "赛事使用统一的原始难度。"
		} else if level != 0 {
			message = errAdventureDifficultyClosed.Error()
		} else if _, err := server.worldState().SetAdventureDifficulty(sessionWorldUIN(session), instance, revision, byte(level)); err != nil {
			message = err.Error()
		}
	}
	current := server.roomSignupSnapshot(session.RoomID)
	uin := session.UIN
	result.postResponse = func() {
		if current.Settings.AdventureDifficulty != before.Settings.AdventureDifficulty {
			server.broadcastRoomLobbyMutation(member.SectionID, current.RoomID, false, "qqt_room_difficulty_changed")
		}
		server.sendAdventureDifficultyState(session, uin, current)
		if message != "" {
			server.sendChatNotifications([]*connectionSession{session}, "qqt_difficulty_rejected", func(template []byte) ([]byte, error) {
				return game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_DIFFICULTY|%d|ERROR|%d|%s", uin, current.RoomID, eventText(message)))
			})
		}
	}
	return result
}

func (server *Server) sendAdventureDifficultyState(session *connectionSession, uin uint32, state roomstate.Snapshot) {
	if session == nil || uin == 0 || state.RoomID == 0 || !session.adventureDifficultyReady.Load() {
		return
	}
	text := fmt.Sprintf("QQT_DIFFICULTY|%d|STATE|%d|%d|%d|%d|%d|%d|%d|%d|%d|%d|%d", uin, state.RoomID,
		state.Signup.Instance, state.Revision, state.OwnerID, session.routingPlayerID(), state.Settings.Map.MapID,
		state.Settings.GameType, state.Phase, 0, signupBit(server.contestPlanForRoom(state.RoomID) != nil), 0)
	server.sendChatNotifications([]*connectionSession{session}, "qqt_difficulty_state", func(template []byte) ([]byte, error) {
		return game.BuildLocalRawSectionChatNotification(template, text)
	})
}

func (server *Server) publishAdventureDifficultyState(state roomstate.Snapshot) {
	for _, recipient := range server.liveRoomRoutingSessions(state.RoomID) {
		server.sendAdventureDifficultyState(recipient, recipient.liveUIN.Load(), state)
	}
}

// The retired client capability must not block ordinary adventure admission.
func (server *Server) adventureDifficultyForStart(actor *connectionSession, participants []match.AdventureParticipant) (byte, error) {
	if actor == nil {
		return 0, fmt.Errorf("missing adventure actor")
	}
	if err := server.validateAdventureDifficultyStart(server.roomSignupSnapshot(actor.RoomID)); err != nil {
		return 0, err
	}
	return 0, nil
}

type adventureDifficultyStage struct {
	Stable, Wire, Map uint32
	Level             byte
}

func difficultyStage(actor *connectionSession, data game.GameBeginData, battle *match.AdventureBattle) *adventureDifficultyStage {
	return &adventureDifficultyStage{actor.CurrentGameID, data.GameID, data.MapID, 0}
}

func (stage *adventureDifficultyStage) prefix(session *connectionSession, template []byte) []byte {
	if stage == nil || session == nil || !session.adventureDifficultyReady.Load() {
		return nil
	}
	packet, err := game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_DIFFICULTY|ARM|1|%d|%d|%d|%d", stage.Stable, stage.Wire, stage.Map, stage.Level))
	if err != nil {
		return nil
	}
	return packet
}

func isAdventureDifficultyCommand(content string) bool {
	command, ok := normalizePlayerFeatureCommand(content)
	fields := strings.Fields(command)
	return ok && len(fields) != 0 && fields[0] == "pve-difficulty"
}
