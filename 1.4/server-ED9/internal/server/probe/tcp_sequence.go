package probe

import (
	"fmt"
	"net"
	"time"

	"qqtang/internal/protocol/game"
)

// tcpSequenceDelivery contains the legacy client's ordered response,
// notification and optional scene-transition packet. Keeping this transport
// choreography separate from dispatcher selection makes the protocol timing
// explicit without hiding packet captures or structured events.
type tcpSequenceDelivery struct {
	matchStart                *matchStartDelivery
	completionRoomID          uint16
	completionGameID          uint32
	settlementRetry           *roomCompletionRetry
	connection                net.Conn
	config                    ListenerConfig
	session                   *connectionSession
	connectionID              string
	local                     string
	remote                    string
	request                   []byte
	beforeResponse            []byte
	beforeResponseResult      string
	response                  []byte
	result                    string
	followUp                  []byte
	followUpResult            string
	additionalFollowUps       []tcpFollowUpPacket
	startFollowUp             []byte
	startFollowUpResult       string
	startFollowUpDelay        time.Duration
	postResponse              func()
	afterFollowUp             func()
	afterStartFollowUp        func([]byte)
	completeAdventure         bool
	completeCompetitive       bool
	adventureSettlement       *adventureSettlementCommit
	adventureRoomSettlement   *adventureRoomSettlementCommit
	competitiveRoomSettlement *competitiveRoomSettlementCommit
	finalVictory              *adventureFinalVictorySchedule
}

type tcpFollowUpPacket struct {
	data   []byte
	result string
}

func (server *Server) deliverTCPSequence(delivery tcpSequenceDelivery) bool {
	if delivery.settlementRetry == nil && (delivery.completeCompetitive || delivery.completeAdventure) {
		delivery.settlementRetry = &roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}
	}
	write := func(packet []byte, result string) bool {
		if delivery.matchStart == nil {
			return server.writeTCP(delivery.connection, delivery.connectionID, delivery.local, delivery.remote, packet, result)
		}
		return server.writeTCPIfCurrent(delivery.connection, delivery.connectionID, delivery.local, delivery.remote, packet, result,
			func() bool { return delivery.matchStart.recipientCurrent(server, delivery.session) })
	}
	if !server.takeResponse(delivery.config) {
		return true
	}
	if len(delivery.beforeResponse) != 0 && !write(delivery.beforeResponse, delivery.beforeResponseResult) {
		return server.failDeliveredTCPSequence(delivery, delivery.beforeResponseResult)
	}
	if !write(delivery.response, delivery.result) {
		if delivery.postResponse != nil {
			delivery.postResponse()
		}
		return server.failDeliveredTCPSequence(delivery, delivery.result)
	}
	if delivery.postResponse != nil {
		delivery.postResponse()
	}
	handledRoomEnd := false
	if len(delivery.followUp) != 0 {
		handled, ok := server.deliverCompletedRoomGameOver(delivery, delivery.followUp, delivery.followUpResult)
		if handled {
			handledRoomEnd = true
			delivery.completeCompetitive, delivery.completeAdventure = false, false
			if !ok {
				return delivery.settlementRetry != nil && delivery.settlementRetry.deferred.Load()
			}
		}
	}
	if !handledRoomEnd && len(delivery.followUp) != 0 && server.competitiveCompletionTargetCurrent(delivery, delivery.followUp) && !write(delivery.followUp, delivery.followUpResult) {
		if delivery.afterFollowUp != nil {
			delivery.afterFollowUp()
		}
		return server.failDeliveredTCPSequence(delivery, delivery.followUpResult)
	}
	if !handledRoomEnd && delivery.afterFollowUp != nil {
		delivery.afterFollowUp()
	}
	completionResult := delivery.followUpResult
	for _, packet := range delivery.additionalFollowUps {
		if !write(packet.data, packet.result) {
			return server.failDeliveredTCPSequence(delivery, packet.result)
		}
		completionResult = packet.result
	}
	if delivery.finalVictory != nil {
		server.scheduleAdventureFinalVictory(*delivery.finalVictory)
		return true
	}
	if delivery.competitiveRoomSettlement != nil && delivery.competitiveRoomSettlement.BossVictory {
		// Never sleep in the triggering connection's read loop: its subsequent
		// loot notifications must be dispatched before we freeze settlement.
		server.scheduleCompetitiveBossVictory(delivery)
		return true
	}
	if len(delivery.startFollowUp) != 0 {
		server.waitStartFollowUp(delivery)
		startFollowUp := server.refreshDelayedBossGameOver(delivery)
		handled, ok := server.deliverCompletedRoomGameOver(delivery, startFollowUp, delivery.startFollowUpResult)
		if handled {
			delivery.completeCompetitive, delivery.completeAdventure = false, false
			if !ok {
				return delivery.settlementRetry != nil && delivery.settlementRetry.deferred.Load()
			}
		}
		if !handled && server.competitiveCompletionTargetCurrent(delivery, startFollowUp) && !write(startFollowUp, delivery.startFollowUpResult) {
			if delivery.afterStartFollowUp != nil {
				delivery.afterStartFollowUp(startFollowUp)
			}
			return server.failDeliveredTCPSequence(delivery, delivery.startFollowUpResult)
		}
		if !handled && delivery.afterStartFollowUp != nil {
			delivery.afterStartFollowUp(startFollowUp)
		}
		completionResult = delivery.startFollowUpResult
	}
	return server.completeDeliveredMatch(delivery, completionResult)
}

