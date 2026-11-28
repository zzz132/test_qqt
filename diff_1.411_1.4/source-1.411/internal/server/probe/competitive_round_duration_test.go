package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestFootballBossGameBeginMarkerResetsEachMatch(t *testing.T) {
	server := &Server{}
	session := &connectionSession{RoomID: 3, CurrentGameID: 20}
	participants := []match.CompetitiveParticipant{
		{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2},
	}
	for _, mapID := range []uint32{701, 702, 703, 1001} {
		for _, rule := range []uint32{1, 2, 4, 5} {
			for _, boss := range []bool{true, false, true, false} {
				selected := mapdata.CompetitiveMap{ID: mapID, NativeRule: rule,
					HiddenItemCells: make([]mapdata.CompetitiveCell, 195),
					BossCandidates:  []mapdata.CompetitiveBossCandidate{{ID: "timer-fixture"}},
				}
				data, err := server.newCompetitiveGameData(session, selected, roomstate.CompetitiveFieldNoItem, 1, participants, boss)
				if err != nil {
					t.Fatal(err)
				}
				want := uint32(240_000)
				if boss && rule == 2 && (mapID == 701 || mapID == 702) {
					want = 270_000
				}
				wire, err := data.MarshalLengthPrefixedNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				decoded, err := game.ParseLengthPrefixedGameBeginDataNetwork(wire)
				if err != nil || decoded.GameTime != want {
					t.Fatalf("map%d rule%d Boss%t wire GameTime = %d, want %d: %v", mapID, rule, boss, decoded.GameTime, want, err)
				}
				session.CurrentGameID++
			}
		}
	}
}

