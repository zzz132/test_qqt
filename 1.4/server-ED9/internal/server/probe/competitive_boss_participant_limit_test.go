package probe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func requireBossParticipantLimit(t *testing.T, err error, count int) {
	t.Helper()
	var limit *competitiveBossParticipantCountError
	if !errors.As(err, &limit) || limit.Count != count {
		t.Fatalf("Boss participant rejection = %v, want count %d", err, count)
	}
	got := classifyStartGameRejection(fmt.Errorf("prepare match: %w", err))
	want := fmt.Sprintf("BOSS战最多允许5名玩家，当前%d人；6人及以上无法触发，请减少参战人数后重试。", count)
	if got.ResultID != game.StartGameResultRejected || got.Message != want {
		t.Fatalf("rejection = %+v, want %q", got, want)
	}
}

func TestCompetitiveBossParticipantLimitAllActivationKinds(t *testing.T) {
	for _, kind := range []mapdata.CompetitiveBossActivationKind{
		mapdata.CompetitiveBossActivationUnconditional,
		mapdata.CompetitiveBossActivationHostOnly,
		mapdata.CompetitiveBossActivationAllPlayersOwn,
	} {
		for _, count := range []int{1, 2, 3, 4, 5, 6, 7, 8} {
			t.Run(fmt.Sprintf("%s/%d", kind, count), func(t *testing.T) {
				server := &Server{liveSessions: make(map[net.Conn]*connectionSession)}
				owner := &connectionSession{UIN: 1_000_001, RoomID: 1, Profile: game.DefaultPlayerProfile()}
				owner.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(435, 2)}
				candidate, ok := mapdata.LookupCompetitiveBossCandidate("ghost_griffin")
				if !ok {
					t.Fatal("missing Boss fixture")
				}
				candidate.Activation = kind
				participants := make([]match.CompetitiveParticipant, count)
				for i := range participants {
					participants[i] = match.CompetitiveParticipant{PlayerID: uint16(i + 1), RoleID: 7, TeamID: 1}
					if i == 0 {
						continue
					}
					peer := &connectionSession{Profile: game.DefaultPlayerProfile()}
					peer.Profile.PlayerID = uint16(i + 1)
					peer.Profile.Inventory = append([]game.ItemInfo(nil), owner.Profile.Inventory...)
					peer.setUIN(1_000_001 + uint32(i))
					peer.setRoomID(owner.RoomID)
					connection, remote := net.Pipe()
					t.Cleanup(func() { connection.Close(); remote.Close() })
					server.liveSessions[connection] = peer
				}
				selected := mapdata.CompetitiveMap{ID: 910, BossCandidates: []mapdata.CompetitiveBossCandidate{candidate}}
				activation, err := server.resolveCompetitiveMatchActivation(owner, selected, participants)
				if count <= 5 {
					if err != nil || !activation.Active {
						t.Fatalf("eligible Boss rejected: %+v, %v", activation, err)
					}
				} else {
					requireBossParticipantLimit(t, err, count)
					if activation.Active || len(activation.SummonItems) != 0 {
						t.Fatal("rejected Boss retained an activation/debit plan")
					}
				}
				if inventoryQuantity(owner.Profile.Inventory, 435) != 2 {
					t.Fatal("admission consumed material")
				}
				// Neither mixed-camp ordinary rounds nor a map with no Boss is capped.
				if count > 1 {
					participants[count-1].TeamID = 2
					if ordinary, err := server.resolveCompetitiveMatchActivation(owner, selected, participants); err != nil || ordinary.Active {
						t.Fatalf("mixed-camp ordinary round changed: %+v, %v", ordinary, err)
					}
					participants[count-1].TeamID = 1
				}
				if ordinary, err := server.resolveCompetitiveMatchActivation(owner, mapdata.CompetitiveMap{ID: 1001}, participants); err != nil || ordinary.Active {
					t.Fatalf("ordinary map changed: %+v, %v", ordinary, err)
				}
				if kind != mapdata.CompetitiveBossActivationUnconditional {
					owner.Profile.Inventory = nil
					rejected, err := server.resolveCompetitiveMatchActivation(owner, selected, participants)
					var missing *competitiveBossMissingItemsError
					if !errors.As(err, &missing) || rejected.Active || len(rejected.SummonItems) != 0 {
						t.Fatalf("missing materials must reject without a debit: %+v, %v", rejected, err)
					}
				}
			})
		}
	}
}

