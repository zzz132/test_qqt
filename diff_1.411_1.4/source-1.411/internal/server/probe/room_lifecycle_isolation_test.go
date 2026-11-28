package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

func TestRetryTimerQueuedBeforeDeadlineExhaustsOnceAfterExpiry(t *testing.T) {
	server := &Server{logWriter: testDiscardWriter{}}
	retry := &roomCompletionRetry{deadline: time.Now().Add(30 * time.Millisecond)}
	calls := make(chan struct{}, 2)
	retry.onExhausted = func() { calls <- struct{}{} }
	server.retryRoomRewardWrite(retry, "", &roomRewardPersistenceError{errors.New("injected")}, func() {
		t.Error("expired queued attempt ran")
	})
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("queued timer that expired after the deadline never exhausted")
	}
	time.Sleep(100 * time.Millisecond)
	select {
	case <-calls:
		t.Fatal("exhaustion hook ran twice")
	default:
	}
}

func competitiveReceiptPoints(t *testing.T, server *Server, uin uint32) uint32 {
	t.Helper()
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	receipt, ok, err := players.CompetitiveSettlementReceipt(t.Context(), uin, 77)
	if err != nil || !ok {
		t.Fatalf("missing competitive receipt for %d: %v", uin, err)
	}
	return receipt.Points
}

type testDiscardWriter struct{}

func (testDiscardWriter) Write(data []byte) (int, error) { return len(data), nil }

