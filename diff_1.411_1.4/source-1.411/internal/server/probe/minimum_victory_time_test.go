package probe

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestMinimumVictoryNarrowProbeProducesDurableWinnerOnlyPenalty(t *testing.T) {
	for _, mode := range []string{"enabled_winner", "disabled_winner", "enabled_loss"} {
		t.Run(mode, func(t *testing.T) {
			server, sessions, battle, _ := adventurePenaltyParty(t, 2)
			server.config.EnableGameplayCompatibilityMode = true
			server.config.EnableMinimumVictoryPenalty = mode != "disabled_winner"
			// The shared legacy fixture eagerly registered participants using its
			// old defaults. Recreate only this synthetic application service so
			// its immutable options match the current production configuration.
			server.playerService = nil
			// Recreating this synthetic service also changes its boot nonce.
			// Register the original server-owned roster in that same boot.
			participants, err := server.localAdventureParticipants(sessions[0])
			if err != nil {
				t.Fatal(err)
			}
			if err = server.registerAdventureParticipants(battle.ReplaySnapshot().GameID, participants); err != nil {
				t.Fatal(err)
			}
			actor := sessions[0]
			if err := server.freezeAdventureGuard(actor, battle, game.GameBeginData{GameID: 88, MapID: 1649, ItemSeed: battle.ItemSeed()}); err != nil {
				t.Fatal(err)
			}
			if _, err := battle.RecordNPCDeathFromSource(100, sessions[0].Profile.PlayerID, sessions[0].UIN); err != nil {
				t.Fatal(err)
			}
			if err := server.enforceAdventureGuardTime(actor, battle); err != nil {
				t.Fatal(err)
			}
			if battle.ClearTimeViolated() || server.config.EnableAdventureClearGuard || server.config.EnableAdventureExperiencePenalties {
				t.Fatal("new narrow rule enabled an old HP/time punishment")
			}
			integrity, err := server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(integrity) != 0 {
				t.Fatal("stage evidence alone became punishment/GM action", integrity, err)
			}
			var data game.GameOverData
			if mode == "enabled_loss" {
				for _, session := range sessions {
					if _, err = battle.RecordDeath(session.Profile.PlayerID); err != nil {
						t.Fatal(err)
					}
				}
				data = game.GameOverData{GameMode: game.SettlementGameModeAdventure}
				for _, session := range sessions {
					data.Results = append(data.Results, game.GameResultData{PlayerID: session.Profile.PlayerID, Result: game.GameResultLoss, Fields: []game.GameResultField{{Score: 100}}})
				}
			} else {
				if _, err = battle.BeginFinalStageVictory(); err != nil {
					t.Fatal(err)
				}
				final, err := battle.FinalizePendingVictory()
				if err != nil {
					t.Fatal(err)
				}
				data, err = adventureFinalGameOverData(battle, final, ^uint32(0))
				if err != nil {
					t.Fatal(err)
				}
				server.applyAdventurePetCourageBonus(&data, sessions, battle)
			}
			original := data.Results[0].TotalFieldScore()
			display := server.adventureRewardDisplay(data, battle)
			if data.Results[0].TotalFieldScore() != original {
				t.Fatal("wire display destroyed the final normal XP input")
			}
			var prepared []preparedAdventureRoomSettlement
			for _, session := range sessions {
				settlement, err := adventureSettlementForPlayer(data, session.Profile.PlayerID)
				if err != nil {
					t.Fatal(err)
				}
				item, err := server.prepareAdventureRoomSettlement(session, settlement)
				if err != nil {
					t.Fatal(err)
				}
				prepared = append(prepared, item)
			}
			if err = server.persistAdventureRoomSettlements(prepared); err != nil {
				t.Fatal(err)
			}
			events, err := server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			if mode != "enabled_winner" {
				if len(events) != 0 {
					t.Fatal("disabled rule or eventual loss generated a punishment", events)
				}
				for _, session := range sessions {
					profile, _ := server.playerStore.Load(t.Context(), session.UIN)
					if profile.GameInfo.ExtPoint < 100000 || profile.BanActive(time.Now()) {
						t.Fatal("disabled/loss path was charged", profile)
					}
				}
				return
			}
			if len(events) != len(sessions) {
				t.Fatal("winner account evidence omitted", events)
			}
			for i, session := range sessions {
				var audit persistence.MinimumVictoryPenaltyAudit
				if err = json.Unmarshal(events[i].Evidence, &audit); err != nil {
					t.Fatal(err)
				}
				profile, _ := server.playerStore.Load(t.Context(), session.UIN)
				if audit.NormalCredit != 0 || audit.Multiplier != 10 || audit.NormalFinalAward == 0 || audit.RequestedDeduction != uint64(audit.NormalFinalAward)*10 ||
					profile.GameInfo.ExtPoint != 100000-int64(audit.AppliedDeduction) || profile.GameInfo.Point != 100000 || profile.BanActive(time.Now()) ||
					display.Results[i].TotalFieldScore() != 0 || len(audit.Stages) != 1 || audit.Stages[0].MapID != 1649 {
					t.Fatal("wrong narrow winner-only action/display/evidence", audit, profile)
				}
			}
			if err = server.persistAdventureRoomSettlements(prepared); err != nil {
				t.Fatal(err)
			}
			again, _ := server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if len(again) != len(events) {
				t.Fatal("room settlement retry repeated a GM notice")
			}
		})
	}
}

