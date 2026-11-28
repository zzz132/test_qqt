package application

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/craftcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Exercise the same catalog and transactional use case as the forge command,
// without a live client, external database, or probabilistic assertions.
func TestAuthoredBubblesForgeWithExistingCrystalsAndPersist(t *testing.T) {
	config, err := os.ReadFile(filepath.Join("..", "..", "..", "assets", "client-config", "avatarforge.ini"))
	if err != nil {
		t.Fatal(err)
	}
	clientRoot := t.TempDir()
	if err := os.Mkdir(filepath.Join(clientRoot, "config"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clientRoot, "config", "avatarforge.ini"), config, 0644); err != nil {
		t.Fatal(err)
	}
	catalog, err := craftcatalog.LoadForge(clientRoot)
	if err != nil {
		t.Fatal(err)
	}

	crystals := []struct {
		id          uint16
		level       byte
		color       byte
		weightRolls int
	}{
		{20051, 1, 2, 2},
		{20052, 2, 3, 1},
		{20053, 2, 2, 2},
		{20054, 3, 2, 1},
		{20055, 3, 3, 2},
		{20056, 4, 2, 1},
		{20057, 5, 5, 0},
		{20065, 5, 40, 1},
	}
	for _, bubbleID := range []uint16{32002, 32003, 32004, 32008, 32010, 32013, 32998, 32999, 34002, 34005} {
		t.Run(fmt.Sprint(bubbleID), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "forge.sqlite")
			store, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			service, err := NewPlayerService(store, nil)
			if err != nil {
				t.Fatal(err)
			}
			wantItems := make(map[uint32]game.ItemInfo)
			for index, crystal := range crystals {
				t.Run(fmt.Sprint(crystal.id), func(t *testing.T) {
					uin := uint32(1000001 + index)
					seed := game.DefaultPlayerProfile()
					seed.Inventory = []game.ItemInfo{
						game.NewPermanentItemInfo(bubbleID, 1),
						game.NewPermanentItemInfo(crystal.id, 1),
					}
					if err := store.Save(t.Context(), uin, seed); err != nil {
						t.Fatal(err)
					}
					// Select the first weighted ordinary outcomes and avoid black.
					// The rainbow crystal instead selects the final rainbow bucket.
					entropy := []byte{0}
					entropy = append(entropy, make([]byte, 8*crystal.weightRolls)...)
					entropy = append(entropy, 0x0f, 0x27) // 9999 basis points
					if crystal.id == 20065 {
						entropy = make([]byte, 8)
						binary.LittleEndian.PutUint64(entropy, 2*248+247)
					}
					result, err := service.ForgeAvatar(t.Context(), uin, catalog, craftcatalog.ForgeApply, bubbleID, crystal.id, bytes.NewReader(entropy))
					if err != nil {
						t.Fatal(err)
					}
					form := catalog.Effects[result.Item.ItemEffect]
					if !result.Plan.Succeeded || result.Plan.MaterialQuantity != 1 || result.RemainingMaterial != 0 ||
						result.Item.ItemID != bubbleID || result.Item.NumOfItem != 1 ||
						form.Class != craftcatalog.ForgeBomb || form.Level != crystal.level || result.Item.ItemColor != crystal.color {
						t.Fatalf("forge result = %+v, effect = %+v", result, form)
					}
					if len(result.Profile.Inventory) != 1 || result.Profile.Inventory[0] != result.Item {
						t.Fatalf("client-facing inventory did not remove exactly one crystal: %+v", result.Profile.Inventory)
					}
					wantItems[uin] = result.Item

					// Exhausted materials reject the request without changing the
					// already forged bubble or any other inventory entry.
					_, err = service.ForgeAvatar(t.Context(), uin, catalog, craftcatalog.ForgeApply, bubbleID, crystal.id, bytes.NewReader(entropy))
					if !errors.Is(err, persistence.ErrAvatarForgeMaterialMissing) {
						t.Fatalf("exhausted material error = %v", err)
					}
					profile, err := store.Load(t.Context(), uin)
					if err != nil || !reflect.DeepEqual(profile.Inventory, result.Profile.Inventory) {
						t.Fatalf("rejection mutated inventory: %+v, %v", profile.Inventory, err)
					}

					if crystal.id != 20065 {
						if err := store.SetInventoryItem(t.Context(), uin, game.NewPermanentItemInfo(crystal.id, 1)); err != nil {
							t.Fatal(err)
						}
						// The existing seven crystals consume one even when their
						// 50% success roll fails; both appearance axes must survive.
						failed, err := service.ForgeAvatar(t.Context(), uin, catalog, craftcatalog.ForgeApply, bubbleID, crystal.id, bytes.NewReader([]byte{50}))
						if err != nil || failed.Plan.Succeeded || failed.Plan.MaterialQuantity != 1 || failed.RemainingMaterial != 0 || failed.Item != result.Item {
							t.Fatalf("chance failure = %+v, %v", failed, err)
						}
						if !reflect.DeepEqual(failed.Profile.Inventory, result.Profile.Inventory) {
							t.Fatalf("chance failure inventory = %+v", failed.Profile.Inventory)
						}
					}
				})
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			for uin, want := range wantItems {
				profile, err := reopened.Load(t.Context(), uin)
				if err != nil || len(profile.Inventory) != 1 || profile.Inventory[0] != want {
					t.Fatalf("reopened account %d: inventory = %+v, want %+v; %v", uin, profile.Inventory, want, err)
				}
			}
		})
	}
}
