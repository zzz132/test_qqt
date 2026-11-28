package probe

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"qqtang/internal/game/memorywindowv2"
)

func s13CatalogApproval(id, digest string) MemoryWindowV2CatalogApproval {
	return MemoryWindowV2CatalogApproval{
		VariantID: id, CatalogSHA256: digest,
		ManifestSHA256: memorywindowv2.ManifestSHA256(), ProfileSHA256: memorywindowv2.ProfileSHA256(),
		ReleaseID: "owned-s13-fixture", CompositionSHA256: strings.Repeat("1", 64),
		RolesSHA256: strings.Repeat("2", 64), Generation: 1, CatalogSetSHA256: strings.Repeat("3", 64),
		Enabled: true, Revoked: false,
	}
}

func s13CatalogTable() MemoryWindowV2CatalogApprovals {
	return MemoryWindowV2CatalogApprovals{
		s13CatalogApproval("owned-a", strings.Repeat("c", 64)),
		s13CatalogApproval("owned-b", strings.Repeat("d", 64)),
	}
}

func TestS13MemoryWindowV2CatalogConfigStrictIdentities(t *testing.T) {
	valid := s13CatalogTable()
	if err := (Config{MemoryWindowV2ApprovedCatalogs: valid}).validateMemoryWindowV2Catalogs(); err != nil {
		t.Fatal(err)
	}
	for _, state := range [][2]bool{{true, false}, {false, false}, {false, true}} {
		entry := valid[0]
		entry.Enabled, entry.Revoked = state[0], state[1]
		if err := memoryWindowV2ValidateApprovals(MemoryWindowV2CatalogApprovals{entry}); err != nil {
			t.Fatal("explicit enabled/disabled/revoked state rejected", state, err)
		}
	}
	for name, mutate := range map[string]func(*MemoryWindowV2CatalogApproval){
		"zero catalog": func(a *MemoryWindowV2CatalogApproval) { a.CatalogSHA256 = memorywindowv2.ZeroDigest },
		"uppercase catalog": func(a *MemoryWindowV2CatalogApproval) { a.CatalogSHA256 = strings.Repeat("C", 64) },
		"short catalog": func(a *MemoryWindowV2CatalogApproval) { a.CatalogSHA256 = strings.Repeat("c", 62) },
		"unknown manifest": func(a *MemoryWindowV2CatalogApproval) { a.ManifestSHA256 = strings.Repeat("a", 64) },
		"unknown profile": func(a *MemoryWindowV2CatalogApproval) { a.ProfileSHA256 = strings.Repeat("a", 64) },
		"zero composition": func(a *MemoryWindowV2CatalogApproval) { a.CompositionSHA256 = memorywindowv2.ZeroDigest },
		"zero roles": func(a *MemoryWindowV2CatalogApproval) { a.RolesSHA256 = memorywindowv2.ZeroDigest },
		"zero index": func(a *MemoryWindowV2CatalogApproval) { a.CatalogSetSHA256 = memorywindowv2.ZeroDigest },
		"zero generation": func(a *MemoryWindowV2CatalogApproval) { a.Generation = 0 },
		"both enabled and revoked": func(a *MemoryWindowV2CatalogApproval) { a.Enabled, a.Revoked = true, true },
		"empty variant": func(a *MemoryWindowV2CatalogApproval) { a.VariantID = "" },
		"variant leading underscore": func(a *MemoryWindowV2CatalogApproval) { a.VariantID = "_a" },
		"variant dot": func(a *MemoryWindowV2CatalogApproval) { a.VariantID = "a.b" },
		"variant slash": func(a *MemoryWindowV2CatalogApproval) { a.VariantID = "a/b" },
		"variant too long": func(a *MemoryWindowV2CatalogApproval) { a.VariantID = strings.Repeat("a", 33) },
		"release leading hyphen": func(a *MemoryWindowV2CatalogApproval) { a.ReleaseID = "-a" },
		"release uppercase": func(a *MemoryWindowV2CatalogApproval) { a.ReleaseID = "Release" },
		"release too long": func(a *MemoryWindowV2CatalogApproval) { a.ReleaseID = strings.Repeat("a", 49) },
	} {
		t.Run(name, func(t *testing.T) {
			entry := valid[0]
			mutate(&entry)
			config := Config{MemoryWindowV2ApprovedCatalogs: MemoryWindowV2CatalogApprovals{entry}}
			if err := config.validateMemoryWindowV2Catalogs(); err == nil {
				t.Fatal("invalid approval admitted")
			}
			// Validation must run before New reads resources or opens any DB.
			if server, err := New(config); err == nil || server != nil {
				t.Fatal("invalid approval reached server construction", err)
			}
		})
	}
	for name, mutate := range map[string]func(*MemoryWindowV2CatalogApproval){
		"duplicate digest": func(a *MemoryWindowV2CatalogApproval) { a.CatalogSHA256 = valid[0].CatalogSHA256 },
		"duplicate variant": func(a *MemoryWindowV2CatalogApproval) { a.VariantID = valid[0].VariantID },
		"mixed release": func(a *MemoryWindowV2CatalogApproval) { a.ReleaseID = "other" },
		"mixed composition": func(a *MemoryWindowV2CatalogApproval) { a.CompositionSHA256 = strings.Repeat("4", 64) },
		"mixed generation": func(a *MemoryWindowV2CatalogApproval) { a.Generation = 2 },
		"mixed index": func(a *MemoryWindowV2CatalogApproval) { a.CatalogSetSHA256 = strings.Repeat("5", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			entries := s13CatalogTable()
			mutate(&entries[1])
			if err := memoryWindowV2ValidateApprovals(entries); err == nil {
				t.Fatal("duplicate or mixed catalog-set identity admitted")
			}
		})
	}
	entries := make(MemoryWindowV2CatalogApprovals, 9)
	for i := range entries {
		entries[i] = s13CatalogApproval(fmt.Sprintf("owned-%d", i), fmt.Sprintf("%064x", i+1))
	}
	if err := memoryWindowV2ValidateApprovals(entries[:8]); err != nil {
		t.Fatal("eight distinct complete variants rejected", err)
	}
	if err := memoryWindowV2ValidateApprovals(entries); err == nil {
		t.Fatal("ninth approval truncated or admitted")
	}
	boundary := valid[0]
	boundary.ReleaseID, boundary.VariantID = strings.Repeat("a", 48), strings.Repeat("a", 32)
	boundary.Generation = ^uint32(0)
	if err := memoryWindowV2ValidateApprovals(MemoryWindowV2CatalogApprovals{boundary}); err != nil {
		t.Fatal("valid identifier or positive uint32 boundary rejected", err)
	}
}

