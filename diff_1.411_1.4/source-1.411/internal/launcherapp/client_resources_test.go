package launcherapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingOrCorruptMessageDefinitionsFailBeforeLaunch(t *testing.T) {
	root := t.TempDir()
	for _, value := range []struct {
		name string
		data []byte
	}{
		{"missing", nil},
		{"empty", []byte{}},
		{"unrelated binary", []byte("cache is not a protocol schema")},
	} {
		t.Run(value.name, func(t *testing.T) {
			if value.data != nil {
				if err := os.WriteFile(filepath.Join(root, "QQTMsgData.bin"), value.data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkClientMessageDefinitions(root); err == nil || !strings.Contains(err.Error(), "QQTMsgData.bin") {
				t.Fatalf("expected actionable protocol resource error, got %v", err)
			}
		})
	}
}
