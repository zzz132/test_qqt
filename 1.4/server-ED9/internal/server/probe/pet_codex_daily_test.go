package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestPetCodexDailyV3StatesV2FallbackAndSnapshotHeader(t *testing.T) {
	entries := make([]persistence.PetCodexEntry, 0, 65)
	for _, pet := range petplan.AllCodex() {
		entries = append(entries, persistence.PetCodexEntry{CodexPet: pet})
	}
	entries[1].Acquired = true
	entries[2].Acquired, entries[2].Activated = true, true
	entries[3].Acquired, entries[3].Pending = true, true
	// Deliberately use totals that cannot be reconstructed from these entries
	// to prove that the header comes from the durable daily aggregate.
	snapshot := persistence.PetCodexDailySnapshot{ActivatedCount: 7, PointBPS: 100, CourageBPS: 200, MoneyBPS: 300, IntimacyBPS: 400, MaterialBPS: 500}
	for _, version := range []int{2, 3} {
		for page := 0; page < 6; page++ {
			content, err := formatPetCodexPage(entries, page, version, snapshot)
			if err != nil {
				t.Fatal(err)
			}
			prefix := "宠物图鉴|" + strconv.Itoa(version) + "," + strconv.Itoa(page) + ",65,7,100,200,300,400,500|"
			if !strings.HasPrefix(content, prefix) || len(strings.Split(strings.Split(content, "|")[1], ",")) != 9 {
				t.Fatalf("v%d changed the nine-field header: %s", version, content)
			}
			if page == 0 {
				states := strings.Split(strings.Split(content, "|")[2], ";")
				want := []string{"0", "1", "2", "3"}
				if version == 2 {
					want[3] = "1"
				}
				for index, state := range want {
					if !strings.HasSuffix(states[index], ","+state) {
						t.Fatalf("v%d state %d = %s", version, index, states[index])
					}
				}
			}
			packet := testLocalRoutedPacket(t, game.ChatAcrossSectionCommand, 3, 0xffff, 1, 1_000_001)
			if _, err := game.BuildLocalAcrossSectionChatNotification(packet, game.AcrossSectionChatNotification{SourceUIN: 1_000_001, Nickname: "系统", Content: content}); err != nil {
				t.Fatalf("v%d page %d did not fit native chat transport: %v", version, page, err)
			}
		}
	}
}

func TestPetCodexDailyCommandKeepsLegacyAndReportsPending(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_111
	profile := game.DefaultPlayerProfile()
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	pet, err := store.GrantPet(t.Context(), uin, 25909, "新放生")
	if err != nil {
		t.Fatal(err)
	}
	growCodexProbePet(t, store, uin, pet.PetID)
	if removed, err := store.DeletePet(t.Context(), uin, pet.PetID); err != nil || !removed {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, Profile: profile}
	for _, version := range []string{"2", "3"} {
		message, action := server.executePlayerFeatureCommand(session, "petcodex "+version+" 0")
		state := "3"
		if version == "2" {
			state = "1"
		}
		if action != nil || !strings.HasPrefix(message, "宠物图鉴|"+version+",0,65,0,0,0,0,0,0|") || !strings.Contains(message, "28047,"+state) {
			t.Fatalf("pending v%s command = %s", version, message)
		}
	}
	legacy, action := server.executePlayerFeatureCommand(session, "petcodex")
	if action != nil || !strings.HasPrefix(legacy, "宠物图鉴|") || !strings.Contains(legacy, "28047,圣诞老人,1") {
		t.Fatalf("legacy acquisition view changed: %s", legacy)
	}
	for _, request := range []string{"petcodex 3 6", "petcodex 3 -1", "petcodex 4 0", "petcodex 3"} {
		message, _ := server.executePlayerFeatureCommand(session, request)
		if !strings.HasPrefix(message, "宠物图鉴读取失败") {
			t.Fatalf("invalid command accepted: %s -> %s", request, message)
		}
	}
}

