package probe

import (
	"context"
	"fmt"

	"qqtang/internal/protocol/game"
)

// A session can lag a completed reward/GM refresh. Preview the threshold using
// the current repository balance; persistence independently reloads it under
// the account lock and remains authoritative if it changes after this read.
func (server *Server) progressionPreviewGameInfo(member *connectionSession) game.GameInfo {
	if server.playerStore != nil && member.UIN != 0 {
		profile, _, err := server.playerStore.LoadCompetitiveSettlementProfile(context.Background(), member.UIN)
		if err == nil {
			return profile.GameInfo
		}
		server.log(logEvent{Level: "warn", Event: "progression_bonus_preview_reload_failed", AccountID: fmt.Sprint(member.UIN), ErrorContext: err.Error()})
	}
	return member.Profile.GameInfo
}

// The workbook finalizer already includes scene pickups, whereas the legacy
// path appends them later. Carry the exempt amount into the account settlement
// for both paths. One-human matches now receive XP and normal scene pickups;
// a roster without an authenticated human still cannot earn them.
func progressionScenePoints(effects competitivePointEffects) uint32 {
	if reward := effects.WorkbookReward; reward != nil {
		if reward.policy.Humans == 0 {
			return 0
		}
		return reward.scene
	}
	return effects.ScenePoints
}
