package probe

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/game/taskcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func (server *Server) handleTaskMessage(session *connectionSession, connectionID string, data []byte) protocolMessageResult {
	inspection, err := game.InspectLocalPacket(data)
	if err != nil || (inspection.Command != game.TaskInfoCommand && inspection.Command != game.TaskActionCommand) {
		return protocolMessageResult{}
	}
	if inspection.Command == game.TaskActionCommand {
		return server.handleTaskAction(session, connectionID, data)
	}
	if server.taskCatalog == nil {
		return server.rejectedTask(connectionID, inspection.Command, fmt.Errorf("task catalog is unavailable"))
	}
	request, err := game.DecodeLocalTaskInfoRequest(data)
	if err != nil {
		return server.rejectedTask(connectionID, inspection.Command, err)
	}
	if session == nil || session.UIN == 0 || session.UIN != request.UIN {
		return server.rejectedTask(connectionID, inspection.Command, fmt.Errorf("authenticated task session is unavailable"))
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		location = time.FixedZone("UTC+8", 8*60*60)
	}
	now := time.Now().In(location)
	ids, err := server.taskCatalog.TaskIDsForDay(now.Day())
	if err != nil {
		return server.rejectedTask(connectionID, inspection.Command, err)
	}
	seeds := make([]persistence.TaskSeed, 0, len(ids))
	for _, id := range ids {
		definition, found := server.taskCatalog.Definitions[id]
		if !found {
			continue
		}
		seeds = append(seeds, persistence.TaskSeed{TaskID: uint16(id), ProgressSlots: len(definition.Postconditions)})
	}
	if server.playerStore == nil {
		return server.rejectedTask(connectionID, inspection.Command, fmt.Errorf("task persistence is unavailable"))
	}
	dayKey := now.Format("2006-01-02")
	records, err := server.playerStore.EnsureDailyTasks(context.Background(), request.UIN, dayKey, seeds)
	if err != nil {
		return server.rejectedTask(connectionID, inspection.Command, err)
	}
	// Inventory-only goals may become complete outside a match. Re-evaluate
	// them whenever the native task window refreshes its list.
	records, err = server.playerStore.UpdateDailyTasks(context.Background(), request.UIN, dayKey, func(rows []persistence.TaskRecord) error {
		for index := range rows {
			if rows[index].State != persistence.TaskStateActive {
				continue
			}
			if definition, ok := server.taskCatalog.Definitions[int(rows[index].TaskID)]; ok && taskRecordComplete(definition, rows[index], session.Profile, uint32(now.Unix())) {
				rows[index].State = persistence.TaskStateCompleted
			}
		}
		return nil
	})
	if err != nil {
		return server.rejectedTask(connectionID, inspection.Command, err)
	}
	entries := make([]game.TaskInfoEntry, 0, len(records))
	for _, record := range records {
		entries = append(entries, game.TaskInfoEntry{
			TaskID: record.TaskID, StartTime: record.AcceptedUnix, Deadline: record.Deadline,
			State: record.State, Progresses: record.Progress,
		})
	}
	response, err := game.BuildLocalTaskInfoResponse(data, entries)
	if err != nil {
		return server.rejectedTask(connectionID, inspection.Command, err)
	}
	return protocolMessageResult{handled: true, response: response, result: fmt.Sprintf("qqt_task_info_%d_entries_%d", request.UIN, len(entries))}
}

