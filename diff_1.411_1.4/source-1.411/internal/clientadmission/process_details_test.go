package clientadmission

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestAdmissionProcessDetailsBoundedLocalMessageAndRoundTrip(t *testing.T) {
	c := newProcessIssueCollector()
	for n := uint32(1); n <= 14; n++ {
		c.add(ProcessIssue{PID: n, Name: `C:\private\user\` + strings.Repeat("名", 120) + ".exe\n", Stage: "process_open", Error: "os_error_5"})
		c.add(ProcessIssue{PID: n, Name: "duplicate.exe", Stage: "identity_query", Error: "os_error_5"})
	}
	r := c.attach(Report{Verdict: Incomplete, Reason: "process_snapshot_unavailable"})
	if r.Allowed() || len(r.ProcessIssues) != 8 || r.AdditionalProcesses != 6 {
		t.Fatalf("%+v", r)
	}
	for _, issue := range r.ProcessIssues {
		if utf8.RuneCountInString(issue.Name) > 80 || strings.ContainsAny(issue.Name, "\\/\r\n") {
			t.Fatalf("unsafe name %+v", issue)
		}
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Report
	if err = json.Unmarshal(raw, &decoded); err != nil || decoded.Message() != r.Message() {
		t.Fatalf("roundtrip: %v", err)
	}
	message := r.Message()
	if !strings.Contains(message, "手动关闭") || !strings.Contains(message, "PID 8") || !strings.Contains(message, "权限不足") || !strings.Contains(message, "另有 6") || strings.Contains(message, "PID 9") || strings.Contains(message, "private") || strings.Contains(message, "外挂") {
		t.Fatal(message)
	}
}

func TestAdmissionProcessDetailsUnknownNameAndVerdictsRemainDistinct(t *testing.T) {
	c := newProcessIssueCollector()
	c.add(ProcessIssue{PID: 77, Stage: "image_list", Error: "os_error_5"})
	r := c.attach(Report{Verdict: Incomplete})
	if !strings.Contains(r.Message(), "名称无法读取（PID 77）") || strings.Contains(r.Message(), "unknown.exe") {
		t.Fatal(r.Message())
	}
	r.Verdict = Clear
	if !r.Allowed() || r.Message() != "" {
		t.Fatal(r)
	}
	r.Verdict = Denied
	if r.Allowed() || !strings.Contains(r.Message(), "受限模块") {
		t.Fatal(r.Message())
	}
	if (Report{Verdict: Incomplete}).Message() != "运行环境检查未完成，尚不能启动游戏。这不代表检测到受限程序；请重新检查并启动，若仍失败请提供诊断日志。" {
		t.Fatal("generic fallback changed")
	}
	if fmt.Sprint(c.rows[0].PID) != "77" {
		t.Fatal("PID lost")
	}
}

func TestAdmissionImageDetailsAreBoundedBasenamesAndRoundTrip(t *testing.T) {
	rva := uint32(0x12345000)
	c := newProcessIssueCollector()
	c.add(ProcessIssue{PID: 91, Name: `C:\private\host.exe`, Stage: "image_read", Error: "image_RVA_unavailable", Image: `C:\private\images\ordinary.dll`, ImageStage: "imports", ImageRVA: &rva, ImageReadSize: 20})
	r := c.attach(Report{Verdict: Incomplete, Reason: "image_inspection_unavailable"})
	text := r.ProcessIssueSummary()
	for _, want := range []string{"host.exe", "PID 91", "ordinary.dll", "导入表", "RVA 0x12345000", "读取 20 字节"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw), "private") || strings.ContainsAny(text, "\\/\r\n") {
		t.Fatalf("local filename diagnosis leaked a path: %s %v", raw, err)
	}
	var decoded Report
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded.Allowed() || decoded.Message() != r.Message() {
		t.Fatalf("diagnosis roundtrip changed policy: %+v %v", decoded, err)
	}
	decoded.ProcessIssues[0].Image = `C:\private\` + strings.Repeat("名", 200) + "\n\u202e.dll"
	decoded.ProcessIssues[0].ImageStage = "untrusted\nphase"
	text = decoded.ProcessIssueSummary()
	if strings.Contains(text, "private") || strings.ContainsAny(text, "\\/\r\n\u202e") || strings.Contains(text, "untrusted") || utf8.RuneCountInString(processIssueName(decoded.ProcessIssues[0].Image)) > maxProcessIssueName {
		t.Fatal(text)
	}
}