func TestMinimumVictoryProbeDeferredFinalWinnersAndFailures(t *testing.T) {
	for _, won := range []bool{false, true} {
		t.Run(map[bool]string{false: "all_departed_before_final_win", true: "frozen_winners_disconnect_during_grace"}[won], func(t *testing.T) {
			server, sessions, battle, _ := adventurePenaltyParty(t, 2)
			var diagnosis bytes.Buffer
			server.logWriter = &diagnosis
			defer func() {
				if t.Failed() {
					t.Log(diagnosis.String())
				}
			}()
			// The shared fixture starts World directly; mirror the settlement gate
			// allocated and activated by production StartMatch before any reward.
			if err := server.reserveRoomSettlementGate(sessions[0].RoomID, 88); err != nil {
				t.Fatal(err)
			}
			if err := server.activateRoomSettlementGate(88); err != nil {
				t.Fatal(err)
			}
			server.config.EnableGameplayCompatibilityMode = true
			server.config.EnableMinimumVictoryPenalty = true
			server.playerService = nil // Match the synthetic service's immutable options to its configuration.
			// Recreating this synthetic service also changes its boot nonce.
			// Register the original server-owned roster in that same boot.
			participants, err := server.localAdventureParticipants(sessions[0])
			if err != nil {
				t.Fatal(err)
			}
			if err = server.registerAdventureParticipants(battle.ReplaySnapshot().GameID, participants); err != nil {
				t.Fatal(err)
			}
			if err := server.freezeAdventureGuard(sessions[0], battle, game.GameBeginData{GameID: 88, MapID: 1649, ItemSeed: battle.ItemSeed()}); err != nil {
				t.Fatal(err)
			}
			if _, err := battle.RecordNPCDeathFromSource(100, sessions[0].Profile.PlayerID, sessions[0].UIN); err != nil {
				t.Fatal(err)
			}
			if err := server.enforceAdventureGuardTime(sessions[0], battle); err != nil {
				t.Fatal(err)
			}
			if won {
				if _, err := battle.BeginFinalStageVictory(); err != nil {
					t.Fatal(err)
				}
			}
			roomID := sessions[0].RoomID
			for index, session := range sessions {
				session.mu.Lock()
				transition := server.handleAdventureDeparture(session, "minimum-deferred", match.AdventureDepartureDisconnected)
				if _, err := server.leaveSessionRoom(session, roomstate.LeaveVoluntary); err != nil {
					session.mu.Unlock()
					t.Fatal(err)
				}
				if index == len(sessions)-1 {
					server.finishAdventureDeparture(session, "minimum-deferred", roomID, 88, transition)
				}
				session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID = 0, 0, 0
				session.mu.Unlock()
			}
			server.wg.Wait()
			events, err := server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(events) != map[bool]int{false: 0, true: 2}[won] {
				t.Fatal("deferred winner/loss evidence mismatch", events, err)
			}
			before := map[uint32]int64{}
			for _, session := range sessions {
				profile, err := server.playerStore.Load(t.Context(), session.UIN)
				if err != nil || profile.GameInfo.Point != 100000 || profile.BanActive(time.Now()) ||
					(won && profile.GameInfo.ExtPoint >= 100000) || (!won && profile.GameInfo.ExtPoint < 100000) {
					t.Fatal("deferred winner/loss charged incorrectly", profile, err)
				}
				before[session.UIN] = profile.GameInfo.ExtPoint
			}
			if err = server.finalizeDeferredAdventureRewards(88, battle); err != nil {
				t.Fatal(err)
			}
			again, _ := server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if len(again) != len(events) {
				t.Fatal("deferred finalize retry repeated an alert")
			}
			for _, session := range sessions {
				profile, _ := server.playerStore.Load(t.Context(), session.UIN)
				if profile.GameInfo.ExtPoint != before[session.UIN] {
					t.Fatal("deferred finalize retry repeated a charge")
				}
			}
		})
	}
}

func TestMinimumVictoryProbeRejectsForeignStageAndPreservesFailures(t *testing.T) {
	for _, kind := range []string{"wrong_stage", "wrong_map", "wrong_account", "removed", "unfinished"} {
		t.Run(kind, func(t *testing.T) {
			server, sessions, battle, _ := adventurePenaltyParty(t, 1)
			server.config.EnableGameplayCompatibilityMode = true
			server.config.EnableMinimumVictoryPenalty = true
			actor := sessions[0]
			if err := server.freezeAdventureGuard(actor, battle, game.GameBeginData{GameID: 88, MapID: 1649, ItemSeed: battle.ItemSeed()}); err != nil {
				t.Fatal(err)
			}
			if kind != "unfinished" {
				if _, err := battle.RecordNPCDeathFromSource(100, sessions[0].Profile.PlayerID, sessions[0].UIN); err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "wrong_stage":
				actor.CurrentStageGameID++
			case "wrong_map":
				actor.CurrentMapID++
			case "wrong_account":
				actor.UIN++
			case "removed":
				if _, err := battle.RemoveParticipant(actor.Profile.PlayerID, match.AdventureDepartureLeftMatch); err != nil {
					t.Fatal(err)
				}
			}
			err := server.enforceAdventureGuardTime(actor, battle)
			if kind != "unfinished" && err == nil {
				t.Fatal("foreign producer accepted")
			}
			if len(battle.MinimumVictoryEvidence()) != 0 || battle.ClearTimeViolated() {
				t.Fatal("foreign/unfinished scope became objective evidence")
			}
		})
	}
}
