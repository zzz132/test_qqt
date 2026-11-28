package probe

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/protocol/game"
)

type dailyAdventureState struct {
	mu              sync.Mutex
	dayKey          string
	routeID         uint32
	competitiveDay  string
	competitiveMode uint32
}

func (server *Server) todayAdventureAt(now time.Time) (string, uint32, time.Time, error) {
	dayKey, reset := adventurereward.DayAt(now)
	server.dailyAdventure.mu.Lock()
	defer server.dailyAdventure.mu.Unlock()
	if server.dailyAdventure.dayKey == dayKey {
		return dayKey, server.dailyAdventure.routeID, reset, nil
	}
	var routeID uint32
	var err error
	if server.playerStore != nil {
		routeID, err = server.playerStore.EnsureDailyAdventureRoute(context.Background(), dayKey)
	} else {
		// Capture/fixture servers without an account database retain one draw
		// for their process. Installed game servers persist it in SQLite.
		pool := adventurereward.DailyRoutes()
		var index *big.Int
		index, err = rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
		if err == nil {
			routeID = pool[index.Int64()].ID
		}
	}
	if err != nil {
		return "", 0, time.Time{}, err
	}
	server.dailyAdventure.dayKey, server.dailyAdventure.routeID = dayKey, routeID
	return dayKey, routeID, reset, nil
}

func (server *Server) adventureCouragePolicyAt(mapID uint32, now time.Time) (adventurereward.Policy, error) {
	day, route, _, err := server.todayAdventureAt(now)
	if err != nil {
		return adventurereward.Policy{}, err
	}
	return adventurereward.ForMap(mapID, route, day), nil
}

func (server *Server) adventureCourageAwardMultiplier(session *connectionSession) float64 {
	if session != nil {
		if battle, err := server.adventureBattle(session.CurrentGameID); err == nil {
			return battle.CourageRewardPolicy().Multiplier()
		}
	}
	return 1
}

func (server *Server) handleTodayAdventureCommand(session *connectionSession, response []byte, args []string) protocolMessageResult {
	if len(args) != 3 || args[1] != "sync" || session == nil || session.UIN == 0 {
		return protocolMessageResult{handled: true, response: response, result: "qqt_today_adventure_invalid_request"}
	}
	requestID, err := strconv.ParseUint(args[2], 10, 32)
	if err != nil || requestID == 0 {
		return protocolMessageResult{handled: true, response: response, result: "qqt_today_adventure_invalid_request"}
	}
	now := time.Now()
	day, route, reset, err := server.todayAdventureAt(now)
	if err != nil {
		server.log(logEvent{Level: "error", Event: "daily_adventure_load_failed", ErrorContext: err.Error()})
		return protocolMessageResult{handled: true, response: response, result: "qqt_today_adventure_unavailable"}
	}
	// ASCII values only. The native receiver requires the reserved server
	// source/identity, and clients opt in after checking its new capability.
	message := fmt.Sprintf("QQT_ADVENTURE_TODAY|%d|%s|%d|%d|%d", requestID, strings.ReplaceAll(day, "-", ""), route, now.Unix(), reset.Unix())
	return protocolMessageResult{handled: true, response: response, result: "qqt_today_adventure", postResponse: func() {
		server.sendChatNotifications([]*connectionSession{session}, "qqt_today_adventure_state", func(template []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(template, message)
		})
	}}
}