// Boss victory has a presentation grace so players can collect the death
// drops. The GAME_OVER packet is prepared at death time, before those pickups
// exist in SceneRewards; refresh it at the actual send boundary. Persistence
// reads the same battle snapshot immediately afterward.
func (server *Server) refreshDelayedBossGameOver(delivery tcpSequenceDelivery) []byte {
	if delivery.competitiveRoomSettlement == nil || !delivery.competitiveRoomSettlement.BossVictory || delivery.competitiveRoomSettlement.Battle == nil {
		return delivery.startFollowUp
	}
	inspection, err := game.InspectLocalPacket(delivery.startFollowUp)
	if err != nil {
		server.log(logEvent{Level: "error", Event: "competitive_boss_game_over_refresh_failed", ConnectionID: delivery.connectionID, ErrorContext: err.Error()})
		return delivery.startFollowUp
	}
	notification, err := game.ParseNotifyGameEventPayload(inspection.Payload)
	if err != nil || notification.Schema != game.NotifyGameOverEvent {
		server.log(logEvent{Level: "error", Event: "competitive_boss_game_over_refresh_failed", ConnectionID: delivery.connectionID, ErrorContext: "delayed packet is not a GAME_OVER notification"})
		return delivery.startFollowUp
	}
	commit := delivery.competitiveRoomSettlement
	current := server.competitiveDisplay(commit.GameOver, commit.Battle, notification.RoomID)
	refreshed, err := game.BuildLocalGameOverPushForRecipient(delivery.startFollowUp, notification.RoomID, notification.GameDataSequence, current)
	if err != nil {
		server.log(logEvent{Level: "error", Event: "competitive_boss_game_over_refresh_failed", ConnectionID: delivery.connectionID, ErrorContext: err.Error()})
		return delivery.startFollowUp
	}
	return refreshed
}

