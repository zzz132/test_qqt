package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/protocol/game"
)

// Exercises authenticated QSV1 uploads and the real feature dispatcher, with
// actual read-only map inputs and a temporary account/score store. No game or
// native BOSS process runs in this test.
func contestWireCommand(t *testing.T, server *Server, owner *connectionSession, text string) []byte {
	t.Helper()
	return contestWireAction(t, server, owner, func(_ []byte) {
		if owner.Profile.SectionID == 0 {
			owner.Profile = game.DefaultPlayerProfile()
		}
		owner.livePlayerID.Store(uint32(owner.Profile.PlayerID))
		owner.liveSectionID.Store(uint32(owner.Profile.SectionID))
		if err := server.worldState().EnterLobby(owner.UIN, owner.Profile); err != nil {
			t.Fatal(err)
		}
		payload := make([]byte, game.SectionChatHeaderSize+len(text))
		binary.BigEndian.PutUint32(payload[0:4], owner.UIN)
		binary.BigEndian.PutUint32(payload[4:8], 123)
		binary.BigEndian.PutUint16(payload[8:10], game.SectionChatBroadcastPlayerID)
		binary.BigEndian.PutUint32(payload[10:14], game.SectionChatPublicUIN)
		binary.BigEndian.PutUint16(payload[14:16], uint16(len(text)))
		copy(payload[16:], text)
		request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload)
		owner.notePacket(request)
		result := server.handleChatMessage(owner, "contest-control-wire-fixture", request)
		if !result.handled || result.result != "qqt_event_command" || len(result.response) == 0 || result.postResponse == nil {
			t.Fatalf("encoded chat dispatcher refused %q: handled=%v result=%s", text, result.handled, result.result)
		}
		result.postResponse()
	})
}

func contestWireAction(t *testing.T, server *Server, owner *connectionSession, action func([]byte)) []byte {
	t.Helper()
	left, right := net.Pipe()
	previous := owner.connection
	owner.connection = left
	server.liveMu.Lock()
	server.liveSessions[left] = owner
	server.liveMu.Unlock()
	cleanupTestTCPSenders(t, server)
	defer func() {
		left.Close()
		right.Close()
		server.liveMu.Lock()
		delete(server.liveSessions, left)
		server.liveMu.Unlock()
		owner.connection = previous
	}()
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, owner.RoomID, owner.UIN, nil)
	owner.notePacket(request)
	packets := readChatPackets(right, 100)
	action(request)
	// Ordered private-notification fence: collect the actual encoded output,
	// not the generic chat ACK or a second direct executeContestCommand call.
	const fence = "contest-fixture-notification-fence"
	server.sendContestMessages(owner, []string{fence})
	var messages []byte
	for {
		select {
		case got := <-packets:
			if got.err != nil {
				t.Fatal(got.err)
			}
			view, err := game.InspectLocalPacket(got.packet)
			if err != nil {
				t.Fatalf("private notification decode: %v", err)
			}
			// Settlement also delivers inventory/wallet packets through this
			// same writer. They are framed/decoded above, not raw chat records.
			if view.Command != game.SectionChatNotifyCommand {
				continue
			}
			if len(view.Payload) < 6 {
				t.Fatal("short private notification")
			}
			size := int(binary.BigEndian.Uint16(view.Payload[4:6]))
			if size > len(view.Payload)-6 {
				t.Fatal("truncated notification")
			}
			text := view.Payload[6 : 6+size]
			if string(text) == fence {
				return messages
			}
			messages = append(messages, text...)
			messages = append(messages, '\n')
		case <-time.After(3 * time.Second):
			t.Fatal("private event notification was not delivered")
		}
	}
}

func contestWireDamage(t *testing.T, server *Server, owner *connectionSession) func(uint32, uint32, uint32) string {
	t.Helper()
	parts := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(parts) != 6 || parts[2] != "SOURCE" {
		t.Fatalf("publisher ticket: %v", parts)
	}
	return func(sequence, tick, damage uint32) string {
		payload := binary.BigEndian.AppendUint32(nil, sequence)
		payload = binary.BigEndian.AppendUint32(payload, tick)
		payload = binary.BigEndian.AppendUint32(payload, damage)
		request := screenRequest(parts[3], 'D', payload)
		if len(request) != 85 {
			t.Fatal("native damage wire is not 85 bytes")
		}
		return string(server.spectatorScreenReply(owner.remoteAddress, request))
	}
}

