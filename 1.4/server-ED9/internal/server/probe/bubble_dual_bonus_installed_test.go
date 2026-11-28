package probe

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func reviewedBubbleCatalog(t *testing.T) ([]itemcatalog.Entry, map[uint16]uint32) {
	t.Helper()
	root := os.Getenv("BUBBLE_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
	}
	entries, err := itemcatalog.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "bubble-dual-bonus-plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Items []struct {
			ID          uint16 `json:"item_id"`
			Percent     uint32 `json:"percent"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	cosmeticData, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "game", "itemeffect", "cosmetic_equipment.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cosmetics []struct {
		ID          uint16 `json:"item_id"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(cosmeticData, &cosmetics); err != nil {
		t.Fatal(err)
	}
	cleanText := make(map[uint16][2]string, len(cosmetics))
	for _, row := range cosmetics {
		cleanText[row.ID] = [2]string{row.Name, row.Description}
	}
	byID := make(map[uint32]itemcatalog.Entry)
	for _, entry := range entries {
		byID[entry.ID] = entry
	}
	percentages := make(map[uint16]uint32)
	for _, row := range plan.Items {
		entry := byID[uint32(row.ID)]
		legacy := entry.Name == row.Name && entry.Description == row.Description
		cosmetic := [2]string{entry.Name, entry.Description} == cleanText[row.ID]
		if entry.RegistryCategory != "bomb" || !(legacy || cosmetic) || strings.Contains(entry.Description, "声望") {
			t.Fatalf("installed catalog %d is stale or overridden by XML: %+v", row.ID, entry)
		}
		percentages[row.ID] = 0
	}
	if len(plan.Items) != 32 || len(percentages) != 32 {
		t.Fatalf("expected 32 unique reviewed bubbles, got %d / %d", len(plan.Items), len(percentages))
	}
	return entries, percentages
}

func wornReviewedBubble(id uint16) game.ItemInfo {
	item := game.NewPermanentItemInfo(id, 1)
	item.ItemStatus, item.ItemRoleID = game.ItemStatusActive, 7
	return item
}

func TestReviewedBubbleInstalledCatalogRemovesAll32BonusesInBothModes(t *testing.T) {
	entries, percentages := reviewedBubbleCatalog(t)
	server := &Server{itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries)), logWriter: io.Discard}
	for id, percent := range percentages {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			profile := game.DefaultPlayerProfile()
			profile.Identity, profile.GameInfo.PetID, profile.PlayerID = 0, 0, 1
			profile.Inventory = []game.ItemInfo{wornReviewedBubble(id)}
			session := &connectionSession{UIN: 1000001, Profile: profile, SelectedRoleID: 7, CurrentGameID: 88}
			const base = uint32(200)
			// Competitive retains its Friday..Sunday factor independently of
			// the restored adventure calendar; do not use adventure as its oracle.
			calendar := uint32(1)
			switch time.Now().In(workbookExperienceLocation).Weekday() {
			case time.Friday, time.Saturday, time.Sunday:
				calendar = 2
			}
			want := (base + base*percent/100) * calendar
			points, money, err := server.applyCompetitiveSessionRewardEffects(session, game.GameResultWin, base, 37)
			if err != nil || points.EquipmentPercent != percent || points.FinalPoints != want || money.FinalValue != 37 {
				t.Fatalf("bubble %d competitive award=%+v money=%+v err=%v, want %d", id, points, money, err, want)
			}
			data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, CodexAt: time.Date(2026, 10, 8, 12, 0, 0, 0, adventureExperienceLocation), Results: []game.GameResultData{
				{PlayerID: 1, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: base}).GameResultFields()},
			}}
			server.applyAdventurePetCourageBonus(&data, []*connectionSession{session})
			wantAdventure := base + base*percent/100 // Fixed Thursday, no VIP or GM extra.
			if got := data.Results[0].TotalFieldScore(); got != wantAdventure {
				t.Fatalf("bubble %d adventure award=%d, want %d; two targets must not be added together", id, got, wantAdventure)
			}
			profile.Inventory[0].ItemStatus = game.ItemStatusAvailable
			if got := server.applyCompetitiveItemPointEffects(profile, 7, game.GameResultWin, base); got.FinalPoints != base {
				t.Fatalf("unworn bubble %d still grants a bonus: %+v", id, got)
			}
			if got := server.equipmentRewardPercent(profile, 7, itemeffect.KindCouragePercent, itemeffect.TriggerAdventureSettlement); got != 0 {
				t.Fatalf("unworn bubble %d still grants courage %d", id, got)
			}
		})
	}
	// Reputation remains a different, unsupported reward promise outside the
	// explicit migration list; broadening its parser would alter other gear.
	if got := itemeffect.Discover([]itemcatalog.Entry{{ID: 55000, RegistryCategory: "bomb", Description: "所获声望增加5%"}}); len(got) != 0 {
		t.Fatalf("unreviewed reputation item gained reward effects: %+v", got)
	}
}

