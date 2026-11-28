package application

import (
	"context"
	"errors"
	"path/filepath"
	"qqtang/internal/game/petcatalog"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestRoomSettlementsKeepDuplicatePetCardsWithoutMoney(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin = uint32(1_000_001)
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 0
	if _, err := service.LoadOrCreate(ctx, uin, seed); err != nil {
		t.Fatal(err)
	}
	competitive, err := service.ApplyCompetitiveSettlements(ctx, []CompetitiveSettlementRequest{{
		UIN: uin, Settlement: CompetitiveSettlement{
			PetRound: PetRoundSettlement{GameID: 42, RewardEventID: 42},
			Result:   game.GameResultWin, CollectedItems: map[uint32]uint32{28047: 2},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	profile := competitive[uin].Profile
	if profile.GameInfo.Money != 0 || len(profile.Inventory) != 1 || profile.Inventory[0].ItemID != 28047 || profile.Inventory[0].NumOfItem != 2 {
		t.Fatalf("competitive returned incorrect committed profile: %+v", profile)
	}
	if _, err := service.GrantPet(ctx, uin, 25006, "光明火精灵"); err != nil {
		t.Fatal(err)
	}
	adventure, err := service.ApplyAdventureSettlements(ctx, []AdventureSettlementRequest{{
		UIN: uin, Settlement: AdventureSettlement{
			PetRound: PetRoundSettlement{GameID: 43, RewardEventID: 43},
			Result:   game.GameResultWin, CollectedItems: map[uint32]uint32{28017: 1},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	profile = adventure[uin].Profile
	if profile.GameInfo.Money != 0 || len(profile.Inventory) != 2 || profile.Inventory[0].ItemID != 28017 || profile.Inventory[0].NumOfItem != 1 || profile.Inventory[1].ItemID != 28047 || profile.Inventory[1].NumOfItem != 2 {
		t.Fatalf("adventure returned incorrect committed profile: %+v", profile)
	}
}

func TestAlreadyOwnedPetCardRequiresInventorySlot(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin = uint32(1_000_001)
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 0
	for id := uint16(1); id <= game.MaxInventoryKindCount; id++ {
		seed.Inventory = append(seed.Inventory, game.NewPermanentItemInfo(id, 1))
	}
	if _, err := service.LoadOrCreate(ctx, uin, seed); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GrantPet(ctx, uin, 25909, "圣诞老人"); err != nil {
		t.Fatal(err)
	}
	_, err = service.ApplyAdventureSettlements(ctx, []AdventureSettlementRequest{{UIN: uin, Settlement: AdventureSettlement{
		PetRound: PetRoundSettlement{GameID: 51, RewardEventID: 51}, Result: game.GameResultWin,
		CollectedItems: map[uint32]uint32{28047: 1},
	}}})
	if err == nil {
		t.Fatal("full inventory accepted a new card kind")
	}
	profile, err := service.Load(ctx, uin)
	if err != nil || len(profile.Inventory) != game.MaxInventoryKindCount || profile.GameInfo.Money != 0 {
		t.Fatalf("failed settlement changed inventory or balance: %+v err=%v", profile, err)
	}
}

func TestPetCardsUseOrdinarySettlementWithoutConversionEvent(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin = uint32(1_000_001)
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 0
	if _, err := service.LoadOrCreate(ctx, uin, seed); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyCompetitiveSettlements(ctx, []CompetitiveSettlementRequest{{UIN: uin, Settlement: CompetitiveSettlement{
		Result: game.GameResultWin, CollectedItems: map[uint32]uint32{28047: 2},
	}}}); err != nil {
		t.Fatalf("ordinary card inventory settlement rejected: %v", err)
	}
	profile, err := service.Load(ctx, uin)
	if err != nil || profile.GameInfo.Money != 0 || len(profile.Inventory) != 1 || profile.Inventory[0].NumOfItem != 2 {
		t.Fatalf("ordinary settlement failed to keep cards: %+v err=%v", profile, err)
	}
}

func TestDuplicatePetCardSettlementEventReplayReturnsCommittedSnapshot(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin = uint32(1_000_001)
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 0
	if _, err := service.LoadOrCreate(ctx, uin, seed); err != nil {
		t.Fatal(err)
	}
	request := []CompetitiveSettlementRequest{{UIN: uin, Settlement: CompetitiveSettlement{
		PetRound: PetRoundSettlement{GameID: 72, RewardEventID: 72}, Result: game.GameResultWin,
		Points: 25, CollectedItems: map[uint32]uint32{28047: 2},
	}}}
	first, err := service.ApplyCompetitiveSettlements(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := service.ApplyCompetitiveSettlements(ctx, request)
	if err != nil {
		t.Fatalf("replay should return committed snapshot: %v", err)
	}
	actual := replayed[uin].Profile
	initial := first[uin].Profile
	if actual.GameInfo.Money != 0 || actual.GameInfo.Money != initial.GameInfo.Money ||
		actual.GameInfo.Point != initial.GameInfo.Point || actual.GameInfo.WinNum != initial.GameInfo.WinNum ||
		len(actual.Inventory) != 1 || actual.Inventory[0].NumOfItem != 2 {
		t.Fatalf("event replay mutated committed match: first=%+v replay=%+v", initial, actual)
	}
	if replayed[uin].Progression != (game.ProgressionChange{}) {
		t.Fatalf("replay returned unapplied progression: %+v", replayed[uin].Progression)
	}
}

func TestOwnedSAndAPetCardAdoptionRejectsWithoutConsumingCardOrMoney(t *testing.T) {
	for _, link := range []petcatalog.CardLink{
		{ItemID: 28057, PetTypeID: 25057, Name: "独角兽"},
		{ItemID: 28017, PetTypeID: 25006, Name: "光明火精灵"},
	} {
		t.Run(link.Name, func(t *testing.T) {
			ctx := context.Background()
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			service, err := NewPlayerService(store, nil)
			if err != nil {
				t.Fatal(err)
			}
			const uin = uint32(1_000_001)
			seed := game.DefaultPlayerProfile()
			seed.GameInfo.Money = 1234
			seed.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(uint16(link.ItemID), 3)}
			if _, err := service.LoadOrCreate(ctx, uin, seed); err != nil {
				t.Fatal(err)
			}
			if _, err := service.GrantPet(ctx, uin, link.PetTypeID, link.Name); err != nil {
				t.Fatal(err)
			}
			if _, err := service.AdoptPetFromCard(ctx, uin, link); !errors.Is(err, persistence.ErrPetAlreadyOwned) {
				t.Fatalf("duplicate adoption error: %v", err)
			}
			profile, err := service.Load(ctx, uin)
			if err != nil || profile.GameInfo.Money != 1234 || len(profile.Inventory) != 1 || profile.Inventory[0].NumOfItem != 3 {
				t.Fatalf("duplicate adoption consumed cards or awarded money: %+v err=%v", profile, err)
			}
		})
	}
}
