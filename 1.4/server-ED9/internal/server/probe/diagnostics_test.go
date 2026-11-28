package probe

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/protocol/capture"
)

func TestDefaultDiagnosticsSkipPacketLogsAndCapture(t *testing.T) {
	var output bytes.Buffer
	server := &Server{logWriter: &output}
	for index := 0; index < 10_000; index++ {
		server.capturePacket("tcp-1", "client_to_server", "tcp", "local", "remote", []byte{1, 2, 3})
		server.log(logEvent{Level: "debug", Event: "message_received"})
	}
	server.log(logEvent{Level: "warn", Event: "room_peer_udp_rejected", ErrorContext: "unauthorized"})
	if strings.Count(output.String(), "\n") != 1 || !strings.Contains(output.String(), "room_peer_udp_rejected") {
		t.Fatalf("default diagnostics output = %q", output.String())
	}
}

func TestAdventureStartDeliveryStaysVisibleAtDefaultLogLevel(t *testing.T) {
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	go io.Copy(io.Discard, clientSide)
	var output bytes.Buffer
	server := &Server{logWriter: &output}
	cleanupTestTCPSenders(t, server)
	if !server.writeTCP(serverSide, "peer-1", "local", "remote", []byte{1}, "qqt_adventure_game_begin_map_1648_peer") {
		t.Fatal("GAME_BEGIN write failed")
	}
	if !server.writeTCP(serverSide, "peer-1", "local", "remote", []byte{2}, "qqt_adventure_create_pve_npc_boss_map_1648_peer") {
		t.Fatal("CREATE_PVENPC_BOSS write failed")
	}
	if !server.writeTCP(serverSide, "peer-1", "local", "remote", []byte{3}, "qqt_room_chat") {
		t.Fatal("routine write failed")
	}
	if got := output.String(); strings.Count(got, "message_sent") != 2 ||
		!strings.Contains(got, "qqt_adventure_game_begin") ||
		!strings.Contains(got, "qqt_adventure_create_pve_npc_boss") ||
		strings.Contains(got, "qqt_room_chat") {
		t.Fatalf("default match-delivery logs = %q", got)
	}
}

func TestCaptureLimitEmitsOneWarningWithoutStoppingServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.jsonl")
	writer, err := capture.OpenLimited(path, 700)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	var output bytes.Buffer
	server := &Server{capture: writer, config: Config{CaptureMaxMB: 1}, logWriter: &output}
	for index := 0; index < 100; index++ {
		server.capturePacket("tcp-1", "client_to_server", "tcp", "local", "remote", make([]byte, 40))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 700 || !server.captureStopped.Load() || strings.Count(output.String(), "capture_limit_reached") != 1 || server.firstErr != nil {
		t.Fatalf("capture state: size=%d stopped=%t output=%q server error=%v", info.Size(), server.captureStopped.Load(), output.String(), server.firstErr)
	}
}
