package probe

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/contests"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/game/petplan"
	roomstate "qqtang/internal/game/room"
)

// Load the production rules format through its strict loader. Every original
// NPC inventory contains a material, an original pet card and a skill book;
// one guaranteed wall roll makes quantity policy visible without random luck.
func adventureDropPolicyFixture(t *testing.T) (*Server, *connectionSession, *roomstate.State) {
	t.Helper()
	server, owner, room := eveningRoomFixture(t)
	const rulesJSON = `{
  "schema_version":7,"reference_policy":"drop-policy-bridge-test","source_files":["isolated-fixture"],
  "all_pet_skill_book_levels":true,"missing_skill_book_chance_percent":5,
  "skill_book_tiers":[
    {"max_base_health":2000,"min_level":1,"max_level":2},
    {"max_base_health":6000,"min_level":2,"max_level":4},
    {"max_base_health":12000,"min_level":4,"max_level":6},
    {"max_base_health":24000,"min_level":6,"max_level":8},
    {"max_base_health":4294967295,"min_level":8,"max_level":10}],
  "npc_drop_pools":[{"id":"mixed","enabled":true,"max_drop_count":3,"drop_chance_percent":100,"confidence":"test",
    "normal_items":[
      {"item_id":30001,"quantity":1,"drop_time":0,"weight":1,"kind":"material"},
      {"item_id":28002,"quantity":1,"drop_time":0,"weight":1,"kind":"pet-card"},
      {"item_id":27001,"quantity":1,"drop_time":0,"weight":1,"kind":"pet-skill-book"}]}],
  "wall_drop_pools":[{"id":"walls","rolls":1,"drop_chance_percent":100,"confidence":"test",
    "items":[{"item_id":30001,"quantity":1,"drop_time":0,"weight":1,"kind":"material"}]}],
  "maps":[
    {"map_id":1601,"expected_npc_deaths":1,"wall_drop_pool":"walls","npc_drop_groups":[{"boss_id":30001,"boss_count":1,"drop_pool":"mixed",
      "combat_profiles":[{"count":1,"health":10,"damage":2,"defense":0,"speed":1,"is_boss":false}]}]},
    {"map_id":1602,"expected_npc_deaths":1,"wall_drop_pool":"walls","npc_drop_groups":[{"boss_id":30001,"boss_count":1,"drop_pool":"mixed",
      "combat_profiles":[{"count":1,"health":30000,"damage":2,"defense":0,"speed":1,"is_boss":false}]}]}
  ]}`
	path := filepath.Join(t.TempDir(), "adventure-rules.json")
	if err := os.WriteFile(path, []byte(rulesJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	rules, err := mapdata.LoadAdventureRules(path)
	if err != nil {
		t.Fatal(err)
	}
	server.adventureRules = rules
	if _, err = room.UpdateMatchSettings(owner.Profile.PlayerID, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(1601), GameType: roomstate.GameTypeAdventure}); err != nil {
		t.Fatal(err)
	}
	owner.CurrentMapID = 1601
	return server, owner, room
}

func TestCandidateDailyPetBossRollsAndContestIsolation(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit candidate resource root required")
	}
	rulesPath := os.Getenv("QQT_TEST_ADVENTURE_RULES")
	if rulesPath == "" {
		rulesPath = filepath.Join("..", "..", "..", "configs", "adventure-rules.json")
	}
	resources, err := loadServerStaticResources(Config{ClientRoot: root, AdventureRulesPath: rulesPath,
		Listeners: []ListenerConfig{{Response: ResponseConfig{QQTLoginSuccess: true, QQTGameBegin: true, QQTShopCatalog: true}}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resources.petCardsByItem) != 84 || len(resources.petSkillBooksByItem) != 80 || resources.shopCatalog == nil {
		t.Fatalf("incomplete combined actual resources cards=%d books=%d shop=%v", len(resources.petCardsByItem), len(resources.petSkillBooksByItem), resources.shopCatalog != nil)
	}
	for id := uint16(28081); id <= 28084; id++ {
		if _, ok := resources.petCardsByItem[id]; !ok {
			t.Fatalf("GM preview card %d is not registered", id)
		}
		if _, visible := resources.shopCatalog.Lookup(uint32(id)); visible {
			t.Fatalf("GM preview card %d appeared in ordinary storefront", id)
		}
	}
	day, _ := adventurereward.DayAt(time.Now())
	makeDaily := func(featured uint32) *Server {
		server := &Server{mapCatalog: resources.mapCatalog, petCardsByItem: resources.petCardsByItem,
			itemKindsByID: resources.itemKindsByID}
		// Explicit fixture entries exercise both an original card and the latest
		// reviewed ordinary drop card in the real boss-inventory producer.
		server.config.CompetitiveBossRewards = map[string][]CompetitiveBossRewardConfig{"sailor": {
			{ItemID: 28002, ItemCount: 1, ChancePercent: 100},
			{ItemID: 28080, ItemCount: 1, ChancePercent: 100},
		}}
		server.dailyAdventure.competitiveDay, server.dailyAdventure.competitiveMode = day, featured
		return server
	}
	ordinary, daily := makeDaily(8), makeDaily(1)
	selected, ok := resources.mapCatalog.CompetitiveMap(11)
	if !ok || selected.NativeRule != 1 {
		t.Fatal("actual Water11 daily-mode fixture changed")
	}
	petCases := 0
	for seed := uint32(1); seed <= 2048; seed++ {
		before, err := ordinary.competitiveBossRewardItems(11, "sailor", seed, 2)
		if err != nil {
			t.Fatal(err)
		}
		after, err := daily.competitiveBossRewardItems(11, "sailor", seed, 2)
		if err != nil || !reflect.DeepEqual(before.NormalItems, after.NormalItems) || len(before.OutfitItems) != len(after.OutfitItems) {
			t.Fatalf("seed%d daily mode changed reward rolls/identities: %+v error=%v", seed, after, err)
		}
		for i, item := range before.OutfitItems {
			want := item
			if card, known := resources.petCardsByItem[uint16(item.ItemID)]; known && card.ItemID == item.ItemID {
				if petplan.IsPreviewCard(uint16(item.ItemID)) || item.ItemCount != 1 {
					t.Fatalf("preview card or wrong baseline card count in ordinary boss reward: %+v", item)
				}
				want.ItemCount = 2
				petCases++
			}
			if after.OutfitItems[i] != want {
				t.Fatalf("seed%d daily reward=%+v want=%+v", seed, after.OutfitItems[i], want)
			}
		}
	}
	server, owner, room := eveningRoomFixture(t)
	server.adventureRules, server.mapCatalog = resources.adventureRules, resources.mapCatalog
	if _, err := room.UpdateMatchSettings(owner.Profile.PlayerID, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(1601), GameType: roomstate.GameTypeAdventure}); err != nil {
		t.Fatal(err)
	}
	requestDropPolicyRoomDifficulty(t, owner, room, 9) // Rejected; ordinary stage policy remains active.
	books := make(map[uint32]bool)
	for _, configured := range resources.adventureRules.Maps {
		stage, found := server.adventureStageRuleForSession(owner, configured.MapID)
		if !found || stage.SkillBookMinLevel < 1 || stage.SkillBookMaxLevel > 10 {
			t.Fatalf("ordinary stage %d has no frozen skill-book band", configured.MapID)
		}
		for seed := uint32(1); seed <= 1024; seed++ {
			for _, boss := range adventurePVEBossData(stage, seed).Bosses {
				for _, item := range boss.NormalItems {
					if item.ItemID < 27001 || item.ItemID > 27080 {
						continue
					}
					level := byte((item.ItemID-27001)%10 + 1)
					if level < stage.SkillBookMinLevel || level > stage.SkillBookMaxLevel || item.ItemCount != 1 {
						t.Fatalf("ordinary stage %d book escaped its authored band: %+v", configured.MapID, item)
					}
					books[item.ItemID] = true
				}
			}
		}
	}
	for book := uint32(27001); book <= 27080; book++ {
		if !books[book] {
			t.Fatalf("ordinary stages cannot produce skill book %d at difficulty zero", book)
		}
	}
	owner.CurrentGameID = 99
	raw, ok := server.adventureRules.Stage(1601)
	if !ok {
		t.Fatal("actual first ordinary stage missing")
	}
	for _, kind := range []contests.Kind{contests.Speedrun, contests.Damage, contests.LowTier} {
		for _, live := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/live=%v", kind, live), func(t *testing.T) {
				server.contestRooms, server.contestRuns = nil, nil
				if live {
					server.contestRuns = map[uint32]*contestRuntime{99: {gameID: 99, kind: kind}}
				} else {
					server.contestRooms = map[uint16]*contestPlan{owner.RoomID: {UIN: owner.UIN, Kind: kind, MapID: 1601}}
				}
				stage, ok := server.adventureStageRuleForSession(owner, 1601)
				if !ok {
					t.Fatal("contest source stage missing")
				}
				for seed := uint32(1); seed <= 128; seed++ {
					if !reflect.DeepEqual(adventurePVEBossData(stage, seed), adventurePVEBossData(raw, seed)) {
						t.Fatalf("seed%d contest retained ordinary NPC quantity/book expansion", seed)
					}
					wall, err := adventureWallItemsToWire(stage, seed)
					want, wantErr := adventureWallItemsToWire(raw, seed)
					if err != nil || wantErr != nil || !reflect.DeepEqual(wall, want) {
						t.Fatalf("seed%d contest retained ordinary material wall bonus", seed)
					}
				}
			})
		}
	}
	server.contestRooms = map[uint16]*contestPlan{owner.RoomID: {UIN: owner.UIN, Kind: contests.Damage, MapID: contests.DamageClientMapID}}
	damage, ok := server.adventureStageRuleForSession(owner, contests.DamageClientMapID)
	if !ok || len(damage.NPCDropGroups) != 1 {
		t.Fatal("actual damage-event isolated stage missing")
	}
	for seed := uint32(1); seed <= 128; seed++ {
		data := adventurePVEBossData(damage, seed)
		if len(data.Bosses) != 1 || len(data.Bosses[0].NormalItems) != 0 || damage.NPCDropGroups[0].PetDrop != nil {
			t.Fatalf("damage-event NPC acquired ordinary material/pet/book inventory: %+v", data)
		}
	}
	t.Logf("actual combined resources: 84 cards/80 books/strict Commodity; all80 books reached in ordinary authored stage bands at difficulty zero; 2048 paired real boss rolls (%d successful card entries) daily+1 only; all3 planned/live contests unchanged and damage NPC empty; previews registered but absent from ordinary acquisition", petCases)
}

