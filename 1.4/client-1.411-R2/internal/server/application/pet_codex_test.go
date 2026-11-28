package application

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/petcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestPetCodexMaterialAwardFlowsThroughRoomSettlementWithoutCarriedPet(t *testing.T) {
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
	const uin uint32 = 1_000_050
	const material uint16 = 21001
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(material, 1)}
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	pet, err := service.GrantPet(ctx, uin, 25912, "寒光马")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetInventoryItem(ctx, uin, game.NewPermanentItemInfo(26002, 1)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.FeedPetFromInventory(ctx, uin, pet.PetID, 26002, petcatalog.FoodEffect{Experience: 3}, []uint32{0, 1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if removed, err := store.DeletePetAt(ctx, uin, pet.PetID, time.Now().AddDate(0, 0, -1)); err != nil || !removed {
		t.Fatalf("release = %v, %v", removed, err)
	}
	var result SettlementResult
	for event := uint32(1); event <= 40; event++ {
		request := []AdventureSettlementRequest{{UIN: uin, Settlement: AdventureSettlement{
			Result: game.GameResultWin, CollectedItems: map[uint32]uint32{uint32(material): 1},
			PetRound: PetRoundSettlement{GameID: event, RewardEventID: event, CodexMaterials: map[uint32]uint32{uint32(material): 1}},
		}}}
		results, err := service.ApplyAdventureSettlements(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		result = results[uin]
		if _, err := service.ApplyAdventureSettlements(ctx, request); err != nil {
			t.Fatal(err)
		}
	}
	if result.Profile.GameInfo.PetID != 0 {
		t.Fatal("released pet is still carried")
	}
	if len(result.Profile.Inventory) != 1 || result.Profile.Inventory[0].NumOfItem != 42 {
		t.Fatalf("returned committed inventory lacks the atomic codex bonus: %+v", result.Profile.Inventory)
	}
}
