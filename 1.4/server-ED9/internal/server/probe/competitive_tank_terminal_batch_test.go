package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// A fast upload is one ordered batch, and its terminal result must survive
// later queued lifecycle records just as it survives the next upload. This is
// a synthetic server regression; it does not identify a user's live match.
func TestTankTerminalBatchRetainsSettlement(t *testing.T) {
	for _, baseLast := range []bool{false, true} {
		for _, split := range []bool{false, true} {
			t.Run(fmt.Sprintf("base_last_%t_split_%t", baseLast, split), func(t *testing.T) {
				battle := qqt1TankBattle(t)
				var terminal game.BattleMessageData
				if baseLast {
					if resolution, err := battle.RecordDeath(2); err != nil || resolution.NewlyConcluded {
						t.Fatalf("FIXTURE_ERROR: temporary death: %+v %v", resolution, err)
					}
					for i := 0; i < 9; i++ {
						if _, err := battle.RecordTankBaseHPChange(1, 2, -10); err != nil {
							t.Fatal("FIXTURE_ERROR:", err)
						}
					}
					body := binary.BigEndian.AppendUint16(nil, 1)
					body = binary.BigEndian.AppendUint32(body, 20000)
					body = binary.BigEndian.AppendUint16(body, 2)
					body = binary.BigEndian.AppendUint16(body, 0xfff6)
					terminal = game.BattleMessageData{DataID: game.RequestTankBaseHP, Data: body}
				} else {
					if qqt1DestroyBlueBase(t, battle).NewlyConcluded {
						t.Fatal("FIXTURE_ERROR: base destruction settled before death")
					}
					terminal = qqt1TankDeath(t, 1, 2, 20000)[0].Messages[0]
				}
				body, err := (game.PlayerReliveEvent{PlayerID: 2, ClientTime: 19000}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal("FIXTURE_ERROR:", err)
				}
				messages := []game.BattleMessageData{terminal, {DataID: game.NotifyPlayerRelive, Data: body}}
				packets := []game.GameplayDataPackage{{PlayerID: 1, GameID: 19, MessageIndexes: []uint32{40, 41}, Messages: messages}}
				if split {
					packets = []game.GameplayDataPackage{
						{PlayerID: 1, GameID: 19, MessageIndexes: []uint32{40}, Messages: messages[:1]},
						{PlayerID: 1, GameID: 19, MessageIndexes: []uint32{41}, Messages: messages[1:]},
					}
				}
				var before [][]byte
				for _, packet := range packets {
					encoded, err := packet.MarshalNetworkBinary()
					if err != nil {
						t.Fatal("FIXTURE_ERROR:", err)
					}
					before = append(before, encoded)
				}
				server := &Server{logWriter: io.Discard}
				filtered, settlement, err := normalizeCompetitiveTankFastPackages(server, packets, battle)
				resolution, concluded := battle.ConcludedResolution()
				if err == nil || settlement == nil {
					t.Fatalf("BUSINESS_FAIL: terminal result lost: concluded=%t winner=%d settlement=%v error=%v", concluded, resolution.WinnerTeamID, settlement != nil, err)
				}
				if !strings.Contains(err.Error(), "tank fast relive source") || filtered != nil {
					t.Fatalf("BUSINESS_FAIL: rejected tail was accepted/relayed: %+v %v", filtered, err)
				}
				if !concluded || resolution.WinnerTeamID != 1 || settlement.Battle != battle || settlement.GameOver.Time != 20000 {
					t.Fatalf("BUSINESS_FAIL: terminal winner/time changed: %+v %+v", resolution, settlement.GameOver)
				}
				for i, packet := range packets {
					after, err := packet.MarshalNetworkBinary()
					if err != nil || !bytes.Equal(before[i], after) {
						t.Fatalf("BUSINESS_FAIL: native scene bytes/indexes changed: packet=%d err=%v", i, err)
					}
				}
				for _, result := range settlement.GameOver.Results {
					want := game.GameResultLoss
					if result.PlayerID == 1 {
						want = game.GameResultWin
					}
					if result.Result != want {
						t.Fatalf("BUSINESS_FAIL: outcome=%+v want=%d", result, want)
					}
				}
				if _, next, err := normalizeCompetitiveTankFastPackages(server, packets, battle); err != nil || next != nil {
					t.Fatalf("BUSINESS_FAIL: retry duplicated/rejected settled batch: %v %v", next, err)
				}
				if err := battle.RecordRespawn(2); err == nil {
					t.Fatal("BUSINESS_FAIL: final eliminated player was reopened")
				}
			})
		}
	}
}

