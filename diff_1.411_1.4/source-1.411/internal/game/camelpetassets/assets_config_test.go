package camelpetassets

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCamelConfigPreflightRejectsWhitespaceAliases(t *testing.T) {
	valid := "[Pet25915]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=130\r\n"
	for _, tc := range []struct {
		name, config, want string
	}{
		{"borrowed-indented-growth", "[Pet25029]\r\nLevel1=100\r\n  Level4 = 129\r\nLevel7=49\r\n", "already used"},
		{"borrowed-tabbed-adult", "[Pet25029]\r\nLevel1=100\r\nLevel4=48\r\n\tLevel7 = 130\t\r\n", "already used"},
		{"indented-duplicate-level", valid + " \tLeVeL4 = 48\r\n", "different growth models"},
		{"indented-extra-level", valid + " Level8=49\r\n", "different growth models"},
		{"space-padded-duplicate-section", valid + "\r\n[ Pet25915 ]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=130\r\n", "duplicate"},
		{"split-growth-value", "[Pet25915]\r\nLevel1=100\r\nLevel4=\r\n129\r\nLevel7=130\r\n", "different growth models"},
		{"split-adult-value", "[Pet25915]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=\r\n130\r\n", "different growth models"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFixture(t, root, "config/PetCfg.ini", []byte(tc.config))
			writeFixture(t, root, "object/pet/pet100_stand.img", []byte("shared model remains"))
			if changed, err := Install(root); changed != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("preflight = %d, %v; expected no writes and %q", changed, err, tc.want)
			}
			config, err := os.ReadFile(filepath.Join(root, "config", "PetCfg.ini"))
			if err != nil || !bytes.Equal(config, []byte(tc.config)) {
				t.Fatal("failed preflight changed the input config")
			}
			shared, err := os.ReadFile(filepath.Join(root, "object", "pet", "pet100_stand.img"))
			if err != nil || string(shared) != "shared model remains" {
				t.Fatal("failed preflight changed the shared original model")
			}
			if _, err := os.Stat(filepath.Join(root, "res")); !os.IsNotExist(err) {
				t.Fatal("failed preflight staged resource files")
			}
		})
	}
}

func TestCamelConfigPreservesIndentedMappingAndIdempotence(t *testing.T) {
	root := t.TempDir()
	original := []byte("[Pet25029]\r\nLevel1=100\r\nLevel4=48\r\nLevel7=49\r\n\r\n  [ pEt25915 ] \r\n\tLevel1 = 100\r\n  Level4 = 129 \r\n\tLevel7=130\t\r\n\r\n[Public]\r\nvalue=7\r\n")
	writeFixture(t, root, "config/PetCfg.ini", original)
	manifest, err := Validate()
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := Install(root); err != nil || changed != len(manifest.Files) {
		t.Fatalf("first install = %d, %v; expected resource writes only", changed, err)
	}
	actual, err := os.ReadFile(filepath.Join(root, "config", "PetCfg.ini"))
	if err != nil || !bytes.Equal(actual, original) {
		t.Fatal("valid existing configuration was modified")
	}
	if changed, err := Install(root); err != nil || changed != 0 {
		t.Fatalf("repeat install = %d, %v", changed, err)
	}
}
