package probe

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// These cases use the production REQUEST_PLAY handler. They can be compiled
// against the unmodified source to capture the before result; no new guard
// symbol or replacement parser is needed by the test fixture.
func TestQQT4CrashGuardAReliableMalformedBurstIsBounded(t *testing.T) {
	for _, scenario := range []string{"envelope_length", "known_body_shape", "server_owned_notify"} {
		t.Run(scenario, func(t *testing.T) {
			f, battle := qqt4LeaveFixture(t)
			room, ok := f.server.worldState().Room(7)
			if !ok {
				t.Fatal("synthetic room missing")
			}
			before := room.Snapshot()
			beforeSequence := f.server.gameDataSeq.Load()
			bomb := qqt2AuthorityBomb(t, 1, game.PlayerUseBomb)
			payload, err := game.MarshalGameEventPayload(f.sender.UIN, 17, game.PlayerUseBomb, bomb.Data)
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "envelope_length":
				// Keep the declared event size but shorten the actual payload.
				payload = payload[:len(payload)-1]
			case "known_body_shape":
				payload, err = game.MarshalGameEventPayload(f.sender.UIN, 17, game.PlayerUseBomb, nil)
			case "server_owned_notify":
				payload, err = game.MarshalGameEventPayload(f.sender.UIN, 17, game.NotifyPlayerEatBomb, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			wire := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, f.sender.Profile.PlayerID, f.sender.UIN, payload)
			started := time.Now()
			for i := 0; i < 1000; i++ {
				if time.Since(started) > 5*time.Second {
					t.Fatal("bounded synthetic rejection burst exceeded five seconds")
				}
				result := f.server.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, f.sender, "crash-guard-a", "loopback", "synthetic", wire)
				if !result.handled || len(result.response) != 0 || len(result.followUp) != 0 || len(result.startFollowUp) != 0 ||
					result.afterResponse != nil || result.afterFollowUp != nil || result.afterStartFollowUp != nil ||
					result.completeAdventureAfterSend || result.completeCompetitiveAfterSend ||
					result.adventureSettlement != nil || result.adventureRoomSettlement != nil || result.competitiveRoomSettlement != nil || result.finalVictorySchedule != nil {
					t.Fatalf("rejected input retained response, delivery, or state work: %+v", result)
				}
			}
			if count := bytes.Count(f.log.Bytes(), []byte("match_input_rejected_summary")); count != 1 {
				t.Fatalf("1000 rejected inputs emitted %d summaries, want 1", count)
			}
			if count := bytes.Count(f.log.Bytes(), []byte{'\n'}); count != 1 {
				t.Fatalf("1000 rejected inputs emitted %d log records, want 1", count)
			}
			if f.server.gameDataSeq.Load() != beforeSequence || !reflect.DeepEqual(room.Snapshot(), before) ||
				!battle.HasParticipant(1) || !battle.HasParticipant(2) || !battle.IsArbitrator(1) {
				t.Fatal("rejected burst consumed a sequence or changed membership/authority")
			}
			// A real loopback recipient must remain silent throughout a bounded
			// receive wait. A healthy same-session request then gets its ACK,
			// and normal Type-2 delivery and same-sequence retransmission work.
			f.read(t, nil, false)
			goodResult := sendReliableBossRuleEvent(t, f.server, f.sender, 17, game.PlayerUseBomb, bomb.Data)
			if !goodResult.handled || len(goodResult.response) == 0 {
				t.Fatalf("healthy request failed after malformed burst: %+v", goodResult)
			}
			good, _ := qqt4LeaveBatch(t, 1, bomb)
			f.send(t, good, 31)
			f.read(t, good, true)
			f.send(t, good, 31)
			f.read(t, good, true)
			t.Logf("synthetic rejected=1000, reliable ACK=1, UDP deliveries=2, elapsed=%s", time.Since(started))
		})
	}
}

func TestQQT4CrashGuardAReliableExistingRejectionBucketStaysIndependent(t *testing.T) {
	f, _ := qqt4LeaveFixture(t)
	started := time.Now()
	for i := 0; i < 1000; i++ {
		if time.Since(started) > 5*time.Second {
			t.Fatal("bounded two-class rejection burst exceeded five seconds")
		}
		for _, schema := range []uint16{game.PlayerUseBomb, game.NotifyPlayerLeave} {
			result := sendReliableBossRuleEvent(t, f.server, f.sender, uint32(i+1), schema, nil)
			if !result.handled || len(result.response) != 0 || len(result.followUp) != 0 || len(result.startFollowUp) != 0 {
				t.Fatalf("schema 0x%04X accepted malformed or server-owned input", schema)
			}
		}
	}
	if count := bytes.Count(f.log.Bytes(), []byte("match_input_rejected_summary")); count != 2 {
		t.Fatalf("two fixed rejection classes emitted %d summaries, want 2", count)
	}
	if count := bytes.Count(f.log.Bytes(), []byte{'\n'}); count != 2 {
		t.Fatalf("two rejection classes emitted %d records, want 2", count)
	}
}
