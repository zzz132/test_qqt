package probe

import (
	"sort"
	"sync"
	"time"

	"qqtang/internal/protocol/game"
)

const (
	roomPeerInputObservationAccounts = 16384
	roomPeerInputObservationTop      = 20
)

const (
	roomPeerInputUninspected = iota
	roomPeerInputOpaque
	roomPeerInputDecoded
)

// A sample describes one authenticated physical upload, not unique input or
// player actions. Classification reuses the handler's decode result. In
// particular, an opaque payload is NOT identified as an ACK or a bad packet.
type roomPeerInputSample struct {
	uin                                           uint32
	size                                          int
	class                                         int
	messages, moveTags                            uint64
	budgetRejected, relayAttempted, outerRepeated bool
}

func (sample *roomPeerInputSample) decoded(batch game.GameplayBatch, ready bool) {
	sample.class = roomPeerInputOpaque
	if !ready {
		return
	}
	sample.class = roomPeerInputDecoded
	for _, entry := range batch.Entries {
		for _, message := range entry.Package.Messages {
			sample.messages++
			if message.DataID == uint32(game.PlayerMoveSchema) {
				sample.moveTags++
			}
		}
	}
}

type roomPeerInputCounts struct {
	Packets            uint64    `json:"physical_packets"`
	Bytes              uint64    `json:"udp_payload_bytes"`
	SizeBuckets        [6]uint64 `json:"size_buckets_le_64_128_256_512_1024_over"`
	DecodedPackets     uint64    `json:"decoded_gameplay_packets"`
	DecodedBytes       uint64    `json:"decoded_gameplay_bytes"`
	OpaquePackets      uint64    `json:"opaque_packets"`
	OpaqueBytes        uint64    `json:"opaque_bytes"`
	UninspectedPackets uint64    `json:"uninspected_packets"`
	UninspectedBytes   uint64    `json:"uninspected_bytes"`
	DecodedMessages    uint64    `json:"decoded_messages_including_retransmissions"`
	MoveTags           uint64    `json:"player_move_tagged_messages"`
	OtherTags          uint64    `json:"other_tagged_messages"`
	RelayAttempts      uint64    `json:"relay_attempted_packets"`
	BudgetRejected     uint64    `json:"budget_rejected_packets"`
	ValidationRejected uint64    `json:"validation_rejected_packets"`
	OuterRepeats       uint64    `json:"repeated_outer_sequences_at_normalization"`
}

func (counts *roomPeerInputCounts) add(sample roomPeerInputSample) {
	counts.Packets++
	counts.Bytes += uint64(sample.size)
	counts.SizeBuckets[trafficSizeBucket(uint64(sample.size))]++
	switch sample.class {
	case roomPeerInputDecoded:
		counts.DecodedPackets++
		counts.DecodedBytes += uint64(sample.size)
		counts.DecodedMessages += sample.messages
		counts.MoveTags += sample.moveTags
		counts.OtherTags += sample.messages - sample.moveTags
	case roomPeerInputOpaque:
		counts.OpaquePackets++
		counts.OpaqueBytes += uint64(sample.size)
	default:
		counts.UninspectedPackets++
		counts.UninspectedBytes += uint64(sample.size)
	}
	if sample.relayAttempted {
		counts.RelayAttempts++
	} else if sample.budgetRejected {
		counts.BudgetRejected++
	} else {
		counts.ValidationRejected++
	}
	if sample.outerRepeated {
		counts.OuterRepeats++
	}
}

type roomPeerInputAccountReport struct {
	UIN uint32 `json:"uin"`
	roomPeerInputCounts
}

type roomPeerInputObservationReport struct {
	Start               time.Time                    `json:"start_utc"`
	End                 time.Time                    `json:"end_utc"`
	WindowMS            int64                        `json:"window_ms"`
	Totals              roomPeerInputCounts          `json:"totals"`
	TrackedAccounts     int                          `json:"tracked_accounts"`
	UnattributedPackets uint64                       `json:"unattributed_packets_due_to_table_bound"`
	TopAccounts         []roomPeerInputAccountReport `json:"top_accounts"`
	Coverage            string                       `json:"coverage"`
}

