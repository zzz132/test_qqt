package probe

import (
	"bytes"
	"fmt"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
	"time"
)

func teamStepParty(t *testing.T) (*Server, *connectionSession, *connectionSession, *teamStepStage) {
	t.Helper()
	server, owner, peer, _ := newAdventureKillTransitionFixture(t)
	server.done = make(chan struct{})
	server.config.EnableTeamStepBossRule = true
	server.playerStore = openStaffMuteStore(t)
	for _, s := range []*connectionSession{owner, peer} {
		s.teamStepsReady.Store(true)
		if err := server.playerStore.Save(t.Context(), s.UIN, s.Profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.players(); err != nil {
		t.Fatal(err)
	}
	cleanupTestTCPSenders(t, server)
	t.Cleanup(func() {
		server.mu.Lock()
		server.closed = true
		close(server.done)
		server.mu.Unlock()
		server.wg.Wait()
	})
	stage := server.prepareTeamStepStage(owner, game.GameBeginData{GameID: 77, MapID: 1601, Players: []game.PlayerGameInfo{{PlayerID: owner.Profile.PlayerID}, {PlayerID: peer.Profile.PlayerID}}}, []uint16{30104})
	if stage == nil || !stage.rosterComplete {
		t.Fatal("stage not armed")
	}
	return server, owner, peer, stage
}
func stepReportCommand(stage *teamStepStage, s *connectionSession, q uint64, complete bool) []string {
	v := 0
	if complete {
		v = 1
	}
	return strings.Fields(fmt.Sprintf("team-steps report %s %d %d %d %d %d 20 0 200", stage.Nonce, stage.BossID, stage.DeathTime, s.Profile.PlayerID, v, q))
}
func TestTeamStepStrictBoundaryAndFractionalTeamSum(t *testing.T) {
	for _, tc := range []struct {
		name     string
		one, two uint64
		ban      bool
	}{
		{"zero", 0, 0, true}, {"below", teamStepThresholdQ - 1, 0, true},
		{"exact", teamStepThresholdQ / 2, teamStepThresholdQ / 2, false},
		{"fractional_sum", uint64(2.75 * 40 * 1024), uint64(2.25 * 40 * 1024), false},
		{"above", teamStepThresholdQ, 100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, owner, peer, stage := teamStepParty(t)
			if server.prepareTeamStepBossDeath(owner, game.PlayerDeathEvent{PlayerID: 30104, ClientTime: 200}) == nil {
				t.Fatal("accepted boss cut missing")
			}
			for i, s := range []*connectionSession{owner, peer} {
				q := tc.one
				if i == 1 {
					q = tc.two
				}
				r := server.handleTeamStepCommand(s, nil, stepReportCommand(stage, s, q, true))
				if r.result != "qqt_team_steps_recorded" {
					t.Fatal(r.result)
				}
			}
			server.decideTeamStepStage(stage, false)
			for _, s := range []*connectionSession{owner, peer} {
				p, e := server.playerStore.Load(t.Context(), s.UIN)
				if e != nil || p.BanActive(time.Now()) != tc.ban {
					t.Fatalf("uin=%d banned=%v expected=%v err=%v", s.UIN, p.BanActive(time.Now()), tc.ban, e)
				}
				if s.moderationKicked.Load() != tc.ban {
					t.Fatal("disconnect before/without committed ban")
				}
			}
			if !stage.decided {
				t.Fatal("no decision")
			}
		})
	}
}
func TestTeamStepMissingOldClientAndGapStayUnknown(t *testing.T) {
	for _, mode := range []string{"missing", "old_client", "incomplete", "changed_source"} {
		t.Run(mode, func(t *testing.T) {
			server, owner, peer, stage := teamStepParty(t)
			if mode == "old_client" {
				stage.Members[1].capable = false
				stage.rosterComplete = false
			}
			server.prepareTeamStepBossDeath(owner, game.PlayerDeathEvent{PlayerID: 30104, ClientTime: 200})
			server.handleTeamStepCommand(owner, nil, stepReportCommand(stage, owner, 0, true))
			if mode == "incomplete" {
				server.handleTeamStepCommand(peer, nil, stepReportCommand(stage, peer, 0, false))
			}
			if mode == "changed_source" {
				old := stage.Members[1].session
				stage.Members[1].session = &connectionSession{}
				r := server.handleTeamStepCommand(peer, nil, stepReportCommand(stage, peer, 0, true))
				if r.result != "qqt_team_steps_rejected" {
					t.Fatal("foreign owning connection accepted")
				}
				stage.Members[1].session = old
			}
			server.decideTeamStepStage(stage, true)
			for _, s := range []*connectionSession{owner, peer} {
				p, _ := server.playerStore.Load(t.Context(), s.UIN)
				if p.BannedUntil != 0 || s.moderationKicked.Load() {
					t.Fatal("Unknown treated as zero")
				}
			}
		})
	}
}
func TestTeamStepRejectsWrongActorCutMalformedAndClosed(t *testing.T) {
	server, owner, peer, stage := teamStepParty(t)
	server.prepareTeamStepBossDeath(owner, game.PlayerDeathEvent{PlayerID: 30104, ClientTime: 200})
	for _, variant := range []string{"actor", "nonce", "death", "boss", "overflow", "first", "closed"} {
		t.Run(variant, func(t *testing.T) {
			args := stepReportCommand(stage, owner, 0, true)
			switch variant {
			case "actor":
				args[5] = fmt.Sprint(peer.Profile.PlayerID)
			case "nonce":
				args[2] = strings.Repeat("f", 32)
			case "death":
				args[4] = "201"
			case "boss":
				args[3] = "30105"
			case "overflow":
				args[7] = "4294967296"
			case "first":
				args[9] = "1"
			case "closed":
				owner.transportClosed.Store(true)
				defer owner.transportClosed.Store(false)
			}
			if r := server.handleTeamStepCommand(owner, nil, args); r.result != "qqt_team_steps_rejected" {
				t.Fatal("invalid source/body accepted", variant, r.result)
			}
		})
	}
	if len(stage.Reports) != 0 {
		t.Fatal("rejected report mutated stage")
	}
}
func TestTeamStepDuplicateDeathAndReportCannotResetOrExtend(t *testing.T) {
	server, owner, peer, stage := teamStepParty(t)
	server.prepareTeamStepBossDeath(owner, game.PlayerDeathEvent{PlayerID: 30104, ClientTime: 200})
	if callback := server.prepareTeamStepBossDeath(owner, game.PlayerDeathEvent{PlayerID: 30104, ClientTime: 201}); callback != nil || stage.DeathTime != 200 {
		t.Fatal("death retry changed cut")
	}
	for _, s := range []*connectionSession{owner, peer} {
		args := stepReportCommand(stage, s, 0, true)
		server.handleTeamStepCommand(s, nil, args)
		server.handleTeamStepCommand(s, nil, args)
	}
	server.decideTeamStepStage(stage, false)
	p, _ := server.playerStore.Load(t.Context(), owner.UIN)
	until := p.BannedUntil
	server.decideTeamStepStage(stage, true)
	p, _ = server.playerStore.Load(t.Context(), owner.UIN)
	if p.BannedUntil != until {
		t.Fatal("retry extended ban")
	}
}
func TestTeamStepNewStageDoesNotConsumeOldCut(t *testing.T) {
	server, owner, peer, old := teamStepParty(t)
	server.prepareTeamStepBossDeath(owner, game.PlayerDeathEvent{PlayerID: 30104, ClientTime: 200})
	owner.CurrentStageGameID = 333
	owner.CurrentMapID = 1627
	newStage := server.prepareTeamStepStage(owner, game.GameBeginData{GameID: 333, MapID: 1627, Players: []game.PlayerGameInfo{{PlayerID: owner.Profile.PlayerID}, {PlayerID: peer.Profile.PlayerID}}}, []uint16{30104})
	if newStage == nil || newStage.Nonce == old.Nonce {
		t.Fatal("stage reused")
	}
	server.handleTeamStepCommand(owner, nil, stepReportCommand(old, owner, 0, true))
	if len(newStage.Reports) != 0 || newStage.cut || len(old.Reports) != 1 {
		t.Fatal("old cut poisoned new stage")
	}
	if r := server.handleTeamStepCommand(peer, nil, stepReportCommand(newStage, peer, 0, true)); r.result != "qqt_team_steps_rejected" {
		t.Fatal("report before accepted death")
	}
}
func TestTeamStepActualDeathDispatcherPreservesAuthoritativeMirrorCallback(t *testing.T) {
	server, owner, _, stage := teamStepParty(t)
	result := sendAdventureTransitionEvent(t, server, owner, 99, game.NotifyPlayerDieEvent, adventureTransitionDeathBody(t, 30104, 200))
	if !result.handled || len(result.response) == 0 || len(result.followUp) != 0 || result.afterResponse == nil || !stage.cut {
		t.Fatalf("mirror lost ACK or authoritative step work: handled=%v response=%d scene=%d after=%v cut=%v result=%s", result.handled, len(result.response), len(result.followUp), result.afterResponse != nil, stage.cut, result.result)
	}
	result.afterResponse()
}
func TestTeamStepArmPrecedesActualGameBeginAndLegacyCompatible(t *testing.T) {
	for _, ready := range []bool{true, false} {
		t.Run(fmt.Sprint(ready), func(t *testing.T) {
			server, owner, request, _ := contestDamageEntryFixture(t)
			server.config.EnableTeamStepBossRule = true
			owner.teamStepsReady.Store(ready)
			result := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, owner, "steps", "local", "remote", request)
			if !result.handled || len(result.followUp) == 0 {
				t.Fatal("real start failed", result.result)
			}
			if run := server.contest(owner.CurrentGameID); run != nil {
				defer run.archive.Close(0)
			}
			frames := frameLocalPackets(result.beforeResponse)
			arm := false
			for _, frame := range frames {
				v, e := game.InspectLocalPacket(frame)
				if e != nil {
					t.Fatal(e)
				}
				arm = arm || bytes.Contains(v.Payload, []byte("QQT_TEAM_STEPS|ARM|"))
			}
			if arm != ready {
				t.Fatalf("arm=%v ready=%v", arm, ready)
			}
			if v, e := game.InspectLocalPacket(result.followUp); e != nil || v.Command != game.GameBeginNotifyCommand {
				t.Fatal("GAME_BEGIN corrupted", e)
			}
		})
	}
}
func TestTeamStepBossClassificationAndDisabledRollback(t *testing.T) {
	rule := mapdata.AdventureStageRule{NPCDropGroups: []mapdata.AdventureNPCDropGroup{
		{BossID: 30104, CombatProfiles: []mapdata.AdventureNPCCombatProfile{{AdventureNPCCombat: mapdata.AdventureNPCCombat{IsBoss: true}}}},
		{BossID: 30105, CombatProfiles: []mapdata.AdventureNPCCombatProfile{{AdventureNPCCombat: mapdata.AdventureNPCCombat{IsBoss: true}}, {}}},
		{BossID: 30106},
	}}
	ids := teamStepBossTypes(rule)
	if len(ids) != 1 || ids[0] != 30104 {
		t.Fatal("unknown/mixed NPC classified as boss", ids)
	}
	server, owner, _, _ := teamStepParty(t)
	server.config.EnableTeamStepBossRule = false
	if server.prepareTeamStepStage(owner, game.GameBeginData{GameID: 78, MapID: 1601, Players: []game.PlayerGameInfo{{PlayerID: 1}}}, ids) != nil || server.prepareTeamStepBossDeath(owner, game.PlayerDeathEvent{PlayerID: 30104}) != nil {
		t.Fatal("disabled policy active")
	}
}

