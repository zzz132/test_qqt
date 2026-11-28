package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestQQT4SecurityNextMapRejectsRetiredConnections(t *testing.T) {
	for _, kind := range []string{"closed", "unregistered", "auxiliary", "continuation"} {
		t.Run(kind, func(t *testing.T) {
			server := adventureSecurityTestServer(t) // New synthetic t.TempDir DB only.
			key := bytes.Repeat([]byte{0x71}, 32)
			const uin uint32 = 1_000_001
			if err := server.grantSecureAccountAuth(&connectionSession{}, "127.0.0.1:42001", uin, key); err != nil {
				t.Fatal(err)
			}
			owner, _ := secureTestSocket(t, server, "127.0.0.1:42002")
			owner.setUIN(uin)
			owner.Profile.PlayerID = 1
			owner.RoomID, owner.CurrentGameID, owner.CurrentStageGameID, owner.CurrentMapID = 7, 10, 11, 1601
			if !server.bindAdventureSecurity(owner, owner.remoteAddress, uin, nil) {
				t.Fatal("synthetic verified login was not bound")
			}
			event := secureTestEvent(t, owner, key, 1)
			switch kind {
			case "closed":
				owner.transportClosed.Store(true)
			case "unregistered":
				delete(server.liveSessions, owner.connection)
			case "auxiliary":
				owner.auxiliary = true
			case "continuation":
				owner.continuation = true
			}
			if _, err := server.openAuthenticatedNextMap(owner, secureTestInspection(owner), event); err == nil {
				t.Errorf("%s connection consumed an authenticated next-map request", kind)
			}
			owner.transportClosed.Store(false)
			owner.auxiliary, owner.continuation = false, false
			server.liveSessions[owner.connection] = owner
			if _, err := server.openAuthenticatedNextMap(owner, secureTestInspection(owner), event); err != nil {
				t.Errorf("invalid ownership consumed the legitimate counter: %v", err)
			}
		})
	}
}

func TestQQT4SecurityRejectionDiagnosticsBounded(t *testing.T) {
	var diagnostics qqt4MatchInputRejectionDiagnostics
	now := time.Now()
	for _, kind := range []qqt4MatchInputKind{qqt4NextMapInput, qqt4GameOverInput} {
		count, emit := diagnostics.take(kind, now)
		if !emit || count != 1 {
			t.Fatal("first rejection sample was lost")
		}
		var workers sync.WaitGroup
		for range 8 {
			workers.Go(func() {
				for range 1000 {
					if _, emit := diagnostics.take(kind, now.Add(time.Second)); emit {
						t.Error("per-packet sample escaped the fixed log window")
					}
				}
			})
		}
		workers.Wait()
		count, emit = diagnostics.take(kind, now.Add(qqt4MatchInputLogWindow))
		if !emit || count != 8001 {
			t.Fatalf("bounded counter lost rejection totals: count=%d emit=%t", count, emit)
		}
	}
	var log bytes.Buffer
	server := &Server{logWriter: &log}
	var gate qqt4MatchInputRejectionDiagnostics
	for range 1000 {
		rejection := &qqt4MatchInputRejection{kind: qqt4GameOverInput, cause: io.ErrClosedPipe}
		if !server.logQQT4MatchInputRejection(&gate, rejection, logEvent{Level: "warn", ErrorContext: rejection.Error()}) {
			t.Fatal("owned rejection fell back to the generic packet logger")
		}
	}
	if got := bytes.Count(log.Bytes(), []byte("\n")); got != 1 {
		t.Fatalf("1000 rejects caused %d disk-log records, want 1", got)
	}
	if server.logQQT4MatchInputRejection(&gate, io.EOF, logEvent{}) {
		t.Fatal("the owned budget swallowed another dispatcher's error")
	}
}

