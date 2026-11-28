package probe

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// These fixtures exercise ordinary room dispatch using synthetic sessions and
// net.Pipe. An explicitly selected resource root must validate, never skip.
// No game client, public socket, production service or player database is used.
func qqt4HeroServer(t *testing.T) (*Server, *connectionSession, *connectionSession, *match.CompetitiveBattle) {
	t.Helper()
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "client", "original")
		if _, err := os.Stat(filepath.Join(root, "map", "mapDesc.py")); os.IsNotExist(err) {
			t.Skip("set QQT_TEST_CLIENT_ROOT to validate original Hero10 resources")
		}
	}
	asset, err := os.ReadFile(filepath.Join(root, "map", "sculpture10_8.map"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(asset)); got != "065d5301ce68e4b4ae8b69d9be023f36c86eb5c259b9476471c19e3734d292c6" {
		t.Fatalf("Hero10 resource SHA256 differs: %s", got)
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	server.mapCatalog = catalog
	return server, owner, peer, qqt4StartHeroRound(t, server, owner, peer)
}

func qqt4StartHeroRound(t *testing.T, server *Server, owner, peer *connectionSession) *match.CompetitiveBattle {
	t.Helper()
	selected, ok := server.mapCatalog.CompetitiveMap(1210)
	if !ok || selected.NativeRule != 6 || len(selected.ObjectiveCells) != 2 {
		t.Fatal("original Hero10 rule/base mapping differs")
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	settings := state.Snapshot().Settings
	settings.Map, settings.CompetitiveMode = roomstate.FixedMapSelection(1210), 6
	if _, err = state.UpdateMatchSettings(owner.Profile.PlayerID, settings); err != nil {
		t.Fatal(err)
	}
	if _, err = state.SetReady(peer.Profile.PlayerID, true); err != nil {
		t.Fatal(err)
	}
	// Use the real start path, including the start-frozen experience policy.
	// A hand-built battle can no longer stand in for a started main round.
	payload := binary.BigEndian.AppendUint32(nil, owner.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 1)
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, owner.UIN, payload)
	started := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{
		QQTStartGameSuccess: true, QQTGameBegin: true,
	}}, owner, "qqt4-hero-start", "local", "remote", request)
	if !started.handled || len(started.response) == 0 || len(started.followUp) == 0 || started.result != "qqt_start_game_success" {
		t.Fatalf("Hero start path failed: %+v", started)
	}
	packet, err := game.InspectLocalPacket(started.followUp)
	if err != nil {
		t.Fatal(err)
	}
	begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
	if err != nil || begin.MapID != 1210 || len(begin.Players) != 2 {
		t.Fatalf("Hero GAME_BEGIN differs: %+v err=%v", begin, err)
	}
	// The fixture does not send GAME_BEGIN to a real client or arm a timer.
	peer.CurrentGameID, peer.CurrentStageGameID, peer.CurrentMapID = begin.GameID, begin.GameID, begin.MapID
	battle, err := server.competitiveBattle(begin.GameID)
	if err != nil || !battle.UsesSculptureObjective() {
		t.Fatalf("Hero production rule selection failed: %v", err)
	}
	return battle
}

func qqt4HeroAction(playerID uint16, piece int, pickup bool) game.BunActionEvent {
	col := uint16(2)
	if playerID == 2 {
		col = 12
	}
	action := game.BunActionEvent{PlayerID: playerID, ClientTime: uint32(100 + int(playerID)*20 + piece*2),
		PosX: col * 40, PosY: 6 * 40, BunID: 2, BunTeamID: byte(12 + piece)}
	if !pickup {
		action.BunID = 0
		action.ClientTime++
	}
	return action
}

func qqt4HeroPackage(t *testing.T, producer uint16, gameID uint32, sequence uint32, action game.BunActionEvent, pickup bool) game.GameplayDataPackage {
	t.Helper()
	schema := uint32(game.NotifyPlayerPutBun)
	if pickup {
		schema = game.NotifyPlayerGetBun
	}
	body, err := action.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return game.GameplayDataPackage{PlayerID: producer, GameID: gameID, Time: action.ClientTime,
		MessageIndexes: []uint32{sequence}, Messages: []game.BattleMessageData{{Time: action.ClientTime, DataID: schema, Sequence: sequence, Data: body}}}
}

