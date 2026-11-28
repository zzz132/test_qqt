package probe

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// The native room screen only repaints its map name/preview from
// NOTIFY_CHANGE_MAP. A created adventure room is committed to 魔法王国1 on the
// server, but REQUEST_CREATE_ROOM success carries no map, so the creator used
// to keep showing 随机地图 until the match started.
func TestAdventureRoomCreationAnnouncesCommittedMap(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	request := adventureCreateRoomRequest(t, owner.UIN)
	result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTCreateRoomSuccess: true}}, owner, "create", request)
	if !result.handled || len(result.response) == 0 || result.postResponse == nil {
		t.Fatalf("create result = %+v", result)
	}
	snapshot := server.roomSignupSnapshot(owner.RoomID)
	if snapshot.Settings.GameType != roomstate.GameTypeAdventure || snapshot.Settings.Map != roomstate.FixedMapSelection(roomstate.DefaultAdventureMapID) {
		t.Fatalf("created room settings = %+v", snapshot.Settings)
	}
	if snapshot.Settings.RoomListGameType() != byte(roomstate.GameTypeAdventure) {
		t.Fatalf("room-list game type = %d, want adventure 2", snapshot.Settings.RoomListGameType())
	}

	client, packets := captureRoomNotifications(t, server, owner)
	defer client.Close()
	result.postResponse()
	notification := nextRoomNotification(t, packets, "NOTIFY_CHANGE_MAP")
	frame, err := game.InspectLocalPacket(notification)
	if err != nil {
		t.Fatal(err)
	}
	if frame.Command != game.ModifyRoomInfoNotifyCommand || len(frame.Payload) != 7 {
		t.Fatalf("map announcement command 0x%04X payload %X", frame.Command, frame.Payload)
	}
	if mapID := binary.BigEndian.Uint16(frame.Payload[0:2]); mapID != uint16(roomstate.DefaultAdventureMapID) {
		t.Fatalf("announced map = %d, want %d", mapID, roomstate.DefaultAdventureMapID)
	}
	// The third field is REQUEST_MODIFY_ROOMINFO's SelectedMapType, not the
	// room's adventure GameType.
	if mapType := frame.Payload[2]; mapType != 21 {
		t.Fatalf("announced map type = %d, want SelectedMapType 21", mapType)
	}
	if continueID := binary.BigEndian.Uint32(frame.Payload[3:7]); continueID != 0 {
		t.Fatalf("announced continue ID = %d, want the created room value 0", continueID)
	}
}

// Competitive creation keeps its previous downlink: no map notification is
// invented for a room whose next map is still random.
func TestCompetitiveRoomCreationDoesNotAnnounceMap(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	payload := make([]byte, 50)
	binary.BigEndian.PutUint32(payload[0:4], owner.UIN)
	copy(payload[8:28], []byte("competitive"))
	payload[45] = byte(roomstate.GameTypeCompetitiveNoItem)
	request := testLocalRoutedPacketWithPayload(t, game.CreateRoomCommand, 2, 0xFFFF, 1, owner.UIN, payload)
	result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTCreateRoomSuccess: true}}, owner, "create", request)
	if !result.handled || len(result.response) == 0 || result.postResponse == nil {
		t.Fatalf("create result = %+v", result)
	}
	client, packets := captureRoomNotifications(t, server, owner)
	defer client.Close()
	result.postResponse()
	if packet := readRoomNotification(packets); packet != nil {
		frame, err := game.InspectLocalPacket(packet)
		if err != nil {
			t.Fatal(err)
		}
		t.Fatalf("competitive creation sent extra command 0x%04X", frame.Command)
	}
}

