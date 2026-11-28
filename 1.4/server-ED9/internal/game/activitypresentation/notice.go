// Package activitypresentation is shared by the game protocol and GM preview.
package activitypresentation

import (
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/activities"
	"strings"
	"time"
)

type Line struct {
	Style  int    `json:"style"`
	Text   string `json:"text"`
	Module string `json:"-"`
}
type Document struct {
	Title     string            `json:"title"`
	Lines     []Line            `json:"lines"`
	Variables map[string]string `json:"variables"`
}

func Variables(c activities.Config, name func(uint16) string) map[string]string {
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return "未设置"
		}
		return t.In(activities.Beijing).Format("2006/01/02 15:04")
	}
	v := map[string]string{"活动名称": c.Title, "开始时间": stamp(c.StartsAt), "获取截止": stamp(c.EarnEndsAt), "兑换截止": stamp(c.ClaimEndsAt)}
	if c.Login != nil {
		v["每日领取数量"] = fmt.Sprint(c.Login.Quantity)
		v["材料名称"] = name(c.Login.ItemID)
	}
	if c.Buy != nil {
		v["购买单价"] = fmt.Sprint(c.Buy.UnitPrice)
		v["每日限购"] = fmt.Sprint(c.Buy.DailyLimit)
		if _, ok := v["材料名称"]; !ok {
			v["材料名称"] = name(c.Buy.ItemID)
		}
	}
	if l := c.Lottery; l != nil {
		v["单抽价格"] = fmt.Sprint(l.Price)
		v["十连价格"] = fmt.Sprint(uint64(l.Price) * 10)
		v["保底次数"] = fmt.Sprint(l.FirstRarePity)
		for _, p := range l.Prizes {
			if p.ID == l.RarePrizeID {
				v["保底奖励"] = p.Title
			}
		}
	}
	return v
}
func Expand(s string, v map[string]string) (string, error) {
	var err error
	out := activities.NoticeToken.ReplaceAllStringFunc(s, func(token string) string {
		key := strings.TrimSuffix(strings.TrimPrefix(token, "【"), "】")
		value, ok := v[key]
		if !ok {
			err = fmt.Errorf("变量 %s 缺少对应玩法配置", token)
		}
		return value
	})
	return out, err
}
func wrap(text string, style int, module string) []Line {
	out := []Line{}
	for _, paragraph := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line := ""
		cells := 0
		for _, r := range paragraph {
			if r == '\t' {
				r = ' '
			}
			w := 1
			if r > 127 {
				w = 2
			}
			if cells+w > 42 {
				out = append(out, Line{style, line, module})
				line = ""
				cells = 0
			}
			line += string(r)
			cells += w
		}
		if line != "" {
			out = append(out, Line{style, line, module})
		}
	}
	return out
}
func Render(c activities.Config, d *activities.NoticeDocument, name func(uint16) string) (Document, error) {
	title := c.Title
	if encoded, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(title)); err == nil && len(encoded) > 30 {
		title = ""
		cells := 0
		for _, r := range c.Title {
			w := 1
			if r > 127 {
				w = 2
			}
			if cells+w > 28 {
				break
			}
			title += string(r)
			cells += w
		}
		title += "…"
	}
	result := Document{Title: title + " · 规则", Variables: Variables(c, name)}
	c.Notice = d
	c.NoticeDraft = nil
	auto := automaticLines(c, name)
	if d == nil {
		result.Lines = auto
		return result, nil
	}
	check := c
	check.Notice = d
	check.NoticeDraft = nil
	if err := check.ValidateNotices(); err != nil {
		return result, err
	}
	if strings.TrimSpace(d.Title) != "" {
		title, err := Expand(d.Title, result.Variables)
		if err != nil {
			return result, err
		}
		result.Title = title
	}
	if b, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(result.Title)); err != nil || len(b) > 44 {
		return result, fmt.Errorf("弹窗标题展开后最多 22 个汉字（44 个半角字符）")
	}
	for _, block := range d.Blocks {
		if block.Kind == "rules" {
			for _, line := range auto {
				if line.Module == block.Module {
					result.Lines = append(result.Lines, line)
				}
			}
			continue
		}
		text, err := Expand(block.Text, result.Variables)
		if err != nil {
			return result, err
		}
		style := 0
		if block.Kind == "heading" {
			style = 1
		}
		if block.Kind == "emphasis" {
			style = 2
		}
		result.Lines = append(result.Lines, wrap(text, style, "")...)
	}
	if len(result.Lines) == 0 || len(result.Lines) > 1024 {
		return result, fmt.Errorf("公告展开后需包含 1～1024 行内容")
	}
	return result, nil
}
