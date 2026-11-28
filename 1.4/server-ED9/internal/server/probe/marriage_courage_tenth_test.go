package probe

import (
	"math"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// historicalAdventureMarriagePercent is the pre-009376e3 adventure table that
// the current policy must restore at one tenth scale. It is kept only in the
// tests as the independent reference for basis points (percent * 10).
var historicalAdventureMarriagePercent = [...]uint32{
	0, 8, 10, 12, 15, 18, 21, 24, 28, 32, 36, 40, 48, 60, 75,
}

func TestAdventureMarriageCourageIsTenthOfHistoricalPercentForEveryLevel(t *testing.T) {
	for level, percent := range historicalAdventureMarriagePercent {
		if got, want := adventureMarriageExperienceBasisPoints(uint16(level)), percent*10; got != want {
			t.Fatalf("adventure marriage level %d = %dbp, want %dbp (one tenth of %d%%)", level, got, want, percent)
		}
	}
	// The 75% history must become the exact 750bp (7.5%) award, never a
	// truncated whole percent (7% or 700bp).
	if got := adventureMarriageExperienceBasisPoints(persistence.MarriageMaximumLevel); got != 750 {
		t.Fatalf("max-level adventure marriage = %dbp, want 750bp", got)
	}
	for _, level := range []uint16{15, 16, 99, math.MaxUint16} {
		if got := adventureMarriageExperienceBasisPoints(level); got != 750 {
			t.Fatalf("level %d = %dbp, want the capped 750bp", level, got)
		}
	}
}

func TestAdventureMarriageCourageBasisPointsFloorAndSaturation(t *testing.T) {
	for _, test := range []struct {
		points, basisPoints, want uint32
	}{
		{0, 750, 0},
		{1, 750, 1},
		{7, 750, 7},
		// 0.8% of 100 is 0.8, which floors to 0; it must not round up.
		{100, 80, 100},
		// 0.8% of 125 is exactly one courage point.
		{125, 80, 126},
		{10000, 80, 10080},
		{20000, 750, 21500},
		// 19999 * 750 / 10000 = 1499.925 floors to 1499, not 1500.
		{19999, 750, 21498},
		{math.MaxUint32, 0, math.MaxUint32},
		{math.MaxUint32, 750, math.MaxUint32},
		{math.MaxUint32, math.MaxUint32, math.MaxUint32},
	} {
		if got := addAdventureMarriageExperienceBasisPoints(test.points, test.basisPoints); got != test.want {
			t.Fatalf("adventure marriage %d at %dbp = %d, want %d", test.points, test.basisPoints, got, test.want)
		}
	}
}

// Eligibility is resolved from the durable marriage record and the same-match
// participant list, not from a cached session flag.
func TestAdventureMarriageCourageEligibilityForCouplesInSameMatch(t *testing.T) {
	server, first, second, _ := c29ProbeMarriageFixture(t)
	if _, _, err := server.playerStore.SetMarriageLoyalty(t.Context(), first.UIN, persistence.MarriageMaximumLoyalty); err != nil {
		t.Fatal(err)
	}
	third := newChatSession(1_000_003, 3, 1, 0, nil, nil)
	fourth := newChatSession(1_000_004, 4, 1, 0, nil, nil)
	third.Profile.Nickname, fourth.Profile.Nickname = "别家夫妻", "别家夫妻"
	third.Profile.Gender, fourth.Profile.Gender = 0, 1
	third.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1)}
	for _, session := range []*connectionSession{third, fourth} {
		if err := server.playerStore.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.playerStore.CreateMarriageProposal(t.Context(), third.UIN, fourth.UIN, "别家"); err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerStore.AnswerMarriageProposal(t.Context(), fourth.UIN, third.UIN, true); err != nil {
		t.Fatal(err)
	}

	if bonuses := server.adventureMarriageExperienceBonuses([]*connectionSession{first}); len(bonuses) != 0 {
		t.Fatalf("single participant earned marriage courage: %+v", bonuses)
	}
	if bonuses := server.adventureMarriageExperienceBonuses([]*connectionSession{first, third, fourth}); len(bonuses) != 2 || bonuses[third.UIN] != 80 || bonuses[fourth.UIN] != 80 || bonuses[first.UIN] != 0 {
		t.Fatalf("different couples in one match = %+v, want only the co-present pair at 80bp", bonuses)
	}
	bonuses := server.adventureMarriageExperienceBonuses([]*connectionSession{first, second, third, fourth})
	if len(bonuses) != 4 || bonuses[first.UIN] != 750 || bonuses[second.UIN] != 750 || bonuses[third.UIN] != 80 || bonuses[fourth.UIN] != 80 {
		t.Fatalf("max-level couple in one match = %+v, want both spouses at 750bp", bonuses)
	}
	if bonuses := server.adventureMarriageExperienceBonuses([]*connectionSession{first, second}); len(bonuses) != 2 || bonuses[first.UIN] != 750 || bonuses[second.UIN] != 750 {
		t.Fatalf("same-match couple = %+v, want 750bp each", bonuses)
	}
	if bonuses := server.adventureMarriageExperienceBonuses(nil); len(bonuses) != 0 {
		t.Fatalf("empty match = %+v, want none", bonuses)
	}
	if bonuses := server.adventureMarriageExperienceBonuses([]*connectionSession{nil, &connectionSession{}}); len(bonuses) != 0 {
		t.Fatalf("nil/UIN 0 members = %+v, want none", bonuses)
	}
	var absent *Server
	if bonuses := absent.adventureMarriageExperienceBonuses([]*connectionSession{first, second}); len(bonuses) != 0 {
		t.Fatalf("server without persistence = %+v, want none", bonuses)
	}
}