func (server *Server) waitStartFollowUp(delivery tcpSequenceDelivery) {
	if delivery.startFollowUpDelay <= 0 {
		return
	}
	if delivery.competitiveRoomSettlement == nil || delivery.competitiveRoomSettlement.Battle == nil {
		time.Sleep(delivery.startFollowUpDelay)
		return
	}
	wake, active := delivery.competitiveRoomSettlement.Battle.BossVictoryGraceSignal()
	if !active {
		time.Sleep(delivery.startFollowUpDelay)
		return
	}
	timer := time.NewTimer(delivery.startFollowUpDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-wake:
	}
	roomID := uint16(0)
	if delivery.session != nil {
		roomID = uint16(delivery.session.liveRoomID.Load())
	}
	if roomID == 0 {
		roomID = sessionRoomActorID(delivery.session)
	}
	if roomID == 0 {
		return
	}
	if err := runRoomActor(server, roomID, "competitive-boss-victory-grace", func() error {
		delivery.competitiveRoomSettlement.Battle.CompleteBossVictoryGrace()
		return nil
	}); err != nil {
		server.log(logEvent{Level: "error", Event: "competitive_boss_victory_grace_actor_failed", ConnectionID: delivery.connectionID, RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
	}
}

// failDeliveredTCPSequence closes the failed transport while still advancing
// authoritative match state. A peer disappearing during GAME_OVER delivery
// must not cancel settlement for the room or reinterpret the concluded result
// as a mid-match departure loss.
func (server *Server) failDeliveredTCPSequence(delivery tcpSequenceDelivery, result string) bool {
	if start := delivery.matchStart; start != nil && start.gate != nil {
		_ = runRoomActor(server, start.roomID, "match-start-write-failed", func() error {
			if !start.gate.finished {
				return start.cancelGate(server, nil, "transport_failed")
			}
			return nil
		})
	}
	if delivery.competitiveRoomSettlement != nil && delivery.competitiveRoomSettlement.BossVictory {
		server.scheduleCompetitiveBossVictory(delivery)
		return false
	}
	if delivery.finalVictory != nil {
		server.scheduleAdventureFinalVictory(*delivery.finalVictory)
		return false
	}
	for _, packet := range []tcpFollowUpPacket{{delivery.followUp, delivery.followUpResult}, {delivery.startFollowUp, delivery.startFollowUpResult}} {
		if handled, _ := server.deliverCompletedRoomGameOver(delivery, packet.data, packet.result); handled {
			return false
		}
	}
	if commit := delivery.competitiveRoomSettlement; delivery.completeCompetitive && commit != nil && commit.RoomID != 0 {
		// A failed ACK must not strand the remaining players in their scene.
		// These original-room callbacks are idempotent, including when the
		// GAME_OVER write itself failed after the callback was already used.
		if delivery.afterStartFollowUp != nil && competitiveGameOverNotification(delivery.startFollowUp) {
			delivery.afterStartFollowUp(delivery.startFollowUp)
		} else if delivery.afterFollowUp != nil && competitiveGameOverNotification(delivery.followUp) {
			delivery.afterFollowUp()
		}
	}
	if delivery.completeAdventure || delivery.completeCompetitive {
		server.completeDeliveredMatch(delivery, result)
	}
	return false
}

func (server *Server) completeDeliveredMatch(delivery tcpSequenceDelivery, result string) bool {
	if delivery.completeCompetitive {
		if delivery.competitiveRoomSettlement == nil {
			server.log(logEvent{Level: "error", Event: "competitive_match_completion_failed", ConnectionID: delivery.connectionID, Result: result, ErrorContext: "missing competitive room settlement"})
			return false
		}
		if err := server.completeCompetitiveRoomMatch(delivery.session, delivery.connectionID, *delivery.competitiveRoomSettlement); err != nil {
			server.log(logEvent{Level: "error", Event: "competitive_match_completion_failed", ConnectionID: delivery.connectionID, Result: result, ErrorContext: err.Error()})
			return true
		}
		return true
	}
	if !delivery.completeAdventure {
		return true
	}
	var err error
	if delivery.adventureRoomSettlement != nil {
		err = server.completeAdventureRoomMatch(delivery.session, delivery.connectionID, *delivery.adventureRoomSettlement)
	} else {
		err = server.completeAdventureMatch(delivery.session, delivery.connectionID, delivery.adventureSettlement)
	}
	if err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_match_completion_failed", ConnectionID: delivery.connectionID, Result: result, ErrorContext: err.Error()})
		return true
	}
	return delivery.adventureRoomSettlement != nil || server.enqueueAdventureSettlementInventoryRefresh(
		delivery.connection, delivery.session, delivery.connectionID, delivery.local, delivery.remote, delivery.request, delivery.adventureSettlement,
	)
}
