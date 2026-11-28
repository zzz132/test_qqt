package probe

import (
	"path/filepath"
	"testing"
)

func TestServerConstructsFourReadConnectionsAndKeepsMainSerial(t *testing.T) {
	root := t.TempDir()
	// Check construction and owned-store cleanup without starting background
	// loops whose context lifetime is supplied separately by the caller.
	server, err := New(Config{
		CaptureRoot: root, DatabasePath: filepath.Join(root, "players.sqlite"),
		LogFile: filepath.Join(root, "server.jsonl"), MaxPacketSize: 65536,
		Listeners: []ListenerConfig{{Name: "game", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	view := server.playerStore.LobbyReadView()
	if view == nil || view.Stats().MaxOpenConnections != 4 {
		t.Fatal("production server construction did not prepare the bounded lobby reader")
	}
	if main := server.playerStore.DiagnosticDBStats(); main.MaxOpenConnections != 1 {
		t.Fatalf("primary account/mutation pool changed: %+v", main)
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if view.Stats().OpenConnections != 0 || server.playerStore.DiagnosticDBStats().OpenConnections != 0 {
		t.Fatal("server shutdown retained database connections")
	}
}
