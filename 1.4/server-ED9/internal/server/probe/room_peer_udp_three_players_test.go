package probe

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Reproduce the reported room shape: one arbitrator and two auxiliaries.
// Type-2 must reach both auxiliaries, and an auxiliary's bubble/movement
// packet must reach the arbitrator and the other auxiliary unchanged.
func TestAdventureThreePlayersRelayBothDirections(t *testing.T) {
	testPlayersRelay(t, 3, roomstate.GameTypeAdventure, false)
}

func TestAdventureFourPlayersRelayWithSequenceGaps(t *testing.T) {
	testPlayersRelay(t, 4, roomstate.GameTypeAdventure, false)
}

func TestCompetitiveThreePlayersRelayAcrossMatches(t *testing.T) {
	testPlayersRelay(t, 3, roomstate.GameTypeCompetitiveNoItem, false)
}

func TestCompetitiveEightPlayersRelayAcrossMatches(t *testing.T) {
	testPlayersRelay(t, 8, roomstate.GameTypeCompetitiveNoItem, false)
}

func TestRoomPeerCompactionDisabledEightPlayers(t *testing.T) {
	testPlayersRelay(t, 8, roomstate.GameTypeCompetitiveNoItem, true)
}

func testPlayersRelay(t *testing.T, playerCount int, gameType roomstate.GameType, disableCompaction bool) {
	server, host, deputyA := newRoomPeerUDPTestServerForMode(t, gameType)
	server.config.DisableRoomPeerRouteCompaction = disableCompaction
	deputyBConnection, deputyBClient := net.Pipe()
	t.Cleanup(func() { deputyBConnection.Close(); deputyBClient.Close() })
	go io.Copy(io.Discard, deputyBClient)
	profile := game.DefaultPlayerProfile()
	profile.PlayerID, profile.GameInfo.RoleID = 3, 8
	deputyB := &connectionSession{UIN: 1_000_003, Profile: profile, remoteAddress: "127.0.0.1:41003", connection: deputyBConnection}
	if err := server.worldState().EnterLobby(deputyB.UIN, deputyB.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(deputyB.UIN, deputyB.Profile, 7, deputyB.Profile.GameInfo.RoleID, 3); err != nil {
		t.Fatal(err)
	}
	deputyB.setRoomID(7)
	deputyB.worldUIN = deputyB.UIN
	deputyB.setUIN(deputyB.UIN)
	server.liveMu.Lock()
	server.liveSessions[deputyBConnection] = deputyB
	server.liveMu.Unlock()

	serverSocket := listenRoomPeerUDPTest(t)
	t.Cleanup(func() { serverSocket.Close() })
	players := []*connectionSession{host, deputyA, deputyB}
	for index := 3; index < playerCount; index++ {
		connection, client := net.Pipe()
		t.Cleanup(func() { connection.Close(); client.Close() })
		go io.Copy(io.Discard, client)
		profile := game.DefaultPlayerProfile()
		profile.PlayerID, profile.GameInfo.RoleID = uint16(index+1), 8
		player := &connectionSession{UIN: uint32(1_000_001 + index), Profile: profile, connection: connection,
			remoteAddress: fmt.Sprintf("127.0.0.1:%d", 41001+index)}
		if err := server.worldState().EnterLobby(player.UIN, player.Profile); err != nil {
			t.Fatal(err)
		}
		if _, err := server.worldState().JoinRoom(player.UIN, player.Profile, 7, 8, 1); err != nil {
			t.Fatal(err)
		}
		player.setRoomID(7)
		player.setUIN(player.UIN)
		player.worldUIN = player.UIN
		server.liveSessions[connection] = player
		players = append(players, player)
	}
	for _, player := range players {
		player.CurrentGameID = 77
		if gameType == roomstate.GameTypeAdventure {
			player.CurrentStageGameID = 77
		}
	}
	clientSockets := make([]*net.UDPConn, len(players))
	for index, player := range players {
		client := listenRoomPeerUDPTest(t)
		t.Cleanup(func() { client.Close() })
		clientSockets[index] = client
		endpoint := client.LocalAddr().(*net.UDPAddr)
		packet, err := (game.LegacyUDPControlPacket{
			Header:   game.LegacyUDPControlHeader{PlayerID: player.routingPlayerID(), UIN: player.UIN, Type: game.LegacyUDPPresenceType},
			Presence: &game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: uint16(endpoint.Port)},
		}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		if !server.handleLegacyUDPControl(serverSocket, "game-udp", "presence", serverSocket.LocalAddr().String(), endpoint, packet) {
			t.Fatalf("player %d presence was not handled", index)
		}
		if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := client.ReadFromUDP(make([]byte, 128)); err != nil {
			t.Fatalf("player %d did not receive presence confirmation: %v", index, err)
		}
	}

	gameID := uint32(77)
	round := 0
	type nativeFixture struct {
		Name      string `json:"name"`
		GameID    uint32 `json:"game_id"`
		Datagram  string `json:"datagram"`
		Compact   string `json:"compact"`
		Recipient uint16 `json:"recipient"`
	}
	var fixtures []nativeFixture
	var previousHostPacket []byte
	sequence := uint32(100)
	checkRelay := func(sender int, recipients ...int) {
		t.Helper()
		targets := make([]game.LegacyUDPMulticastTarget, 0, len(recipients))
		for _, target := range recipients {
			targets = append(targets, game.LegacyUDPMulticastTarget{PlayerID: players[target].routingPlayerID(), UIN: players[target].UIN})
		}
		movement, err := (game.PlayerMove{PlayerID: players[sender].routingPlayerID(), Entries: []game.PlayerMoveEntry{{
			PlayerID: players[sender].routingPlayerID(), Move: game.PlayerMoveSequence{
				Sequence: 1, TimeStamp: 100, CurrentPosX: 120, CurrentPosY: 180,
				EndPosX: 150, EndPosY: 180, WalkAndDirection: 0x10, Speed: 5,
			},
		}}}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		compactPackage := game.GameplayDataPackage{
			PlayerID: players[sender].routingPlayerID(), Time: 100, GameID: gameID,
			MessageIndexes: []uint32{1},
			Messages:       []game.BattleMessageData{{Time: 100, DataID: uint32(game.PlayerMoveSchema), Sequence: 1, GameTime: 100, Data: movement}},
		}
		batch := game.GameplayBatch{GameID: gameID, Entries: []game.GameplayBatchEntry{{
			Index:   1,
			Package: compactPackage,
		}}}
		if round > 0 {
			batch.AckFirstIndex, batch.AckLastIndex, batch.AckMask = 0x1234, 0x1357, 0xa5
		}
		body, err := game.EncodeQQTPPPGameplayBatch(batch)
		if err != nil {
			t.Fatal(err)
		}
		packet, err := (game.LegacyUDPControlPacket{
			Header:    game.LegacyUDPControlHeader{PlayerID: players[sender].routingPlayerID(), UIN: players[sender].UIN, Type: game.LegacyUDPMulticastType, PacketNumber: sequence + uint32(sender)},
			Multicast: &game.LegacyUDPMulticastPayload{Targets: targets, Data: body},
		}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		if sender == 0 {
			previousHostPacket = append([]byte(nil), packet...)
		}
		if !server.handleLegacyUDPControl(serverSocket, "game-udp", "scene-event", serverSocket.LocalAddr().String(), clientSockets[sender].LocalAddr().(*net.UDPAddr), packet) {
			t.Fatal("scene event was not handled")
		}
		for _, target := range recipients {
			client := clientSockets[target]
			if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			got := make([]byte, game.LegacyUDPMaxDatagramSize)
			n, _, err := client.ReadFromUDP(got)
			if err != nil {
				t.Fatalf("sender %d to recipient %d: %v", sender, target, err)
			}
			if round == 0 {
				assertRoomPeerRelayCopy(t, got[:n], packet, players[target].routingPlayerID(), disableCompaction)
			}
			routed, err := game.DecodeLegacyUDPControlPacket(got[:n])
			if err != nil {
				t.Fatal(err)
			}
			if routed.Multicast == nil || !bytes.Equal(routed.Multicast.Data, body) {
				t.Fatal("relay changed encrypted native scene payload")
			}
			compact, err := compactPackage.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			fixtures = append(fixtures, nativeFixture{
				Name:   fmt.Sprintf("mode_%d_round_%d_game_%d_player_%d_to_%d", gameType, round, gameID, sender+1, target+1),
				GameID: gameID, Datagram: hex.EncodeToString(got[:n]), Compact: hex.EncodeToString(compact), Recipient: players[target].routingPlayerID(),
			})
		}
	}
	checkAllDirections := func() {
		for sender := range players {
			var recipients []int
			for target := range players {
				if target != sender {
					recipients = append(recipients, target)
				}
			}
			checkRelay(sender, recipients...)
		}
	}
	checkAllDirections()
	if playerCount == 8 {
		// Missing native sequences, late arrival and exact retransmission must
		// not stop any of the seven other recipients or alter encrypted ACKs.
		for _, next := range []uint32{104, 102, 104, 109} {
			sequence = next
			checkAllDirections()
		}
	}
	for _, nextGameID := range []uint32{78, 256, 257, 65536} {
		round++
		gameID = nextGameID
		for _, player := range players {
			player.CurrentGameID = gameID
			if gameType == roomstate.GameTypeAdventure {
				player.CurrentStageGameID = gameID
			}
		}
		// A genuinely delayed package from the old match remains rejected;
		// an ACK-bearing package from the new match must then reach everyone.
		server.handleLegacyUDPControl(serverSocket, "game-udp", "stale-scene", serverSocket.LocalAddr().String(), clientSockets[0].LocalAddr().(*net.UDPAddr), previousHostPacket)
		for _, client := range clientSockets[1:] {
			_ = client.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
			if _, _, err := client.ReadFromUDP(make([]byte, 1024)); err == nil {
				t.Fatal("old-match scene reached a deputy at the match boundary")
			} else if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
				t.Fatal(err)
			}
		}
		checkAllDirections()
	}
	if directory := os.Getenv("QQT_NATIVE_PEER_FIXTURES"); directory != "" {
		if err := os.MkdirAll(directory, 0755); err != nil {
			t.Fatal(err)
		}
		data, err := json.MarshalIndent(fixtures, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		name := "relay-fixtures.json"
		if gameType != roomstate.GameTypeAdventure {
			name = "competitive-relay-fixtures.json"
		}
		if disableCompaction {
			name = "uncompacted-relay-fixtures.json"
		}
		if err := os.WriteFile(filepath.Join(directory, name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// Independently rebuild just the expected recipient header using the encoder,
// rather than using the compaction helper under test to build our expectation.
func assertRoomPeerRelayCopy(t *testing.T, got, original []byte, recipient uint16, disabled bool) {
	t.Helper()
	expected := original
	if !disabled {
		packet, err := game.DecodeLegacyUDPControlPacket(original)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, target := range packet.Multicast.Targets {
			if target.PlayerID == recipient {
				packet.Multicast.Targets = []game.LegacyUDPMulticastTarget{target}
				found = true
				break
			}
		}
		if !found {
			t.Fatal("missing test recipient")
		}
		expected, err = packet.Encode()
		if err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(got, expected) {
		t.Fatalf("relay changed payload, identity or sequence: got %x want %x", got, expected)
	}
}