func TestReviewedBubbleRewardsPersistOnceInBothModes(t *testing.T) {
	entries, percentages := reviewedBubbleCatalog(t)
	catalog, err := equipment.NewCatalog(entries)
	if err != nil {
		t.Fatal(err)
	}
	// One representative of every reviewed percentage, with real SQLite credit
	// and reopen. The preceding test covers all 32 installed descriptions.
	for _, id := range []uint16{3992, 4085, 4359, 3995} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			percent := percentages[id]
			server, sessions, _, path := adventurePenaltyParty(t, 1)
			server.equipmentCatalog = catalog
			server.itemEffectCatalog = itemeffect.NewCatalog(itemeffect.Discover(entries))
			players, err := application.NewPlayerService(server.playerStore, catalog)
			if err != nil {
				t.Fatal(err)
			}
			server.playerService = players
			owner := sessions[0]
			owner.SelectedRoleID = 7
			if err := server.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(id, 1)); err != nil {
				t.Fatal(err)
			}
			if err := players.ApplyEquipmentChanges(t.Context(), owner.UIN, []equipment.Change{{ItemID: id, RoleID: 7, Slot: equipment.SlotBubble, Equipped: true}}); err != nil {
				t.Fatal(err)
			}
			owner.Profile, err = players.Load(t.Context(), owner.UIN)
			if err != nil {
				t.Fatal(err)
			}
			initial := owner.Profile.GameInfo
			const base = uint32(200)
			want := server.applyAdventureAccountRewardMultipliers(owner.Profile, base+base*percent/100, time.Now())
			data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
				{PlayerID: owner.Profile.PlayerID, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: base}).GameResultFields()},
			}}
			server.applyAdventurePetCourageBonus(&data, sessions)
			settlement, err := adventureSettlementForPlayer(data, owner.Profile.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := server.prepareAdventureRoomSettlement(owner, settlement)
			if err != nil {
				t.Fatal(err)
			}
			prepared.settlement.Reward.WholeElapsedMS = 90_000
			for range 2 {
				if err := server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
					t.Fatal(err)
				}
			}
			loaded, err := server.playerStore.Load(t.Context(), owner.UIN)
			if err != nil || loaded.GameInfo.ExtPoint != initial.ExtPoint+int64(want)*2 || loaded.GameInfo.Point != initial.Point || loaded.GameInfo.Money != initial.Money {
				t.Fatalf("adventure credit/replay/currency mismatch: %+v, before %+v, want courage %d, err=%v", loaded.GameInfo, initial, want, err)
			}
			// As on reconnect, rebuild the worn equipment view from its dedicated
			// persisted table; raw profile_json does not carry that projection.
			owner.Profile, err = players.Load(t.Context(), owner.UIN)
			if err != nil {
				t.Fatal(err)
			}
			// A new match gets a new stage receipt too, rather than replaying the
			// adventure receipt that was deliberately settled twice above.
			owner.CurrentGameID, owner.CurrentStageGameID = 99999, 99999
			wantCompetitive := server.applyAccountRewardMultipliers(owner.Profile, base+base*percent/100)
			competitive, err := server.prepareCompetitiveRoomSettlement(owner, competitiveSettlementCommit{Result: game.GameResultWin, Points: base, PointCap: 300}, 0)
			if err != nil || competitive.pointEffects.FinalPoints != wantCompetitive {
				t.Fatalf("competitive preparation: %+v, want %d, err=%v", competitive.pointEffects, want, err)
			}
			for range 2 {
				if err := server.persistCompetitiveRoomSettlements([]preparedCompetitiveRoomSettlement{competitive}); err != nil {
					t.Fatal(err)
				}
			}
			if err := server.playerStore.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			reloaded, err := reopened.Load(t.Context(), owner.UIN)
			if err != nil || reloaded.GameInfo.Point != initial.Point+wantCompetitive*2 || reloaded.GameInfo.ExtPoint != initial.ExtPoint+int64(want)*2 || reloaded.GameInfo.Money != initial.Money {
				t.Fatalf("reloaded two-currency credit mismatch: %+v, before %+v, want %d independently, err=%v", reloaded.GameInfo, initial, want, err)
			}
			t.Logf("bubble %d: %d%% separately credits %d points / %d courage from base %d; repeated commits credit once and reopen matches", id, percent, want, want, base)
		})
	}
}