func requestDropPolicyRoomDifficulty(t *testing.T, owner *connectionSession, room *roomstate.State, level byte) {
	t.Helper()
	snapshot := room.Snapshot()
	_, err := room.SetAdventureDifficulty(owner.Profile.PlayerID, snapshot.Signup.Instance, snapshot.Revision, level)
	if level != 0 {
		if err == nil || !reflect.DeepEqual(room.Snapshot().Settings, snapshot.Settings) {
			t.Fatalf("retired difficulty %d was accepted or changed ordinary settings: %v", level, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
}

func assertDropPolicyWireQuantities(t *testing.T, stage mapdata.AdventureStageRule, material, pet uint16, expandBooks bool) {
	t.Helper()
	const seed uint32 = 17
	npcs := adventurePVEBossData(stage, seed)
	if len(npcs.Bosses) != 1 || len(npcs.Bosses[0].NormalItems) != 3 {
		t.Fatalf("unexpected NPC wire inventory: %+v", npcs)
	}
	quantities := map[uint32]uint16{}
	var bookID uint32
	for _, item := range npcs.Bosses[0].NormalItems {
		if _, duplicate := quantities[item.ItemID]; duplicate {
			t.Fatalf("duplicate NPC wire item: %+v", npcs)
		}
		quantities[item.ItemID] = item.ItemCount
		if item.ItemID >= 27001 && item.ItemID <= 27080 {
			bookID = item.ItemID
		}
	}
	if quantities[30001] != material || quantities[28002] != pet || bookID == 0 || quantities[bookID] != 1 {
		t.Fatalf("wire quantities=%v, want material=%d pet=%d and one valid book", quantities, material, pet)
	}
	if !expandBooks && bookID != 27001 {
		t.Fatalf("seed %d contest/shared inventory expanded its book to %d", seed, bookID)
	}
	if expandBooks {
		level := byte((bookID-27001)%10 + 1)
		if level < stage.SkillBookMinLevel || level > stage.SkillBookMaxLevel {
			t.Fatalf("ordinary book %d escaped its authored %d..%d stage band", bookID, stage.SkillBookMinLevel, stage.SkillBookMaxLevel)
		}
	}
	walls, err := adventureWallItemsToWire(stage, seed)
	if err != nil || len(walls) != 1 || walls[0].ItemID != 30001 || walls[0].Quantity != int16(material) {
		t.Fatalf("wall wire quantity=%+v error=%v, want material=%d", walls, err, material)
	}
}

func TestAdventureDropPolicyIgnoresRetiredRoomDifficultyAndKeepsSharedRules(t *testing.T) {
	server, owner, room := adventureDropPolicyFixture(t)
	// String snapshots include resolved (json:"-") inventories and scalar
	// policy too; shallow copies would hide mutations of shared slice backing.
	sharedBefore := fmt.Sprintf("%#v", server.adventureRules)
	for _, fixture := range []struct {
		level    byte
		quantity uint16
	}{{0, 1}, {5, 1}, {8, 1}, {9, 1}} {
		t.Run(fmt.Sprint(fixture.level), func(t *testing.T) {
			requestDropPolicyRoomDifficulty(t, owner, room, fixture.level)
			stage, ok := server.adventureStageRuleForSession(owner, 1601)
			if !ok {
				t.Fatal("known stage missing")
			}
			assertDropPolicyWireQuantities(t, stage, fixture.quantity, 1, true)
			repeated, ok := server.adventureStageRuleForSession(owner, 1601)
			if !ok || !reflect.DeepEqual(adventurePVEBossData(stage, 17), adventurePVEBossData(repeated, 17)) {
				t.Fatal("repeated bridge lookup accumulated or changed NPC policy")
			}
			assertDropPolicyWireQuantities(t, repeated, fixture.quantity, 1, true)
		})
	}
	if got := fmt.Sprintf("%#v", server.adventureRules); got != sharedBefore {
		t.Fatal("session adapter mutated shared resolved rules")
	}
	raw, ok := server.adventureStageRule(1601)
	if !ok {
		t.Fatal("shared stage missing")
	}
	assertDropPolicyWireQuantities(t, raw, 1, 1, false)
}

func TestAdventureDropPolicyKeepsFrozenBattleAcrossRoomChangesAndNextStage(t *testing.T) {
	server, owner, room := adventureDropPolicyFixture(t)
	requestDropPolicyRoomDifficulty(t, owner, room, 0)
	const gameID uint32 = 99
	battle, err := match.NewAdventureBattleWithStage(gameID, 1601, 17, 1, owner.Profile.PlayerID,
		[]match.AdventureParticipant{{UIN: owner.UIN, PlayerID: owner.Profile.PlayerID, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	server.battles = map[uint32]*match.AdventureBattle{gameID: battle}
	owner.CurrentGameID = gameID
	if _, err = room.StartMatch(gameID); err != nil {
		t.Fatal(err)
	}
	initial, ok := server.adventureStageRuleForSession(owner, 1601)
	if !ok {
		t.Fatal("started stage missing")
	}
	assertDropPolicyWireQuantities(t, initial, 1, 1, true)
	if initial.NPCDropGroups[0].CombatProfiles[0].Health != 10 || initial.SkillBookMinLevel != 1 || initial.SkillBookMaxLevel != 2 {
		t.Fatal("first stage lost its authored base strength/book band")
	}
	// Keep the old battle available for delayed stage traffic while the room
	// returns to preparation and the owner selects a later round's rule.
	if _, err = room.CompleteMatch(gameID); err != nil {
		t.Fatal(err)
	}
	if _, err = room.UpdateMatchSettings(owner.Profile.PlayerID, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(1602), GameType: roomstate.GameTypeAdventure}); err != nil {
		t.Fatal(err)
	}
	if room.Snapshot().Settings.AdventureDifficulty != 0 {
		t.Fatal("new round restored retired difficulty")
	}
	for _, mapID := range []uint32{1601, 1602} {
		stage, ok := server.adventureStageRuleForSession(owner, mapID)
		if !ok {
			t.Fatalf("stage%d missing", mapID)
		}
		assertDropPolicyWireQuantities(t, stage, 1, 1, true)
		wantHealth, wantLow, wantHigh := uint32(10), byte(1), byte(2)
		if mapID == 1602 {
			wantHealth, wantLow, wantHigh = 30000, 8, 10
		}
		if stage.NPCDropGroups[0].CombatProfiles[0].Health != wantHealth || stage.SkillBookMinLevel != wantLow || stage.SkillBookMaxLevel != wantHigh {
			t.Fatalf("stage %d adopted another round's strength/book band", mapID)
		}
	}
	owner.CurrentGameID = gameID + 1 // No frozen battle exists for the new round.
	nextRound, ok := server.adventureStageRuleForSession(owner, 1601)
	if !ok {
		t.Fatal("new round stage missing")
	}
	assertDropPolicyWireQuantities(t, nextRound, 1, 1, true)
}

func TestAdventureDropPolicyExcludesBothPlannedAndActiveContests(t *testing.T) {
	for _, fixture := range []struct {
		name          string
		planned, live bool
	}{{"planned", true, false}, {"active_without_room_plan", false, true}, {"planned_and_active", true, true}} {
		t.Run(fixture.name, func(t *testing.T) {
			server, owner, room := adventureDropPolicyFixture(t)
			requestDropPolicyRoomDifficulty(t, owner, room, 9)
			owner.CurrentGameID = 99
			if fixture.planned {
				server.contestRooms = map[uint16]*contestPlan{owner.RoomID: {UIN: owner.UIN, Kind: contests.Damage, MapID: 1601}}
			}
			if fixture.live {
				battle, err := match.NewAdventureBattleWithStage(owner.CurrentGameID, 1601, 17, 1, owner.Profile.PlayerID,
					[]match.AdventureParticipant{{UIN: owner.UIN, PlayerID: owner.Profile.PlayerID, RoleID: 1, TeamID: 1}})
				if err != nil {
					t.Fatal(err)
				}
				server.battles = map[uint32]*match.AdventureBattle{owner.CurrentGameID: battle}
				server.contestRuns = map[uint32]*contestRuntime{owner.CurrentGameID: {gameID: owner.CurrentGameID, kind: contests.Damage, battle: battle}}
				if _, err = room.StartMatch(owner.CurrentGameID); err != nil {
					t.Fatal(err)
				}
			}
			sharedBefore := fmt.Sprintf("%#v", server.adventureRules)
			for i := 0; i < 2; i++ {
				stage, ok := server.adventureStageRuleForSession(owner, 1601)
				if !ok {
					t.Fatal("contest stage missing")
				}
				assertDropPolicyWireQuantities(t, stage, 1, 1, false)
			}
			if got := fmt.Sprintf("%#v", server.adventureRules); got != sharedBefore {
				t.Fatal("contest lookup mutated ordinary shared rules")
			}
		})
	}
}
