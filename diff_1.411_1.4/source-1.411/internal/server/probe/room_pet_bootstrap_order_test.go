package probe

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func petBootstrapFixture(t *testing.T) (matchStartDeliveryFixture, game.PetInfo, game.PetInfo) {
	t.Helper()
	f := newMatchStartDeliveryFixture(t)
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pet-bootstrap.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f.server.playerStore = store
	for _, session := range []*connectionSession{f.owner, f.peer} {
		if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
		session.notePacket(readyReentryPacket(t, session, game.ReadyCommand))
	}
	a, err := store.GrantPet(t.Context(), f.owner.UIN, 25001, "first")
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.GrantPet(t.Context(), f.owner.UIN, 25002, "second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetPetActive(t.Context(), f.owner.UIN, a.PetID, true); err != nil {
		t.Fatal(err)
	}
	f.owner.Profile.GameInfo.PetID = a.PetID
	return f, a, b
}

func petBootstrapHelloPacket(t *testing.T, recipient *connectionSession, version2 bool) []byte {
	t.Helper()
	content := "/qqt room-pet-sync ready"
	if version2 {
		content += " 2"
	}
	body := make([]byte, game.RoomChatRequestSize)
	binary.BigEndian.PutUint32(body, recipient.UIN)
	binary.BigEndian.PutUint16(body[8:], 0xffff)
	binary.BigEndian.PutUint16(body[10:], uint16(len(content)))
	copy(body[game.RoomChatHeaderSize:], content)
	request := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, recipient.RoomID, recipient.UIN, body)
	if _, err := game.DecodeLocalRoomChatRequest(request); err != nil {
		t.Fatal(err)
	}
	return request
}

func petBootstrapHello(t *testing.T, f matchStartDeliveryFixture, recipient *connectionSession, version2 bool) ([]byte, tcpDispatchOutcome) {
	t.Helper()
	request := petBootstrapHelloPacket(t, recipient, version2)
	outcome := dispatchReadyReentry(t, f, recipient, request)
	if outcome.result != "qqt_room_pet_sync_ready" || outcome.postResponse == nil || len(outcome.response) == 0 {
		t.Fatal("actual bootstrap dispatcher rejected hello", outcome.result)
	}
	if !recipient.roomPetAppearanceReady.Load() || recipient.roomPetResultsReady.Load() != version2 {
		t.Fatal("hello compatibility/results capability changed")
	}
	return request, outcome
}

// Stall the original hello ACK on a real net.Pipe, rather than calling a
// retained callback by hand. The other actual handleTCPMessage can complete a
// switch while the first connection's read loop is still waiting for its ACK.
func TestRoomPetBootstrapFullTCPHandlerBlockedHelloACK(t *testing.T) {
	f, _, b := petBootstrapFixture(t)
	left, right := net.Pipe()
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	blocked := &observedSendConn{Conn: left, entered: make(chan struct{})}
	wire := &roundDispatchWrittenConn{Conn: blocked}
	f.server.liveMu.Lock()
	delete(f.server.liveSessions, f.peer.connection)
	f.peer.connection = wire
	f.server.liveSessions[wire] = f.peer
	f.server.liveMu.Unlock()
	hello := petBootstrapHelloPacket(t, f.peer, true)
	peerDone := make(chan bool, 1)
	go func() {
		peerDone <- f.server.handleTCPMessage(wire, f.config, f.peer, "actual-peer-hello", "local", "synthetic", hello)
	}()
	awaitSenderSignal(t, blocked.entered)
	if !f.peer.roomPetAppearanceReady.Load() || !f.peer.roomPetResultsReady.Load() {
		t.Fatal("blocked actual hello did not register its capabilities")
	}
	body := make([]byte, game.HandlePetRequestSize)
	binary.BigEndian.PutUint32(body, f.owner.UIN)
	binary.BigEndian.PutUint32(body[8:], uint32(game.PetEventActivate))
	binary.BigEndian.PutUint32(body[12:], b.PetID)
	request := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 3, 0xffff, 7, f.owner.UIN, body)
	if !f.server.handleTCPMessage(f.owner.connection, f.config, f.owner, "actual-owner-activate", "local", "synthetic", request) {
		t.Fatal("actual native pet handler closed the owning connection")
	}
	go io.Copy(io.Discard, right)
	select {
	case ok := <-peerDone:
		if !ok {
			t.Fatal("actual hello handler closed the recipient")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("actual hello did not complete after ACK release")
	}
	records := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN)
	var own []petBootstrapWireRecord
	for _, record := range records {
		if record.OwnerUIN == f.owner.UIN {
			own = append(own, record)
		}
	}
	profile, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
	if err != nil || profile.GameInfo.PetID != b.PetID || len(own) < 2 || own[len(own)-1].PetID != b.PetID {
		t.Fatal("full TCP handlers delivered old bootstrap over newer actual SetPetActive", own, err)
	}
	t.Logf("actual blocked hello ACK/native Activate handlers: SQLite=%d peer appearance=%+v", profile.GameInfo.PetID, own)
}

