package probe

import (
	"fmt"
	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
	"time"
)

func TestHalloweenRulesAndOfferRowsUseConfiguredAmounts(t *testing.T) {
	c := activities.DefaultConfigs()[0]
	names := map[uint16]string{32005: "万圣节糖果", 32006: "南瓜礼盒", 28083: "霜月猫爵"}
	name := func(id uint16) string {
		if s := names[id]; s != "" {
			return s
		}
		return fmt.Sprint(id)
	}
	var text strings.Builder
	for _, l := range activityRuleLines(c, name) {
		text.WriteString(l.text)
	}
	for _, want := range []string{"2026/10/30 00:00", "2026/11/20 00:00", "2026/11/23 00:00", "2026/11/22 00:00", "领取万圣节糖果×3", "开局满120秒", "必须超过30秒", "霜月猫爵", "南瓜礼盒×80", "魔法王国1", "机械王国", "永冬", "黑龙王国", "迷失森林", "大副"} {
		if !strings.Contains(text.String(), want) {
			t.Fatal("missing", want, text.String())
		}
	}
	for _, bad := range []string{"炫水晶", "夜幕猫爵", "魔法王国2", "迷之森林", "11/17", "11/14"} {
		if strings.Contains(text.String(), bad) {
			t.Fatal("obsolete", bad)
		}
	}
	c.Offers[0].Costs[0].Quantity = 37
	c.Offers[0].Reward.Items[0].Quantity = 2
	rows := strings.Join(activityStateRows(c, activities.State{Inventory: map[uint16]uint32{}, DailyCounts: map[string]uint32{}}, c.StartsAt, name), "\n")
	if !strings.Contains(rows, "exchange-background\t万圣场景背景\t32005\t37\t32001\t2") {
		t.Fatal(rows)
	}
}
func TestHalloweenBossTimerRejectsForgedClientTime(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	c, _ := f.server.playerStore.GetActivityConfig(t.Context(), activities.HalloweenID)
	c.BossDrops.Bosses[0].MinElapsedSeconds = 30
	if _, e := f.server.playerStore.SaveActivityConfig(t.Context(), c, "duration-test"); e != nil {
		t.Fatal(e)
	}
	f.server.dropBossActivity(f.owner.RoomID, f.round.matchID, game.PlayerDeathEvent{PlayerID: 30001, ClientTime: 9999999})
	if len(f.round.items) != 0 {
		t.Fatal("trusted client clock")
	}
	// Same production gate with a short configurable threshold: prove the
	// admitted path uses elapsed server time, not a scene packet timestamp.
	c, _ = f.server.playerStore.GetActivityConfig(t.Context(), c.ID)
	c.BossDrops.Bosses[0].MinElapsedSeconds = 1
	if _, e := f.server.playerStore.SaveActivityConfig(t.Context(), c, "duration-test"); e != nil {
		t.Fatal(e)
	}
	f.startRound(t, 78, 1, "sailor")
	time.Sleep(1050 * time.Millisecond)
	f.server.dropBossActivity(f.owner.RoomID, 78, game.PlayerDeathEvent{PlayerID: 30001, ClientTime: 0})
	if len(f.round.items) != 2 {
		t.Fatal("server elapsed did not qualify", len(f.round.items))
	}
}
