package probe

import (
	"encoding/binary"
	"fmt"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

// Actual completion against temporary SQLite and recorded per-player FIFOs.
func TestCommittedCompetitiveResultPrecedesAbsoluteProfile(t *testing.T) {
	before, after := 0, 0
	for n := 0; n < 3; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			server, sessions, _, _, delivery, packet := retryCompetitiveFixture(t)
			wires := retryTimerRecordWires(server, sessions)
			delivery.connection = sessions[0].connection
			handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "analysis-game-over")
			if !handled || !ok {
				t.Fatal("completion failed")
			}
			deadline := time.Now().Add(time.Second)
			for {
				stream, _ := wires[0].snapshot()
				refresh, end := -1, -1
				balance := uint32(0)
				for i, raw := range frameLocalPackets(stream) {
					p, err := game.InspectLocalPacket(raw)
					if err != nil {
						t.Fatal(err)
					}
					if p.Command == game.PointsRefreshNotifyCommand {
						refresh = i
						balance = binary.BigEndian.Uint32(p.Payload[24:28])
					}
					if p.Command == game.GameEventNotifyCommand {
						ev, err := game.ParseNotifyGameEventPayload(p.Payload)
						if err == nil && ev.Schema == game.NotifyGameOverEvent {
							end = i
						}
					}
				}
				if refresh >= 0 && end >= 0 {
					saved, err := server.playerStore.Load(t.Context(), sessions[0].UIN)
					if err != nil || saved.GameInfo.Point != balance || balance < 1000000 {
						t.Fatal("durable balance mismatch", balance, saved.GameInfo.Point, err)
					}
					if refresh < end {
						before++
						t.Fatal("absolute profile arrived before result")
					} else {
						after++
					}
					if saved.GameInfo.WinNum != sessions[0].Profile.GameInfo.WinNum {
						t.Fatal("session win count differs from stored")
					}
					t.Logf("absolute_balance_index=%d GAME_OVER_index=%d durable_total=%d", refresh, end, balance)
					return
				}
				if time.Now().After(deadline) {
					t.Fatal("missing refresh or result", refresh, end)
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
	t.Logf("absolute refresh BEFORE GAME_OVER=%d AFTER=%d", before, after)
}

func TestCommittedCompetitiveDisplayUsesReceiptAfterPreviewChanges(t *testing.T) {
	server, sessions, battle, _, delivery, packet := retryCompetitiveFixture(t)
	wires := retryTimerRecordWires(server, sessions)
	delivery.connection = sessions[0].connection
	players, _ := server.players()
	const before = game.MaxPlayerExperience - 5
	for _, session := range sessions {
		_, err := players.UpdateProfile(t.Context(), session.UIN, func(p *game.PlayerProfile) error { p.GameInfo.Point = before; return nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "receipt-final")
	if !handled || !ok {
		t.Fatal("completion failed")
	}
	for i, session := range sessions {
		if !server.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "receipt-barrier") {
			t.Fatal("writer failed")
		}
		data, _ := wires[i].snapshot()
		finals := retryGameOvers(t, data)
		if len(finals) != 1 {
			t.Fatal("missing terminal", len(finals))
		}
		for _, row := range finals[0].Results {
			saved, err := server.playerStore.Load(t.Context(), sessions[int(row.PlayerID)-1].UIN)
			if err != nil {
				t.Fatal(err)
			}
			delta := saved.GameInfo.Point - before
			if row.Point != delta || row.TotalFieldScore() != delta || delta > 5 {
				t.Fatal("preview escaped instead of receipt", row, delta)
			}
			receipt, exists := battle.CommittedExperience(row.PlayerID)
			if !exists || receipt != delta {
				t.Fatal("receipt missing", receipt, delta)
			}
			// An idempotent replay cannot replace the first committed award with zero.
			battle.RecordCommittedExperience(row.PlayerID, 0)
			receipt, _ = battle.CommittedExperience(row.PlayerID)
			if receipt != delta {
				t.Fatal("replay overwrote receipt")
			}
		}
	}
}

func TestCommittedResultWaitsForDepartureReceiptWithoutHoldingRoomActor(t *testing.T) {
	server, sessions, battle, _, delivery, packet := retryCompetitiveFixture(t)
	wires := retryTimerRecordWires(server, sessions)
	delivery.connection = sessions[0].connection
	battle.BeginPendingExperienceCommit(1)
	handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "pending-departure")
	if !handled || ok {
		t.Fatal("uncommitted receipt escaped")
	}
	if err := runRoomActor(server, sessions[0].RoomID, "departure-pending-actor-progress", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	data, _ := wires[0].snapshot()
	if len(retryGameOvers(t, data)) != 0 {
		t.Fatal("terminal visible before departure commit")
	}
	battle.EndPendingExperienceCommit(1)
	handled, ok = server.deliverCompletedRoomGameOver(delivery, packet, "departure-receipt-ready")
	if !handled || !ok {
		t.Fatal("receipt did not unblock original terminal")
	}
}