func (server *Server) claimTaskReward(ctx context.Context, uin uint32, dayKey string, taskID uint16) (game.PlayerProfile, error) {
	definition, found := server.taskCatalog.Definitions[int(taskID)]
	if !found {
		return game.PlayerProfile{}, fmt.Errorf("task %d has no installed definition", taskID)
	}
	reward := persistence.TaskReward{}
	for _, award := range definition.Awards.Entries {
		id, idErr := strconv.ParseInt(strings.TrimSpace(award.ID), 10, 32)
		value, valueErr := strconv.ParseUint(strings.TrimSpace(award.Value), 10, 32)
		if idErr != nil || valueErr != nil || id <= 0 || value == 0 {
			return game.PlayerProfile{}, fmt.Errorf("task %d has invalid reward %+v", taskID, award)
		}
		switch award.Kind {
		case 1:
			if id > math.MaxUint16 {
				return game.PlayerProfile{}, fmt.Errorf("task %d reward item %d exceeds protocol", taskID, id)
			}
			item := game.NewPermanentItemInfo(uint16(id), uint32(value))
			period := strings.TrimSpace(award.AvailableDays)
			if period != "" && period != "-1" {
				days, parseErr := strconv.ParseUint(period, 10, 32)
				if parseErr != nil || days == 0 || days > math.MaxUint32/86400 {
					return game.PlayerProfile{}, fmt.Errorf("task %d has invalid reward period %q", taskID, period)
				}
				item.BuyTime = uint32(time.Now().Unix())
				item.AvailPeriod = uint32(days * 86400)
			}
			reward.Items = append(reward.Items, item)
		case 2:
			switch id {
			case 1:
				reward.Points = saturatingAddUint32(reward.Points, uint32(value))
			case 3:
				reward.Honor = saturatingAddUint32(reward.Honor, uint32(value))
			default:
				return game.PlayerProfile{}, fmt.Errorf("task %d has unsupported numeric reward id %d", taskID, id)
			}
		default:
			return game.PlayerProfile{}, fmt.Errorf("task %d has unsupported reward type %d", taskID, award.Kind)
		}
	}
	return server.playerStore.ClaimTask(ctx, uin, dayKey, taskID, reward)
}

func (server *Server) handleTaskAction(session *connectionSession, connectionID string, data []byte) protocolMessageResult {
	request, err := game.DecodeLocalTaskActionRequest(data)
	if err != nil {
		return server.rejectedTask(connectionID, game.TaskActionCommand, err)
	}
	if session == nil || session.UIN == 0 || session.UIN != request.UIN || server.playerStore == nil {
		return server.rejectedTask(connectionID, game.TaskActionCommand, fmt.Errorf("authenticated task session is unavailable"))
	}
	location, _ := time.LoadLocation("Asia/Shanghai")
	if location == nil {
		location = time.FixedZone("UTC+8", 8*60*60)
	}
	dayKey := time.Now().In(location).Format("2006-01-02")
	state := persistence.TaskStateAvailable
	resultCode := uint16(1)
	var claimRefresh []tcpFollowUpPacket
	if existing, loadErr := server.playerStore.Task(context.Background(), request.UIN, dayKey, request.TaskID); loadErr == nil {
		state = existing.State
	}
	if request.Action == 1 {
		definition, found := server.taskCatalog.Definitions[int(request.TaskID)]
		if !found {
			err = fmt.Errorf("task %d has no installed definition", request.TaskID)
		} else if err = validateTaskPreconditions(definition, session.Profile); err == nil {
			localNow := time.Now().In(location)
			now := uint32(localNow.Unix())
			deadline := uint32(time.Date(localNow.Year(), localNow.Month(), localNow.Day()+1, 0, 0, 0, 0, location).Unix())
			if minutes := taskTimeLimitMinutes(definition); minutes > 0 {
				limited := uint64(now) + uint64(minutes)*60
				if limited < uint64(deadline) {
					deadline = uint32(limited)
				}
			}
			var record persistence.TaskRecord
			record, err = server.playerStore.AcceptTask(context.Background(), request.UIN, dayKey, request.TaskID, now, deadline)
			if err == nil {
				if taskRecordComplete(definition, record, session.Profile, now) {
					var rows []persistence.TaskRecord
					rows, err = server.playerStore.UpdateDailyTasks(context.Background(), request.UIN, dayKey, func(records []persistence.TaskRecord) error {
						for index := range records {
							if records[index].TaskID == request.TaskID && records[index].State == persistence.TaskStateActive {
								records[index].State = persistence.TaskStateCompleted
							}
						}
						return nil
					})
					for _, row := range rows {
						if row.TaskID == request.TaskID {
							record = row
						}
					}
				}
			}
			if err == nil {
				state, resultCode = record.State, 0
			}
		}
	} else {
		var profile game.PlayerProfile
		before := session.Profile
		profile, err = server.claimTaskReward(context.Background(), request.UIN, dayKey, request.TaskID)
		if err == nil {
			state, resultCode = persistence.TaskStateClaimed, 0
			session.replaceProfile(profile)
			definition := server.taskCatalog.Definitions[int(request.TaskID)]
			claimRefresh, err = taskClaimRefreshPackets(data, request.UIN, before, profile, definition)
			if err != nil {
				server.log(logEvent{Level: "warn", Event: "task_claim_refresh_build_failed", ConnectionID: connectionID, AccountID: fmt.Sprint(request.UIN), ErrorContext: err.Error()})
				// The durable claim succeeded; a notification-build error must not
				// turn it into a retryable claim or award it a second time.
				err = nil
			}
		}
	}
	response, buildErr := game.BuildLocalTaskActionResponse(data, game.TaskActionResponse{
		Result: resultCode, TaskID: request.TaskID, Action: request.Action, State: state,
	})
	if buildErr != nil {
		return server.rejectedTask(connectionID, game.TaskActionCommand, buildErr)
	}
	result := fmt.Sprintf("qqt_task_action_%d_task_%d_state_%d", request.Action, request.TaskID, state)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "task_action_rejected", ConnectionID: connectionID, MessageID: fmt.Sprintf("0x%04X", game.TaskActionCommand), Result: result, ErrorContext: err.Error()})
	}
	output := protocolMessageResult{handled: true, response: response, result: result}
	if len(claimRefresh) > 0 {
		output.postResponse = func() {
			if session.connection == nil {
				return
			}
			for _, packet := range claimRefresh {
				if !server.enqueueTCP(session.connection, connectionID, session.localAddress, session.remoteAddress, packet.data, packet.result) {
					break
				}
			}
		}
	}
	return output
}