func petBootstrapActivate(t *testing.T, f matchStartDeliveryFixture, petID uint32) {
	t.Helper()
	body := make([]byte, game.HandlePetRequestSize)
	binary.BigEndian.PutUint32(body, f.owner.UIN)
	binary.BigEndian.PutUint32(body[8:], uint32(game.PetEventActivate))
	binary.BigEndian.PutUint32(body[12:], petID)
	request := testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 3, 0xffff, f.owner.RoomID, f.owner.UIN, body)
	outcome := dispatchReadyReentry(t, f, f.owner, request)
	frame, err := game.InspectLocalPacket(outcome.response)
	if err != nil || frame.Command != game.HandlePetCommand || len(frame.Payload) < 2 || binary.BigEndian.Uint16(frame.Payload) != uint16(game.HandlePetResultSuccess) || outcome.postResponse == nil {
		t.Fatalf("actual pet mutation failed: %s, %v", outcome.result, err)
	}
	deliverReadyReentry(t, f, f.owner, request, outcome)
	profile, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
	if err != nil || profile.GameInfo.PetID != petID {
		t.Fatal("SetPetActive did not commit expected durable selection", profile.GameInfo.PetID, err)
	}
}

type petBootstrapWireRecord struct {
	RoomID   uint16 `json:"room_id"`
	OwnerUIN uint32 `json:"owner_uin"`
	Seat     uint8  `json:"seat"`
	PetID    uint32 `json:"pet_id"`
	PetType  uint32 `json:"pet_type"`
	Level    uint16 `json:"level"`
}

func petBootstrapRecords(t *testing.T, frames []game.LocalPacketInspection, recipient uint32) []petBootstrapWireRecord {
	t.Helper()
	var records []petBootstrapWireRecord
	for _, frame := range frames {
		if frame.Command != game.SectionChatNotifyCommand || len(frame.Payload) < 30 {
			continue
		}
		n := int(binary.BigEndian.Uint16(frame.Payload[4:]))
		if 6+n+24 > len(frame.Payload) {
			t.Fatal("malformed section chat output")
		}
		fields := strings.Split(string(frame.Payload[6:6+n]), "|")
		if fields[0] != "QQT_ROOM_PET_APPEARANCE" {
			continue
		}
		if len(fields) != 8 || fields[1] != "1" || frame.EnvelopeUIN != recipient || binary.BigEndian.Uint32(frame.Payload[6+n:]) != 0 || binary.BigEndian.Uint32(frame.Payload[10+n:]) != 0x4000 {
			t.Fatal("appearance lost authenticated source/recipient or native schema")
		}
		values := make([]uint64, 6)
		for i, field := range fields[2:] {
			value, err := strconv.ParseUint(field, 10, 32)
			if err != nil {
				t.Fatal(err)
			}
			values[i] = value
		}
		records = append(records, petBootstrapWireRecord{RoomID: uint16(values[0]), OwnerUIN: uint32(values[1]), Seat: uint8(values[2]), PetID: uint32(values[3]), PetType: uint32(values[4]), Level: uint16(values[5])})
	}
	return records
}

