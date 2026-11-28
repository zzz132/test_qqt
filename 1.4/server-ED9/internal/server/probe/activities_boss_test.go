package probe

import (
	"crypto/rand"
	"fmt"
	"maps"
	"strings"
	"testing"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

type activityDropTestZeros struct{}

func (activityDropTestZeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestActivityBossDropCellsIgnoreDeathPosition(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	previous := rand.Reader
	rand.Reader = activityDropTestZeros{}
	t.Cleanup(func() { rand.Reader = previous })
	drop := func(x, y uint16) map[activitySceneKey]bool {
		t.Helper()
		f.round.occupied[[2]byte{0, 0}] = true
		f.server.dropBossActivity(f.owner.RoomID, f.round.matchID, game.PlayerDeathEvent{PlayerID: 30001, PosX: x, PosY: y})
		items := make(map[activitySceneKey]bool, len(f.round.items))
		cells := map[[2]byte]bool{{0, 0}: true}
		for key, item := range f.round.items {
			cell := [2]byte{item.Item.Row, item.Item.Col}
			if cells[cell] {
				t.Fatalf("activity drops reuse occupied cell %v", cell)
			}
			cells[cell] = true
			items[key] = true
		}
		if len(items) == 0 {
			t.Fatal("expected activity drops")
		}
		return items
	}
	first := drop(20, 20)
	f.startRound(t, 78, 1, "sailor")
	second := drop(580, 500)
	if !maps.Equal(first, second) {
		t.Fatalf("same seed and map must give the same drops at different BOSS deaths: %v vs %v", first, second)
	}
}

func TestActivityBossIndependentDropsAndPickup(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	c, _ := f.server.playerStore.GetActivityConfig(t.Context(), activities.HalloweenID)
	c.BossDrops = &activities.BossDropConfig{Bosses: []activities.BossDropRule{{BossID: "sailor", Enabled: true, MinRealPlayers: 1, Drops: []activities.BossDropItem{
		{ID: "candy", Enabled: true, ItemID: activities.CandyID, QuotaSource: activities.SourceBoss5, ChanceBPS: 10000, Quantity: 2},
		{ID: "box", Enabled: true, ItemID: activities.GiftBoxID, QuotaSource: activities.SourceBossHigh, ChanceBPS: 10000, Quantity: 3},
		{ID: "never", Enabled: true, ItemID: activities.CandyID, QuotaSource: activities.SourceBoss5, ChanceBPS: 0, Quantity: 1},
		{ID: "off", Enabled: false, ItemID: activities.CandyID, QuotaSource: activities.SourceBoss5, ChanceBPS: 10000, Quantity: 1},
	}}}}
	if _, err := f.server.playerStore.SaveActivityConfig(t.Context(), c, "gm"); err != nil {
		t.Fatal(err)
	}
	death := game.PlayerDeathEvent{PlayerID: 30001, PosX: 20, PosY: 20}
	f.server.dropBossActivity(f.owner.RoomID, f.round.matchID, death)
	f.server.dropBossActivity(f.owner.RoomID, f.round.matchID, death)
	if len(f.round.items) != 5 {
		t.Fatalf("got %d, expected independent 2+3 once", len(f.round.items))
	}
	f.landItems(t)
	tokens := map[string]bool{}
	for _, item := range f.round.items {
		if len(item.Token) > 200 || tokens[item.Token] {
			t.Fatal("invalid pickup token")
		}
		tokens[item.Token] = true
		if err := f.pickup(t, f.owner, item.Item, fmt.Sprintf("pickup-%d", len(tokens))); err != nil {
			t.Fatal(err)
		}
	}
	state := f.state(t, f.owner)
	if state.Inventory[activities.CandyID] != 2 || state.Inventory[activities.GiftBoxID] != 3 || state.DailyCounts["drop:boss5"] != 2 || state.DailyCounts["drop:boss_high"] != 3 {
		t.Fatal(state)
	}
	f.startRound(t, 78, 701, "ghost_griffin")
	f.server.dropBossActivity(f.owner.RoomID, 78, death)
	if len(f.round.items) != 0 {
		t.Fatal("explicit config fell back to old high-boss rule")
	}
	f.startRound(t, 79, 701, "sailor")
	f.server.dropBossActivity(f.owner.RoomID, 79, death)
	if len(f.round.items) != 5 {
		t.Fatal("same boss on another map did not resolve")
	}
}
func TestActivityBossRulePresentationUsesEntriesAndSharedQuota(t *testing.T) {
	c := activities.DefaultConfigs()[0]
	c.Adventure = nil
	c.BossDrops = &activities.BossDropConfig{Bosses: []activities.BossDropRule{{BossID: "sailor", Enabled: true, MinRealPlayers: 1, Drops: []activities.BossDropItem{{ID: "new", Enabled: true, ItemID: activities.GiftBoxID, QuotaSource: activities.SourceBoss5, ChanceBPS: 1725, Quantity: 4}}}}}
	text := ""
	for _, l := range activityRuleLines(c, func(uint16) string { return "礼盒" }) {
		text += l.text
	}
	for _, s := range []string{"水手", "17.25%", "全队4个", "至少1名真人", "挑战糖果池", "每日最多拾取6个"} {
		if !strings.Contains(text, s) {
			t.Fatal(s, text)
		}
	}
	if strings.Contains(text, "适用 BOSS") || strings.Contains(text, "每次40%") {
		t.Fatal("stale grouped rules shown")
	}
}

func TestActivityBossPerEntryMinimumAndSourceIsolation(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	c, _ := f.server.playerStore.GetActivityConfig(t.Context(), activities.HalloweenID)
	c.ID = "source-isolation"
	c.Revision = 0
	c.BossDrops = &activities.BossDropConfig{Bosses: []activities.BossDropRule{{BossID: "sailor", Enabled: true, MinRealPlayers: 1, Drops: []activities.BossDropItem{
		{ID: "boss5", Enabled: true, ItemID: activities.CandyID, QuotaSource: activities.SourceBoss5, ChanceBPS: 10000, Quantity: 2},
		{ID: "three", Enabled: true, ItemID: activities.GiftBoxID, QuotaSource: activities.SourceBossHigh, ChanceBPS: 10000, Quantity: 1, MinRealPlayers: 3},
	}}}}
	if _, err := f.server.playerStore.SaveActivityConfig(t.Context(), c, "gm"); err != nil {
		t.Fatal(err)
	}
	// Two humans plus an AI must not satisfy the three-human entry.
	f.server.dropActivity(f.round, c.ID, activities.BossDropSource("sailor", "three"), 30001)
	if len(f.round.items) != 0 {
		t.Fatal("AI counted towards entry minimum")
	}
	f.peer.setRoomID(0)
	f.server.dropActivity(f.round, c.ID, activities.BossDropSource("sailor", "boss5"), 30001)
	if len(f.round.items) != 2 {
		t.Fatal("single remaining human could not use minimum one")
	}
	// IDs permit ':'. These two tuples would collide with naive ID:source keys.
	legacy := c
	legacy.ID = c.ID + ":boss:sailor"
	legacy.BossDrops = nil
	for i := range legacy.DropSources {
		legacy.DropSources[i].MinRealPlayers = 1
	}
	if _, err := f.server.playerStore.SaveActivityConfig(t.Context(), legacy, "gm"); err != nil {
		t.Fatal(err)
	}
	f.server.dropActivity(f.round, legacy.ID, activities.SourceBoss5, 30001)
	if len(f.round.items) != 4 {
		t.Fatal("independent activity/source tuples collided")
	}
	tokens := map[string]bool{}
	for _, item := range f.round.items {
		if tokens[item.Token] {
			t.Fatal("duplicate scene token")
		}
		tokens[item.Token] = true
	}
}
