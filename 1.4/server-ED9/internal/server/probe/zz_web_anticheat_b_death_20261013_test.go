package probe

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// These tests use the existing synthetic room/net.Pipe fixture. Close and
// unregister use the real lifecycle methods; continuation and stale-profile
// cases deliberately model invalid cached input. No real account is used.
func webAnticheatBDeathPacket(t *testing.T, sender *connectionSession, tag uint32, schema uint16, body []byte) []byte {
	t.Helper()
	payload, err := game.MarshalGameEventPayload(sender.UIN, tag, schema, body)
	if err != nil {
		t.Fatal(err)
	}
	return testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, sender.RoomID, sender.UIN, payload)
}

func webAnticheatBDispatchDeath(server *Server, sender *connectionSession, packet []byte) tcpDispatchOutcome {
	sender.mu.Lock()
	defer sender.mu.Unlock()
	// Keep the common authenticated-business boundary enabled. Calling only
	// handleGameEventMessage would omit checks that production already has.
	return server.dispatchTCPMessage(ListenerConfig{Response: ResponseConfig{
		QQTLoginSuccess: true, QQTGameEventRelay: true,
	}}, sender, "web-anticheat-b-death", "local", "remote", packet)
}

func webAnticheatBAssertNoDeathWork(t *testing.T, result tcpDispatchOutcome) {
	t.Helper()
	if len(result.response) != 0 || len(result.followUp) != 0 || len(result.startFollowUp) != 0 ||
		result.completeAdventureAfterSend || result.completeCompetitiveAfterSend ||
		result.adventureSettlement != nil || result.adventureRoomSettlement != nil ||
		result.competitiveRoomSettlement != nil || result.finalVictorySchedule != nil {
		t.Fatalf("invalid death input prepared an ACK, scene delivery or settlement: %+v", result)
	}
}

func TestWebAnticheatBAdventureDeathRejectsRetiredConnection(t *testing.T) {
	for _, state := range []string{"closed", "continuation", "unregistered"} {
		for _, schema := range []uint16{game.NotifyPlayerDieEvent, game.NotifyPlayerKilled} {
			t.Run(fmt.Sprintf("%s/0x%04x", state, schema), func(t *testing.T) {
				server, owner, peer, battle := newAdventureKillTransitionFixture(t)
				body := adventureTransitionDeathBody(t, peer.Profile.PlayerID, 1000)
				if schema == game.NotifyPlayerKilled {
					body = adventureTransitionKilledBody(t, 30001, peer.Profile.PlayerID, 1000)
				}
				packet := webAnticheatBDeathPacket(t, owner, 1, schema, body)
				switch state {
				case "closed":
					if owner.closeTransport() {
						t.Fatal("fixture transport was already closed")
					}
				case "continuation":
					owner.continuation = true
				case "unregistered":
					server.unregisterLiveSession(owner.connection)
					if server.liveSessionForConnection(owner.connection) != nil || !owner.transportClosed.Load() {
						t.Fatal("real unregister did not retire the transport and registry entry")
					}
				}
				if owner.liveUIN.Load() != owner.UIN {
					t.Fatal("fixture no longer represents a retired frame with its authenticated identity retained")
				}
				result := webAnticheatBDispatchDeath(server, owner, packet)
				webAnticheatBAssertNoDeathWork(t, result)
				transition, err := battle.PrepareNextStage(owner.Profile.PlayerID)
				if err != nil || len(transition.Survivors) != 2 || len(transition.SettledOut) != 0 {
					t.Fatalf("retired reporter changed doorway participants: %+v, err=%v", transition, err)
				}
			})
		}
	}
}

func TestWebAnticheatBAdventureDeathRejectsStaleActorProjection(t *testing.T) {
	server, owner, peer, battle := newAdventureKillTransitionFixture(t)
	ownerID := owner.Profile.PlayerID
	// The account's server room membership is still ownerID. A stale cached
	// profile must not let the self-report exception eliminate peer instead.
	owner.Profile.PlayerID = peer.Profile.PlayerID
	body := adventureTransitionDeathBody(t, peer.Profile.PlayerID, 1000)
	packet := webAnticheatBDeathPacket(t, owner, 1, game.NotifyPlayerDieEvent, body)
	result := webAnticheatBDispatchDeath(server, owner, packet)
	webAnticheatBAssertNoDeathWork(t, result)
	transition, err := battle.PrepareNextStage(ownerID)
	if err != nil || len(transition.Survivors) != 2 || len(transition.SettledOut) != 0 {
		t.Fatalf("stale actor projection changed doorway participants: %+v, err=%v", transition, err)
	}
}

