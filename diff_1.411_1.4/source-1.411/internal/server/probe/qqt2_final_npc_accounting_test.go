package probe

import (
	"bytes"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// These regressions reuse the existing pre-authenticated room fixture,
// synthetic catalog files and drained net.Pipe connections. No client,
// installed maps or database is
// opened. The legacy NEXT_MAP decoder is the fixture's existing nil-security
// path; the full TCP test still exercises account ownership, current socket
// membership, the room actor, the final-doorway handler and ordered delivery.
// It does not test a real login/GCM handshake or native UDP delivery.

const webAnticheatCTestTimeout = 5 * time.Second

func webAnticheatCLegacyFixture(t *testing.T) (*Server, *connectionSession, *connectionSession, *match.AdventureBattle) {
	t.Helper()
	server, owner, peer, battle := newAdventureKillTransitionFixture(t)
	root := t.TempDir()
	assets := map[string]string{
		filepath.Join("map", "mapDesc.py"):               "(1601, 'pve', 'legacy-final', 15, 13, 4, 'pve01.map', 'x', 'x', 0, '', 1, 3),\n",
		filepath.Join("map", "pve01.map"):                "synthetic-map-hash-input",
		filepath.Join("config", "Continue.ini"):          "[public]\ncontinuenum=1\n[continue1]\nmaps=1601\n",
		filepath.Join("object", "mapElem", "mapElem.py"): "class QQTMapElem1(QQTMapElem):\n    imageID = 1\n    GridAttr = (0,)\n",
	}
	for relative, contents := range assets {
		path := filepath.Join(root, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	server.mapCatalog = catalog
	if server.adventureRules != nil || server.playerStore != nil || server.adventureSecurity != nil {
		t.Fatal("fixture must retain unknown NPC count, synthetic profiles and legacy NEXT_MAP decoding")
	}
	if current, ok := catalog.Map(1601); !ok || current.SequenceID != 1 {
		t.Fatalf("fixture current map = %+v, exists=%v", current, ok)
	}
	if _, hasNext := catalog.Next(1601); hasNext {
		t.Fatal("fixture must have a real catalog final doorway")
	}
	t.Cleanup(func() {
		server.liveMu.RLock()
		connections := make([]net.Conn, 0, len(server.liveSessions))
		for connection := range server.liveSessions {
			connections = append(connections, connection)
		}
		server.liveMu.RUnlock()
		for _, connection := range connections {
			server.stopTCP(connection)
		}
		server.liveMu.RLock()
		senders := make([]*tcpSender, 0, len(server.tcpSenders))
		for _, sender := range server.tcpSenders {
			senders = append(senders, sender)
		}
		server.liveMu.RUnlock()
		for _, sender := range senders {
			if !webAnticheatCWait(sender.exited) {
				t.Error("fixture cleanup timed out waiting for TCP sender")
			}
		}
		closed := make(chan struct{})
		go func() {
			server.roomActors.close()
			close(closed)
		}()
		if !webAnticheatCWait(closed) {
			t.Error("fixture cleanup timed out waiting for room actor")
		}
	})
	return server, owner, peer, battle
}

// A gate blocks only the first actual TCP write, after the room actor has
// accepted the doorway. Captured writes are copies, protected for -race.
type webAnticheatCConn struct {
	net.Conn
	gate        bool
	entered     chan struct{}
	released    chan struct{}
	enterOnce   sync.Once
	releaseOnce sync.Once
	mu          sync.Mutex
	writes      [][]byte
}

func webAnticheatCWrapConnection(t *testing.T, server *Server, session *connectionSession, gate bool) *webAnticheatCConn {
	t.Helper()
	original := session.connection
	wrapped := &webAnticheatCConn{Conn: original, gate: gate, entered: make(chan struct{}), released: make(chan struct{})}
	// No dispatch runs during fixture setup. Keep the live registry's key and
	// the session's owning connection identical, as required by the B guard.
	server.liveMu.Lock()
	if server.liveSessions[original] != session || server.tcpSenders[original] != nil {
		server.liveMu.Unlock()
		t.Fatal("fixture connection must be current and have no existing TCP sender before wrapping")
	}
	delete(server.liveSessions, original)
	server.liveSessions[wrapped] = session
	server.liveMu.Unlock()
	session.connection = wrapped
	return wrapped
}

func (connection *webAnticheatCConn) release() {
	connection.releaseOnce.Do(func() { close(connection.released) })
}

func (connection *webAnticheatCConn) Close() error {
	connection.release()
	return connection.Conn.Close()
}

func (connection *webAnticheatCConn) Write(data []byte) (int, error) {
	if connection.gate {
		connection.enterOnce.Do(func() {
			close(connection.entered)
			// Dispatch waits are bounded; their cleanup (or Close) releases
			// this gate. An independent timer must not end the test window.
			<-connection.released
		})
	}
	n, err := connection.Conn.Write(data)
	if n > 0 {
		connection.mu.Lock()
		connection.writes = append(connection.writes, append([]byte(nil), data[:n]...))
		connection.mu.Unlock()
	}
	return n, err
}

func (connection *webAnticheatCConn) packets() [][]byte {
	connection.mu.Lock()
	defer connection.mu.Unlock()
	result := make([][]byte, len(connection.writes))
	for index, packet := range connection.writes {
		result[index] = append([]byte(nil), packet...)
	}
	return result
}

func webAnticheatCWait(done <-chan struct{}) bool {
	timer := time.NewTimer(webAnticheatCTestTimeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

type webAnticheatCTCPCall struct {
	done     chan struct{}
	keep     bool
	panicked any
}

func webAnticheatCStartTCP(server *Server, sender *connectionSession, packet []byte) *webAnticheatCTCPCall {
	call := &webAnticheatCTCPCall{done: make(chan struct{})}
	connection := sender.connection
	go func() {
		defer func() {
			call.panicked = recover()
			close(call.done)
		}()
		call.keep = server.handleTCPMessage(connection,
			ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTGameEventRelay: true}},
			sender, "web-anticheat-C", "local", sender.remoteAddress, packet)
	}()
	return call
}

func webAnticheatCRequireTCP(t *testing.T, call *webAnticheatCTCPCall) {
	t.Helper()
	if !webAnticheatCWait(call.done) {
		t.Fatal("fixture TCP dispatch timed out")
	}
	if call.panicked != nil || !call.keep {
		t.Fatalf("fixture TCP dispatch failed: keep=%v panic=%v", call.keep, call.panicked)
	}
}

func webAnticheatCEventPacket(t *testing.T, sender *connectionSession, tag uint32, schema uint16, body []byte) []byte {
	t.Helper()
	payload, err := game.MarshalGameEventPayload(sender.UIN, tag, schema, body)
	if err != nil {
		t.Fatal(err)
	}
	return testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, sender.RoomID, sender.UIN, payload)
}

func webAnticheatCStatistics(t *testing.T, battle *match.AdventureBattle, playerID uint16) match.AdventurePlayerStatistics {
	t.Helper()
	statistics, err := battle.PlayerStatistics(playerID)
	if err != nil {
		t.Fatal(err)
	}
	return statistics
}

func webAnticheatCRequireDeathACK(t *testing.T, connection *webAnticheatCConn, previous int, uin, tag uint32, body []byte) {
	t.Helper()
	packets := connection.packets()
	if len(packets) != previous+1 {
		t.Fatalf("death must produce one reliable ACK without a second scene notification: writes=%d, previous=%d", len(packets), previous)
	}
	inspection, err := game.InspectLocalPacket(packets[previous])
	if err != nil || inspection.Command != game.GameEventRequestCommand || inspection.EnvelopeUIN != uin {
		t.Fatalf("death ACK envelope = %+v, err=%v", inspection, err)
	}
	event, err := game.ParseGameEventPayload(inspection.Payload)
	if err != nil || event.UIN != uin || event.ClientTag != tag || event.Schema != game.NotifyPlayerDieEvent || !bytes.Equal(event.Body, body) {
		t.Fatalf("death ACK lost the native request body: event=%+v err=%v", event, err)
	}
}

func TestWebAnticheatCFinalDoorwaySealsNPCAccountingBeforeTCPDelivery(t *testing.T) {
	server, owner, peer, battle := webAnticheatCLegacyFixture(t)
	ownerConnection := webAnticheatCWrapConnection(t, server, owner, false)
	peerConnection := webAnticheatCWrapConnection(t, server, peer, true)
	var calls []*webAnticheatCTCPCall
	start := func(sender *connectionSession, packet []byte) *webAnticheatCTCPCall {
		call := webAnticheatCStartTCP(server, sender, packet)
		calls = append(calls, call)
		return call
	}
	t.Cleanup(func() {
		// The failure path must also free the blocked peer and its queued ACK.
		peerConnection.release()
		server.stopTCP(peerConnection)
		server.stopTCP(ownerConnection)
		for _, call := range calls {
			if !webAnticheatCWait(call.done) {
				t.Error("fixture cleanup timed out waiting for handleTCPMessage")
			} else if call.panicked != nil {
				t.Errorf("fixture TCP dispatch panicked during cleanup: %v", call.panicked)
			}
		}
	})

	// Identical contents are valid for repeated monster types. Tags distinguish
	// these test requests, not NPC instances; no instance field is invented.
	body := adventureTransitionDeathBody(t, 30001, 1000)
	for _, tag := range []uint32{10, 11} {
		previous := len(ownerConnection.packets())
		webAnticheatCRequireTCP(t, start(owner, webAnticheatCEventPacket(t, owner, tag, game.NotifyPlayerDieEvent, body)))
		webAnticheatCRequireDeathACK(t, ownerConnection, previous, owner.UIN, tag, body)
	}
	ownerID, peerID := owner.Profile.PlayerID, peer.Profile.PlayerID
	beforeOwner := webAnticheatCStatistics(t, battle, ownerID)
	beforePeer := webAnticheatCStatistics(t, battle, peerID)
	if beforeOwner.KillCount != 2 || beforePeer.KillCount != 2 || !battle.CanAdvanceStage() {
		t.Fatalf("legacy pre-doorway control failed: owner=%+v peer=%+v canAdvance=%v", beforeOwner, beforePeer, battle.CanAdvanceStage())
	}

	// A living non-arbitrator may request the real final doorway. Hold its ACK
	// at net.Conn.Write, leaving the independent current arbitrator connected.
	doorwayBody := binary.BigEndian.AppendUint16(nil, peerID)
	doorwayBody = binary.BigEndian.AppendUint32(doorwayBody, 1001)
	doorwayBody = binary.BigEndian.AppendUint32(doorwayBody, game.NoRemoteContinueFileIDWire)
	doorwayBody = binary.BigEndian.AppendUint32(doorwayBody, game.UnspecifiedNextMapIDWire)
	doorway := start(peer, webAnticheatCEventPacket(t, peer, 20, game.RequestGameNextMap, doorwayBody))
	select {
	case <-peerConnection.entered:
	case <-doorway.done:
		t.Fatalf("fixture doorway never reached its first write: keep=%v panic=%v", doorway.keep, doorway.panicked)
	case <-time.After(webAnticheatCTestTimeout):
		t.Fatal("fixture doorway did not reach its first write before timeout")
	}
	winners, authoritative := battle.AuthoritativeFinalResults()
	if !authoritative || len(winners) != 2 {
		t.Fatalf("fixture blocked before the final doorway was accepted: authoritative=%v winners=%+v", authoritative, winners)
	}
	for _, winner := range winners {
		if !winner.Won {
			t.Fatalf("fixture final doorway did not capture team victory: %+v", winners)
		}
	}
	state, exists := server.worldState().Room(owner.RoomID)
	if !exists || state.Snapshot().Phase != roomstate.PhaseInMatch {
		t.Fatal("fixture settled the room before the held ACK")
	}

	// Even exact retries keep their ACK. The terminal server fact, rather
	// than body identity, is what must prevent additional NPC accounting.
	latePacket := webAnticheatCEventPacket(t, owner, 12, game.NotifyPlayerDieEvent, body)
	for attempt := 0; attempt < 2; attempt++ {
		previous := len(ownerConnection.packets())
		webAnticheatCRequireTCP(t, start(owner, latePacket))
		webAnticheatCRequireDeathACK(t, ownerConnection, previous, owner.UIN, 12, body)
	}
	afterOwner := webAnticheatCStatistics(t, battle, ownerID)
	afterPeer := webAnticheatCStatistics(t, battle, peerID)
	if afterOwner != beforeOwner || afterPeer != beforePeer {
		t.Fatalf("web-anticheat-C: NPC accounting changed after final doorway: owner before=%+v after=%+v peer before=%+v after=%+v", beforeOwner, afterOwner, beforePeer, afterPeer)
	}
}

func TestWebAnticheatCLegacyNPCDeathAuthorityAndIdenticalBodyControls(t *testing.T) {
	server, owner, peer, battle := webAnticheatCLegacyFixture(t)
	body := adventureTransitionDeathBody(t, 30001, 1000)
	untrusted := sendAdventureTransitionEvent(t, server, peer, 1, game.NotifyPlayerDieEvent, body)
	if len(untrusted.response) != 0 || len(untrusted.followUp) != 0 || untrusted.completeAdventureAfterSend {
		t.Fatalf("non-arbitrator NPC report gained authority: %+v", untrusted)
	}
	if statistics := webAnticheatCStatistics(t, battle, owner.Profile.PlayerID); statistics.KillCount != 0 {
		t.Fatalf("rejected NPC report changed accounting: %+v", statistics)
	}
	for _, tag := range []uint32{2, 3} {
		accepted := sendAdventureTransitionEvent(t, server, owner, tag, game.NotifyPlayerDieEvent, body)
		if len(accepted.response) == 0 || len(accepted.followUp) != 0 || accepted.completeAdventureAfterSend {
			t.Fatalf("current arbitrator identical-body NPC report lost its ACK: %+v", accepted)
		}
	}
	for _, playerID := range []uint16{owner.Profile.PlayerID, peer.Profile.PlayerID} {
		if statistics := webAnticheatCStatistics(t, battle, playerID); statistics.KillCount != 2 {
			t.Fatalf("legacy identical-body reports were incorrectly deduplicated for player %d: %+v", playerID, statistics)
		}
	}
}

func TestWebAnticheatCPlayerDeathSelfReportAndHostProxyControls(t *testing.T) {
	for _, hostProxy := range []bool{false, true} {
		name := "self-report"
		if hostProxy {
			name = "host-proxy"
		}
		t.Run(name, func(t *testing.T) {
			server, owner, peer, battle := webAnticheatCLegacyFixture(t)
			reporter := peer
			if hostProxy {
				reporter = owner
			}
			body := adventureTransitionDeathBody(t, peer.Profile.PlayerID, 1000)
			for _, tag := range []uint32{1, 2} {
				result := sendAdventureTransitionEvent(t, server, reporter, tag, game.NotifyPlayerDieEvent, body)
				if len(result.response) == 0 || len(result.followUp) != 0 || result.completeAdventureAfterSend {
					t.Fatalf("legal human death/retry lost its ACK: %+v", result)
				}
			}
			transition, err := battle.PrepareNextStage(owner.Profile.PlayerID)
			if err != nil || len(transition.Survivors) != 1 || len(transition.SettledOut) != 1 || transition.Survivors[0].PlayerID != owner.Profile.PlayerID {
				t.Fatalf("legal human death did not preserve the living teammate: transition=%+v err=%v", transition, err)
			}
			if statistics := webAnticheatCStatistics(t, battle, owner.Profile.PlayerID); statistics.KillCount != 0 {
				t.Fatalf("human death/retry became an NPC death: %+v", statistics)
			}
		})
	}
}
