package probe

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Use the deployment catalog through the production loader: skill resource
// IDs 51..60 must resolve to persisted PetCfg skill bytes 201,204,..228.
func TestPetPointSkillsDisplayCreditAndReload(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
	}
	resources, err := loadServerStaticResources(Config{
		ClientRoot: root,
		Listeners:  []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for level := byte(1); level <= 10; level++ {
		itemID := uint16(27050) + uint16(level)
		book := resources.petSkillBooksByItem[itemID]
		wantSkillID := byte(201) + 3*(level-1)
		if book.Skill.SkillID != wantSkillID || book.Skill.Level != level ||
			resources.petSkillItemByID[wantSkillID] != itemID {
			t.Fatalf("points book %d = %+v; reverse mapping = %d", itemID, book, resources.petSkillItemByID[wantSkillID])
		}
	}
	allLevels := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	cases := []struct {
		name             string
		card             uint16
		levels           []byte
		carry            string
		chance           uint32
		percent          int32
		basePoints       uint32
		firstBook        uint16
		flames           uint32
		boss             bool
		standalone       bool
		progressionBonus bool
		rules            DailyPointRules
		limitedTo        uint32
	}{
		{name: "feline_crimson_crosses_progression_threshold", card: 28082, carry: "active", percent: 7, basePoints: 100, progressionBonus: true},
		{name: "feline_frost_crosses_progression_threshold", card: 28083, carry: "active", chance: 10, basePoints: 100, progressionBonus: true},
		{name: "feline_crimson_light", card: 28082, carry: "active", percent: 7, basePoints: 100},
		{name: "feline_frost_shine", card: 28083, carry: "active", chance: 10, basePoints: 100},
		{name: "feline_night_shine", card: 28084, carry: "active", chance: 7, basePoints: 100},
		{name: "feline_sugar_no_point_talent", card: 28081, carry: "active", basePoints: 100},
		{name: "feline_not_carried", card: 28083, basePoints: 100},
		{name: "learned_level_1", card: 28007, levels: []byte{1}, carry: "active", chance: 3},
		{name: "level_10_book_alone", card: 28007, levels: []byte{10}, carry: "active", chance: 3},
		{name: "all_ten_learned_levels", card: 28007, levels: allLevels, carry: "active", chance: 30},
		{name: "shine_C", card: 28044, carry: "active", chance: 3},
		{name: "shine_B", card: 28045, carry: "active", chance: 5},
		{name: "shine_A", card: 28048, carry: "active", chance: 7},
		{name: "shine_S", card: 28047, carry: "active", chance: 10},
		{name: "shine_and_all_ten_books", card: 28047, levels: allLevels, carry: "active", chance: 40},
		{name: "boss_shine_and_all_ten_books", card: 28047, levels: allLevels, carry: "active", chance: 40, boss: true},
		{name: "snowman_light_and_shine", card: 28050, carry: "active", chance: 10, percent: 10},
		{name: "owned_books_unlearned", card: 28007, carry: "active"},
		{name: "learned_pet_not_carried", card: 28047, levels: allLevels},
		{name: "inactive_pet_stale_session", card: 28047, levels: allLevels, carry: "stale"},
		{name: "different_pet_carried", card: 28047, levels: allLevels, carry: "other"},
		{name: "short_round_overrides_double", card: 28047, levels: allLevels, carry: "active", chance: 40,
			rules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2}, limitedTo: 2},
		{name: "ordinary_base_cap_preserves_double", card: 28047, levels: allLevels, carry: "active", chance: 40,
			basePoints: 300, limitedTo: 300},
		{name: "ordinary_ignores_legacy_daily_base_cap", card: 28047, levels: allLevels, carry: "active", chance: 40,
			rules: DailyPointRules{DailyCap: 40, FullRatePoints: 40, AboveRatePercent: 50}, limitedTo: 50},
		{name: "dragon_shine_and_points_books_at_base_cap", card: 28041, firstBook: 27021,
			levels: []byte{1, 2, 3, 4, 5}, carry: "active", chance: 10, percent: 15, basePoints: 300, limitedTo: 300},
		{name: "dragon_ignores_legacy_daily_base_cap", card: 28041, firstBook: 27021,
			levels: []byte{1, 2, 3, 4, 5}, carry: "active", chance: 10, percent: 15,
			rules: DailyPointRules{DailyCap: 40, FullRatePoints: 40, AboveRatePercent: 50}, limitedTo: 50},
		{name: "dragon_single_settlement_base_cap", card: 28041, carry: "active", chance: 10,
			basePoints: 300, limitedTo: 300, standalone: true},
		{name: "points_plus_level_1", card: 28001, firstBook: 27021, levels: []byte{1}, carry: "active", percent: 3},
		{name: "points_plus_level_10_alone", card: 28001, firstBook: 27021, levels: []byte{10}, carry: "active", percent: 3},
		{name: "points_plus_all_ten_levels", card: 28001, firstBook: 27021, levels: allLevels, carry: "active", percent: 30},
		{name: "boss_700_flames_points_plus", card: 28001, firstBook: 27021, levels: allLevels, carry: "active", percent: 30, flames: 35, boss: true},
		{name: "boss_700_flames_single_double_book", card: 28001, levels: []byte{1}, carry: "active", chance: 3, flames: 35, boss: true},
		{name: "boss_700_flames_all_double_books", card: 28001, levels: allLevels, carry: "active", chance: 30, flames: 35, boss: true},
		{name: "short_boss_700_flames_points_plus", card: 28001, firstBook: 27021, levels: allLevels, carry: "active", percent: 30, flames: 35, boss: true,
			rules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2}, limitedTo: 2},
		{name: "short_boss_700_flames_double", card: 28001, levels: allLevels, carry: "active", chance: 30, flames: 35, boss: true,
			rules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2}, limitedTo: 2},
		{name: "single_settlement_700_flames_points_plus", card: 28001, firstBook: 27021, levels: allLevels, carry: "active", percent: 30, flames: 35, boss: true, standalone: true},
		{name: "single_settlement_700_flames_double", card: 28001, levels: allLevels, carry: "active", chance: 30, flames: 35, boss: true, standalone: true},
		{name: "single_short_boss_700_flames_double", card: 28001, levels: allLevels, carry: "active", chance: 30, flames: 35, boss: true, standalone: true,
			rules: DailyPointRules{MinimumRoundSeconds: 30, ShortRoundPoints: 2}, limitedTo: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rolls := []bool{false}
			if tc.chance > 0 {
				rolls = append(rolls, true)
			}
			for _, doubled := range rolls {
				name := "miss"
				if doubled {
					name = "hit"
				}
				t.Run(name, func(t *testing.T) {
					ctx := context.Background()
					path := filepath.Join(t.TempDir(), "players.sqlite")
					store, err := persistence.OpenPlayerStore(path)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { store.Close() })
					const uin uint32 = 1_000_001
					profile := game.DefaultPlayerProfile()
					profile.Identity = 0
					// Isolate pet effects from the separate below-one-million progression bonus.
					profile.GameInfo.Point = 1_000_000
					if tc.progressionBonus {
						profile.GameInfo.Point = 999_999
					}
					profile.Inventory = nil
					firstBook := tc.firstBook
					if firstBook == 0 {
						firstBook = 27051
					}
					for level := uint16(0); level < 10; level++ {
						profile.Inventory = append(profile.Inventory, game.NewPermanentItemInfo(firstBook+level, 1))
					}
					if err := store.Save(ctx, uin, profile); err != nil {
						t.Fatal(err)
					}
					server := &Server{
						config: Config{DailyPointRules: tc.rules}, playerStore: store, logWriter: io.Discard,
						itemEffectCatalog: resources.itemEffectCatalog, petCardItemByType: resources.petCardItemByType,
						petSkillItemByID: resources.petSkillItemByID,
					}
					players, err := server.players()
					if err != nil {
						t.Fatal(err)
					}
					link := resources.petCardsByItem[tc.card]
					pet, err := players.GrantPet(ctx, uin, link.PetTypeID, link.Name)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := players.SetPetActive(ctx, uin, pet.PetID, true); err != nil {
						t.Fatal(err)
					}
					profile, err = store.Load(ctx, uin)
					if err != nil {
						t.Fatal(err)
					}
					if err := store.SaveProfilesWithPetGrowth(ctx, map[uint32]game.PlayerProfile{uin: profile},
						map[uint32]persistence.PetGrowth{uin: {PetID: pet.PetID, Experience: 51410, Thresholds: resources.petExperienceTable}}); err != nil {
						t.Fatal(err)
					}
					var learnedSkills []byte
					for _, level := range tc.levels {
						book := resources.petSkillBooksByItem[firstBook+uint16(level-1)]
						learned, err := players.LearnPetSkillFromBook(ctx, uin, pet.PetID, book)
						if err != nil || learned.RemainingQuantity != 0 {
							t.Fatalf("learn points level %d = %+v, %v", level, learned, err)
						}
						learnedSkills = append(learnedSkills, book.Skill.SkillID)
					}
					if tc.carry != "active" && tc.carry != "other" {
						if _, err := players.SetPetActive(ctx, uin, pet.PetID, false); err != nil {
							t.Fatal(err)
						}
					} else if tc.carry == "other" {
						otherLink := resources.petCardsByItem[28007]
						other, err := players.GrantPet(ctx, uin, otherLink.PetTypeID, otherLink.Name)
						if err != nil {
							t.Fatal(err)
						}
						if _, err := players.SetPetActive(ctx, uin, other.PetID, true); err != nil {
							t.Fatal(err)
						}
					}
					profile, err = store.Load(ctx, uin)
					if err != nil {
						t.Fatal(err)
					}
					session := &connectionSession{UIN: uin, Profile: profile, RoomID: 1}
					if tc.carry == "stale" {
						session.Profile.GameInfo.PetID = pet.PetID
					}
					base := tc.basePoints
					if base == 0 {
						base = 50
					}
					// Search an actual game ID for each outcome using the real 3..40%
					// chance, then verify the complete display/persistence path.
					for session.CurrentGameID = 1; session.CurrentGameID <= 10000; session.CurrentGameID++ {
						if petRewardChanceRoll(session.CurrentGameID, uin, pet.PetID, base, tc.chance, "积分", 0) == doubled {
							break
						}
					}
					if session.CurrentGameID > 10000 {
						t.Fatal("no representative chance outcome found")
					}
					flames := tc.flames
					if flames == 0 {
						flames = 1
					}
					scenePoints := flames * 20
					battleRules := match.CompetitiveRuleConfig{InitialSceneItems: map[uint32]uint32{uint32(sceneelement.Experience20): flames}}
					participants := []match.CompetitiveParticipant{{UIN: uin, PlayerID: profile.PlayerID, RoleID: 1, TeamID: 1}, {UIN: uin + 1, PlayerID: 2, RoleID: 2, TeamID: 2}}
					if tc.boss {
						participants[1].TeamID = 1
						battleRules.Objective = match.CompetitiveObjectiveBoss
						battleRules.TeamTopology = match.CompetitiveTeamsCooperative
						battleRules.ConclusionPolicy = match.CompetitiveConclusionClientRule
						battleRules.BossID = "sailor"
						battleRules.BossEntityIDs = []uint16{30001}
					}
					at := time.Date(2026, 10, 8, 12, 0, 0, 0, workbookExperienceLocation)
					battle := startWorkbookXPFixtureBattle(t, server, at, session.CurrentGameID, 11, profile.PlayerID, participants, battleRules)
					if tc.boss {
						battle.PinExperiencePolicy(at, server.buildWorkbookExperiencePolicy)
					}
					if !tc.boss {
						policy, ok := battle.ExperiencePolicy()
						if !ok || policy.InitialHumans != 2 || policy.GlobalNumerator != 400 || policy.DailyLimit != 200_000 {
							t.Fatalf("ordinary start policy = %+v, %t", policy, ok)
						}
					}
					for index := uint32(0); index < flames; index++ {
						if ok, err := battle.RecordNativeSceneReward(profile.PlayerID, 100+index, uint32(sceneelement.Experience20), uint16(index+1), 40); err != nil || !ok {
							t.Fatalf("scene reward %d = %t, %v", index, ok, err)
						}
					}
					client, peer := net.Pipe()
					defer client.Close()
					defer peer.Close()
					session.liveRoomID.Store(1)
					session.liveUIN.Store(uin)
					session.livePlayerID.Store(uint32(profile.PlayerID))
					server.liveSessions = map[net.Conn]*connectionSession{client: session}
					data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{{
						PlayerID: profile.PlayerID, Result: game.GameResultWin, Point: base,
						Fields: []game.GameResultField{{}, {}, {Score: base}},
					}}}
					if tc.boss {
						resolution, err := battle.RecordBossDeath(30001)
						if err != nil {
							t.Fatal(err)
						}
						data = competitiveGameOverData(battle.ElapsedMilliseconds(), resolution)
						if data.Results[0].Point != base {
							t.Fatalf("authoritative Boss result = %+v, want base %d", data, base)
						}
					}
					display := server.competitiveDisplay(data, battle, 1)
					settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: base, SceneExperience: scenePoints}
					server.applyCompetitiveEconomyRules(&settlement, battle)
					prepared, err := server.prepareCompetitiveRoomSettlement(session, settlement, 0)
					if err != nil {
						t.Fatal(err)
					}
					if prepared.pointEffects.PetDoubleChance != tc.chance || prepared.pointEffects.PetDoubleApplied != doubled || prepared.pointEffects.PetPercent != tc.percent {
						t.Fatalf("pet effect = %+v, want chance=%d double=%t percent=%d", prepared.pointEffects, tc.chance, doubled, tc.percent)
					}
					allowedBase := base
					if tc.limitedTo > 0 && tc.rules.MinimumRoundSeconds == 0 {
						allowedBase = tc.limitedTo
					}
					want := allowedBase + uint32(int64(allowedBase)*int64(tc.percent)/100)
					if doubled {
						want *= 2
					}
					// Start is pinned to Thursday: Boss keeps legacy 1x;
					// ordinary workbook XP receives its separate 2x below.
					if tc.rules.MinimumRoundSeconds > 0 {
						if got := server.competitivePointRules(session, want, 30000, 300, false); got != 2 {
							t.Fatalf("30-second award = %d, want fixed 2", got)
						}
						if got := server.competitivePointRules(session, want, 30001, 300, false); got != want {
							t.Fatalf("award beyond 30 seconds = %d, want pet-adjusted %d", got, want)
						}
					}
					if tc.limitedTo > 0 && tc.rules.MinimumRoundSeconds > 0 && !tc.boss {
						want = tc.limitedTo
						allowedBase = tc.limitedTo
					}
					if prepared.pointEffects.BaseAllowance != allowedBase {
						t.Fatalf("granted base allowance = %d, want %d before bonuses", prepared.pointEffects.BaseAllowance, allowedBase)
					}
					// Ordinary short rounds retain their anti-farm gate. Boss victory
					// is exempt and keeps both the full base and its scene pickups.
					wantRanking := base + scenePoints
					if tc.rules.MinimumRoundSeconds == 0 || tc.boss {
						want += scenePoints
					} else if prepared.settlement.SceneExperience != 0 {
						t.Fatal("short-round settlement retained scene XP after the anti-farm gate")
					} else {
						wantRanking = 2
					}
					if !tc.boss {
						// Fixed Thursday gives ordinary x2; two authenticated humans give x1.
						// Keep formal pet fractions through the independent proc,
						// global factor and scene addition, then floor once:50*1.03*2*2=206.
						numerator := int64(allowedBase) * (100 + int64(tc.percent))
						if doubled {
							numerator *= 2
						}
						if tc.rules.MinimumRoundSeconds > 0 {
							numerator = int64(allowedBase) * 200
						} else {
							numerator *= 2
							numerator += int64(scenePoints) * 100
						}
						want = uint32(numerator / 100)
					}
					if prepared.rankingBasePoints != wantRanking {
						t.Fatalf("hourly base ranking = %d, want unboosted %d", prepared.rankingBasePoints, wantRanking)
					}
					if battle.SceneRewards()[profile.PlayerID].Experience != scenePoints || data.Results[0].Point != base {
						t.Fatal("pet award modified raw pickup facts or native base result")
					}
					// The new-player bonus applies only to non-scene XP and is
					// decided from the balance before this complete award.
					credited := want
					if tc.progressionBonus {
						credited = (want-scenePoints)*2 + scenePoints
					}
					if display.Results[0].Point != credited || display.Results[0].TotalFieldScore() != credited || prepared.pointEffects.FinalPoints != want {
						t.Fatalf("display/rows/prepared = %d/%d/%d, want credited=%d prepared=%d", display.Results[0].Point, display.Results[0].TotalFieldScore(), prepared.pointEffects.FinalPoints, credited, want)
					}
					batch := []preparedCompetitiveRoomSettlement{prepared}
					for range 2 {
						if tc.standalone {
							if err := server.commitCompetitiveSettlement(session, settlement, "point-book-single"); err != nil {
								t.Fatal(err)
							}
						} else {
							if err := server.persistCompetitiveRoomSettlements(batch); err != nil {
								t.Fatal(err)
							}
							if batch[0].profile.GameInfo.Point-profile.GameInfo.Point != credited {
								t.Fatalf("committed profile = %+v, want delta %d", batch[0].profile.GameInfo, credited)
							}
						}
					}
					if err := store.Close(); err != nil {
						t.Fatal(err)
					}
					store, err = persistence.OpenPlayerStore(path)
					if err != nil {
						t.Fatal(err)
					}
					reloaded, err := store.Load(ctx, uin)
					if err != nil || reloaded.GameInfo.Point-profile.GameInfo.Point != credited {
						t.Fatalf("reloaded point = %d, initial=%d want delta=%d, %v", reloaded.GameInfo.Point, profile.GameInfo.Point, credited, err)
					}
					pets, err := store.ListPets(ctx, uin)
					if err != nil || len(pets) == 0 || !reflect.DeepEqual(pets[0].Skills, learnedSkills) {
						t.Fatalf("reloaded learned skills = %+v, want %v, %v", pets, learnedSkills, err)
					}
					t.Logf("chance=%d%% doubled=%t base=%d scene=%d displayed=credited=reloaded=%d", tc.chance, doubled, base, scenePoints, credited)
				})
			}
		})
	}
}
