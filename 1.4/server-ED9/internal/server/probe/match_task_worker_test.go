package probe

import (
	"testing"
	"time"

	"qqtang/internal/game/taskcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestCapturedMatchTasksUseOriginalEligibilityAndConditions(t *testing.T) {
	at := time.Date(2026, 11, 6, 23, 59, 59, 0, time.FixedZone("UTC+8", 8*3600))
	for _, tc := range []struct {
		name      string
		change    func(*persistence.MatchTaskEvent, *persistence.TaskRecord)
		completed bool
	}{
		{"original_clock_before_midnight_and_deadline", nil, true},
		{"wrong_map", func(e *persistence.MatchTaskEvent, _ *persistence.TaskRecord) { e.MapID++ }, false},
		{"wrong_mode", func(e *persistence.MatchTaskEvent, _ *persistence.TaskRecord) { e.ModeID++ }, false},
		{"loss_does_not_count_win", func(e *persistence.MatchTaskEvent, _ *persistence.TaskRecord) { e.Result = game.GameResultLoss }, false},
		{"inventory_missing", func(e *persistence.MatchTaskEvent, _ *persistence.TaskRecord) { e.Inventory = nil }, false},
		{"accepted_after_original_result", func(_ *persistence.MatchTaskEvent, r *persistence.TaskRecord) {
			r.AcceptedUnix = uint32(at.Add(time.Second).Unix())
		}, false},
		{"expired_before_original_result", func(_ *persistence.MatchTaskEvent, r *persistence.TaskRecord) {
			r.Deadline = uint32(at.Add(-time.Second).Unix())
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := persistence.MatchTaskEvent{MatchTaskPlan: persistence.MatchTaskPlan{
				At: at, MapID: 1210, ModeID: 6, Result: game.GameResultWin,
				Definitions: []taskcatalog.Definition{{ID: 7, Postconditions: []taskcatalog.Condition{
					{Kind: 2, ID: "6", Maps: "1210", Value: "1"}, {Kind: 3, ID: "101", Value: "2"},
				}}},
			}, Inventory: []game.ItemInfo{{ItemID: 101, NumOfItem: 2, AvailPeriod: game.LocalPermanentAvailablePeriod}}}
			record := persistence.TaskRecord{TaskID: 7, State: persistence.TaskStateActive, AcceptedUnix: uint32(at.Add(-time.Minute).Unix()), Deadline: uint32(at.Unix()), Progress: []uint16{0, 0}}
			if tc.change != nil {
				tc.change(&event, &record)
			}
			records := []persistence.TaskRecord{record}
			if err := applyCapturedMatchTasks(event, records); err != nil {
				t.Fatal(err)
			}
			if got := records[0].State == persistence.TaskStateCompleted; got != tc.completed {
				t.Fatalf("completion=%t want %t: %+v", got, tc.completed, records[0])
			}
			if !tc.completed && (tc.name == "accepted_after_original_result" || tc.name == "expired_before_original_result") && records[0].Progress[0] != 0 {
				t.Fatal("ineligible original match advanced progress")
			}
		})
	}
}
