package persistence

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestIdentityBatchClearsPermanentAndTimedPurpleDiamond(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now()
	before := make(map[uint32]game.PlayerProfile)
	gift := WelcomeGiftCampaign{ID: "identity-batch", PurpleDiamondDuration: 30 * 24 * time.Hour}
	for _, uin := range []uint32{1000001, 1000002} {
		profile := game.DefaultPlayerProfile()
		profile.Nickname = "批量调整测试"
		profile.GameInfo.Money = 123
		profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(22, 3)}
		if uin == 1000001 {
			profile.Identity = uint32(game.IdentityPurpleDiamond)
		}
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
		if result, err := store.ClaimWelcomeGift(t.Context(), uin, gift, now); err != nil || !result.Claimed {
			t.Fatalf("seed timed diamond = %+v, %v", result, err)
		}
		before[uin], err = store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.ListAccountsPaginated(t.Context(), AccountListFilter{SearchTerm: "批量", PageSize: 1, Page: 2})
	if err != nil || len(list.Accounts) != 1 || list.Accounts[0].UIN != 1000002 || list.Accounts[0].Identity != uint32(game.IdentityPurpleDiamond) {
		t.Fatalf("timed identity list = %+v, %v", list, err)
	}
	batch := IdentityBatch{UINs: []uint32{1000001, 1000002}}
	if err := store.SetIdentities(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	for _, uin := range batch.UINs {
		profile, err := store.Load(t.Context(), uin)
		expected := before[uin]
		expected.Identity = 0
		expected.StaffRoleRevision++
		if err != nil || !reflect.DeepEqual(profile, expected) {
			t.Fatalf("unrelated profile changed for %d: %+v, %v", uin, profile, err)
		}
		identity, err := store.EffectiveIdentity(t.Context(), uin, profile.Identity, now.Add(time.Hour))
		if err != nil || identity != 0 {
			t.Fatalf("timed purple diamond survived for %d: %d, %v", uin, identity, err)
		}
		result, err := store.ClaimWelcomeGift(t.Context(), uin, gift, now.Add(time.Hour))
		if err != nil || result.Claimed {
			t.Fatalf("campaign could be reclaimed: %+v, %v", result, err)
		}
	}
	if err := store.SetIdentities(t.Context(), batch); err != nil {
		t.Fatalf("repeat adjustment failed: %v", err)
	}
	list, err = store.ListAccountsPaginated(t.Context(), AccountListFilter{SearchTerm: "100000", PageSize: 100})
	if err != nil || len(list.Accounts) != 2 {
		t.Fatalf("ordinary list = %+v, %v", list, err)
	}
	for _, account := range list.Accounts {
		if account.Identity != 0 {
			t.Fatalf("list still has purple diamond: %+v", account)
		}
	}
}

func TestIdentityBatchSupportsMixedSourcesAndAllTargets(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	before := make(map[uint32]game.PlayerProfile)
	revisions := make(map[uint32]uint64)
	var uins []uint32
	sources := game.ManagedIdentities()
	sources = append(sources, game.ManagedIdentityOption{Value: uint32(game.IdentityQQMember | game.IdentityPurpleDiamond)})
	for index, source := range sources {
		uin := uint32(1000001 + index)
		uins = append(uins, uin)
		profile := game.DefaultPlayerProfile()
		profile.Identity = source.Value
		profile.GameInfo.Money = 123
		profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(22, 3)}
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ClaimWelcomeGift(t.Context(), uin, WelcomeGiftCampaign{ID: "all-identities", PurpleDiamondDuration: 30 * 24 * time.Hour}, time.Now()); err != nil {
			t.Fatal(err)
		}
		before[uin], err = store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		revisions[uin] = before[uin].StaffRoleRevision
	}
	for _, target := range game.ManagedIdentities() {
		t.Run(target.Label, func(t *testing.T) {
			if target.Value&uint32(game.IdentityAntiCheatCaptain) != 0 {
				if err := store.SetIdentities(t.Context(), IdentityBatch{UINs: uins, Identity: target.Value}); !errors.Is(err, ErrInvalidIdentityBatch) {
					t.Fatalf("singleton captain batch must reject: %v", err)
				}
				return // individual assignment/transfer is covered in staff_policy_test
			}
			if err := store.SetIdentities(t.Context(), IdentityBatch{UINs: uins, Identity: target.Value}); err != nil {
				t.Fatal(err)
			}
			for _, uin := range uins {
				profile, err := store.Load(t.Context(), uin)
				expected := before[uin]
				expected.Identity = target.Value
				revisions[uin]++
				expected.StaffRoleRevision = revisions[uin]
				if err != nil || !reflect.DeepEqual(profile, expected) {
					t.Fatalf("identity adjustment changed unrelated state for %d: %+v, %v", uin, profile, err)
				}
				active, err := store.EffectiveIdentity(t.Context(), uin, 0, time.Now())
				if err != nil || active != target.Value {
					t.Fatalf("old timed identity survived: %d, %v", active, err)
				}
			}
		})
	}
}

