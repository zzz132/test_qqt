package probe

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
)

func TestCupidInstalledTextAndOwnedPetProjection(t *testing.T) {
	root := os.Getenv("CUPID_CLIENT_ROOT")
	if root == "" {
		t.Skip("CUPID_CLIENT_ROOT is not set")
	}
	catalog, err := petcatalog.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	wantDescription := "BOSS地图掉落宠物卡。具有天赋：亲密闪耀7%，积分闪耀7%，积分之光7%。"
	byID := make(map[uint32]petcatalog.CardLink)
	for _, link := range catalog.CardLinks {
		byID[link.ItemID] = link
	}
	cupid := byID[28034]
	if cupid.PetTypeID != 25023 || cupid.Description != wantDescription || !reflect.DeepEqual(cupid.InnateSkills, []byte{9, 34, 31}) {
		t.Fatalf("Cupid text/skill mapping mismatch: %+v", cupid)
	}
	if moonRabbit := byID[28053]; !reflect.DeepEqual(moonRabbit.InnateSkills, []byte{9, 34, 41}) {
		t.Fatalf("Unrelated pet talents changed: %+v", moonRabbit)
	}
	server := &Server{petInnateSkillsByType: map[uint32][]byte{25023: cupid.InnateSkills}}
	owned := game.PetInfo{PetID: 27, PetTypeID: 25023, Skills: []byte{9, 34, 41, 111}}
	want := []byte{9, 34, 31, 111}
	projected := server.projectPetForClient(owned)
	if !reflect.DeepEqual(projected.Skills, want) || !reflect.DeepEqual(server.projectPetForClient(projected).Skills, want) {
		t.Fatalf("Existing Cupid retains stale innate skills: %+v", projected)
	}
	if !reflect.DeepEqual(owned.Skills, []byte{9, 34, 41, 111}) {
		t.Fatal("Projection modified persisted/learned skills")
	}
	version, items, err := itemcatalog.LoadItemRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	_, commodities, err := itemcatalog.LoadCommodityRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := shopcatalog.ValidateCommodityINI(filepath.Join(root, "config", "Commodity.ini"), version, items, commodities, 0); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range commodities {
		if entry.CommodityID == 28034 {
			found = true
			if entry.Description != wantDescription {
				t.Fatalf("Stale shop description: %s", entry.Description)
			}
		}
	}
	if !found {
		t.Fatal("Cupid is missing from the commodity registry")
	}
}