func TestQQT4SecurityProductionRequiresRegisteredTransport(t *testing.T) {
	server, err := New(Config{CaptureRoot: t.TempDir(), MaxPacketSize: 64, IdleTimeoutMS: 2000,
		Listeners: []ListenerConfig{{Name: "qqt4-transport-contract", Network: "tcp", Address: "127.0.0.1:0"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if server.adventureSecurity == nil || server.liveSessions == nil {
		t.Fatal("production constructor enabled a domain-fixture fallback")
	}
	session := &connectionSession{Profile: game.DefaultPlayerProfile()}
	session.setUIN(1_000_001)
	if err := server.validateMatchInputConnection(session); err == nil {
		t.Fatal("production accepted an owner without a registered transport")
	}
}

func qqt4SecurityGameOverPacket(t *testing.T, owner *connectionSession, battle *match.CompetitiveBattle) []byte {
	t.Helper()
	over := game.GameOverData{Time: ^uint32(0), GameMode: game.SettlementGameModeCompetitive}
	for _, participant := range battle.Participants() {
		outcome := game.GameResultLoss
		if participant.PlayerID == owner.Profile.PlayerID {
			outcome = game.GameResultWin
		}
		over.Results = append(over.Results, game.GameResultData{
			PlayerID: participant.PlayerID, Result: outcome, Point: 999_999,
			Fields: []game.GameResultField{{Count: 999, Score: 999_999}, {Count: 999, Score: 999_999}},
		})
	}
	body, err := over.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := game.MarshalGameEventPayload(owner.UIN, 1, game.NotifyGameOverEvent, body)
	if err != nil {
		t.Fatal(err)
	}
	return testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.Profile.PlayerID, owner.UIN, payload)
}

func qqt4SecurityGameOverUpload(t *testing.T, server *Server, owner *connectionSession, battle *match.CompetitiveBattle) gameEventMessageResult {
	t.Helper()
	packet := qqt4SecurityGameOverPacket(t, owner, battle)
	return server.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, owner, "qqt4-input-settlement", "local", "remote", packet)
}

func TestQQT4SecurityGameOverUsesConcludedClientRuleFacts(t *testing.T) {
	server, owner, _, battle := qqt4HeroServer(t) // Current real Go start and frozen XP/UIN policy.
	resolution, err := battle.ConcludeTimeout()
	if err != nil || !resolution.NewlyConcluded || resolution.WinnerTeamID != 0 {
		t.Fatalf("server did not lock a draw: %+v err=%v", resolution, err)
	}
	result := qqt4SecurityGameOverUpload(t, server, owner, battle)
	if result.competitiveRoomSettlement == nil || !result.completeCompetitiveAfterSend {
		t.Fatalf("known terminal result was not preserved: %+v", result)
	}
	over := result.competitiveRoomSettlement.GameOver
	if over.Time == ^uint32(0) {
		t.Error("client replaced the server's concluded clock")
	}
	for _, row := range over.Results {
		if row.Result != game.GameResultDraw || row.Point != 30 || row.TotalFieldScore() != 30 {
			t.Errorf("client replaced server terminal facts: %+v", row)
		}
	}
}

func TestQQT4SecurityGameOverAccountAndRoomIdentity(t *testing.T) {
	for _, kind := range []string{"payload-account", "envelope-account", "participant-account", "nonparticipant", "stale-room-game"} {
		t.Run(kind, func(t *testing.T) {
			server, owner, peer, battle := qqt4HeroServer(t)
			if _, err := battle.ConcludeTimeout(); err != nil {
				t.Fatal(err)
			}
			packet := qqt4SecurityGameOverPacket(t, owner, battle)
			inspection, err := game.InspectLocalPacket(packet)
			if err != nil {
				t.Fatal(err)
			}
			event, err := game.ParseGameEventPayload(inspection.Payload)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "payload-account", "envelope-account":
				bodyAccount, envelopeAccount := owner.UIN, owner.UIN
				if kind == "payload-account" {
					bodyAccount = peer.UIN
				} else {
					envelopeAccount = peer.UIN
				}
				payload, err := game.MarshalGameEventPayload(bodyAccount, event.ClientTag, event.Schema, event.Body)
				if err != nil {
					t.Fatal(err)
				}
				packet = testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.Profile.PlayerID, envelopeAccount, payload)
				event.UIN = bodyAccount
			case "participant-account":
				owner.setUIN(peer.UIN) // Even a self-consistent session cannot replace the frozen actor account.
				packet = qqt4SecurityGameOverPacket(t, owner, battle)
				event.UIN = owner.UIN
			case "nonparticipant":
				owner.Profile.PlayerID = 42
			case "stale-room-game":
				owner.CurrentGameID++
			}
			result, err := server.handleMatchGameOver(owner, packet, event)
			if err == nil || result.competitiveRoomSettlement != nil || result.completeCompetitiveAfterSend || len(result.response) != 0 || len(result.followUp) != 0 {
				t.Fatalf("invalid %s produced a settlement/delivery plan: %+v err=%v", kind, result, err)
			}
		})
	}
}

