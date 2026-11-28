package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

func (server *Server) startCarriedPetRound(session *connectionSession, gameID uint32) {
	if session == nil || session.auxiliary || server.playerStore == nil {
		return
	}
	uin := session.liveUIN.Load()
	if uin == 0 {
		return
	}
	players, err := server.players()
	if err == nil {
		_, err = players.TickPetCare(context.Background(), uin, session.connectionID, time.Now())
	}
	if err == nil {
		err = players.StartPetRound(context.Background(), uin, gameID, time.Now(), server.petExperienceTable, server.config.PetExperienceSeconds)
	}
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "pet_growth_start_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
	}
}

func (server *Server) sendPetGrowthRefresh(uin uint32) {
	if uin == 0 || server.playerService == nil {
		return
	}
	pets, err := server.playerService.ListPets(context.Background(), uin)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "pet_growth_refresh_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
		return
	}
	if len(pets) == 0 {
		return
	}
	server.sendUINNotification(uin, "qqt_pet_growth_refresh", func(template []byte) ([]byte, error) {
		return game.BuildLocalPlayerPetsRefresh(template, server.projectPetsForClient(pets))
	})
}

func (server *Server) runPetCare(ctx context.Context) {
	defer server.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			server.tickPetCare()
		case <-ctx.Done():
			return
		case <-server.closeDone:
			return
		}
	}
}

func (server *Server) tickPetCare() {
	if server.playerService == nil {
		return
	}
	server.liveMu.RLock()
	sessions := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session != nil && !session.auxiliary && session.liveUIN.Load() != 0 {
			sessions = append(sessions, session)
		}
	}
	server.liveMu.RUnlock()
	for _, session := range sessions {
		if !session.mu.TryLock() {
			continue
		}
		uin := session.liveUIN.Load()
		server.liveMu.RLock()
		live := server.liveSessions[session.connection] == session
		server.liveMu.RUnlock()
		// PlayerService takes the account lock. A pet-card sale holds that
		// lock while enqueueing notifications, which needs liveMu exclusively.
		// Keep only session.mu across care; retaining liveMu here deadlocks
		// the sale and every new connection behind the same global table.
		changed, err := false, error(nil)
		if live && uin != 0 {
			changed, err = server.playerService.TickPetCare(context.Background(), uin, session.connectionID, time.Now())
		}
		session.mu.Unlock()
		if err != nil {
			server.log(logEvent{Level: "warn", Event: "pet_care_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
		}
		if changed {
			server.sendPetGrowthRefresh(uin)
		}
	}
}
