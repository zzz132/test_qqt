package probe

import (
	"strings"
	"sync"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
)

func fillSettlementGates(server *Server, fill func(index int) *roomSettlementGate) {
	server.settlementMu.Lock()
	defer server.settlementMu.Unlock()
	server.settlementGates = make(map[uint32]*roomSettlementGate, roomSettlementGateLimit)
	for index := 0; index < roomSettlementGateLimit; index++ {
		server.settlementGates[uint32(500000+index)] = fill(index)
	}
}

func TestRoomSettlementCapacityRefusesRealStartWithoutChangingRoom(t *testing.T) {
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID = 900001
	owner.CurrentStageGameID = 900001
	fillSettlementGates(server, func(int) *roomSettlementGate {
		return &roomSettlementGate{state: roomstate.MatchSettlementClaimed, roomID: 1, owner: "held"}
	})
	before, _ := server.worldState().Room(owner.RoomID)
	err := server.startSessionRoomMatch(owner)
	if err == nil || !strings.Contains(err.Error(), "capacity") {
		t.Fatalf("real start did not fail on settlement capacity: %v", err)
	}
	after, _ := server.worldState().Room(owner.RoomID)
	if snapshot := after.Snapshot(); snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 {
		t.Fatalf("capacity refusal changed the room: %+v", snapshot)
	}
	if before != after {
		t.Fatal("capacity refusal replaced the room object")
	}
	if server.settlementGate(900001) != nil {
		t.Fatal("capacity refusal left a Reserved record")
	}
}

func TestRoomSettlementPruneKeepsClaimedAndDoesNotWaitForWriter(t *testing.T) {
	server, _, _ := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	candidate := &roomSettlementGate{state: roomstate.MatchSettlementPending, roomID: 999}
	server.settlementMu.Lock()
	server.settlementGates = make(map[uint32]*roomSettlementGate, roomSettlementGateLimit)
	for index := 0; index < roomSettlementGateLimit-1; index++ {
		server.settlementGates[uint32(600000+index)] = &roomSettlementGate{state: roomstate.MatchSettlementClaimed, roomID: 1, owner: "held"}
	}
	server.settlementGates[777777] = candidate
	locked := make(chan struct{})
	var lockOnce sync.Once
	server.settlementPruneHook = func(gameID uint32) {
		if gameID != 777777 {
			return
		}
		candidate.mu.Lock() // A writer is inside its transaction.
		candidate.state = roomstate.MatchSettlementClaimed
		candidate.owner = "writer"
		lockOnce.Do(func() { close(locked) })
	}
	server.settlementMu.Unlock()
	done := make(chan error, 1)
	go func() { done <- server.reserveRoomSettlementGate(1, 900002) }()
	select {
	case <-locked:
	case <-time.After(5 * time.Second):
		t.Fatal("prune never reached the candidate gate")
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "capacity") {
			t.Fatalf("reserve with a held writer did not fail closed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reserve blocked on a gate writer inside its database transaction")
	}
	candidate.mu.Unlock()
	server.settlementPruneHook = nil
	server.settlementMu.Lock()
	kept := server.settlementGates[777777] == candidate
	server.settlementMu.Unlock()
	if !kept || candidate.state != roomstate.MatchSettlementClaimed {
		t.Fatal("prune evicted or downgraded a claimed writer")
	}
	// A terminal record is reclaimable and lets a new real reservation in.
	candidate.mu.Lock()
	candidate.state = roomstate.MatchSettlementAbandoned
	candidate.mu.Unlock()
	if err := server.reserveRoomSettlementGate(1, 900003); err != nil {
		t.Fatalf("terminal gate was not reclaimed: %v", err)
	}
	server.discardRoomSettlementGate(900003)
}
