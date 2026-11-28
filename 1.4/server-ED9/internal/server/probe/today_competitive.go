package probe

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"strconv"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/protocol/game"
)

func (server *Server) todayCompetitiveAt(at time.Time) (uint32, error) {
	day, _ := adventurereward.DayAt(at)
	server.dailyAdventure.mu.Lock()
	defer server.dailyAdventure.mu.Unlock()
	if server.dailyAdventure.competitiveDay == day {
		return server.dailyAdventure.competitiveMode, nil
	}
	var mode uint32
	if server.playerStore != nil {
		var err error
		mode, err = server.playerStore.EnsureDailyCompetitiveMode(context.Background(), day)
		if err != nil {
			return 0, err
		}
	} else {
		// Offline captures have no durable database; retain one process-local draw.
		pool := [...]uint32{1, 2, 3, 4, 5, 6, 7, 8, 13}
		index, err := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
		if err != nil {
			return 0, err
		}
		mode = pool[index.Int64()]
	}
	server.dailyAdventure.competitiveDay, server.dailyAdventure.competitiveMode = day, mode
	return mode, nil
}

// Snapshot of the same durable day's choice pinned by GAME_BEGIN.
func (server *Server) handleTodayCompetitiveCommand(session *connectionSession, response []byte, args []string) protocolMessageResult {
	if len(args) != 3 || args[1] != "sync" || session == nil || session.UIN == 0 {
		return protocolMessageResult{handled: true, response: response, result: "qqt_today_competitive_invalid_request"}
	}
	requestID, err := strconv.ParseUint(args[2], 10, 32)
	if err != nil || requestID == 0 {
		return protocolMessageResult{handled: true, response: response, result: "qqt_today_competitive_invalid_request"}
	}
	now := time.Now()
	mode, err := server.todayCompetitiveAt(now)
	if err != nil {
		return protocolMessageResult{handled: true, response: response, result: "qqt_today_competitive_unavailable"}
	}
	// Scope delayed replies to the requesting account/room and expire cached UI
	// state after 30 seconds. Only the authenticated server notice queue accepts it.
	_, reset := adventurereward.DayAt(now)
	lifetime := min(int64(30), max(int64(1), int64(reset.Sub(now).Seconds())))
	message := fmt.Sprintf("QQT_COMPETITIVE_TODAY|%d|%d|%d|%d|%d", requestID, session.UIN, session.RoomID, mode, lifetime)
	return protocolMessageResult{handled: true, response: response, result: "qqt_today_competitive", postResponse: func() {
		server.sendChatNotifications([]*connectionSession{session}, "qqt_today_competitive_state", func(template []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(template, message)
		})
	}}
}
