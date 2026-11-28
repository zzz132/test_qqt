package configupgrade

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMinimumVictorySingleKeyPreservesEveryOtherRawValue(t *testing.T) {
	for _, raw := range []string{
		`{}`,
		"{\r\n  \"enable_minimum_victory_penalty\" : false,\r\n  \"gm\": {\"auth\":\"fixtures-only\"},\r\n  \"account_path\":\"runtime/data/original.sqlite\",\r\n  \"enable_integrity15_direct_ban\":false,\r\n  \"large\":9007199254740993, \"number\":1.00e+03\r\n}\r\n",
		`{"gm":{"remote":false},"flags":[true,false,null],"中文":"保留","enable_gameplay_compatibility_mode":true}`,
	} {
		before, _, _, _, err := parseObject([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		updated, changed, err := enableMinimumJSON([]byte(raw))
		if err != nil || !changed {
			t.Fatal(changed, err)
		}
		after, _, _, _, err := parseObject(updated)
		if err != nil || string(after[minimumKey]) != "true" {
			t.Fatal(err)
		}
		for key, value := range before {
			if key != minimumKey && !bytes.Equal(value, after[key]) {
				t.Fatalf("unrelated raw JSON changed: %s", key)
			}
		}
		if _, existed := before["enable_integrity15_direct_ban"]; !existed {
			if _, added := after["enable_integrity15_direct_ban"]; added {
				t.Fatal("deferred integrity15 policy was added")
			}
		}
		repeat, changed, err := enableMinimumJSON(updated)
		if err != nil || changed || !bytes.Equal(repeat, updated) {
			t.Fatal("merge is not byte-idempotent", err)
		}
	}
}

func TestMinimumVictoryRejectsAmbiguousMalformedAndOversizeConfig(t *testing.T) {
	for name, raw := range map[string][]byte{
		"empty": nil, "array": []byte(`[]`), "null": []byte(`null`), "truncated": []byte(`{"x":`),
		"trailing": []byte(`{} {}`), "duplicate_other": []byte(`{"x":1,"x":2}`),
		"duplicate_policy":  []byte(`{"enable_minimum_victory_penalty":true,"enable_minimum_victory_penalty":false}`),
		"escaped_duplicate": []byte(`{"x":1,"\u0078":2}`),
		"string_policy":     []byte(`{"enable_minimum_victory_penalty":"true"}`),
		"number_policy":     []byte(`{"enable_minimum_victory_penalty":1}`),
		"null_policy":       []byte(`{"enable_minimum_victory_penalty":null}`),
		"array_policy":      []byte(`{"enable_minimum_victory_penalty":[true]}`),
		"invalid_utf8":      {123, 34, 'x', 34, 58, 34, 255, 34, 125},
		"oversize":          []byte("{" + strings.Repeat(" ", MaxConfigBytes) + "}"),
	} {
		t.Run(name, func(t *testing.T) {
			copyBefore := append([]byte{}, raw...)
			if _, _, err := enableMinimumJSON(raw); err == nil {
				t.Fatal("invalid input accepted")
			}
			if !bytes.Equal(copyBefore, raw) {
				t.Fatal("input bytes mutated on error")
			}
		})
	}
}

func upgradeFixture(t *testing.T, content string) (string, string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("real Windows file commit fixture")
	}
	root := filepath.Join(t.TempDir(), "owned 安装 空格")
	dir := filepath.Join(root, "configs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "server-directory-local-ui.json")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return root, path
}

func TestMinimumVictoryAtomicUpgradeBacksUpOriginalAndAlreadyTrueWritesNothing(t *testing.T) {
	input := `{"enable_minimum_victory_penalty":false,"account_path":"unchanged.sqlite","gm":{"remote":false},"enable_integrity15_direct_ban":false}`
	root, path := upgradeFixture(t, input)
	receipt, err := EnableMinimumVictory(root)
	if err != nil || receipt.Status != "enabled" || receipt.BeforeSHA256 != digest([]byte(input)) || receipt.BackupRelative == "" {
		t.Fatal(receipt, err)
	}
	backup, err := os.ReadFile(filepath.Join(root, receipt.BackupRelative))
	if err != nil || string(backup) != input {
		t.Fatal("opaque original backup missing", err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || receipt.AfterSHA256 != digest(actual) || string(actual) != strings.Replace(input, `penalty":false`, `penalty":true`, 1) {
		t.Fatal("only the fixed false token may change", err)
	}
	before, _ := os.Stat(path)
	filesBefore, _ := os.ReadDir(filepath.Dir(path))
	second, err := EnableMinimumVictory(root)
	after, _ := os.Stat(path)
	filesAfter, _ := os.ReadDir(filepath.Dir(path))
	if err != nil || second.Status != "already_enabled" || second.BackupRelative != "" ||
		!os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || len(filesBefore) != len(filesAfter) {
		t.Fatal("already-true invocation wrote a backup/config/temp/lock", second, err)
	}
}

func TestMinimumVictoryInvalidDiskConfigLeavesOriginalAndNoNewFiles(t *testing.T) {
	root, path := upgradeFixture(t, `{"x":1,"x":2}`)
	before, _ := os.ReadFile(path)
	if _, err := EnableMinimumVictory(root); err == nil {
		t.Fatal("duplicate config accepted")
	}
	after, _ := os.ReadFile(path)
	files, _ := os.ReadDir(filepath.Dir(path))
	if !bytes.Equal(before, after) || len(files) != 1 {
		t.Fatal("failed validation damaged original or wrote files")
	}
}

func TestMinimumVictoryConcurrentEditHashGatePreservesNewAdminBytes(t *testing.T) {
	root, path := upgradeFixture(t, `{"gm":"old"}`)
	changed := []byte(`{"gm":"new-admin-setting"}`)
	receipt, err := enableMinimumVictory(root, func() {
		if err := os.WriteFile(path, changed, 0600); err != nil {
			t.Fatal(err)
		}
	})
	if err == nil || receipt.Status != "not_applied" || receipt.BackupRelative == "" {
		t.Fatal("concurrent administrator edit was overwritten", receipt, err)
	}
	actual, _ := os.ReadFile(path)
	if !bytes.Equal(actual, changed) {
		t.Fatal("hash gate overwrote the new administrator bytes")
	}
}

func TestMinimumVictoryExistingLockAndReadonlyCommitFailureDoNotDamageOriginal(t *testing.T) {
	for _, mode := range []string{"lock", "readonly"} {
		t.Run(mode, func(t *testing.T) {
			root, path := upgradeFixture(t, `{"gm":"fixture"}`)
			if mode == "lock" {
				if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".qqt-minimum-victory-upgrade.lock"), []byte("other-owner"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Chmod(path, 0444); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0600) })
			}
			if _, err := EnableMinimumVictory(root); err == nil {
				t.Fatal("expected controlled write/commit refusal")
			}
			actual, _ := os.ReadFile(path)
			if string(actual) != `{"gm":"fixture"}` {
				t.Fatal("write failure damaged original")
			}
		})
	}
}

func TestMinimumVictoryLeafSymlinkIsNeverFollowed(t *testing.T) {
	root, path := upgradeFixture(t, `{"gm":"fixture"}`)
	elsewhere := filepath.Join(t.TempDir(), "other.json")
	if err := os.WriteFile(elsewhere, []byte(`{"outside":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, path); err != nil {
		t.Skipf("file symlink creation unavailable: %v", err)
	}
	if _, err := EnableMinimumVictory(root); err == nil {
		t.Fatal("leaf symlink accepted")
	}
	actual, _ := os.ReadFile(elsewhere)
	if string(actual) != `{"outside":true}` {
		t.Fatal("outside symlink target modified")
	}
}

func TestMinimumVictoryRequiresExplicitLocalRootAndExistingConfig(t *testing.T) {
	for _, root := range []string{"", ".", `\\invalid-host\never-connect`} {
		if _, err := EnableMinimumVictory(root); err == nil {
			t.Fatal("implicit or remote root accepted")
		}
	}
	if _, err := EnableMinimumVictory(t.TempDir()); err == nil {
		t.Fatal("missing config created implicitly")
	}
}
