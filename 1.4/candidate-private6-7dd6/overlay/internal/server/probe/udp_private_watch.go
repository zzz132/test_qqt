package probe

import "sync/atomic"

// This helper accepts only a previously validated anonymous index. It never
// receives or stores an account, room, endpoint, payload or packet sequence.
// The caller owns the fail-closed private roster and all original decisions.
const udpPrivateWatchActorCount = 6

var udpPrivateWatchActorNames = [udpPrivateWatchActorCount]string{"A", "B", "C", "D", "E", "F"}

// Append only. The first dimension of peerCounts is sender A..F, the second
// target A..F, and the third uses precisely this 0..8 legend.
type udpPrivatePeerCounter uint8

const (
	udpPrivatePeerRequested udpPrivatePeerCounter = iota
	udpPrivatePeerResolved
	udpPrivatePeerSkipOwnerMembership
	udpPrivatePeerSkipEndpoint
	udpPrivatePeerAttempted
	udpPrivatePeerWriteCalled
	udpPrivatePeerWriteSucceeded
	udpPrivatePeerWriteFailed
	udpPrivatePeerConnectionAbsent
	udpPrivatePeerCounterCount
)

var udpPrivatePeerCounterNames = [udpPrivatePeerCounterCount]string{
	"requested", "resolved", "skip_owner_membership", "skip_endpoint", "attempted",
	"write_called", "write_succeeded", "write_failed", "connection_absent",
}

type udpPrivateWatchCounters struct {
	active atomic.Bool

	senderCounts    [udpPrivateWatchActorCount][udpRelayWatchCounterCount]atomic.Uint64
	nativeBatches   [udpPrivateWatchActorCount][udpRelayNativeStageCount]atomic.Uint64
	schemaPresence  [udpPrivateWatchActorCount][udpRelayNativeStageCount][udpRelaySchemaCount]atomic.Uint64
	schemaTruncated [udpPrivateWatchActorCount][udpRelayNativeStageCount]atomic.Uint64

	peerCounts           [udpPrivateWatchActorCount][udpPrivateWatchActorCount][udpPrivatePeerCounterCount]atomic.Uint64
	writeBatches         [udpPrivateWatchActorCount][udpPrivateWatchActorCount]atomic.Uint64
	writeSchemaPresence  [udpPrivateWatchActorCount][udpPrivateWatchActorCount][udpRelaySchemaCount]atomic.Uint64
	writeSchemaTruncated [udpPrivateWatchActorCount][udpPrivateWatchActorCount]atomic.Uint64

	// An unmapped target is never coerced to A. These fixed sender-only rows
	// contain no guessed target identity. Failed writes do not count schemas.
	unknownTargetCounts         [udpPrivateWatchActorCount][udpPrivatePeerCounterCount]atomic.Uint64
	unknownWriteBatches         [udpPrivateWatchActorCount]atomic.Uint64
	unknownWriteSchemaPresence  [udpPrivateWatchActorCount][udpRelaySchemaCount]atomic.Uint64
	unknownWriteSchemaTruncated [udpPrivateWatchActorCount]atomic.Uint64
}

func udpPrivateWatchActorValid(index int) bool {
	return index >= 0 && index < udpPrivateWatchActorCount
}

// senderAdd preserves the existing global count exactly once. Only a valid
// private sender also enters a fixed A..F row. In particular -1 is not A.
func (counters *udpRelayWatchCounters) senderAdd(index int, kind udpRelayWatchCounter, n uint64) {
	if counters == nil || kind >= udpRelayWatchCounterCount {
		return
	}
	counters.add(kind, n)
	if !udpPrivateWatchActorValid(index) {
		return
	}
	counters.private.active.Store(true)
	counters.private.senderCounts[index][kind].Add(n)
}

// senderNative retains the original three-stage, ten-schema global presence
// semantics. The private row repeats only the already-computed presence bits.
func (counters *udpRelayWatchCounters) senderNative(index int, stage udpRelayNativeStage, presence udpRelaySchemaPresence) {
	if counters == nil || stage >= udpRelayNativeStageCount {
		return
	}
	counters.native(stage, presence)
	if !udpPrivateWatchActorValid(index) {
		return
	}
	private := &counters.private
	private.active.Store(true)
	private.nativeBatches[index][stage].Add(1)
	for category := range udpRelaySchemaCount {
		if presence.mask&(1<<category) != 0 {
			private.schemaPresence[index][stage][category].Add(1)
		}
	}
	if presence.truncated {
		private.schemaTruncated[index][stage].Add(1)
	}
}

