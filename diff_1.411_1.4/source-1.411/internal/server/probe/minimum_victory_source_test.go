package probe

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
)

func TestMinimumVictoryUntrustedObjectiveChainCannotChargeTheParty(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		name := "all_non_arbitrator"
		if mixed {
			name = "non_arbitrator_then_trusted_final"
		}
		t.Run(name, func(t *testing.T) {
			s, sessions, _, _ := adventurePenaltyParty(t, 2)
			s.config.EnableGameplayCompatibilityMode = true
			s.config.EnableMinimumVictoryPenalty = true
			s.playerService = nil
			var err error
			s.adventureRules, err = mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
			if err != nil {
				t.Fatal(err)
			}
			root := os.Getenv("QQT_TEST_CLIENT_ROOT")
			if root == "" {
				t.Fatal("explicit pinned static resource root required")
			}
			s.mapCatalog, err = mapdata.LoadCatalog(root)
			if err != nil {
				t.Fatal(err)
			}
			stage, exists := s.adventureRules.Stage(1650)
			if !exists || stage.ExpectedNPCDeaths != 3 {
				t.Fatal("actual final-map fixture changed")
			}
			participants, err := s.localAdventureParticipants(sessions[0])
			if err != nil {
				t.Fatal(err)
			}
			if err = s.replaceAdventureBattleWithStage(88, 1650, 1, stage.ExpectedNPCDeaths, sessions[0].Profile.PlayerID, participants); err != nil {
				t.Fatal(err)
			}
			s.projectRoomMatch(sessions[0].RoomID, 88, 1650)
			battle, err := s.adventureBattle(88)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.freezeAdventureGuard(sessions[0], battle, game.GameBeginData{GameID: 88, MapID: 1650, ItemSeed: battle.ItemSeed()}); err != nil {
				t.Fatal(err)
			}
			for _, actor := range sessions {
				actor.notePacket(testLocalRoutedPacketWithPayload(t, game.PlayerListCommand, 2, 0xffff, 1, actor.UIN, make([]byte, 8)))
			}
			ordinal := uint32(0)
			for _, group := range stage.NPCDropGroups {
				for i := byte(0); i < group.BossCount; i++ {
					ordinal++
					sender := sessions[1]
					if mixed && ordinal == stage.ExpectedNPCDeaths {
						sender = sessions[0]
					}
					body := adventureTransitionDeathBody(t, group.BossID, ordinal+1000)
					result := sendAdventureTransitionEvent(t, s, sender, ordinal, game.NotifyPlayerDieEvent, body)
					if len(result.response) == 0 {
						t.Fatalf("existing compatibility gameplay relay changed at accepted objective %d: %s", ordinal, result.result)
					}
				}
			}
			final, err := battle.FinalizePendingVictory()
			if err != nil {
				t.Fatal("legacy accepted gameplay did not reach its normal final state", err)
			}
			data, err := adventureFinalGameOverData(battle, final, ^uint32(0))
			if err != nil {
				t.Fatal(err)
			}
			data.CodexAt = time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC)
			s.applyAdventurePetCourageBonus(&data, sessions, battle)
			time.Sleep(2 * time.Millisecond)
			var prepared []preparedAdventureRoomSettlement
			for _, actor := range sessions {
				settlement, err := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
				if err != nil {
					t.Fatal(err)
				}
				item, err := s.prepareAdventureRoomSettlement(actor, settlement)
				if err != nil {
					t.Fatal(err)
				}
				prepared = append(prepared, item)
			}
			if err = s.persistAdventureRoomSettlements(prepared); err != nil {
				t.Fatal(err)
			}
			for _, actor := range sessions {
				profile, err := s.playerStore.Load(t.Context(), actor.UIN)
				if err != nil {
					t.Fatal(err)
				}
				if profile.GameInfo.ExtPoint < 100000 || profile.BanActive(time.Now()) {
					t.Errorf("untrusted objective history caused automatic sanction: uin=%d XP=%d debit=%d", actor.UIN, profile.GameInfo.ExtPoint, 100000-profile.GameInfo.ExtPoint)
				}
			}
			events, err := s.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(events) != 0 || len(battle.MinimumVictoryEvidence()) != 0 {
				t.Errorf("untrusted earlier objective became punishable final evidence: events=%d proofs=%d err=%v", len(events), len(battle.MinimumVictoryEvidence()), err)
			}
		})
	}
}
