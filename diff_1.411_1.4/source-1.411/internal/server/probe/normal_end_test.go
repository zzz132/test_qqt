package probe

import (
	"qqtang/internal/protocol/game"
	"testing"
)

func TestAdventureNormalGameOverClosesAuthorizedFinalVictory(t *testing.T) {
	server, sessions, battle, _ := adventurePenaltyParty(t, 1)
	server.serverLifecycle = newServerLifecycle()
	t.Cleanup(func() { close(server.done); server.wg.Wait() })
	session := sessions[0]
	if _, err := battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	server.scheduleAdventureFinalVictory(adventureFinalVictorySchedule{
		gameID: session.CurrentGameID, roomID: session.RoomID, clientTime: 90000, battle: battle,
	})
	// A valid native end closes pickups immediately rather than adding the
	// remaining fallback countdown after it.
	// The client cannot replace the server's cleared-stage outcome or score.
	data := game.GameOverData{Time: 90000, GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultLoss, Point: ^uint32(0)}}}
	body, err := data.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := game.MarshalGameEventPayload(session.UIN, 1, game.NotifyGameOverEvent, body)
	if err != nil {
		t.Fatal(err)
	}
	frame := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, session.RoomID, session.UIN, payload)
	output, err := server.handleMatchGameOver(session, frame, game.GameEvent{UIN: session.UIN, Schema: game.NotifyGameOverEvent, Body: body})
	if err != nil || output.handledWithoutResponse || !output.completeAdventureAfterSend || output.adventureSettlement == nil {
		t.Fatalf("normal final GAME_OVER deferred: %+v %v", output, err)
	}
	if output.adventureSettlement.Result != game.GameResultWin {
		t.Fatal("client replaced authoritative win")
	}
	if battle.ReplaySnapshot().FinalVictoryPending || battle.CanCollectActivity(1, session.UIN) {
		t.Fatal("normal end left pickups open")
	}
}