func TestCommittedCompetitiveFinishFailureRecoversFinalizeOnly(t *testing.T) {
	server, sessions, _, db, delivery, packet := retryCompetitiveFixture(t)
	baseline := make(map[uint32]uint32, len(sessions))
	for _, p := range sessions {
		profile, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil {
			t.Fatal(err)
		}
		baseline[p.UIN] = profile.GameInfo.Point
	}
	delivery.settlementRetry = &roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}
	injected := false
	server.competitiveFinishTestHook = func() error {
		if !injected {
			injected = true
			return errors.New("injected post-commit actor finalization failure")
		}
		return nil
	}
	if handled, _ := server.deliverCompletedRoomGameOver(delivery, packet, "post-commit-finish-failure"); !handled {
		t.Fatal("completion was not handled")
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		state, exists := server.worldState().Room(sessions[0].RoomID)
		if exists && state.Snapshot().Phase == roomstate.PhasePreparing {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	state, _ := server.worldState().Room(sessions[0].RoomID)
	if snapshot := state.Snapshot(); snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 {
		t.Fatalf("post-commit failure did not finalize the room: %+v", snapshot)
	}
	var claims int
	if err := db.QueryRow(`SELECT COUNT(*) FROM room_settlement_batches WHERE game_id=77`).Scan(&claims); err != nil || claims != 1 {
		t.Fatalf("post-commit recovery lost the room marker: %d %v", claims, err)
	}
	for _, p := range sessions {
		paid := competitiveReceiptPoints(t, server, p.UIN)
		want := baseline[p.UIN] + paid
		stored, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil || stored.GameInfo.Point != want {
			t.Fatalf("post-commit recovery paid %d, want baseline %d + receipt %d: %+v %v", stored.GameInfo.Point, baseline[p.UIN], paid, stored.GameInfo, err)
		}
		time.Sleep(150 * time.Millisecond)
		again, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil || again.GameInfo.Point != want {
			t.Fatalf("post-commit recovery kept growing: %+v -> %+v %v", stored.GameInfo, again.GameInfo, err)
		}
	}
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementCommitted {
		t.Fatalf("post-commit recovery downgraded the decision: %v", decision)
	}
}

func TestReconcileUnknownSixTimesSealsRealRoomAndKeepsMembers(t *testing.T) {
	server, sessions, _, db, delivery, _ := retryCompetitiveFixture(t)
	if _, err := db.Exec(`DROP TABLE room_settlement_batches`); err != nil {
		t.Fatal(err)
	}
	owner := server.newRoomSettlementOwner(sessions[0].RoomID, 77)
	lease, err := server.beginRoomSettlementWrite(77, owner, server.currentSettlementRoom(sessions[0].RoomID))
	if err != nil {
		t.Fatal(err)
	}
	lease.Keep()
	recipients := []roomSettlementRecipient{{UIN: sessions[0].UIN, Stage: 77}, {UIN: sessions[1].UIN, Stage: 77}}
	plan := server.roomResultReconcilePlan(sessions[0].RoomID, 77, owner, recipients, delivery.competitiveRoomSettlement, nil, false, "")
	plan.attempt = roomSettlementReconcileAttempts - 1
	server.reconcileExhaustedRoomSettlementNow(plan)
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementUnresolved {
		t.Fatalf("unknown query did not seal Unresolved: %v", decision)
	}
	state, exists := server.worldState().Room(sessions[0].RoomID)
	if !exists || len(state.Snapshot().Members) != 2 {
		t.Fatalf("sealed game removed actual members: %+v", state.Snapshot())
	}
	if err := runRoomActor(server, sessions[0].RoomID, "sealed-room-drain", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if snapshot := state.Snapshot(); snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 {
		t.Fatalf("sealed game did not close its display: %+v", snapshot)
	}
	if _, err := server.beginRoomSettlementRead(77, nil); !errors.Is(err, errRoomSettlementUnresolved) {
		t.Fatalf("new payment was not closed after sealing: %v", err)
	}
	if err := runRoomActor(server, sessions[0].RoomID, "sealed-new-game", func() error {
		if _, err := server.worldState().SetReady(sessions[1].UIN, true); err != nil {
			return err
		}
		_, err := server.worldState().StartMatchWithID(sessions[0].UIN, 99)
		return err
	}); err != nil {
		t.Fatalf("sealed room could not start a new game: %v", err)
	}
}

func TestOldSealedReceiptDoesNotTouchSameRoomNewGame(t *testing.T) {
	server, sessions, _, db, delivery, packet := retryCompetitiveFixture(t)
	delivery.settlementRetry = &roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "isolated-old-game"); !handled || !ok {
		t.Fatalf("old settlement failed: %t/%t", handled, ok)
	}
	wires := retryTimerRecordWires(server, sessions)
	server.dropRoomSettlementCommittedMark(77)
	var owner, completionKey string
	if err := db.QueryRow(`SELECT owner,completion_key FROM room_settlement_batches WHERE game_id=77`).Scan(&owner, &completionKey); err != nil {
		t.Fatal(err)
	}
	var recipients []roomSettlementRecipient
	rows, err := db.Query(`SELECT uin, stage_game_id FROM player_match_reward_events WHERE stage_game_id=77 ORDER BY uin`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var recipient roomSettlementRecipient
		if err := rows.Scan(&recipient.UIN, &recipient.Stage); err != nil {
			t.Fatal(err)
		}
		recipients = append(recipients, recipient)
	}
	rows.Close()
	commit := *delivery.competitiveRoomSettlement
	commit.SettlementOwner = owner
	plan := server.roomResultReconcilePlan(sessions[0].RoomID, 77, owner, recipients, &commit, nil, false, completionKey)
	if !server.storeRoomSettlementRecovery(plan, "sealed-old-game") {
		t.Fatal("could not store old recovery evidence")
	}
	gate := server.settlementGate(77)
	gate.mu.Lock()
	gate.state, gate.owner = roomstate.MatchSettlementUnresolved, owner
	gate.mu.Unlock()
	if err := runRoomActor(server, sessions[0].RoomID, "old-game-new-round", func() error {
		if _, err := server.worldState().SetReady(sessions[1].UIN, true); err != nil {
			return err
		}
		if _, err := server.worldState().StartMatchWithID(sessions[0].UIN, 99); err != nil {
			return err
		}
		server.projectRoomMatch(sessions[0].RoomID, 99, 1804)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before := make(map[uint32]uint32)
	for _, p := range sessions {
		profile, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil {
			t.Fatal(err)
		}
		before[p.UIN] = profile.GameInfo.Point
	}
	if err := server.resumeUnresolvedRoomSettlement(77); err != nil {
		t.Fatalf("old committed receipt did not recover: %v", err)
	}
	state, _ := server.worldState().Room(sessions[0].RoomID)
	if snapshot := state.Snapshot(); snapshot.ActiveGameID != 99 {
		t.Fatalf("old recovery changed the new game: %+v", snapshot)
	}
	for i, p := range sessions {
		profile, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil || profile.GameInfo.Point != before[p.UIN] {
			t.Fatalf("old recovery overwrote a new-game profile: %+v vs %d %v", profile.GameInfo, before[p.UIN], err)
		}
		if !server.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "old-game-isolation-barrier") {
			t.Fatal("writer failed")
		}
		stream, _ := wires[i].snapshot()
		if finals := retryGameOvers(t, stream); len(finals) != 0 {
			t.Fatalf("old GAME_OVER reached the new game: %d", len(finals))
		}
	}
}

var _ = context.Background

type settlementEventLog struct{ events chan string }

func (writer settlementEventLog) Write(data []byte) (int, error) {
	for _, event := range []string{"room_settlement_reconcile_probe", "adventure_damage_completion_deny_before_write", "room_settlement_abandoned"} {
		if bytes.Contains(data, []byte(`"event":"`+event+`"`)) {
			select {
			case writer.events <- event:
			default:
			}
		}
	}
	return len(data), nil
}

func TestDamageDeadlineAfterAttemptProbesInsteadOfNeverWritten(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("explicit static map catalog required")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	server, sessions, battle, _ := newDamageProbeFixture(t)
	server.mapCatalog = catalog
	db := retrySettlementDatabase(t, server, sessions)
	events := make(chan string, 8)
	server.logMu.Lock()
	server.logWriter = settlementEventLog{events: events}
	server.logMu.Unlock()
	damageFeature(t, server, sessions[0], "ready 1")
	hit := probeDamageOriginals(t, server, sessions, false)
	probeDamageUpload(t, server, sessions[0], probeDamageToken, hit)
	if _, err := battle.RecordNPCDeath(1000); err != nil {
		t.Fatal(err)
	}
	rejectRetrySettlement(t, db)
	body := make([]byte, 14)
	binary.BigEndian.PutUint16(body[0:2], 1)
	binary.BigEndian.PutUint32(body[2:6], 90000)
	binary.BigEndian.PutUint32(body[6:10], game.NoRemoteContinueFileIDWire)
	terminal := sendAdventureTransitionEvent(t, server, sessions[0], 5, game.RequestGameNextMap, body)
	if terminal.afterResponse == nil {
		t.Fatal("actual terminal did not defer audit")
	}
	terminal.afterResponse()
	damageFeature(t, server, sessions[0], "Z|"+probeDamageToken+"|1|0|0")
	waitRetryState(t, server, sessions[0].RoomID, roomstate.PhaseSettling)
	value, _ := server.adventureDamageCompletions.Load(uint32(77))
	if value == nil {
		t.Fatal("damage continuation disappeared")
	}
	pending := value.(*adventureDamageCompletion)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var prepared bool
		_ = runRoomActor(server, sessions[0].RoomID, "inspect-damage-attempt", func() error {
			prepared = len(pending.recipients) != 0
			return nil
		})
		if prepared {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := runRoomActor(server, sessions[0].RoomID, "expire-damage-deadline", func() error {
		pending.retryFailures = roomSettlementRetryAttempts
		pending.retryDeadline = time.Now().Add(-time.Second)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sawProbe := false
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case event := <-events:
			if event == "room_settlement_reconcile_probe" {
				sawProbe = true
			}
		case <-time.After(20 * time.Millisecond):
		}
		if sawProbe {
			break
		}
	}
	if !sawProbe {
		t.Fatal("damage deadline after a real attempt did not probe durable receipts")
	}
	for _, p := range sessions {
		profile, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil || profile.GameInfo.ExtPoint != application.AdventureProgressionBonusLimit {
			t.Fatalf("damage deadline probe paid or lost a reward: %+v %v", profile.GameInfo, err)
		}
	}
}
