package clientintegrity15

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneratedNativeManifestMatchesServerSemanticIdentity(t *testing.T) {
	path := filepath.Join("..", "..", "..", "native", "qqt-features", "integrity15_baseline.h")
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), `manifestSHA256[] = "`+ManifestSHA256()+`"`) {
		t.Fatal("native/server manifest drift: regenerate only from the reviewed single-address manifest", err)
	}
}