// Selecting 随机地图 inside an adventure room is committed to 魔法王国1. The
// owner's dialog has no server answer for the converted map, so only the
// owner receives a corrected NOTIFY_CHANGE_MAP; peers keep the projection the
// pre-existing broadcast produced.
func TestAdventureRandomSelectionCorrectsOwnerCommittedMapOnly(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	peer := &connectionSession{UIN: 1_000_002, Profile: game.DefaultPlayerProfile(), RoomID: 1}
	peer.Profile.PlayerID = 2
	if _, err := server.worldState().AttachMember(1, roomstate.Member{PlayerID: 2, RoleID: 9, TeamID: 2}); err != nil {
		t.Fatal(err)
	}
	ownerClient, ownerPackets := captureRoomNotifications(t, server, owner)
	defer ownerClient.Close()
	peerClient, peerPackets := captureRoomNotifications(t, server, peer)
	defer peerClient.Close()

	request := adventureModifyRoomInfoRequest(t, owner.UIN, 0, 0)
	result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTAdventureGame: true}}, owner, "select", request)
	if !result.handled || len(result.response) == 0 {
		t.Fatalf("random map selection result = %+v", result)
	}
	if got := server.roomSignupSnapshot(1).Settings.Map; got != roomstate.FixedMapSelection(roomstate.DefaultAdventureMapID) {
		t.Fatalf("committed map after random selection = %+v", got)
	}
	if len(result.followUp) == 0 {
		t.Fatal("owner received no committed-map correction")
	}
	ownerFrame, err := game.InspectLocalPacket(result.followUp)
	if err != nil {
		t.Fatal(err)
	}
	if ownerFrame.Command != game.ModifyRoomInfoNotifyCommand || len(ownerFrame.Payload) != 7 {
		t.Fatalf("owner correction = 0x%04X %X", ownerFrame.Command, ownerFrame.Payload)
	}
	if mapID := binary.BigEndian.Uint16(ownerFrame.Payload[0:2]); mapID != 1601 || ownerFrame.Payload[2] != 21 {
		t.Fatalf("owner correction map=%d type=%d, want 1601/21", mapID, ownerFrame.Payload[2])
	}
	result.postResponse()
	if packet := readRoomNotification(peerPackets); packet == nil {
		t.Fatal("peer lost the existing map broadcast")
	} else {
		peerFrame, frameErr := game.InspectLocalPacket(packet)
		if frameErr != nil {
			t.Fatal(frameErr)
		}
		if mapID := binary.BigEndian.Uint16(peerFrame.Payload[0:2]); mapID != 0 {
			t.Fatalf("peer broadcast map = %d, want the request's random 0", mapID)
		}
	}
	if packet := readRoomNotification(ownerPackets); packet != nil {
		frame, frameErr := game.InspectLocalPacket(packet)
		if frameErr == nil && frame.Command == game.ModifyRoomInfoNotifyCommand {
			t.Fatal("owner received a duplicate room-wide map broadcast")
		}
	}
}

// The owner may still hand-pick another adventure first stage. The committed
// map and its SelectedMapType survive, the owner needs no corrective packet
// (its dialog already shows the choice), and peers receive the existing
// broadcast with the request's own values.
func TestAdventureManualMapSelectionKeepsChosenStage(t *testing.T) {
	server := &Server{logWriter: io.Discard, mapCatalog: adventureEntryFixtureCatalog(t)}
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	peer := &connectionSession{UIN: 1_000_002, Profile: game.DefaultPlayerProfile(), RoomID: 1}
	peer.Profile.PlayerID = 2
	if _, err := server.worldState().AttachMember(1, roomstate.Member{PlayerID: 2, RoleID: 9, TeamID: 2}); err != nil {
		t.Fatal(err)
	}
	peerClient, peerPackets := captureRoomNotifications(t, server, peer)
	defer peerClient.Close()

	// 魔法王国 for the fixture is 1800 (lost-forest first stage, map type 13).
	request := adventureModifyRoomInfoRequest(t, owner.UIN, 1800, 13)
	result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTAdventureGame: true}}, owner, "select", request)
	if !result.handled || len(result.response) == 0 {
		t.Fatalf("manual map selection result = %+v", result)
	}
	if len(result.followUp) != 0 {
		t.Fatalf("manual fixed selection produced an extra owner packet %X", result.followUp)
	}
	settings := server.roomSignupSnapshot(1).Settings
	if settings.Map != roomstate.FixedMapSelection(1800) || settings.SelectedMapType != 13 {
		t.Fatalf("manual selection settings = %+v", settings)
	}
	if settings.RoomListGameType() != byte(roomstate.GameTypeAdventure) {
		t.Fatalf("manual selection changed room-list game type to %d", settings.RoomListGameType())
	}
	result.postResponse()
	packet := readRoomNotification(peerPackets)
	if packet == nil {
		t.Fatal("peer received no map broadcast")
	}
	frame, err := game.InspectLocalPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	if frame.Command != game.ModifyRoomInfoNotifyCommand || len(frame.Payload) != 7 {
		t.Fatalf("peer broadcast = 0x%04X %X", frame.Command, frame.Payload)
	}
	if mapID := binary.BigEndian.Uint16(frame.Payload[0:2]); mapID != 1800 || frame.Payload[2] != 13 {
		t.Fatalf("peer broadcast map=%d type=%d, want 1800/13", mapID, frame.Payload[2])
	}
}

