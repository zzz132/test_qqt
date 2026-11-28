package probe

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNightNetworkProofRechecksSenderAfterRegistryWait(t *testing.T) {
	for changedIndex := range 2 {
		t.Run(fmt.Sprint(changedIndex), func(t *testing.T) {
			f, packets, offers := qqt2ProbePair(t)
			other := 1 - changedIndex
			registry := &f.server.peerDirectProbes
			link := registry.links[peerDirectPairKey{f.players[0].UIN, f.players[1].UIN}]
			f.proof(t, other, changedIndex, 2, packets[other].Generation, offers[other].Key, offers[other].LocalNonce, offers[other].RemoteNonce)
			if link.ready || !link.proved[other] {
				t.Fatal("invalid one-sided setup")
			}
			registry.mu.Lock()
			locked := true
			defer func() {
				if locked {
					registry.mu.Unlock()
				}
			}()
			done := make(chan struct{})
			go func() {
				defer close(done)
				f.proof(t, changedIndex, other, 2, packets[changedIndex].Generation, offers[changedIndex].Key, offers[changedIndex].LocalNonce, offers[changedIndex].RemoteNonce)
			}()
			deadline := time.Now().Add(3 * time.Second)
			for {
				stack := make([]byte, 256<<10)
				n := runtime.Stack(stack, true)
				blocked := false
				for _, g := range strings.Split(string(stack[:n]), "\n\n") {
					if strings.Contains(g, "handlePeerDirectProbe") && strings.Contains(g, "[sync.Mutex.Lock]:") && !strings.Contains(g, "peerDirectStage(") && !strings.Contains(g, "OpenPeerTransport(") && !strings.Contains(g, "validateLegacyUDPSender(") {
						blocked = true
					}
				}
				if blocked {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("fixture: proof did not block on registry mutex")
				}
				runtime.Gosched()
			}
			// Complete a real authenticated recovery while the old proof is queued.
			// It keeps the client IP:port but changes the actual server UDP socket.
			changed := qqt2ProbeRebindListener(t, f, changedIndex)
			if changed.listener == f.listener {
				t.Fatal("fixture: listener not replaced")
			}
			registry.mu.Unlock()
			locked = false
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("fixture: proof handler stalled")
			}
			if link.ready || link.proved[changedIndex] {
				t.Fatal("queued old proof activated stale candidate after authenticated endpoint recovery completed")
			}
		})
	}
}
