package probe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
)

func (server *Server) adventureGuardContestExempt(session *connectionSession) bool {
	return session != nil && (server.contestPlanForRoom(session.RoomID) != nil || server.contest(session.CurrentGameID) != nil)
}

func (server *Server) enforceAdventureGuardHP(session *connectionSession, stageID, mapID uint32, roster []game.AdventureCombatSelection) error {
	if (!server.config.EnableAdventureClearGuard || server.config.EnableGameplayCompatibilityMode) || server.adventureGuardContestExempt(session) {
		return nil
	}
	if _, _, ok := securityaudit.AdventureThreshold(mapID); !ok {
		return nil
	}
	var highest uint32
	for _, row := range roster {
		highest = max(highest, row.SelectedHP)
	}
	violation := securityaudit.AdventureViolation(mapID, highest, 0, false, false)
	if violation == "" {
		return nil
	}
	return server.applyAdventureClearBan(session.RoomID, session.CurrentGameID, stageID, mapID, highest, 0, roster, violation)
}

func (server *Server) freezeAdventureGuard(session *connectionSession, battle *match.AdventureBattle, data game.GameBeginData) error {
	if server.config.EnableMinimumVictoryPenalty {
		if err := battle.FreezeMinimumVictoryStage(data.GameID, data.MapID, data.ItemSeed, server.adventureGuardContestExempt(session)); err != nil {
			return err
		}
	}
	if !server.config.adventureClearTimeGuardEnabled() {
		return nil
	}
	if _, _, ok := securityaudit.AdventureThreshold(data.MapID); !ok {
		return nil
	}
	return battle.FreezeAdventureGuard(data.GameID, data.ServerAdventureCombat, server.adventureGuardContestExempt(session))
}

func (server *Server) enforceAdventureGuardTime(session *connectionSession, battle *match.AdventureBattle) error {
	return server.enforceAdventureGuardTimeAt(session, battle, time.Now())
}

func (server *Server) enforceAdventureGuardTimeAt(session *connectionSession, battle *match.AdventureBattle, now time.Time) error {
	if err := server.recordMinimumVictoryStage(session, battle); err != nil {
		return err
	}
	if !server.config.adventureClearTimeGuardEnabled() || server.adventureGuardContestExempt(session) {
		return nil
	}
	mapID, _, _ := battle.SecurityObservationScope(now)
	if _, _, ok := securityaudit.AdventureThreshold(mapID); !ok {
		return nil
	}
	frozen, ok := battle.AdventureGuardSnapshot(now)
	if !ok {
		return fmt.Errorf("adventure guard has no matching frozen stage roster")
	}
	if frozen.Exempt || !frozen.Completed {
		return nil
	}
	if len(frozen.Roster) == 0 {
		return fmt.Errorf("adventure guard has no frozen participants")
	}
	rule, index, _ := securityaudit.AdventureThreshold(frozen.MapID)
	if frozen.Elapsed < 0 || frozen.Elapsed >= time.Duration(rule.Seconds[index])*time.Second {
		return nil
	}
	// Time violations no longer ban or abort the normal completion/settlement.
	// The original HP admission policy remains in enforceAdventureGuardHP.
	if battle.RecordClearTimeViolation(frozen.StageID) {
		server.log(logEvent{Level: "warn", Event: "adventure_clear_time_penalty_pending", RoomID: fmt.Sprint(session.RoomID), GameID: frozen.GameID,
			Result: fmt.Sprintf("stage_%d_map_%d_elapsed_%dms_min_%ds_win_reward_x_minus10", frozen.StageID, frozen.MapID, frozen.Elapsed.Milliseconds(), rule.Seconds[index])})
	}
	return nil
}

func (server *Server) applyAdventureClearBan(roomID uint16, gameID, stageID, mapID, hp uint32, elapsed time.Duration, roster []game.AdventureCombatSelection, violation string) error {
	if server.config.EnableGameplayCompatibilityMode {
		return nil
	}
	if server.playerStore == nil || server.adventureGuardBoot == "" || gameID == 0 || stageID == 0 || len(roster) == 0 {
		return fmt.Errorf("adventure guard cannot persist a complete participant action")
	}
	rule, index, ok := securityaudit.AdventureThreshold(mapID)
	if !ok {
		return fmt.Errorf("unlisted adventure guard map")
	}
	key := fmt.Sprintf("%s/%s/%d/%d/%d/%s", securityaudit.AdventurePolicyVersion, server.adventureGuardBoot, roomID, gameID, stageID, violation)
	reason := fmt.Sprintf("探险关卡规则：%s第%d关，选定最高血量%d／最低%d，用时%dms／最低%ds，%s", rule.Name, index+1, hp, rule.MinimumHP, elapsed.Milliseconds(), rule.Seconds[index], violation)
	uins := make([]uint32, len(roster))
	for i, row := range roster {
		uins[i] = row.UIN
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	applied, err := server.playerStore.ApplyAdventureGuardBan(ctx, key, roomID, uins, reason)
	if err != nil {
		return fmt.Errorf("persist adventure guard ban: %w", err)
	}
	if applied {
		for _, row := range roster {
			id := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", key, row.UIN)))
			server.securityRecorder.Record(securityaudit.Event{ID: hex.EncodeToString(id[:]), At: time.Now(), UIN: row.UIN, RoomID: roomID, GameID: gameID, StageID: stageID, MapID: mapID, ActorID: row.PlayerID, Kind: "adventure_rule", Reason: "已永久封禁；" + reason})
		}
	}
	for _, uin := range uins {
		profile, loadErr := server.playerStore.Load(ctx, uin)
		if loadErr != nil {
			return fmt.Errorf("reload guard target %d: %w", uin, loadErr)
		}
		// A previously applied action cannot override a newer explicit GM unban.
		if profile.BanActive(time.Now()) {
			server.gmAccountBanned(uin)
		}
	}
	server.log(logEvent{Level: "warn", Event: "adventure_clear_guard_ban", RoomID: fmt.Sprint(roomID), GameID: gameID, Result: fmt.Sprintf("%s_targets_%d_new_%t", violation, len(uins), applied), ErrorContext: reason})
	return fmt.Errorf("adventure clear guard: %s", violation)
}
