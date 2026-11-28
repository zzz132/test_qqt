//go:build windows

package launcherapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"qqtang/internal/clientadmission"
	"qqtang/internal/clientmodulepolicy"
	"testing"
)

func TestClientModulePolicyRejectsBeforeConfigurationOrNetwork(t *testing.T) {
	root := t.TempDir()
	game := filepath.Join(root, "runtime", "client-patched")
	if err := os.MkdirAll(game, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(game, "dinput.dll")
	if err := os.WriteFile(path, []byte("unapproved local module"), 0600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{root: root, admissionCheck: func(context.Context) clientadmission.Report {
		return clientadmission.Report{Verdict: clientadmission.Clear}
	}}
	_, err := m.StartNativeClient("invalid.example")
	var f *clientmodulepolicy.Failure
	if !errors.As(err, &f) || f.Reason != "unapproved_module" {
		t.Fatalf("external module did not stop startup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "configs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejection wrote configuration")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "unapproved local module" {
		t.Fatal("rejection changed external module")
	}
}
