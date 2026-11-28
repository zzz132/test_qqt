package probe

import (
	"context"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func (s *Server) matchTaskPlan(at time.Time, mapID uint32, modeID byte) persistence.MatchTaskPlan {
	plan := persistence.MatchTaskPlan{At: at, MapID: mapID, ModeID: modeID}
	if s.taskCatalog == nil {
		return plan
	}
	ids, err := s.taskCatalog.TaskIDsForDay(at.In(time.FixedZone("UTC+8", 8*60*60)).Day())
	if err != nil {
		return plan
	}
	for _, id := range ids {
		if def, ok := s.taskCatalog.Definitions[id]; ok {
			plan.Definitions = append(plan.Definitions, def)
		}
	}
	return plan
}

func applyCapturedMatchTasks(event persistence.MatchTaskEvent, records []persistence.TaskRecord) error {
	profile := game.PlayerProfile{Inventory: event.Inventory}
	for i := range records {
		r := &records[i]
		if r.State != persistence.TaskStateActive || r.AcceptedUnix > uint32(event.At.Unix()) || (r.Deadline != 0 && uint32(event.At.Unix()) > r.Deadline) {
			continue
		}
		for _, def := range event.Definitions {
			if uint16(def.ID) != r.TaskID {
				continue
			}
			for j, c := range def.Postconditions {
				if j >= len(r.Progress) || !taskConditionMatchesMatch(c, event.MapID, event.ModeID, event.Result) {
					continue
				}
				limit, err := taskNumber(c.Value)
				if err == nil && uint32(r.Progress[j]) < limit {
					r.Progress[j]++
				}
			}
			if taskRecordComplete(def, *r, profile, uint32(event.At.Unix())) {
				r.State = persistence.TaskStateCompleted
			}
		}
	}
	return nil
}

func (s *Server) drainMatchTaskOutbox(ctx context.Context) error {
	s.matchTaskPublications.Range(func(key, value any) bool {
		if err := s.playerStore.ReleaseMatchTasks(ctx, key.(string)); err == nil {
			s.matchTaskPublications.Delete(key)
		}
		return true
	})
	events, err := s.playerStore.PendingMatchTasks(ctx)
	if err != nil {
		return err
	}
	var first error
	for _, event := range events {
		applied, applyErr := s.playerStore.ApplyMatchTasks(ctx, event.ID, applyCapturedMatchTasks)
		if applyErr != nil {
			if first == nil {
				first = applyErr
			}
			continue
		}
		if applied {
			s.sendPetGrowthRefresh(event.UIN)
			s.log(logEvent{Level: "info", Event: "competitive_post_settlement_completed", AccountID: fmt.Sprint(event.UIN), Result: fmt.Sprintf("event_%d_lag_ms_%d", event.ID, time.Since(event.At).Milliseconds())})
		}
	}
	return first
}

func (s *Server) runMatchTaskOutbox(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := s.drainMatchTaskOutbox(ctx); err != nil {
			s.log(logEvent{Level: "warn", Event: "competitive_post_settlement_retry", ErrorContext: err.Error()})
		}
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-ticker.C:
		}
	}
}
