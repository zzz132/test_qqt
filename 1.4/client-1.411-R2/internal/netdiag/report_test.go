package netdiag

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReportSensitiveSentinelsAndHashIntegrity(t *testing.T) {
	rootPath := `C:\Users\海豚爸爸\QQTang-Client`
	username := "SENTINELUSER"
	hostname := "DESKTOP-SENTINEL"
	privatePeer := "192.168.77.88"
	publicPeer := "198.51.100.77"

	report := sampleReport()
	report.ConfigNotes = append(report.ConfigNotes, ConfigNote{Severity: SeverityInfo, Text: "模拟路径泄露：" + rootPath})
	report.Process = ProcessReport{
		Status:    ProcessObserved,
		Instances: []ProcessInstance{{Instance: "inst-ABCDEF", PID: 4242, Component: "Client.exe", CreationTracked: true, FirstRound: 0, LastRound: 4, Samples: 5}},
		TCP: []ProcessTCPObservation{{
			Instance: "inst-ABCDEF", PID: 4242,
			LocalAddress: "local-111111（私有）", LocalPort: 51000,
			RemoteAddress: "peer-222222（公网）", RemotePort: 18443,
			State: "ESTABLISHED", StateLabel: "已建立", Samples: 1,
		}},
	}
	report.Modules[0].SHA256 = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

	secrets := []string{rootPath, username, hostname, "abc"}
	txt := ScrubSecrets(RenderTXT(report), secrets)
	jsonData, err := RenderJSON(report)
	if err != nil {
		t.Fatal(err)
	}
	jsonData = ScrubSecrets(jsonData, secrets)
	if err := ValidateJSON(jsonData); err != nil {
		t.Fatalf("scrubbed JSON is invalid: %v", err)
	}
	for name, data := range map[string][]byte{"txt": txt, "json": jsonData} {
		content := string(data)
		if strings.Contains(content, rootPath) {
			t.Fatalf("%s leaked root path", name)
		}
		for _, sentinel := range []string{username, hostname, privatePeer, publicPeer} {
			if strings.Contains(content, sentinel) {
				t.Fatalf("%s leaked sentinel %q", name, sentinel)
			}
		}
	}
	var parsed struct {
		Modules []ModuleFingerprint `json:"modules"`
	}
	if err := json.Unmarshal(jsonData, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Modules) != 1 || parsed.Modules[0].SHA256 != report.Modules[0].SHA256 {
		t.Fatalf("SHA256 was modified: %+v", parsed.Modules)
	}
	if strings.Contains(string(txt), "全部正常") || strings.Contains(string(txt), "已经修复") {
		t.Fatal("report must not claim everything is fine")
	}
}

func TestSaveReportZipWhitelistAndNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	report := sampleReport()
	txt := RenderTXT(report)
	jsonData, err := RenderJSON(report)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 6, 15, 30, 0, 0, time.Local)
	sequence := []string{"AAAAAA", "AAAAAA", "BBBBBB"}
	calls := 0
	suffix := func() string {
		value := sequence[calls%len(sequence)]
		calls++
		return value
	}
	first, err := SaveReport(report, txt, jsonData, []string{dir}, now, suffix)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SaveReport(report, txt, jsonData, []string{dir}, now, suffix)
	if err != nil {
		t.Fatal(err)
	}
	if first.Base == second.Base || first.ZIPPath == second.ZIPPath {
		t.Fatalf("report overwritten: first=%s second=%s", first.Base, second.Base)
	}
	if _, err := os.Stat(first.ZIPPath); err != nil {
		t.Fatalf("first zip missing: %v", err)
	}
	reader, err := zip.OpenReader(first.ZIPPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	wantNames := []string{first.Base + ".txt", first.Base + ".json"}
	if len(reader.File) != len(wantNames) {
		t.Fatalf("zip entries = %d, want %d", len(reader.File), len(wantNames))
	}
	for index, file := range reader.File {
		if file.Name != wantNames[index] {
			t.Fatalf("zip entry %d = %s, want %s", index, file.Name, wantNames[index])
		}
	}
	txtData, err := os.ReadFile(first.TXTPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(txtData, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("TXT report is missing the UTF-8 BOM")
	}
	jsonBytes, err := os.ReadFile(first.JSONPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateJSON(jsonBytes); err != nil {
		t.Fatalf("saved JSON invalid: %v", err)
	}
}

func TestSaveReportFallsBackWhenFirstDirectoryIsFile(t *testing.T) {
	base := t.TempDir()
	blocked := filepath.Join(base, "blocked")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "reports")
	report := sampleReport()
	txt := RenderTXT(report)
	jsonData, _ := RenderJSON(report)
	result, err := SaveReport(report, txt, jsonData, []string{blocked, target}, time.Now(), func() string { return "CCCCCC" })
	if err != nil {
		t.Fatal(err)
	}
	if !result.UsedFallback || result.Dir != target {
		t.Fatalf("fallback result = %+v, want dir %s", result, target)
	}
	for _, path := range []string{result.TXTPath, result.JSONPath, result.ZIPPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing report file %s: %v", path, err)
		}
	}
}