func TestRoomPetBootstrapActualOrderingMatrix(t *testing.T) {
	for _, order := range []string{"mutation-before-capture", "mutation-between-capture-and-delivery", "mutation-after-delivery"} {
		t.Run(order, func(t *testing.T) {
			f, _, b := petBootstrapFixture(t)
			wire := recordMatchStartDelivery(t, f.server, f.peer)
			if order == "mutation-before-capture" {
				petBootstrapActivate(t, f, b.PetID)
			}
			request, bootstrap := petBootstrapHello(t, f, f.peer, true)
			if order == "mutation-between-capture-and-delivery" {
				petBootstrapActivate(t, f, b.PetID)
			}
			deliverReadyReentry(t, f, f.peer, request, bootstrap)
			if order == "mutation-after-delivery" {
				petBootstrapActivate(t, f, b.PetID)
			}
			records := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN)
			var own []petBootstrapWireRecord
			for _, record := range records {
				if record.OwnerUIN == f.owner.UIN {
					own = append(own, record)
				}
			}
			profile, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
			if err != nil {
				t.Fatal(err)
			}
			line := fmt.Sprintf("%s: SQLite active=%d, original peer FIFO appearance=%+v", order, profile.GameInfo.PetID, own)
			t.Log(line)
			if output := os.Getenv("QQT_ROOM_PET_BOOTSTRAP_OUTPUT"); output != "" {
				data, err := json.MarshalIndent(map[string]any{"observation": line, "records": records, "sqlite_pet_id": profile.GameInfo.PetID}, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(output, order+".json"), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if len(own) == 0 || own[len(own)-1].PetID != profile.GameInfo.PetID || own[len(own)-1].PetType != b.PetTypeID || own[len(own)-1].Level != b.PetLevel {
				t.Fatal("old bootstrap overwrote the newer committed active pet on the original peer FIFO")
			}
		})
	}
}

func TestRoomPetBootstrapRejectsObsoleteRecipient(t *testing.T) {
	for _, change := range []string{"account", "closed", "kicked", "unregistered", "replacement-session", "replacement-connection", "player", "section", "leave", "membership-with-stale-routing", "leave-rejoin-same-room", "another-room", "destroy-rebuild-same-id", "in-match", "capability-revoked"} {
		t.Run(change, func(t *testing.T) {
			f, _, _ := petBootstrapFixture(t)
			wire := recordMatchStartDelivery(t, f.server, f.peer)
			request, bootstrap := petBootstrapHello(t, f, f.peer, true)
			connection, uin := f.peer.connection, f.peer.UIN
			sender := f.server.tcpSenderFor(connection, "original-pet-recipient", "local", "synthetic")
			switch change {
			case "account":
				f.peer.setUIN(uin + 100)
			case "closed":
				f.peer.transportClosed.Store(true)
			case "kicked":
				f.peer.moderationKicked.Store(true)
			case "unregistered", "replacement-session", "replacement-connection":
				f.server.liveMu.Lock()
				delete(f.server.liveSessions, connection)
				if change == "replacement-session" {
					f.server.liveSessions[connection] = &connectionSession{}
				} else if change == "replacement-connection" {
					f.peer.connection = &roundDispatchWrittenConn{Conn: connection}
					f.server.liveSessions[f.peer.connection] = f.peer
				}
				f.server.liveMu.Unlock()
			case "player":
				f.peer.livePlayerID.Store(99)
			case "section":
				f.peer.liveSectionID.Store(99)
			case "leave", "another-room", "destroy-rebuild-same-id", "leave-rejoin-same-room":
				if _, err := f.server.leaveSessionRoom(f.peer, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				if change == "destroy-rebuild-same-id" {
					if _, err := f.server.leaveSessionRoom(f.owner, roomstate.LeaveVoluntary); err != nil {
						t.Fatal(err)
					}
				}
				if change == "leave-rejoin-same-room" {
					_, joined, err := f.server.enterSessionRoom(f.peer, game.EnterRoomRequest{UIN: uin, RoomID: 7, RoleID: f.peer.selectedRoleID()})
					if err != nil || !joined {
						t.Fatal("same surviving room rejoin failed", joined, err)
					}
				} else if change != "leave" {
					roomID := uint16(8)
					if change == "destroy-rebuild-same-id" {
						roomID = 7
					}
					if err := f.server.createSessionRoom(f.peer, roomID, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
						t.Fatal(err)
					}
				}
			case "membership-with-stale-routing":
				if _, err := f.server.worldState().LeaveRoom(uin, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "in-match":
				if _, err := f.server.worldState().SetReady(uin, true); err != nil {
					t.Fatal(err)
				}
				if _, err := f.server.worldState().StartMatchWithID(f.owner.UIN, 77); err != nil {
					t.Fatal(err)
				}
			case "capability-revoked":
				f.peer.roomPetAppearanceReady.Store(false)
			}
			before, err := f.server.worldState().Snapshot(1, 0)
			if err != nil {
				t.Fatal(err)
			}
			bootstrap.postResponse()
			if got := petBootstrapRecords(t, readyReentryFence(t, sender, wire, request), uin); len(got) != 0 {
				t.Fatal("obsolete bootstrap followed original recipient into a new binding", got)
			}
			after, err := f.server.worldState().Snapshot(1, 0)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("discarded bootstrap changed room authority")
			}
		})
	}
}

func TestRoomPetBootstrapLegacyReadyAndDurableStateUnchanged(t *testing.T) {
	f, _, _ := petBootstrapFixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.peer)
	ownerWire := recordMatchStartDelivery(t, f.server, f.owner)
	profile, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	pets, err := f.server.playerStore.ListPets(t.Context(), f.owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	before, err := f.server.worldState().Snapshot(1, 0)
	if err != nil {
		t.Fatal(err)
	}
	for n, version2 := range []bool{false, true, false} {
		request, bootstrap := petBootstrapHello(t, f, f.peer, version2)
		deliverReadyReentry(t, f, f.peer, request, bootstrap)
		if got := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN); len(got) != 2*(n+1) {
			t.Fatal("hello did not send exactly current two-member snapshot", got)
		}
		if f.peer.roomPetResultsReady.Load() != version2 {
			t.Fatal("postResponse changed legacy/resultsReady semantics")
		}
	}
	afterProfile, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	afterPets, err := f.server.playerStore.ListPets(t.Context(), f.owner.UIN)
	afterWorld, worldErr := f.server.worldState().Snapshot(1, 0)
	if err != nil || worldErr != nil || !reflect.DeepEqual(profile, afterProfile) || !reflect.DeepEqual(pets, afterPets) || !reflect.DeepEqual(before, afterWorld) {
		t.Fatal("read-only bootstrap changed persistent pets/profile or room authority", err)
	}
	if got := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.owner, ownerWire), f.owner.UIN); len(got) != 0 {
		t.Fatal("private bootstrap broadcast to a different room member", got)
	}
}

