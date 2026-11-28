package probe

import (
	"sync/atomic"

	"qqtang/internal/protocol/game"
)

// Fixed indices are part of diagnostic sample version 2. They describe only
// original call-site outcomes, never accounts, rooms, payloads or delivery.
type udpRelayWatchCounter uint8

const (
	udpRelayMulticastEntered udpRelayWatchCounter = iota
	udpRelaySenderRejected
	udpRelayTargetsResolveRejected
	udpRelayNoCurrentTarget // subset of targets_resolve_rejected
	udpRelaySenderChanged
	udpRelayInputBudgetRejected
	udpRelaySequenceAnchorRejected
	udpRelayEnvelopeRejected
	udpRelayNativeActorRejected
	udpRelayWaitingRoomRejected
	udpRelayRewriteRejected
	udpRelayEncodeRejected
	udpRelayBeforeCall
	udpRelayFunctionEntered
	udpRelayTargetCandidates
	udpRelayTargetAttempts
	udpRelayWriteCalls
	udpRelayWriteSucceeded
	udpRelayWriteFailed
	udpRelayTargetConnectionAbsent
	udpRelayWatchCounterCount
)

var udpRelayWatchCounterNames = [udpRelayWatchCounterCount]string{
	"multicast_entered", "sender_rejected", "targets_resolve_rejected", "no_current_target",
	"sender_changed", "input_budget_rejected", "sequence_anchor_rejected", "gameplay_envelope_rejected",
	"native_actor_rejected", "waitingroom_rejected", "rewrite_rejected", "encode_rejected",
	"before_relay_call", "relay_function_entered", "target_candidates", "target_attempts",
	"write_calls", "write_succeeded", "write_failed", "target_connection_absent",
}

type udpRelayNativeStage uint8

const (
	udpRelayNativeSeen udpRelayNativeStage = iota
	udpRelayNativeRejected
	udpRelayNativePassed
	udpRelayNativeStageCount
)

const (
	udpRelaySchemaMove = iota
	udpRelaySchemaBombPlace
	udpRelaySchemaBombExplode
	udpRelaySchemaPlayerHit
	udpRelaySchemaPlayerDie
	udpRelaySchemaPickupRequest
	udpRelaySchemaPickupNotify
	udpRelaySchemaNPCSkill
	udpRelaySchemaOther
	udpRelaySchemaPlayerExploded // append only; existing indices remain stable
	udpRelaySchemaCount
	udpRelaySchemaScanLimit = 64
)

var udpRelaySchemaNames = [udpRelaySchemaCount]string{
	"move", "bomb_place", "bomb_explode", "player_hit", "player_die",
	"pickup_req", "pickup_notify", "npc_skill", "other", "player_exploded",
}

type udpRelayWatchCounters struct {
	counts          [udpRelayWatchCounterCount]atomic.Uint64
	nativeBatches   [udpRelayNativeStageCount]atomic.Uint64
	schemaPresence  [udpRelayNativeStageCount][udpRelaySchemaCount]atomic.Uint64
	schemaTruncated [udpRelayNativeStageCount]atomic.Uint64
	private         udpPrivateWatchCounters
}

// Installed only after an opt-in observer has opened its validated local file.
// A Server retains this one object until shutdown; all listeners share it.
// No Server or authentication function is needed to test this pure CAS helper.
func installUDPRelayWatchCounters(slot *atomic.Pointer[udpRelayWatchCounters]) *udpRelayWatchCounters {
	if counters := slot.Load(); counters != nil {
		return counters
	}
	candidate := new(udpRelayWatchCounters)
	if slot.CompareAndSwap(nil, candidate) {
		return candidate
	}
	return slot.Load()
}

func (counters *udpRelayWatchCounters) add(kind udpRelayWatchCounter, count uint64) {
	counters.counts[kind].Add(count)
}

type udpRelaySchemaPresence struct {
	mask      uint16
	truncated bool
}