func TestQQT4SecurityGameOverRetransmissionAndIdenticalPeerBodies(t *testing.T) {
	server, owner, peer, battle := qqt4SecurityStartedServer(t, false)
	if _, err := battle.RecordDeath(peer.Profile.PlayerID); err != nil {
		t.Fatal(err)
	}
	first := ordinaryGameOverAuthorityUpload(t, server, owner, owner.Profile.PlayerID)
	repeated := ordinaryGameOverAuthorityUpload(t, server, owner, owner.Profile.PlayerID)
	other := ordinaryGameOverAuthorityUpload(t, server, peer, owner.Profile.PlayerID)
	for _, result := range []gameEventMessageResult{first, repeated, other} {
		if result.competitiveRoomSettlement == nil || !result.completeCompetitiveAfterSend {
			t.Fatal("legal retransmission or another participant's identical result was rejected")
		}
		if !reflect.DeepEqual(first.competitiveRoomSettlement.GameOver, result.competitiveRoomSettlement.GameOver) {
			t.Fatal("retransmission changed terminal facts or added base points again")
		}
		// The reliable TCP dispatch boundary captures the original room before
		// releasing its actor lock. Retained completion plans use that room.
		result.competitiveRoomSettlement.RoomID = owner.RoomID
	}
	if err := server.completeCompetitiveRoomMatch(owner, "qqt4-security-first", *first.competitiveRoomSettlement); err != nil {
		t.Fatal(err)
	}
	beforeOwner, beforePeer := clonePlayerProfile(owner.Profile), clonePlayerProfile(peer.Profile)
	for _, commit := range []*competitiveRoomSettlementCommit{repeated.competitiveRoomSettlement, other.competitiveRoomSettlement} {
		if err := server.completeCompetitiveRoomMatch(owner, "qqt4-security-replay", *commit); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(beforeOwner, owner.Profile) || !reflect.DeepEqual(beforePeer, peer.Profile) {
		t.Fatal("late identical result paid twice")
	}
}

func TestQQT4SecurityGameOverArbitratorDeparture(t *testing.T) {
	server, owner, peer, battle := qqt4SecurityStartedServer(t, true)
	qqt4HeroLeave(t, server, owner)
	if battle.ArbitratorPlayerID() != peer.Profile.PlayerID {
		t.Fatalf("departure did not transfer the native arbiter: %d", battle.ArbitratorPlayerID())
	}
	former := qqt4SecurityGameOverUpload(t, server, owner, battle)
	if former.competitiveRoomSettlement != nil || former.completeCompetitiveAfterSend || len(former.followUp) != 0 {
		t.Fatal("former room owner obtained a settlement plan")
	}
	current := qqt4SecurityGameOverUpload(t, server, peer, battle)
	if current.competitiveRoomSettlement == nil || !current.completeCompetitiveAfterSend {
		t.Fatalf("current arbiter's legal terminal report was rejected: %s", current.result)
	}
	for _, row := range current.competitiveRoomSettlement.GameOver.Results {
		if row.PlayerID == owner.Profile.PlayerID && row.Result != game.GameResultLoss {
			t.Fatal("client changed the departed player's server loss")
		}
	}
}

// Exercise the production start, including actor-account binding and frozen
// XP, for an ordinary round or a four-player native Hero round. Four Hero
// players leave two opposed teams after the host departs; a two-player exit
// would conclude the battle immediately and have no arbiter to transfer.
func qqt4SecurityStartedServer(t *testing.T, fourPlayerHero bool) (*Server, *connectionSession, *connectionSession, *match.CompetitiveBattle) {
	t.Helper()
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("explicit QQT_TEST_CLIENT_ROOT is required; no resource skip")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	server.mapCatalog = catalog
	players := []*connectionSession{owner, peer}
	var selected mapdata.CompetitiveMap
	if fourPlayerHero {
		var ok bool
		selected, ok = catalog.CompetitiveMap(1210)
		if !ok {
			t.Fatal("original Hero map is unavailable")
		}
		for _, id := range []uint16{3, 4} {
			member, remote := secureTestSocket(t, server, "127.0.0.1:43000")
			go io.Copy(io.Discard, remote)
			member.Profile.PlayerID = id
			member.Profile.GameInfo.RoleID = 7
			member.setUIN(1_000_000 + uint32(id))
			if err := server.worldState().EnterLobby(member.UIN, member.Profile); err != nil {
				t.Fatal(err)
			}
			if _, err := server.worldState().JoinRoom(member.UIN, member.Profile, owner.RoomID, 7, byte(1+(id+1)%2)); err != nil {
				t.Fatal(err)
			}
			member.setRoomID(owner.RoomID)
			member.worldUIN = member.UIN
			players = append(players, member)
		}
	} else {
		for _, id := range catalog.CompetitiveIDs() {
			entry, ok := catalog.CompetitiveMap(id)
			if ok && entry.NativeRule == 1 && entry.RequiredItemField == 0 && entry.RequiredPoints == 0 && entry.PlayerLimit >= 2 {
				selected = entry
				break
			}
		}
		if selected.ID == 0 {
			t.Fatal("ordinary map for a two-player no-item round is unavailable")
		}
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	settings := state.Snapshot().Settings
	settings.Map, settings.CompetitiveMode = roomstate.FixedMapSelection(selected.ID), byte(selected.NativeRule)
	if _, err := state.UpdateMatchSettings(owner.Profile.PlayerID, settings); err != nil {
		t.Fatal(err)
	}
	for _, player := range players[1:] {
		if _, err := server.worldState().SetReady(player.UIN, true); err != nil {
			t.Fatal(err)
		}
	}
	payload := binary.BigEndian.AppendUint32(nil, owner.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 1)
	packet := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.Profile.PlayerID, owner.UIN, payload)
	started := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, owner, "qqt4-security-real-start", "local", "remote", packet)
	if !started.handled || len(started.response) == 0 || len(started.followUp) == 0 || started.result != "qqt_start_game_success" {
		t.Fatalf("production round did not start: %+v", started)
	}
	inspection, err := game.InspectLocalPacket(started.followUp)
	if err != nil {
		t.Fatal(err)
	}
	begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(inspection.Payload)
	if err != nil || begin.MapID != selected.ID || len(begin.Players) != len(players) {
		t.Fatalf("unexpected actual GAME_BEGIN: %+v err=%v", begin, err)
	}
	for _, player := range players {
		player.CurrentGameID, player.CurrentStageGameID, player.CurrentMapID = begin.GameID, begin.GameID, begin.MapID
	}
	battle, err := server.competitiveBattle(begin.GameID)
	if err != nil {
		t.Fatal(err)
	}
	if _, frozen := battle.ExperiencePolicy(); !frozen {
		t.Fatal("real start did not freeze experience policy")
	}
	return server, owner, peer, battle
}