func TestRoomPetBootstrapPreparingReadyMemberStillReceives(t *testing.T) {
	f, _, _ := petBootstrapFixture(t)
	request := readyReentryPacket(t, f.peer, game.ReadyCommand)
	outcome := dispatchReadyReentry(t, f, f.peer, request)
	if !strings.HasSuffix(outcome.result, "_ready_true") {
		t.Fatal("real READY request failed", outcome.result)
	}
	deliverReadyReentry(t, f, f.peer, request, outcome)
	wire := recordMatchStartDelivery(t, f.server, f.peer)
	request, bootstrap := petBootstrapHello(t, f, f.peer, true)
	deliverReadyReentry(t, f, f.peer, request, bootstrap)
	if got := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN); len(got) != 2 {
		t.Fatal("bootstrap incorrectly required the recipient to cancel Ready", got)
	}
}

func TestRoomPetBootstrapEightSeatsStayBoundedAndPrivate(t *testing.T) {
	f, _, _ := petBootstrapFixture(t)
	for id := uint16(3); id <= roomstate.RoomSeatCount; id++ {
		left, right := net.Pipe()
		t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
		go io.Copy(io.Discard, right)
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = id
		session := &connectionSession{Profile: profile, connection: left}
		session.setUIN(1_000_000 + uint32(id))
		if err := f.server.playerStore.Save(t.Context(), session.UIN, profile); err != nil {
			t.Fatal(err)
		}
		if err := f.server.worldState().EnterLobby(session.UIN, profile); err != nil {
			t.Fatal(err)
		}
		if _, err := f.server.worldState().JoinRoom(session.UIN, profile, 7, profile.GameInfo.RoleID, byte(id)); err != nil {
			t.Fatal(err)
		}
		session.setRoomID(7)
		session.worldUIN = session.UIN
		f.server.liveMu.Lock()
		f.server.liveSessions[left] = session
		f.server.liveMu.Unlock()
	}
	wire := recordMatchStartDelivery(t, f.server, f.peer)
	request, bootstrap := petBootstrapHello(t, f, f.peer, true)
	deliverReadyReentry(t, f, f.peer, request, bootstrap)
	got := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN)
	if len(got) != roomstate.RoomSeatCount {
		t.Fatal("full waiting room did not have one bounded record per member", got)
	}
	owners := make(map[uint32]bool)
	for _, record := range got {
		if record.RoomID != 7 || record.Seat == 0 || record.Seat > roomstate.RoomSeatCount || owners[record.OwnerUIN] {
			t.Fatal("invalid or duplicated room-member record", record)
		}
		owners[record.OwnerUIN] = true
	}
}

