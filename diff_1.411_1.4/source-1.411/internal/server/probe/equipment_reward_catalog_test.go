package probe

import (
	"io"
	"path/filepath"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
)

// Exercise previously rewarded equipment against old installed descriptions.
// Both competitive points and adventure courage now use the unmodified base.
func TestInstalledShopEquipmentNoLongerAddsSettlementRewards(t *testing.T) {
	entries, err := itemcatalog.Load(filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"))
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries)), logWriter: io.Discard}
	for _, id := range []uint16{
		3658,
		3913,
		3931,
		3932,
		3937,
		3938,
		3939,
		3943,
		3947,
		3961,
		3993,
		3996,
		3997,
		4038,
		4039,
		4072,
		4077,
		4095,
		4096,
		4097,
		4100,
		4103,
		4105,
		4108,
		4123,
		4126,
		4127,
		4130,
		4136,
		4159,
		4175,
		4180,
		4181,
		4183,
		4184,
		4185,
		4186,
		4187,
		4196,
		4199,
		4204,
		4205,
		4214,
		4222,
		4223,
		4239,
		4254,
		4276,
		4277,
		4278,
		4280,
		4284,
		4288,
		4289,
		4304,
		4306,
		4307,
		4308,
		4319,
		4321,
		4323,
		4339,
		4340,
		4372,
		4404,
		4414,
		4415,
		4416,
		4425,
		4428,
		4429,
		4453,
		4484,
		4488,
		4492,
		4493,
		4494,
		4523,
		4535,
		4536,
		4538,
		4539,
		4548,
		4549,
		4552,
		4554,
		4557,
		4562,
		4563,
		4564,
		4577,
		4585,
		4592,
		4602,
		4629,
		4631,
		4635,
		4668,
		4698,
		4722,
		4724,
		12125,
		12138,
		12139,
		13028,
	} {
		profile := game.DefaultPlayerProfile()
		profile.Identity, profile.GameInfo.RoleID = 0, 7
		profile.Inventory = []game.ItemInfo{{ItemID: id, NumOfItem: 1,
			ItemStatus: game.ItemStatusActive, ItemRoleID: 7, AvailPeriod: game.LocalPermanentAvailablePeriod}}
		points := server.applyCompetitiveItemPointEffects(profile, 7, game.GameResultWin, 100)
		wantPoints := uint32(100)
		if !itemeffect.EquipmentRewardDisabled(uint32(id)) {
			t.Fatalf("reviewed equipment %d still permits rewards", id)
		}
		if points.FinalPoints != wantPoints {
			t.Fatalf("equipment %d: competitive %+v, want %d", id, points, wantPoints)
		}
		data := game.GameOverData{GameMode: game.SettlementGameModeAdventure,
			Results: []game.GameResultData{{PlayerID: profile.PlayerID, Result: game.GameResultWin,
				Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields()}}}
		server.applyAdventurePetCourageBonus(&data, []*connectionSession{{UIN: 1000001, Profile: profile, SelectedRoleID: 7}})
		wantCourage := uint32(100)
		wantCourage *= ordinaryAdventureCalendarBonus()
		if got := data.Results[0].TotalFieldScore(); got != wantCourage {
			definition, _ := server.itemEffectCatalog.Lookup(uint32(id))
			t.Fatalf("equipment %d (%s): displayed courage %d, want %d; definition %+v", id, definition.Name, got, wantCourage, definition)
		}
	}
}
