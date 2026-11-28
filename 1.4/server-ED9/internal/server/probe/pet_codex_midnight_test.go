package probe

import (
	"io"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestPetCodexSettlementStartedBeforeMidnightKeepsFiveOldDayBonuses(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const first, second uint32 = 1_000_121, 1_000_122
	beijing := time.FixedZone("Beijing", 8*60*60)
	before := time.Date(2026, 10, 4, 23, 59, 59, 0, beijing)
	after := before.Add(time.Second)
	for index, uin := range []uint32{first, second} {
		profile := game.DefaultPlayerProfile()
		profile.Identity, profile.Gender = 0, byte(index)
		profile.Inventory = nil
		if index == 0 {
			profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1)}
		}
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateMarriageProposal(t.Context(), first, second, "跨午夜结算"); err != nil {
		t.Fatal(err)
	}
	initialMarriage, err := store.AnswerMarriageProposal(t.Context(), second, first, true)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := store.Load(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Load(t.Context(), second)
	if err != nil {
		t.Fatal(err)
	}
	session := &connectionSession{UIN: first, CurrentGameID: 801, CurrentStageGameID: 802, Profile: profile}
	spouse := &connectionSession{UIN: second, CurrentGameID: 801, CurrentStageGameID: 802, Profile: other}
	battle, err := match.NewCompetitiveBattle(801, 11, profile.PlayerID, []match.CompetitiveParticipant{
		{PlayerID: profile.PlayerID, RoleID: 1, TeamID: 1},
		{PlayerID: profile.PlayerID + 1, RoleID: 2, TeamID: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if at := battle.PetCodexSettlementTime(before); !at.Equal(before) {
		t.Fatalf("first projection was not pinned: %v", at)
	}
	for _, uin := range []uint32{first, second} {
		if _, err := store.PetCodexDailySnapshotAt(t.Context(), uin, before); err != nil {
			t.Fatal(err)
		}
	}
	// All 65 types are released just before midnight, and a UI/another request
	// has already created the next day's full snapshot before this commit.
	for _, entry := range petplan.AllCodex() {
		pet, err := store.GrantPet(t.Context(), first, entry.PetTypeID, "次日祝福")
		if err != nil {
			t.Fatal(err)
		}
		growCodexProbePet(t, store, first, pet.PetID)
		if removed, err := store.DeletePetAt(t.Context(), first, pet.PetID, before); err != nil || !removed {
			t.Fatal(err)
		}
	}
	next, err := store.PetCodexDailySnapshotAt(t.Context(), first, after)
	if err != nil || next.ActivatedCount != 65 || next.PointBPS == 0 || next.CourageBPS == 0 || next.MoneyBPS == 0 || next.MaterialBPS == 0 || next.IntimacyBPS == 0 {
		t.Fatalf("new day not yet available for other settlements: %+v, %v", next, err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard, competitiveBattles: map[uint32]*match.CompetitiveBattle{801: battle}}
	if at := server.competitiveDisplay(game.GameOverData{}, battle, 0).CodexAt; !at.Equal(before) {
		t.Fatalf("repeated projection changed the settlement's day: %v", at)
	}
	points, money, err := server.competitiveSettlementRewardEffectsAtElapsed(session, competitiveSettlementCommit{
		Result: game.GameResultWin, Points: 100, PointCap: 100, MoneyReward: 100, CodexAt: before,
	}, 60_000, false)
	if err != nil || points.CodexBasisPoints != 0 || money.CodexBasisPoints != 0 || money.FinalValue != 100 {
		t.Fatalf("point/money used the new day during an old settlement: %+v, %+v, %v", points, money, err)
	}
	data := game.GameOverData{CodexAt: before, GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
		PlayerID: profile.PlayerID, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields(),
	}}}
	server.applyAdventurePetCourageBonus(&data, []*connectionSession{session})
	wantCourage := server.applyAdventureAccountRewardMultipliers(profile, 100, data.CodexAt)
	if data.Results[0].TotalFieldScore() != wantCourage {
		t.Fatalf("courage used a different codex day: %d, want %d", data.Results[0].TotalFieldScore(), wantCourage)
	}
	prepared, err := server.prepareCompetitiveRoomSettlement(session, competitiveSettlementCommit{Result: game.GameResultWin, Points: 100}, 0)
	if err != nil || !prepared.petRound.CodexAt.Equal(before) {
		t.Fatalf("prepared settlement lost its first projection instant: %+v, %v", prepared.petRound, err)
	}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	results, err := players.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{{UIN: first, Settlement: application.AdventureSettlement{
		Result: game.GameResultWin, AdventurePoints: 100, CollectedItems: map[uint32]uint32{21001: 100},
		PetRound: application.PetRoundSettlement{GameID: 801, RewardEventID: 802, CodexMaterials: map[uint32]uint32{21001: 100}, CodexAt: prepared.petRound.CodexAt},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	item, exists := inventoryItemByID(results[first].Profile.Inventory, 21001)
	if !exists || item.NumOfItem != 100 {
		t.Fatalf("material persistence used new-day +46%%: %+v", item)
	}
	// Exercise the actual event-keyed competitive transaction and durable
	// delivery, not a separate post-commit grant that could be replayed.
	requests := []application.CompetitiveSettlementRequest{}
	for _, member := range []*connectionSession{session, spouse} {
		requests = append(requests, application.CompetitiveSettlementRequest{UIN: member.UIN, Settlement: application.CompetitiveSettlement{
			Result:   game.GameResultWin,
			PetRound: application.PetRoundSettlement{GameID: 801, RewardEventID: 803, MarriageBase: 3, CodexAt: before},
		}})
	}
	if _, err := players.ApplyCompetitiveSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	if _, err := players.ProcessAdventureMarriageRewards(t.Context(), time.Now().Add(time.Minute), 16); err != nil {
		t.Fatal(err)
	}
	marriage, err := store.LoadMarriage(t.Context(), first)
	if err != nil || marriage.Loyalty != initialMarriage.Loyalty+3 {
		t.Fatalf("intimacy persistence used new-day +45.5%%: %+v, %v", marriage, err)
	}
	// A new settlement carries its own timestamp and receives current-day values.
	points, money, err = server.competitiveSettlementRewardEffectsAtElapsed(session, competitiveSettlementCommit{
		Result: game.GameResultWin, Points: 100, PointCap: 100, MoneyReward: 100, CodexAt: after,
	}, 60_000, false)
	if err != nil || points.CodexBasisPoints != next.PointBPS || money.CodexBasisPoints != next.MoneyBPS {
		t.Fatalf("next stage did not receive new-day point/money values: %+v, %+v, %v", points, money, err)
	}
}

func TestPetCodexCollectionBonusesEnterCompetitiveAndAdventureSettlementAtMidnight(t *testing.T) {
	server, session := codexSnapshotServer(t)
	ctx := t.Context()
	for _, pet := range petplan.CodexCollection() {
		if _, err := server.playerStore.GrantPet(ctx, session.UIN, pet.PetTypeID, pet.Name); err != nil {
			t.Fatal(err)
		}
	}
	local := time.Now().In(time.FixedZone("Beijing", 8*60*60))
	midnight := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, local.Location())
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	var materialTotal uint32
	for i, tc := range []struct {
		at                               time.Time
		points, money, courage, material uint32
	}{
		{midnight.Add(-time.Second), 100, 100, 100, 100},
		{midnight, 118, 111, 103, 103},
	} {
		points, money, _, err := server.competitiveSessionRewardEffectsWithProfile(session, game.GameResultWin, 100, 100, tc.at)
		if err != nil || points.FinalPoints != tc.points || money.FinalValue != tc.money {
			t.Fatalf("competitive rewards at %v: points %+v, money %+v, err %v", tc.at, points, money, err)
		}
		data := game.GameOverData{CodexAt: tc.at, GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
			PlayerID: session.Profile.PlayerID, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields(),
		}}}
		server.applyAdventurePetCourageBonus(&data, []*connectionSession{session})
		courage := data.Results[0].TotalFieldScore()
		if want := server.applyAdventureAccountRewardMultipliers(session.Profile, tc.courage, tc.at); courage != want {
			t.Fatalf("adventure courage at %v: got %d, want %d", tc.at, courage, want)
		}
		results, err := players.ApplyAdventureSettlements(ctx, []application.AdventureSettlementRequest{{UIN: session.UIN, Settlement: application.AdventureSettlement{
			Result: game.GameResultWin, AdventurePoints: courage, CollectedItems: map[uint32]uint32{21001: 100},
			PetRound: application.PetRoundSettlement{GameID: 901, RewardEventID: uint32(902 + i), CodexMaterials: map[uint32]uint32{21001: 100}, CodexAt: tc.at},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		materialTotal += tc.material
		if item, ok := inventoryItemByID(results[session.UIN].Profile.Inventory, 21001); !ok || item.NumOfItem != materialTotal {
			t.Fatalf("persisted material rewards at %v: %+v, want %d total", tc.at, item, materialTotal)
		}
	}
}
