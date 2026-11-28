package probe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	mathrand "math/rand"
	"net"
	"slices"
	"testing"

	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func spawnOrderParticipants(count int, virtual bool) []match.CompetitiveParticipant {
	players := make([]match.CompetitiveParticipant, count)
	for index := range players {
		players[index] = match.CompetitiveParticipant{
			PlayerID: uint16(index + 1), UIN: uint32(1_000_001 + index),
			RoleID: byte(index%4 + 1), TeamID: byte(index%2 + 1),
			DelayTime: uint32(index * 10), Point: uint32(index * 100),
		}
		if virtual && index%2 != 0 {
			players[index].Source = match.CompetitiveParticipantVirtualAI
			players[index].PlayerID += 20000
			players[index].UIN = 0
		}
	}
	return players
}

func TestCompetitiveSpawnOrderEveryFreePermutationIsEquallyReachable(t *testing.T) {
	// Enumerate every possible Fisher-Yates choice, rather than requiring a
	// probabilistic number of matches to produce a particular permutation.
	for count := 2; count <= 8; count++ {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			players := spawnOrderParticipants(count, true)
			original := slices.Clone(players)
			permutations := make(map[string]bool)
			firstCounts := make(map[uint16]int)
			var enumerate func([]byte, int)
			enumerate = func(draws []byte, remaining int) {
				if remaining > 1 {
					for choice := 0; choice < remaining; choice++ {
						enumerate(append(draws, byte(choice)), remaining-1)
					}
					return
				}
				ordered, err := randomizeCompetitiveSpawnRoster(testCompetitiveAIMap(8), true, players, bytes.NewReader(draws))
				if err != nil {
					t.Fatal(err)
				}
				key := fmt.Sprint(ordered)
				if permutations[key] {
					t.Fatal("two choice sequences produced the same permutation")
				}
				permutations[key] = true
				firstCounts[ordered[0].PlayerID]++
			}
			enumerate(nil, count)
			factorial := 1
			for n := 2; n <= count; n++ {
				factorial *= n
			}
			if len(permutations) != factorial {
				t.Fatalf("got %d permutations, want %d", len(permutations), factorial)
			}
			for _, player := range players {
				if firstCounts[player.PlayerID] != factorial/count {
					t.Fatalf("player %d gets first spawn %d times, want %d", player.PlayerID, firstCounts[player.PlayerID], factorial/count)
				}
			}
			if !slices.Equal(players, original) {
				t.Fatal("room participant input was mutated")
			}
		})
	}
}

func TestCompetitiveSpawnOrderKeepsTeamSlotsAndTankBases(t *testing.T) {
	for _, tank := range []bool{false, true} {
		for _, free := range []bool{false, true} {
			if free && !tank {
				continue
			}
			for count := 2; count <= 8; count += 2 {
				t.Run(fmt.Sprintf("tank%t_free%t_players%d", tank, free, count), func(t *testing.T) {
					selected := testCompetitiveAIMap(8)
					players := spawnOrderParticipants(count, true)
					if tank {
						selected.NativeRule = 13
						var err error
						players, err = normalizeTankParticipants(players)
						if err != nil {
							t.Fatal(err)
						}
					}
					original := slices.Clone(players)
					ordered, err := randomizeCompetitiveSpawnRoster(selected, free, players, bytes.NewReader(make([]byte, 8)))
					if err != nil {
						t.Fatal(err)
					}
					for index, player := range ordered {
						if player.TeamID != original[index].TeamID || !slices.Contains(original, player) {
							t.Fatalf("slot %d changed team or participant metadata: %+v", index, player)
						}
					}
					if count > 2 && slices.Equal(ordered, original) {
						t.Fatal("within-team spawn order remained pinned to PlayerID")
					}
					if !slices.Equal(players, original) {
						t.Fatal("room participant input was mutated")
					}
				})
			}
		}
	}
}

func TestCompetitiveSpawnOrderBossSingleCampAndEntropyFailure(t *testing.T) {
	selected := testCompetitiveAIMap(8)
	selected.SpawnGroupA = append(selected.SpawnGroupA, selected.SpawnGroupB...)
	selected.SpawnGroupB = nil
	for count := 1; count <= competitiveBossMaxParticipants; count++ {
		players := spawnOrderParticipants(count, false)
		for index := range players {
			players[index].TeamID = 1
		}
		ordered, err := randomizeCompetitiveSpawnRoster(selected, false, players, bytes.NewReader(make([]byte, 8)))
		if err != nil {
			t.Fatal(err)
		}
		for _, player := range ordered {
			if player.TeamID != 1 || !slices.Contains(players, player) {
				t.Fatalf("Boss camp or player identity changed: %+v", ordered)
			}
		}
		if count > 1 && ordered[0].PlayerID == players[0].PlayerID {
			t.Fatal("single-camp Boss retained the low-ID first-spawn bias")
		}
	}
	players := spawnOrderParticipants(4, true)
	if result, err := randomizeCompetitiveSpawnRoster(selected, false, players, bytes.NewReader(nil)); !errors.Is(err, io.EOF) || result != nil {
		t.Fatalf("entropy failure returned a usable partial roster: %+v, %v", result, err)
	}
}