func tankTerminalBaseMessage(actor uint16, team uint16, clock uint32) game.BattleMessageData {
	body := binary.BigEndian.AppendUint16(nil, actor)
	body = binary.BigEndian.AppendUint32(body, clock)
	body = binary.BigEndian.AppendUint16(body, team)
	body = binary.BigEndian.AppendUint16(body, 0xfff6)
	return game.BattleMessageData{DataID: game.RequestTankBaseHP, Data: body}
}

func TestTankTerminalErrorBeforeConclusionKeepsOriginalRejection(t *testing.T) {
	for _, kind := range []string{"own_base", "truncated_death", "peer_relive", "index_mismatch"} {
		t.Run(kind, func(t *testing.T) {
			battle := qqt1TankBattle(t)
			packet := game.GameplayDataPackage{PlayerID: 1, GameID: 19, MessageIndexes: []uint32{1}}
			switch kind {
			case "own_base":
				packet.Messages = []game.BattleMessageData{tankTerminalBaseMessage(1, 1, 1000)}
			case "truncated_death":
				packet.Messages = []game.BattleMessageData{{DataID: game.NotifyPlayerDieEvent, Data: []byte{0, 2}}}
			case "peer_relive":
				body, err := (game.PlayerReliveEvent{PlayerID: 1, ClientTime: 1000}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal("FIXTURE_ERROR:", err)
				}
				packet.PlayerID = 2
				packet.Messages = []game.BattleMessageData{{DataID: game.NotifyPlayerRelive, Data: body}}
			case "index_mismatch":
				packet.MessageIndexes = nil
				packet.Messages = []game.BattleMessageData{tankTerminalBaseMessage(1, 2, 1000)}
			}
			filtered, settlement, err := normalizeCompetitiveTankFastPackages(&Server{logWriter: io.Discard}, []game.GameplayDataPackage{packet}, battle)
			if err == nil || filtered != nil || settlement != nil || battle.IsConcluded() {
				t.Fatalf("BUSINESS_FAIL: preterminal rejection changed: filtered=%v settlement=%v concluded=%t err=%v", filtered, settlement, battle.IsConcluded(), err)
			}
		})
	}
}

func TestTankTerminalIndexErrorRetainsSettlement(t *testing.T) {
	battle := qqt1TankBattle(t)
	qqt1DestroyBlueBase(t, battle)
	packets := qqt1TankDeath(t, 1, 2, 20000)
	packets = append(packets, game.GameplayDataPackage{PlayerID: 1, GameID: 19,
		Messages: []game.BattleMessageData{tankTerminalBaseMessage(1, 1, 21000)}})
	filtered, settlement, err := normalizeCompetitiveTankFastPackages(&Server{logWriter: io.Discard}, packets, battle)
	if err == nil || !strings.Contains(err.Error(), "index count") || filtered != nil || settlement == nil {
		t.Fatalf("BUSINESS_FAIL: later structural rejection swallowed chosen result: filtered=%v settlement=%v err=%v", filtered, settlement != nil, err)
	}
}

