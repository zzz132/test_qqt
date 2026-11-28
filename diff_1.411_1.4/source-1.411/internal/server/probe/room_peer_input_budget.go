package probe

import (
	"fmt"
	"sync"
	"time"
)

const roomPeerInputBudgetMaxAccounts = 16384

// One entry per authenticated UIN, shared by listeners, rooms and reconnects.
// No raw source address or unauthenticated claimed identity enters this table.
// Calendar minutes deliberately match the sampling/ranking contract; this is
// not a per-second cap or a rolling-window cap across a minute boundary.
type roomPeerInputMinuteBudget struct {
	mu          sync.Mutex
	initialized bool
	minute      int64
	counts      map[uint32]uint64
}

func (budget *roomPeerInputMinuteBudget) record(uin uint32, limit uint64, now time.Time) (count uint64, allowed, tableFull bool) {
	if limit == 0 {
		return 0, true, false
	}
	if uin == 0 {
		return 0, false, false
	}
	minute := now.Unix() / 60
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if !budget.initialized || minute > budget.minute {
		// Do not reset on clock rollback: moving a clock or changing a room
		// must not grant another quota for a minute already accounted for.
		clear(budget.counts)
		budget.minute, budget.initialized = minute, true
	}
	if budget.counts == nil {
		budget.counts = make(map[uint32]uint64)
	}
	count, exists := budget.counts[uin]
	if !exists && len(budget.counts) >= roomPeerInputBudgetMaxAccounts {
		// Never evict an active identity and let it obtain a fresh quota.
		return 0, false, true
	}
	if count != ^uint64(0) {
		count++
	}
	budget.counts[uin] = count
	return count, count <= limit, false
}

// Call only after current-session, room membership and exact observed UDP
// endpoint validation. Charge one upload, not one copy per recipient. The gate
// precedes native decoding/sequence allocation, forwarding and accounting.
func (server *Server) allowRoomPeerInputPacket(uin uint32, roomID uint16, size int, now time.Time) bool {
	limit := server.config.RoomPeerInputPacketsPerMinute
	count, allowed, full := server.roomPeerInputBudget.record(uin, limit, now)
	if allowed {
		return true
	}
	result := fmt.Sprintf("minute_limit_%d_observed_%d", limit, count)
	if full {
		result = "minute_account_table_full"
	}
	event := "room_peer_udp_input_limit_rejected"
	if server.config.RoomPeerInputLimitObserveOnly || server.config.EnableGameplayCompatibilityMode {
		event = "room_peer_udp_input_limit_observed"
	}
	server.recordRoomPeerUDPRejection(roomPeerUDPRejectInputBudget, logEvent{
		Level: "warn", Event: event, AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(roomID),
		MessageLength: size, Result: result, Network: "udp",
	})
	// Rate alone is never a cheat verdict, disconnect, ban or account mutation.
	return server.config.RoomPeerInputLimitObserveOnly || server.config.EnableGameplayCompatibilityMode
}