func TestFirewallUnavailableIsNotReportedAsNoRules(t *testing.T) {
	report := sampleReport()
	report.System.Firewall = &FirewallSummary{
		Profiles:   []FirewallProfile{{Name: "Domain", Enabled: true}},
		RuleQuery:  "unavailable",
		RuleReason: "query_failed",
	}
	for _, conclusion := range BuildConclusions(report) {
		if strings.Contains(conclusion.Title, "未找到") {
			t.Fatalf("unknown firewall state was reported as no rules: %+v", conclusion)
		}
	}
	txt := string(RenderTXT(report))
	if !strings.Contains(txt, "未知") || !strings.Contains(txt, "权限或防火墙服务查询失败") {
		t.Fatalf("firewall unknown state not rendered clearly: %s", txt)
	}
}

func TestFirewallBlockRulesNotMaskedByAllowRules(t *testing.T) {
	report := sampleReport()
	enabled := true
	allowRules := make([]FirewallRule, 0, 8)
	for i := 0; i < 8; i++ {
		allowRules = append(allowRules, FirewallRule{Component: "Client.exe", Direction: "Inbound", Action: "Allow", Profile: "Any", Enabled: true})
	}
	report.System.Firewall = &FirewallSummary{
		Profiles:          []FirewallProfile{{Name: "Domain", Enabled: enabled}},
		MatchingRules:     allowRules,
		RuleQuery:         "partial",
		RuleReason:        "truncated",
		RuleCount:         12,
		AllowRules:        9,
		BlockRules:        3,
		BlockRulesEnabled: 2,
	}
	foundBlock := false
	for _, conclusion := range BuildConclusions(report) {
		if strings.Contains(conclusion.Title, "阻止") {
			foundBlock = true
			joined := strings.Join(conclusion.Observed, " ")
			if !strings.Contains(joined, "阻止 3") || !strings.Contains(joined, "启用中的阻止规则 2") {
				t.Fatalf("block counts missing: %+v", conclusion)
			}
		}
	}
	if !foundBlock {
		t.Fatal("enabled block rules were masked by the allow-rule list")
	}
	txt := string(RenderTXT(report))
	if !strings.Contains(txt, "阻止 3") || !strings.Contains(txt, "查询不完整") {
		t.Fatalf("report does not show block counts and partial status: %s", txt)
	}
}

func TestApplyPSSystemMapsRuleStatus(t *testing.T) {
	report := SystemReport{}
	count, allow, block, blockEnabled := 12, 9, 3, 2
	parsed := &psSystem{
		FWRuleStatus:   "partial",
		FWRuleReason:   "truncated",
		FWRuleCount:    &count,
		FWAllowCount:   &allow,
		FWBlockCount:   &block,
		FWBlockEnabled: &blockEnabled,
	}
	applyPSSystem(&report, parsed)
	if report.Firewall == nil {
		t.Fatal("firewall section missing")
	}
	if report.Firewall.RuleQuery != "partial" || report.Firewall.RuleReason != "truncated" {
		t.Fatalf("rule status = %+v", report.Firewall)
	}
	if report.Firewall.BlockRulesEnabled != 2 {
		t.Fatalf("block enabled count = %d", report.Firewall.BlockRulesEnabled)
	}
}