// Look only at the already-decoded DataID field. At most 64 message structs
// and 64 outer entries are visited, including an empty-entry adversarial case.
// Presence is once per category/batch, not a count of messages or actors.
func udpRelayDecodedSchemaPresence(batch game.GameplayBatch) udpRelaySchemaPresence {
	var presence udpRelaySchemaPresence
	visited := 0
	for entryIndex := 0; entryIndex < len(batch.Entries); entryIndex++ {
		if entryIndex >= udpRelaySchemaScanLimit {
			presence.truncated = true
			return presence
		}
		messages := batch.Entries[entryIndex].Package.Messages
		for messageIndex := range messages {
			if visited >= udpRelaySchemaScanLimit {
				presence.truncated = true
				return presence
			}
			visited++
			category := udpRelaySchemaOther
			switch messages[messageIndex].DataID {
			case uint32(game.PlayerMoveSchema):
				category = udpRelaySchemaMove
			case uint32(game.PlayerUseBomb), uint32(game.NotifyPlayerUseBomb):
				category = udpRelaySchemaBombPlace
			case uint32(game.NotifyBombExplode):
				category = udpRelaySchemaBombExplode
			case uint32(game.PlayerBeHarmed):
				category = udpRelaySchemaPlayerHit
			case uint32(game.NotifyPlayerDieEvent), uint32(game.NotifyPlayerKilled):
				category = udpRelaySchemaPlayerDie
			case uint32(game.RequestGetItem):
				category = udpRelaySchemaPickupRequest
			case uint32(game.NotifyPlayerGetItem):
				category = udpRelaySchemaPickupNotify
			case uint32(game.NotifyNPCUseSkill):
				category = udpRelaySchemaNPCSkill
			case uint32(0x0FA5), uint32(0x0FA6):
				category = udpRelaySchemaPlayerExploded
			}
			presence.mask |= 1 << category
		}
	}
	return presence
}

func (counters *udpRelayWatchCounters) native(stage udpRelayNativeStage, presence udpRelaySchemaPresence) {
	counters.nativeBatches[stage].Add(1)
	for category := range udpRelaySchemaCount {
		if presence.mask&(1<<category) != 0 {
			counters.schemaPresence[stage][category].Add(1)
		}
	}
	if presence.truncated {
		counters.schemaTruncated[stage].Add(1)
	}
}

// Fixed arrays keep each sample bounded without repeating long labels. Their
// index legends live in README.md. Fields are separate atomic loads, so this
// is not a transactional snapshot and no cross-field conservation is implied.
type udpRelayWatchSnapshot struct {
	PrivateSixPlayerCumulative *udpPrivateWatchSnapshot                              `json:"private_six_player_cumulative,omitempty"`
	Scope                      string                                                `json:"scope"`
	Counts                     [udpRelayWatchCounterCount]uint64                     `json:"counts"`
	NativeBatches              [udpRelayNativeStageCount]uint64                      `json:"native_batches"`
	SchemaPresence             [udpRelayNativeStageCount][udpRelaySchemaCount]uint64 `json:"schema_presence"`
	SchemaTruncated            [udpRelayNativeStageCount]uint64                      `json:"schema_truncated"`
}

func (counters *udpRelayWatchCounters) snapshot() udpRelayWatchSnapshot {
	snapshot := udpRelayWatchSnapshot{Scope: "server_global_cumulative"}
	for index := range udpRelayWatchCounterCount {
		snapshot.Counts[index] = counters.counts[index].Load()
	}
	for stage := range udpRelayNativeStageCount {
		snapshot.NativeBatches[stage] = counters.nativeBatches[stage].Load()
		snapshot.SchemaTruncated[stage] = counters.schemaTruncated[stage].Load()
		for category := range udpRelaySchemaCount {
			snapshot.SchemaPresence[stage][category] = counters.schemaPresence[stage][category].Load()
		}
	}
	snapshot.PrivateSixPlayerCumulative = counters.privateSnapshot()
	return snapshot
}