func TestRoomPetBootstrapDoesNotWaitForRecipientSessionLock(t *testing.T) {
	f, _, _ := petBootstrapFixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.peer)
	_, bootstrap := petBootstrapHello(t, f, f.peer, true)
	f.peer.mu.Lock()
	defer f.peer.mu.Unlock()
	done := make(chan struct{})
	go func() { bootstrap.postResponse(); close(done) }()
	awaitSenderSignal(t, done)
	if got := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN); len(got) != 2 {
		t.Fatal("held recipient session lock blocked bootstrap", got)
	}
}

func TestRoomPetBootstrapQueuedSnapshotRevokedBeforeWrite(t *testing.T) {
	f, _, _ := petBootstrapFixture(t)
	left, right := net.Pipe()
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	blocked := &observedSendConn{Conn: left, entered: make(chan struct{})}
	wire := &roundDispatchWrittenConn{Conn: blocked}
	f.server.liveMu.Lock()
	delete(f.server.liveSessions, f.peer.connection)
	f.peer.connection = wire
	f.server.liveSessions[wire] = f.peer
	f.server.liveMu.Unlock()
	request, bootstrap := petBootstrapHello(t, f, f.peer, true)
	uin := f.peer.UIN
	sender := f.server.tcpSenderFor(wire, "blocked-pet-recipient", "local", "synthetic")
	if !sender.enqueue(bootstrap.response, "fixture-blocked-first-response", nil) {
		t.Fatal("first enqueue failed")
	}
	awaitSenderSignal(t, blocked.entered)
	bootstrap.postResponse()
	if _, err := f.server.leaveSessionRoom(f.peer, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	go io.Copy(io.Discard, right)
	if got := petBootstrapRecords(t, readyReentryFence(t, sender, wire, request), uin); len(got) != 0 {
		t.Fatal("queued pet snapshot survived recipient departure", got)
	}
	if blocked.closes.Load() != 0 {
		t.Fatal("discarding obsolete snapshot closed healthy transport")
	}
}

func TestRoomPetBootstrapConcurrentNativeSwitchKeepsFinalPetCurrent(t *testing.T) {
	f, a, b := petBootstrapFixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.peer)
	for n := 0; n < 24; n++ {
		_, bootstrap := petBootstrapHello(t, f, f.peer, n%2 == 0)
		pet := b
		if n%2 != 0 {
			pet = a
		}
		start, done := make(chan struct{}), make(chan struct{})
		go func() { <-start; bootstrap.postResponse(); close(done) }()
		close(start)
		petBootstrapActivate(t, f, pet.PetID)
		awaitSenderSignal(t, done)
		records := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN)
		last := uint32(0)
		for _, record := range records {
			if record.OwnerUIN == f.owner.UIN {
				last = record.PetID
			}
		}
		if last != pet.PetID {
			t.Fatal("native switch/bootstrap interleaving restored an old pet", n, last, pet.PetID)
		}
	}
}