// Source-only metadata fixtures, never claimed to be playable retail scenes.
func footballDurationCatalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := t.TempDir()
	files := map[string][]byte{
		"map/mapDesc.py":            []byte("(1601, 'pve', 'timer fixture', 15, 13, 4, 'pve01.map', 'x', 'x', 0, '', 1, 3),\n"),
		"map/pve01.map":             []byte("duration-test-pve-map"),
		"config/Continue.ini":       []byte("[public]\ncontinuenum=1\n[continue1]\nmaps=1601\n"),
		"object/mapElem/mapElem.py": []byte("class QQTMapElem1(QQTMapElem):\n    imageID = 1\n    GridAttr = (0,)\n"),
	}
	for mapID, rule := range map[uint32]uint32{1: 1, 701: 2, 702: 2, 703: 2, 1001: 4} {
		name := fmt.Sprintf("duration%d.map", mapID)
		files["map/mapDesc.py"] = append(files["map/mapDesc.py"], []byte(fmt.Sprintf("(%d, 'bomb', 'timer fixture', 15, 13, 8, '%s', 'x', 'x', 0, '', 1, 0),\n", mapID, name))...)
		data := make([]byte, 12+3*15*13*4+5*4)
		binary.LittleEndian.PutUint32(data[0:4], 3)
		binary.LittleEndian.PutUint32(data[4:8], rule)
		binary.LittleEndian.PutUint32(data[8:12], 8)
		files["map/"+name] = data
	}
	for name, data := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestFootballBossPreparedStartDurationAndSameRoomReset(t *testing.T) {
	for _, mapID := range []uint32{701, 702} {
		t.Run(fmt.Sprint(mapID), func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "duration.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			server := &Server{mapCatalog: footballDurationCatalog(t), playerStore: store, logWriter: io.Discard}
			t.Cleanup(server.roomActors.close)
			t.Cleanup(server.roomReadyTimeouts.close)
			t.Cleanup(server.roomLobbyPushes.close)
			profile := game.DefaultPlayerProfile()
			profile.GameInfo.RoleID = 7
			ticket := uint16(469)
			if mapID == 702 {
				ticket = 464
			}
			profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(ticket, 1)}
			owner := &connectionSession{UIN: 1_000_001, Profile: profile}
			if err = store.Save(t.Context(), owner.UIN, profile); err != nil {
				t.Fatal(err)
			}
			if err = server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
				t.Fatal(err)
			}
			state, err := server.sessionRoom(owner)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = state.UpdateMatchSettings(owner.Profile.PlayerID, roomstate.MatchSettings{
				Map: roomstate.FixedMapSelection(mapID), GameType: roomstate.GameTypeCompetitiveNoItem,
			}); err != nil {
				t.Fatal(err)
			}
			peer := roomstate.Member{PlayerID: 2, RoleID: 8, TeamID: state.Snapshot().Members[0].TeamID, Ready: true}
			if _, err = server.worldState().AttachMember(owner.RoomID, peer); err != nil {
				t.Fatal(err)
			}
			peerProfile := game.DefaultPlayerProfile()
			peerProfile.PlayerID = peer.PlayerID
			peerProfile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(ticket, 1)}
			peerSession := &connectionSession{UIN: 1_000_002, Profile: peerProfile}
			peerSession.setUIN(peerSession.UIN)
			peerSession.setRoomID(owner.RoomID)
			if err = store.Save(t.Context(), peerSession.UIN, peerProfile); err != nil {
				t.Fatal(err)
			}
			server.liveSessions = map[net.Conn]*connectionSession{nil: peerSession}
			roomID := owner.RoomID
			for round, want := range []uint32{270_000, 240_000} {
				payload := make([]byte, 8)
				binary.BigEndian.PutUint32(payload, owner.UIN)
				binary.BigEndian.PutUint32(payload[4:], 1)
				request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, owner.UIN, payload)
				prepared, err := server.prepareCompetitiveRoomMatchStart(owner, request)
				if err != nil {
					t.Fatalf("round%d preparation: %v", round, err)
				}
				packet, err := game.InspectLocalPacket(prepared.followUp)
				if err != nil {
					t.Fatal(err)
				}
				begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
				if err != nil || begin.GameTime != want || owner.RoomID != roomID {
					t.Fatalf("round%d GAME_BEGIN = %+v, room%d/%d: %v", round, begin, owner.RoomID, roomID, err)
				}
				schedule := prepared.competitiveTimeout
				if schedule == nil || schedule.Duration != time.Duration(want)*time.Millisecond || schedule.ResultTimeMS != want || schedule.GameID != begin.GameID {
					t.Fatalf("round%d timeout = %+v, want %dms", round, schedule, want)
				}
				battle, err := server.competitiveBattle(begin.GameID)
				if err != nil || (battle.BossID() != "") != (round == 0) {
					t.Fatalf("round%d Boss identity: %v", round, err)
				}
				if _, err = server.worldState().CompleteMatch(owner.UIN, begin.GameID); err != nil {
					t.Fatal(err)
				}
				server.removeCompetitiveBattle(begin.GameID)
				owner.CurrentGameID, owner.CurrentStageGameID, owner.CurrentMapID = 0, 0, 0
				peer.TeamID, peer.Ready = 2, true
				if _, err = state.UpdateMember(peer); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestFootballBossClientTimeoutUsesResolvedBoundary(t *testing.T) {
	catalog := footballDurationCatalog(t)
	for _, mapID := range []uint32{701, 702} {
		for _, elapsed := range []uint32{239_999, 240_000, 269_999, 270_000, 270_001} {
			t.Run(fmt.Sprintf("map%d_time%d", mapID, elapsed), func(t *testing.T) {
				server := &Server{mapCatalog: catalog, logWriter: io.Discard}
				t.Cleanup(server.roomActors.close)
				t.Cleanup(server.roomReadyTimeouts.close)
				t.Cleanup(server.roomLobbyPushes.close)
				owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
				if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
					t.Fatal(err)
				}
				owner.CurrentGameID, owner.CurrentMapID = 10, mapID
				state, _ := server.sessionRoom(owner)
				if _, err := state.StartMatch(10); err != nil {
					t.Fatal(err)
				}
				if err := server.replaceCompetitiveBattle(10, mapID, owner.Profile.PlayerID,
					[]match.CompetitiveParticipant{{PlayerID: owner.Profile.PlayerID, RoleID: 7, TeamID: 1}},
					match.CompetitiveRuleConfig{Objective: match.CompetitiveObjectiveBoss,
						TeamTopology: match.CompetitiveTeamsCooperative, ConclusionPolicy: match.CompetitiveConclusionClientRule,
						BossID: "football-duration-test", BossEntityIDs: []uint16{30001}}); err != nil {
					t.Fatal(err)
				}
				battle, _ := server.competitiveBattle(10)
				over := game.GameOverData{Time: elapsed,
					Results: []game.GameResultData{{PlayerID: owner.Profile.PlayerID, Result: game.GameResultLoss}}}
				body, err := over.MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				payload, err := game.MarshalGameEventPayload(owner.UIN, 1, game.NotifyGameOverEvent, body)
				if err != nil {
					t.Fatal(err)
				}
				packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, owner.UIN, payload)
				event := game.GameEvent{Schema: game.NotifyGameOverEvent, Body: body}
				for attempt := 0; attempt < 2; attempt++ {
					output, err := server.handleMatchGameOver(owner, packet, event)
					if err != nil {
						t.Fatal(err)
					}
					if elapsed < 270_000 {
						if output.handledWithoutResponse || !output.completeCompetitiveAfterSend || output.competitiveRoomSettlement == nil || output.competitiveRoomSettlement.GameOver.Results[0].Result != game.GameResultLoss {
							t.Fatalf("legitimate early elimination changed: %+v", output)
						}
					} else if !output.handledWithoutResponse || output.completeCompetitiveAfterSend || output.competitiveRoomSettlement != nil || battle.IsConcluded() {
						t.Fatalf("native timeout committed ahead of server: %+v", output)
					}
				}
				if elapsed >= 270_000 {
					resolution, err := battle.ConcludeTimeout()
					if err != nil || !resolution.NewlyConcluded || resolution.AllPlayersLost {
						t.Fatalf("server timeout = %+v: %v", resolution, err)
					}
					settled := competitiveGameOverData(270_000, resolution)
					if settled.Time != 270_000 || settled.Results[0].Result != game.GameResultDraw {
						t.Fatalf("server timeout settlement = %+v", settled)
					}
					if duplicate, err := battle.ConcludeTimeout(); err != nil || duplicate.NewlyConcluded {
						t.Fatalf("duplicate timeout = %+v: %v", duplicate, err)
					}
				}
			})
		}
	}
}
