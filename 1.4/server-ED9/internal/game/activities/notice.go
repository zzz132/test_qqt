package activities

import (
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Drafts and published documents are independent snapshots within the existing
// versioned configuration. Saving a draft never changes the published document.
type NoticeDocument struct {
	Title  string        `json:"title"`
	Blocks []NoticeBlock `json:"blocks"`
}
type NoticeBlock struct {
	Kind   string `json:"kind"` // heading, body, emphasis, rules
	Text   string `json:"text,omitempty"`
	Module string `json:"module,omitempty"`
}

var NoticeModules = []string{"time", "daily", "drops", "adventure", "pickup", "offers", "convert", "cleanup", "lottery", "pity", "prizes"}
var NoticeVariableNames = []string{"活动名称", "开始时间", "获取截止", "兑换截止", "每日领取数量", "材料名称", "购买单价", "每日限购", "单抽价格", "十连价格", "保底次数", "保底奖励"}
var NoticeToken = regexp.MustCompile(`【([^【】]+)】`)

func (c Config) ValidateNotices() error {
	for _, d := range []*NoticeDocument{c.Notice, c.NoticeDraft} {
		if d == nil {
			continue
		}
		if len(d.Blocks) == 0 || len(d.Blocks) > 48 {
			return fmt.Errorf("公告需包含 1～48 个段落或规则模块: %w", ErrInvalid)
		}
		check := func(s string, limit int) error {
			if !utf8.ValidString(s) || len(s) > limit {
				return fmt.Errorf("公告文字过长或编码无效: %w", ErrInvalid)
			}
			for _, r := range s {
				if (unicode.IsControl(r) && r != '\n') || r == '<' || r == '>' || r == '|' {
					return fmt.Errorf("公告只支持纯文本，不支持 HTML 或控制字符: %w", ErrInvalid)
				}
			}
			if strings.ContainsRune(s, '€') {
				return fmt.Errorf("公告包含游戏字库不支持的欧元符号: %w", ErrInvalid)
			}
			if _, err := simplifiedchinese.GBK.NewEncoder().String(s); err != nil {
				return fmt.Errorf("公告含游戏字库无法显示的字符: %w", ErrInvalid)
			}
			for _, m := range NoticeToken.FindAllStringSubmatch(s, -1) {
				ok := false
				for _, key := range NoticeVariableNames {
					if key == m[1] {
						ok = true
					}
				}
				if !ok {
					return fmt.Errorf("未知公告变量 %s: %w", m[0], ErrInvalid)
				}
			}
			rest := NoticeToken.ReplaceAllString(s, "")
			if strings.ContainsAny(rest, "【】") {
				return fmt.Errorf("公告变量括号未配对: %w", ErrInvalid)
			}
			return nil
		}
		if strings.Contains(d.Title, "\n") {
			return fmt.Errorf("公告标题不能换行: %w", ErrInvalid)
		}
		if err := check(d.Title, 160); err != nil {
			return err
		}
		total := len(d.Title)
		seen := map[string]bool{}
		for _, b := range d.Blocks {
			switch b.Kind {
			case "heading", "body", "emphasis":
				if strings.TrimSpace(b.Text) == "" || b.Module != "" {
					return fmt.Errorf("公告文字段落不能为空或含规则模块: %w", ErrInvalid)
				}
				if err := check(b.Text, 4000); err != nil {
					return err
				}
				total += len(b.Text)
			case "rules":
				ok := false
				for _, m := range NoticeModules {
					if m == b.Module {
						ok = true
					}
				}
				if !ok || seen[b.Module] || b.Text != "" {
					return fmt.Errorf("规则模块无效或重复: %w", ErrInvalid)
				}
				seen[b.Module] = true
			default:
				return fmt.Errorf("不支持的公告段落类型: %w", ErrInvalid)
			}
		}
		if total > 24000 {
			return fmt.Errorf("公告正文总长度超过限制: %w", ErrInvalid)
		}
	}
	return nil
}