func TestContestWireDelayedAttestationDoesNotPoisonExactDamage(t *testing.T) {
	for _, afterExact := range []bool{false, true} {
		t.Run(fmt.Sprintf("after-exact-%v", afterExact), func(t *testing.T) {
			server, owner, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
			upload := contestWireDamage(t, server, owner)
			if upload(1, 10, 100) != "A" || upload(2, 20, 200) != "A" {
				t.Fatal("real ticket damage upload rejected")
			}
			exact := fmt.Sprintf("/qqt events attest %s 2 300 0", run.id)
			if afterExact {
				contestWireCommand(t, server, owner, exact)
			}
			contestWireCommand(t, server, owner, fmt.Sprintf("/qqt events attest %s 1 100 0", run.id))
			if !run.complete || run.attested != afterExact {
				t.Fatalf("verified old prefix poisoned current evidence: complete=%v attested=%v", run.complete, run.attested)
			}
			response := contestWireCommand(t, server, owner, exact)
			if !run.attested || !bytes.Contains(response, []byte("|ACK2|"+run.id+"|2|300|0|matched")) {
				t.Fatalf("exact summary has no bound receipt: attested=%v response=%x", run.attested, response)
			}
			run.mu.Lock()
			run.finishingAt, run.finishStatus = time.Now(), "quit"
			finish := run.finishingAt
			run.mu.Unlock()
			if !server.finalizeContestAt(run.gameID, finish.Add(3*time.Second), true) {
				t.Fatal("complete exact hits failed to settle")
			}
			stored, err := server.playerStore.ContestResult(t.Context(), run.id)
			if err != nil || !stored.InformationComplete || !stored.ServerDataComplete || stored.Damage != 300 {
				t.Fatalf("delayed prefix prevented deep-verified publication: %+v %v", stored, err)
			}
		})
	}
}

func TestContestWireConflictingDamageRetryIsRejected(t *testing.T) {
	server, owner, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
	upload := contestWireDamage(t, server, owner)
	if upload(1, 10, 100) != "A" || upload(1, 10, 100) != "A" {
		t.Fatal("exact retry must be idempotent")
	}
	if upload(1, 10, 101) != "E" || run.complete || run.result.Damage != 100 {
		t.Fatalf("same sequence with changed hit accepted: complete=%v damage=%d", run.complete, run.result.Damage)
	}
}

func TestContestWireInvalidEvidenceCannotScore(t *testing.T) {
	for _, failure := range []string{"gap", "lost", "wrong-prefix", "conflicting-retry", "stale-only", "no-hits"} {
		t.Run(failure, func(t *testing.T) {
			server, owner, run := newServerDataParty(t, contests.Damage, contests.DamageMapID)
			upload := contestWireDamage(t, server, owner)
			if failure != "no-hits" {
				if upload(1, 10, 100) != "A" {
					t.Fatal("first hit rejected")
				}
				if failure == "gap" && upload(3, 30, 999) != "E" {
					t.Fatal("missing hit sequence accepted")
				}
				if failure == "conflicting-retry" && upload(1, 11, 100) != "E" {
					t.Fatal("same sequence with changed tick accepted")
				}
				if upload(2, 20, 200) != "A" {
					t.Fatal("second actual hit rejected")
				}
			}
			summary := "2 300 0"
			switch failure {
			case "lost":
				summary = "2 300 1"
			case "wrong-prefix":
				summary = "1 99 0"
			case "stale-only":
				summary = "1 100 0"
			case "no-hits":
				summary = "0 0 0"
			}
			contestWireCommand(t, server, owner, "/qqt events attest "+run.id+" "+summary)
			if failure == "wrong-prefix" {
				// A later exact summary cannot erase a real earlier conflict.
				contestWireCommand(t, server, owner, "/qqt events attest "+run.id+" 2 300 0")
			}
			receipt := contestWireAction(t, server, owner, func(_ []byte) {
				server.finishContest(run.gameID, "quit")
				run.mu.Lock()
				finish := run.finishingAt
				run.mu.Unlock()
				if !server.finalizeContestAt(run.gameID, finish.Add(contestDamageFlushGrace), true) {
					t.Fatal("invalid run never acquired an explicit terminal state")
				}
			})
			stored, err := server.playerStore.ContestResult(t.Context(), run.id)
			if err != nil || (stored.InformationComplete && failure != "no-hits") || stored.ServerDataComplete || stored.ServerDataStatus == "complete" || !bytes.Contains(receipt, []byte("|END|"+run.id+"|")) {
				t.Fatalf("invalid evidence approved or left pending: %+v %v", stored, err)
			}
			contestWireCommand(t, server, owner, "/qqt events select "+run.id)
			page, err := server.playerStore.ContestBestBoard(t.Context(), contests.Damage, contests.DamageMapID, 0, owner.UIN)
			if err != nil || page.Total != 0 || len(page.Entries) != 0 {
				t.Fatalf("invalid evidence received a public score: %+v %v", page, err)
			}
		})
	}
}
