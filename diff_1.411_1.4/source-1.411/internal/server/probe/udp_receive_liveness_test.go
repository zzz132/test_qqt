package probe

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestUDPListenerSurvivesOversizedDatagram(t *testing.T) {
	// A valid administrator limit smaller than a UDP datagram must reject that
	// packet, not terminate the shared listener on Windows WSAEMSGSIZE.
	var log bytes.Buffer
	server := &Server{config: Config{MaxPacketSize: 64}, logWriter: &log}
	listener, client := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	server.wg.Add(1)
	go func() {
		defer close(done)
		server.serveUDP(ctx, listener, ListenerConfig{Name: "bounded-udp", Response: ResponseConfig{EchoAfterReceive: true}})
	}()
	t.Cleanup(func() {
		cancel()
		listener.Close()
		client.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("UDP listener failed to stop")
		}
	})
	address := listener.LocalAddr().(*net.UDPAddr)
	var payloads [][]byte
	for range 32 {
		payloads = append(payloads, bytes.Repeat([]byte{'x'}, 256))
	}
	payloads = append(payloads, []byte("valid-next-packet"))
	for _, payload := range payloads {
		if _, err := client.WriteToUDP(payload, address); err != nil {
			t.Fatal(err)
		}
	}
	client.SetReadDeadline(time.Now().Add(time.Second))
	buffer := make([]byte, 512)
	n, _, err := client.ReadFromUDP(buffer)
	if err != nil {
		server.mu.Lock()
		failure := server.firstErr
		server.mu.Unlock()
		t.Fatalf("UDP listener did not serve the next valid packet: %v; listener error: %v", err, failure)
	}
	if string(buffer[:n]) != "valid-next-packet" {
		t.Fatalf("oversized datagram was not rejected: %q", buffer[:n])
	}
	server.logMu.Lock()
	logText := log.String()
	server.logMu.Unlock()
	if count := strings.Count(logText, `"event":"datagram_rejected"`); count != 1 {
		t.Fatalf("oversized burst produced %d individual log records, want one sample", count)
	}
}