func TestCompetitiveBossParticipantLimitAtWireBoundary(t *testing.T) {
	candidate, ok := mapdata.LookupCompetitiveBossCandidate("sailor")
	if !ok {
		t.Fatal("missing Boss fixture")
	}
	server := &Server{}
	for _, count := range []int{5, 6, 7, 8} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			data, enabled, err := server.competitiveBossStartData(competitiveMatchActivation{Candidate: candidate, Active: true}, 1, count)
			if count == 5 {
				if err != nil || !enabled || len(data.Bosses) != 1 {
					t.Fatalf("five-player Boss data = %+v, %t, %v", data, enabled, err)
				}
			} else {
				requireBossParticipantLimit(t, err, count)
				if enabled || len(data.Bosses) != 0 {
					t.Fatal("oversized Boss wire data was generated")
				}
			}
			if data, enabled, err := server.competitiveBossStartData(competitiveMatchActivation{Candidate: candidate}, 1, count); err != nil || enabled || len(data.Bosses) != 0 {
				t.Fatalf("inactive Boss changed: %+v, %t, %v", data, enabled, err)
			}
		})
	}
}

func bossLimitClientCatalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := os.Getenv("QQT_BOSS_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "client", "original")
		if _, err := os.Stat(filepath.Join(root, "map", "mapDesc.py")); os.IsNotExist(err) {
			t.Skip("set QQT_BOSS_TEST_CLIENT_ROOT to run the verified-client integration test")
		}
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func bossLimitParty(t *testing.T, catalog *mapdata.Catalog, mapID uint32, count int, mixed bool) (*Server, *connectionSession, *roomstate.State, []byte) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server := &Server{mapCatalog: catalog, playerStore: store, logWriter: io.Discard,
		battles: make(map[uint32]*match.AdventureBattle), competitiveBattles: make(map[uint32]*match.CompetitiveBattle)}
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.RoleID, profile.GameInfo.Point = 7, game.MaxPlayerExperience
	for _, candidate := range mapdata.LookupCompetitiveBossCandidates(mapID) {
		for _, option := range candidate.ItemOptions {
			for _, requirement := range option.Requirements {
				profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(requirement.ItemID, requirement.Count*2))
			}
		}
	}
	owner := &connectionSession{UIN: 1_000_001, Profile: profile}
	if _, err := store.LoadOrCreate(t.Context(), owner.UIN, owner.Profile); err != nil {
		t.Fatal(err)
	}
	if err := server.createSessionRoomWithProperties(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem), 0, roomstate.Properties{Flag: roomstate.PropertyFlagFreeRule}); err != nil {
		t.Fatal(err)
	}
	server.liveSessions = make(map[net.Conn]*connectionSession)
	for id := uint16(2); id <= uint16(count); id++ {
		team := byte(1)
		if mixed && id%2 == 0 {
			team = 2
		}
		peerProfile := profile
		peerProfile.PlayerID = id
		peerProfile.Inventory = append([]game.ItemInfo(nil), profile.Inventory...)
		peer := &connectionSession{Profile: peerProfile}
		peer.setUIN(1_000_000 + uint32(id))
		peer.setRoomID(owner.RoomID)
		if _, err := store.LoadOrCreate(t.Context(), peer.UIN, peer.Profile); err != nil {
			t.Fatal(err)
		}
		connection, remote := net.Pipe()
		t.Cleanup(func() { connection.Close(); remote.Close() })
		go io.Copy(io.Discard, remote)
		server.liveSessions[connection] = peer
		if _, err := server.worldState().AttachMember(owner.RoomID, roomstate.Member{PlayerID: id, RoleID: 7, TeamID: team, Ready: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.worldState().UpdateMatchSettings(owner.UIN, roomstate.MatchSettings{
		Map: roomstate.FixedMapSelection(mapID), GameType: roomstate.GameTypeCompetitiveNoItem,
	}); err != nil {
		t.Fatal(err)
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	payload := binary.BigEndian.AppendUint32(nil, owner.UIN)
	payload = binary.BigEndian.AppendUint32(payload, uint32(owner.RoomID))
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload)
	return server, owner, state, request
}

func requireBossLimitRejectionPacket(t *testing.T, result matchStartMessageResult, count int) {
	t.Helper()
	if !result.handled || result.result != "qqt_start_game_rejected" || result.followUpResult != "qqt_start_game_rejection_notice" || len(result.startFollowUp) != 0 || result.postResponse != nil || result.afterFollowUp != nil || result.afterStartFollowUp != nil {
		t.Fatalf("oversized Boss start result = %+v", result)
	}
	response, err := game.InspectLocalPacket(result.response)
	if err != nil || len(response.Payload) < 2 || binary.BigEndian.Uint16(response.Payload) != game.StartGameResultRejected {
		t.Fatalf("rejection response = %+v, %v", response, err)
	}
	notice, err := game.InspectLocalPacket(result.followUp)
	if err != nil || notice.Command != game.RoomChatNotifyCommand || len(notice.Payload) < 6 || binary.BigEndian.Uint16(notice.Payload[:2]) != game.RoomChatSystemSourcePlayerID {
		t.Fatalf("rejection notice = %+v, %v", notice, err)
	}
	want, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(classifyStartGameRejection(&competitiveBossParticipantCountError{Count: count}).Message))
	if err != nil || !bytes.Equal(notice.Payload[6:], want) {
		t.Fatalf("rejection notice text = %x, want %x, %v", notice.Payload[6:], want, err)
	}
}

func TestCompetitiveBossParticipantLimitThroughAllMapStarts(t *testing.T) {
	catalog := bossLimitClientCatalog(t)
	for _, mapID := range []uint32{11, 12, 211, 212, 411, 701, 702, 905, 906, 910} {
		for _, count := range []int{5, 6, 7, 8} {
			for _, entry := range []string{"request", "prepare"} {
				t.Run(fmt.Sprintf("map_%d/%d/%s", mapID, count, entry), func(t *testing.T) {
					server, owner, state, request := bossLimitParty(t, catalog, mapID, count, false)
					before := state.Snapshot()
					inventoryBefore := append([]game.ItemInfo(nil), owner.Profile.Inventory...)
					storedBefore, err := server.playerStore.Load(t.Context(), owner.UIN)
					if err != nil {
						t.Fatal(err)
					}
					// The fixed-map preflight must use the same gate as final preparation.
					validationErr := server.validateSessionRoomStart(owner, state)
					if count > 5 {
						requireBossParticipantLimit(t, validationErr, count)
					} else if validationErr != nil {
						t.Fatal(validationErr)
					}
					var begin, boss []byte
					if entry == "request" {
						result := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, owner, "boss-limit", "local", "remote", request)
						if count > 5 {
							requireBossLimitRejectionPacket(t, result, count)
						} else if result.result != "qqt_start_game_success" {
							t.Fatalf("five-player start = %+v", result)
						}
						begin, boss = result.followUp, result.startFollowUp
					} else {
						prepared, err := server.prepareRoomMatchStart(owner, request)
						if count > 5 {
							requireBossParticipantLimit(t, err, count)
							if len(prepared.followUp) != 0 || len(prepared.startFollowUp) != 0 || len(prepared.bossSummonRefreshes) != 0 {
								t.Fatalf("rejected preparation leaked start data: %+v", prepared)
							}
						} else if err != nil {
							t.Fatal(err)
						}
						begin, boss = prepared.followUp, prepared.startFollowUp
					}
					if count > 5 {
						if !reflect.DeepEqual(state.Snapshot(), before) || owner.CurrentGameID != 0 || owner.CurrentStageGameID != 0 || owner.CurrentMapID != 0 || len(server.competitiveBattles) != 0 {
							t.Fatal("rejected start changed room/session/battle state")
						}
						stored, err := server.playerStore.Load(t.Context(), owner.UIN)
						if err != nil || !reflect.DeepEqual(owner.Profile.Inventory, inventoryBefore) || !reflect.DeepEqual(stored.Inventory, storedBefore.Inventory) {
							t.Fatalf("rejected start consumed material: %v", err)
						}
						return
					}
					packet, err := game.InspectLocalPacket(begin)
					if err != nil {
						t.Fatal(err)
					}
					data, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
					if err != nil || len(data.Players) != 5 || len(boss) == 0 || state.Snapshot().Phase != roomstate.PhaseInMatch || owner.CurrentGameID == 0 || len(server.competitiveBattles) != 1 {
						t.Fatalf("five-player Boss did not start: players=%d Boss=%d, %v", len(data.Players), len(boss), err)
					}
				})
			}
		}
	}
}

