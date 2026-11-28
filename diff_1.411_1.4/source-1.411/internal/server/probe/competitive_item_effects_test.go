package probe

import (
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
)

func TestCompetitivePointEffectsRequireEquippedMatchingRole(t *testing.T) {
	entries := []itemcatalog.Entry{
		{ID: 121, Name: "VIP卡", Description: "获胜奖励积分加倍。"},
		{ID: 32010, Name: "撒旦之链", Categories: []string{"bomb"}, Description: "携带此道具，所获积分增加5%。"},
		{ID: 3931, Name: "太阳之光", Categories: []string{"thadorn"}, Description: "携带此道具，所获积分增加1%。"},
		{ID: 3932, Name: "月亮之光", Categories: []string{"thadorn"}, Description: "携带此道具，所获积分增加7%。"},
	}
	server := &Server{itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries))}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{
		{ItemID: 121, NumOfItem: 1, AvailPeriod: game.LocalPermanentAvailablePeriod},
		{ItemID: 32010, NumOfItem: 1, AvailPeriod: game.LocalPermanentAvailablePeriod, ItemStatus: 1, ItemRoleID: 7},
		{ItemID: 3931, NumOfItem: 1, AvailPeriod: game.LocalPermanentAvailablePeriod, ItemStatus: 1, ItemRoleID: 8},
		{ItemID: 3932, NumOfItem: 1, AvailPeriod: game.LocalPermanentAvailablePeriod, ItemStatus: 1},
	}
	got := server.applyCompetitiveItemPointEffects(profile, 7, game.GameResultWin, 100)
	if got.EquipmentPercent != 5 || got.WinMultiplier != 2 || got.FinalPoints != 210 {
		t.Fatalf("point effects = %+v", got)
	}
	draw := server.applyCompetitiveItemPointEffects(profile, 7, game.GameResultDraw, 100)
	if draw.FinalPoints != 105 || draw.WinMultiplier != 1 {
		t.Fatalf("draw effects = %+v", draw)
	}
}

func TestExpiredCosmeticStopsOnlinePointBonus(t *testing.T) {
	entries := []itemcatalog.Entry{{ID: 32010, Name: "撒旦之链", Categories: []string{"bomb"}, Description: "携带此道具，所获积分增加5%。"}}
	server := &Server{itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries))}
	now := time.Now()
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{{
		ItemID: 32010, NumOfItem: 1, ItemStatus: game.ItemStatusActive, ItemRoleID: 7,
		BuyTime: uint32(now.Add(-48 * time.Hour).Unix()), AvailPeriod: 24 * 60 * 60,
	}}
	got := server.applyCompetitiveItemPointEffects(profile, 7, game.GameResultWin, 100)
	if got.EquipmentPercent != 0 || got.FinalPoints != 100 {
		t.Fatalf("expired item still awarded points: %+v", got)
	}
	profile.Inventory[0].ItemID = vipCardItemID
	if profileOwnsActiveItemAt(profile, vipCardItemID, now) {
		t.Fatal("expired VIP card remained active in online session")
	}
}

func TestPetRewardBonusesCoverAuthoritativeCurrencies(t *testing.T) {
	entries := []itemcatalog.Entry{
		{ID: 27001, Kind: "pet-skill-book", Description: "增加所获得的糖币5%。"},
		{ID: 27011, Kind: "pet-skill-book", Description: "增加所获得的勇气3%。"},
		{ID: 27041, Kind: "pet-skill-book", Description: "增加所获得的材料2%。"},
		{ID: 27071, Kind: "pet-skill-book", Description: "有100%的概率使得获得的材料翻倍。"},
	}
	server := &Server{itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries))}
	if percent, chance := server.petRewardBonuses([]uint16{27001}, "糖币"); percent != 5 || chance != 0 {
		t.Fatalf("money bonuses = %d/%d", percent, chance)
	}
	if percent, chance := server.petRewardBonuses([]uint16{27011}, "勇气"); percent != 3 || chance != 0 {
		t.Fatalf("courage bonuses = %d/%d", percent, chance)
	}
	if percent, chance := server.petRewardBonuses([]uint16{27041, 27071}, "材料"); percent != 2 || chance != 100 {
		t.Fatalf("material bonuses = %d/%d", percent, chance)
	}
	effects := server.applyPetRewardEffects(&connectionSession{UIN: 1, CurrentGameID: 2}, []uint16{27041, 27071}, 3, "材料", 100, 30067)
	if effects.FinalValue != 202 || !effects.DoubleApplied {
		t.Fatalf("material reward effects = %+v", effects)
	}
}

func TestPetPlanOverridesCardTalentAndKeepsLightAndShineSeparate(t *testing.T) {
	server := &Server{petCardItemByType: map[uint32]uint16{
		25909: 28047,
		25904: 28052,
	}}
	if percent, chance := server.petRewardBonusesForType(25909, []uint16{28047}, "糖币"); percent != 0 || chance != 10 {
		t.Fatalf("Santa sugar plan = %d/%d, want 0/10", percent, chance)
	}
	if percent, chance := server.petRewardBonusesForType(25904, []uint16{28052}, "材料"); percent != 0 || chance != 10 {
		t.Fatalf("Dolphin material settlement = %d/%d, want 0/10", percent, chance)
	}
	if percent, chance := server.petRewardBonusesForType(25904, []uint16{28052}, "勇气"); percent != 10 || chance != 10 {
		t.Fatalf("Dolphin courage plan = %d/%d, want 10/10", percent, chance)
	}
	if percent, chance := server.petRewardBonusesForType(25912, []uint16{28048}, "材料"); percent != 0 || chance != 7 {
		t.Fatalf("A-grade horse material plan = %d/%d, want 0/7", percent, chance)
	}
	if percent, chance := server.petRewardBonusesForType(25057, []uint16{28057}, "材料"); percent != 0 || chance != 10 {
		t.Fatalf("S-grade unicorn material plan = %d/%d, want 0/10", percent, chance)
	}
	doubled := 0
	for gameID := uint32(1); gameID <= 10000; gameID++ {
		effects := server.applyPetRewardEffectsForType(&connectionSession{UIN: 1, CurrentGameID: gameID}, []uint16{28052}, 7, 25904, "材料", 3, 30067)
		want := uint32(3)
		if effects.DoubleApplied {
			doubled++
			want = 6
		}
		if effects.DoubleChance != 10 || effects.FinalValue != want {
			t.Fatalf("Dolphin material reward effects = %+v", effects)
		}
	}
	if doubled < 800 || doubled > 1200 {
		t.Fatalf("Dolphin doubled %d/10000 fixed sample rounds, expected about 10%%", doubled)
	}
}

