package probe

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestMinimumVictoryAcceptedNPCHandlerFinalRetryAndReopenNetDebit(t *testing.T) {
	s, sessions, _, path := adventurePenaltyParty(t, 2)
	s.config.EnableGameplayCompatibilityMode = true
	s.config.EnableMinimumVictoryPenalty = true
	s.playerService = nil // The fixture's initial immutable service used old defaults.
	var err error
	s.adventureRules, err = mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	clientRoot := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if clientRoot == "" {
		t.Fatal("QQT_TEST_CLIENT_ROOT must name the explicitly pinned static resource view")
	}
	s.mapCatalog, err = mapdata.LoadCatalog(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	stage, ok := s.adventureRules.Stage(1650) // Existing final Everwinter map.
	if !ok || stage.ExpectedNPCDeaths != 3 || len(stage.NPCDropGroups) != 2 {
		t.Fatal("actual final-map composition changed")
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
			body := adventureTransitionDeathBody(t, group.BossID, 1000+ordinal)
			accepted := sendAdventureTransitionEvent(t, s, sessions[0], ordinal+1, game.NotifyPlayerDieEvent, body)
			if len(accepted.response) == 0 {
				t.Fatalf("authenticated actual NPC report %d was not accepted: %s", ordinal, accepted.result)
			}
			if ordinal < stage.ExpectedNPCDeaths && len(battle.MinimumVictoryEvidence()) != 0 {
				t.Fatal("incomplete objective generated minimum-victory proof")
			}
		}
	}
	proofs := battle.MinimumVictoryEvidence()
	if len(proofs) != 1 || proofs[0].MapID != 1650 || proofs[0].StageID != 88 || proofs[0].ElapsedNS < 0 || proofs[0].ElapsedNS >= int64(13*time.Second) {
		t.Fatal("accepted last NPC did not freeze the exact actual minimum-time proof", proofs)
	}
	if s.config.EnableAdventureClearGuard || s.config.EnableAdventureExperiencePenalties || battle.ClearTimeViolated() {
		t.Fatal("new minimum-only policy activated a legacy punishment")
	}
	final, err := battle.FinalizePendingVictory()
	if err != nil {
		t.Fatal(err)
	}
	data, err := adventureFinalGameOverData(battle, final, ^uint32(0))
	if err != nil {
		t.Fatal(err)
	}
	data.CodexAt = time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC)
	s.applyAdventurePetCourageBonus(&data, sessions, battle)
	var prepared []preparedAdventureRoomSettlement
	want := make(map[uint32]int64)
	// This fixture's ordinary unscaled A before the 2026-11-17 active-item rule
	// is 18240 at its 100000 balance. The normal positive credit is 23712
	// (130%, floored). Both the ordinary settlement and the -10*A base use
	// that same actual credit; only the legacy no-snapshot row keeps 18240.
	const fixturePenaltyBase = 18240
	const fixturePositiveCredit = 23712
	time.Sleep(2 * time.Millisecond) // Whole-run milliseconds must be nonzero.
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
		normalReward := *item.settlement.Reward
		normalReward.MinimumVictoryEvidence = nil
		normalSettlement := application.AdventureSettlement{Result: game.GameResultWin, AdventurePoints: settlement.AdventurePoints, Reward: &normalReward}
		normal, _, err := application.ProjectAdventureSettlement(nil, actor.Profile, normalSettlement)
		if err != nil || normal.GameInfo.ExtPoint-actor.Profile.GameInfo.ExtPoint != fixturePositiveCredit {
			t.Fatalf("ordinary counterfactual with item-use rule = %d, want positive %d: %v", normal.GameInfo.ExtPoint-actor.Profile.GameInfo.ExtPoint, fixturePositiveCredit, err)
		}
		// The same ordinary projection without the item-use snapshot is the
		// unchanged penalty base the audit must record.
		legacyReward := normalReward
		legacyReward.ItemUseRuleVersion, legacyReward.ItemUseCount, legacyReward.ItemUsePercent = 0, 0, 0
		legacySettlement := application.AdventureSettlement{Result: game.GameResultWin, AdventurePoints: settlement.AdventurePoints, Reward: &legacyReward}
		legacy, _, err := application.ProjectAdventureSettlement(nil, actor.Profile, legacySettlement)
		if err != nil || legacy.GameInfo.ExtPoint-actor.Profile.GameInfo.ExtPoint != fixturePenaltyBase {
			t.Fatalf("ordinary counterfactual penalty base = %d, want %d: %v", legacy.GameInfo.ExtPoint-actor.Profile.GameInfo.ExtPoint, fixturePenaltyBase, err)
		}
		// The penalty base A is the same actual credit as the ordinary path.
		want[actor.UIN] = fixturePositiveCredit
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err = s.persistAdventureRoomSettlements(prepared); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.playerStore.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	events, err := reopened.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != len(sessions) {
		t.Fatal("reopen lost or duplicated the per-owner final evidence", len(events), err)
	}
	for _, event := range events {
		var audit persistence.MinimumVictoryPenaltyAudit
		if err := json.Unmarshal(event.Evidence, &audit); err != nil {
			t.Fatal(err)
		}
		profile, err := reopened.Load(t.Context(), event.UIN)
		a := want[event.UIN]
		if err != nil || event.Kind != "minimum_victory" || a <= 0 || audit.NormalFinalAward != uint32(a) ||
			audit.NormalCredit != 0 || audit.RequestedDeduction != uint64(a)*10 || audit.AppliedDeduction != uint64(a)*10 ||
			profile.GameInfo.ExtPoint != 100000-10*a || profile.GameInfo.Point != 100000 || profile.BanActive(time.Now()) ||
			len(audit.Stages) != 1 || audit.Stages[0] != proofs[0] {
			t.Fatal("accepted handler/final retry/reopen did not preserve one net -10*A", event.UIN, a, audit, profile.GameInfo, err)
		}
	}
}