func TestTankTerminalTCPDispatchCompletesOnceDespiteRejectedTail(t *testing.T) {
	for _, compatibility := range []bool{false, true} {
		for _, kind := range []string{"relive", "own_base", "clean"} {
			t.Run(fmt.Sprintf("compatibility_%t_tail_%s", compatibility, kind), func(t *testing.T) {
				forward, _, written := newRoundDispatchUDPFixture(t)
				server, owner, peer := forward.server, forward.actor, forward.peer
				server.config.EnableGameplayCompatibilityMode = compatibility
				state, err := server.sessionRoom(owner)
				if err != nil {
					t.Fatal("FIXTURE_ERROR:", err)
				}
				settings := state.Snapshot().Settings
				settings.Map, settings.CompetitiveMode = roomstate.FixedMapSelection(1703), 13
				if _, err := state.UpdateMatchSettings(owner.routingPlayerID(), settings); err != nil {
					t.Fatal("FIXTURE_ERROR:", err)
				}
				config := ListenerConfig{Name: "tank-terminal", Response: ResponseConfig{
					QQTRoomList: true, QQTStartGameSuccess: true, QQTGameBegin: true,
				}}
				for _, input := range []struct {
					session *connectionSession
					command uint16
				}{{peer, game.ReadyCommand}, {owner, game.StartGameCommand}} {
					body := binary.BigEndian.AppendUint32(nil, input.session.UIN)
					body = binary.BigEndian.AppendUint32(body, 1)
					request := testLocalRoutedPacketWithPayload(t, input.command, 3, 0xffff, owner.RoomID, input.session.UIN, body)
					roundDispatchTCP(t, server, input.session, config, request)
				}
				gameID := state.Snapshot().ActiveGameID
				battle, err := server.competitiveBattle(gameID)
				if err != nil || gameID == 0 || !battle.UsesTankBaseObjective() || owner.CurrentGameID != gameID || peer.CurrentGameID != gameID {
					t.Fatal("FIXTURE_ERROR: actual start did not create rule 13:", err)
				}
				for _, connection := range written {
					tankTerminalWaitWire(t, connection, gameID, 0)
				}
				for i := uint32(1); i <= 10; i++ {
					packet := game.GameplayDataPackage{PlayerID: 1, GameID: gameID, MessageIndexes: []uint32{i},
						Messages: []game.BattleMessageData{tankTerminalBaseMessage(1, 2, 1000+i)}}
					roundDispatchTCP(t, server, owner, config, encodeAdventurePickupFastTest(t, owner.UIN, peer.routingPlayerID(), packet))
				}
				if battle.IsConcluded() || state.Snapshot().Phase != roomstate.PhaseInMatch {
					t.Fatal("FIXTURE_ERROR: destroyed base settled before last avatar died")
				}
				packet := qqt1TankDeath(t, 1, 2, 20000)[0]
				packet.GameID = gameID
				if kind != "clean" {
					message := tankTerminalBaseMessage(1, 1, 21000)
					if kind == "relive" {
						body, err := (game.PlayerReliveEvent{PlayerID: 2, ClientTime: 19000}).MarshalNetworkBinary()
						if err != nil {
							t.Fatal("FIXTURE_ERROR:", err)
						}
						message = game.BattleMessageData{DataID: game.NotifyPlayerRelive, Data: body}
					}
					packet.MessageIndexes = append(packet.MessageIndexes, 21000)
					packet.Messages = append(packet.Messages, message)
				}
				wire := encodeAdventurePickupFastTest(t, owner.UIN, peer.routingPlayerID(), packet)
				roundDispatchTCP(t, server, owner, config, wire)
				resolution, concluded := battle.ConcludedResolution()
				if !concluded || resolution.WinnerTeamID != 1 {
					t.Fatalf("BUSINESS_FAIL: battle did not choose the expected winner: %+v", resolution)
				}
				if state.Snapshot().Phase != roomstate.PhasePreparing || owner.CurrentGameID != 0 || peer.CurrentGameID != 0 {
					server.completeCompetitiveTimeoutOnRoomActor(competitiveTimeoutSchedule{RoomID: owner.RoomID, GameID: gameID})
					t.Fatalf("BUSINESS_FAIL: chosen victory never completed room, even after timeout: phase=%d active=%d sessions=%d/%d", state.Snapshot().Phase, state.Snapshot().ActiveGameID, owner.CurrentGameID, peer.CurrentGameID)
				}
				for _, connection := range written {
					tankTerminalWaitWire(t, connection, gameID, 1)
				}
				beforeOwner, beforePeer := clonePlayerProfile(owner.Profile), clonePlayerProfile(peer.Profile)
				for retry := 0; retry < 3; retry++ {
					roundDispatchTCP(t, server, owner, config, wire)
					server.completeCompetitiveTimeoutOnRoomActor(competitiveTimeoutSchedule{RoomID: owner.RoomID, GameID: gameID})
				}
				if !reflect.DeepEqual(beforeOwner, owner.Profile) || !reflect.DeepEqual(beforePeer, peer.Profile) {
					t.Fatal("BUSINESS_FAIL: retry changed settled rewards")
				}
				for _, connection := range written {
					tankTerminalWaitWire(t, connection, gameID, 1)
				}
				if _, err := server.competitiveBattle(gameID); err == nil {
					t.Fatal("BUSINESS_FAIL: completed battle remained registered")
				}
				t.Logf("ACTUAL_TANK_COMPLETION compatibility=%t tail=%s map=1703 winner=1 GAME_BEGIN=1_each GAME_OVER=1_each retries=3 real_player_matches=0", compatibility, kind)
			})
		}
	}
}

