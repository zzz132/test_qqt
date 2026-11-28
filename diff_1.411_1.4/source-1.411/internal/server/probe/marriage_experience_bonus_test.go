package probe

import (
	"context"
	"io"
	"math"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestMarriageExperienceBonusRemovedWithoutOverflow(t *testing.T) {
	want := make([]uint32, 15)
	for level, percent := range want {
		if got := marriageExperienceBonusPercent(uint16(level)); got != percent {
			t.Fatalf("marriage level %d bonus = %d%%, want %d%%", level, got, percent)
		}
	}
	if got := marriageExperienceBonusPercent(15); got != 0 {
		t.Fatalf("out-of-range marriage level bonus = %d%%, want 0%%", got)
	}
	for _, test := range []struct{ points, percent, want uint32 }{
		{0, 75, 0}, {25, 8, 25}, {50, 8, 50}, {100, 75, 100}, {math.MaxUint32, 75, math.MaxUint32},
	} {
		if got := addMarriageExperienceBonus(test.points, test.percent); got != test.want {
			t.Fatalf("marriage bonus for %d at %d%% = %d, want %d", test.points, test.percent, got, test.want)
		}
	}
}

func TestCompetitiveMarriageCourageStaysRemovedWhileAdventureUsesTenthTable(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	first := newChatSession(1_000_001, 1, 1, 1, nil, nil)
	second := newChatSession(1_000_002, 2, 1, 1, nil, nil)
	other := newChatSession(1_000_003, 3, 1, 1, nil, nil)
	for _, session := range []*connectionSession{first, second, other} {
		session.Profile.Nickname = "测试"
		// The official rules require two players of different gender.
		if session == second {
			session.Profile.Gender = 1
		}
		if session == first {
			session.Profile.Inventory = append(session.Profile.Inventory, game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1))
		}
		if err := store.Save(context.Background(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateMarriageProposal(context.Background(), first.UIN, second.UIN, "一起玩"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AnswerMarriageProposal(context.Background(), second.UIN, first.UIN, true); err != nil {
		t.Fatal(err)
	}
	// Max loyalty makes the adventure marriage level (and therefore its
	// tenth-scale award) unambiguous in this fixture.
	if _, _, err := store.SetMarriageLoyalty(context.Background(), first.UIN, persistence.MarriageMaximumLoyalty); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	if bonuses := server.marriageExperienceBonuses([]*connectionSession{first, other}); len(bonuses) != 0 {
		t.Fatalf("spouse absent from match earned marriage bonus: %+v", bonuses)
	}
	bonuses := server.marriageExperienceBonuses([]*connectionSession{first, second, other})
	if len(bonuses) != 0 || bonuses[first.UIN] != 0 || bonuses[second.UIN] != 0 || bonuses[other.UIN] != 0 {
		t.Fatalf("same-match spouse bonus = %+v, want no experience bonus", bonuses)
	}
	for _, session := range []*connectionSession{first, second, other} {
		session.CurrentGameID = 1
		session.departureRewardContext = &departureRewardContext{elapsedMS: 60_000}
	}
	competitive := competitiveSettlementCommit{Result: game.GameResultWin, Points: 100}
	marriedAward, err := server.prepareCompetitiveRoomSettlement(first, competitive, bonuses[first.UIN])
	if err != nil {
		t.Fatal(err)
	}
	unmarriedAward, err := server.prepareCompetitiveRoomSettlement(other, competitive, bonuses[other.UIN])
	if err != nil {
		t.Fatal(err)
	}
	wantCompetitive := addMarriageExperienceBonus(server.applyAccountRewardMultipliers(first.Profile, 100), 8)
	if marriedAward.pointEffects.FinalPoints != wantCompetitive || unmarriedAward.pointEffects.FinalPoints != server.applyAccountRewardMultipliers(other.Profile, 100) {
		t.Fatalf("competitive marriage award = %d, unrelated award = %d, want %d", marriedAward.pointEffects.FinalPoints, unmarriedAward.pointEffects.FinalPoints, wantCompetitive)
	}
	results := game.GameOverData{CodexAt: time.Date(2026, 10, 26, 4, 0, 0, 0, time.UTC), GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
		{PlayerID: first.Profile.PlayerID, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 4000}).GameResultFields()},
		{PlayerID: second.Profile.PlayerID, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 4000}).GameResultFields()},
		{PlayerID: other.Profile.PlayerID, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 4000}).GameResultFields()},
	}}
	server.applyAdventurePetCourageBonus(&results, []*connectionSession{first, second, other})
	// 750bp of 4000 is 300, so a 7% (or 8%) whole-percent rule cannot match.
	wantMarried := addAdventureMarriageExperienceBasisPoints(server.applyAdventureAccountRewardMultipliers(first.Profile, 4000, results.CodexAt), 750)
	if results.Results[0].TotalFieldScore() != wantMarried || results.Results[1].TotalFieldScore() != wantMarried || wantMarried != 4300 {
		t.Fatalf("adventure settlement marriage courage = %+v, want married total %d", results.Results, wantMarried)
	}
	if got, want := results.Results[2].TotalFieldScore(), server.applyAdventureAccountRewardMultipliers(other.Profile, 4000, results.CodexAt); got != want {
		t.Fatalf("adventure settlement unrelated courage = %d, want %d", got, want)
	}
}
