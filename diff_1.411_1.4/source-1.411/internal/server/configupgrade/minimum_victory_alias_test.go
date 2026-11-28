package configupgrade_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
	"qqtang/internal/server/configupgrade"
	"qqtang/internal/server/probe"
)

func independentConfig(t *testing.T, input string) (string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "独立配置 中文 空格")
	dir := filepath.Join(root, "configs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "server-directory-local-ui.json")
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	return root, path
}

func actualRuntimeFlag(t *testing.T, data []byte) bool {
	t.Helper()
	var cfg probe.Config
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		t.Fatalf("actual runtime Config rejects fixture: %v", err)
	}
	return cfg.EnableMinimumVictoryPenalty
}

func TestIndependentMinimumRuntimeCaseAliasCannotReturnFalseSuccess(t *testing.T) {
	for name, input := range map[string]string{
		"uppercase_only_false":                 `{"ENABLE_MINIMUM_VICTORY_PENALTY":false,"enable_gameplay_compatibility_mode":true}`,
		"canonical_true_followed_alias_false":  `{"enable_minimum_victory_penalty":true,"Enable_Minimum_Victory_Penalty":false}`,
		"canonical_false_followed_alias_false": `{"enable_minimum_victory_penalty":false,"Enable_Minimum_Victory_Penalty":false}`,
	} {
		t.Run(name, func(t *testing.T) {
			root, path := independentConfig(t, input)
			if actualRuntimeFlag(t, []byte(input)) {
				t.Fatal("fixture must start disabled")
			}
			receipt, err := configupgrade.EnableMinimumVictory(root)
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if err != nil {
				if !bytes.Equal(after, []byte(input)) {
					t.Fatal("refusal changed original config")
				}
				return // Rejecting an ambiguous/noncanonical key is a valid safe policy.
			}
			if receipt.Status != "enabled" && receipt.Status != "already_enabled" {
				t.Fatal(receipt)
			}
			if !actualRuntimeFlag(t, after) {
				t.Fatalf("migration reported %q but actual runtime minimum policy remains false; before=%s after=%s", receipt.Status, input, after)
			}
		})
	}
}

func TestIndependentMinimumOpaqueConfigurationAndNoOtherPathWrites(t *testing.T) {
	input := "{\r\n\t\"enable_gameplay_compatibility_mode\":true,\r\n\t\"enable_integrity15_direct_ban\":false,\r\n\t\"enable_minimum_victory_penalty\" : false,\r\n\t\"room_peer_input_packets_per_minute\":9007199254740993,\r\n\t\"log_level\":\"error\\u0020only\"\r\n}\r\n"
	root, path := independentConfig(t, input)
	profile := filepath.Join(root, "profile.fixture")
	if err := os.WriteFile(profile, []byte{0, 255, 17, 10, 13}, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := configupgrade.EnableMinimumVictory(root)
	if err != nil || r.Status != "enabled" {
		t.Fatal(r, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Replace([]byte(input), []byte(`penalty" : false`), []byte(`penalty" : true`), 1)
	if !bytes.Equal(after, want) || !actualRuntimeFlag(t, after) {
		t.Fatal("exact-token preservation/runtime activation failed")
	}
	backup, err := os.ReadFile(filepath.Join(root, r.BackupRelative))
	if err != nil || !bytes.Equal(backup, []byte(input)) {
		t.Fatal("original opaque bytes not retained", err)
	}
	unchanged, err := os.ReadFile(profile)
	if err != nil || !bytes.Equal(unchanged, []byte{0, 255, 17, 10, 13}) {
		t.Fatal("unrelated root bytes changed", err)
	}
	beforeFiles, _ := os.ReadDir(filepath.Dir(path))
	r, err = configupgrade.EnableMinimumVictory(root)
	afterFiles, _ := os.ReadDir(filepath.Dir(path))
	if err != nil || r.Status != "already_enabled" || r.BackupRelative != "" || len(beforeFiles) != len(afterFiles) {
		t.Fatal("idempotent call wrote files", r, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 2 {
		t.Fatal("manager/log/database subtree unexpectedly created", err)
	}
}

func TestIndependentMinimumActualWindowsSharingDenialIsNonDestructive(t *testing.T) {
	input := `{"enable_minimum_victory_penalty":false,"enable_integrity15_direct_ban":false}`
	root, path := independentConfig(t, input)
	wide, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(wide, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	r, err := configupgrade.EnableMinimumVictory(root)
	if closeErr := windows.CloseHandle(handle); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err == nil || r.Status != "not_applied" {
		t.Fatal("sharing violation must refuse", r, err)
	}
	actual, readErr := os.ReadFile(path)
	entries, listErr := os.ReadDir(filepath.Dir(path))
	if readErr != nil || listErr != nil || !bytes.Equal(actual, []byte(input)) || len(entries) != 1 {
		t.Fatal("sharing denial changed original or added files", readErr, listErr)
	}
}
