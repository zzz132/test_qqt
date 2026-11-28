package registrationip

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func fixtureDocument() Document {
	time0 := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	d := Document{Version: 1, GeneratedAt: time0}
	for i, category := range []string{"datacenter", "vpn", "proxy", "tor", "high_risk"} {
		prefix := netip.PrefixFrom(netip.AddrFrom4([4]byte{198, 18, byte(i), 0}), 24)
		d.Sources = append(d.Sources, Source{Name: category, Category: category, URL: "https://example.invalid/fixture", SHA256: strings.Repeat("a", 64), FetchedAt: time0, ValidUntil: time0.Add(24 * time.Hour), Attribution: "synthetic test data", CIDRs: []string{prefix.String()}})
	}
	return d
}

func writeDocument(t *testing.T, path string, d Document) {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRegistrationIPCategoriesUnknownExpiryAndOverrides(t *testing.T) {
	d := fixtureDocument()
	path := filepath.Join(t.TempDir(), "rules.json")
	writeDocument(t, path, d)
	p, err := New(Config{RulesPath: path, AllowCIDRs: []string{"198.18.0.2/32"}, DenyCIDRs: []string{"198.18.0.3/32"}})
	if err != nil {
		t.Fatal(err)
	}
	for i, category := range []string{"datacenter", "vpn", "proxy", "tor", "high_risk"} {
		remote := netip.AddrPortFrom(netip.AddrFrom4([4]byte{198, 18, byte(i), 1}), 1234).String()
		got := p.Check(remote, d.GeneratedAt)
		if !got.Blocked || got.Reason != category {
			t.Fatalf("%s=%+v", category, got)
		}
	}
	for _, remote := range []string{"198.19.0.1:1", "127.0.0.1:1", "192.168.1.1:1", "[2001:db8::1]:1", "198.18.0.2:1"} {
		if got := p.Check(remote, d.GeneratedAt); got.Blocked {
			t.Fatalf("unknown/exception %s=%+v", remote, got)
		}
	}
	if got := p.Check("[::ffff:198.18.0.3]:1", d.GeneratedAt); !got.Blocked || got.Reason != "operator_deny" {
		t.Fatal(got)
	}
	if got := p.Check("198.18.0.1:1", d.GeneratedAt.Add(24*time.Hour)); got.Blocked || !got.Stale || got.Reason != "unknown" {
		t.Fatalf("expired source falsely trusted: %+v", got)
	}
	if got := p.Check("[::ffff:198.18.0.1]:2", d.GeneratedAt); !got.Blocked || got.IP.String() != "198.18.0.1" {
		t.Fatal(got)
	}
}

func TestRegistrationIPNumericPeerOnly(t *testing.T) {
	for _, remote := range []string{"", "example.org:80", "198.18.0.1", "198.18.0.1:0", "[fe80::1%eth0]:80", "0.0.0.0:1", "[::]:1", "224.0.0.1:1", "[ff02::1]:1", "255.255.255.255:1", "198.18.0.1:1,198.19.0.1:1"} {
		if _, err := RemoteIP(remote); err == nil {
			t.Fatalf("accepted %q", remote)
		}
	}
}

func TestRegistrationIPRangeMergeAndBoundaries(t *testing.T) {
	input := []string{"198.18.0.0/24", "198.18.0.64/26", "198.18.1.0/24", "198.18.3.0/24", "2001:db8::/126", "2001:db8::4/126", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff/128"}
	ranges, err := parseRanges(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(ranges) != 4 {
		t.Fatalf("merged=%+v", ranges)
	}
	for _, ip := range []string{"198.18.0.0", "198.18.1.255", "198.18.3.255", "2001:db8::", "2001:db8::7", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"} {
		if !contains(ranges, netip.MustParseAddr(ip)) {
			t.Fatal(ip)
		}
	}
	for _, ip := range []string{"198.17.255.255", "198.18.2.0", "198.18.4.0", "2001:db8::8", "2001:db7:ffff:ffff:ffff:ffff:ffff:ffff"} {
		if contains(ranges, netip.MustParseAddr(ip)) {
			t.Fatal(ip)
		}
	}
	// Cross-check every point in a synthetic /16 against straightforward CIDR membership.
	for i := 0; i < 65536; i++ {
		ip := netip.AddrFrom4([4]byte{198, 18, byte(i >> 8), byte(i)})
		want := false
		for _, cidr := range input {
			want = want || netip.MustParsePrefix(cidr).Contains(ip)
		}
		if got := contains(ranges, ip); got != want {
			t.Fatalf("%s got=%t want=%t", ip, got, want)
		}
	}
}

func TestRegistrationIPMalformedSnapshotAndOverrides(t *testing.T) {
	for _, cidr := range []string{"0.0.0.0/0", "::/0", "198.18.0.1/24", "::ffff:198.18.0.0/120", "invalid"} {
		if _, err := New(Config{AllowCIDRs: []string{cidr}}); err == nil {
			t.Fatal(cidr)
		}
	}
	for _, bad := range []string{"", `{"version":1}`, strings.Repeat("x", MaxSnapshotBytes+1)} {
		if _, err := parseSnapshot([]byte(bad)); err == nil {
			t.Fatal("bad snapshot accepted")
		}
	}
	d := fixtureDocument()
	raw, _ := json.Marshal(d)
	if _, err := parseSnapshot(append(raw, []byte(" {}")...)); err == nil {
		t.Fatal("trailing object accepted")
	}
	d.Sources[0].Category = "home"
	raw, _ = json.Marshal(d)
	if _, err := parseSnapshot(raw); err == nil {
		t.Fatal("unknown category accepted")
	}
	d = fixtureDocument()
	d.Sources[0].SHA256 = strings.Repeat("z", 64)
	raw, _ = json.Marshal(d)
	if _, err := parseSnapshot(raw); err == nil {
		t.Fatal("non-hex source digest accepted")
	}
}

func TestRegistrationIPReloadAtomicAndFailurePreservesSnapshot(t *testing.T) {
	d := fixtureDocument()
	path := filepath.Join(t.TempDir(), "rules.json")
	writeDocument(t, path, d)
	p, err := New(Config{RulesPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := p.Reload(); err != nil || changed {
		t.Fatalf("unchanged reload %t %v", changed, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if changed, err := p.Reload(); err == nil || changed {
		t.Fatal("partial update accepted")
	}
	if !p.Check("198.18.0.1:1", d.GeneratedAt).Blocked {
		t.Fatal("partial update discarded good rules")
	}
	d.GeneratedAt = d.GeneratedAt.Add(time.Hour)
	d.Sources[0].CIDRs = []string{"198.19.0.0/24"}
	writeDocument(t, path, d)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10000; j++ {
				p.Check("198.18.0.1:1", d.GeneratedAt)
				p.Check("198.19.0.1:1", d.GeneratedAt)
			}
		}()
	}
	if changed, err := p.Reload(); err != nil || !changed {
		t.Fatalf("reload %t %v", changed, err)
	}
	wg.Wait()
	if p.Check("198.18.0.1:1", d.GeneratedAt).Blocked || !p.Check("198.19.0.1:1", d.GeneratedAt).Blocked {
		t.Fatal("new rules not published")
	}
	old := fixtureDocument()
	writeDocument(t, path, old)
	if _, err := p.Reload(); err == nil {
		t.Fatal("rollback to old snapshot accepted")
	}
}

func TestRegistrationIPBundledSources(t *testing.T) {
	p, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	var document Document
	if err := json.Unmarshal(defaultRules, &document); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, source := range document.Sources {
		seen[source.Category] += len(source.CIDRs)
		for _, cidr := range source.CIDRs {
			ip := netip.MustParsePrefix(cidr).Addr()
			if !p.Check(netip.AddrPortFrom(ip, 1234).String(), document.GeneratedAt).Blocked {
				t.Fatalf("bundled range omitted: %s", cidr)
			}
		}
	}
	for _, category := range []string{"datacenter", "vpn", "tor", "high_risk"} {
		if seen[category] == 0 {
			t.Fatalf("empty %s feed", category)
		}
	}
	t.Logf("attributed bundled entries: %v", seen)
}
