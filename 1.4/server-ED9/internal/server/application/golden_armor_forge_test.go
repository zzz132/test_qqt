package application

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/craftcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGoldenArmorTimedForgePersistsAllEightItems(t *testing.T) {
	root := t.TempDir()
	config, err := os.ReadFile(filepath.Join("..", "..", "..", "assets", "client-config", "avatarforge.ini"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(root, "config"), 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "config", "avatarforge.ini"), config, 0644); err != nil {
		t.Fatal(err)
	}
	catalog, err := craftcatalog.LoadForge(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint16{32996, 32997, 34000, 34001} {
		if _, ok := catalog.Items[id]; ok {
			t.Fatalf("item %d is excluded by user choice", id)
		}
	}
	path := filepath.Join(root, "forge.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[uint32]game.ItemInfo{}
	for _, id := range []uint16{32990, 32991, 32992, 32993, 32994, 32995, 32998, 32999} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			class := craftcatalog.ForgeWing
			if id < 32992 {
				class = craftcatalog.ForgeCap
			} else if id < 32994 {
				class = craftcatalog.ForgeBody
			} else if id >= 32998 {
				class = craftcatalog.ForgeBomb
			}
			if item, ok := catalog.Items[id]; !ok || item.Class != class {
				t.Fatalf("item %d forge registration: %+v", id, item)
			}
			uin := uint32(1000001) + uint32(id-32990)
			original := game.ItemInfo{ItemID: id, NumOfItem: 1, BuyTime: uint32(time.Now().Unix() - 60), AvailPeriod: 30 * 24 * 60 * 60}
			seed := game.DefaultPlayerProfile()
			seed.Inventory = []game.ItemInfo{original, game.NewPermanentItemInfo(20065, 1)}
			if err := store.Save(t.Context(), uin, seed); err != nil {
				t.Fatal(err)
			}
			entropy := make([]byte, 8)
			binary.LittleEndian.PutUint64(entropy, 2*248+247)
			result, err := service.ForgeAvatar(t.Context(), uin, catalog, craftcatalog.ForgeApply, id, 20065, bytes.NewReader(entropy))
			if err != nil {
				t.Fatal(err)
			}
			form := catalog.Effects[result.Item.ItemEffect]
			if !result.Plan.Succeeded || form.Class != class || form.Level != 5 || result.RemainingMaterial != 0 {
				t.Fatalf("unexpected forge %+v", result)
			}
			want := original
			want.ItemEffect = result.Item.ItemEffect
			want.ItemColor = result.Item.ItemColor
			if want != result.Item {
				t.Fatalf("forge mutated rental ownership: got %+v want %+v", result.Item, want)
			}
			expected[uin] = want
		})
	}
	if len(expected) != 8 {
		t.Fatalf("only %d completed", len(expected))
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for uin, want := range expected {
		profile, err := reopened.Load(t.Context(), uin)
		if err != nil || len(profile.Inventory) != 1 || profile.Inventory[0] != want {
			t.Fatalf("reopen %d: %+v %v", uin, profile.Inventory, err)
		}
	}
}
