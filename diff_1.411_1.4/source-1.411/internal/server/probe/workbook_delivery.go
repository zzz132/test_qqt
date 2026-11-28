package probe

import (
	"fmt"
	"sync"
	"time"

	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/protocol/game"
)

// The journal is owned by the server round, rather than a peer connection or
// current bird. It survives host departure and is discarded with that round.
// It contains no account/currency data and does not use the persistence DB.
type workbookDeliveryRound struct {
	mu     sync.Mutex
	ledger *itemdelivery.Ledger
}

// These are item-delivery receipts, not settlement-panel requests. Keep
// authenticated state separate from the untrusted receipt in diagnostics.
// connection_id correlates the public transport; no login credential is logged.
type workbookDeliveryRejection struct {
	ReasonCode            string  `json:"reason_code"`
	RequestedUIN          uint32  `json:"requested_uin"`
	AuthenticatedUIN      uint32  `json:"authenticated_uin"`
	RequestedGameID       *uint32 `json:"requested_game_id,omitempty"`
	AuthenticatedGameID   uint32  `json:"authenticated_game_id"`
	AuthenticatedPlayerID uint16  `json:"authenticated_player_id"`
}

func workbookDeliveryRejectionEvent(session *connectionSession, event game.GameEvent, frame itemdelivery.Receipt, reason string, err error) logEvent {
	context := &workbookDeliveryRejection{
		ReasonCode: reason, RequestedUIN: event.UIN, AuthenticatedUIN: session.UIN,
		AuthenticatedGameID: session.CurrentGameID, AuthenticatedPlayerID: session.Profile.PlayerID,
	}
	// Match ParseReceipt's envelope check, even if the decoded fields failed
	// validation. An explicitly sent game zero must not look like absent bytes.
	b := event.Body
	if len(b) == itemdelivery.ReceiptSize && string(b[:4]) == "QDL1" && b[4] == 1 && b[7] == 0 && b[38] == 0 && b[39] == 0 {
		requestedGame := frame.GameID
		context.RequestedGameID = &requestedGame
	}
	return logEvent{
		Level: "warn", Event: "workbook_delivery_rejected", ConnectionID: session.connectionID,
		AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(session.RoomID), GameID: session.CurrentGameID,
		RejectReason: reason, WorkbookDelivery: context,
		Result: fmt.Sprintf("game_%d_player_%d", session.CurrentGameID, session.Profile.PlayerID), ErrorContext: err.Error(),
	}
}

func (server *Server) initializeWorkbookDelivery(begin game.GameBeginData) error {
	var scenes []uint32
	limit := itemdelivery.MaxDelayedItems
	if itemdelivery.IsBrawlMap(begin.MapID) {
		limit = itemdelivery.MaxBrawlDelayedItems
	}
	for _, item := range begin.Items {
		if item.Quantity <= 0 || len(scenes)+int(item.Quantity) > limit {
			return fmt.Errorf("workbook delivery Items exceed native capacity")
		}
		for n := int16(0); n < item.Quantity; n++ {
			scenes = append(scenes, item.ItemID)
		}
	}
	ledger, err := itemdelivery.NewLedger(begin.GameID, begin.ArbitratorPlayerID, itemdelivery.ExpandPending(begin.ItemSeed, scenes))
	if itemdelivery.IsBrawlMap(begin.MapID) {
		ledger, err = itemdelivery.NewBrawlLedger(begin.GameID, begin.ArbitratorPlayerID, itemdelivery.ExpandPending(begin.ItemSeed, scenes))
	}
	if itemdelivery.IsBoxMap(begin.MapID) {
		ledger, err = itemdelivery.NewBoxLedger(begin.GameID, begin.ArbitratorPlayerID, itemdelivery.ExpandBoxPending(begin.ItemSeed, scenes))
	}
	if err != nil {
		return err
	}
	policy := itemdelivery.BirdTransformationPolicy{Mask: begin.ServerBirdTransformMask}
	for _, group := range [][]game.GameItemType{begin.NewItems, begin.Items} {
		for _, item := range group {
			if item.ItemID >= 101 && item.ItemID <= 115 && policy.Mask&(1<<(item.ItemID-101)) != 0 && item.Quantity > 0 {
				policy.InitialCount += uint16(item.Quantity)
			}
		}
	}
	ledger.ConfigureSupply(begin.ItemSeed, begin.MapID, begin.ServerBossTransformations, policy)
	server.battleMu.Lock()
	defer server.battleMu.Unlock()
	if server.workbookDeliveries == nil {
		server.workbookDeliveries = make(map[uint32]*workbookDeliveryRound)
	}
	server.workbookDeliveries[begin.GameID] = &workbookDeliveryRound{ledger: ledger}
	return nil
}