// Competitive random selection keeps the original single peer broadcast and
// must not grow an owner self-notification.
func TestCompetitiveRandomSelectionDoesNotNotifyOwner(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	peer := &connectionSession{UIN: 1_000_002, Profile: game.DefaultPlayerProfile(), RoomID: 1}
	peer.Profile.PlayerID = 2
	if _, err := server.worldState().AttachMember(1, roomstate.Member{PlayerID: 2, RoleID: 9, TeamID: 2}); err != nil {
		t.Fatal(err)
	}
	ownerClient, ownerPackets := captureRoomNotifications(t, server, owner)
	defer ownerClient.Close()
	peerClient, peerPackets := captureRoomNotifications(t, server, peer)
	defer peerClient.Close()

	request := adventureModifyRoomInfoRequest(t, owner.UIN, 0, 0)
	result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTAdventureGame: true}}, owner, "select", request)
	if !result.handled || len(result.response) == 0 {
		t.Fatalf("random map selection result = %+v", result)
	}
	if len(result.followUp) != 0 {
		t.Fatalf("competitive owner received extra follow-up %X", result.followUp)
	}
	result.postResponse()
	if packet := readRoomNotification(peerPackets); packet == nil {
		t.Fatal("peer lost the existing map broadcast")
	}
	if packet := readRoomNotification(ownerPackets); packet != nil {
		frame, err := game.InspectLocalPacket(packet)
		if err == nil && frame.Command == game.ModifyRoomInfoNotifyCommand {
			t.Fatal("competitive owner received a self map notification")
		}
	}
}

// The native screen offers the fifth to eighth adventure seats as unlockable
// and sends REQUEST_SET_SEAT_STATUS(open) after the icon already flipped. The
// server must answer that packet and re-state the permanent lock instead of
// leaving the client on an open seat it refuses.
func TestAdventurePermanentSeatLockReassertedToRequester(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	peer := &connectionSession{UIN: 1_000_002, Profile: game.DefaultPlayerProfile(), RoomID: 1}
	peer.Profile.PlayerID = 2
	if _, err := server.worldState().AttachMember(1, roomstate.Member{PlayerID: 2, RoleID: 9, TeamID: 2}); err != nil {
		t.Fatal(err)
	}
	peerClient, peerPackets := captureRoomNotifications(t, server, peer)
	defer peerClient.Close()

	request := seatStatusRequest(t, owner.UIN, 7, game.RoomSeatStatusOpen)
	result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTAdventureGame: true}}, owner, "unlock", request)
	if !result.handled || len(result.response) == 0 {
		t.Fatalf("unlock request was dropped: %+v", result)
	}
	if result.result != "qqt_room_seat_permanent_lock_reasserted" {
		t.Fatalf("unlock result = %q", result.result)
	}
	if len(result.followUp) == 0 {
		t.Fatal("requester received no authoritative seat status")
	}
	followFrame, err := game.InspectLocalPacket(result.followUp)
	if err != nil {
		t.Fatal(err)
	}
	if followFrame.Command != game.SetSeatStatusNotifyCommand || len(followFrame.Payload) != 2 {
		t.Fatalf("requester seat notification = 0x%04X %X", followFrame.Command, followFrame.Payload)
	}
	if followFrame.Payload[0] != 7 || followFrame.Payload[1] != byte(game.RoomSeatStatusLocked) {
		t.Fatalf("requester seat notification = %X, want seat 7 locked", followFrame.Payload)
	}
	snapshot := server.roomSignupSnapshot(1)
	if !snapshot.LockedSeats[6] || snapshot.Capacity() != roomstate.AdventureMaxSeats {
		t.Fatalf("seat 7 opened after a refused request: locks=%v capacity=%d", snapshot.LockedSeats, snapshot.Capacity())
	}
	result.postResponse()
	if packet := readRoomNotification(peerPackets); packet == nil {
		t.Fatal("peer received no re-lock notification")
	} else {
		peerFrame, frameErr := game.InspectLocalPacket(packet)
		if frameErr != nil {
			t.Fatal(frameErr)
		}
		if peerFrame.Payload[0] != 7 || peerFrame.Payload[1] != byte(game.RoomSeatStatusLocked) {
			t.Fatalf("peer seat notification = %X", peerFrame.Payload)
		}
	}
}

