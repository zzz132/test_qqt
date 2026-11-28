package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/server/persistence"
)

// Read the existing public leaderboard, rather than inventing a rank from a
// history page or the just-finished round. Selection remains the user's choice.
func (server *Server) contestPersonalMessages(uin uint32, kind contests.Kind, now time.Time) []string {
	ctx := context.Background()
	unavailable := func() []string {
		return []string{eventRecord(uin, "MYRANK", kind, "", 0, 0, "unavailable", 0, 0, 0, ""), eventRecord(uin, "LATEST", kind, "", 0, "unavailable", 0, 0, 0)}
	}
	history, err := server.playerStore.ContestHistory(ctx, uin, kind, 0)
	if err != nil {
		return unavailable()
	}
	latest := contests.Result{}
	if len(history) > 0 {
		latest = history[0]
	}
	id, err := server.playerStore.ContestSelection(ctx, uin, kind, now)
	if err != nil {
		return unavailable()
	}
	selected := contests.Result{}
	rank, state := 0, "no_result"
	if id == "" {
		if latest.ID != "" {
			state = "unpublished"
			if !latest.Finished() {
				state = "running"
			}
		}
	} else {
		selected, err = server.playerStore.ContestResult(ctx, id)
		if err != nil || selected.UIN != uin || selected.Kind != kind || selected.ResultDay != persistence.ContestDay(now) {
			return unavailable()
		}
		entries, readErr := server.playerStore.ContestLeaderboard(ctx, persistence.ContestDay(now), kind, selected.MapID)
		if readErr != nil {
			return unavailable()
		}
		state = "unranked"
		for _, entry := range entries {
			if entry.Result.ID == id && entry.Result.UIN == uin {
				rank = entry.Rank
				state = "ranked"
				if entry.PendingFirstPlace {
					state = "pending_video"
				}
				break
			}
		}
		if state == "unranked" {
			switch {
			case !selected.Finished():
				state = "running"
			case !selected.InformationComplete:
				state = "incomplete"
			case (kind == contests.Speedrun || kind == contests.LowTier) && selected.Status != "cleared":
				state = "not_cleared"
			case kind == contests.Damage && selected.Damage == 0:
				state = "no_damage"
			}
		}
	}
	messages := []string{
		eventRecord(uin, "MYRANK", kind, selected.ID, selected.MapID, rank, state, selected.ElapsedMS, selected.Damage, selected.ClearedStages, selected.Status),
		eventRecord(uin, "LATEST", kind, latest.ID, latest.MapID, latest.Status, latest.ElapsedMS, latest.Damage, latest.ClearedStages),
	}
	if kind == contests.LowTier {
		messages[0] += fmt.Sprintf("|%d", selected.CombatHP)
		messages[1] += fmt.Sprintf("|%d", latest.CombatHP)
	}
	return messages
}
