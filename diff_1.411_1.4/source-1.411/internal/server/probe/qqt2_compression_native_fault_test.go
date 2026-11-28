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
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// An ordinary UDP proxy discards exactly one negotiation datagram. The x86
// companion uses its real clock, poll interval and CNG adapter. This is not a
// native scene, full ACK lifecycle, direct transport or automatic sanction test.
func TestQQT2CompressionNativeControlLoss(t *testing.T) {
	exe := os.Getenv("QQT_RELAY_NATIVE_PEER_EXE")
	if exe == "" {
		t.Skip("set QQT_RELAY_NATIVE_PEER_EXE to the independently compiled x86 peer")
	}
	for _, lostKind := range []byte{game.RelayCompressionHello, game.RelayCompressionAck, game.RelayCompressionConfirm} {
		t.Run(fmt.Sprintf("drop_kind_%d_once", lostKind), func(t *testing.T) {
			f := compressionTestFixture(t, 2)
			f.server.clearRoomPeerUDPIdentity(f.players[1].UIN)
			proxy := listenRoomPeerUDPTest(t)
			t.Cleanup(func() { proxy.Close() })
			ctx, cancel := context.WithTimeout(context.Background(), 23*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "--peer-loss-test")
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
			if err := cmd.Start(); err != nil {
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
					t.Error("owned native fault peer did not terminate")
				}
			}()
			lines := make(chan string, 32)
			go func() {
				defer close(lines)
				scanner := bufio.NewScanner(output)
				for scanner.Scan() {
					select {
					case lines <- scanner.Text():
					case <-ctx.Done():
						return
					}
				}
			}()
			readLine := func() string {
				select {
				case line, open := <-lines:
					if !open {
						t.Fatal("native fault peer output closed")
					}
					return line
				case <-ctx.Done():
					t.Fatal("native fault peer timed out")
					return ""
				}
			}
			p := compressionTestContext(f, 1, 1)
			hello, err := game.SealRelayCompressionControl(p, f.keys[1])
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(input, "%d\n%x\n%x\n", proxy.LocalAddr().(*net.UDPAddr).Port, hello, f.keys[1])
			ready := strings.Fields(readLine())
			if len(ready) != 2 || ready[0] != "READY" {
				t.Fatalf("native readiness: %v", ready)
			}
			port, err := strconv.Atoi(ready[1])
			if err != nil || port < 1 || port > 65535 {
				t.Fatal("invalid native UDP port")
			}
			peer := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
			relay := f.listener.LocalAddr().(*net.UDPAddr)
			var dropped atomic.Int32
			var helloCount, ackCount, confirmCount atomic.Int32
			proxyDone := make(chan struct{})
			go func() {
				defer close(proxyDone)
				buffer := make([]byte, 2048)
				for ctx.Err() == nil {
					proxy.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
					n, from, err := proxy.ReadFromUDP(buffer)
					if err != nil {
						continue
					}
					if !from.IP.IsLoopback() || from.Port != relay.Port && from.Port != peer.Port {
						continue
					}
					if control, err := game.DecodeRelayCompressionControl(buffer[:n]); err == nil {
						switch control.Kind {
						case game.RelayCompressionHello:
							helloCount.Add(1)
						case game.RelayCompressionAck:
							ackCount.Add(1)
						case game.RelayCompressionConfirm:
							confirmCount.Add(1)
						}
						if control.Kind == lostKind && dropped.CompareAndSwap(0, 1) {
							continue
						}
					}
					target := relay
					if from.Port == relay.Port {
						target = peer
					}
					if _, err := proxy.WriteToUDP(buffer[:n], target); err != nil {
						return
					}
				}
			}()
			serverDone := make(chan struct{})
			go func() {
				defer close(serverDone)
				buffer := make([]byte, 2048)
				for ctx.Err() == nil {
					f.listener.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
					n, from, err := f.listener.ReadFromUDP(buffer)
					if err == nil {
						f.server.handleLegacyUDPControl(f.listener, "qqt2-control-loss", "native-peer",
							f.listener.LocalAddr().String(), from, buffer[:n])
					}
				}
			}()
			defer func() { cancel(); <-serverDone; <-proxyDone }()
			fmt.Fprintln(input, "START")
			await := func(predicate func() bool, label string) {
				t.Helper()
				for !predicate() {
					select {
					case <-ctx.Done():
						t.Fatalf("waiting for %s", label)
					case <-time.After(2 * time.Millisecond):
					}
				}
			}
			await(func() bool { return dropped.Load() == 1 }, "one dropped control")
			await(func() bool { return len(compressionTestTargets(f)) == 1 }, "ordinary presence registration")
			if f.server.roomPeerCompression.count.Load() != 0 {
				t.Fatal("loss enabled compression without completed confirmation")
			}
			targets := compressionTestTargets(f)
			if len(targets) != 1 || targets[0].Address.Port != proxy.LocalAddr().(*net.UDPAddr).Port {
				t.Fatal("proxy endpoint not registered")
			}
			sendAndVerify := func(sequence uint32, compressed bool) {
				t.Helper()
				raw := compressionTestPacket(t, f, sequence, 16)
				f.server.relayLegacyUDPMulticastPayload(f.listener, "qqt2-control-loss", f.listener.LocalAddr().String(),
					f.players[0].UIN, 7, raw, targets, "current")
				for {
					fields := strings.Fields(readLine())
					if len(fields) != 3 || fields[0] != "DATA" {
						t.Fatalf("unexpected native reply: %v", fields)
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
					}
					if !bytes.Equal(restored, raw) || (n < len(raw)) != compressed {
						t.Fatal("loss fallback/renewal changed exact native delivery")
					}
					return
				}
			}
			sendAndVerify(1, false)
			await(func() bool { return f.server.roomPeerCompression.count.Load() == 1 }, "native periodic renewal")
			for _, sequence := range []uint32{4, 3, 4} {
				sendAndVerify(sequence, true)
			}
			fmt.Fprintln(input, "STOP")
			select {
			case err := <-processDone:
				if err != nil {
					t.Fatalf("native exit %v: %s", err, stderr.String())
				}
				processDone <- nil
			case <-ctx.Done():
				t.Fatal("native STOP timed out")
			}
			t.Logf("lost_kind=%d dropped=%d hello=%d ack=%d confirm=%d raw_deliveries=1 compressed_deliveries=3 native_scene=false",
				lostKind, dropped.Load(), helloCount.Load(), ackCount.Load(), confirmCount.Load())
		})
	}
}
