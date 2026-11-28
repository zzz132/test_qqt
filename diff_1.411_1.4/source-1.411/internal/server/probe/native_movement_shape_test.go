package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"qqtang/internal/protocol/game"
)

// Independent QQ堂2 tests. Handler/helper coverage is not native scene proof.
func qqt1MovementShapeBody(n int) []byte {
	b := make([]byte, 7+22*n)
	binary.BigEndian.PutUint16(b, 2)
	b[2] = byte(n)
	return b
}

// Reuse the existing real UDP fanout/retry/sequence assertions with movement
// shapes too. That fixture has an active adventure after a stage transition,
// authenticated sender/recipient registration and an independent peer socket.
func qqt1MovementShapeNativeCases() []qqt2SafetyCase {
	message := func(schema uint32, body []byte) game.BattleMessageData {
		return game.BattleMessageData{DataID: schema, Sequence: 5, Time: 1000, GameTime: 1000, Data: body}
	}
	cases := []qqt2SafetyCase{
		{"movement_empty_arrays", 2, message(0x0FA2, qqt1MovementShapeBody(0)), true},
		{"movement_max_arrays", 1, message(0x0FA2, qqt1MovementShapeBody(16)), true},
		{"movement_truncated", 2, message(0x0FA2, []byte{0, 2}), false},
		{"movement_missing_parallel_array", 1, message(0x0FA2, qqt1MovementShapeBody(1)[:27]), false},
		{"movement_count_17", 2, message(0x0FA2, qqt1MovementShapeBody(17)), false},
		{"movement_trailing_byte", 1, message(0x0FA2, append(qqt1MovementShapeBody(0), 1)), false},
		{"movement_high_dword_opaque", 2, message(0x10000|0x0FA2, []byte{1}), true},
	}
	for _, schema := range []uint32{0x0FB4, 0x139C} {
		cases = append(cases,
			qqt2SafetyCase{fmt.Sprintf("move_bomb_%x_shape_only", schema), 2, message(schema, make([]byte, 20)), true},
			qqt2SafetyCase{fmt.Sprintf("move_bomb_%x_short", schema), 1, message(schema, make([]byte, 19)), false},
			qqt2SafetyCase{fmt.Sprintf("move_bomb_%x_extra", schema), 2, message(schema, make([]byte, 21)), false},
		)
	}
	return cases
}

func TestQQT1MovementShapeParserContract(t *testing.T) {
	for _, n := range []int{0, 1, 16, 17, 255} {
		for _, delta := range []int{-1, 0, 1} {
			t.Run(fmt.Sprintf("count_%d_delta_%d", n, delta), func(t *testing.T) {
				b := make([]byte, 7+22*n+delta)
				b[2] = byte(n)
				before := bytes.Clone(b)
				_, err := game.ParsePlayerMove(b)
				shape := validateNativeMovementShape(0x0FA2, b)
				if (err == nil) != (shape == nil) {
					t.Fatalf("movement contract differs: parser=%v shape=%v", err, shape)
				}
				if !bytes.Equal(before, b) {
					t.Fatal("shape changed input")
				}
			})
		}
	}
	for size := 0; size < 7; size++ {
		if validateNativeMovementShape(0x0FA2, make([]byte, size)) == nil {
			t.Fatal("short movement accepted")
		}
	}
	for _, schema := range []uint32{0x0FB4, 0x139C} {
		for _, size := range []int{0, 19, 20, 21} {
			if (validateNativeMovementShape(schema, make([]byte, size)) == nil) != (size == 20) {
				t.Fatal("kick size contract")
			}
		}
	}
	// Shape deliberately does not claim zero owner/invalid coordinates are true.
	if _, err := game.ParseMoveBombEvent(game.GameEvent{Schema: 0x0FB4, Body: make([]byte, 20)}); err == nil {
		t.Fatal("control no longer distinguishes semantic parser from shape")
	}
}

