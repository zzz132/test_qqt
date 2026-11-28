package probe

import (
	"qqtang/internal/game/activities"
	"qqtang/internal/game/activitypresentation"
	"strings"
	"testing"
)

func TestActivityNoticeProtocolCompatibilityAndPublishedPaging(t *testing.T) {
	c := activities.DefaultConfigs()[1]
	c.Revision = 8
	c.Notice = &activities.NoticeDocument{Title: "圣诞公告", Blocks: []activities.NoticeBlock{{Kind: "emphasis", Text: strings.Repeat("节日快乐", 30)}, {Kind: "rules", Module: "pity"}}}
	c.NoticeDraft = &activities.NoticeDocument{Title: "未发布", Blocks: []activities.NoticeBlock{{Kind: "body", Text: "不能显示"}}}
	name := func(uint16) string { return "道具" }
	legacy := strings.Join(activityRulesPage(c, 0, name), "\n")
	if strings.Contains(legacy, "rule-title") || strings.Contains(legacy, "rule-emphasis") || strings.Contains(legacy, "不能显示") {
		t.Fatal(legacy)
	}
	d, err := activitypresentation.Render(c, c.Notice, name)
	if err != nil {
		t.Fatal(err)
	}
	for offset := 0; offset < len(d.Lines); offset += 9 {
		rows := activityRulesPage(c, offset, name, true)
		packet := strings.Join(rows, "\n")
		if !strings.Contains(packet, "rule-title\t圣诞公告") {
			t.Fatal(packet)
		}
		if _, err := activityPackets(1, strings.Repeat("a", 32), packet); err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, r := range rows {
			if strings.HasPrefix(r, "rule\t") {
				count++
			}
		}
		if count > 9 {
			t.Fatal("oversized page")
		}
	}
	if !strings.Contains(strings.Join(activityRulesPage(c, 0, name, true), "\n"), "rule-emphasis\t0") {
		t.Fatal("emphasis lost")
	}
}
