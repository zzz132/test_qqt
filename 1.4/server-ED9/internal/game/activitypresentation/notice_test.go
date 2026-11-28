package activitypresentation

import (
	"encoding/json"
	"os"
	"qqtang/internal/game/activities"
	"strings"
	"testing"
)

func TestNoticeVariablesAndModuleOrder(t *testing.T) {
	c := activities.DefaultConfigs()[1]
	d := &activities.NoticeDocument{Title: "圣诞欢乐星", Blocks: []activities.NoticeBlock{{Kind: "heading", Text: "欢迎参加【活动名称】"}, {Kind: "emphasis", Text: "每抽【单抽价格】糖币，第【保底次数】抽必得【保底奖励】。"}, {Kind: "rules", Module: "pity"}, {Kind: "rules", Module: "time"}}}
	first, err := Render(c, d, func(id uint16) string { return "材料" })
	if err != nil {
		t.Fatal(err)
	}
	if first.Title != d.Title || first.Lines[1].Style != 2 || !strings.Contains(first.Lines[1].Text, "5000") {
		t.Fatal(first)
	}
	c.Lottery.Price = 6000
	c.Lottery.FirstRarePity = 100
	second, err := Render(c, d, func(id uint16) string { return "材料" })
	if err != nil {
		t.Fatal(err)
	}
	joined := ""
	for _, l := range second.Lines {
		joined += l.Text
		cells := 0
		for _, r := range l.Text {
			if r > 127 {
				cells += 2
			} else {
				cells++
			}
		}
		if cells > 42 {
			t.Fatal(l)
		}
	}
	if !strings.Contains(joined, "6000") || !strings.Contains(joined, "第100抽") || strings.Contains(joined, "第200抽") {
		t.Fatal(joined)
	}
	if strings.Index(joined, "首次保底") > strings.Index(joined, "活动时间") {
		t.Fatal("module order lost")
	}
	for _, line := range second.Lines {
		if line.Module == "lottery" {
			t.Fatal("hidden module shown")
		}
	}
}
func TestNoticeRejectsUnsupportedAndUnresolvedText(t *testing.T) {
	c := activities.DefaultConfigs()[1]
	for _, text := range []string{"😀", "€", "<script>", "未关闭【单抽价格", "【不存在】", "【每日领取数量】"} {
		d := &activities.NoticeDocument{Blocks: []activities.NoticeBlock{{Kind: "body", Text: text}}}
		if _, err := Render(c, d, func(uint16) string { return "道具" }); err == nil {
			t.Fatalf("accepted %q", text)
		}
	}
	d := &activities.NoticeDocument{Title: strings.Repeat("长", 23), Blocks: []activities.NoticeBlock{{Kind: "body", Text: "正常"}}}
	if _, err := Render(c, d, func(uint16) string { return "道具" }); err == nil {
		t.Fatal("long title accepted")
	}
}
func TestNoticeDraftIsNotDisplayedAndPreviewExport(t *testing.T) {
	c := activities.DefaultConfigs()[1]
	c.NoticeDraft = &activities.NoticeDocument{Title: "圣诞庆典公告", Blocks: []activities.NoticeBlock{{Kind: "heading", Text: "圣诞快乐"}, {Kind: "body", Text: "欢迎参加本期活动，领取属于你的节日礼物。"}, {Kind: "emphasis", Text: "每抽【单抽价格】糖币，首次最多【保底次数】抽获得【保底奖励】。"}, {Kind: "rules", Module: "time"}, {Kind: "rules", Module: "lottery"}, {Kind: "rules", Module: "pity"}, {Kind: "rules", Module: "prizes"}}}
	live, err := Render(c, c.Notice, func(uint16) string { return "道具" })
	if err != nil {
		t.Fatal(err)
	}
	if live.Title == c.NoticeDraft.Title {
		t.Fatal("draft leaked")
	}
	preview, err := Render(c, c.NoticeDraft, func(uint16) string { return "测试道具" })
	if err != nil {
		t.Fatal(err)
	}
	if file := os.Getenv("QQT_NOTICE_PREVIEW_EXPORT"); file != "" {
		b, _ := json.Marshal(map[string]any{"config": c, "document": c.NoticeDraft, "preview": preview})
		if err := os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNoticeAutomaticRulesUseConfiguredPoolNamesAndAllBosses(t *testing.T) {
	c := activities.DefaultConfigs()[0]
	c.DropSources[1].PoolName = "圣诞糖果额度"
	c.DropSources[2].PoolName = "圣诞礼盒额度"
	d := &activities.NoticeDocument{Blocks: []activities.NoticeBlock{{Kind: "rules", Module: "drops"}, {Kind: "rules", Module: "adventure"}}}
	result, err := Render(c, d, func(uint16) string { return "材料" })
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, l := range result.Lines {
		text.WriteString(l.Text)
	}
	for _, want := range []string{"圣诞糖果额度", "圣诞礼盒额度", "虎克", "鲁尼", "必须超过30秒", "换BOSS不重置"} {
		if !strings.Contains(text.String(), want) {
			t.Fatal("missing", want, text.String())
		}
	}
}
