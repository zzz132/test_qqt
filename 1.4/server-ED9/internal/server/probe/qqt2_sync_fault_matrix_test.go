package probe

// Independent transport acceptance. These tests execute production relay and
// endpoint recovery code and real loopback UDP writes. The deterministic fault
// schedule is applied AFTER receiving those writes; its clock is virtual. No
// game process, scene snapshot, native sender/ACK loop or drawing is simulated.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type qqt2MatrixRoom struct {
	server   *Server
	listener *net.UDPConn
	players  []*connectionSession
	sockets  []*net.UDPConn
}

func qqt2NewMatrixRoom(t *testing.T, count int, startMatch ...bool) *qqt2MatrixRoom {
	t.Helper()
	s, host, peer := newRoomPeerUDPTestServer(t)
	r := &qqt2MatrixRoom{server: s, listener: listenRoomPeerUDPTest(t), players: []*connectionSession{host, peer}}
	t.Cleanup(func() { r.listener.Close() })
	for i := 2; i < count; i++ {
		conn, client := net.Pipe()
		t.Cleanup(func() { conn.Close(); client.Close() })
		go io.Copy(io.Discard, client)
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(i + 1)
		p := &connectionSession{UIN: uint32(1000001 + i), Profile: profile, connection: conn, remoteAddress: "127.0.0.1:41000"}
		if err := s.worldState().EnterLobby(p.UIN, profile); err != nil {
			t.Fatal(err)
		}
		if _, err := s.worldState().JoinRoom(p.UIN, profile, 7, profile.GameInfo.RoleID, 1); err != nil {
			t.Fatal(err)
		}
		p.setUIN(p.UIN)
		p.setRoomID(7)
		p.worldUIN = p.UIN
		s.liveSessions[conn] = p
		r.players = append(r.players, p)
	}
	if len(startMatch) == 0 || startMatch[0] {
		state, _ := s.worldState().Room(7)
		if _, err := state.StartMatch(77); err != nil {
			t.Fatal(err)
		}
		// Covered actor events now require an actual battle registration as
		// well as the room phase. This remains a transport-only fixture.
		participants := make([]match.AdventureParticipant, 0, len(r.players))
		for _, p := range r.players {
			participants = append(participants, match.AdventureParticipant{PlayerID: p.routingPlayerID(), TeamID: 1})
		}
		battle, err := match.NewAdventureBattle(77, 1601, host.routingPlayerID(), participants)
		if err != nil {
			t.Fatal(err)
		}
		s.battles = map[uint32]*match.AdventureBattle{77: battle}
	}
	for _, p := range r.players {
		p.CurrentGameID = 77
		p.CurrentStageGameID = 77
		socket := listenRoomPeerUDPTest(t)
		t.Cleanup(func() { socket.Close() })
		r.sockets = append(r.sockets, socket)
		packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: p.UIN, PlayerID: p.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: uint16(socket.LocalAddr().(*net.UDPAddr).Port)}}
		data, err := packet.Encode()
		if err != nil {
			t.Fatal(err)
		}
		s.handleLegacyUDPControl(r.listener, "matrix", "presence", r.listener.LocalAddr().String(), socket.LocalAddr().(*net.UDPAddr), data)
		expectLegacyUDPPresenceObserved(t, socket, r.listener, packet)
	}
	return r
}

