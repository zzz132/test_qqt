package probe

import (
	"fmt"
	"slices"
	"testing"

	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestCompetitiveRandomStartActualMaps(t *testing.T) {
	catalog := bossLimitClientCatalog(t)
	for _, id := range []uint32{11, 12, 411, 211, 212, 701, 702, 806, 1201, 1205, 1703} {
		entry, ok := catalog.CompetitiveMap(id)
		if !ok {
			t.Fatal(id)
		}
		boss := len(entry.BossCandidates) > 0
		counts := []int{2, 4, 8}
		if boss {
			counts = []int{1, 2, 3, 4, 5}
		}
		for _, count := range counts {
			for _, free := range []bool{false, true} {
				t.Run(fmt.Sprintf("map%d/players%d/free%t", id, count, free), func(t *testing.T) {
					s, owner, state, request := bossLimitParty(t, catalog, id, count, !boss)
					owner.setUIN(owner.UIN)
					owner.setRoomID(owner.RoomID)
					s.liveSessions[nil] = owner
					// The owner is deliberately seated after peers. Gaps are not actors.
					if count < 8 {
						for _, m := range state.Snapshot().Members {
							if m.PlayerID == owner.Profile.PlayerID {
								m.SeatID = 8
								if _, err := state.UpdateMember(m); err != nil {
									t.Fatal(err)
								}
							}
						}
					}
					if count == 1 {
						owner.Profile.Inventory = append(owner.Profile.Inventory, game.NewPermanentItemInfo(game.SinglePlayerBossCardItemID, 1))
					}
					flag := byte(0)
					if free {
						flag = roomstate.PropertyFlagFreeRule
					}
					if _, err := state.UpdateProperties(owner.Profile.PlayerID, roomstate.Properties{Flag: flag}); err != nil {
						t.Fatal(err)
					}
					before := state.Snapshot()
					prepared, err := s.prepareCompetitiveRoomMatchStart(owner, request)
					if err != nil {
						t.Fatal(err)
					}
					packet, err := game.InspectLocalPacket(prepared.followUp)
					if err != nil {
						t.Fatal(err)
					}
					data, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
					if err != nil {
						t.Fatal(err)
					}
					want := make(map[uint16]bool, len(before.Members))
					for _, member := range before.Members {
						want[member.PlayerID] = true
					}
					if len(data.Players) != len(want) {
						t.Fatalf("wire has %d players for %d room members", len(data.Players), len(want))
					}
					battle, err := s.competitiveBattle(data.GameID)
					if err != nil {
						t.Fatal(err)
					}
					round := s.activityRound(data.GameID)
					if round == nil {
						t.Fatal("activity round missing")
					}
					participants := []battleengine.Participant{}
					for i, p := range data.Players {
						if !want[p.PlayerID] || p.PlayerID != battle.Participants()[i].PlayerID {
							t.Fatalf("wire/battle roster differs: %+v, remaining members %+v", data.Players, want)
						}
						delete(want, p.PlayerID)
						participants = append(participants, battleengine.Participant{PlayerID: p.PlayerID, TeamID: p.TeamID})
					}
					a, b := []battleengine.Cell{}, []battleengine.Cell{}
					for _, c := range entry.SpawnGroupA {
						a = append(a, battleengine.Cell{Row: int16(c.Row), Col: int16(c.Col)})
					}
					for _, c := range entry.SpawnGroupB {
						b = append(b, battleengine.Cell{Row: int16(c.Row), Col: int16(c.Col)})
					}
					mode := battleengine.NativeSpawnModeForMap(entry, free)
					// Cooperative ordinary BOSS uses the native rule-1 free initializer,
					// including maps such as mine11 that store two spawn vectors.
					if boss {
						mode = battleengine.NativeSpawnFree
					}
					spawned := participants
					if points := data.SeatSpawns(); points != nil {
						if boss || entry.NativeRule == 13 {
							t.Fatal("seat mapping changed a Boss or tank start")
						}
						groups := [2][]battleengine.Cell{a, b}
						for i, point := range points {
							index := point - 1
							spawned[i].Spawn = groups[index/8][index%8]
						}
					} else {
						spawned, err = battleengine.PlaceNativeSpawns(data.SpawnSeed, mode, a, b, participants)
						if err != nil {
							t.Fatal(err)
						}
					}
					for _, p := range spawned {
						pos, ok := round.positions[p.PlayerID]
						if !ok || pos.X != uint16(p.Spawn.Col)*40+20 || pos.Y != uint16(p.Spawn.Row)*40+20 {
							t.Fatalf("map%d activity position for player%d=%+v present=%t want %+v", id, p.PlayerID, pos, ok, p.Spawn)
						}
					}
					if id == 806 || (id == 1201 && !free) {
						if spawned[0].Spawn.Col > 6 {
							t.Fatal("first wire camp is not in original left pool", spawned)
						}
					}
					if id == 1205 && !free {
						if spawned[0].Spawn.Col < 8 {
							t.Fatal("hero05 original right-side A pool changed", spawned)
						}
					}
					if id == 211 && battle.BossID() != "little_nian" || id == 212 && battle.BossID() != "great_nian" {
						t.Fatal("fixed new-year Boss changed", battle.BossID())
					}
					after := state.Snapshot()
					for i, m := range before.Members {
						if after.Members[i].SeatID != m.SeatID || after.Members[i].TeamID != m.TeamID {
							t.Fatal("start mutated room seats/colors")
						}
					}
				})
			}
		}
	}
}

func TestFixedBossMapSelectionAndConsumption(t *testing.T) {
	all := []uint16{402, 403, 435, 436, 437, 431, 433}
	for _, tc := range []struct {
		id       uint32
		boss     string
		offering uint16
	}{{211, "little_nian", 436}, {212, "great_nian", 437},
		{905, "thief_griffin", 402}, {906, "christmas_griffin", 403}, {910, "ghost_griffin", 435}} {
		t.Run(tc.boss, func(t *testing.T) {
			s, owner, peer := newRoomPeerUDPTestServer(t)
			players := []match.CompetitiveParticipant{{PlayerID: owner.Profile.PlayerID, TeamID: 8}, {PlayerID: peer.Profile.PlayerID, TeamID: 8}}
			set := func(omit uint16) {
				for _, session := range []*connectionSession{owner, peer} {
					session.Profile.Inventory = nil
					for _, id := range all {
						if id != omit {
							session.Profile.Inventory = append(session.Profile.Inventory, game.NewPermanentItemInfo(id, 2))
						}
					}
				}
			}
			m := mapdata.CompetitiveMap{ID: tc.id, BossCandidates: mapdata.LookupCompetitiveBossCandidates(tc.id)}
			if len(m.BossCandidates) != 1 || m.BossCandidates[0].ID != tc.boss {
				t.Fatalf("map %d has nonfixed candidates: %+v", tc.id, m.BossCandidates)
			}
			set(0)
			for i := 0; i < 16; i++ {
				a, err := s.resolveCompetitiveMatchActivation(owner, m, players)
				if err != nil || !a.Active || a.Candidate.ID != tc.boss {
					t.Fatal(a, err)
				}
				for _, p := range players {
					inventory := owner.Profile.Inventory
					if p.PlayerID == peer.Profile.PlayerID {
						inventory = peer.Profile.Inventory
					}
					plan, ok, err := competitiveBossCandidateConsumptionPlan(a.Candidate, []match.CompetitiveParticipant{p}, map[uint16][]game.ItemInfo{p.PlayerID: inventory}, p.PlayerID)
					if err != nil || !ok || !slices.Equal(plan[p.PlayerID], []mapdata.CompetitiveBossItemRequirement{{ItemID: tc.offering, Count: 1}}) {
						t.Fatal("summon debit changed", plan, err)
					}
				}
			}
			set(tc.offering)
			if a, err := s.resolveCompetitiveMatchActivation(owner, m, players); err == nil || a.Active {
				t.Fatal("fell back to another Boss without fixed offering", a, err)
			}
			if tc.boss == "great_nian" {
				for _, outfit := range []uint16{431, 433} {
					set(outfit)
					if a, err := s.resolveCompetitiveMatchActivation(owner, m, players); err == nil || a.Active {
						t.Fatal("missing outfit allowed", outfit, a, err)
					}
				}
			}
			set(0)
			players[1].TeamID = 3
			if a, err := s.resolveCompetitiveMatchActivation(owner, m, players); err != nil || a.Active {
				t.Fatal("mixed camps activated Boss", a, err)
			}
		})
	}
	for _, id := range []uint32{214, 216} {
		if len(mapdata.LookupCompetitiveBossCandidates(id)) != 0 {
			t.Fatal("item field became Boss map", id)
		}
	}
}