func TestPetCodexDailyReleaseNoticeOnlyAfterSuccessfulRatedRelease(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_112
	profile := game.DefaultPlayerProfile()
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, Profile: profile}
	release := func(petID uint32) loginServiceResult {
		payload := make([]byte, game.HandlePetRequestSize)
		binary.BigEndian.PutUint32(payload[:4], uin)
		binary.BigEndian.PutUint32(payload[8:12], uint32(game.PetEventRelease))
		binary.BigEndian.PutUint32(payload[12:16], petID)
		packet := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 2, 0xffff, 1, uin, payload)
		return server.handlePetOperationMessage(session, "codex-release", packet)
	}
	assertNotice := func(result loginServiceResult, want string) {
		t.Helper()
		count := 0
		for _, followUp := range result.followUps {
			inspection, err := game.InspectLocalPacket(followUp.data)
			if err != nil {
				t.Fatal(err)
			}
			if inspection.Command != game.SystemMessageNotifyCommand {
				continue
			}
			message, err := simplifiedchinese.GBK.NewDecoder().Bytes(inspection.Payload[3:])
			if err != nil || string(bytes.TrimRight(message, "\x00")) != want {
				t.Fatalf("incorrect release notice = %q, %v", message, err)
			}
			count++
		}
		if (want != "" && count != 1) || (want == "" && count != 0) {
			t.Fatalf("release notice count=%d, want notice=%q", count, want)
		}
	}
	pet, err := store.GrantPet(t.Context(), uin, 25909, "成功放生")
	if err != nil {
		t.Fatal(err)
	}
	assertNotice(release(pet.PetID+9999), "") // missing/cancelled operation
	owned, err := store.ListPets(t.Context(), uin)
	if err != nil || len(owned) != 1 {
		t.Fatal("failed release removed a pet")
	}
	growCodexProbePet(t, store, uin, pet.PetID)
	assertNotice(release(pet.PetID), "放生成功，您的宠物会在次日给予您祝福。")
	assertNotice(release(pet.PetID), "") // replay failure
	unknown, err := store.GrantPet(t.Context(), uin, 25001, "无图鉴宠物")
	if err != nil {
		t.Fatal(err)
	}
	assertNotice(release(unknown.PetID), "")
	low, err := store.GrantPet(t.Context(), uin, 25909, "低级放生")
	if err != nil {
		t.Fatal(err)
	}
	assertNotice(release(low.PetID), "放生成功，宠物未满4级，本次不会增加图鉴属性；已有加成不受影响。")
	repeated, err := store.GrantPet(t.Context(), uin, 25909, "已激活放生")
	if err != nil {
		t.Fatal(err)
	}
	growCodexProbePet(t, store, uin, repeated.PetID)
	assertNotice(release(repeated.PetID), "放生成功，该宠物的图鉴祝福已记录，不会重复增加。")
	failed, err := store.GrantPet(t.Context(), uin, 25909, "数据库失败")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	assertNotice(release(failed.PetID), "")
}

func TestPetCodexDailyBonusesCoexistWithFinalCompetitiveExperienceLimit(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_113
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 10 })
	profile := game.DefaultPlayerProfile()
	profile.Identity, profile.GameInfo.Point, profile.GameInfo.Money = 0, 0, 0
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	releaseCodexProbePet(t, store, uin, 25909) // already effective today, points/money +5%
	server := &Server{playerStore: store, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, CurrentGameID: 991, Profile: profile}
	effects, money, err := server.competitiveSettlementRewardEffectsAtElapsed(session, competitiveSettlementCommit{
		Result: game.GameResultWin, Points: 1000, PointCap: 200, MoneyReward: 100,
	}, 60_000, false)
	if err != nil || effects.CodexBasisPoints != 500 || money.FinalValue != 105 || effects.FinalPoints <= 10 {
		t.Fatalf("daily codex reward effects = %+v, %+v, %v", effects, money, err)
	}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	_, receipt, err := players.ApplyCompetitiveSettlement(t.Context(), uin, profile, application.CompetitiveSettlement{
		Result: game.GameResultWin, Points: effects.FinalPoints, MoneyReward: money.FinalValue,
		PetRound: application.PetRoundSettlement{GameID: 991},
	})
	committed, loadErr := store.Load(t.Context(), uin)
	if err != nil || loadErr != nil || receipt.AppliedPoints != 10 || committed.GameInfo.Money != 105 {
		t.Fatalf("final cap changed codex money or was bypassed: %+v, %v", receipt, err)
	}
	if allowed, err := store.PreviewCompetitiveExperience(t.Context(), uin, 999, time.Now()); err != nil || allowed != 0 {
		t.Fatalf("daily codex did not coexist with final quota: %d, %v", allowed, err)
	}
}