func (server *Server) workbookDelivery(gameID uint32) *workbookDeliveryRound {
	server.battleMu.RLock()
	round := server.workbookDeliveries[gameID]
	server.battleMu.RUnlock()
	return round
}

func (server *Server) handleWorkbookDelivery(session *connectionSession, request []byte, event game.GameEvent) gameEventMessageResult {
	result := gameEventMessageResult{handled: true, handledWithoutResponse: true, result: "qqt_workbook_delivery_rejected"}
	// Decode only the fixed-size body for correlation. This grants no authority;
	// account, active round and participant checks still precede any journal use.
	frame, frameErr := itemdelivery.ParseReceipt(event.Body)
	fail := func(reason string, err error) gameEventMessageResult {
		server.log(workbookDeliveryRejectionEvent(session, event, frame, reason, err))
		return result
	}
	if event.UIN != session.UIN {
		return fail("identity_mismatch", fmt.Errorf("delivery request identity differs from authenticated session"))
	}
	if session.CurrentGameID == 0 {
		return fail("no_active_game", fmt.Errorf("delivery request has no active game in authenticated session"))
	}
	if _, err := server.requireMatchParticipantActor(session, session.Profile.PlayerID, "workbook-delivery"); err != nil {
		return fail("not_participant", err)
	}
	if frameErr != nil {
		return fail("invalid_receipt", frameErr)
	}
	if frame.GameID != session.CurrentGameID {
		return fail("different_round", fmt.Errorf("delivery request is from another round"))
	}
	round := server.workbookDelivery(frame.GameID)
	if round == nil {
		return fail("no_journal", fmt.Errorf("round has no workbook delivery journal"))
	}
	battle, err := server.competitiveBattle(frame.GameID)
	if err != nil {
		return fail("battle_not_active", err)
	}
	response, _, err := game.BuildLocalGameEventRelay(request)
	if err != nil {
		return fail("invalid_relay", err)
	}
	round.mu.Lock()
	before := round.ledger.Cursor()
	if battle.IsConcluded() {
		round.ledger.End()
	}
	if !battle.IsConcluded() {
		err = round.ledger.ChangeAuthority(battle.ArbitratorPlayerID())
	}
	if err == nil {
		switch frame.Kind {
		case itemdelivery.ReceiptRegister:
			err = round.ledger.Register(session.Profile.PlayerID, frame)
		case itemdelivery.ReceiptPrepared:
			err = round.ledger.Prepare(session.Profile.PlayerID, frame)
		case itemdelivery.ReceiptRetire:
			err = round.ledger.Retire(session.Profile.PlayerID, frame)
		case itemdelivery.ReceiptResume:
			if frame.Cursor > round.ledger.Cursor() {
				err = fmt.Errorf("delivery resume is ahead of journal")
			}
		case itemdelivery.ReceiptAck:
			err = round.ledger.Acknowledge(session.Profile.PlayerID, frame.Cursor)
		default:
			err = fmt.Errorf("client cannot author delivery journal records")
		}
	}
	// Epoch changes are journaled even if the preceding host's late request is
	// rejected. They must still be delivered so the new host can resume safely.
	var newRecords []itemdelivery.Receipt
	var readErr error
	for cursor := before; cursor < round.ledger.Cursor(); {
		var page []itemdelivery.Receipt
		page, readErr = round.ledger.RecordsAfter(cursor, 64)
		if readErr != nil || len(page) == 0 {
			break
		}
		newRecords = append(newRecords, page...)
		cursor = page[len(page)-1].Cursor
	}
	var resumed []itemdelivery.Receipt
	if err == nil && frame.Kind == itemdelivery.ReceiptResume {
		resumed, err = round.ledger.RecordsAfter(frame.Cursor, 64)
		if err == nil {
			resumed = append(resumed, itemdelivery.Receipt{Kind: itemdelivery.ReceiptSynchronized,
				GameID: frame.GameID, Epoch: round.ledger.Epoch(), Cursor: round.ledger.Cursor()})
		}
	}
	epoch, cursor := round.ledger.Epoch(), round.ledger.Cursor()
	round.mu.Unlock()
	if readErr != nil {
		return fail("journal_read_failed", readErr)
	}
	roomID, gameID, requester := session.RoomID, session.CurrentGameID, session.UIN
	result.afterResponse = func() {
		if server.workbookDelivery(gameID) != round {
			return
		}
		server.publishWorkbookReceipts(roomID, gameID, 0, newRecords)
		server.publishWorkbookReceipts(roomID, gameID, requester, resumed)
	}
	if err != nil {
		// There may be a new epoch to publish despite rejecting this write.
		rejected := workbookDeliveryRejectionEvent(session, event, frame, "journal_rejected", err)
		rejected.Result = fmt.Sprintf("game_%d_epoch_%d_cursor_%d_kind_%d_author_%d_sequence_%d_slot_%d", gameID, epoch, cursor, frame.Kind, frame.AuthorID, frame.Sequence, frame.Slot)
		server.log(rejected)
		result.response = response
		result.handledWithoutResponse = false
		return result
	}
	result.response, result.handledWithoutResponse = response, false
	result.result = fmt.Sprintf("qqt_workbook_delivery_game_%d_epoch_%d_cursor_%d_kind_%d", gameID, epoch, cursor, frame.Kind)
	return result
}

