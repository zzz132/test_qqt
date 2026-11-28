package petassets

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestInstallRejectsAmbiguousOrBorrowedDragonMappingsWithoutWrites(t *testing.T) {
	valid := "[Pet25914]\r\nLevel1=100\r\nLevel4=127\r\nLevel7=128\r\n"
	for _, tc := range []struct{ name, config string }{
		{"borrowed-unused-model", "[Pet25001]\r\nLevel1=126\r\nLevel4=1\r\nLevel7=2\r\n"},
		{"borrowed-growth-model", "[Pet25001]\r\nLevel1=100\r\nLevel4=127\r\nLevel7=2\r\n"},
		{"borrowed-adult-model", "[Pet25001]\r\nLevel1=100\r\nLevel4=1\r\nLevel7=128\r\n"},
		{"duplicate-type-different", valid + "\r\n[pet25914]\r\nLevel1=100\r\nLevel4=1\r\nLevel7=2\r\n"},
		{"duplicate-type-identical", valid + "\r\n" + valid},
		{"duplicate-level", valid + "Level4=1\r\n"},
		{"unexpected-growth-level", valid + "Level8=126\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for relative, contents := range map[string][]byte{
				"config/PetCfg.ini":     []byte(tc.config),
				"object/pet/pet100.img": []byte("original shared starter"),
				"config/unrelated.ini":  []byte("[public]\r\nvalue=unchanged\r\n"),
			} {
				path := filepath.Join(root, filepath.FromSlash(relative))
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, contents, 0644); err != nil {
					t.Fatal(err)
				}
			}
			before := dragonConfigFixtureFiles(t, root)
			changed, err := Install(root)
			if err == nil || changed != 0 {
				t.Errorf("ambiguous or borrowed models accepted: changed=%d error=%v", changed, err)
			}
			if after := dragonConfigFixtureFiles(t, root); !reflect.DeepEqual(after, before) {
				t.Errorf("failed resource preflight changed the client: before=%d files after=%d files", len(before), len(after))
			}
		})
	}
}

func TestInstallMigratesIndentedDragonConfigWithoutDuplicatingSections(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config", "PetCfg.ini")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	original := []byte("[Pet25001]\r\nLevel1=100\r\nLevel4=1\r\nLevel7=2\r\n\r\n  [pEt25914] \r\n Level1 = 126\r\n\tLevel4=127\r\n Level7=128\r\n\r\n[public]\r\nvalue=7\r\n")
	if err := os.WriteFile(path, original, 0644); err != nil {
		t.Fatal(err)
	}
	if changed, err := Install(root); err != nil || changed == 0 {
		t.Fatalf("known legacy mapping not migrated: changed=%d error=%v", changed, err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, bytes.Replace(original, []byte("Level1 = 126"), []byte("Level1 = 100"), 1)) {
		t.Fatalf("migration changed unrelated sections or added another type: error=%v", err)
	}
	if changed, err := Install(root); err != nil || changed != 0 {
		t.Fatalf("repeat migration: changed=%d error=%v", changed, err)
	}
}

func dragonConfigFixtureFiles(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := make(map[string][]byte)
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		contents, err := os.ReadFile(path)
		if err == nil {
			files[relative] = contents
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}
