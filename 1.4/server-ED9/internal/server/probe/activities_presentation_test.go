package probe

import (
	"encoding/json"
	"fmt"
	"qqtang/internal/game/activities"
	"strings"
	"testing"
	"time"
)

func TestActivityRulesFollowSavedConfigAndPaginate(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	c, err := f.server.playerStore.GetActivityConfig(t.Context(), activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	c.Buy.UnitPrice = 6789
	c.Buy.DailyLimit = 3
	c.DropSources[0].ChanceBPS = 1234
	c.DropSources[0].Quantity = 5
	c.DropSources[0].MinRealPlayers = 1
	c.ClaimEndsAt = c.ClaimEndsAt.Add(time.Hour)
	c.Adventure = activities.DefaultAdventureRule()
	c.Adventure.Routes[0].Candy.ChanceBPS = 1717
	c.Adventure.Routes[0].Candy.Quantity = 7
	c.CleanupAt = c.ClaimEndsAt
	if _, err = f.server.playerStore.SaveActivityConfig(t.Context(), c, "gm-ui-regression"); err != nil {
		t.Fatal(err)
	}
	c, err = f.server.playerStore.GetActivityConfig(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	name := func(id uint16) string { return fmt.Sprintf("材料%d", id) }
	lines := activityRuleLines(c, name)
	var text strings.Builder
	for _, line := range lines {
		cells := 0
		for _, r := range line.text {
			if r > 127 {
				cells += 2
			} else {
				cells++
			}
		}
		if cells > 42 {
			t.Fatalf("native line overflows: %q", line.text)
		}
		text.WriteString(line.text)
	}
	for _, want := range []string{"6789", "限购3个", "12.34%", "×5", "至少1名真人", "17.17%概率，全队7个", c.ClaimEndsAt.In(activities.Beijing).Format("2006/01/02 15:04"), "鬼仆"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("missing changed configuration %q", want)
		}
	}
	if strings.Contains(text.String(), "难度") {
		t.Fatal("retired difficulty in rule text")
	}
	for offset := 0; offset < len(lines); offset += 9 {
		rows := activityRulesPage(c, offset, name)
		if len(rows) > 10 {
			t.Fatal("unbounded page")
		}
		if _, err := activityPackets(1, strings.Repeat("a", 32), strings.Join(rows, "\n")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestActivityLegacyViewAndRulesRevisionMetadata(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	c, err := f.server.playerStore.GetActivityConfig(t.Context(), activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	s := f.state(t, f.owner)
	old := strings.Join(activityStateRows(c, s, time.Now()), "\n")
	if strings.Contains(old, "\ndates\t") || strings.Contains(old, "\nrule\t") {
		t.Fatal("legacy response changed")
	}
	modern := strings.Join(activityPresentationRows(c), "\n")
	if !strings.Contains(modern, fmt.Sprint(c.EarnEndsAt.Unix())) {
		t.Fatal("drop deadline not supplied")
	}
	// Rule pages contain the revision the client must match before displaying.
	page := activityRulesPage(c, 0, f.server.activityItemName)
	if !strings.HasPrefix(page[0], fmt.Sprintf("rule-page\t%s\t%d\t0\t", c.ID, c.Revision)) {
		t.Fatal(page[0])
	}
}

func TestActivityDefaultRulesPacket(t *testing.T) {
	c := activities.DefaultConfigs()[0]
	c.Revision = 1
	names := map[uint16]string{32005: "糖果", 32006: "礼盒", 32001: "万圣场景背景", 32003: "幻月幽灵", 32004: "水晶南瓜", 28081: "幽糖巫喵", 28082: "绯月魅喵", 28084: "夜幕猫爵", 20065: "炫水晶"}
	name := func(id uint16) string {
		if s := names[id]; s != "" {
			return s
		}
		return fmt.Sprint(id)
	}
	state := activities.State{Balance: 100000, Inventory: map[uint16]uint32{32005: 35, 32006: 18}, DailyCounts: map[string]uint32{"drop:competitive": 2, "drop:boss5": 3, "drop:boss_high": 1}}
	rows := append(activityStateRows(c, state, c.StartsAt.Add(time.Hour), name), activityPresentationRows(c)...)
	if _, err := activityPackets(1, strings.Repeat("a", 32), strings.Join(rows, "\n")); err != nil {
		t.Fatal(err)
	}
	lines := activityRuleLines(c, name)
	out := map[string]string{"view": strings.Join(rows, "\n"), "rules": strings.Join(activityRulesPage(c, 0, name), "\n"), "rulesLast": strings.Join(activityRulesPage(c, len(lines)-9, name), "\n")}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("ACTIVITY_PREVIEW " + string(data))
}

func TestActivityAdventureLegacyRulesShowOnlyEffectiveRoute(t *testing.T) {
	c := activities.DefaultConfigs()[0]
	r := &c.Adventure.Routes[0]
	r.Candy = nil
	r.GiftBox = nil
	r.Levels = []activities.AdventureLevel{
		{Difficulty: 9, Candy: activities.AdventureDropAmount{ChanceBPS: 9999, Quantity: 31}, GiftBox: activities.AdventureDropAmount{ChanceBPS: 9998, Quantity: 32}},
		{Difficulty: 0, Candy: activities.AdventureDropAmount{ChanceBPS: 1717, Quantity: 7}, GiftBox: activities.AdventureDropAmount{ChanceBPS: 4343, Quantity: 3}},
	}
	var b strings.Builder
	for _, line := range activityRuleLines(c, func(id uint16) string { return fmt.Sprint(id) }) {
		b.WriteString(line.text)
	}
	text := b.String()
	if !strings.Contains(text, "17.17%概率，全队7个") || !strings.Contains(text, "43.43%概率，全队3个") || strings.Contains(text, "难度") || strings.Contains(text, "99.99%") {
		t.Fatal(text)
	}
}