// The event payloads use real ordinary wire encoders. They are transport
// fixtures, not proof that an actual NPC exists or a scene applies a bubble.
func (r *qqt2MatrixRoom) packet(t *testing.T, sender, index int, gameID uint32) ([]byte, []byte, string) {
	t.Helper()
	p := r.players[sender]
	id := p.routingPlayerID()
	kind := "player_move"
	schema := uint32(game.PlayerMoveSchema)
	actor := id
	if index%3 == 2 {
		kind = "npc_move"
		actor = 20001
	}
	body, err := (game.PlayerMove{PlayerID: id, Entries: []game.PlayerMoveEntry{{PlayerID: actor, Move: game.PlayerMoveSequence{Sequence: uint16(index), TimeStamp: uint32(index * 20), CurrentPosX: 100, CurrentPosY: 100, EndPosX: uint16(100 + index), EndPosY: 100, Speed: 5}}}}).MarshalNetworkBinary()
	if index%3 == 0 {
		kind = "bubble_place"
		schema = uint32(game.PlayerUseBomb)
		body, err = (game.PlayerUseBombEvent{PlayerID: id, ClientTime: uint32(index * 20), BombID: uint32(1000 + index), Row: 3, Column: 4, Power: 2}).MarshalNetworkBinary()
	}
	if err != nil {
		t.Fatal(err)
	}
	pkg := game.GameplayDataPackage{PlayerID: id, GameID: gameID, Time: uint32(index * 20), MessageIndexes: []uint32{uint32(index)}, Messages: []game.BattleMessageData{{Time: uint32(index * 20), DataID: schema, Sequence: uint32(index), GameTime: uint32(index * 20), Data: body}}}
	compact, err := pkg.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: gameID, Entries: []game.GameplayBatchEntry{{Index: uint16(index), Package: pkg}}})
	if err != nil {
		t.Fatal(err)
	}
	packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: p.UIN, PlayerID: id, PacketNumber: uint32(index + 100)}, Multicast: &game.LegacyUDPMulticastPayload{Data: encrypted}}
	for i, other := range r.players {
		if i != sender {
			packet.Multicast.Targets = append(packet.Multicast.Targets, game.LegacyUDPMulticastTarget{PlayerID: other.routingPlayerID(), UIN: other.UIN})
		}
	}
	data, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return data, compact, kind
}

func (r *qqt2MatrixRoom) relay(t *testing.T, sender int, data []byte) map[int][]byte {
	t.Helper()
	if !r.server.handleLegacyUDPControl(r.listener, "matrix", "gameplay", r.listener.LocalAddr().String(), r.sockets[sender].LocalAddr().(*net.UDPAddr), data) {
		t.Fatal("unhandled matrix datagram")
	}
	out := map[int][]byte{}
	for i, socket := range r.sockets {
		if i != sender {
			got := recoveryTestRead(t, socket)
			assertRoomPeerRelayCopy(t, got, data, r.players[i].routingPlayerID(), r.server.config.DisableRoomPeerRouteCompaction)
			out[i] = got
		}
	}
	return out
}

type qqt2MatrixPacket struct {
	Index    int    `json:"index"`
	Kind     string `json:"kind"`
	Compact  string `json:"compact"`
	Datagram string `json:"datagram"`
}
type qqt2MatrixDelivery struct {
	Index int `json:"index"`
	DueMS int `json:"due_ms"`
}
type qqt2MatrixStream struct {
	Sender     int                  `json:"sender"`
	Recipient  int                  `json:"recipient"`
	Packets    []qqt2MatrixPacket   `json:"packets"`
	Schedule   []qqt2MatrixDelivery `json:"schedule"`
	Missing    int                  `json:"missing"`
	Duplicates int                  `json:"duplicates"`
}
type qqt2MatrixCase struct {
	Players              int                     `json:"players"`
	Profile              string                  `json:"profile"`
	Seed                 int64                   `json:"seed"`
	Streams              []*qqt2MatrixStream     `json:"streams"`
	Traffic              roomPeerBandwidthReport `json:"traffic"`
	LegacyPendingPackets uint64                  `json:"legacy_pending_packets"`
	LegacyPendingBytes   uint64                  `json:"legacy_pending_bytes"`
	EventSHA             string                  `json:"plaintext_event_sha256"`
	WallMS               int64                   `json:"wall_ms"`
}