func TestHellfireDragonThreeReviewedTalentsReachSettlement(t *testing.T) {
	server := &Server{petCardItemByType: map[uint32]uint16{25914: 28079}}
	for _, target := range []string{"糖币", "勇气", "积分"} {
		wantPercent := int32(0)
		wantBase := uint32(1000)
		wantChance := uint32(10)
		if target == "勇气" {
			wantPercent = 10
			wantBase = 1100
		}
		if target == "积分" {
			wantChance = 0
		}
		doubled := 0
		for gameID := uint32(1); gameID <= 10000; gameID++ {
			effect := server.applyPetRewardEffectsForType(&connectionSession{UIN: 1, CurrentGameID: gameID}, []uint16{28079}, 7, 25914, target, 1000, 30077)
			want := wantBase
			if effect.DoubleApplied {
				doubled++
				want += 1000
			}
			if effect.Percent != wantPercent || effect.DoubleChance != wantChance || effect.FinalValue != want {
				t.Fatalf("%s settlement = %+v", target, effect)
			}
		}
		if wantChance == 0 && doubled != 0 {
			t.Fatalf("removed %s shine triggered %d times", target, doubled)
		}
		if wantChance != 0 && (doubled < 800 || doubled > 1200) {
			t.Fatalf("%s shines %d/10000, expected 10%%", target, doubled)
		}
	}
}

func TestOrdinaryPigAlwaysSuppressesCourage(t *testing.T) {
	entries := []itemcatalog.Entry{
		{ID: 28007, Name: "普通的小猪", Kind: "pet-card", Description: "具有天赋：勇气之光-100%。"},
		{ID: 27011, Name: "勇气加加1级", Kind: "pet-skill-book", Description: "增加所获得的勇气3%。"},
		{ID: 27081, Name: "勇气多多1级", Kind: "pet-skill-book", Description: "有100%的概率使得获得的勇气翻倍。"},
	}
	server := &Server{itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries))}
	itemIDs := []uint16{ordinaryPigPetCardItemID, 27011, 27081}
	if percent, chance := server.petRewardBonuses(itemIDs, "勇气"); percent != -100 || chance != 0 {
		t.Fatalf("ordinary pig courage bonuses = %d/%d, want -100/0", percent, chance)
	}
	effects := server.applyPetRewardEffects(&connectionSession{UIN: 1, CurrentGameID: 2}, itemIDs, 7, "勇气", 500, 0)
	if effects.FinalValue != 0 || effects.DoubleApplied {
		t.Fatalf("ordinary pig courage effects = %+v", effects)
	}
	// Settlement passes the carried model's real type rather than the wrapper's
	// zero type. Keep the original pig distinct from the newer BOSS-card plan.
	effects = server.applyPetRewardEffectsForType(&connectionSession{UIN: 1, CurrentGameID: 2}, itemIDs, 7, 25106, "勇气", 500, 0)
	if effects.FinalValue != 0 || effects.DoubleApplied {
		t.Fatalf("carried ordinary pig courage effects = %+v", effects)
	}
	if percent, chance := server.petRewardBonuses(itemIDs, "材料"); percent != 0 || chance != 0 {
		t.Fatalf("ordinary pig unexpectedly suppressed materials = %d/%d", percent, chance)
	}
}

func TestKickProtectionRequiresOwnedCardNotPurpleIdentity(t *testing.T) {
	server := &Server{}
	profile := game.DefaultPlayerProfile()
	if server.profileHasKickProtection(profile) {
		t.Fatal("ordinary profile unexpectedly protected")
	}
	profile.Identity = uint32(game.IdentityPurpleDiamond)
	if server.profileHasKickProtection(profile) {
		t.Fatal("purple-diamond identity alone must not protect against room kicks")
	}
	profile.Identity = 0
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(antiKickCardItemID, 1)}
	if !server.profileHasKickProtection(profile) {
		t.Fatal("anti-kick card not protected")
	}
}

func TestCompetitivePetPointsCombineInnateAndLearnedRules(t *testing.T) {
	entries := []itemcatalog.Entry{
		{ID: 28008, Name: "布鲁斯", Kind: "pet-card", Description: "具有天赋：积分之光5%。"},
		{ID: 27021, Name: "积分加加1级", Kind: "pet-skill-book", Description: "增加所获得的积分3%。"},
		{ID: 27051, Name: "积分多多1级", Kind: "pet-skill-book", Description: "有3%的概率使得获得的积分翻倍。"},
	}
	server := &Server{itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries))}
	percent, chance := server.competitivePetPointBonuses([]uint16{28008, 27021, 27051})
	if percent != 8 || chance != 3 {
		t.Fatalf("pet point bonuses = %d%%/%d%%", percent, chance)
	}
}