func qqt4HeroFast(t *testing.T, server *Server, owner, peer *connectionSession, gameID uint32, sequence uint32, action game.BunActionEvent, pickup bool) {
	t.Helper()
	packet := encodeAdventurePickupFastTest(t, owner.UIN, peer.Profile.PlayerID,
		qqt4HeroPackage(t, owner.Profile.PlayerID, gameID, sequence, action, pickup))
	if !server.handleRoomFastPacket(owner, "qqt4-hero-fast", packet) {
		t.Fatal("Hero fast dispatch unexpectedly closed the synthetic session")
	}
}

func qqt4AssertHeroPreparing(t *testing.T, server *Server, owner, peer *connectionSession) {
	t.Helper()
	state, err := server.sessionRoom(owner)
	if err != nil || owner.CurrentGameID != 0 || peer.CurrentGameID != 0 || state.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatalf("Hero settlement did not return the room to preparing: games=%d/%d err=%v", owner.CurrentGameID, peer.CurrentGameID, err)
	}
}

func qqt4AssertFreshHeroUnaffected(t *testing.T, server *Server, owner, peer *connectionSession, fresh *match.CompetitiveBattle, beforeOwner, beforePeer game.PlayerProfile) {
	t.Helper()
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	if owner.CurrentGameID != fresh.GameID() || peer.CurrentGameID != fresh.GameID() || state.Snapshot().Phase != roomstate.PhaseInMatch || state.Snapshot().ActiveGameID != fresh.GameID() {
		t.Fatalf("late old Hero settlement consumed a newer round: want game=%d, actor=%d, peer=%d, room=%+v", fresh.GameID(), owner.CurrentGameID, peer.CurrentGameID, state.Snapshot())
	}
	if got, err := server.competitiveBattle(fresh.GameID()); err != nil || got != fresh {
		t.Fatalf("late old Hero settlement removed the new battle: %v", err)
	}
	if !reflect.DeepEqual(beforeOwner, owner.Profile) || !reflect.DeepEqual(beforePeer, peer.Profile) {
		t.Fatal("late old Hero settlement awarded a newer round")
	}
}

func qqt4ConcludedHeroCommit(t *testing.T, battle *match.CompetitiveBattle) competitiveRoomSettlementCommit {
	t.Helper()
	var commit *competitiveRoomSettlementCommit
	for piece := 0; piece < 4; piece++ {
		action := qqt4HeroAction(1, piece, false)
		_, current, err := normalizeCompetitiveObjectiveFastPackages([]game.GameplayDataPackage{qqt4HeroPackage(t, 1, battle.GameID(), uint32(piece+1), action, false)}, battle)
		if err != nil {
			t.Fatal(err)
		}
		if piece < 3 && current != nil {
			t.Fatal("Hero settled before the fourth deposit")
		}
		if current != nil {
			commit = current
		}
	}
	if commit == nil {
		t.Fatal("fourth Hero deposit did not create a settlement")
	}
	return *commit
}

func TestQQT4HeroFastFourthDepositCompletesRoomOnce(t *testing.T) {
	for _, playerID := range []uint16{1, 2} {
		t.Run(fmt.Sprintf("team_%d", playerID), func(t *testing.T) {
			server, owner, peer, battle := qqt4HeroServer(t)
			sequence := uint32(0)
			for piece := 0; piece < 4; piece++ {
				for _, pickup := range []bool{true, false} {
					sequence++
					qqt4HeroFast(t, server, owner, peer, battle.GameID(), sequence, qqt4HeroAction(playerID, piece, pickup), pickup)
					if piece < 3 || pickup {
						if _, concluded := battle.ConcludedResolution(); concluded {
							t.Fatal("Hero fast request settled before the fourth deposit")
						}
					}
				}
			}
			resolution, concluded := battle.ConcludedResolution()
			if !concluded || resolution.WinnerTeamID != byte(playerID) {
				t.Fatalf("Hero fast fourth deposit outcome=%+v", resolution)
			}
			qqt4AssertHeroPreparing(t, server, owner, peer)
			beforeOwner, beforePeer := clonePlayerProfile(owner.Profile), clonePlayerProfile(peer.Profile)
			for retry := 0; retry < 3; retry++ {
				qqt4HeroFast(t, server, owner, peer, battle.GameID(), uint32(20+retry), qqt4HeroAction(playerID, 3, false), false)
				server.completeCompetitiveTimeoutOnRoomActor(competitiveTimeoutSchedule{RoomID: owner.RoomID, GameID: battle.GameID()})
			}
			if !reflect.DeepEqual(owner.Profile, beforeOwner) || !reflect.DeepEqual(peer.Profile, beforePeer) {
				t.Fatal("duplicate Hero fast result/timeout awarded twice")
			}
		})
	}
}