func TestQQT1MovementShapeFastBoundary(t *testing.T) {
	for _, tc := range []struct {
		name  string
		id    uint32
		body  []byte
		allow bool
	}{
		{"valid_empty_move", 0x0FA2, qqt1MovementShapeBody(0), true},
		{"valid_max_move", 0x0FA2, qqt1MovementShapeBody(16), true},
		{"short_move", 0x0FA2, []byte{0, 2}, false},
		{"count_overflow", 0x0FA2, qqt1MovementShapeBody(17), false},
		{"short_kick", 0x0FB4, make([]byte, 19), false},
		{"long_notify_kick", 0x139C, make([]byte, 21), false},
		{"high_dword", 0x10000 + 0x0FA2, []byte{1}, true},
		{"unknown_neighbor", 0x139D, []byte{1}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := game.GameplayDataPackage{PlayerID: 2, GameID: 77, Messages: []game.BattleMessageData{{DataID: tc.id, Data: tc.body}}}
			err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{p}, 2, 77, nil, nil)
			if (err == nil) != tc.allow {
				t.Fatalf("J_FAST_SHAPE_BOUNDARY: allow=%t error=%v", tc.allow, err)
			}
		})
	}
}

func TestQQT1MovementShapeRelayPreflight(t *testing.T) {
	good := game.GameplayBatchEntry{Package: game.GameplayDataPackage{PlayerID: 2, GameID: 77, Messages: []game.BattleMessageData{{DataID: 0x0FA2, Data: qqt1MovementShapeBody(0)}}}}
	bad := game.GameplayBatchEntry{Package: game.GameplayDataPackage{PlayerID: 2, GameID: 77, Messages: []game.BattleMessageData{{DataID: 0x0FA2, Data: []byte{0, 2}}}}}
	server := &Server{}
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprintf("reverse_%t", reverse), func(t *testing.T) {
			entries := []game.GameplayBatchEntry{good, bad}
			if reverse {
				entries = []game.GameplayBatchEntry{bad, good}
			}
			if err := server.validateNativeActorRelayBatch(game.GameplayBatch{GameID: 77, Entries: entries}, 2, 7, 77); err == nil {
				t.Fatal("J_RELAY_SHAPE_BOUNDARY: uncovered mixed batch escaped preflight")
			}
		})
	}
	if err := server.validateNativeActorRelayBatch(game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{good}}, 2, 7, 77); err != nil {
		t.Fatal("valid shape control", err)
	}
}

func TestQQT1MovementShapeTCPBeforeACK(t *testing.T) {
	for _, schema := range []uint16{0x0FA2, 0x0FB4, 0x139C} {
		t.Run(fmt.Sprintf("schema_%04x", schema), func(t *testing.T) {
			server, host, _ := newRoomPeerUDPTestServer(t)
			bad := sendReliableBossRuleEvent(t, server, host, 1, schema, []byte{1})
			if !bad.handled || len(bad.response) != 0 || bad.afterResponse != nil || len(bad.followUp) != 0 {
				t.Fatal("J_TCP_SHAPE_BOUNDARY: malformed native mirror produced ACK or follow-up")
			}
			body := make([]byte, 20)
			if schema == 0x0FA2 {
				body = qqt1MovementShapeBody(0)
			}
			good := sendReliableBossRuleEvent(t, server, host, 2, schema, body)
			if !good.handled || len(good.response) == 0 || good.afterResponse != nil || len(good.followUp) != 0 {
				t.Fatalf("valid native mirror lost ACK or gained duplicate scene: %+v", good)
			}
		})
	}
}

func TestQQT1MovementShapeTCPHighDWORD(t *testing.T) {
	payload, err := game.MarshalGameEventPayload(123, 1, 0x0FA2, qqt1MovementShapeBody(0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = game.ParseGameEventPayload(payload); err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint32(payload[10:14], 0x10000+0x0FA2)
	if _, err = game.ParseGameEventPayload(payload); err == nil {
		t.Fatal("full DWORD narrowed before validation")
	}
}

func TestQQT1MovementShapeTCPLogBound(t *testing.T) {
	server, host, _ := newRoomPeerUDPTestServer(t)
	var log bytes.Buffer
	server.logWriter = &log
	for i := range 1000 {
		r := sendReliableBossRuleEvent(t, server, host, uint32(i+1), 0x0FA2, []byte{0, 2})
		if len(r.response) != 0 {
			t.Fatal("J_TCP_SHAPE_LOG: invalid request ACKed")
		}
	}
	if n := bytes.Count(log.Bytes(), []byte("\n")); n != 1 || !bytes.Contains(log.Bytes(), []byte("match_input_rejected_summary")) {
		t.Fatalf("rejection log budget: records=%d", n)
	}
}