func TestCompetitiveSpawnOrderWireSimulationAndActivityAgree(t *testing.T) {
	for _, mode := range []string{"free", "teams", "single_pool"} {
		for count := 2; count <= 8; count++ {
			if mode == "teams" && count%2 != 0 {
				continue
			}
			for _, virtual := range []bool{false, true} {
				for _, seed := range []int64{1, 17, 1234} {
					t.Run(fmt.Sprintf("%s_players%d_AI%t_seed%d", mode, count, virtual, seed), func(t *testing.T) {
						selected := testCompetitiveAIMap(8)
						if mode == "single_pool" {
							selected.SpawnGroupA = append(selected.SpawnGroupA, selected.SpawnGroupB...)
							selected.SpawnGroupB = nil
						}
						free := mode == "free"
						original := spawnOrderParticipants(count, virtual)
						ordered, err := randomizeCompetitiveSpawnRoster(selected, free, original, mathrand.New(mathrand.NewSource(seed)))
						if err != nil {
							t.Fatal(err)
						}
						server := &Server{}
						data, err := server.newCompetitiveGameData(&connectionSession{CurrentGameID: 99}, selected, roomstate.CompetitiveFieldNoItem, original[0].PlayerID, ordered, false)
						if err != nil {
							t.Fatal(err)
						}
						data.SpawnSeed, data.ItemSeed = uint32(seed), 91
						wire, err := data.MarshalLengthPrefixedNetworkBinary()
						if err != nil {
							t.Fatal(err)
						}
						decoded, err := game.ParseLengthPrefixedGameBeginDataNetwork(wire)
						if err != nil {
							t.Fatal(err)
						}
						if decoded.ArbitratorPlayerID != original[0].PlayerID {
							t.Fatal("spawn shuffle changed the arbitrator")
						}
						wirePlayers := make([]battleengine.Participant, len(decoded.Players))
						for index, player := range decoded.Players {
							if player.PlayerID != ordered[index].PlayerID || player.TeamID != ordered[index].TeamID || player.RoleID != ordered[index].RoleID {
								t.Fatalf("wire roster diverged at %d: %+v / %+v", index, player, ordered[index])
							}
							wirePlayers[index] = battleengine.Participant{PlayerID: player.PlayerID, TeamID: player.TeamID}
						}
						toCells := func(in []mapdata.CompetitiveCell) []battleengine.Cell {
							out := make([]battleengine.Cell, len(in))
							for i, cell := range in {
								out[i] = battleengine.Cell{Row: int16(cell.Row), Col: int16(cell.Col)}
							}
							return out
						}
						spawned, err := battleengine.PlaceNativeSpawns(decoded.SpawnSeed, battleengine.NativeSpawnModeForMap(selected, free), toCells(selected.SpawnGroupA), toCells(selected.SpawnGroupB), wirePlayers)
						if err != nil {
							t.Fatal(err)
						}
						battle, err := match.NewCompetitiveBattle(99, selected.ID, original[0].PlayerID, ordered)
						if err != nil {
							t.Fatal(err)
						}
						if !slices.Equal(battle.Participants(), ordered) {
							t.Fatal("battle reordered the final roster")
						}
						round := newActivityRound(battle)
						server.activityRounds.Store(data.GameID, round)
						server.initializeActivitySpawnPositions(decoded, selected, free)
						var actors []battleengine.Actor
						if virtual {
							live, err := newLiveCompetitiveAIRuntime(7, selected, data, ordered, free, battleengine.PolicyFunc(func(observation battleengine.Observation, _ []battleengine.Action) (battleengine.Action, error) {
								return battleengine.Action{PlayerID: observation.PlayerID}, nil
							}), 100)
							if err != nil {
								t.Fatal(err)
							}
							actors = live.runtime.EngineSnapshot().Actors()
						}
						for index, expected := range spawned {
							if ordered[index].Source == match.CompetitiveParticipantHuman {
								position, exists := round.positions[expected.PlayerID]
								if !exists || position.X != uint16(expected.Spawn.Col)*40+20 || position.Y != uint16(expected.Spawn.Row)*40+20 {
									t.Fatalf("activity spawn differs from wire spawn for %d: %+v / %+v", expected.PlayerID, position, expected.Spawn)
								}
							} else if _, exists := round.positions[expected.PlayerID]; exists {
								t.Fatal("virtual actor acquired a human activity position")
							}
							if virtual {
								actor, exists := actorByID(actors, expected.PlayerID)
								if !exists || actor.Spawn != expected.Spawn {
									t.Fatalf("AI spawn differs from wire spawn for %d: %+v / %+v", expected.PlayerID, actor.Spawn, expected.Spawn)
								}
							}
						}
					})
				}
			}
		}
	}
}

