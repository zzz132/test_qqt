package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// An actual 32-bit Winsock/CNG process negotiates with the Go handler and opens
// the exact datagrams sent by the production relay function. It is a protocol
// peer, not the game scene and does not claim complete native gameplay recovery.
func TestRoomPeerCompressionNativeSocket(t *testing.T) {
	exe := os.Getenv("QQT_RELAY_NATIVE_PEER_EXE")
	if exe == "" {
		t.Skip("set QQT_RELAY_NATIVE_PEER_EXE to the independently compiled x86 peer")
	}
	f := compressionTestFixture(t, 2)
	f.server.clearRoomPeerUDPIdentity(f.players[1].UIN)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--peer")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	processDone := make(chan error, 1)
	go func() { processDone <- cmd.Wait() }()
	defer func() {
		input.Close()
		cancel()
		select {
		case <-processDone:
		case <-time.After(2 * time.Second):
			t.Error("owned x86 peer did not terminate")
		}
	}()
	lines := make(chan string, 32)
	go func() {
		defer close(lines)
		scan := bufio.NewScanner(output)
		for scan.Scan() {
			select {
			case lines <- scan.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	readLine := func() string {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("x86 output ended: %s", stderr.String())
			}
			return line
		case <-ctx.Done():
			t.Fatalf("x86 timeout: %s", stderr.String())
			return ""
		}
	}
	p := compressionTestContext(f, 1, 1)
	hello, err := game.SealRelayCompressionControl(p, f.keys[1])
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(input, "%d\n%x\n%x\n", f.listener.LocalAddr().(*net.UDPAddr).Port, hello, f.keys[1])
	ready := strings.Fields(readLine())
	if len(ready) != 2 || ready[0] != "READY" {
		t.Fatalf("unexpected peer readiness: %v", ready)
	}
	port, err := strconv.Atoi(ready[1])
	if err != nil || port < 1 {
		t.Fatal("invalid peer port")
	}
	negotiated := make(chan struct{})
	var once sync.Once
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		buffer := make([]byte, 2048)
		for ctx.Err() == nil {
			f.listener.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			n, from, e := f.listener.ReadFromUDP(buffer)
			if e != nil {
				continue
			}
			f.server.handleLegacyUDPControl(f.listener, "native-codec", "native-control", f.listener.LocalAddr().String(), from, buffer[:n])
			if f.server.roomPeerCompression.count.Load() != 0 {
				once.Do(func() { close(negotiated) })
			}
		}
	}()
	defer func() { cancel(); <-serverDone }()
	fmt.Fprintln(input, "START")
	select {
	case <-negotiated:
	case <-ctx.Done():
		t.Fatal("native HELLO was not authenticated")
	}
	targets := compressionTestTargets(f)
	if len(targets) != 1 || targets[0].Address.Port != port {
		t.Fatal("native peer endpoint not registered")
	}
	var rawBytes, wireBytes uint64
	for _, step := range []struct {
		sequence uint32
		npcs     int
	}{{2, 16}, {1, 4}, {3, 1}, {3, 1}, {4, 16}} {
		raw := compressionTestPacket(t, f, step.sequence, step.npcs)
		if step.sequence == 1 {
			bad, ok := f.server.compressRoomPeerPayload(targets[0], 7, raw, time.Now())
			if !ok {
				t.Fatal("bad-MAC test fixture not compressed")
			}
			bad = bytes.Clone(bad)
			bad[len(bad)-1] ^= 1
			if _, err := f.listener.WriteToUDP(bad, targets[0].Address); err != nil {
				t.Fatal(err)
			}
		}
		f.server.relayLegacyUDPMulticastPayload(f.listener, "native-codec", f.listener.LocalAddr().String(), f.players[0].UIN, 7, raw, targets, "current")
		for {
			fields := strings.Fields(readLine())
			if len(fields) != 3 || fields[0] != "DATA" {
				t.Fatalf("unexpected native output %v", fields)
			}
			n, err := strconv.Atoi(fields[1])
			if err != nil {
				t.Fatal(err)
			}
			restored, err := hex.DecodeString(fields[2])
			if err != nil {
				t.Fatal(err)
			}
			if len(restored) == 24 {
				continue
			} // Unchanged original presence reply.
			if !bytes.Equal(restored, raw) {
				t.Fatalf("Go to actual x86 receiver changed native bytes seq=%d", step.sequence)
			}
			if step.npcs > 1 && n >= len(raw) {
				t.Fatal("large packet did not compress")
			}
			if step.npcs == 1 && n != len(raw) {
				t.Fatal("small native packet was not raw")
			}
			rawBytes += uint64(len(raw))
			wireBytes += uint64(n)
			break
		}
	}
	fmt.Fprintln(input, "STOP")
	select {
	case err := <-processDone:
		if err != nil {
			t.Fatalf("x86 peer exit %v: %s", err, stderr.String())
		}
		processDone <- nil
	case <-ctx.Done():
		t.Fatal("x86 peer failed STOP")
	}
	t.Logf("Go actual UDP -> x86 CNG -> exact native bytes: five packets incl duplicate/out-of-order; data bytes %d -> %d; initial codec controls=261, presence request/reply=48; one rejected bad-MAC packet additional", rawBytes, wireBytes)
}