func qqt2MatrixWrite(t *testing.T, name string, data []byte) {
	t.Helper()
	dir := os.Getenv("QQT2_MATRIX_OUTPUT")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestQQT2SyncFaultMatrix(t *testing.T) {
	profiles := []struct {
		name                             string
		loss, delay                      int
		burst, reorder, duplicate, first bool
	}{
		{name: "clean"}, {name: "loss_1pct", loss: 1}, {name: "loss_5pct", loss: 5}, {name: "loss_10pct", loss: 10},
		{name: "burst_8", burst: true}, {name: "delay_30ms", delay: 30}, {name: "delay_100ms", delay: 100}, {name: "delay_300ms", delay: 300},
		{name: "reorder_duplicate", reorder: true, duplicate: true}, {name: "first_packet_lost", first: true},
	}
	const events = 64
	var results []qqt2MatrixCase
	for _, count := range []int{2, 3, 4} {
		for _, profile := range profiles {
			t.Run(fmt.Sprintf("%dp_%s", count, profile.name), func(t *testing.T) {
				start := time.Now()
				r := qqt2NewMatrixRoom(t, count)
				var logs bytes.Buffer
				r.server.logWriter = &logs
				result := qqt2MatrixCase{Players: count, Profile: profile.name, Seed: 20261011}
				streams := map[[2]int]*qqt2MatrixStream{}
				rng := rand.New(rand.NewSource(result.Seed))
				digest := sha256.New()
				for sender := range r.players {
					for recipient := range r.players {
						if sender != recipient {
							stream := &qqt2MatrixStream{Sender: sender + 1, Recipient: recipient + 1}
							streams[[2]int{sender, recipient}] = stream
							result.Streams = append(result.Streams, stream)
						}
					}
				}
				for index := 1; index <= events; index++ {
					for sender := range r.players {
						packet, compact, kind := r.packet(t, sender, index, 77)
						digest.Write(compact)
						out := r.relay(t, sender, packet)
						// Iterate in stable recipient order; Go map iteration must never
						// change a supposedly reproducible loss schedule.
						for recipient := range r.players {
							if recipient == sender {
								continue
							}
							stream := streams[[2]int{sender, recipient}]
							stream.Packets = append(stream.Packets, qqt2MatrixPacket{Index: index, Kind: kind, Compact: hex.EncodeToString(compact), Datagram: hex.EncodeToString(out[recipient])})
							drop := rng.Intn(100) < profile.loss || profile.burst && index >= 17 && index <= 24 || profile.first && index == 1
							if drop {
								stream.Missing++
								continue
							}
							due := index*20 + profile.delay
							if profile.reorder && index%4 == 1 {
								due += 100
							}
							stream.Schedule = append(stream.Schedule, qqt2MatrixDelivery{Index: index, DueMS: due})
							if profile.duplicate && index%5 == 0 {
								stream.Schedule = append(stream.Schedule, qqt2MatrixDelivery{Index: index, DueMS: due + 1})
								stream.Duplicates++
							}
						}
					}
				}
				for _, stream := range result.Streams {
					sort.SliceStable(stream.Schedule, func(i, j int) bool { return stream.Schedule[i].DueMS < stream.Schedule[j].DueMS })
					if len(stream.Schedule) != events-stream.Missing+stream.Duplicates {
						t.Fatal("invalid fault schedule")
					}
				}
				result.EventSHA = hex.EncodeToString(digest.Sum(nil))
				// Force only the counter's elapsed interval, explicitly not a measured
				// ten-second throughput run. Legacy per-route tail is retained separately.
				var ok bool
				result.Traffic, ok = r.server.roomPeerBandwidth.take(time.Now().Add(11 * time.Second))
				if !ok {
					t.Fatal("no traffic")
				}
				if result.Traffic.Datagrams != uint64(count*(count-1)*events) || result.Traffic.WriteErrors != 0 {
					t.Fatalf("relay lost writes: %+v", result.Traffic)
				}
				for _, stat := range r.server.roomPeerRelayStats {
					result.LegacyPendingPackets += stat.Packets
					result.LegacyPendingBytes += stat.Bytes
				}
				// Keep logs as actual production logger output. The forced-window
				// counter lives only in result.Traffic, not as a fabricated log row.
				qqt2MatrixWrite(t, fmt.Sprintf("matrix-relay-%dp-%s.jsonl", count, profile.name), logs.Bytes())
				result.WallMS = time.Since(start).Milliseconds()
				results = append(results, result)
				t.Logf("real UDP copies=%d bytes=%d; virtual fault profile=%s; legacy tail packets=%d (not in log)", result.Traffic.Datagrams, result.Traffic.PayloadBytes, profile.name, result.LegacyPendingPackets)
			})
		}
	}
	data, err := json.MarshalIndent(struct {
		Scope string           `json:"scope"`
		Cases []qqt2MatrixCase `json:"cases"`
	}{"production relay + real loopback UDP; post-receive virtual faults; native ACK sender and scene not executed", results}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	qqt2MatrixWrite(t, "matrix-relay-fixtures.json", data)
}

func TestQQT2SyncIndependentEndpointRecovery(t *testing.T) {
	for _, count := range []int{2, 3, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			r := qqt2NewMatrixRoom(t, count)
			for migrating := 1; migrating < count; migrating++ {
				packet, _, _ := r.packet(t, 0, migrating, 77)
				r.relay(t, 0, packet)
				before, _ := json.Marshal(r.server.roomPeerUDPSequences)
				endpoints := map[uint32]roomPeerUDPEndpoint{}
				for uin, e := range r.server.roomPeerUDPPresence {
					endpoints[uin] = e
				}
				key, identity := recoveryTestSecurity(t, r.players[migrating])
				replacement := listenRoomPeerUDPTest(t)
				t.Cleanup(func() { replacement.Close() })
				old := r.sockets[migrating]
				confirm := recoveryTestExchange(t, r.server, r.listener, replacement, r.players[migrating], key, identity, 1)
				after, _ := json.Marshal(r.server.roomPeerUDPSequences)
				if !bytes.Equal(before, after) {
					t.Fatal("recovery changed a sequence namespace")
				}
				for uin, e := range endpoints {
					if uin != r.players[migrating].UIN && !reflect.DeepEqual(e, r.server.roomPeerUDPPresence[uin]) {
						t.Fatal("recovery changed another endpoint")
					}
				}
				r.sockets[migrating] = replacement
				for sender := range r.players {
					p, _, _ := r.packet(t, sender, 10+migrating, 77)
					r.relay(t, sender, p)
				}
				r.server.handleLegacyUDPControl(r.listener, "matrix", "old-confirm", r.listener.LocalAddr().String(), old.LocalAddr().(*net.UDPAddr), confirm)
				if r.server.roomPeerUDPPresence[r.players[migrating].UIN].Address.String() != replacement.LocalAddr().String() {
					t.Fatal("old confirm rolled back endpoint")
				}
			}
		})
	}
}