func tankTerminalWaitWire(t *testing.T, connection *roundDispatchWrittenConn, gameID uint32, wantEnds int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		stream, _ := connection.snapshot()
		begins, ends, partial := 0, 0, false
		for len(stream) > 0 {
			if len(stream) < 4 {
				partial = true
				break
			}
			length := int(binary.BigEndian.Uint32(stream[:4]))
			if length < 4 || length > 1<<20 {
				t.Fatal("BUSINESS_FAIL: invalid actual TCP frame length")
			}
			if length > len(stream) {
				partial = true
				break
			}
			packet, err := game.InspectLocalPacket(stream[:length])
			if err != nil {
				t.Fatal("BUSINESS_FAIL: actual TCP decode:", err)
			}
			if packet.Command == game.GameBeginNotifyCommand {
				begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
				if err != nil || begin.GameID != gameID || begin.MapID != 1703 || len(begin.Players) != 2 {
					t.Fatal("BUSINESS_FAIL: actual tank GAME_BEGIN differs:", err)
				}
				begins++
			}
			if packet.Command == game.GameEventNotifyCommand {
				event, err := game.ParseNotifyGameEventPayload(packet.Payload)
				if err != nil {
					t.Fatal("BUSINESS_FAIL: actual game notify:", err)
				}
				if event.Schema == game.NotifyGameOverEvent {
					over, err := game.ParseGameOverData(event.Body)
					if err != nil || len(over.Results) != 2 {
						t.Fatal("BUSINESS_FAIL: actual tank GAME_OVER:", err)
					}
					for _, result := range over.Results {
						want := game.GameResultLoss
						if result.PlayerID == 1 {
							want = game.GameResultWin
						}
						if result.Result != want {
							t.Fatalf("BUSINESS_FAIL: actual tank outcome differs: %+v", result)
						}
					}
					ends++
				}
			}
			stream = stream[length:]
		}
		if begins > 1 || ends > wantEnds {
			t.Fatalf("BUSINESS_FAIL: duplicate actual boundary begins=%d ends=%d want=%d", begins, ends, wantEnds)
		}
		if begins == 1 && ends == wantEnds && !partial {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("BUSINESS_FAIL: missing actual boundary begins=%d ends=%d want=%d partial=%t", begins, ends, wantEnds, partial)
		}
		time.Sleep(time.Millisecond)
	}
}