func TestCompetitiveSpawnOrderPreparedStartKeepsRoomSeats(t *testing.T) {
	server := &Server{mapCatalog: footballDurationCatalog(t), logWriter: io.Discard}
	t.Cleanup(server.roomActors.close)
	t.Cleanup(server.roomReadyTimeouts.close)
	t.Cleanup(server.roomLobbyPushes.close)
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.UpdateMatchSettings(owner.Profile.PlayerID, roomstate.MatchSettings{
		Map: roomstate.FixedMapSelection(1), GameType: roomstate.GameTypeCompetitiveNoItem,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = server.worldState().AttachMember(owner.RoomID, roomstate.Member{PlayerID: 2, RoleID: 8, TeamID: 2, Ready: true}); err != nil {
		t.Fatal(err)
	}
	before := state.Snapshot()
	payload := make([]byte, 8)
	binary.BigEndian.PutUint32(payload, owner.UIN)
	binary.BigEndian.PutUint32(payload[4:], 1)
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, owner.UIN, payload)
	prepared, err := server.prepareCompetitiveRoomMatchStart(owner, request)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := game.InspectLocalPacket(prepared.followUp)
	if err != nil {
		t.Fatal(err)
	}
	begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
	if err != nil {
		t.Fatal(err)
	}
	battle, err := server.competitiveBattle(begin.GameID)
	if err != nil {
		t.Fatal(err)
	}
	for index, player := range battle.Participants() {
		if player.PlayerID != begin.Players[index].PlayerID || player.TeamID != begin.Players[index].TeamID {
			t.Fatalf("prepared battle and GAME_BEGIN disagree: %+v / %+v", battle.Participants(), begin.Players)
		}
	}
	after := state.Snapshot()
	if len(before.Members) != len(after.Members) {
		t.Fatal("match start changed room membership")
	}
	for index, player := range before.Members {
		got := after.Members[index]
		if got.PlayerID != player.PlayerID || got.SeatID != player.SeatID || got.TeamID != player.TeamID || got.RoleID != player.RoleID {
			t.Fatalf("match spawn order changed the lobby seat: %+v / %+v", player, got)
		}
	}
}

func TestAdventureSpawnPermutationPreservesStageParticipantIdentity(t *testing.T) {
	one, two := game.DefaultPlayerProfile(), game.DefaultPlayerProfile()
	two.PlayerID, two.GameInfo.RoleID = 2, 9
	owner := &connectionSession{UIN: 1_000_001, Profile: one, RoomID: 1, CurrentGameID: 7}
	peer := &connectionSession{UIN: 1_000_002, Profile: two, RoomID: 1, CurrentGameID: 7}
	peer.setUIN(peer.UIN)
	peer.setRoomID(1)
	server := &Server{liveSessions: map[net.Conn]*connectionSession{nil: peer}}
	// Continuation may randomize spawn order, but preserves every supplied
	// participant identity, role and cooperative team.
	participants := []match.AdventureParticipant{
		{PlayerID: two.PlayerID, RoleID: two.GameInfo.RoleID, TeamID: 1},
		{PlayerID: one.PlayerID, RoleID: one.GameInfo.RoleID, TeamID: 1},
	}
	for stageID := uint32(7); stageID <= 9; stageID++ {
		data, err := server.newAdventureGameData(owner, stageID, mapdata.AdventureMap{ID: 1649}, one.PlayerID, participants)
		if err != nil {
			t.Fatal(err)
		}
		if len(data.Players) != len(participants) || data.ArbitratorPlayerID != one.PlayerID {
			t.Fatal("adventure participants/arbitrator changed")
		}
		for _, player := range data.Players {
			var found bool
			for _, original := range participants {
				if original.PlayerID == player.PlayerID && original.RoleID == player.RoleID && player.TeamID == adventureCooperativeTeamID {
					found = true
				}
			}
			if !found {
				t.Fatalf("adventure stage %d changed an identity/role: %+v", stageID, data.Players)
			}
		}
	}
}