// A real delayed UDP second hop complements the large virtual schedule. It
// checks the delay injector and bytes; it does not exercise a native timeout.
func TestQQT2SyncRealDelayedLoopback(t *testing.T) {
	for _, count := range []int{2, 3, 4} {
		for _, delay := range []time.Duration{30, 100, 300} {
			t.Run(fmt.Sprintf("%dp_%dms", count, delay), func(t *testing.T) {
				r := qqt2NewMatrixRoom(t, count)
				packet, _, _ := r.packet(t, 0, 1, 77)
				out := r.relay(t, 0, packet)
				start := time.Now()
				timer := time.NewTimer(delay * time.Millisecond)
				<-timer.C
				for i := 1; i < count; i++ {
					final := listenRoomPeerUDPTest(t)
					t.Cleanup(func() { final.Close() })
					if _, err := r.listener.WriteToUDP(out[i], final.LocalAddr().(*net.UDPAddr)); err != nil {
						t.Fatal(err)
					}
					if got := recoveryTestRead(t, final); !bytes.Equal(got, out[i]) {
						t.Fatal("delayed hop changed payload")
					}
				}
				elapsed := time.Since(start)
				if elapsed < delay*time.Millisecond {
					t.Fatal("delay injector delivered too soon")
				}
				t.Logf("configured=%dms measured=%s real UDP copies=%d", delay, elapsed, count-1)
			})
		}
	}
}

func TestQQT2SyncHostTransportDeparture(t *testing.T) {
	for _, count := range []int{2, 3, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			r := qqt2NewMatrixRoom(t, count)
			for sender := range r.players {
				packet, _, _ := r.packet(t, sender, 1, 77)
				r.relay(t, sender, packet)
			}
			before := map[uint32]roomPeerUDPEndpoint{}
			for uin, endpoint := range r.server.roomPeerUDPPresence {
				before[uin] = endpoint
			}
			r.server.unregisterLiveSession(r.players[0].connection)
			if _, found := r.server.roomPeerUDPPresence[r.players[0].UIN]; found {
				t.Fatal("departed host endpoint retained")
			}
			for _, p := range r.players[1:] {
				if !reflect.DeepEqual(before[p.UIN], r.server.roomPeerUDPPresence[p.UIN]) {
					t.Fatal("host departure changed surviving endpoint")
				}
			}
			for sender := 1; sender < count; sender++ {
				packet, _, _ := r.packet(t, sender, 2, 77)
				r.server.handleLegacyUDPControl(r.listener, "matrix", "after-host-close", r.listener.LocalAddr().String(), r.sockets[sender].LocalAddr().(*net.UDPAddr), packet)
				for target := 1; target < count; target++ {
					if sender != target {
						assertRoomPeerRelayCopy(t, recoveryTestRead(t, r.sockets[target]), packet, r.players[target].routingPlayerID(), false)
					}
				}
			}
			r.sockets[0].SetReadDeadline(time.Now().Add(10 * time.Millisecond))
			if _, _, err := r.sockets[0].ReadFromUDP(make([]byte, 2048)); err == nil {
				t.Fatal("UDP still sent to departed host")
			} else if e, ok := err.(net.Error); !ok || !e.Timeout() {
				t.Fatal(err)
			}
			// This is transport cleanup, not native arbitrator replacement or
			// recovery of the departed host's scene/NPC authority.
		})
	}
}

