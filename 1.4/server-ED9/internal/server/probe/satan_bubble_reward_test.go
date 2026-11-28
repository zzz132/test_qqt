package probe

import (
	"io"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
)

func TestSatanBubbleUsesShopEquipmentPointBonus(t *testing.T) {
	entries, err := itemcatalog.Load(filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range authoreditems.List() {
		entries = append(entries, itemcatalog.Entry{ID: item.ID, Name: item.Name, Description: item.Description, RegistryCategory: item.Category})
	}
	server := &Server{itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries)), logWriter: io.Discard}
	definition, ok := server.itemEffectCatalog.Lookup(32010)
	if !ok || definition.Source != itemeffect.SourceEquipment || len(definition.Rules) != 1 || definition.Rules[0].Kind != itemeffect.KindPointsPercent || definition.Rules[0].Percent != 5 {
		t.Fatal("Satan bonus was not registered", definition)
	}
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	for _, tc := range []struct {
		name         string
		id           uint16
		status, role byte
		expired      bool
		want         uint32
	}{
		{"satan equipped", 32010, game.ItemStatusActive, 7, false, 105},
		{"shop five-leaf without bonus", 3913, game.ItemStatusActive, 7, false, 100},
		{"satan unequipped", 32010, 0, 7, false, 100},
		{"other role", 32010, game.ItemStatusActive, 8, false, 100},
		{"collected", 32010, game.ItemStatusCollected, 7, false, 100},
		{"expired", 32010, game.ItemStatusActive, 7, true, 100},
		{"background unchanged", 32011, game.ItemStatusActive, 7, false, 100},
		{"namecard unchanged", 32012, game.ItemStatusActive, 7, false, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := game.NewPermanentItemInfo(tc.id, 1)
			item.ItemStatus = tc.status
			item.ItemRoleID = tc.role
			if tc.expired {
				item.BuyTime = uint32(time.Now().Add(-48 * time.Hour).Unix())
				item.AvailPeriod = 86400
			}
			profile.Inventory = []game.ItemInfo{item}
			got := server.applyCompetitiveItemPointEffects(profile, 7, game.GameResultWin, 100)
			if got.FinalPoints != tc.want {
				t.Fatalf("got %+v want %d", got, tc.want)
			}
			if got := server.equipmentRewardPercent(profile, 7, itemeffect.KindCouragePercent, itemeffect.TriggerAdventureSettlement); got != 0 {
				t.Fatal("point bonus leaked into adventure courage", got)
			}
		})
	}
	// The authoritative current settlement formula must consume the same 5%,
	// while leaving scene pickups and the shared daily base cap unchanged.
	item := game.NewPermanentItemInfo(32010, 1)
	item.ItemStatus = game.ItemStatusActive
	item.ItemRoleID = 7
	profile.GameInfo.RoleID = 7
	profile.Inventory = []game.ItemInfo{item, item}
	session := &connectionSession{UIN: 1, Profile: profile, CurrentGameID: 77}
	settlement := competitiveSettlementCommit{CodexAt: workbookTestTime(8), Result: game.GameResultWin, Points: 100, SceneExperience: 10, PointCap: 300, WorkbookExperience: &workbookExperiencePolicy{GlobalNumerator: 200, Humans: 2}}
	got, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, 60000, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.EquipmentPercent != 5 {
		t.Fatal("duplicate equipment projection stacked", got)
	}
	with := finishWorkbookExperience(got, 0)
	session.Profile.Inventory = nil
	without, _, err := server.competitiveSettlementRewardEffectsAtElapsed(session, settlement, 60000, true)
	if err != nil {
		t.Fatal(err)
	}
	if with != finishWorkbookExperience(without, 0)+5 {
		t.Fatalf("settlement did not apply exactly 5%% of 100: with=%d without=%d", with, finishWorkbookExperience(without, 0))
	}
}