func TestIdentityBatchRejectsInvalidTargetsAndRollsBack(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.Identity = uint32(game.IdentityPurpleDiamond)
	if err := store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimWelcomeGift(t.Context(), 1000001, WelcomeGiftCampaign{ID: "rollback", PurpleDiamondDuration: 30 * 24 * time.Hour}, time.Now()); err != nil {
		t.Fatal(err)
	}
	err = store.SetIdentities(t.Context(), IdentityBatch{UINs: []uint32{1000001, 1000099}, Identity: game.IdentityWithStaffPerks(uint32(game.IdentityNetAdmin))})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing account = %v", err)
	}
	first, _ := store.Load(t.Context(), 1000001)
	active, activeErr := store.EffectiveIdentity(t.Context(), 1000001, 0, time.Now())
	if first.Identity != uint32(game.IdentityPurpleDiamond) || activeErr != nil || active != uint32(game.IdentityPurpleDiamond) {
		t.Fatal("missing account caused partial adjustment")
	}
	for _, uins := range [][]uint32{nil, {0}, {1000001, 1000001}, make([]uint32, MaxIdentityBatchAccounts+1)} {
		if err := store.SetIdentities(t.Context(), IdentityBatch{UINs: uins}); !errors.Is(err, ErrInvalidIdentityBatch) {
			t.Fatalf("invalid batch %v = %v", uins, err)
		}
	}
	for _, target := range []uint32{1, uint32(game.IdentityQQMember), uint32(game.IdentityNetAdmin), 4294967295} {
		if err := store.SetIdentities(t.Context(), IdentityBatch{UINs: []uint32{1000001}, Identity: target}); !errors.Is(err, ErrInvalidIdentityBatch) {
			t.Fatalf("invalid identity %d = %v", target, err)
		}
	}
}

func TestAccountListDoesNotIncludeExpiredTimedPurpleDiamond(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Save(t.Context(), 1000001, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimWelcomeGift(t.Context(), 1000001, WelcomeGiftCampaign{ID: "expired", PurpleDiamondDuration: time.Hour}, time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	list, err := store.ListAccountsPaginated(t.Context(), AccountListFilter{})
	if err != nil || len(list.Accounts) != 1 || list.Accounts[0].Identity != 0 {
		t.Fatalf("expired identity list = %+v, %v", list, err)
	}
}
func TestAccountListFiltersEffectiveIdentityWithSearchAndPagination(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for index, option := range game.ManagedIdentities() {
		profile := game.DefaultPlayerProfile()
		profile.Nickname = "筛选用户"
		profile.Identity = option.Value
		if err := store.Save(t.Context(), uint32(1000001+index), profile); err != nil {
			t.Fatal(err)
		}
	}
	for index, at := range []time.Time{time.Now(), time.Now().Add(-2 * time.Hour)} {
		uin := uint32(1000001 + len(game.ManagedIdentities()) + index)
		profile := game.DefaultPlayerProfile()
		profile.Nickname = "筛选用户"
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ClaimWelcomeGift(t.Context(), uin, WelcomeGiftCampaign{ID: "filter", PurpleDiamondDuration: time.Hour}, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, option := range game.ManagedIdentities() {
		list, err := store.ListAccountsPaginated(t.Context(), AccountListFilter{SearchTerm: "筛选", Identity: &option.Value, Page: 1, PageSize: 1})
		count := 1
		if option.Value == 0 || option.Value == uint32(game.IdentityPurpleDiamond) {
			count = 2
		}
		if err != nil || list.TotalCount != count || list.TotalPages != count || len(list.Accounts) != 1 || list.Accounts[0].Identity != option.Value {
			t.Fatalf("filter %s = %+v, %v", option.Label, list, err)
		}
		if count == 2 {
			list, err = store.ListAccountsPaginated(t.Context(), AccountListFilter{SearchTerm: "筛选", Identity: &option.Value, Page: 2, PageSize: 1})
			if err != nil || len(list.Accounts) != 1 || list.Accounts[0].Identity != option.Value {
				t.Fatalf("filter page two = %+v, %v", list, err)
			}
		}
	}
}