func TestQQT2SyncStageBoundary(t *testing.T) {
	type stageCase struct {
		Players        int    `json:"players"`
		Recipient      int    `json:"recipient"`
		GameID         uint32 `json:"game_id"`
		Current        string `json:"current"`
		CurrentCompact string `json:"current_compact"`
		LateOld        string `json:"late_old"`
		OldCompact     string `json:"old_compact"`
	}
	var fixtures []stageCase
	for _, count := range []int{2, 3, 4} {
		for _, next := range []uint32{78, 333} {
			t.Run(fmt.Sprintf("%dp_77_to_%d", count, next), func(t *testing.T) {
				r := qqt2NewMatrixRoom(t, count)
				old, _, _ := r.packet(t, 0, 1, 77)
				r.relay(t, 0, old)
				late, lateCompact, _ := r.packet(t, 0, 50, 77)
				r.server.projectRoomAdventureStageFromLockedSession(nil, 7, 77, next, 1602, nil)
				// New-stage index 1 is deliberately lost before the relay. A delayed
				// old frame must not establish the new sequence anchor in its place.
				r.server.handleLegacyUDPControl(r.listener, "matrix", "boundary-old", r.listener.LocalAddr().String(), r.sockets[0].LocalAddr().(*net.UDPAddr), late)
				for _, socket := range r.sockets[1:] {
					socket.SetReadDeadline(time.Now().Add(5 * time.Millisecond))
					if _, _, err := socket.ReadFromUDP(make([]byte, 2048)); err == nil {
						t.Fatal("old frame established new-stage anchor")
					} else if e, ok := err.(net.Error); !ok || !e.Timeout() {
						t.Fatal(err)
					}
				}
				current, compact, _ := r.packet(t, 0, 2, next)
				out := r.relay(t, 0, current)
				// Once the new anchor exists, the relay deliberately preserves opaque
				// native traffic. Record a late old frame for independent native token
				// filtering; do not falsely assert the server drops every stale body.
				lateOut := r.relay(t, 0, late)
				for recipient := 1; recipient < count; recipient++ {
					fixtures = append(fixtures, stageCase{count, recipient + 1, next, hex.EncodeToString(out[recipient]), hex.EncodeToString(compact), hex.EncodeToString(lateOut[recipient]), hex.EncodeToString(lateCompact)})
				}
			})
		}
	}
	data, err := json.MarshalIndent(fixtures, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	qqt2MatrixWrite(t, "matrix-stage-fixtures.json", data)
}

func TestQQT2SyncRepeatedDistrictContinuation(t *testing.T) {
	for _, count := range []int{2, 3, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			r := qqt2NewMatrixRoom(t, count)
			for round := 0; round < 3; round++ {
				for index := 1; index < count; index++ {
					old := r.players[index]
					before, _ := json.Marshal(r.server.roomPeerUDPSequences[old.UIN])
					conn, client := net.Pipe()
					t.Cleanup(func() { conn.Close(); client.Close() })
					go io.Copy(io.Discard, client)
					replacement := &connectionSession{}
					if !r.server.registerLiveSession(replacement, conn, "district-continuation", "127.0.0.1:18000", "127.0.0.1:42000") {
						t.Fatal("register replacement")
					}
					if err := r.server.bindSessionContinuation(replacement, old.UIN); err != nil {
						t.Fatal(err)
					}
					if !r.server.promoteSessionContinuation(old, "matrix") {
						t.Fatal("promote continuation")
					}
					r.server.unregisterLiveSession(old.connection)
					replacement.CurrentGameID = 77
					replacement.CurrentStageGameID = 77
					r.players[index] = replacement
					after, _ := json.Marshal(r.server.roomPeerUDPSequences[replacement.UIN])
					if !bytes.Equal(before, after) {
						t.Fatal("TCP district continuation reset UDP namespace")
					}
					if endpoint := r.server.roomPeerUDPPresence[replacement.UIN]; endpoint.Session != replacement || endpoint.Address.String() != r.sockets[index].LocalAddr().String() {
						t.Fatal("continuation lost registered UDP owner")
					}
					for sender := range r.players {
						packet, _, _ := r.packet(t, sender, 10+round*count+index, 77)
						r.relay(t, sender, packet)
					}
				}
			}
		})
	}
}

