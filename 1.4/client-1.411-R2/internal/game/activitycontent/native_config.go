package activitycontent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"io"
	"regexp"
	"strings"
)

func extended(c Catalog) bool {
	for _, x := range c.Items {
		if x.Pet != nil || len(x.Actions) > 0 || x.Category != "platform" && x.Category != "bg" && x.Category != "bomb" {
			return true
		}
	}
	return false
}
func DecodeDefinitions(b []byte) (Catalog, error) {
	var c Catalog
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e := d.Decode(&c); e != nil {
		return c, e
	}
	if d.Decode(new(any)) != io.EOF {
		return c, fmt.Errorf("物品配置包含多份数据")
	}
	return c, c.Validate(nil)
}

const petBegin = "; QQT downloaded pets BEGIN"
const petEnd = "; QQT downloaded pets END"

// NativePetConfig changes only our generated block. No downloaded script or
// arbitrary INI is accepted. All legacy species and global growth tables remain.
func NativePetConfig(original []byte, c Catalog) ([]byte, error) {
	text, e := simplifiedchinese.GBK.NewDecoder().Bytes(original)
	if e != nil {
		return nil, e
	}
	s := string(text)
	begin, end := strings.Index(s, petBegin), strings.Index(s, petEnd)
	if begin >= 0 || end >= 0 {
		if begin < 0 || end < begin || strings.Contains(s[end+len(petEnd):], petBegin) {
			return nil, fmt.Errorf("下载宠物配置块不完整")
		}
		s = s[:begin] + s[end+len(petEnd):]
	}
	var out strings.Builder
	for _, x := range c.Items {
		if x.Pet == nil {
			continue
		}
		pattern := regexp.MustCompile(fmt.Sprintf(`(?im)^\s*\[Pet%d\]\s*$`, x.ID))
		if pattern.MatchString(s) {
			return nil, fmt.Errorf("宠物类型%d与原配置冲突", x.ID)
		}
		m := x.Models()
		fmt.Fprintf(&out, "; %s\r\n[Pet%d]\r\nLevel1 = %d\r\nLevel4 = %d\r\nLevel7 = %d\r\nIdleMS = %d\r\nWalkMS = %d\r\n\r\n", x.Name, x.ID, m[0], m[1], m[2], x.Pet.IdleMS, x.Pet.WalkMS)
	}
	if out.Len() == 0 && begin < 0 {
		return original, nil
	}
	s = strings.TrimRight(s, "\r\n") + "\r\n"
	if out.Len() > 0 {
		s += "\r\n" + petBegin + "\r\n" + out.String() + petEnd + "\r\n"
	}
	return simplifiedchinese.GBK.NewEncoder().Bytes([]byte(s))
}
