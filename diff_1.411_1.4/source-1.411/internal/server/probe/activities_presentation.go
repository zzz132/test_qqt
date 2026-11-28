package probe

import (
	"qqtang/internal/game/activities"
	"qqtang/internal/game/activitypresentation"
)

// Opt-in UI metadata keeps QQTACT1 replies compatible with older clients.
func activityPresentationRows(c activities.Config) []string {
	rows := []string{activityRow("dates", c.StartsAt.Unix(), c.EarnEndsAt.Unix(), c.ClaimEndsAt.Unix())}
	if c.Convert != nil {
		rows = append(rows, activityRow("cashout-window", c.Convert.StartsAt.Unix(), c.Convert.EndsAt.Unix()))
	}
	for _, d := range c.DropSources {
		prefix := map[string]string{"competitive": "竞技", "boss5": "挑战", "boss_high": "挑战"}[d.Source]
		if prefix == "" {
			prefix = d.Source
		}
		rows = append(rows, activityRow("quota-item", d.Source, d.ItemID, prefix))
	}
	return rows
}

type activityRuleLine struct {
	style   int
	heading bool
	text    string
}

// Wrap by GBK display cells, not UTF-8 bytes. The native 12px font uses
// six-pixel Latin cells and twelve-pixel Chinese glyphs in a 267px viewport.
func activityRuleLines(c activities.Config, name func(uint16) string) []activityRuleLine {
	d, err := activitypresentation.Render(c, c.Notice, name)
	if err != nil {
		return []activityRuleLine{{text: "公告配置暂不可用，请联系管理员。"}}
	}
	out := make([]activityRuleLine, 0, len(d.Lines))
	for _, line := range d.Lines {
		out = append(out, activityRuleLine{heading: line.Style > 0, text: line.Text, style: line.Style})
	}
	return out
}

func activityRulesPage(c activities.Config, offset int, name func(uint16) string, noticeV1 ...bool) []string {
	lines := activityRuleLines(c, name)
	offset = max(0, min(offset, max(0, len(lines)-9)))
	rows := []string{activityRow("rule-page", c.ID, c.Revision, offset, len(lines))}
	for _, line := range lines[offset:min(offset+9, len(lines))] {
		rows = append(rows, activityRow("rule", flag(line.heading), line.text))
	}
	if c.Notice != nil && len(noticeV1) > 0 && noticeV1[0] {
		if d, err := activitypresentation.Render(c, c.Notice, name); err == nil {
			rows = append(rows, activityRow("rule-title", d.Title))
		}
		for i, line := range lines[offset:min(offset+9, len(lines))] {
			if line.style == 2 {
				rows = append(rows, activityRow("rule-emphasis", i))
			}
		}
	}
	return rows
}