func TestQQT4SecurityGameOverRejectsRetiredConnections(t *testing.T) {
	for _, kind := range []string{"closed", "unregistered", "auxiliary", "continuation", "retired-uin"} {
		t.Run(kind, func(t *testing.T) {
			server, owner, _, battle := qqt4HeroServer(t)
			if _, err := battle.ConcludeTimeout(); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "closed":
				owner.transportClosed.Store(true)
			case "unregistered":
				delete(server.liveSessions, owner.connection)
			case "auxiliary":
				owner.auxiliary = true
			case "continuation":
				owner.continuation = true
			case "retired-uin":
				owner.liveUIN.Store(0)
			}
			before := owner.Profile.GameInfo
			result := qqt4SecurityGameOverUpload(t, server, owner, battle)
			if result.completeCompetitiveAfterSend || result.competitiveRoomSettlement != nil || len(result.response) != 0 || len(result.followUp) != 0 {
				t.Errorf("%s connection obtained a settlement/delivery plan: %s", kind, result.result)
			}
			if owner.Profile.GameInfo != before {
				t.Error("rejected input changed profile")
			}
		})
	}
}

func TestQQT4SecurityDoorwayDoesNotExposeRejectedSuccess(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("explicit QQT_TEST_CLIENT_ROOT is required; no resource skip")
	}
	catalog, err := mapdata.LoadCatalog(filepath.Clean(root))
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{mapCatalog: catalog, logWriter: io.Discard}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 1
	owner := &connectionSession{UIN: 1_000_001, Profile: profile, RoomID: 1, CurrentGameID: 7, CurrentStageGameID: 7, CurrentMapID: 1646}
	battle, err := match.NewAdventureBattleWithStage(7, 1646, 1, 8, 1, []match.AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	server.battles = map[uint32]*match.AdventureBattle{7: battle}
	body := binary.BigEndian.AppendUint16(nil, owner.Profile.PlayerID)
	body = binary.BigEndian.AppendUint32(body, 12000)
	body = binary.BigEndian.AppendUint32(body, game.NoRemoteContinueFileIDWire)
	body = binary.BigEndian.AppendUint32(body, 1647)
	payload, err := game.MarshalGameEventPayload(owner.UIN, 1, game.RequestGameNextMap, body)
	if err != nil {
		t.Fatal(err)
	}
	packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, owner.UIN, payload)
	result, err := server.handleAdventureNextMap(owner, packet)
	if err == nil {
		t.Fatal("uncleared known stage was accepted")
	}
	if len(result.response) != 0 || len(result.followUp) != 0 || len(result.startFollowUp) != 0 || result.completeAfterSend || owner.CurrentMapID != 1646 {
		t.Errorf("failed next-map exposed success or changed stage: response=%d map=%d", len(result.response), owner.CurrentMapID)
	}
	for range 8 {
		if _, err := battle.RecordNPCDeath(10); err != nil {
			t.Fatal(err)
		}
	}
	cleared, err := server.handleAdventureNextMap(owner, packet)
	if err != nil || len(cleared.response) == 0 || len(cleared.followUp) == 0 || cleared.followUpResult != "qqt_adventure_next_map_1648" {
		t.Fatalf("legitimate cleared doorway lost the native catalog-gap placeholder: %+v err=%v", cleared, err)
	}
}