// Competitive rooms keep eight seats: the same unlock request must still be
// applied and broadcast with the requested open status.
func TestCompetitiveSeatUnlockUnchanged(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	request := seatStatusRequest(t, owner.UIN, 7, game.RoomSeatStatusOpen)
	result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTAdventureGame: true}}, owner, "unlock", request)
	if !result.handled || len(result.response) == 0 || len(result.followUp) == 0 {
		t.Fatalf("competitive unlock result = %+v", result)
	}
	if result.result != "qqt_room_seat_7_status_1" {
		t.Fatalf("competitive unlock result = %q", result.result)
	}
	frame, err := game.InspectLocalPacket(result.followUp)
	if err != nil {
		t.Fatal(err)
	}
	if frame.Payload[0] != 7 || frame.Payload[1] != byte(game.RoomSeatStatusOpen) {
		t.Fatalf("competitive unlock notification = %X", frame.Payload)
	}
	if snapshot := server.roomSignupSnapshot(1); snapshot.LockedSeats[6] || snapshot.Capacity() != roomstate.RoomSeatCount {
		t.Fatalf("competitive seat 7 stayed locked: %v capacity=%d", snapshot.LockedSeats, snapshot.Capacity())
	}
}

func adventureCreateRoomRequest(t *testing.T, uin uint32) []byte {
	t.Helper()
	payload := make([]byte, 50)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	copy(payload[8:28], []byte("adventure"))
	payload[45] = byte(roomstate.GameTypeAdventure)
	return testLocalRoutedPacketWithPayload(t, game.CreateRoomCommand, 2, 0xFFFF, 1, uin, payload)
}

func adventureModifyRoomInfoRequest(t *testing.T, uin uint32, mapID uint16, mapType byte) []byte {
	t.Helper()
	payload := make([]byte, 15)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	binary.BigEndian.PutUint16(payload[8:10], mapID)
	payload[10] = mapType
	return testLocalRoutedPacketWithPayload(t, game.ModifyRoomInfoCommand, 3, 0xFFFF, 1, uin, payload)
}

func seatStatusRequest(t *testing.T, uin uint32, seatID byte, status game.RoomSeatStatus) []byte {
	t.Helper()
	payload := make([]byte, 10)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	payload[8] = seatID
	payload[9] = byte(status)
	return testLocalRoutedPacketWithPayload(t, game.SetSeatStatusCommand, 3, 0xFFFF, 1, uin, payload)
}

// captureRoomNotifications registers one loopback session with a request
// template so room-wide notification broadcasts are captured as packets.
func captureRoomNotifications(t *testing.T, server *Server, session *connectionSession) (net.Conn, chan []byte) {
	t.Helper()
	serverEnd, clientEnd := net.Pipe()
	session.connection = serverEnd
	session.liveUIN.Store(session.UIN)
	session.liveRoomID.Store(uint32(session.RoomID))
	if server.liveSessions == nil {
		server.liveSessions = make(map[net.Conn]*connectionSession)
	}
	server.liveSessions[serverEnd] = session
	session.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xFFFF, session.RoomID, session.UIN, nil))
	packets := make(chan []byte, 8)
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, err := clientEnd.Read(buffer)
			if err != nil {
				return
			}
			packets <- append([]byte(nil), buffer[:n]...)
		}
	}()
	return clientEnd, packets
}

func readRoomNotification(packets chan []byte) []byte {
	select {
	case packet := <-packets:
		return packet
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

func nextRoomNotification(t *testing.T, packets chan []byte, want string) []byte {
	t.Helper()
	packet := readRoomNotification(packets)
	if packet == nil {
		t.Fatalf("%s notification absent", want)
	}
	return packet
}

// adventureEntryFixtureCatalog builds the same synthetic client tree the
// existing adventure-entry regressions use: the lost-forest first stage 1800
// is selectable and needs no installed retail client.
func adventureEntryFixtureCatalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := t.TempDir()
	assets := filepath.Join("..", "..", "..", "assets", "adventure", "lost-forest")
	for target, source := range map[string]string{
		filepath.Join("map", "mapDesc.py"):      "mapDesc.rows.gbk.txt",
		filepath.Join("config", "Continue.ini"): "Continue.section.ini",
	} {
		data, err := os.ReadFile(filepath.Join(assets, source))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, target)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"map", "config"} {
		entries, err := os.ReadDir(filepath.Join(assets, dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(assets, dir, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, dir, entry.Name()), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "object", "mapElem"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "object", "mapElem", "mapElem.py"), []byte("class QQTMapElem1(QQTMapElem):\n    imageID = 1\n    GridAttr = (0,)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
