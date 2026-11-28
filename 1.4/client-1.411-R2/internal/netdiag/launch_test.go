package netdiag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackagedToolDetectsClientRootFromToolsNetdiag(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "configs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "QQTang-Client.exe"), []byte("launcher fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(root, "tools", "netdiag", "qqt-netdiag.exe")
	if got, _, ok := DetectRoot(executable); !ok || got != root {
		t.Fatalf("packaged root = %q, found %v; want %q", got, ok, root)
	}
}

func TestChildEnvironmentOnlyAddsObservationSwitch(t *testing.T) {
	t.Setenv("QQT_RECEIVE_PREFLIGHT", "1")
	t.Setenv("QQT_SOCKET_OBSERVE", "0")
	environment := childEnvironment()
	observe := 0
	for _, item := range environment {
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		switch strings.ToUpper(key) {
		case "QQT_RECEIVE_PREFLIGHT":
			t.Fatalf("QQT_RECEIVE_PREFLIGHT must not be forwarded: %s", item)
		case "QQT_SOCKET_OBSERVE":
			observe++
			if value != "1" {
				t.Fatalf("QQT_SOCKET_OBSERVE = %q, want 1", value)
			}
		}
	}
	if observe != 1 {
		t.Fatalf("QQT_SOCKET_OBSERVE appears %d times, want exactly 1", observe)
	}
}

func TestResolveRootRejectsArbitraryDirectory(t *testing.T) {
	dir := t.TempDir()
	if _, err := ResolveRoot(dir); err == nil {
		t.Fatal("empty directory must not be accepted as an install root")
	}
}
