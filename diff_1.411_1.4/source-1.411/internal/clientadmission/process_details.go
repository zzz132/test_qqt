package clientadmission

import (
	"fmt"
	"strings"
	"unicode"
)

const maxProcessIssues = 8
const maxProcessIssueName = 80

// ProcessIssue identifies only a process that blocked this local check.
// Name is a basename obtained from Windows, not a guessed name or command line.
type ProcessIssue struct {
	PID           uint32  `json:"pid"`
	Name          string  `json:"name,omitempty"`
	Stage         string  `json:"stage"`
	Error         string  `json:"error"`
	Image         string  `json:"image,omitempty"`
	ImageStage    string  `json:"image_stage,omitempty"`
	ImageRVA      *uint32 `json:"image_rva,omitempty"`
	ImageReadSize uint32  `json:"image_read_size,omitempty"`
}

type processIssueCollector struct {
	seen    map[uint32]struct{}
	rows    []ProcessIssue
	omitted int
}

func newProcessIssueCollector() *processIssueCollector {
	return &processIssueCollector{seen: make(map[uint32]struct{})}
}

func processIssueName(value string) string {
	value = strings.ReplaceAll(value, `\`, "/")
	if at := strings.LastIndexByte(value, '/'); at >= 0 {
		value = value[at+1:]
	}
	var out []rune
	for _, r := range value {
		if len(out) == maxProcessIssueName {
			break
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			r = '?'
		}
		out = append(out, r)
	}
	return strings.TrimSpace(string(out))
}

func (c *processIssueCollector) add(issue ProcessIssue) {
	if issue.PID == 0 {
		return
	}
	if _, exists := c.seen[issue.PID]; exists {
		return
	}
	c.seen[issue.PID] = struct{}{}
	if len(c.rows) == maxProcessIssues {
		c.omitted++
		return
	}
	issue.Name = processIssueName(issue.Name)
	issue.Image = processIssueName(issue.Image)
	c.rows = append(c.rows, issue)
}

func (c *processIssueCollector) attach(r Report) Report {
	r.ProcessIssues = append([]ProcessIssue(nil), c.rows...)
	r.AdditionalProcesses = c.omitted
	return r
}

func (r Report) ProcessIssueSummary() string {
	var rows []string
	for i, issue := range r.ProcessIssues {
		if i >= maxProcessIssues {
			break
		}
		if issue.PID == 0 {
			continue
		}
		name := processIssueName(issue.Name)
		if name == "" {
			name = "名称无法读取"
		}
		stage := map[string]string{"process_open": "进程读取", "identity_query": "身份读取", "image_list": "映像/模块列表", "image_read": "映像文件读取", "restricted_runtime": "已确认受限运行库"}[issue.Stage]
		if stage == "" {
			stage = "检查未完成"
		}
		code := issue.Error
		if len(code) > 96 || strings.ContainsAny(code, "\r\n\\/\x00") {
			code = "other_inspection_error"
		}
		if code == "os_error_5" {
			code = "权限不足，os_error_5"
		}
		detail := fmt.Sprintf("%s（PID %d）：%s，%s", name, issue.PID, stage, code)
		if image := processIssueName(issue.Image); image != "" {
			detail += "，文件 " + image
		}
		if phase := map[string]string{"pe_header": "PE头", "imports": "导入表", "exports": "导出表", "static": "运行库结构", "resource": "图片与字体格式"}[issue.ImageStage]; phase != "" {
			detail += "，阶段 " + phase
		}
		if issue.ImageRVA != nil {
			detail += fmt.Sprintf("，RVA 0x%08X，读取 %d 字节", *issue.ImageRVA, issue.ImageReadSize)
		}
		rows = append(rows, detail)
	}
	return strings.Join(rows, "\n")
}

func (r Report) processIssueMessage() string {
	text := r.ProcessIssueSummary()
	if text == "" {
		return ""
	}
	text = "\n请手动关闭下列进程后重新检查（仅列本次检查失败或已确认受限的进程）：\n" + text
	if r.AdditionalProcesses > 0 {
		text += fmt.Sprintf("\n另有 %d 个进程未完成检查；先处理以上进程后再重试。", r.AdditionalProcesses)
	}
	return text + "\n名称无法读取时，可在任务管理器的 PID 列定位；不要仅因无法读取就认定其违规。"
}
