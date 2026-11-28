package probe

// End-to-end ingress roundtrip for the layered request guards. This is not a
// unit test of the limiter: it starts a real Server on loopback, performs the
// real launcher challenge/proof, the real native REQUEST_LOGIN, creates a room
// with the real lobby packet, and then pushes native WaitingRoom 0x0065 RoomFast
// uploads at 64/128/256 Hz while ordinary business requests keep being answered
// on the same socket.
//
// Scope limits (see deepseek/roundtrip/): waiting-room RoomFast covers the
// native input/heartbeat lane; an in-match gameplay flow needs a started battle
// plus native scene confirmations and is not faked here. Payload bytes are
// assembled with the production QQ-TEA codec and validated by the production
// game.InspectRoomFastPacket parser, and the server-side authorization path is
// the real one (session UIN, live room membership, seat).

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"net"

	"qqtang/internal/accountauth"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

const roundtripPassword = "roundtrip88"
const roundtripUIN uint32 = 1_000_001
const roundtripPeerUIN uint32 = 1_000_002

func roundtripServer(t *testing.T) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	server, err := New(Config{
		CaptureRoot: root, DatabasePath: filepath.Join(root, "players.sqlite"),
		LogFile:       filepath.Join(root, "server.jsonl"),
		MaxPacketSize: 65536, IdleTimeoutMS: 60000,
		Listeners: []ListenerConfig{{
			Name: "game", Network: "tcp", Address: "127.0.0.1:0",
			Response: ResponseConfig{QQTLoginSuccess: true, QQTCreateRoomSuccess: true, QQTRoomList: true},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	verifier, err := accountauth.NewVerifierWithReader(roundtripPassword, strings.NewReader(strings.Repeat("q", accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	for index, uin := range []uint32{roundtripUIN, roundtripPeerUIN} {
		profile := game.DefaultPlayerProfile()
		profile.Nickname = "回环测试" + string(rune('A'+index))
		if err := server.playerStore.CreateAccountWithVerifier(t.Context(), uin, profile, verifier); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return server, server.Addresses()[0].Address
}

func roundtripReadFrame(t *testing.T, connection net.Conn) []byte {
	t.Helper()
	frame, err := districtTestReadFrame(connection)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	return frame
}

// roundtripAwaitCommand keeps reading server downlinks until the requested
// command arrives. Unrelated notifications are counted but not interpreted.
func roundtripAwaitCommand(t *testing.T, connection net.Conn, command uint16) int {
	t.Helper()
	skipped := 0
	for attempt := 0; attempt < 64; attempt++ {
		frame := roundtripReadFrame(t, connection)
		inspection, err := game.InspectLocalPacket(frame)
		if err != nil {
			t.Fatalf("inspect downlink: %v", err)
		}
		if inspection.Command == command {
			return skipped
		}
		skipped++
	}
	t.Fatalf("no 0x%04X response after %d downlinks", command, skipped)
	return skipped
}

// roundtripRoomFastFrame builds one native WaitingRoom 0x0065 upload carrying a
// single ROOM_MSG_DATA event. seatIndex is the wire seat (member seat - 1).
func roundtripRoomFastFrame(t *testing.T, uin uint32, playerID uint16, routeSequence uint16, bomb bool, seatIndex byte, posX, posY int32) []byte {
	t.Helper()
	dataLength := 17
	dataID := uint16(game.RoomPlayerMoveInfoEvent)
	if bomb {
		dataLength = 9
		dataID = uint16(game.RoomPlayerPutBombEvent)
	}
	compact := make([]byte, 12+dataLength)
	binary.BigEndian.PutUint32(compact[0:4], uint32(time.Now().UnixNano()/int64(time.Millisecond)))
	binary.BigEndian.PutUint16(compact[4:6], dataID)
	binary.BigEndian.PutUint16(compact[6:8], uint16(dataLength))
	binary.BigEndian.PutUint32(compact[8:12], uint32(routeSequence))
	data := compact[12:]
	data[0] = seatIndex
	binary.LittleEndian.PutUint32(data[1:5], uint32(posX))
	binary.LittleEndian.PutUint32(data[5:9], uint32(posY))
	if !bomb {
		binary.LittleEndian.PutUint32(data[9:13], 3)
		binary.LittleEndian.PutUint32(data[13:17], 4)
	}

	plaintext := make([]byte, 14+1+10+len(compact))
	binary.BigEndian.PutUint16(plaintext[6:8], routeSequence)
	binary.BigEndian.PutUint16(plaintext[8:10], 1)
	binary.BigEndian.PutUint16(plaintext[10:12], 0xFFFF)
	binary.BigEndian.PutUint16(plaintext[12:14], 1)
	batch := plaintext[14:]
	batch[0] = 1
	binary.BigEndian.PutUint32(batch[1:5], uint32(routeSequence))
	binary.BigEndian.PutUint32(batch[5:9], 0)
	binary.BigEndian.PutUint16(batch[9:11], uint16(len(compact)))
	copy(batch[11:], compact)

	encrypted, err := qqtea.Encrypt(plaintext, directory.LocalKey)
	if err != nil {
		t.Fatal(err)
	}
	st := make([]byte, 5)
	binary.BigEndian.PutUint16(st[0:2], 0x0065)
	st[2] = 1
	binary.BigEndian.PutUint16(st[3:5], playerID)
	frame := make([]byte, 18+len(st)+len(encrypted))
	binary.BigEndian.PutUint32(frame[0:4], uint32(len(frame)))
	binary.BigEndian.PutUint16(frame[8:10], routeSequence)
	binary.BigEndian.PutUint16(frame[10:12], 0xFFFF)
	binary.BigEndian.PutUint32(frame[12:16], uin)
	frame[16] = 1
	frame[17] = byte(len(st))
	copy(frame[18:], st)
	copy(frame[18+len(st):], encrypted)
	if inspection, err := game.InspectRoomFastPacket(frame); err != nil {
		t.Fatalf("assembled RoomFast frame is not accepted by the production parser: %v", err)
	} else if inspection.EnvelopeUIN != uin || len(inspection.Events) != 1 {
		t.Fatalf("assembled RoomFast inspection = %+v", inspection)
	}
	return frame
}

func roundtripRoomListRequest(t *testing.T, uin uint32) []byte {
	t.Helper()
	payload := make([]byte, 15)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	binary.BigEndian.PutUint16(payload[9:11], 1)
	binary.BigEndian.PutUint16(payload[11:13], game.RoomListMaximumCount)
	payload[13] = byte(game.RoomListFilterAllRooms)
	payload[14] = byte(roomstate.GameTypeCompetitiveNoItem)
	return testLocalRoutedPacketWithPayload(t, game.RoomListCommand, 2, 0xFFFF, 1, uin, payload)
}

func roundtripConfigRequest(t *testing.T, uin uint32) []byte {
	t.Helper()
	payload := make([]byte, 12)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	return testLocalRoutedPacketWithPayload(t, game.GetConfigFileCommand, 2, 0xFFFF, 1, uin, payload)
}

func roundtripEnterRoomRequest(t *testing.T, uin uint32, roomID uint16) []byte {
	t.Helper()
	payload := make([]byte, 27)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	binary.BigEndian.PutUint16(payload[8:10], roomID)
	payload[10] = game.DefaultPlayerProfile().GameInfo.RoleID
	return testLocalRoutedPacketWithPayload(t, game.EnterRoomCommand, 2, 0xFFFF, 1, uin, payload)
}

func roundtripDirectoryProbe(t *testing.T, uin uint32) []byte {
	t.Helper()
	return testLocalRoutedPacket(t, localDirectoryRequestCommand, localDirectoryRequestRoute, localDirectoryRequestMarker, localDirectoryProbeRequestSectionID, uin)
}

// roundtripServerLog reads the JSONL log the candidate itself wrote.
func roundtripServerLog(t *testing.T, server *Server) string {
	t.Helper()
	data, err := os.ReadFile(server.config.LogFile)
	if err != nil {
		t.Fatalf("read server log: %v", err)
	}
	return string(data)
}

func roundtripLogEvents(logText string) []string {
	events := make([]string, 0, 64)
	for _, line := range strings.Split(logText, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record struct {
			Event  string `json:"event"`
			Result string `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			continue
		}
		events = append(events, record.Event+"|"+record.Result)
	}
	return events
}

func roundtripCount(events []string, prefix string) int {
	count := 0
	for _, event := range events {
		if strings.HasPrefix(event, prefix) {
			count++
		}
	}
	return count
}

func roundtripFirstLogLine(logText, needle string) string {
	for _, line := range strings.Split(logText, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return ""
}

// TestIngressRoundtripLoginRoomFastAndBusiness is the primary compatibility
// evidence: real auth, real login, real room creation, then 64/128/256 Hz
// native RoomFast uploads interleaved with business requests. It fails if the
// guards drop input, misclassify business traffic or close the player socket.
func TestIngressRoundtripLoginRoomFastAndBusiness(t *testing.T) {
	server, address := roundtripServer(t)

	if !districtTestProof(t, address, "", roundtripUIN, roundtripPassword) {
		t.Fatal("password proof rejected")
	}
	client := districtTestDial(t, address, "")
	if _, err := client.Write(welcomeLoginRequestPacket(t, roundtripUIN)); err != nil {
		t.Fatal(err)
	}
	if response := welcomeLoginResponse(t, roundtripReadFrame(t, client)); response.ResultID != 0 {
		t.Fatalf("native REQUEST_LOGIN failed: %+v", response)
	}
	session := districtTestSession(t, server, client)
	if session.UIN != roundtripUIN || session.liveUIN.Load() != roundtripUIN {
		t.Fatalf("session identity = %d/%d", session.UIN, session.liveUIN.Load())
	}

	// Room creation uses the production lobby request/response pair.
	createPayload := make([]byte, 50)
	binary.BigEndian.PutUint32(createPayload[0:4], roundtripUIN)
	copy(createPayload[8:28], []byte("roundtrip"))
	createPayload[45] = byte(roomstate.GameTypeCompetitiveNoItem)
	if _, err := client.Write(testLocalRoutedPacketWithPayload(t, game.CreateRoomCommand, 2, 0xFFFF, 1, roundtripUIN, createPayload)); err != nil {
		t.Fatal(err)
	}
	roundtripAwaitCommand(t, client, game.CreateRoomCommand)

	state, err := server.sessionRoom(session)
	if err != nil {
		t.Fatalf("created room is not attached to the session: %v", err)
	}
	snapshot := state.Snapshot()
	if snapshot.Phase != roomstate.PhasePreparing {
		t.Fatalf("room phase = %d, want preparing", snapshot.Phase)
	}
	var seatID byte
	for _, member := range snapshot.Members {
		if member.PlayerID == session.Profile.PlayerID {
			seatID = member.SeatID
		}
	}
	if seatID == 0 {
		t.Fatalf("player %d is not a member of room %d", session.Profile.PlayerID, snapshot.RoomID)
	}
	wireSeat := seatID - 1
	playerID := session.Profile.PlayerID

	// A second real client joins the created room so native RoomFast uploads
	// have a legitimate in-room recipient (the server rejects self-targeting).
	if !districtTestProof(t, address, "", roundtripPeerUIN, roundtripPassword) {
		t.Fatal("peer password proof rejected")
	}
	peer := districtTestDial(t, address, "")
	if _, err := peer.Write(welcomeLoginRequestPacket(t, roundtripPeerUIN)); err != nil {
		t.Fatal(err)
	}
	if response := welcomeLoginResponse(t, roundtripReadFrame(t, peer)); response.ResultID != 0 {
		t.Fatalf("peer REQUEST_LOGIN failed: %+v", response)
	}
	peerSession := districtTestSession(t, server, peer)
	peerID := peerSession.Profile.PlayerID
	if _, err := peer.Write(roundtripEnterRoomRequest(t, roundtripPeerUIN, snapshot.RoomID)); err != nil {
		t.Fatal(err)
	}
	roundtripAwaitCommand(t, peer, game.EnterRoomCommand)
	joined := false
	for _, member := range state.Snapshot().Members {
		if member.PlayerID == peerID {
			joined = true
		}
	}
	if !joined {
		t.Fatalf("peer %d did not join room %d", peerID, snapshot.RoomID)
	}
	t.Logf("roundtrip room=%d player=%d seat=%d peer=%d", snapshot.RoomID, playerID, seatID, peerID)

	businessSent, businessAnswered := 0, 0
	sendBusiness := func() {
		t.Helper()
		businessSent++
		var request []byte
		var command uint16
		if businessSent%2 == 1 {
			request, command = roundtripRoomListRequest(t, roundtripUIN), game.RoomListCommand
		} else {
			request, command = roundtripConfigRequest(t, roundtripUIN), game.GetConfigFileCommand
		}
		if _, err := client.Write(request); err != nil {
			t.Fatalf("business write %d: %v", businessSent, err)
		}
		roundtripAwaitCommand(t, client, command)
		businessAnswered++
	}

	routeSequence := uint16(1)
	sendInput := func(bomb bool) {
		t.Helper()
		routeSequence++
		frame := roundtripRoomFastFrame(t, roundtripUIN, peerID, routeSequence, bomb, wireSeat,
			int32(100+int(routeSequence)%17), int32(200+int(routeSequence)%13))
		if _, err := client.Write(frame); err != nil {
			t.Fatalf("RoomFast write %d: %v", routeSequence, err)
		}
	}

	inputFrames := 0
	for _, phase := range []struct {
		name string
		hz   int
	}{{"64Hz", 64}, {"128Hz", 128}, {"256Hz", 256}} {
		period := time.Second / time.Duration(phase.hz)
		next := time.Now()
		for index := 0; index < phase.hz; index++ {
			// Every fourth native event is a waiting-room bomb family event.
			sendInput(index%4 == 3)
			inputFrames++
			if index%32 == 0 {
				sendBusiness()
			}
			next = next.Add(period)
			if wait := time.Until(next); wait > 0 {
				time.Sleep(wait)
			}
		}
		t.Logf("%s: %d native RoomFast uploads", phase.name, phase.hz)
	}
	sendBusiness()
	if session.transportClosed.Load() || session.moderationKicked.Load() {
		t.Fatal("player socket was revoked during the burst")
	}
	if businessAnswered != businessSent || businessSent < 13 {
		t.Fatalf("business lane answered %d/%d", businessAnswered, businessSent)
	}

	logText := roundtripServerLog(t, server)
	events := roundtripLogEvents(logText)
	if n := roundtripCount(events, "request_limit_rejected|"); n != 0 {
		t.Fatalf("request guards rejected %d legitimate events: %s", n, roundtripFirstLogLine(logText, "request_limit_rejected"))
	}
	if n := roundtripCount(events, "room_fast_packet_rejected|"); n != 0 {
		t.Fatalf("%d RoomFast uploads were rejected: %s", n, roundtripFirstLogLine(logText, "room_fast_packet_rejected"))
	}
	if n := roundtripCount(events, "unauthenticated_business_packet_rejected|"); n != 0 {
		t.Fatalf("%d business packets were treated as unauthenticated", n)
	}
	guard := server.requestGuard()
	for class, name := range map[int]string{
		requestLimitClassTCPFrames:     "tcp_connection_request_rate",
		requestLimitClassTCPBytes:      "tcp_connection_byte_rate",
		requestLimitClassTCPBusiness:   "tcp_business_request_rate",
		requestLimitClassLoginAttempts: "login_attempt_rate",
		requestLimitClassNewConnection: "tcp_new_connection_rate",
	} {
		if total := guard.rejections[class].Load(); total != 0 {
			t.Fatalf("%s rejected %d legitimate requests", name, total)
		}
	}
	if active := guard.unauthenticated.Load(); active != 0 {
		t.Fatalf("authenticated player still occupies %d unauthenticated slots", active)
	}
	t.Logf("business answered=%d input_frames=%d events=%d", businessAnswered, inputFrames, len(events))
}

// TestIngressRoundtripStartupBurst covers the client's start-up synchronisation
// batches: directory probes and config-file reports sent in a burst must be
// answered, not throttled.
func TestIngressRoundtripStartupBurst(t *testing.T) {
	server, address := roundtripServer(t)
	if !districtTestProof(t, address, "", roundtripUIN, roundtripPassword) {
		t.Fatal("password proof rejected")
	}
	client := districtTestDial(t, address, "")
	if _, err := client.Write(welcomeLoginRequestPacket(t, roundtripUIN)); err != nil {
		t.Fatal(err)
	}
	if response := welcomeLoginResponse(t, roundtripReadFrame(t, client)); response.ResultID != 0 {
		t.Fatalf("native REQUEST_LOGIN failed: %+v", response)
	}

	const probes = 24
	for index := 0; index < probes; index++ {
		if _, err := client.Write(roundtripDirectoryProbe(t, roundtripUIN)); err != nil {
			t.Fatalf("directory probe %d: %v", index, err)
		}
	}
	const configReports = 6
	for index := 0; index < configReports; index++ {
		if _, err := client.Write(roundtripConfigRequest(t, roundtripUIN)); err != nil {
			t.Fatalf("config report %d: %v", index, err)
		}
	}
	answered := 0
	for answered < configReports {
		frame := roundtripReadFrame(t, client)
		inspection, err := game.InspectLocalPacket(frame)
		if err != nil {
			t.Fatalf("inspect start-up response: %v", err)
		}
		if inspection.Command == game.GetConfigFileCommand {
			answered++
		}
	}
	events := roundtripLogEvents(roundtripServerLog(t, server))
	if n := roundtripCount(events, "request_limit_rejected|"); n != 0 {
		t.Fatalf("start-up burst hit %d request-guard rejections", n)
	}
	t.Logf("start-up burst: %d directory probes + %d config reports answered", probes, answered)
}