func (server *Server) changeWorkbookDeliveryAuthority(roomID uint16, gameID uint32, authority uint16) {
	round := server.workbookDelivery(gameID)
	if round == nil {
		return
	}
	round.mu.Lock()
	before := round.ledger.Cursor()
	err := round.ledger.ChangeAuthority(authority)
	records, readErr := round.ledger.RecordsAfter(before, 64)
	round.mu.Unlock()
	if err != nil || readErr != nil {
		server.log(logEvent{Level: "error", Event: "workbook_delivery_authority_change_failed", RoomID: fmt.Sprint(roomID),
			Result: fmt.Sprintf("game_%d_authority_%d", gameID, authority)})
		return
	}
	server.publishWorkbookReceipts(roomID, gameID, 0, records)
}

func (server *Server) publishWorkbookReceipts(roomID uint16, gameID, destinationUIN uint32, records []itemdelivery.Receipt) {
	server.mirrorWorkbookReceipts(gameID)
	for _, frame := range records {
		body, err := frame.MarshalBinary()
		if err != nil {
			continue
		}
		sequence := server.nextGameDataSequence()
		server.broadcastRoomNotificationWhere(roomID, 0, "qqt_workbook_delivery", func(recipient *connectionSession) bool {
			return destinationUIN == 0 || recipient.liveUIN.Load() == destinationUIN
		}, func(template []byte) ([]byte, error) {
			return game.BuildLocalGameEventPushForRecipient(template, roomID, sequence, itemdelivery.ReceiptSchema, body)
		})
	}
}

// Fill from the retained journal, rather than relying on which client happened
// to request a resend. This also covers an AI runtime installed after Epoch 1.
func (server *Server) mirrorWorkbookReceipts(gameID uint32) {
	server.competitiveAIMu.Lock()
	live := server.competitiveAIRuntime[gameID]
	server.competitiveAIMu.Unlock()
	round := server.workbookDelivery(gameID)
	if live == nil || round == nil {
		return
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	if live.stopped() {
		return
	}
	for {
		round.mu.Lock()
		page, err := round.ledger.RecordsAfter(live.runtime.DeliveryCursor(), 64)
		round.mu.Unlock()
		if err != nil || len(page) == 0 {
			return
		}
		for _, record := range page {
			// Catch up before exposing the actual result, using the same scene
			// clock as existing authority events. Elapsed time never creates it.
			if (record.Kind == itemdelivery.ReceiptCommitted || record.Kind == itemdelivery.ReceiptRetired) && record.SceneTimeMS >= battleengine.NativeRoundStartClockMS && record.SceneTimeMS <= battleengine.StandardRoundTimeMS {
				live.observeAuthorityClockLocked(record.SceneTimeMS, time.Now())
				target := competitiveAICompletedSceneFrameMS(record.SceneTimeMS, uint32(live.worldTick/time.Millisecond))
				if err := live.advanceToLocked(server, target, 0); err != nil {
					server.log(logEvent{Level: "error", Event: "workbook_delivery_ai_catchup_failed", RoomID: fmt.Sprint(live.roomID), ErrorContext: err.Error()})
					live.stopRuntime()
					return
				}
				if live.stopped() {
					return
				}
			}
			if err := live.runtime.AcceptDeliveryReceipt(record); err != nil {
				server.log(logEvent{Level: "error", Event: "workbook_delivery_ai_receipt_rejected", RoomID: fmt.Sprint(live.roomID),
					Result: fmt.Sprintf("game_%d_cursor_%d", gameID, record.Cursor), ErrorContext: err.Error()})
				live.stopRuntime()
				return
			}
		}
		live.recordPositionFrameLocked(live.runtime.EngineSnapshot())
	}
}
