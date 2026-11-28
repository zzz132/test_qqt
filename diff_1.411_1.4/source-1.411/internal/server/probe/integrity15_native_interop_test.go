package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestIntegrity15ActualNativeProducerAndGoDispatcherInteroperate(t *testing.T) {
	executable, root := os.Getenv("QQT_TEST_INTEGRITY15_NATIVE_EXE"), os.Getenv("QQT_TEST_CLIENT_ROOT")
	if executable == "" || root == "" {
		t.Skip("set the isolated native fixture executable and actual approved PE input root")
	}
	f, _ := integrity15IngressFixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	identity := f.owner.adventureSecurity.Load().identity
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "--pipe", filepath.Join(root, "Client.exe"), filepath.Join(root, "QQTSection.dll"), hex.EncodeToString(identity[:]))
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	command.Stderr = &diagnostics
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { command.Process.Kill() })
	scanner := bufio.NewScanner(output)
	lastNotice := func() string {
		t.Helper()
		var text string
		for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, wire) {
			if packet.Command == game.SectionChatNotifyCommand && len(packet.Payload) >= 6 {
				n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
				if len(packet.Payload) >= 6+n && strings.HasPrefix(string(packet.Payload[6:6+n]), "QQT_I15|") {
					text = string(packet.Payload[6 : 6+n])
				}
			}
		}
		if text == "" {
			t.Fatal("no actual server control delivered")
		}
		return text
	}
	for index, expected := range []string{"qqt_integrity15_ready", "qqt_integrity15_no_confirmed_change", "qqt_integrity15_ban_recorded"} {
		if !scanner.Scan() {
			t.Fatal("native fixture did not produce its real signed command", index, scanner.Err(), diagnostics.String())
		}
		// No Go re-signing or hand-written replacement of the native packet.
		request := ownerButtonPacket(t, f.owner, scanner.Text())
		result := dispatchReadyReentry(t, f, f.owner, request)
		if result.result != expected {
			t.Fatal("native/server wire contract drift", index, result.result)
		}
		if index < 2 {
			deliverReadyReentry(t, f, f.owner, request, result)
			if _, err = fmt.Fprintln(input, lastNotice()); err != nil {
				t.Fatal(err)
			}
		} else {
			deliverReadyReentry(t, f, f.owner, request, result)
		}
	}
	input.Close()
	if err = command.Wait(); err != nil {
		t.Fatal("native rejected the actual server's authenticated READY/ACK", err, diagnostics.String())
	}
	profile, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
	peer, peerErr := f.server.playerStore.Load(t.Context(), f.peer.UIN)
	events, eventErr := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || peerErr != nil || eventErr != nil || !profile.BanPermanent() || peer.BanActive(time.Now()) ||
		profile.GameInfo.ExtPoint != 100000 || profile.GameInfo.Point != 100000 || len(events) != 1 || events[0].UIN != f.owner.UIN {
		t.Fatal("actual native-to-Go action was not precise and atomic", profile, peer, events, err, peerErr, eventErr)
	}
}
