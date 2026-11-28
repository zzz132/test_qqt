package probe

import (
	"context"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func releaseCodexProbePet(t *testing.T, store *persistence.PlayerStore, uin, petTypeID uint32) {
	releaseCodexProbePetAt(t, store, uin, petTypeID, time.Now().AddDate(0, 0, -1))
}

func releaseCodexProbePetAt(t *testing.T, store *persistence.PlayerStore, uin, petTypeID uint32, at time.Time) {
	t.Helper()
	pet, err := store.GrantPet(context.Background(), uin, petTypeID, "图鉴测试")
	if err != nil {
		t.Fatal(err)
	}
	growCodexProbePet(t, store, uin, pet.PetID)
	if removed, err := store.DeletePetAt(context.Background(), uin, pet.PetID, at); err != nil || !removed {
		t.Fatalf("release = %v %v", removed, err)
	}
}

func TestPetCodexRewardsWithoutCarriedPetExcludeScenePointsAndKeepBaseCap(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = nil
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	releaseCodexProbePet(t, store, uin, 25909) // points/coins +5% each
	releaseCodexProbePet(t, store, uin, 25045) // points +1.5%
	srv := &Server{playerStore: store, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, CurrentGameID: 100, Profile: profile}
	effects, money, err := srv.competitiveSettlementRewardEffectsAtElapsed(session, competitiveSettlementCommit{
		Result: game.GameResultWin, Points: 1000, PointCap: 200, SceneExperience: 111, MoneyReward: 1000,
	}, 60_000, false)
	if err != nil {
		t.Fatal(err)
	}
	if effects.BaseAllowance != 200 || effects.CodexBasisPoints != 650 || effects.ScenePoints != 111 || effects.FinalPoints != srv.applyAccountRewardMultipliers(profile, 213) {
		t.Fatalf("capped codex reward/scene pickup = %+v", effects)
	}
	if money.CodexBasisPoints != 500 || money.FinalValue != 1050 {
		t.Fatalf("money codex = %+v", money)
	}
	// Another login has no equipped pet and still resolves durable activation.
	reloaded, err := store.Load(ctx, uin)
	if err != nil || reloaded.GameInfo.PetID != 0 {
		t.Fatalf("released profile = %+v %v", reloaded, err)
	}
	session.Profile = reloaded
	again, _, err := srv.applyCompetitiveSessionRewardEffects(session, game.GameResultWin, 200, 0)
	if err != nil || again.CodexBasisPoints != 650 {
		t.Fatalf("relogin codex = %+v %v", again, err)
	}
}

func TestPetCodexCourageAppearsInSettlementAndDoesNotRestorePigCourage(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_002
	profile := game.DefaultPlayerProfile()
	profile.Identity = 0
	profile.Inventory = nil
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	releaseCodexProbePet(t, store, uin, 25906) // courage +5%
	releaseCodexProbePet(t, store, uin, 25032) // courage +1.5%
	resources, err := loadServerStaticResources(Config{ClientRoot: filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"), Listeners: []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{playerStore: store, logWriter: io.Discard, itemEffectCatalog: resources.itemEffectCatalog, petCardItemByType: resources.petCardItemByType, petSkillItemByID: resources.petSkillItemByID}
	session := &connectionSession{UIN: uin, CurrentGameID: 100, Profile: profile}
	makeResult := func() game.GameOverData {
		data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{PlayerID: profile.PlayerID, Result: game.GameResultWin,
			Fields: (game.AdventureResultStatistics{KillScore: 200}).GameResultFields()}}}
		return data
	}
	data := makeResult()
	srv.applyAdventurePetCourageBonus(&data, []*connectionSession{session})
	if got, want := data.Results[0].TotalFieldScore(), srv.applyAdventureAccountRewardMultipliers(profile, 213, data.CodexAt); got != want {
		t.Fatalf("displayed courage = %d, want %d", got, want)
	}
	pigType := resources.petCardsByItem[ordinaryPigPetCardItemID].PetTypeID
	pig, err := store.GrantPet(ctx, uin, pigType, "普通小猪")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetPetActive(ctx, uin, pig.PetID, true); err != nil {
		t.Fatal(err)
	}
	session.Profile, err = store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	data = makeResult()
	srv.applyAdventurePetCourageBonus(&data, []*connectionSession{session})
	if data.Results[0].TotalFieldScore() != 0 {
		t.Fatal("account codex bypassed pig's courage veto")
	}
}

func TestPetCodexAllSixPagesFitNativePacketAndCarryActivatedTotals(t *testing.T) {
	snapshot := persistence.PetCodexDailySnapshot{ActivatedCount: 65, PointBPS: 4800, CourageBPS: 5050, MoneyBPS: 4300, IntimacyBPS: 910, MaterialBPS: 4600}
	entries := make([]persistence.PetCodexEntry, 0, 65)
	for _, pet := range petplan.AllCodex() {
		entries = append(entries, persistence.PetCodexEntry{CodexPet: pet, Acquired: true, Activated: true})
	}
	const uin uint32 = 1_000_001
	template := testLocalRoutedPacketWithPayload(t, game.ChatAcrossSectionCommand, 3, 0xffff, 1, uin, make([]byte, game.AcrossSectionChatHeaderSize))
	for page := 0; page < 6; page++ {
		content, err := formatPetCodexPage(entries, page, 2, snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(content, "宠物图鉴|2,"+strconv.Itoa(page)+",65,65,4800,5050,4300,910,4600|") {
			t.Fatalf("incorrect totals: %s", content)
		}
		packet, err := game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{SourceUIN: uin, Nickname: "系统", Content: content})
		if err != nil || len(packet) == 0 {
			t.Fatalf("page %d native packet: %v", page, err)
		}
	}
	for _, invalid := range []int{-1, 6, 65535} {
		if _, err := formatPetCodexPage(entries, invalid, 2, snapshot); err == nil {
			t.Fatalf("accepted page %d", invalid)
		}
	}
}

func growCodexProbePet(t *testing.T, store *persistence.PlayerStore, uin, petID uint32) {
	t.Helper()
	if err := store.SetInventoryItem(t.Context(), uin, game.NewPermanentItemInfo(26002, 1)); err != nil {
		t.Fatal(err)
	}
	pet, _, err := store.FeedPetFromInventory(t.Context(), uin, petID, 26002, petcatalog.FoodEffect{Experience: 3}, []uint32{0, 1, 2, 3})
	if err != nil || pet.PetLevel != petplan.CodexReleaseMinimumLevel {
		t.Fatalf("grow release fixture = %+v, %v", pet, err)
	}
}