func TestCompetitiveBossParticipantLimitPreservesOrdinaryStarts(t *testing.T) {
	catalog := bossLimitClientCatalog(t)
	for _, mapID := range []uint32{11, 910, 3} {
		for _, count := range []int{5, 6, 7, 8} {
			t.Run(fmt.Sprintf("map_%d/%d", mapID, count), func(t *testing.T) {
				server, owner, state, request := bossLimitParty(t, catalog, mapID, count, true)
				result := server.handleMatchStartMessage(ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}, owner, "boss-limit", "local", "remote", request)
				if result.result != "qqt_start_game_success" || len(result.followUp) == 0 || len(result.startFollowUp) != 0 || state.Snapshot().Phase != roomstate.PhaseInMatch {
					t.Fatalf("ordinary start changed: %+v", result)
				}
			})
		}
	}
}

func TestCompetitiveBossParticipantLimitUsesMembersAndAllowsRetry(t *testing.T) {
	catalog := bossLimitClientCatalog(t)
	server, owner, state, request := bossLimitParty(t, catalog, 511, 6, false)
	config := ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true}}
	for attempt := 0; attempt < 2; attempt++ {
		requireBossLimitRejectionPacket(t, server.handleMatchStartMessage(config, owner, "boss-limit", "local", "remote", request), 6)
	}
	if _, err := state.Leave(6, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	// Keep qualified members; spectators and auxiliary links do not add seats.
	for i := 0; i < 4; i++ {
		peer := &connectionSession{Profile: game.DefaultPlayerProfile()}
		peer.setUIN(uint32(2_000_000 + i))
		if i < 3 {
			peer.spectatingRoomID.Store(uint32(owner.RoomID))
		} else {
			peer.auxiliary = true
			peer.setRoomID(owner.RoomID)
			peer.Profile.PlayerID = owner.Profile.PlayerID
		}
		connection, remote := net.Pipe()
		t.Cleanup(func() { connection.Close(); remote.Close() })
		server.liveSessions[connection] = peer
	}
	participants, err := server.localCompetitiveParticipants(owner)
	if err != nil || len(participants) != 5 || state.Snapshot().Capacity() != 8 {
		t.Fatalf("authoritative roster = %d, capacity=%d, %v", len(participants), state.Snapshot().Capacity(), err)
	}
	for _, p := range participants {
		if p.UIN != 1_000_000+uint32(p.PlayerID) {
			t.Fatalf("auxiliary link replaced active participant identity: %+v", p)
		}
	}
	result := server.handleMatchStartMessage(config, owner, "boss-limit", "local", "remote", request)
	if result.result != "qqt_start_game_success" || len(result.startFollowUp) == 0 || inventoryQuantity(owner.Profile.Inventory, 435) != 1 {
		t.Fatalf("five-player retry failed or debit was not exactly once: %+v", result)
	}
}
