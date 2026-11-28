package probe

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func qqt2ProbePair(t *testing.T) (peerProbeFixture, [2]game.PeerTransportPacket, [2]game.DirectPeerOffer) {
	t.Helper()
	f := newPeerProbeFixture(t, 3, roomstate.GameTypeAdventure)
	f.hello(t, 0, 1)
	f.hello(t, 1, 1)
	var packets [2]game.PeerTransportPacket
	var offers [2]game.DirectPeerOffer
	for index := range 2 {
		var err error
		packets[index], offers[index], err = game.DecryptDirectPeerOffer(recoveryTestRead(t, f.sockets[index]), f.keys[index])
		if err != nil {
			t.Fatal(err)
		}
	}
	return f, packets, offers
}

// Exercise authenticated endpoint recovery at a second server UDP socket,
// keeping the player's address identical. Plain Type-1 cannot change this
// binding. No production socket is restarted.
func qqt2ProbeRebindListener(t *testing.T, f peerProbeFixture, player int) peerProbeFixture {
	t.Helper()
	changed := f
	changed.listener = listenRoomPeerUDPTest(t)
	t.Cleanup(func() { changed.listener.Close() })
	p := f.players[player]
	recoveryTestExchange(t, f.server, changed.listener, f.sockets[player], p, f.keys[player], f.ids[player], 1)
	f.server.roomPeerUDPMu.Lock()
	endpoint := f.server.roomPeerUDPPresence[p.UIN]
	f.server.roomPeerUDPMu.Unlock()
	if endpoint.Connection != changed.listener || endpoint.Address.String() != f.sockets[player].LocalAddr().String() {
		t.Fatal("registration did not retain the unchanged player address")
	}
	return changed
}

func TestPeerDirectProbeQQT2ReboundSenderCannotUseOldProof(t *testing.T) {
	for changedIndex := range 2 {
		t.Run(fmt.Sprint(changedIndex), func(t *testing.T) {
			f, packets, offers := qqt2ProbePair(t)
			other := 1 - changedIndex
			key := peerDirectPairKey{f.players[0].UIN, f.players[1].UIN}
			link := f.server.peerDirectProbes.links[key]
			f.proof(t, other, changedIndex, 2, packets[other].Generation, offers[other].Key, offers[other].LocalNonce, offers[other].RemoteNonce)
			if link.ready || !link.proved[other] {
				t.Fatal("initial one-sided proof is invalid")
			}
			changed := qqt2ProbeRebindListener(t, f, changedIndex)
			changed.proof(t, changedIndex, other, 2, packets[changedIndex].Generation, offers[changedIndex].Key, offers[changedIndex].LocalNonce, offers[changedIndex].RemoteNonce)
			if link.ready || link.proved[changedIndex] {
				t.Fatal("old proof from rebound sender activated stale socket candidate")
			}
		})
	}
}

func TestPeerDirectProbeQQT2HelloRebindsOnlyChangedSocket(t *testing.T) {
	f, packets, _ := qqt2ProbePair(t)
	registry := &f.server.peerDirectProbes
	key := peerDirectPairKey{f.players[0].UIN, f.players[1].UIN}
	oldLink := registry.links[key]
	oldCapability := registry.caps[f.players[1].UIN]
	// A third player's independent candidate must survive a single-peer rebind.
	f.hello(t, 2, 1)
	healthyKey := peerDirectPairKey{f.players[0].UIN, f.players[2].UIN}
	healthy := registry.links[healthyKey]
	if healthy == nil {
		t.Fatal("third peer candidate is missing")
	}
	changed := qqt2ProbeRebindListener(t, f, 1)
	oldCapability.touched = time.Now().Add(-time.Second)
	changed.hello(t, 1, 2)
	current := registry.caps[f.players[1].UIN]
	if current == oldCapability || current.endpoint.Connection != changed.listener {
		t.Fatal("HELLO renewed the stale server socket instead of rebinding")
	}
	newLink := registry.links[key]
	if newLink == oldLink || newLink.generation == packets[1].Generation || newLink.ready || newLink.proved != [2]bool{} || oldLink.key != [32]byte{} {
		t.Fatal("changed socket inherited an old candidate/proof/key")
	}
	if registry.links[healthyKey] != healthy {
		t.Fatal("unrelated player's candidate changed")
	}
	packet, offer, err := game.DecryptDirectPeerOffer(recoveryTestRead(t, f.sockets[1]), f.keys[1])
	if err != nil || packet.Generation != newLink.generation || offer.Mode != game.PeerProbeOnly {
		t.Fatal("fresh candidate did not arrive at unchanged player endpoint", packet, err)
	}
	changed.proof(t, 1, 0, 3, packet.Generation, offer.Key, offer.LocalNonce, offer.RemoteNonce)
	if newLink.ready || !newLink.proved[1] {
		t.Fatal("new candidate bypassed bilateral proof")
	}
	// The host may still have a third-peer offer queued. Drive its ordinary
	// heartbeat after the resend interval and use the freshly received offer,
	// rather than reading the shared key directly out of the server registry.
	hostCapability := registry.caps[f.players[0].UIN]
	hostCapability.touched = time.Now().Add(-time.Second)
	f.hello(t, 0, 2)
	var hostPacket game.PeerTransportPacket
	var hostOffer game.DirectPeerOffer
	for attempt := 0; attempt < 4; attempt++ {
		hostPacket, hostOffer, err = game.DecryptDirectPeerOffer(recoveryTestRead(t, f.sockets[0]), f.keys[0])
		if err != nil {
			t.Fatal("invalid host offer", err)
		}
		if hostPacket.PeerUIN == f.players[1].UIN && hostPacket.Generation == packet.Generation {
			break
		}
	}
	if hostPacket.PeerUIN != f.players[1].UIN || hostPacket.Generation != packet.Generation || hostOffer.Key != offer.Key {
		t.Fatal("host did not receive refreshed socket candidate")
	}
	f.proof(t, 0, 1, 3, hostPacket.Generation, hostOffer.Key, hostOffer.LocalNonce, hostOffer.RemoteNonce)
	if !newLink.ready {
		t.Fatal("rebound candidate did not recover")
	}
	ready, err := game.OpenPeerTransport(recoveryTestRead(t, f.sockets[1]), f.keys[1])
	if err != nil || ready.Kind != game.PeerReady || !bytes.Equal(ready.Payload, []byte{game.PeerProbeOnly}) {
		t.Fatal("candidate enabled data offload or lost authenticated READY", ready, err)
	}
}

func TestPeerDirectProbeQQT2SameSocketHeartbeatRetainsCandidate(t *testing.T) {
	f, _, _ := qqt2ProbePair(t)
	registry := &f.server.peerDirectProbes
	key := peerDirectPairKey{f.players[0].UIN, f.players[1].UIN}
	link, capability := registry.links[key], registry.caps[f.players[1].UIN]
	capability.touched = time.Now().Add(-time.Second)
	f.hello(t, 1, 2)
	if registry.caps[f.players[1].UIN] != capability || registry.links[key] != link || capability.counter != 2 {
		t.Fatal("ordinary same-socket heartbeat reset the candidate")
	}
}