func TestQQT4SecurityNextMapRequiresWorldMembership(t *testing.T) {
	for _, kind := range []string{"room-membership", "actor-membership", "active-game", "wire-stage", "current-wire-stage"} {
		t.Run(kind, func(t *testing.T) {
			root := os.Getenv("QQT_TEST_CLIENT_ROOT")
			if root == "" {
				t.Fatal("explicit QQT_TEST_CLIENT_ROOT is required; no resource skip")
			}
			catalog, err := mapdata.LoadCatalog(root)
			if err != nil {
				t.Fatal(err)
			}
			server, owner, peer := newRoomPeerUDPTestServer(t)
			server.mapCatalog = catalog
			server.authenticationState = newAuthenticationState()
			server.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
			t.Cleanup(server.closeAdventureSecurity)
			if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
				t.Fatal(err)
			}
			stableGameID := server.worldState().AllocateGameID()
			if _, err := server.worldState().StartMatchWithID(owner.UIN, stableGameID); err != nil {
				t.Fatal(err)
			}
			owner.CurrentGameID, owner.CurrentStageGameID, owner.CurrentMapID = stableGameID, server.worldState().AllocateGameID(), 1646
			key := bytes.Repeat([]byte{0x73}, 32)
			if err := server.grantSecureAccountAuth(&connectionSession{}, owner.remoteAddress, owner.UIN, key); err != nil {
				t.Fatal(err)
			}
			if !server.bindAdventureSecurity(owner, owner.remoteAddress, owner.UIN, nil) {
				t.Fatal("synthetic proof key was not bound")
			}
			switch kind {
			case "room-membership":
				owner.RoomID = 8
			case "actor-membership":
				owner.Profile.PlayerID = peer.Profile.PlayerID
			case "active-game":
				owner.CurrentGameID = 12
			}
			battle, err := match.NewAdventureBattleWithStage(owner.CurrentGameID, 1646, 1, 0, owner.Profile.PlayerID,
				[]match.AdventureParticipant{{PlayerID: owner.Profile.PlayerID, RoleID: 1, TeamID: 1}})
			if err != nil {
				t.Fatal(err)
			}
			server.battles = map[uint32]*match.AdventureBattle{owner.CurrentGameID: battle}
			if kind == "wire-stage" && !battle.PublishWireStage(owner.CurrentGameID, 12) {
				t.Fatal("server wire-stage fact was not published")
			}
			if kind == "current-wire-stage" {
				if !battle.PublishWireStage(owner.CurrentGameID, owner.CurrentStageGameID) {
					t.Fatal("legitimate stage identity was not allocated and published")
				}
			}
			event, err := game.SealSecureNextMap(secureTestContext(owner), 1,
				game.GameNextMapRequest{PlayerID: owner.Profile.PlayerID, ClientTime: 12000, ContinueID: game.NoRemoteContinueFileIDWire, NextMapID: 1647}, key)
			if err != nil {
				t.Fatal(err)
			}
			payload, err := game.MarshalGameEventPayload(event.UIN, event.ClientTag, event.Schema, event.Body)
			if err != nil {
				t.Fatal(err)
			}
			packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload)
			stage, _ := battle.StageClock()
			inputStageGameID := owner.CurrentStageGameID
			result, err := server.handleAdventureNextMap(owner, packet)
			currentStage, _ := battle.StageClock()
			if kind == "current-wire-stage" {
				if err != nil || len(result.response) == 0 || result.followUpResult != "qqt_adventure_next_map_1648" || currentStage == stage || owner.CurrentGameID != stableGameID || owner.CurrentStageGameID == inputStageGameID {
					t.Fatalf("legal stable battle / new wire stage transition was rejected: %+v err=%v", result, err)
				}
				return
			}
			if err == nil || len(result.response) != 0 || len(result.followUp) != 0 || currentStage != stage {
				t.Fatalf("cached %s overrode authoritative world membership: %+v err=%v", kind, result, err)
			}
			if _, err := server.openAuthenticatedNextMap(owner, secureTestInspection(owner), event); err != nil {
				t.Fatalf("world rejection consumed the valid login counter: %v", err)
			}
		})
	}
}
