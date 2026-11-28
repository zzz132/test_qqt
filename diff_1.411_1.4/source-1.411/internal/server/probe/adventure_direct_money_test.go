package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/match"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
)

// Runs the real per-member reward preparation, SQLite batch and TCP publisher.
// The short synthetic journey deliberately does not satisfy XP time tiers.
func TestAdventureDirectMoneyPartyWalletAndReplay(t *testing.T) {
	for _, count := range []int{1, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s, members, b, _ := adventureItemUseParty(t, count)
			for _, member := range members {
				member.Profile.GameInfo.Money = 10
				if err := s.playerStore.Save(t.Context(), member.UIN, member.Profile); err != nil {
					t.Fatal(err)
				}
			}
			cleanupTestTCPSenders(t, s)
			b.PinMoneyPolicy(moneyreward.Adventure{Ground: false, N: 4, CoinValue: 100, DailyLimit: 50000, RoundLimit: 5000})
			time.Sleep(2 * time.Millisecond) // Nonzero evidence, well below 35 seconds.
			if _, err := b.RecordNPCDeath(100); err != nil {
				t.Fatal(err)
			}
			if err := b.AdvanceStageWithRule(1650, 2, 1, 1, b.Participants()); err != nil {
				t.Fatal(err)
			}
			// Dead in the final stage but still present is eligible.
			if count == 4 {
				if _, err := b.RecordDeath(4); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(2 * time.Millisecond)
			if _, err := b.RecordNPCDeath(100); err != nil {
				t.Fatal(err)
			}
			if _, err := b.BeginFinalStageVictory(); err != nil {
				t.Fatal(err)
			}
			resolution, err := b.FinalizePendingVictory()
			if err != nil {
				t.Fatal(err)
			}
			data, err := adventureFinalGameOverData(b, resolution, 0)
			if err != nil {
				t.Fatal(err)
			}
			prepared := make([]preparedAdventureRoomSettlement, 0, count)
			wires := make([]*roundDispatchWrittenConn, 0, count)
			before := make([]game.PlayerProfile, 0, count)
			for _, member := range members {
				stored, err := s.playerStore.Load(t.Context(), member.UIN)
				if err != nil {
					t.Fatal(err)
				}
				before = append(before, stored)
				member.notePacket(testLocalRoutedPacketWithPayload(t, game.PlayerListCommand, 2, 0xffff, 1, member.UIN, make([]byte, 8)))
				left, right := net.Pipe()
				member.connection = left
				go io.Copy(io.Discard, right)
				t.Cleanup(func() { left.Close(); right.Close() })
				wires = append(wires, recordMatchStartDelivery(t, s, member))
				settlement, err := adventureSettlementForPlayer(data, member.Profile.PlayerID)
				if err != nil {
					t.Fatal(err)
				}
				item, err := s.prepareAdventureRoomSettlement(member, settlement)
				if err != nil {
					t.Fatal(err)
				}
				if item.settlement.Reward == nil || item.settlement.Reward.MoneyAward == nil {
					t.Fatalf("member %d missing direct money authorization", member.Profile.PlayerID)
				}
				prepared = append(prepared, item)
			}
			for attempt := 0; attempt < 2; attempt++ {
				if err := s.persistAdventureRoomSettlements(prepared); err != nil {
					t.Fatal(err)
				}
				s.applyAdventureRoomSettlementProfiles(prepared, nil)
				for i, member := range members {
					p, err := s.playerStore.Load(t.Context(), member.UIN)
					if err != nil {
						t.Fatal(err)
					}
					if p.GameInfo.Money != before[i].GameInfo.Money+800 {
						t.Fatalf("attempt%d member%d money=%d want%d", attempt, i, p.GameInfo.Money, before[i].GameInfo.Money+800)
					}
					if !reflect.DeepEqual(p.Inventory, before[i].Inventory) {
						t.Fatal("direct money changed unrelated inventory")
					}
					if attempt == 0 {
						if prepared[i].settlement.Reward == nil || prepared[i].settlement.Reward.MoneyCredit == nil || prepared[i].settlement.Reward.MoneyCredit.Awarded != 800 {
							t.Fatalf("missing committed money receipt: %+v", prepared[i].settlement.Reward)
						}
					}
					found := false
					for _, packet := range matchStartDeliveredPackets(t, s, member, wires[i]) {
						if packet.Command != game.PointsRefreshNotifyCommand {
							continue
						}
						want, err := (game.PointsRefreshNotification{UIN: member.UIN, Time: binary.BigEndian.Uint32(packet.Payload[4:8]), GameInfo: p.GameInfo, Identity: p.Identity, Honor: p.Honor, Patterns: p.PatternPoints}).MarshalNetworkBinary()
						if err == nil && bytes.Equal(packet.Payload, want) {
							found = true
						}
					}
					if !found {
						t.Fatalf("member%d no committed wallet on actual TCP stream", i)
					}
				}
			}
		})
	}
}