func TestQQT4HeroFastTimeoutNonzeroCounts(t *testing.T) {
	for _, counts := range [][2]int{{1, 1}, {2, 2}, {3, 3}, {3, 2}, {2, 3}} {
		t.Run(fmt.Sprintf("pots_%d_%d", counts[0], counts[1]), func(t *testing.T) {
			server, owner, peer, battle := qqt4HeroServer(t)
			sequence := uint32(0)
			for i, count := range counts {
				for piece := 0; piece < count; piece++ {
					for _, pickup := range []bool{true, false} {
						sequence++
						qqt4HeroFast(t, server, owner, peer, battle.GameID(), sequence, qqt4HeroAction(uint16(i+1), piece, pickup), pickup)
					}
				}
			}
			server.completeCompetitiveTimeoutOnRoomActor(competitiveTimeoutSchedule{RoomID: owner.RoomID, GameID: battle.GameID()})
			resolution, concluded := battle.ConcludedResolution()
			winner := byte(0)
			if counts[0] > counts[1] {
				winner = 1
			} else if counts[1] > counts[0] {
				winner = 2
			}
			if !concluded || resolution.WinnerTeamID != winner {
				t.Fatalf("Hero timeout outcome=%+v, expected winner=%d", resolution, winner)
			}
			wire := competitiveGameOverData(game.DefaultCompetitiveGameTimeMS, resolution)
			for _, result := range wire.Results {
				want := game.GameResultLoss
				if winner == 0 {
					want = game.GameResultDraw
				} else if result.PlayerID == uint16(winner) {
					want = game.GameResultWin
				}
				if result.Result != want {
					t.Fatalf("Hero timeout wire result=%+v, expected %d", result, want)
				}
			}
			qqt4AssertHeroPreparing(t, server, owner, peer)
		})
	}
}

func qqt4HeroLeave(t *testing.T, server *Server, session *connectionSession) {
	t.Helper()
	payload := binary.BigEndian.AppendUint32(nil, session.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 1)
	request := testLocalRoutedPacketWithPayload(t, game.LeaveRoomCommand, 3, 0xffff, session.RoomID, session.UIN, payload)
	result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, session, "qqt4-hero-leave", request)
	if !result.handled || len(result.response) == 0 || session.RoomID != 0 || session.CurrentGameID != 0 {
		t.Fatalf("Hero leave did not clear membership/game: handled=%t response=%d room=%d game=%d result=%s", result.handled, len(result.response), session.RoomID, session.CurrentGameID, result.result)
	}
	if result.postResponse != nil {
		result.postResponse()
	}
}