func TestS13MemoryWindowV2CatalogJSONPresenceAndExactKeys(t *testing.T) {
	raw, err := json.Marshal(s13CatalogTable())
	if err != nil {
		t.Fatal(err)
	}
	var table MemoryWindowV2CatalogApprovals
	if err = json.Unmarshal(raw, &table); err != nil || len(table) != 2 {
		t.Fatal("exact eleven-key table failed", err)
	}
	entry, err := json.Marshal(s13CatalogTable()[0])
	if err != nil {
		t.Fatal(err)
	}
	text := string(entry)
	bad := map[string]string{
		"null table": "null",
		"object table": text,
		"null entry": "[null]",
		"missing enabled": "[" + strings.Replace(text, `,"enabled":true`, "", 1) + "]",
		"missing revoked": "[" + strings.Replace(text, `,"revoked":false`, "", 1) + "]",
		"null enabled": "[" + strings.Replace(text, `"enabled":true`, `"enabled":null`, 1) + "]",
		"null revoked": "[" + strings.Replace(text, `"revoked":false`, `"revoked":null`, 1) + "]",
		"string bool": "[" + strings.Replace(text, `"enabled":true`, `"enabled":"true"`, 1) + "]",
		"fraction generation": "[" + strings.Replace(text, `"generation":1`, `"generation":1.0`, 1) + "]",
		"overflow generation": "[" + strings.Replace(text, `"generation":1`, `"generation":4294967296`, 1) + "]",
		"zero generation": "[" + strings.Replace(text, `"generation":1`, `"generation":0`, 1) + "]",
		"duplicate enabled": "[" + strings.Replace(text, `"enabled":true`, `"enabled":false,"enabled":true`, 1) + "]",
		"duplicate digest": "[" + strings.Replace(text, `"catalog_sha256":`, `"catalog_sha256":"` + strings.Repeat("e", 64) + `","catalog_sha256":`, 1) + "]",
		"case alias": "[" + strings.Replace(text, `"enabled":true`, `"ENABLED":true`, 1) + "]",
		"unknown field": "[" + strings.TrimSuffix(text, "}") + `,"extra":false}]`,
		"extra object": string(raw) + "{}",
		"oversize metadata": "[" + strings.Repeat(" ", memoryWindowV2MaxApprovalJSONBytes) + text + "]",
	}
	nine := make(MemoryWindowV2CatalogApprovals, 9)
	for i := range nine {
		nine[i] = s13CatalogApproval(fmt.Sprintf("v%d", i), fmt.Sprintf("%064x", i+1))
	}
	nineRaw, err := json.Marshal(nine)
	if err != nil {
		t.Fatal(err)
	}
	bad["ninth JSON entry"] = string(nineRaw)
	for name, input := range bad {
		t.Run(name, func(t *testing.T) {
			var got MemoryWindowV2CatalogApprovals
			if err := json.Unmarshal([]byte(input), &got); err == nil {
				t.Fatal("noncanonical or unbounded table accepted", input)
			}
		})
	}
	var omitted Config
	if err = json.Unmarshal([]byte(`{}`), &omitted); err != nil || omitted.MemoryWindowV2ApprovedCatalogs != nil || omitted.EnableMemoryWindowV2Monitor {
		t.Fatal("absent config changed default capability", err)
	}
	var empty Config
	if err = json.Unmarshal([]byte(`{"memorywindow_v2_approved_catalogs":[]}`), &empty); err != nil || empty.MemoryWindowV2ApprovedCatalogs == nil || len(empty.MemoryWindowV2ApprovedCatalogs) != 0 {
		t.Fatal("explicit empty table lost presence", err)
	}
	legacy := Config{MemoryWindowV2ApprovedCatalogSHA256: strings.Repeat("c", 64)}
	if err = legacy.validateMemoryWindowV2Catalogs(); err != nil {
		t.Fatal("explicit canonical singleton compatibility rejected", err)
	}
	legacy.MemoryWindowV2ApprovedCatalogs = empty.MemoryWindowV2ApprovedCatalogs
	if err = legacy.validateMemoryWindowV2Catalogs(); err == nil {
		t.Fatal("legacy singleton silently overrode an explicit empty table")
	}
	for index, input := range []string{
		`{"memorywindow_v2_approved_catalogs":[],"memorywindow_v2_approved_catalogs":[]}`,
		`{"memorywindow_v2_approved_catalog_sha256":"","memorywindow_v2_approved_catalog_sha256":""}`,
		`{"MEMORYWINDOW_V2_APPROVED_CATALOGS":[]}`,
		`{"memorywindow_v2_approved_catalog\u017f":[]}`,
		`{"memorywindow_v2_approved_catalogs":[],"memorywindow_v2_approved_catalog\u017f":[]}`,
		`{"memorywindow_v2_approved_catalog\u017f":[],"memorywindow_v2_approved_catalogs":[]}`,
		`{"memorywindow_v2_approved_catalog_\u017fha256":""}`,
	} {
		if err = validateMemoryWindowV2ConfigJSON([]byte(input)); err == nil {
			t.Fatal("duplicate/case-aliased monitoring config field accepted", input)
		}
		path := filepath.Join(t.TempDir(), fmt.Sprintf("owned-config-%d.json", index))
		if err = os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = LoadConfig(path); err == nil || !strings.Contains(err.Error(), "decode monitoring approval config") {
			t.Fatal("real LoadConfig did not reject protected aliases before resource loading", input, err)
		}
	}
	for _, input := range []string{`{}`, `{"memorywindow_v2_approved_catalogs":[]}`, `{"memorywindow_v2_approved_catalog_sha256":"","memorywindow_v2_approved_catalogs":[]}`} {
		if err = validateMemoryWindowV2ConfigJSON([]byte(input)); err != nil {
			t.Fatal("canonical absent/empty settings rejected", input, err)
		}
	}
}