func TestTeamStepArmActualOrderedTCPDelivery(t *testing.T) {
	for _, ready := range []bool{true, false} {
		t.Run(fmt.Sprint(ready), func(t *testing.T) {
			server, owner, request, client := contestDamageEntryFixture(t)
			server.config.EnableTeamStepBossRule = true
			owner.teamStepsReady.Store(ready)
			config := ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}
			result := server.handleMatchStartMessage(config, owner, "step-wire", "local", "remote", request)
			run := server.contest(owner.CurrentGameID)
			if !result.handled || run == nil || len(result.followUp) == 0 || len(result.startFollowUp) == 0 {
				t.Fatal("actual start/run/NPC sequence missing", result.result)
			}
			defer run.archive.Close(0)
			var expected [][]byte
			for _, part := range [][]byte{result.beforeResponse, result.response, result.followUp, result.startFollowUp} {
				frames := frameLocalPackets(part)
				framedBytes := 0
				for _, frame := range frames {
					framedBytes += len(frame)
				}
				if len(part) != framedBytes {
					t.Fatal("start sequence has malformed or unframed bytes")
				}
				expected = append(expected, frames...)
			}
			if len(expected) < 3 || len(expected) > 16 {
				t.Fatal("unbounded or incomplete fixture sequence", len(expected))
			}
			// Read the entire bounded dispatch, including pet prefixes and the NPC tail.
			// Stopping at five frames leaves the sixth net.Pipe write unread.
			packets := readChatPackets(client, len(expected))
			if !server.deliverTCPSequence(tcpSequenceDelivery{connection: owner.connection, session: owner, config: config, connectionID: "step-wire", request: request,
				beforeResponse: result.beforeResponse, beforeResponseResult: result.beforeResponseResult, response: result.response, result: result.result,
				followUp: result.followUp, followUpResult: result.followUpResult, startFollowUp: result.startFollowUp, startFollowUpResult: result.startFollowUpResult}) {
				t.Fatal("ordered delivery failed")
			}
			var received [][]byte
			for index, want := range expected {
				select {
				case packet := <-packets:
					if packet.err != nil {
						t.Fatal(packet.err)
					}
					if !bytes.Equal(packet.packet, want) {
						t.Fatalf("actual frame %d differs from its ordered dispatch", index)
					}
					received = append(received, packet.packet)
				case <-time.After(2 * time.Second):
					t.Fatalf("missing frame %d", index)
				}
			}
			prefixCount := len(frameLocalPackets(result.beforeResponse))
			for offset, command := range []uint16{game.StartGameResponseCommand, game.GameBeginNotifyCommand, game.GameEventNotifyCommand} {
				if prefixCount+offset >= len(received) {
					t.Fatal("ACK/GAME_BEGIN/NPC tail missing")
				}
				view, err := game.InspectLocalPacket(received[prefixCount+offset])
				if err != nil || view.Command != command {
					t.Fatalf("ACK/GAME_BEGIN/NPC command order changed at %d: %+v %v", offset, view, err)
				}
			}
			if len(received) != prefixCount+3 {
				t.Fatal("unexpected trailing frame")
			}
			begin, err := game.InspectLocalPacket(received[prefixCount+1])
			if err != nil {
				t.Fatal(err)
			}
			data, err := game.ParseLengthPrefixedGameBeginDataNetwork(begin.Payload)
			if err != nil || data.ArbitratorPlayerID != owner.Profile.PlayerID {
				t.Fatal("GAME_BEGIN identity changed", err)
			}
			armCount, eventCount, petCount := 0, 0, 0
			for index, packet := range received[:prefixCount] {
				view, err := game.InspectLocalPacket(packet)
				if err != nil || view.Command != game.SectionChatNotifyCommand {
					t.Fatal("invalid control prefix", err)
				}
				switch {
				case bytes.Contains(view.Payload, []byte("QQT_TEAM_STEPS|ARM|")):
					armCount++
					if !ready || index != 0 {
						t.Fatal("native counter did not arm first or ignored capability")
					}
				case bytes.Contains(view.Payload, []byte(eventRecord(owner.UIN, "BEGIN", run.id, run.kind, run.mapID))):
					eventCount++
					if petCount != 0 {
						t.Fatal("contest begin followed pet state")
					}
				case bytes.Contains(view.Payload, []byte(fmt.Sprintf("QQT_MATCH_PET|1|%d|%d|%d|", data.GameID, owner.UIN, owner.Profile.PlayerID))):
					petCount++
					if eventCount != 1 {
						t.Fatal("pet prefix preceded contest begin")
					}
				default:
					t.Fatalf("unrecognized prefix in fixed fixture at %d", index)
				}
			}
			wantArm := 0
			if ready {
				wantArm = 1
			}
			if armCount != wantArm || eventCount != 1 || petCount != 1 {
				t.Fatalf("control prefixes arm/event/pet=%d/%d/%d", armCount, eventCount, petCount)
			}
		})
	}
}

