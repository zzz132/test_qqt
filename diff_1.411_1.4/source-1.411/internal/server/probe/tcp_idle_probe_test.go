package probe

import (
	"encoding/binary"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func idleProbeFriendListRequest(t *testing.T) []byte {
	t.Helper()
	payload := binary.BigEndian.AppendUint32(nil, districtTestUIN)
	payload = binary.BigEndian.AppendUint32(payload, 77)
	return testLocalRoutedPacketWithPayload(t, game.FriendListCommand, 2, 0xffff, 1, districtTestUIN, payload)
}

func waitForIdleProbeEvent(t *testing.T, server *Server, connectionID, eventName string) {
	t.Helper()
	tcpIngressTestWait(t, "expected TCP event not recorded: "+eventName, func() bool {
		data, err := os.ReadFile(server.config.LogFile)
		if err != nil {
			return false
		}
		for _, line := range strings.Split(string(data), "\n") {
			var event logEvent
			if json.Unmarshal([]byte(line), &event) == nil && event.Event == eventName &&
				event.ConnectionID == connectionID {
				return true
			}
		}
		return false
	})
}

func TestAuthenticatedTCPReadIdleProbesAndKeepsRoom(t *testing.T) {
	const idleMS = 5000
	server, address, _ := districtTestServerWithTimeouts(t, idleMS, 1500)
	client := districtTestLogin(t, address, "", districtTestUIN)
	owner := districtTestSession(t, server, client)
	owner.mu.Lock()
	err := server.createSessionRoom(owner, 7, byte(roomstate.GameTypeAdventure))
	owner.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-owner.cleanupDone:
		t.Fatal("a quiet authenticated client lost its room")
	case <-time.After(time.Duration(idleMS)*time.Millisecond + time.Second):
	}
	waitForIdleProbeEvent(t, server, owner.connectionID, "connection_idle_probe_started")
	if member, _, ok := server.worldState().PlayerRoom(districtTestUIN); !ok || member.RoomID != 7 {
		t.Fatal("room membership lost during idle probe")
	}

	if err := client.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write(idleProbeFriendListRequest(t)); err != nil {
		t.Fatal(err)
	}
	for {
		reply, err := districtTestReadFrame(client)
		if err != nil {
			t.Fatalf("no TCP response after the idle probe: %v", err)
		}
		msg, err := game.InspectLocalPacket(reply)
		if err == nil && msg.Command == game.FriendListCommand && msg.EnvelopeUIN == districtTestUIN {
			break
		}
	}

	if err := client.(*net.TCPConn).SetLinger(0); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-owner.cleanupDone:
	case <-time.After(3 * time.Second):
		t.Fatal("closed TCP socket retained its session")
	}
	if _, _, ok := server.worldState().PlayerRoom(districtTestUIN); ok {
		t.Fatal("closed TCP socket retained its room membership")
	}
}

func TestAuthenticatedTCPProbeDoesNotRetainPartialFrame(t *testing.T) {
	const idleMS = 5000
	server, address, _ := districtTestServerWithTimeouts(t, idleMS, 1500)
	client := districtTestLogin(t, address, "", districtTestUIN)
	owner := districtTestSession(t, server, client)
	select {
	case <-owner.cleanupDone:
		t.Fatal("authenticated session closed before incomplete-frame test")
	case <-time.After(time.Duration(idleMS)*time.Millisecond + time.Second):
	}
	waitForIdleProbeEvent(t, server, owner.connectionID, "connection_idle_probe_started")
	request := idleProbeFriendListRequest(t)
	if _, err := client.Write(request[:len(request)/2]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-owner.cleanupDone:
	case <-time.After(4 * time.Second):
		t.Fatal("authenticated socket with an incomplete frame was retained")
	}
	waitForIdleProbeEvent(t, server, owner.connectionID, "tcp_frame_read_timeout")
}