// A real max-level couple in the same adventure must project the tenth-scale
// table and persist exactly that same credit, once. The fixture's base courage
// is 20000 (10000 kill score doubled by the weekend calendar) and 750bp adds
// 1500.
func TestFullLevelAdventureMarriageProjectsAndPersistsTenthCourageOnce(t *testing.T) {
	server, sessions, _, _ := adventurePenaltyParty(t, 4)
	married, spouse := sessions[0], sessions[1]
	married.Profile.Nickname = "满级夫妻甲"
	spouse.Profile.Nickname = "满级夫妻乙"
	spouse.Profile.Gender = 1
	married.Profile.Inventory = append(married.Profile.Inventory, game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1))
	for _, actor := range []*connectionSession{married, spouse} {
		if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
			t.Fatal(err)
		}
	}
	// A neutral account above the progression-bonus limit keeps this fixture
	// focused on marriage: no player earns the existing low-level award bonus.
	for _, actor := range sessions {
		actor.Profile.GameInfo.ExtPoint = application.AdventureProgressionBonusLimit
		if err := server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.playerStore.CreateMarriageProposal(t.Context(), married.UIN, spouse.UIN, "满级夫妻"); err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerStore.AnswerMarriageProposal(t.Context(), spouse.UIN, married.UIN, true); err != nil {
		t.Fatal(err)
	}
	marriage, _, err := server.playerStore.SetMarriageLoyalty(t.Context(), married.UIN, persistence.MarriageMaximumLoyalty)
	if err != nil || marriage.Level != persistence.MarriageMaximumLevel {
		t.Fatalf("max-level marriage = %+v, %v", marriage, err)
	}
	for _, actor := range []*connectionSession{married, spouse} {
		stored, loadErr := server.playerStore.LoadMarriage(t.Context(), actor.UIN)
		if loadErr != nil || stored.Level != persistence.MarriageMaximumLevel || stored.SpouseUIN == 0 {
			t.Fatalf("spouse marriage level = %+v, %v", stored, loadErr)
		}
	}

	data := game.GameOverData{CodexAt: time.Date(2026, 11, 8, 4, 0, 0, 0, time.UTC), GameMode: game.SettlementGameModeAdventure}
	for _, actor := range sessions {
		data.Results = append(data.Results, game.GameResultData{
			PlayerID: actor.Profile.PlayerID, Result: game.GameResultWin,
			Fields: (game.AdventureResultStatistics{KillScore: 10000}).GameResultFields(),
		})
	}
	server.applyAdventurePetCourageBonus(&data, sessions)
	for index := 2; index < len(sessions); index++ {
		if got := data.Results[index].TotalFieldScore(); got != 20000 {
			t.Fatalf("unmarried baseline = %d, want 20000", got)
		}
	}
	for index := 0; index < 2; index++ {
		if got := data.Results[index].TotalFieldScore(); got != 21500 {
			t.Fatalf("max-level marriage projected courage = %d, want 21500 (20000 + 750bp)", got)
		}
	}

	before := make(map[uint32]int64, len(sessions))
	prepared := make([]preparedAdventureRoomSettlement, 0, len(sessions))
	for _, actor := range sessions {
		stored, loadErr := server.playerStore.Load(t.Context(), actor.UIN)
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		before[actor.UIN] = stored.GameInfo.ExtPoint
		settlement, settleErr := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
		if settleErr != nil {
			t.Fatal(settleErr)
		}
		reward, prepareErr := server.prepareAdventureRoomSettlement(actor, settlement)
		if prepareErr != nil {
			t.Fatal(prepareErr)
		}
		reward.settlement.Reward.WholeElapsedMS = 90_000
		prepared = append(prepared, reward)
	}
	// Two identical commits must credit the projected courage once; the
	// durable reward identity makes the replay a no-op, not a second bonus.
	// The journey used no prepared prop, so the whole-party snapshot scales
	// both the married and baseline credits by the same 130%.
	itemUse := server.adventureItemUseSnapshotForGame(sessions[0].CurrentGameID)
	marriedCredit, baselineCredit := int64(itemUse.apply(21500)), int64(itemUse.apply(20000))
	for attempt := 0; attempt < 2; attempt++ {
		if err = server.persistAdventureRoomSettlements(prepared); err != nil {
			t.Fatal(err)
		}
		for index, actor := range sessions {
			stored, loadErr := server.playerStore.Load(t.Context(), actor.UIN)
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			credit := stored.GameInfo.ExtPoint - before[actor.UIN]
			want := marriedCredit
			if index >= 2 {
				want = baselineCredit
			}
			if credit != want {
				t.Fatalf("attempt %d player %d persisted credit = %d, want %d (projected total applied once)", attempt, actor.Profile.PlayerID, credit, want)
			}
		}
	}
}
