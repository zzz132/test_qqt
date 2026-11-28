package probe

import (
	"encoding/json"
	"fmt"
	"qqtang/internal/game/activities"
	"strings"
	"testing"
	"time"
)

func TestLuckyRulesFollowSavedGMConfiguration(t *testing.T) {
	f := activityWireServer(t)
	c, err := f.server.playerStore.GetActivityConfig(t.Context(), activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	c.Title = "新一期欢乐星"
	c.Lottery.Price = 6789
	c.Lottery.FirstRarePity = 77
	c.Lottery.RarePrizeID = "satan-bubble"
	for i := range c.Lottery.Prizes {
		if c.Lottery.Prizes[i].ID == "satan-bubble" {
			c.Lottery.Prizes[i].Title = "新保底奖励"
		}
	}
	c.ClaimEndsAt = c.ClaimEndsAt.Add(24 * time.Hour)
	c.EarnEndsAt = c.ClaimEndsAt
	c.Description = "过期文案：5000糖币、200抽、霜月猫爵、0.5%"
	if _, err = f.server.playerStore.SaveActivityConfig(t.Context(), c, "gm-lucky-rules"); err != nil {
		t.Fatal(err)
	}
	c, err = f.server.playerStore.GetActivityConfig(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	text := ""
	lines := activityRuleLines(c, f.server.activityItemName)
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
			t.Fatalf("overflow: %q", line.text)
		}
		text += line.text
	}
	for _, want := range []string{"6789", "前76抽", "第77抽必得新保底奖励", c.ClaimEndsAt.In(activities.Beijing).Format("2006/01/02 15:04"), "提前获得", "仍可重复"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	for _, old := range []string{"5000", "200抽", "霜月猫爵", "0.5%", "对局掉落", "兑换截止"} {
		if strings.Contains(text, old) {
			t.Errorf("stale/non-lottery text %q", old)
		}
	}
	for offset := 0; offset < len(lines); offset += 9 {
		page := activityRulesPage(c, offset, f.server.activityItemName)
		if len(page) > 10 || !strings.HasPrefix(page[0], fmt.Sprintf("rule-page\t%s\t%d\t", c.ID, c.Revision)) {
			t.Fatal(page)
		}
		if _, err := activityPackets(1, strings.Repeat("a", 32), strings.Join(page, "\n")); err != nil {
			t.Fatal(err)
		}
	}
	c.Lottery.FirstRarePity = 1
	c.ClaimEnabled = false
	text = ""
	for _, line := range activityRuleLines(c, f.server.activityItemName) {
		text += line.text
	}
	if strings.Contains(text, "前0抽") || !strings.Contains(text, "第1抽必得") || !strings.Contains(text, "抽奖当前已暂停") {
		t.Fatal(text)
	}
}

func TestLuckyRulesPreviewPacket(t *testing.T) {
	c := activities.DefaultConfigs()[1]
	c.Revision = 1
	name := func(id uint16) string { return fmt.Sprintf("物品%d", id) }
	lines := activityRuleLines(c, name)
	pages := []string{}
	for offset := 0; ; offset = min(offset+9, len(lines)-9) {
		pages = append(pages, strings.Join(activityRulesPage(c, offset, name, true), "\n"))
		if offset+9 >= len(lines) {
			break
		}
	}
	data, err := json.Marshal(map[string]any{"rules": pages[0], "rulesLast": pages[len(pages)-1], "pages": pages})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("LUCKY_RULES_PREVIEW " + string(data))
}