// peer records one original per-target outcome. It does not also add a legacy
// global event: callers use senderAdd for those existing global call sites.
// For WriteSucceeded the caller invokes this exactly once per written native
// batch/target, supplying its decoded presence once, not once per message.
// Successful WriteToUDP means the local API returned success, not delivery.
func (counters *udpRelayWatchCounters) peer(index, target int, kind udpPrivatePeerCounter, presence udpRelaySchemaPresence) {
	if counters == nil || !udpPrivateWatchActorValid(index) || kind >= udpPrivatePeerCounterCount {
		return
	}
	private := &counters.private
	private.active.Store(true)
	if !udpPrivateWatchActorValid(target) {
		private.unknownTargetCounts[index][kind].Add(1)
		if kind == udpPrivatePeerWriteSucceeded {
			private.unknownWriteBatches[index].Add(1)
			for category := range udpRelaySchemaCount {
				if presence.mask&(1<<category) != 0 {
					private.unknownWriteSchemaPresence[index][category].Add(1)
				}
			}
			if presence.truncated {
				private.unknownWriteSchemaTruncated[index].Add(1)
			}
		}
		return
	}
	private.peerCounts[index][target][kind].Add(1)
	if kind != udpPrivatePeerWriteSucceeded {
		return
	}
	private.writeBatches[index][target].Add(1)
	for category := range udpRelaySchemaCount {
		if presence.mask&(1<<category) != 0 {
			private.writeSchemaPresence[index][target][category].Add(1)
		}
	}
	if presence.truncated {
		private.writeSchemaTruncated[index][target].Add(1)
	}
}

// All rows remain fixed-size and cumulative for this one Server object.
// Per-field atomic loads are deliberately non-transactional. Different
// listeners repeat this shared view; their snapshots must never be added.
type udpPrivateWatchSnapshot struct {
	Scope string `json:"scope"`

	SenderCounts    [udpPrivateWatchActorCount][udpRelayWatchCounterCount]uint64                     `json:"sender_counts"`
	NativeBatches   [udpPrivateWatchActorCount][udpRelayNativeStageCount]uint64                      `json:"native_batches"`
	SchemaPresence  [udpPrivateWatchActorCount][udpRelayNativeStageCount][udpRelaySchemaCount]uint64 `json:"schema_presence"`
	SchemaTruncated [udpPrivateWatchActorCount][udpRelayNativeStageCount]uint64                      `json:"schema_truncated"`

	PeerCounts           [udpPrivateWatchActorCount][udpPrivateWatchActorCount][udpPrivatePeerCounterCount]uint64 `json:"peer_counts"`
	WriteBatches         [udpPrivateWatchActorCount][udpPrivateWatchActorCount]uint64                             `json:"write_batches"`
	WriteSchemaPresence  [udpPrivateWatchActorCount][udpPrivateWatchActorCount][udpRelaySchemaCount]uint64        `json:"write_schema_presence"`
	WriteSchemaTruncated [udpPrivateWatchActorCount][udpPrivateWatchActorCount]uint64                             `json:"write_schema_truncated"`

	UnknownTargetCounts         [udpPrivateWatchActorCount][udpPrivatePeerCounterCount]uint64 `json:"unknown_target_counts"`
	UnknownWriteBatches         [udpPrivateWatchActorCount]uint64                             `json:"unknown_write_batches"`
	UnknownWriteSchemaPresence  [udpPrivateWatchActorCount][udpRelaySchemaCount]uint64        `json:"unknown_write_schema_presence"`
	UnknownWriteSchemaTruncated [udpPrivateWatchActorCount]uint64                             `json:"unknown_write_schema_truncated"`
}

func (counters *udpRelayWatchCounters) privateSnapshot() *udpPrivateWatchSnapshot {
	if counters == nil || !counters.private.active.Load() {
		return nil
	}
	private := &counters.private
	snapshot := &udpPrivateWatchSnapshot{Scope: "server_private_six_player_cumulative"}
	for sender := range udpPrivateWatchActorCount {
		for kind := range udpRelayWatchCounterCount {
			snapshot.SenderCounts[sender][kind] = private.senderCounts[sender][kind].Load()
		}
		for stage := range udpRelayNativeStageCount {
			snapshot.NativeBatches[sender][stage] = private.nativeBatches[sender][stage].Load()
			snapshot.SchemaTruncated[sender][stage] = private.schemaTruncated[sender][stage].Load()
			for category := range udpRelaySchemaCount {
				snapshot.SchemaPresence[sender][stage][category] = private.schemaPresence[sender][stage][category].Load()
			}
		}
		for target := range udpPrivateWatchActorCount {
			for kind := range udpPrivatePeerCounterCount {
				snapshot.PeerCounts[sender][target][kind] = private.peerCounts[sender][target][kind].Load()
			}
			snapshot.WriteBatches[sender][target] = private.writeBatches[sender][target].Load()
			snapshot.WriteSchemaTruncated[sender][target] = private.writeSchemaTruncated[sender][target].Load()
			for category := range udpRelaySchemaCount {
				snapshot.WriteSchemaPresence[sender][target][category] = private.writeSchemaPresence[sender][target][category].Load()
			}
		}
		for kind := range udpPrivatePeerCounterCount {
			snapshot.UnknownTargetCounts[sender][kind] = private.unknownTargetCounts[sender][kind].Load()
		}
		snapshot.UnknownWriteBatches[sender] = private.unknownWriteBatches[sender].Load()
		snapshot.UnknownWriteSchemaTruncated[sender] = private.unknownWriteSchemaTruncated[sender].Load()
		for category := range udpRelaySchemaCount {
			snapshot.UnknownWriteSchemaPresence[sender][category] = private.unknownWriteSchemaPresence[sender][category].Load()
		}
	}
	return snapshot
}