// One bounded table shared by all listeners, rooms and reconnects. Reporting
// swaps it out before sorting; no log, decrypt, sort or network I/O per input.
// Windows measure handler completions, not NIC arrival/calendar-minute quota.
type roomPeerInputObservation struct {
	mu           sync.Mutex
	start        time.Time
	totals       roomPeerInputCounts
	accounts     map[uint32]*roomPeerInputCounts
	unattributed uint64
}

func (observation *roomPeerInputObservation) record(sample roomPeerInputSample, now time.Time) {
	if sample.uin == 0 || sample.size < 0 {
		return
	}
	observation.mu.Lock()
	defer observation.mu.Unlock()
	if observation.start.IsZero() {
		observation.start = now
	}
	observation.totals.add(sample)
	account := observation.accounts[sample.uin]
	if account == nil {
		if len(observation.accounts) >= roomPeerInputObservationAccounts {
			observation.unattributed++
			return // Retain global totals and expose incomplete account ranking.
		}
		if observation.accounts == nil {
			observation.accounts = make(map[uint32]*roomPeerInputCounts)
		}
		account = &roomPeerInputCounts{}
		observation.accounts[sample.uin] = account
	}
	account.add(sample)
}

func (observation *roomPeerInputObservation) take(now time.Time) (roomPeerInputObservationReport, bool) {
	observation.mu.Lock()
	if observation.start.IsZero() || now.Sub(observation.start) < time.Minute {
		observation.mu.Unlock()
		return roomPeerInputObservationReport{}, false
	}
	report := roomPeerInputObservationReport{
		Start: observation.start.UTC(), End: now.UTC(), WindowMS: now.Sub(observation.start).Milliseconds(),
		Totals: observation.totals, TrackedAccounts: len(observation.accounts), UnattributedPackets: observation.unattributed,
		Coverage: "authenticated Type2 after current session, room, exact UDP endpoint and target resolution; completion windows, not UTC quota minutes or NIC arrival; includes later rejections; excludes missing-target inputs, Type1/3, separate controls and TCP; opaque includes unknown ACK/retry forms; decoded schema tags/repeated outer sequence are not unique actions, retransmission truth or cheat proof; relay attempts are not delivery receipts; totals include top accounts; unflushed tail/process exit may be missing",
	}
	accounts := observation.accounts
	observation.start = now
	observation.totals, observation.accounts, observation.unattributed = roomPeerInputCounts{}, nil, 0
	observation.mu.Unlock()
	if report.Totals.Packets == 0 {
		return roomPeerInputObservationReport{}, false
	}
	for uin, counts := range accounts {
		report.TopAccounts = append(report.TopAccounts, roomPeerInputAccountReport{UIN: uin, roomPeerInputCounts: *counts})
	}
	sort.Slice(report.TopAccounts, func(i, j int) bool {
		a, b := report.TopAccounts[i], report.TopAccounts[j]
		if a.Packets == b.Packets {
			return a.UIN < b.UIN
		}
		return a.Packets > b.Packets
	})
	if len(report.TopAccounts) > roomPeerInputObservationTop {
		report.TopAccounts = report.TopAccounts[:roomPeerInputObservationTop:roomPeerInputObservationTop]
	}
	return report, true
}

func (server *Server) flushRoomPeerInputObservation(now time.Time) {
	if !server.config.EnableRoomPeerInputObservation {
		return
	}
	if report, ok := server.roomPeerInputObservation.take(now); ok {
		server.log(logEvent{Level: "info", Event: "room_peer_input_observation", AggregateScope: "server", Network: "udp", RoomPeerInput: &report})
	}
}