func qqt4HeroChangeRoom(t *testing.T, server *Server, owner, peer *connectionSession) {
	t.Helper()
	qqt4HeroLeave(t, server, owner)
	qqt4HeroLeave(t, server, peer)
	if err := server.createSessionRoom(owner, 8, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(peer.UIN, peer.Profile, 8, peer.Profile.GameInfo.RoleID, 2); err != nil {
		t.Fatal(err)
	}
	peer.setRoomID(8)
	peer.worldUIN = peer.UIN
}

func TestQQT4HeroCarryExitAndRoomChangeDiscardOldActions(t *testing.T) {
	server, owner, peer, old := qqt4HeroServer(t)
	qqt4HeroFast(t, server, owner, peer, old.GameID(), 1, qqt4HeroAction(1, 0, true), true)
	qqt4HeroChangeRoom(t, server, owner, peer)
	resolution, concluded := old.ConcludedResolution()
	if !concluded || resolution.WinnerTeamID != 2 || resolution.Results[0].ObjectiveCount != 0 {
		t.Fatalf("carrying departure did not conclude the old round with no deposit: %+v", resolution)
	}
	fresh := qqt4StartHeroRound(t, server, owner, peer)
	beforeOwner, beforePeer := clonePlayerProfile(owner.Profile), clonePlayerProfile(peer.Profile)
	qqt4HeroFast(t, server, owner, peer, old.GameID(), 2, qqt4HeroAction(1, 0, false), false)
	qqt4AssertFreshHeroUnaffected(t, server, owner, peer, fresh, beforeOwner, beforePeer)
	result, err := fresh.ConcludeTimeout()
	if err != nil || result.WinnerTeamID != 0 || result.Results[0].ObjectiveCount != 0 || result.Results[1].ObjectiveCount != 0 {
		t.Fatalf("old carried object crossed into the new round: %+v err=%v", result, err)
	}
}

func TestQQT4HeroLateDeliveredSettlementDoesNotConsumeNextRound(t *testing.T) {
	server, owner, peer, old := qqt4HeroServer(t)
	commit := qqt4ConcludedHeroCommit(t, old)
	if err := server.completeCompetitiveRoomMatch(owner, "qqt4-hero-first", commit); err != nil {
		t.Fatal(err)
	}
	fresh := qqt4StartHeroRound(t, server, owner, peer)
	beforeOwner, beforePeer := clonePlayerProfile(owner.Profile), clonePlayerProfile(peer.Profile)
	// Exercise the real TCP completion boundary using a retained old delivery,
	// rather than only feeding a duplicate packet to the earlier schema parser.
	server.completeDeliveredMatch(tcpSequenceDelivery{session: owner, connectionID: "qqt4-hero-late",
		completeCompetitive: true, competitiveRoomSettlement: &commit}, "qqt4-hero-late-delivery")
	qqt4AssertFreshHeroUnaffected(t, server, owner, peer, fresh, beforeOwner, beforePeer)
}

func TestQQT4HeroLateFastSettlementDoesNotConsumeChangedRoom(t *testing.T) {
	server, owner, peer, old := qqt4HeroServer(t)
	commit := qqt4ConcludedHeroCommit(t, old)
	afterUnlock := server.competitiveFastSettlementAfterUnlock(owner, "qqt4-hero-old-fast", owner.RoomID, &commit)
	if afterUnlock == nil {
		t.Fatal("concluded Hero result did not create a fast completion callback")
	}
	if err := server.completeCompetitiveRoomMatch(owner, "qqt4-hero-first", commit); err != nil {
		t.Fatal(err)
	}
	qqt4HeroChangeRoom(t, server, owner, peer)
	fresh := qqt4StartHeroRound(t, server, owner, peer)
	beforeOwner, beforePeer := clonePlayerProfile(owner.Profile), clonePlayerProfile(peer.Profile)
	afterUnlock()
	qqt4AssertFreshHeroUnaffected(t, server, owner, peer, fresh, beforeOwner, beforePeer)
}

func TestQQT4HeroPendingFastSettlementSurvivesCarrierExit(t *testing.T) {
	server, owner, peer, old := qqt4HeroServer(t)
	commit := qqt4ConcludedHeroCommit(t, old)
	roomID := owner.RoomID
	afterUnlock := server.competitiveFastSettlementAfterUnlock(owner, "qqt4-hero-exit-gap", roomID, &commit)
	if afterUnlock == nil {
		t.Fatal("concluded Hero result did not create a completion callback")
	}
	// Room departure can run after the original actor's mutex is released.
	// The departed carrier gets its own settled result; the old room's survivor
	// still needs the retained room completion and must not wait forever.
	qqt4HeroLeave(t, server, owner)
	beforeOwner := clonePlayerProfile(owner.Profile)
	afterUnlock()
	state, exists := server.worldState().Room(roomID)
	if !exists || peer.CurrentGameID != 0 || state.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatalf("old Hero survivor stayed in a concluded round after carrier exit: peer=%d room_exists=%t", peer.CurrentGameID, exists)
	}
	if !reflect.DeepEqual(beforeOwner, owner.Profile) {
		t.Fatal("departed Hero carrier was settled twice")
	}
}
