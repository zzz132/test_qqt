package probe

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/game/taskcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func taskNumber(value string) (uint32, error) {
	parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid task number %q", value)
	}
	return uint32(parsed), nil
}

func taskInventoryQuantity(profile game.PlayerProfile, itemID uint16) uint32 {
	for _, item := range profile.Inventory {
		if item.ItemID == itemID && item.Active() {
			return item.NumOfItem
		}
	}
	return 0
}

func validateTaskPreconditions(definition taskcatalog.Definition, profile game.PlayerProfile) error {
	for _, condition := range definition.Preconditions.Conditions {
		switch condition.Kind {
		case 1:
			// The daily row itself enforces the original once-per-day gate.
		case 2, 3:
			id, err := taskNumber(condition.ID)
			if err != nil || id == 0 || id > 65535 {
				return fmt.Errorf("task %d has invalid inventory precondition", definition.ID)
			}
			required, err := taskNumber(condition.Value)
			if err != nil || taskInventoryQuantity(profile, uint16(id)) < required {
				return fmt.Errorf("task %d inventory precondition is not met", definition.ID)
			}
		case 4:
			// The retired official VIP backend no longer exists. Local accounts
			// are intentionally eligible for these client-authored tasks.
		case 5:
			if taskTimeLimitMinutes(definition) == 0 {
				return fmt.Errorf("task %d has an invalid time limit", definition.ID)
			}
		default:
			return fmt.Errorf("task %d has unsupported precondition type %d", definition.ID, condition.Kind)
		}
	}
	return nil
}

func taskTimeLimitMinutes(definition taskcatalog.Definition) uint32 {
	for _, condition := range definition.Preconditions.Conditions {
		if condition.Kind != 5 {
			continue
		}
		value, err := taskNumber(condition.Value)
		if err == nil {
			return value
		}
	}
	return 0
}

func taskConditionMatchesMatch(condition taskcatalog.Condition, mapID uint32, modeID byte, result game.GameResultCode) bool {
	if condition.Kind != 1 && condition.Kind != 2 {
		return false
	}
	if condition.Kind == 2 && result != game.GameResultWin {
		return false
	}
	if maps := strings.TrimSpace(condition.Maps); maps != "" {
		matched := false
		for _, raw := range strings.Split(maps, ",") {
			value, err := taskNumber(raw)
			if err == nil && value == mapID {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	idText := strings.TrimSpace(condition.ID)
	if idText == "" || idText == "-1" || idText == "0" {
		return true
	}
	id, err := taskNumber(idText)
	return err == nil && id == uint32(modeID)
}

func taskRecordComplete(definition taskcatalog.Definition, record persistence.TaskRecord, profile game.PlayerProfile, now uint32) bool {
	if record.Deadline != 0 && now > record.Deadline {
		return false
	}
	for index, condition := range definition.Postconditions {
		switch condition.Kind {
		case 1, 2:
			required, err := taskNumber(condition.Value)
			if err != nil || index >= len(record.Progress) || uint32(record.Progress[index]) < required {
				return false
			}
		case 3:
			id, idErr := taskNumber(condition.ID)
			required, valueErr := taskNumber(condition.Value)
			if idErr != nil || valueErr != nil || id == 0 || id > 65535 || taskInventoryQuantity(profile, uint16(id)) < required {
				return false
			}
		case 5:
			// Type 5 is the task's elapsed-minute limit, not a counter.
		default:
			return false
		}
	}
	return true
}

func (server *Server) advanceTasksAfterMatch(uin uint32, mapID uint32, modeID byte, result game.GameResultCode, profile game.PlayerProfile, connectionID string) {
	if server == nil || server.playerStore == nil || server.taskCatalog == nil || uin == 0 {
		return
	}
	location, _ := time.LoadLocation("Asia/Shanghai")
	if location == nil {
		location = time.FixedZone("UTC+8", 8*60*60)
	}
	now := time.Now().In(location)
	ids, err := server.taskCatalog.TaskIDsForDay(now.Day())
	if err != nil {
		return
	}
	seeds := make([]persistence.TaskSeed, 0, len(ids))
	for _, id := range ids {
		if definition, ok := server.taskCatalog.Definitions[id]; ok {
			seeds = append(seeds, persistence.TaskSeed{TaskID: uint16(id), ProgressSlots: len(definition.Postconditions)})
		}
	}
	dayKey := now.Format("2006-01-02")
	if _, err = server.playerStore.EnsureDailyTasks(context.Background(), uin, dayKey, seeds); err != nil {
		server.log(logEvent{Level: "warn", Event: "task_progress_failed", ConnectionID: connectionID, Result: "ensure", ErrorContext: err.Error()})
		return
	}
	updated, err := server.playerStore.UpdateDailyTasks(context.Background(), uin, dayKey, func(records []persistence.TaskRecord) error {
		for rowIndex := range records {
			record := &records[rowIndex]
			if record.State != persistence.TaskStateActive || (record.Deadline != 0 && uint32(now.Unix()) > record.Deadline) {
				continue
			}
			definition, ok := server.taskCatalog.Definitions[int(record.TaskID)]
			if !ok {
				continue
			}
			for conditionIndex, condition := range definition.Postconditions {
				if conditionIndex >= len(record.Progress) || !taskConditionMatchesMatch(condition, mapID, modeID, result) {
					continue
				}
				required, parseErr := taskNumber(condition.Value)
				if parseErr != nil {
					continue
				}
				if uint32(record.Progress[conditionIndex]) < required {
					record.Progress[conditionIndex]++
				}
			}
			if taskRecordComplete(definition, *record, profile, uint32(now.Unix())) {
				record.State = persistence.TaskStateCompleted
			}
		}
		return nil
	})
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "task_progress_failed", ConnectionID: connectionID, Result: "update", ErrorContext: err.Error()})
		return
	}
	server.log(logEvent{Level: "info", Event: "task_progress_updated", ConnectionID: connectionID, Result: fmt.Sprintf("uin_%d_map_%d_mode_%d_tasks_%d", uin, mapID, modeID, len(updated))})
}

func (server *Server) roomTaskMode(roomID uint16) byte {
	if roomID == 0 {
		return 0
	}
	room, ok := server.worldState().Room(roomID)
	if !ok {
		return 0
	}
	return room.Snapshot().Settings.CompetitiveMode
}
