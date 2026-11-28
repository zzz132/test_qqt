package clientmodulepolicy

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Non-executable test bytes with a PE header. No test loads any image.
func harmlessImage() []byte {
	b := make([]byte, 256)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[60:], 128)
	copy(b[128:], "PE\x00\x00")
	return b
}

func fixturePolicy(t *testing.T) (string, *Policy) {
	t.Helper()
	root := t.TempDir()
	b := harmlessImage()
	h := sha256.Sum256(b)
	e := entry{Path: "approved.dll", Size: int64(len(b)), SHA256: hex.EncodeToString(h[:])}
	data, _ := json.Marshal([]entry{e})
	p, err := parseCatalog(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, e.Path), b, 0600); err != nil {
		t.Fatal(err)
	}
	return root, p
}

func wantFailure(t *testing.T, p *Policy, root, reason string) {
	t.Helper()
	l, err := p.check(context.Background(), root)
	if l != nil {
		l.Close()
	}
	var f *Failure
	if !errors.As(err, &f) || f.Reason != reason {
		t.Fatalf("got %v, want %s", err, reason)
	}
}

func TestModulePolicyNormalAndResourceData(t *testing.T) {
	root, p := fixturePolicy(t)
	if err := os.WriteFile(filepath.Join(root, "resource.dat"), []byte("ordinary game resource MZ, not an image"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := p.check(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if l.ModulesChecked != 1 || l.BytesHashed != 256 {
		t.Fatalf("wrong totals: %+v", l)
	}
}

func TestModulePolicyRejectsAddedAndRenamedImages(t *testing.T) {
	for _, name := range []string{"dinput.dll", "DINPUT8.DLL", "proxy.pyd", "overlay.asi", "unrelated.data", "nested/skin.dll.png", "media/tool.py", "media/tool.pyc", "media/tool.pyo", "media/tool.pkg", "media/tool.idx", "approved.dll.bak"} {
		t.Run(name, func(t *testing.T) {
			root, p := fixturePolicy(t)
			path := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, harmlessImage(), 0600); err != nil {
				t.Fatal(err)
			}
			wantFailure(t, p, root, "unapproved_module")
		})
	}
}

func TestModulePolicyChangedAndMissingRequired(t *testing.T) {
	for _, mode := range []string{"same_size_changed", "truncated", "missing", "renamed"} {
		t.Run(mode, func(t *testing.T) {
			root, p := fixturePolicy(t)
			path := filepath.Join(root, "approved.dll")
			b := harmlessImage()
			b[240] = 1
			var err error
			reason := "module_changed"
			switch mode {
			case "same_size_changed":
				err = os.WriteFile(path, b, 0600)
			case "truncated":
				err = os.WriteFile(path, b[:128], 0600)
			case "missing":
				err = os.Remove(path)
				reason = "module_missing"
			case "renamed":
				err = os.Rename(path, filepath.Join(root, "other.dll"))
				reason = "unapproved_module"
			}
			if err != nil {
				t.Fatal(err)
			}
			wantFailure(t, p, root, reason)
		})
	}
}

func TestModulePolicyArchiveRequiresExactPathAndHash(t *testing.T) {
	root, p := fixturePolicy(t)
	e := p.entries["approved.dll"]
	e.Path = "approved.dll.old"
	e.OptionalArchive = true
	p.entries[e.Path] = e
	for _, present := range []bool{false, true} {
		if present {
			if err := os.WriteFile(filepath.Join(root, e.Path), harmlessImage(), 0600); err != nil {
				t.Fatal(err)
			}
		}
		l, err := p.check(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
	}
	if err := os.WriteFile(filepath.Join(root, e.Path), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	wantFailure(t, p, root, "module_changed")
}

func TestModulePolicyMissingDirectoryAndCancelledInspection(t *testing.T) {
	root, p := fixturePolicy(t)
	wantFailure(t, p, filepath.Join(root, "missing"), "directory_unavailable")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l, err := p.check(ctx, root)
	if l != nil || err == nil {
		t.Fatalf("cancelled inspection allowed: %v", err)
	}
}

func TestModulePolicyCatalogCannotEnrollPaths(t *testing.T) {
	for _, data := range []string{`[]`, `[{"path":"../a","size":1,"sha256":"00"}]`, `[{"path":"a:stream","size":1,"sha256":"00"}]`, `[{"path":"a.dll","size":1,"sha256":"00"}]`} {
		if _, err := parseCatalog([]byte(data)); err == nil {
			t.Fatal("accepted malformed catalog")
		}
	}
	p, err := parseCatalog(catalogJSON)
	if err != nil {
		t.Fatal(err)
	}
	active, archives := 0, 0
	for _, e := range p.entries {
		if e.OptionalArchive {
			archives++
		} else {
			active++
		}
	}
	if active != 45 || archives != 5 {
		t.Fatalf("baseline changed without review: %d/%d", active, archives)
	}
}