func TestS13MemoryWindowV2ApprovalSnapshotsNeverRevive(t *testing.T) {
	entries := s13CatalogTable()
	server := &Server{config: Config{MemoryWindowV2ApprovedCatalogs: entries}}
	old, ok := server.memoryWindowV2AcquireApproval(entries[0].CatalogSHA256)
	if !ok || !server.memoryWindowV2ApprovalCurrent(old, entries[0].CatalogSHA256) {
		t.Fatal("first exact table not admitted")
	}
	entries[0].Enabled = false
	if !old.approves(strings.Repeat("c", 64)) {
		t.Fatal("published snapshot aliases caller table storage")
	}
	if err := server.ReplaceMemoryWindowV2ApprovedCatalogs(nil); err != nil {
		t.Fatal(err)
	}
	if server.memoryWindowV2ApprovalCurrent(old, strings.Repeat("c", 64)) || server.memoryWindowV2CatalogApproved(strings.Repeat("c", 64)) {
		t.Fatal("removed catalog remained approved through old binding/config")
	}
	if err := server.ReplaceMemoryWindowV2ApprovedCatalogs(s13CatalogTable()); err != nil {
		t.Fatal(err)
	}
	fresh, ok := server.memoryWindowV2AcquireApproval(strings.Repeat("c", 64))
	if !ok || fresh == old || server.memoryWindowV2ApprovalCurrent(old, strings.Repeat("c", 64)) {
		t.Fatal("remove then re-add revived an old READY-era snapshot")
	}
	invalid := s13CatalogTable()
	invalid[1].VariantID = invalid[0].VariantID
	if err := server.ReplaceMemoryWindowV2ApprovedCatalogs(invalid); err == nil || !server.memoryWindowV2ApprovalCurrent(fresh, strings.Repeat("c", 64)) {
		t.Fatal("invalid replacement changed the current table or lacked an error")
	}
	if token, ok := server.memoryWindowV2AcquireApproval(memorywindowv2.ZeroDigest); !ok || token != nil || !server.memoryWindowV2ApprovalCurrent(token, memorywindowv2.ZeroDigest) {
		t.Fatal("explicit zero health was tied to a catalog approval")
	}
	if server.memoryWindowV2CatalogApproved(memorywindowv2.ZeroDigest) {
		t.Fatal("health zero became an approved qualified catalog")
	}
	if err := server.ReplaceMemoryWindowV2ApprovedCatalogs(MemoryWindowV2CatalogApprovals{}); err != nil || !server.memoryWindowV2ApprovalCurrent(nil, memorywindowv2.ZeroDigest) {
		t.Fatal("empty table disabled valid zero health authority", err)
	}
}