func TestAdventureDirectMoneyFrozenPresenceAndContest(t *testing.T) {
	for _, scenario := range []string{"left_before_target", "left_after_target", "active_contest", "planned_contest", "clear_time_violation"} {
		t.Run(scenario, func(t *testing.T) {
			s, members, b, _ := adventureItemUseParty(t, 2)
			for _, member := range members {
				member.Profile.GameInfo.Money = 10
				if err := s.playerStore.Save(t.Context(), member.UIN, member.Profile); err != nil {
					t.Fatal(err)
				}
			}
			b.PinMoneyPolicy(moneyreward.Adventure{N: 4, CoinValue: 100, DailyLimit: 50000, RoundLimit: 5000})
			if _, err := b.RecordNPCDeath(100); err != nil {
				t.Fatal(err)
			}
			if err := b.AdvanceStageWithRule(1650, 2, 1, 1, b.Participants()); err != nil {
				t.Fatal(err)
			}
			if scenario == "clear_time_violation" {
				if err := b.FreezeAdventureGuard(88, []game.AdventureCombatSelection{{UIN: members[0].UIN, PlayerID: 1, SelectedHP: 700}, {UIN: members[1].UIN, PlayerID: 2, SelectedHP: 700}}, false); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "left_before_target" {
				b.RemoveParticipant(2, match.AdventureDepartureDisconnected)
			}
			if scenario == "active_contest" {
				s.contestRuns = map[uint32]*contestRuntime{88: {gameID: 88, kind: contests.Speedrun, battle: b}}
			}
			if scenario == "planned_contest" {
				s.contestRooms = map[uint16]*contestPlan{members[0].RoomID: {UIN: members[0].UIN, Kind: contests.Speedrun, MapID: 1650}}
			}
			if _, err := b.RecordNPCDeath(100); err != nil {
				t.Fatal(err)
			}
			if scenario == "clear_time_violation" && !b.RecordClearTimeViolation(88) {
				t.Fatal("failed to create authoritative clear-time violation")
			}
			if _, err := b.BeginFinalStageVictory(); err != nil {
				t.Fatal(err)
			}
			if scenario == "left_after_target" {
				b.RemoveParticipant(2, match.AdventureDepartureDisconnected)
			}
			// The departure escrow keeps the original journey/stage IDs, as in the
			// production leave flow. Lost/won is intentionally not money authority.
			settlement := adventureSettlementCommit{Result: game.GameResultLoss, AdventurePoints: 0}
			item, err := s.prepareAdventureRoomSettlement(members[1], settlement)
			if err != nil {
				t.Fatal(err)
			}
			want := uint32(0)
			if scenario == "left_after_target" {
				want = 800
			}
			authorized := item.settlement.Reward.MoneyAward != nil
			if authorized != (want != 0) {
				t.Fatalf("authorization=%t wantMoney=%d", authorized, want)
			}
			before, err := s.playerStore.Load(t.Context(), members[1].UIN)
			if err != nil {
				t.Fatal(err)
			}
			owner, err := s.prepareAdventureRoomSettlement(members[0], settlement)
			if err != nil {
				t.Fatal(err)
			}
			batch := []preparedAdventureRoomSettlement{owner, item}
			for i := 0; i < 2; i++ {
				if err := s.persistAdventureRoomSettlements(batch); err != nil {
					t.Fatal(err)
				}
				after, err := s.playerStore.Load(t.Context(), members[1].UIN)
				if err != nil {
					t.Fatal(err)
				}
				if after.GameInfo.Money != before.GameInfo.Money+want {
					t.Fatalf("attempt%d money=%d want%d", i, after.GameInfo.Money, before.GameInfo.Money+want)
				}
			}
		})
	}
}

func TestAdventureDirectPolicyDoesNotDropCoins(t *testing.T) {
	f, sc := adventureCoinFixture(t, 4)
	participants := sc.battle.Participants()
	b, err := match.NewAdventureBattleWithStage(77, 1, 1, 1, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	b.PinMoneyPolicy(moneyreward.Adventure{Ground: false, N: 4, CoinValue: 100, DailyLimit: 50000, RoundLimit: 5000})
	f.server.battles[77] = b
	sc.battle = b
	f.round.adventure = b
	if _, err := b.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	f.server.dropAdventureCoins(sc)
	if len(f.round.items) != 0 {
		t.Fatal("direct policy spawned ground coins")
	}
}
