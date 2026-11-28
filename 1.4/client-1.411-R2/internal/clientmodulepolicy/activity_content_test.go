package clientmodulepolicy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadedActivityDataSurvivesModuleAdmissionAndRecovery(t *testing.T) {
	root, p := fixturePolicy(t)
	files := map[string][]byte{
		"object/platform/platform33000_stand.img":   []byte("QQF\x1aDIMG data"),
		"object/item/item33000_stand.img":           []byte("QQF\x1aDIMG data"),
		"res/uiRes/icon/platform/platform33000.img": []byte("QQF\x1aDIMG data"),
		"config/activity-content/items.tsv":         []byte("33000\tplatform\t33000\tb2e2cad4\tb2e2cad4\n"),
		".activity-content-installed.json":          []byte(`{"schema":1}`),
	}
	for name, b := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		lease, recovery, err := p.checkAndRecover(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		lease.Close()
		if recovery != nil {
			t.Fatal("activity data quarantined")
		}
		for name := range files {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(name))); err != nil {
				t.Fatal(err)
			}
		}
	}
}
