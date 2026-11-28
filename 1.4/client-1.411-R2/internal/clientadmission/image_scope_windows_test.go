//go:build windows

package clientadmission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestAdmissionInstallationPathScope(t *testing.T) {
	d := &imageDirectory{path: `C:\actual\QQT`, alias: `C:\Games\QQT`}
	for _, tc := range []struct {
		name   string
		path   string
		inside bool
		bad    bool
	}{
		{"inside", `C:\actual\QQT\Client.exe`, true, false},
		{"case", `c:\ACTUAL\qqt\module.dll`, true, false},
		{"alias", `C:\Games\QQT\module.dll`, true, false},
		{"subdirectory", `C:\actual\QQT\modules\native.dll`, true, false},
		{"extended_dos", `\\?\C:\actual\QQT\module.dll`, true, false},
		{"nt_dos", `\??\C:\actual\QQT\module.dll`, true, false},
		{"forward_slashes", "C:/actual/QQT/module.dll", true, false},
		{"sibling_prefix", `C:\actual\QQT-other\module.dll`, false, false},
		{"outside", `C:\other\module.dll`, false, false},
		{"other_drive", `Z:\QQT\module.dll`, false, false},
		{"unc", `\\server\share\module.dll`, false, false},
		{"nt_device_unknown", `\Device\UnresolvedVolume\module.dll`, false, false},
		{"volume_unknown", `\\?\Volume{00000000-0000-0000-0000-000000000000}\module.dll`, false, false},
		{"relative", "module.dll", false, false},
		{"drive_relative", `C:module.dll`, false, false},
		{"escape", `C:\actual\QQT\..\other\module.dll`, false, false},
		{"inside_stream", `C:\actual\QQT\module.dll:stream`, true, true},
		{"inside_trailing_dot", `C:\actual\QQT\module.dll.`, true, true},
		{"inside_trailing_space", `C:\actual\QQT\module.dll `, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, inside, err := d.relative(tc.path)
			if inside != tc.inside || (err != nil) != tc.bad {
				t.Fatalf("inside=%v err=%v", inside, err)
			}
		})
	}
}

func ownDirectoryFixture(t *testing.T) (string, *imageDirectory) {
	t.Helper()
	root := t.TempDir()
	directory, err := newImageDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(directory.close)
	return root, directory
}

func TestAdmissionInstallationOutsideFilesNeverInspected(t *testing.T) {
	root, directory := ownDirectoryFixture(t)
	client := filepath.Join(root, "Client.exe")
	if err := os.WriteFile(client, fixtureImage(false, 0x1000), 0600); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "khkun.owned-test.dll")
	if err := os.WriteFile(external, fixtureCoreExports(), 0600); err != nil {
		t.Fatal(err)
	}
	name, _ := windows.UTF16PtrFromString(external)
	lock, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(lock)
	// Any old external Stat/Open/recognition path would fail or deny here.
	paths := []string{client, external, external + ".missing", `\\server\unopened\module.dll`,
		`\Device\UnresolvedVolume\module.dll`, "module.dll"}
	scanner := NewScanner()
	r := scanner.scanReported(context.Background(), []processImages{{paths, func() bool { return true }}},
		nil, nil, nil, directory)
	if !r.Allowed() || r.Images != 1 || len(scanner.cache) != 1 {
		t.Fatalf("external/unknown path reached file inspection: %+v cache=%d", r, len(scanner.cache))
	}
	if _, _, err := directory.open(external); err == nil || !strings.Contains(err.Error(), "outside installation") {
		t.Fatalf("direct external open was not rejected before a syscall: %v", err)
	}
}

func TestAdmissionInstallationOwnImagesRemainStrict(t *testing.T) {
	for _, mode := range []string{"ordinary", "renamed_positive", "malformed", "missing", "locked"} {
		t.Run(mode, func(t *testing.T) {
			root, directory := ownDirectoryFixture(t)
			path := filepath.Join(root, "khkun.owned-test.dll")
			data := fixtureImage(false, 0x1000)
			if mode == "renamed_positive" {
				data = fixtureCoreExports()
			}
			if mode == "malformed" {
				data = []byte("MZ")
			}
			if mode != "missing" {
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "locked" {
				name, _ := windows.UTF16PtrFromString(path)
				h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(h)
			}
			r := NewScanner().scanReported(context.Background(), []processImages{{[]string{path}, func() bool { return true }}},
				nil, nil, nil, directory)
			want := Incomplete
			if mode == "ordinary" {
				want = Clear
			}
			if mode == "renamed_positive" {
				want = Denied
			}
			if r.Verdict != want || r.Images != 1 {
				t.Fatalf("strict own image changed: %+v want=%v", r, want)
			}
		})
	}
}

func TestAdmissionInstallationReparseCannotEscape(t *testing.T) {
	for _, directoryLink := range []bool{false, true} {
		t.Run(map[bool]string{false: "leaf", true: "ancestor"}[directoryLink], func(t *testing.T) {
			root, directory := ownDirectoryFixture(t)
			externalRoot := t.TempDir()
			external := filepath.Join(externalRoot, "outside.bin")
			if err := os.WriteFile(external, []byte("owned outside sentinel"), 0600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(root, "redirect")
			target := external
			path := link
			if directoryLink {
				target = externalRoot
				path = filepath.Join(link, "outside.bin")
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatalf("owned symlink prerequisite unavailable; guard has NOT RUN: %v", err)
			}
			file, release, err := directory.open(path)
			if err == nil {
				release()
				t.Fatal("own-path reparse escaped the installation capability")
			}
			if file != nil || release != nil {
				t.Fatal("failed open leaked an owned file")
			}
			var status windows.NTStatus
			if !(errors.As(err, &status) && status == windows.NTStatus(0xc000050b)) &&
				!strings.Contains(err.Error(), "reparse or object type refused") {
				t.Fatalf("failure was not the no-reparse guard (could be unrelated denial): %v", err)
			}
		})
	}
}

func TestAdmissionInstallationRootAliasAndHandleLifetime(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "ordinary.bin")
	if err := os.WriteFile(file, []byte("owned sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "installation-alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatalf("owned root alias prerequisite unavailable; guard has NOT RUN: %v", err)
	}
	directory, err := newImageDirectory(alias)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.close()
	for _, path := range []string{file, filepath.Join(alias, "ordinary.bin")} {
		f, release, err := directory.open(path)
		if err != nil {
			t.Fatal(err)
		}
		var b [14]byte
		n, err := f.ReadAt(b[:], 0)
		if err != nil || n != len(b) || string(b[:]) != "owned sentinel" {
			t.Fatalf("owned alias read failed: n=%d err=%v", n, err)
		}
		release()
		release()
		var info windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(directory.handle, &info); err != nil {
			t.Fatalf("file release closed the borrowed root: %v", err)
		}
	}
}