func TestWebAnticheatBAdventureNPCDeathCannotAdvanceAfterReporterClosed(t *testing.T) {
	server, owner, peer, battle := newAdventureKillTransitionFixture(t)
	if err := battle.AdvanceStageWithRule(1602, 9, 2, owner.Profile.PlayerID, battle.Participants()); err != nil {
		t.Fatal(err)
	}
	server.projectRoomAdventureStageFromLockedSession(nil, owner.RoomID, owner.CurrentGameID, 78, 1602, adventureParticipantIDs(battle.Participants()))
	owner.closeTransport()
	body := adventureTransitionDeathBody(t, 30001, 1000)
	packet := webAnticheatBDeathPacket(t, owner, 1, game.NotifyPlayerDieEvent, body)
	result := webAnticheatBDispatchDeath(server, owner, packet)
	statistics, err := battle.PlayerStatistics(peer.Profile.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	// Admit one valid death through the unchanged match method. One accepted
	// death cannot clear this two-NPC stage; a retired report must not supply
	// the other count. This checks the actual PrepareNextStage state gate and
	// does not require synthetic client map files or a NEXT_MAP crypto bypass.
	if _, err = battle.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	transition, advanceErr := battle.PrepareNextStage(peer.Profile.PlayerID)
	if statistics.KillCount != 0 || advanceErr == nil {
		t.Fatalf("retired NPC report supplied clear progress: stats=%+v transition=%+v err=%v", statistics, transition, advanceErr)
	}
	webAnticheatBAssertNoDeathWork(t, result)
}

func TestWebAnticheatBAdventureDeathPreservesCurrentReporterAndProxy(t *testing.T) {
	for _, method := range []string{"peer-self", "host-death-proxy", "host-killed-proxy"} {
		t.Run(method, func(t *testing.T) {
			server, owner, peer, battle := newAdventureKillTransitionFixture(t)
			reporter, schema := owner, uint16(game.NotifyPlayerDieEvent)
			body := adventureTransitionDeathBody(t, peer.Profile.PlayerID, 1000)
			if method == "peer-self" {
				reporter = peer
			} else if method == "host-killed-proxy" {
				schema = game.NotifyPlayerKilled
				body = adventureTransitionKilledBody(t, 30001, peer.Profile.PlayerID, 1000)
			}
			packet := webAnticheatBDeathPacket(t, reporter, 1, schema, body)
			for attempt := 0; attempt < 2; attempt++ {
				result := webAnticheatBDispatchDeath(server, reporter, packet)
				if len(result.response) == 0 || len(result.followUp) != 0 || len(result.startFollowUp) != 0 ||
					result.completeAdventureAfterSend || result.adventureRoomSettlement != nil {
					t.Fatalf("current reporter/proxy retry %d lost its ACK or duplicated scene/settlement: %+v", attempt, result)
				}
			}
			transition, err := battle.PrepareNextStage(owner.Profile.PlayerID)
			if err != nil || len(transition.Survivors) != 1 || transition.Survivors[0].PlayerID != owner.Profile.PlayerID ||
				len(transition.SettledOut) != 1 || transition.SettledOut[0].Participant.PlayerID != peer.Profile.PlayerID {
				t.Fatalf("valid death/proxy did not preserve its single lifecycle effect: %+v, err=%v", transition, err)
			}
		})
	}
}

func TestWebAnticheatBAdventureDeathPreservesNativeTypeMultiplicity(t *testing.T) {
	server, owner, _, battle := newAdventureKillTransitionFixture(t)
	body := adventureTransitionDeathBody(t, 30001, 1000)
	// A reliable NPC death identifies a type, not a unique instance. Separate
	// reports for two instances may share the same body; do not deduplicate it.
	for tag := uint32(1); tag <= 2; tag++ {
		packet := webAnticheatBDeathPacket(t, owner, tag, game.NotifyPlayerDieEvent, body)
		result := webAnticheatBDispatchDeath(server, owner, packet)
		if len(result.response) == 0 || len(result.followUp) != 0 || result.completeAdventureAfterSend {
			t.Fatalf("native NPC type report %d was altered: %+v", tag, result)
		}
	}
	statistics, err := battle.PlayerStatistics(owner.Profile.PlayerID)
	if err != nil || statistics.KillCount != 2 {
		t.Fatalf("distinct native NPC reports did not keep their existing count: %+v, err=%v", statistics, err)
	}
}

func TestWebAnticheatBAdventureDeathRejectionUsesBoundedBucket(t *testing.T) {
	server, owner, peer, battle := newAdventureKillTransitionFixture(t)
	owner.closeTransport()
	var log bytes.Buffer
	server.logWriter = &log
	server.config.LogLevel = "warn"
	body := adventureTransitionDeathBody(t, peer.Profile.PlayerID, 1000)
	packet := webAnticheatBDeathPacket(t, owner, 1, game.NotifyPlayerDieEvent, body)
	webAnticheatBAssertNoDeathWork(t, webAnticheatBDispatchDeath(server, owner, packet))
	// Pin the established window so a slow/race build cannot legitimately
	// emit a second sample during these 999 remaining real dispatches. Only
	// the clock is arranged here; the assertion uses the actual log output.
	deathKind := qqt4MatchInputKind(2)
	if int(deathKind) >= len(server.matchInputRejections.buckets) {
		t.Fatal("death input has no fixed rejection budget")
	}
	server.matchInputRejections.mu.Lock()
	server.matchInputRejections.buckets[deathKind].last = time.Now().Add(time.Hour)
	server.matchInputRejections.mu.Unlock()
	for attempt := 1; attempt < 1000; attempt++ {
		webAnticheatBAssertNoDeathWork(t, webAnticheatBDispatchDeath(server, owner, packet))
	}
	if records := bytes.Count(log.Bytes(), []byte("\n")); records != 1 {
		t.Fatalf("1000 retired death dispatches wrote %d log records, want one summary", records)
	}
	if !bytes.Contains(log.Bytes(), []byte("match_input_rejected_summary")) ||
		!bytes.Contains(log.Bytes(), []byte("kind_2_rejections_1")) {
		t.Fatal("bounded death rejection evidence was lost or used another input budget")
	}
	transition, err := battle.PrepareNextStage(owner.Profile.PlayerID)
	if err != nil || len(transition.Survivors) != 2 || len(transition.SettledOut) != 0 {
		t.Fatalf("repeated rejected input changed lifecycle: %+v, err=%v", transition, err)
	}
}