func TestTeamStepCommitFailureDoesNotDisconnectOrPartiallyBan(t *testing.T) {
	server, owner, peer, stage := teamStepParty(t)
	server.prepareTeamStepBossDeath(owner, game.PlayerDeathEvent{PlayerID: 30104, ClientTime: 200})
	for _, session := range []*connectionSession{owner, peer} {
		server.handleTeamStepCommand(session, nil, stepReportCommand(stage, session, 0, true))
	}
	if err := server.playerStore.Close(); err != nil {
		t.Fatal(err)
	}
	server.decideTeamStepStage(stage, false)
	if owner.moderationKicked.Load() || peer.moderationKicked.Load() {
		t.Fatal("disconnect without durable commit")
	}
}

func TestTeamStepCapabilityUsesPrivateReservedFeatureRoute(t *testing.T) {
	server, owner, _, stage := teamStepParty(t)
	owner.teamStepsReady.Store(false)
	packet := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, owner.UIN, nil)
	result, handled := server.handlePlayerFeatureCommand(owner, packet, "/qqt team-steps ready", false)
	if !handled || result.result != "qqt_team_steps_ready" || len(result.response) == 0 || result.postResponse == nil || !owner.teamStepsReady.Load() {
		t.Fatal("private capability route missing")
	}
	owner.auxiliary = true
	defer func() { owner.auxiliary = false }()
	if result, _ = server.handlePlayerFeatureCommand(owner, packet, "/qqt team-steps ready", false); result.result != "qqt_team_steps_rejected" {
		t.Fatal("non-owning source accepted")
	}
	if len(stage.Reports) != 0 {
		t.Fatal("capability changed movement facts")
	}
}
