package netdiag

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func findFileStatus(files []FileStatus, file string) (FileStatus, bool) {
	for _, item := range files {
		if item.File == file {
			return item, true
		}
	}
	return FileStatus{}, false
}

func TestLoadConfigDedupesAndBuildsPlans(t *testing.T) {
	_, root, final := fixtureRoot(t, defaultFixtureFiles())
	loaded := LoadConfig(root, final)
	for _, file := range loaded.Files {
		if file.Status != FileOK {
			t.Fatalf("%s status = %s, want ok", file.File, file.Status)
		}
	}
	if len(loaded.Endpoints) != 4 {
		t.Fatalf("endpoints = %d, want 4: %+v", len(loaded.Endpoints), loaded.Endpoints)
	}
	aliaser, err := NewAliaser()
	if err != nil {
		t.Fatal(err)
	}
	resolutions := ResolveEndpoints(context.Background(), loaded, aliaser)
	plans := SelectProbePlans(loaded, resolutions)
	if len(plans) != 3 {
		t.Fatalf("probe plans = %d, want 3", len(plans))
	}
	for _, note := range loaded.Notes {
		if note.Severity == SeverityWarn {
			t.Fatalf("unexpected warning for consistent config: %s", note.Text)
		}
	}
}

func TestDomainResolvingToSameIPv4IsNotMismatch(t *testing.T) {
	files := defaultFixtureFiles()
	files["configs/network.json"] = `{"schema_version":3,"client_server_ip":"game.example"}`
	files["runtime/client-patched/p2psvrInfo.ini"] = "[public]\r\ntcpip=203.0.113.10\r\ntcpport=18443\r\nudpip=203.0.113.10\r\nudpport=18000\r\nstunip=203.0.113.10\r\nstunport=18000\r\n"
	_, root, final := fixtureRoot(t, files)
	loaded := LoadConfig(root, final)
	aliaser, _ := NewAliaser()
	lookup := func(ctx context.Context, host string) ([]netip.Addr, error) {
		if host != "game.example" {
			return nil, errors.New("unexpected host")
		}
		return []netip.Addr{netip.MustParseAddr("203.0.113.10")}, nil
	}
	resolutions := resolveEndpointsWith(context.Background(), loaded, aliaser, lookup)
	notes := CompareChannelAddresses(loaded, resolutions)
	for _, note := range notes {
		if strings.Contains(note.Text, "可能错配") {
			t.Fatalf("domain and IPv4 resolving to the same address must not be a mismatch: %s", note.Text)
		}
	}
}

func TestUDPMismatchIsReportedWithoutClaimingFailure(t *testing.T) {
	files := defaultFixtureFiles()
	files["runtime/client-patched/p2psvrInfo.ini"] = "[public]\r\ntcpip=203.0.113.10\r\ntcpport=18443\r\nudpip=203.0.113.11\r\nudpport=18000\r\nstunip=203.0.113.10\r\nstunport=18000\r\n"
	_, root, final := fixtureRoot(t, files)
	loaded := LoadConfig(root, final)
	aliaser, _ := NewAliaser()
	resolutions := ResolveEndpoints(context.Background(), loaded, aliaser)
	notes := CompareChannelAddresses(loaded, resolutions)
	if !hasNote(notes, SeverityNotice, "P2P UDP") || !hasNote(notes, SeverityNotice, "可能错配") {
		t.Fatalf("missing UDP mismatch notice: %+v", notes)
	}
	for _, note := range notes {
		if strings.Contains(note.Text, "STUN UDP") {
			t.Fatalf("STUN should match the launcher target: %s", note.Text)
		}
	}
}

func TestDNSFailureOnlySaysNotCompared(t *testing.T) {
	files := defaultFixtureFiles()
	files["configs/network.json"] = `{"schema_version":3,"client_server_ip":"game.example"}`
	files["runtime/client-patched/p2psvrInfo.ini"] = "[public]\r\ntcpip=203.0.113.10\r\ntcpport=18443\r\nudpip=203.0.113.10\r\nudpport=18000\r\n"
	_, root, final := fixtureRoot(t, files)
	loaded := LoadConfig(root, final)
	aliaser, _ := NewAliaser()
	lookup := func(ctx context.Context, host string) ([]netip.Addr, error) {
		return nil, errors.New("no dns")
	}
	resolutions := resolveEndpointsWith(context.Background(), loaded, aliaser, lookup)
	notes := CompareChannelAddresses(loaded, resolutions)
	if !hasNote(notes, SeverityInfo, "尚未比较") {
		t.Fatalf("missing not-compared note: %+v", notes)
	}
	for _, note := range notes {
		if strings.Contains(note.Text, "可能错配") {
			t.Fatalf("DNS failure must not become a mismatch: %s", note.Text)
		}
	}
}