func TestQQT2SyncRoomSwitchIsolation(t *testing.T) {
	for _, count := range []int{2, 3, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			// Ordinary pre-match room navigation; an active-match join should
			// continue to be rejected by the authoritative world state.
			r := qqt2NewMatrixRoom(t, count, false)
			mover := r.players[count-1]
			for round := 0; round < 2; round++ {
				before := r.server.roomPeerUDPPresence[mover.UIN]
				if _, err := r.server.worldState().LeaveRoom(mover.UIN, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				mover.setRoomID(0)
				if err := r.server.createSessionRoom(mover, 9, byte(roomstate.GameTypeAdventure)); err != nil {
					t.Fatal(err)
				}
				mover.setRoomID(9)
				packet, _, _ := r.packet(t, 0, 10+round, 77)
				r.server.handleLegacyUDPControl(r.listener, "matrix", "different-room", r.listener.LocalAddr().String(), r.sockets[0].LocalAddr().(*net.UDPAddr), packet)
				for target := 1; target < count-1; target++ {
					assertRoomPeerRelayCopy(t, recoveryTestRead(t, r.sockets[target]), packet, r.players[target].routingPlayerID(), false)
				}
				r.sockets[count-1].SetReadDeadline(time.Now().Add(5 * time.Millisecond))
				if _, _, err := r.sockets[count-1].ReadFromUDP(make([]byte, 2048)); err == nil {
					t.Fatal("old room traffic leaked into new room")
				} else if e, ok := err.(net.Error); !ok || !e.Timeout() {
					t.Fatal(err)
				}
				if _, err := r.server.worldState().LeaveRoom(mover.UIN, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				if _, err := r.server.worldState().JoinRoom(mover.UIN, mover.Profile, 7, mover.Profile.GameInfo.RoleID, 1); err != nil {
					t.Fatal(err)
				}
				mover.setRoomID(7)
				mover.CurrentGameID = 77
				mover.CurrentStageGameID = 77
				if !reflect.DeepEqual(before, r.server.roomPeerUDPPresence[mover.UIN]) {
					t.Fatal("room navigation unnecessarily changed UDP binding")
				}
				for sender := range r.players {
					// This scenario intentionally has no active match. Use movement
					// transport, not a battle-only bubble placement while preparing.
					packet, _, _ := r.packet(t, sender, 22+round, 77)
					r.relay(t, sender, packet)
				}
			}
		})
	}
}

func TestQQT2SyncCompactionWireComparison(t *testing.T) {
	type comparison struct {
		Players       int     `json:"players"`
		Copies        int     `json:"copies"`
		PlaintextSHA  string  `json:"plaintext_event_sha256"`
		OriginalBytes uint64  `json:"original_socket_bytes"`
		CompactBytes  uint64  `json:"compact_socket_bytes"`
		Reduction     float64 `json:"reduction_fraction"`
	}
	var results []comparison
	for _, count := range []int{2, 3, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			compact, original := qqt2NewMatrixRoom(t, count), qqt2NewMatrixRoom(t, count)
			original.server.config.DisableRoomPeerRouteCompaction = true
			result := comparison{Players: count}
			digest := sha256.New()
			for index := 1; index <= 64; index++ {
				for sender := range compact.players {
					packet, plain, _ := compact.packet(t, sender, index, 77)
					digest.Write(plain)
					left, right := original.relay(t, sender, packet), compact.relay(t, sender, packet)
					for target := range compact.players {
						if target == sender {
							continue
						}
						a, err := game.DecodeLegacyUDPControlPacket(left[target])
						if err != nil {
							t.Fatal(err)
						}
						b, err := game.DecodeLegacyUDPControlPacket(right[target])
						if err != nil {
							t.Fatal(err)
						}
						if !bytes.Equal(a.Multicast.Data, b.Multicast.Data) {
							t.Fatal("compaction changed encrypted event or native ACK")
						}
						result.OriginalBytes += uint64(len(left[target]))
						result.CompactBytes += uint64(len(right[target]))
						result.Copies++
					}
				}
			}
			left, _ := original.server.roomPeerBandwidth.take(time.Now().Add(11 * time.Second))
			right, _ := compact.server.roomPeerBandwidth.take(time.Now().Add(11 * time.Second))
			if left.PayloadBytes != result.OriginalBytes || right.PayloadBytes != result.CompactBytes || left.Datagrams != uint64(result.Copies) || right.Datagrams != uint64(result.Copies) {
				t.Fatal("socket totals disagree with production counter")
			}
			result.PlaintextSHA = hex.EncodeToString(digest.Sum(nil))
			result.Reduction = 1 - float64(result.CompactBytes)/float64(result.OriginalBytes)
			results = append(results, result)
			t.Logf("copies per mode=%d original=%d compact=%d reduction=%.6f%%", result.Copies, result.OriginalBytes, result.CompactBytes, result.Reduction*100)
		})
	}
	data, err := json.MarshalIndent(struct {
		Scope string       `json:"scope"`
		Cases []comparison `json:"cases"`
	}{"existing route-compaction flag comparison, identical encrypted input per pair; not a new optimization or direct-mode capacity test", results}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	qqt2MatrixWrite(t, "matrix-compaction-comparison.json", data)
}