// The task action response acknowledges the claim but does not carry absolute
// sugar-coin or inventory quantities. Refresh the committed reward quantities.
func taskClaimRefreshPackets(template []byte, uin uint32, before, after game.PlayerProfile, definition taskcatalog.Definition) ([]tcpFollowUpPacket, error) {
	packets := make([]tcpFollowUpPacket, 0, 2)
	if before.GameInfo.Money != after.GameInfo.Money {
		money, err := game.BuildLocalGameMoneyNotificationFromRequest(template, game.GameMoneyNotification{
			ResultID: 0, MoneyType: 0, Money: after.GameInfo.Money, UIN: uin,
		})
		if err != nil {
			return nil, err
		}
		packets = append(packets, tcpFollowUpPacket{data: money, result: "qqt_task_claim_money_refresh"})
	}
	itemIDs := make(map[uint32]uint32)
	for _, award := range definition.Awards.Entries {
		if award.Kind != 1 {
			continue
		}
		id, err := strconv.ParseUint(strings.TrimSpace(award.ID), 10, 16)
		if err != nil || id == 0 {
			continue
		}
		itemIDs[uint32(id)] = 1
	}
	items, err := settlementInventoryItems(after, itemIDs)
	if err != nil {
		return nil, err
	}
	for start := 0; start < len(items); start += game.MaxPlayerItemAddItems {
		end := start + game.MaxPlayerItemAddItems
		if end > len(items) {
			end = len(items)
		}
		itemPacket, err := game.BuildLocalPlayerItemAddNotification(template, game.PlayerItemAddNotification{
			UIN: uin, Time: uint32(time.Now().Unix()), SourceUIN: uin, Items: items[start:end],
		})
		if err != nil {
			return nil, err
		}
		packets = append(packets, tcpFollowUpPacket{data: itemPacket, result: "qqt_task_claim_inventory_refresh"})
	}
	return packets, nil
}

func (server *Server) rejectedTask(connectionID string, command uint16, err error) protocolMessageResult {
	server.log(logEvent{Level: "warn", Event: "task_request_rejected", ConnectionID: connectionID, MessageID: fmt.Sprintf("0x%04X", command), Result: "rejected", ErrorContext: err.Error()})
	return protocolMessageResult{handled: true}
}
