package clientmodulepolicy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func addRecoveryExtra(t *testing.T, root, name string) []byte {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	data := harmlessImage()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRecoveryMovesAllExtrasPreservesBytesAndRechecks(t *testing.T) {
	root, policy := fixturePolicy(t)
	names := []string{".cowork-temp/QqtImgTool.dll", "Client.exe.before-bubble-test.bak"}
	data := addRecoveryExtra(t, root, names[0])
	addRecoveryExtra(t, root, names[1])
	resource := filepath.Join(root, "player-settings.ini")
	if err := os.WriteFile(resource, []byte("keep settings"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantFailure(t, policy, root, "unapproved_module") // diagnostic Check is still read-only
	lease, report, err := policy.checkAndRecover(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if lease.ModulesChecked != 1 || report == nil || len(report.Files) != 2 {
		t.Fatalf("unexpected recovery: lease=%+v report=%+v", lease, report)
	}
	if relative, err := filepath.Rel(root, report.Directory); err != nil || !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		t.Fatalf("backup remained inside scan root: %s / %v", relative, err)
	}
	hash := sha256.Sum256(data)
	for _, entry := range report.Files {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(entry.Original))); !os.IsNotExist(err) {
			t.Fatalf("extra still present: %s / %v", entry.Original, err)
		}
		backup, err := os.ReadFile(filepath.Join(report.Directory, entry.Backup))
		if err != nil || !bytes.Equal(backup, data) || entry.SHA256 != hex.EncodeToString(hash[:]) || entry.State != "moved" {
			t.Fatalf("backup changed or not recorded: %+v / %v", entry, err)
		}
	}
	journal, err := os.ReadFile(filepath.Join(report.Directory, "recovery.json"))
	var saved RecoveryReport
	if err != nil || json.Unmarshal(journal, &saved) != nil || len(saved.Files) != 2 || saved.Files[1].State != "moved" {
		t.Fatalf("missing durable recovery journal: %s / %v", journal, err)
	}
	approved, err := os.ReadFile(filepath.Join(root, "approved.dll"))
	if err != nil || !bytes.Equal(approved, harmlessImage()) {
		t.Fatal("approved module was changed")
	}
	settings, err := os.ReadFile(resource)
	if err != nil || string(settings) != "keep settings" {
		t.Fatal("ordinary player settings were changed")
	}
	lease.Close()
	again, second, err := policy.checkAndRecover(context.Background(), root)
	if err != nil || second != nil {
		t.Fatalf("clean retry is not idempotent: %+v / %v", second, err)
	}
	again.Close()
}

func TestRecoveryDoesNotMoveAnythingWhenOfficialModulesFail(t *testing.T) {
	for _, mode := range []string{"missing", "changed"} {
		t.Run(mode, func(t *testing.T) {
			root, policy := fixturePolicy(t)
			data := addRecoveryExtra(t, root, "old-client.exe.bak")
			approved := filepath.Join(root, "approved.dll")
			if mode == "missing" {
				if err := os.Remove(approved); err != nil {
					t.Fatal(err)
				}
			} else {
				changed := harmlessImage()
				changed[240] = 1
				if err := os.WriteFile(approved, changed, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			lease, report, err := policy.checkAndRecover(context.Background(), root)
			if lease != nil || report != nil || err == nil {
				t.Fatalf("invalid original was accepted or moved files: %+v / %v", report, err)
			}
			remaining, readErr := os.ReadFile(filepath.Join(root, "old-client.exe.bak"))
			if readErr != nil || !bytes.Equal(remaining, data) {
				t.Fatal("moved an extra before checking official originals")
			}
		})
	}
}

func TestRecoveryCountAndDestinationLimitsLeaveFilesIntact(t *testing.T) {
	for _, mode := range []string{"too_many", "destination_is_file", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			root, policy := fixturePolicy(t)
			addRecoveryExtra(t, root, "first.dll")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "too_many":
				for i := 0; i < recoveryFileLimit; i++ {
					addRecoveryExtra(t, root, strings.Repeat("x", i+1)+".dll")
				}
			case "destination_is_file":
				if err := os.WriteFile(filepath.Join(filepath.Dir(root), "module-quarantine"), []byte("keep"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			lease, _, err := policy.checkAndRecover(ctx, root)
			if lease != nil || err == nil {
				t.Fatal("unsafe or cancelled recovery accepted startup")
			}
			if _, err := os.Stat(filepath.Join(root, "first.dll")); err != nil {
				t.Fatal("extra was lost on preflight failure")
			}
		})
	}
}

func addRecoveryOptionalArchive(t *testing.T, root string, p *Policy, mode string) (string, []byte) {
	t.Helper()
	e := p.entries["approved.dll"]
	e.Path = "approved.dll.OLD"
	e.OptionalArchive = true
	p.entries[strings.ToLower(e.Path)] = e
	data := harmlessImage()
	switch mode {
	case "size":
		data = append(data, 1)
	case "hash":
		data[240] = 1
	case "matching":
	default:
		t.Fatal("unknown archive fixture mode:", mode)
	}
	path := filepath.Join(root, e.Path)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return e.Path, data
}

func recoveryPlayerData(t *testing.T, root string) func() {
	t.Helper()
	want := make(map[string][sha256.Size]byte)
	for _, name := range []string{"profile/player.ini", "runtime/config/network.json"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		data := []byte("synthetic unchanged player settings: " + name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		want[path] = sha256.Sum256(data)
	}
	return func() {
		t.Helper()
		for path, hash := range want {
			data, err := os.ReadFile(path)
			if err != nil || sha256.Sum256(data) != hash {
				t.Fatalf("player data changed: %s / %v", filepath.Base(path), err)
			}
		}
	}
}

func TestRecoveryChangedOptionalArchiveIsQuarantinedAndStrictlyRechecked(t *testing.T) {
	for _, mode := range []string{"size", "hash"} {
		t.Run(mode, func(t *testing.T) {
			root, p := fixturePolicy(t)
			name, data := addRecoveryOptionalArchive(t, root, p, mode)
			checkPlayerData := recoveryPlayerData(t, root)
			wantFailure(t, p, root, "module_changed") // strict Check still rejects it
			lease, report, err := p.checkAndRecover(context.Background(), root)
			if err != nil || lease == nil || report == nil || len(report.Files) != 1 {
				t.Fatalf("changed optional archive did not recover: lease=%+v report=%+v err=%v", lease, report, err)
			}
			t.Cleanup(lease.Close)
			if lease.ModulesChecked != 1 || lease.BytesHashed != int64(len(harmlessImage())) {
				t.Fatalf("accepting lease did not inspect the required module: %+v", lease)
			}
			entry := report.Files[0]
			hash := sha256.Sum256(data)
			backup, readErr := os.ReadFile(filepath.Join(report.Directory, entry.Backup))
			if readErr != nil || !bytes.Equal(backup, data) || entry.Original != name || entry.Size != int64(len(data)) || entry.SHA256 != hex.EncodeToString(hash[:]) || entry.State != "moved" {
				t.Fatalf("archive bytes or journal identity changed: %+v / %v", entry, readErr)
			}
			if rel, relErr := filepath.Rel(root, report.Directory); relErr != nil || !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				t.Fatalf("quarantine was not outside the client: %s / %v", rel, relErr)
			}
			if _, statErr := os.Stat(filepath.Join(root, name)); !os.IsNotExist(statErr) {
				t.Fatalf("archive remained in the client: %v", statErr)
			}
			journal, readErr := os.ReadFile(filepath.Join(report.Directory, "recovery.json"))
			var saved RecoveryReport
			if readErr != nil || json.Unmarshal(journal, &saved) != nil || len(saved.Files) != 1 || saved.Files[0] != entry {
				t.Fatalf("durable journal did not bind the moved bytes: %v", readErr)
			}
			lease.Close()
			strict, strictErr := p.check(context.Background(), root)
			if strictErr != nil || strict == nil {
				t.Fatalf("post-recovery strict check failed: %v", strictErr)
			}
			strict.Close()
			again, repeated, retryErr := p.checkAndRecover(context.Background(), root)
			if retryErr != nil || again == nil || repeated != nil {
				t.Fatalf("recovery retry was not idempotent: report=%+v err=%v", repeated, retryErr)
			}
			again.Close()
			checkPlayerData()
		})
	}
}

func TestRecoveryChangedOptionalArchiveCannotHideRequiredFailure(t *testing.T) {
	for _, mode := range []string{"changed", "missing"} {
		t.Run(mode, func(t *testing.T) {
			root, p := fixturePolicy(t)
			name, data := addRecoveryOptionalArchive(t, root, p, "hash")
			extra := addRecoveryExtra(t, root, "other-old-client.exe.bak")
			checkPlayerData := recoveryPlayerData(t, root)
			path := filepath.Join(root, "approved.dll")
			if mode == "missing" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				changed := harmlessImage()
				changed[241] = 1
				if err := os.WriteFile(path, changed, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			lease, report, err := p.checkAndRecover(context.Background(), root)
			if lease != nil || report != nil || err == nil {
				t.Fatalf("required failure accepted or moved a backup: lease=%+v report=%+v err=%v", lease, report, err)
			}
			for relative, expected := range map[string][]byte{name: data, "other-old-client.exe.bak": extra} {
				actual, readErr := os.ReadFile(filepath.Join(root, relative))
				if readErr != nil || !bytes.Equal(actual, expected) {
					t.Fatalf("backup moved before required validation: %s / %v", relative, readErr)
				}
			}
			if _, statErr := os.Stat(filepath.Join(filepath.Dir(root), "module-quarantine")); !os.IsNotExist(statErr) {
				t.Fatalf("recovery began despite required failure: %v", statErr)
			}
			checkPlayerData()
		})
	}
}

func TestRecoveryChangedOptionalArchiveReadFailureIsNotRecoverable(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows sharing-denial fixture")
	}
	root, p := fixturePolicy(t)
	name, data := addRecoveryOptionalArchive(t, root, p, "hash")
	checkPlayerData := recoveryPlayerData(t, root)
	// A real write handle is incompatible with openReadLocked's FILE_SHARE_READ.
	writer, err := os.OpenFile(filepath.Join(root, name), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	lease, report, err := p.checkAndRecover(context.Background(), root)
	var failure *Failure
	if lease != nil || report != nil || !errors.As(err, &failure) || failure.Reason != "read_unavailable" {
		t.Fatalf("unreadable optional archive was treated as a hash mismatch: report=%+v err=%v", report, err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(filepath.Join(root, name))
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatalf("unreadable archive did not remain intact: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "module-quarantine")); !os.IsNotExist(err) {
		t.Fatalf("recovery began despite a read failure: %v", err)
	}
	checkPlayerData()
}

func TestRecoveryMatchingOptionalArchiveRemainsInPlace(t *testing.T) {
	root, p := fixturePolicy(t)
	name, data := addRecoveryOptionalArchive(t, root, p, "matching")
	lease, report, err := p.checkAndRecover(context.Background(), root)
	if err != nil || lease == nil || report != nil || lease.ModulesChecked != 2 {
		t.Fatalf("unchanged optional archive was moved or rejected: report=%+v err=%v", report, err)
	}
	lease.Close()
	actual, err := os.ReadFile(filepath.Join(root, name))
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatalf("unchanged optional archive changed: %v", err)
	}
}

func TestRecoveryTooManyExtrasAccurateMessageAndNoMoves(t *testing.T) {
	for _, optional := range []bool{false, true} {
		t.Run(fmt.Sprintf("optional_%v", optional), func(t *testing.T) {
			root, p := fixturePolicy(t)
			checkPlayerData := recoveryPlayerData(t, root)
			want := make(map[string][]byte)
			if optional {
				name, data := addRecoveryOptionalArchive(t, root, p, "size")
				want[name] = data
			}
			for i := len(want); i < recoveryFileLimit+1; i++ {
				name := fmt.Sprintf("old-%03d.dll", i)
				want[name] = addRecoveryExtra(t, root, name)
			}
			lease, report, err := p.checkAndRecover(context.Background(), root)
			var failure *Failure
			if lease != nil || report != nil || !errors.As(err, &failure) || failure.Reason != "module_count_limit" || !strings.Contains(err.Error(), "残留过多") || !strings.Contains(err.Error(), "新目录") || strings.Contains(err.Error(), "正式游戏文件也未通过") {
				t.Fatalf("too many extras did not report the actual limit without blaming required files: report=%+v err=%v", report, err)
			}
			for name, data := range want {
				actual, readErr := os.ReadFile(filepath.Join(root, name))
				if readErr != nil || !bytes.Equal(actual, data) {
					t.Fatalf("limit failure moved or changed %s: %v", name, readErr)
				}
			}
			if _, statErr := os.Stat(filepath.Join(filepath.Dir(root), "module-quarantine")); !os.IsNotExist(statErr) {
				t.Fatalf("count-limited scan began recovery: %v", statErr)
			}
			checkPlayerData()
		})
	}
}