// External fixtures must come from the pinned original pending-send selector.
// Their plaintext is parsed/re-encrypted by production encoders and routed by
// production code; this does not synthesize a new retransmission algorithm.
func TestQQT2SyncOriginalNativeRetryRelay(t *testing.T) {
	path := os.Getenv("QQT2_MATRIX_RETRY_INPUT")
	if path == "" {
		t.Skip("set QQT2_MATRIX_RETRY_INPUT to native sender evidence")
	}
	var input struct {
		Cases []struct {
			Players   int    `json:"players"`
			Sender    int    `json:"sender"`
			Compact   string `json:"compact"`
			Plaintext string `json:"plaintext_retry"`
		} `json:"cases"`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	if len(input.Cases) == 0 {
		t.Fatal("native retry fixture requires non-empty cases")
	}
	type output struct {
		Players   int    `json:"players"`
		Sender    int    `json:"sender"`
		Recipient int    `json:"recipient"`
		Compact   string `json:"compact"`
		Later     string `json:"later"`
		Retry     string `json:"retry"`
	}
	var fixtures []output
	for _, c := range input.Cases {
		if c.Players != 2 && c.Players != 3 && c.Players != 4 && c.Players != 8 {
			t.Fatalf("unsupported native retry player count %d", c.Players)
		}
		if c.Sender < 1 || c.Sender > c.Players {
			t.Fatalf("native retry sender %d outside room of %d", c.Sender, c.Players)
		}
		t.Run(fmt.Sprintf("%dp_sender_%d", c.Players, c.Sender), func(t *testing.T) {
			r := qqt2NewMatrixRoom(t, c.Players)
			plain, err := hex.DecodeString(c.Plaintext)
			if err != nil {
				t.Fatal(err)
			}
			batch, err := game.ParseGameplayBatch(plain)
			if err != nil {
				t.Fatal(err)
			}
			if len(batch.Entries) != 1 || batch.Entries[0].Index != 1 {
				t.Fatal("unexpected native retry batch")
			}
			compact, err := batch.Entries[0].Package.MarshalNetworkBinary()
			if err != nil || hex.EncodeToString(compact) != c.Compact {
				t.Fatal("native retry changed compact event")
			}
			encrypted, err := game.EncodeQQTPPPGameplayBatch(batch)
			if err != nil {
				t.Fatal(err)
			}
			later, _, _ := r.packet(t, c.Sender-1, 2, 77)
			laterOut := r.relay(t, c.Sender-1, later)
			wire, _, _ := r.packet(t, c.Sender-1, 1, 77)
			packet, err := game.DecodeLegacyUDPControlPacket(wire)
			if err != nil {
				t.Fatal(err)
			}
			packet.Multicast.Data = encrypted
			packet.Header.PacketNumber = 103
			wire, err = packet.Encode()
			if err != nil {
				t.Fatal(err)
			}
			retryOut := r.relay(t, c.Sender-1, wire)
			for target := range r.players {
				if target != c.Sender-1 {
					fixtures = append(fixtures, output{c.Players, c.Sender, target + 1, c.Compact, hex.EncodeToString(laterOut[target]), hex.EncodeToString(retryOut[target])})
				}
			}
		})
	}
	data, err := json.MarshalIndent(fixtures, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	qqt2MatrixWrite(t, "matrix-native-retry-relayed.json", data)
}