func TestValidHostRejectsInvalidNumbersAndIPv6(t *testing.T) {
	valid := []string{"203.0.113.10", "100.64.0.1", "127.0.0.1", "game.example.com", "localhost"}
	for _, host := range valid {
		if !validHost(host) {
			t.Errorf("validHost(%q) = false, want true", host)
		}
	}
	invalid := []string{"999.1.1.1", "0.0.0.0", "255.255.255.255", "::1", "224.0.0.1", "1.2.3", "bad host", "http://x"}
	for _, host := range invalid {
		if validHost(host) {
			t.Errorf("validHost(%q) = true, want false", host)
		}
	}
}

func TestInvalidClientServerIPMarksFileInvalid(t *testing.T) {
	for _, host := range []string{"999.1.1.1", "0.0.0.0", "::1", "255.255.255.255"} {
		files := defaultFixtureFiles()
		files["configs/network.json"] = `{"schema_version":3,"client_server_ip":"` + host + `"}`
		_, root, final := fixtureRoot(t, files)
		loaded := LoadConfig(root, final)
		status, ok := findFileStatus(loaded.Files, "configs/network.json")
		if !ok || status.Status != FileInvalid {
			t.Fatalf("host %q: network.json status = %+v, want invalid", host, status)
		}
	}
}

func TestMissingAndCorruptConfigs(t *testing.T) {
	files := map[string]string{
		"configs/network.json": `{bad json`,
	}
	_, root, final := fixtureRoot(t, files)
	loaded := LoadConfig(root, final)
	if status, _ := findFileStatus(loaded.Files, "configs/network.json"); status.Status != FileInvalid {
		t.Fatalf("corrupt network.json status = %s, want invalid", status.Status)
	}
	for _, name := range []string{"runtime/client-patched/DirCfg.ini", "runtime/client-patched/p2psvrInfo.ini"} {
		if status, _ := findFileStatus(loaded.Files, name); status.Status != FileMissing {
			t.Fatalf("%s status = %s, want missing", name, status.Status)
		}
	}
}

func TestInvalidINIPortIsNotAnEndpoint(t *testing.T) {
	files := defaultFixtureFiles()
	files["runtime/client-patched/p2psvrInfo.ini"] = "[public]\r\ntcpip=203.0.113.10\r\ntcpport=notaport\r\n"
	_, root, final := fixtureRoot(t, files)
	loaded := LoadConfig(root, final)
	if !hasNote(loaded.Notes, SeverityNotice, "端口缺失或无效") {
		t.Fatalf("missing invalid port note: %+v", loaded.Notes)
	}
	for _, endpoint := range loaded.Endpoints {
		if strings.Contains(endpoint.Label, "P2P TCP") {
			t.Fatalf("invalid port produced endpoint: %+v", endpoint)
		}
	}
}

func TestInstallEscapeJunctionIsRejected(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "p2psvrInfo.ini"), []byte("tcpip=198.51.100.7\r\ntcpport=18443\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "QQTang-Client.exe"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "configs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "configs", "network.json"), []byte(`{"client_server_ip":"203.0.113.10"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "runtime", "client-patched")
	if output, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skipf("cannot create junction: %v (%s)", err, output)
	}
	// Remove this owned junction before TempDir recursively removes its parent.
	// Windows may otherwise leave the runtime directory nonempty during cleanup.
	t.Cleanup(func() {
		if err := os.Remove(link); err != nil {
			t.Errorf("remove fixture junction: %v", err)
		}
	})
	root, final, err := OpenInstallRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	loaded := LoadConfig(root, final)
	status, ok := findFileStatus(loaded.Files, "runtime/client-patched/p2psvrInfo.ini")
	if !ok || status.Status == FileOK {
		t.Fatalf("junction target must not be readable, status = %+v", status)
	}
	for _, endpoint := range loaded.Endpoints {
		if endpoint.Host == "198.51.100.7" {
			t.Fatalf("outside endpoint leaked: %+v", endpoint)
		}
	}
}

func TestConfigRawValuesAreNotCopied(t *testing.T) {
	files := defaultFixtureFiles()
	files["runtime/client-patched/caserver.ini"] = "[public]\r\nip=203.0.113.10\r\nport=18080\r\npassword=SENTINEL-DO-NOT-COPY\r\n"
	_, root, final := fixtureRoot(t, files)
	loaded := LoadConfig(root, final)
	report := sampleReport()
	report.ConfigFiles = loaded.Files
	report.ConfigNotes = loaded.Notes
	txt := string(RenderTXT(report))
	jsonData, err := RenderJSON(report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(txt, "SENTINEL") || strings.Contains(string(jsonData), "SENTINEL") {
		t.Fatal("raw config value leaked into report")
	}
}