func TestRoomPetBootstrapMutationCallbackStopsAfterStaffKick(t *testing.T) {
	f, _, b := petBootstrapFixture(t)
	// Establish the synthetic moderator's durable identity before any business
	// request; no UID, Ready bit or permission is changed across the interleave.
	f.peer.Profile.Identity = uint32(game.IdentityNetAdmin)
	if err := f.server.playerStore.Save(t.Context(), f.peer.UIN, f.peer.Profile); err != nil {
		t.Fatal(err)
	}
	wire := recordMatchStartDelivery(t, f.server, f.peer)
	request, hello := petBootstrapHello(t, f, f.peer, true)
	deliverReadyReentry(t, f, f.peer, request, hello)
	ownerUIN := f.owner.UIN
	body := make([]byte, game.HandlePetRequestSize)
	binary.BigEndian.PutUint32(body, ownerUIN)
	binary.BigEndian.PutUint32(body[8:], uint32(game.PetEventActivate))
	binary.BigEndian.PutUint32(body[12:], b.PetID)
	request = testLocalRoutedPacketWithPayload(t, game.HandlePetCommand, 3, 0xffff, 7, ownerUIN, body)
	activate := dispatchReadyReentry(t, f, f.owner, request)
	response, err := game.InspectLocalPacket(activate.response)
	if err != nil || binary.BigEndian.Uint16(response.Payload) != uint16(game.HandlePetResultSuccess) || activate.postResponse == nil {
		t.Fatal("real active-pet mutation rejected", activate.result, err)
	}
	// The owner's own response delivery is delayed. A different authorized
	// connection can legitimately remove it on the same room actor meanwhile.
	kickRequest := kickOffRequestPacket(t, f.peer, f.owner)
	kick := dispatchReadyReentry(t, f, f.peer, kickRequest)
	if kick.result != "qqt_room_kick_success" {
		t.Fatal("real staff kick rejected", kick.result)
	}
	deliverReadyReentry(t, f, f.peer, kickRequest, kick)
	if _, _, joined := f.server.worldState().PlayerRoom(ownerUIN); joined {
		t.Fatal("kick left original pet owner in authority")
	}
	before := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN)
	deliverReadyReentry(t, f, f.owner, request, activate)
	after := petBootstrapRecords(t, matchStartDeliveredPackets(t, f.server, f.peer, wire), f.peer.UIN)
	profile, err := f.server.playerStore.Load(t.Context(), ownerUIN)
	if err != nil || profile.GameInfo.PetID != b.PetID {
		t.Fatal("pet mutation was not durably committed", err)
	}
	t.Logf("real committed active pet=%d, owner absent after actual staff kick; appearance records before=%d after=%d", profile.GameInfo.PetID, len(before), len(after))
	for _, record := range after[len(before):] {
		if record.OwnerUIN == ownerUIN {
			t.Fatal("delayed appendRoomPetAppearance published a kicked owner's stale model after native departure", record)
		}
	}
}