func TestS13MemoryWindowV2ApprovalConcurrentSnapshots(t *testing.T) {
	server := &Server{config: Config{MemoryWindowV2ApprovedCatalogs: s13CatalogTable()}}
	old, ok := server.memoryWindowV2AcquireApproval(strings.Repeat("c", 64))
	if !ok {
		t.Fatal("fixture precondition")
	}
	errors := make(chan error, 8)
	var workers sync.WaitGroup
	workers.Add(8)
	for i := 0; i < 8; i++ {
		go func(writer bool) {
			defer workers.Done()
			for n := 0; n < 64; n++ {
				if writer {
					table := s13CatalogTable()
					if n%2 == 0 {
						table[0].Enabled, table[0].Revoked = false, true
					}
					if err := server.ReplaceMemoryWindowV2ApprovedCatalogs(table); err != nil {
						errors <- err
						return
					}
				} else {
					snapshot, accepted := server.memoryWindowV2AcquireApproval(strings.Repeat("c", 64))
					if accepted && (snapshot == nil || !snapshot.approves(strings.Repeat("c", 64))) {
						errors <- fmt.Errorf("reader observed a partial or mutable snapshot")
						return
					}
					// A concurrent replacement may make Current false immediately;
					// this is intended revocation, never a reason to renew snapshot.
					_ = server.memoryWindowV2ApprovalCurrent(snapshot, strings.Repeat("c", 64))
				}
			}
		}(i%2 == 0)
	}
	workers.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
	if server.memoryWindowV2ApprovalCurrent(old, strings.Repeat("c", 64)) {
		t.Fatal("old snapshot survived independent replacements")
	}
}
