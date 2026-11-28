package application

import (
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestCompetitiveDirectMoneyActualShareAfterDailyAndWalletCaps(t *testing.T) {
	for _, tc := range []struct {
		name                                         string
		walletRoom, dailyRoom, wantTotal, wantDirect uint32
	}{
		{"full", 1000, 1000, 125, 75},
		{"wallet80", 80, 1000, 80, 30},
		{"wallet40", 40, 1000, 40, 0},
		{"daily80", 1000, 80, 80, 30},
		{"daily40", 1000, 40, 40, 0},
		{"both", 80, 60, 60, 10},
		{"no_daily_room", 1000, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, _ := teamMoneyFixture(t, 1)
			p, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			p.GameInfo.Money = game.MaxGameMoney - tc.walletRoom
			if err = store.Save(t.Context(), 1, p); err != nil {
				t.Fatal(err)
			}
			request := CompetitiveSettlementRequest{UIN: 1, Settlement: CompetitiveSettlement{
				Result: game.GameResultWin, MoneyReward: 125, PetRound: PetRoundSettlement{GameID: 800},
				MoneyAward: &persistence.MoneyAward{Bucket: "competitive", Day: "2026-11-24", DailyLimit: tc.dailyRoom, DirectRequested: 75},
			}}
			result, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{request})
			if err != nil {
				t.Fatal(err)
			}
			credit := result[1].MoneyCredit
			if credit == nil || credit.Awarded != tc.wantTotal || credit.DirectRequested != 75 || credit.DirectAwarded != tc.wantDirect {
				t.Fatal("incorrect attribution", credit)
			}
			if _, err = service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{request}); err != nil {
				t.Fatal(err)
			}
			receipt, found, err := service.MatchDirectMoneyReceipt(t.Context(), 1, 800)
			if err != nil || !found || receipt.Requested != 75 || receipt.Awarded != tc.wantDirect {
				t.Fatal("durable attribution", receipt, found, err)
			}
			after, _ := store.Load(t.Context(), 1)
			if after.GameInfo.Money != p.GameInfo.Money+tc.wantTotal {
				t.Fatal("replay credited again")
			}
			if _, found, err = service.MatchDirectMoneyReceipt(t.Context(), 1, 801); err != nil || found {
				t.Fatal("uncommitted event found", found, err)
			}
		})
	}
}

func TestAdventureDirectMoneyReceiptIsEntireTeamAuthorization(t *testing.T) {
	service, _, _ := teamMoneyFixture(t, 1)
	request := finalAdventure(1, 810, 100, 50000, 12000, false)
	request.Settlement.Reward.MoneyAward = teamMoney(4000, 2500)
	result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
	if err != nil {
		t.Fatal(err)
	}
	credit := result[1].MoneyCredit
	if credit == nil || credit.DirectRequested != 4000 || credit.DirectAwarded != 2500 {
		t.Fatal(credit)
	}
	receipt, found, err := service.MatchDirectMoneyReceipt(t.Context(), 1, 810)
	if err != nil || !found || receipt.Awarded != 2500 || receipt.Requested != 4000 {
		t.Fatal(receipt, found, err)
	}
}
