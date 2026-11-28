package probe

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

// A real server dispatcher/temporary-SQLite fixture, not native gameplay.
func TestAdventureThreatDispatcherDisplayMatchesDurableExperience(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit selected client map catalog required")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	const high = application.AdventureProgressionBonusLimit
	for _, tc := range []struct {
		name        string
		targets     [2]uint16
		losses      [2]uint16
		balances    [2]int64
		percentages [2]uint32
	}{
		{"shared_threat", [2]uint16{1, 2}, [2]uint16{30, 70}, [2]int64{high, high}, [2]uint32{130, 130}},
		{"measured_zero", [2]uint16{2, 2}, [2]uint16{30, 70}, [2]int64{high, high}, [2]uint32{5, 130}},
		{"zero_below_former_protection_limit", [2]uint16{2, 2}, [2]uint16{30, 70}, [2]int64{429_999_999, high}, [2]uint32{5, 130}},
		{"zero_at_former_protection_limit", [2]uint16{2, 2}, [2]uint16{30, 70}, [2]int64{430_000_000, high}, [2]uint32{5, 130}},
		{"zero_with_negative_balance", [2]uint16{2, 2}, [2]uint16{30, 70}, [2]int64{-1, high}, [2]uint32{5, 130}},
		{"just_below_half_percent", [2]uint16{1, 2}, [2]uint16{99, 19_901}, [2]int64{high, high}, [2]uint32{5, 130}},
		{"exact_half_percent", [2]uint16{1, 2}, [2]uint16{100, 19_900}, [2]int64{high, high}, [2]uint32{5, 130}},
		{"just_above_half_percent", [2]uint16{1, 2}, [2]uint16{101, 19_899}, [2]int64{high, high}, [2]uint32{130, 130}},
		{"above_ninety_five", [2]uint16{1, 2}, [2]uint16{96, 4}, [2]int64{high, high}, [2]uint32{130, 130}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ps, _, written := newDamageProbeFixture(t)
			s.mapCatalog = catalog
			for i, p := range ps {
				// Keep the cached session balance stale to check that the
				// progression bonus uses the durable pre-settlement balance.
				profile := p.Profile
				profile.GameInfo.ExtPoint = tc.balances[i]
				if err := s.playerStore.Save(t.Context(), p.UIN, profile); err != nil {
					t.Fatal(err)
				}
			}
			var participants []match.AdventureParticipant
			for _, p := range ps {
				participants = append(participants, match.AdventureParticipant{UIN: p.UIN, PlayerID: p.Profile.PlayerID, TeamID: 1, ExtPoint: p.Profile.GameInfo.ExtPoint})
			}
			b, err := match.NewAdventureBattleWithStage(77, 1804, 1, 1, 1, participants)
			if err != nil {
				t.Fatal(err)
			}
			stageHealth := tc.losses[0] + tc.losses[1]
			if err = b.ConfigureAdventureThreatStage(probeDamageToken, 77, 1804, []uint16{stageHealth}); err != nil {
				t.Fatal(err)
			}
			s.battles[77] = b
			notices := damageRecords(t, damageFeature(t, s, ps[0], "ready 2").response)
			if len(notices) != 1 || !strings.HasSuffix(notices[0], "|2") {
				t.Fatal("v2 host not armed with explicit version", notices)
			}
			before := stageHealth
			for i, loss := range tc.losses {
				bomb := probeDamageBomb(1, uint32(11+i))
				body, err := (game.PlayerUseBombEvent{PlayerID: 1, ClientTime: bomb.ClientTime, BombID: 99999, Row: 1, Column: 1, Power: 4}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				sendAdventureTransitionEvent(t, s, ps[0], uint32(1+i*3), game.PlayerUseBomb, body)
				body, err = (game.BombExplodeEvent{PlayerID: 1, ClientTime: uint32(50 + i), Bombs: []game.ExplodedBomb{bomb}}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				sendAdventureTransitionEvent(t, s, ps[0], uint32(2+i*3), game.NotifyBombExplode, body)
				after := before - loss
				sendAdventureTransitionEvent(t, s, ps[0], uint32(3+i*3), game.PlayerBeHarmed, probeDamageHP(uint32(55+i), after))
				h := match.AdventureDamageHit{Version: 2, ThreatPlayer: tc.targets[i], Sequence: uint32(i + 1), WireGameID: 77, MapID: 1804,
					Tick: uint32(55 + i), Victim: 30300, X: 160, Y: 120, Before: before, After: after, NativeRaw: loss, FullRaw: uint32(loss),
					Contributors: []match.AdventureDamageContribution{{ExplodedBomb: bomb, Raw: uint32(loss), Multiplicity: 1}}}
				if records := probeDamageUpload(t, s, ps[0], probeDamageToken, h); len(records) != 1 || !strings.Contains(records[0], "|K|") {
					t.Fatal("verified target report not acknowledged", records)
				}
				before = after
			}
			if _, err := b.RecordNPCDeath(1000); err != nil {
				t.Fatal(err)
			}
			body := make([]byte, 14)
			binary.BigEndian.PutUint16(body, 1)
			binary.BigEndian.PutUint32(body[2:], 90000)
			binary.BigEndian.PutUint32(body[6:], game.NoRemoteContinueFileIDWire)
			terminal := sendAdventureTransitionEvent(t, s, ps[0], 9, game.RequestGameNextMap, body)
			if terminal.afterResponse == nil {
				t.Fatal("missing deferred settlement", terminal.result)
			}
			value, ok := s.adventureDamageCompletions.Load(uint32(77))
			if !ok {
				t.Fatal("missing damage footer continuation")
			}
			pending := value.(*adventureDamageCompletion)
			terminal.afterResponse()
			damageFeature(t, s, ps[0], "Z|"+probeDamageToken+"|2|0|0")
			deadline := time.Now().Add(3 * time.Second)
			for !pending.done.Load() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if !pending.done.Load() {
				t.Fatal("v2 footer never completed settlement")
			}
			if err := runRoomActor(s, ps[0].RoomID, "threat-test-drain", func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			want := map[uint16]uint32{}
			// This battle consumed no prepared prop; the whole-party 130%
			// and the time and balance factors are included before contribution.
			for i, p := range ps {
				base := s.applyAdventureAccountRewardMultipliers(p.Profile, 1500, pending.base.CodexAt)
				humans, low := b.PartyRewardSnapshot()
				// The fixture has two initial low-level humans. A complete v2 zero
				// removes only that account's contribution to mentoring, not its tier.
				for _, participant := range participants {
					if participant.PlayerID != tc.targets[0] && participant.PlayerID != tc.targets[1] && game.AdventureRankForPoints(participant.ExtPoint).Level < 33 {
						low--
						humans--
					}
				}
				base = addEquipmentRewardPercent(base, adventurereward.PartyBonusPercent(humans, low))
				// Independent rule expectations: do not call the contribution
				// implementation to calculate its own integration-test oracle.
				ordinary := adventurereward.AwardWithTime(base, 1, match.AdventureExperienceTimePercent(b.ElapsedMilliseconds()))
				teamAward := uint64(application.AdventureProgressionReward(tc.balances[i], ordinary)) * 130 / 100
				want[p.Profile.PlayerID] = uint32(teamAward * uint64(tc.percentages[i]) / 100)
				stored, err := s.playerStore.Load(t.Context(), p.UIN)
				if err != nil || stored.GameInfo.ExtPoint-tc.balances[i] != int64(want[p.Profile.PlayerID]) {
					t.Fatalf("durable growth %d want %d: %v", stored.GameInfo.ExtPoint-tc.balances[i], want[p.Profile.PlayerID], err)
				}
			}
			// Replayed completion and footer cannot credit the reduced party award twice.
			terminal.afterResponse()
			damageFeature(t, s, ps[0], "Z|"+probeDamageToken+"|2|0|0")
			if err := runRoomActor(s, ps[0].RoomID, "threat-duplicate-drain", func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			for i, p := range ps {
				stored, err := s.playerStore.Load(t.Context(), p.UIN)
				if err != nil || stored.GameInfo.ExtPoint-tc.balances[i] != int64(want[p.Profile.PlayerID]) {
					t.Fatal("duplicate settlement credited again", err)
				}
			}
			for i, p := range ps {
				if !s.writeTCP(p.connection, p.connectionID, p.localAddress, p.remoteAddress, nil, "threat-writer-barrier") {
					t.Fatal("writer barrier failed")
				}
				stream, _ := written[i].snapshot()
				found := false
				for _, frame := range frameLocalPackets(stream) {
					in, _ := game.InspectLocalPacket(frame)
					if in.Command != game.GameEventNotifyCommand {
						continue
					}
					event, err := game.ParseNotifyGameEventPayload(in.Payload)
					if err != nil || event.Schema != game.NotifyGameOverEvent {
						continue
					}
					result, err := game.ParseGameOverData(event.Body)
					if err != nil {
						t.Fatal(err)
					}
					found = true
					for _, row := range result.Results {
						if row.TotalFieldScore() != want[row.PlayerID] {
							t.Fatal("outbound settlement differs from SQLite", row.TotalFieldScore(), want[row.PlayerID])
						}
					}
				}
				if !found {
					t.Fatal("outbound settlement missing")
				}
			}
		})
	}
}
