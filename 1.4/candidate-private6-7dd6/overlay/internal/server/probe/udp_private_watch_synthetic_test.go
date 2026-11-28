package probe

import (
	"bytes"
	"encoding/json"
	"math"
	"sync"
	"testing"
)

// Pure local atomic/array accounting and JSON serialization only. These tests
// construct no protocol values and execute no Server, roster, session, socket,
// database, native code, replay, recovery or file-observer function.
func TestUDPPrivateWatchSyntheticInvalidIndicesAndStableLegends(t *testing.T) {
	if udpRelayWatchCounterCount != 20 || udpRelaySchemaCount != 10 || udpPrivateWatchActorCount != 6 || udpPrivatePeerCounterCount != 9 {
		t.Fatal("existing diagnostic dimensions or private fixed dimensions changed")
	}
	wantActors := [6]string{"A", "B", "C", "D", "E", "F"}
	wantKinds := [9]string{"requested", "resolved", "skip_owner_membership", "skip_endpoint", "attempted", "write_called", "write_succeeded", "write_failed", "connection_absent"}
	if udpPrivateWatchActorNames != wantActors || udpPrivatePeerCounterNames != wantKinds {
		t.Fatal("private index legend changed")
	}
	wantGlobal := [20]string{
		"multicast_entered", "sender_rejected", "targets_resolve_rejected", "no_current_target",
		"sender_changed", "input_budget_rejected", "sequence_anchor_rejected", "gameplay_envelope_rejected",
		"native_actor_rejected", "waitingroom_rejected", "rewrite_rejected", "encode_rejected",
		"before_relay_call", "relay_function_entered", "target_candidates", "target_attempts",
		"write_calls", "write_succeeded", "write_failed", "target_connection_absent",
	}
	wantSchema := [10]string{"move", "bomb_place", "bomb_explode", "player_hit", "player_die", "pickup_req", "pickup_notify", "npc_skill", "other", "player_exploded"}
	if udpRelayWatchCounterNames != wantGlobal || udpRelaySchemaNames != wantSchema ||
		udpRelayNativeSeen != 0 || udpRelayNativeRejected != 1 || udpRelayNativePassed != 2 ||
		udpRelaySchemaPlayerExploded != 9 {
		t.Fatal("legacy global/native/schema index meanings changed")
	}
	var counters udpRelayWatchCounters
	presence := udpRelaySchemaPresence{mask: 1 << udpRelaySchemaMove, truncated: true}
	for _, index := range []int{-9, -1, 6, 99} {
		counters.senderAdd(index, udpRelayMulticastEntered, 2)
		counters.senderNative(index, udpRelayNativeSeen, presence)
		counters.peer(index, 0, udpPrivatePeerWriteSucceeded, presence)
	}
	if counters.privateSnapshot() != nil || counters.counts[udpRelayMulticastEntered].Load() != 8 ||
		counters.nativeBatches[udpRelayNativeSeen].Load() != 4 ||
		counters.schemaPresence[udpRelayNativeSeen][udpRelaySchemaMove].Load() != 4 ||
		counters.schemaTruncated[udpRelayNativeSeen].Load() != 4 {
		t.Fatal("invalid sender failed to preserve only original global accounting")
	}
	counters.senderAdd(0, udpRelayWatchCounter(255), 5)
	counters.senderNative(0, udpRelayNativeStage(255), presence)
	counters.peer(0, 0, udpPrivatePeerCounter(255), presence)
	if counters.privateSnapshot() != nil {
		t.Fatal("invalid enum activated a private row")
	}
	counters.senderAdd(5, udpRelayWriteCalls, 7)
	snapshot := counters.snapshot()
	private := snapshot.PrivateSixPlayerCumulative
	if private == nil || private.Scope != "server_private_six_player_cumulative" ||
		private.SenderCounts[5][udpRelayWriteCalls] != 7 || private.SenderCounts[0][udpRelayWriteCalls] != 0 ||
		snapshot.Scope != "server_global_cumulative" || snapshot.Counts[udpRelayWriteCalls] != 7 {
		t.Fatal("private F sender was mixed into A or original scope changed")
	}
	var nilCounters *udpRelayWatchCounters
	nilCounters.senderAdd(0, udpRelayWriteCalls, 1)
	nilCounters.senderNative(0, udpRelayNativeSeen, presence)
	nilCounters.peer(0, 0, udpPrivatePeerRequested, presence)
	if nilCounters.privateSnapshot() != nil {
		t.Fatal("nil counters produced a private snapshot")
	}
}

func TestUDPPrivateWatchSyntheticSenderNativePresence(t *testing.T) {
	var counters udpRelayWatchCounters
	// Unsupported presence bits must not grow the fixed ten-schema table.
	presence := udpRelaySchemaPresence{mask: (1 << udpRelaySchemaCount) - 1 | 1<<15, truncated: true}
	for sender := range udpPrivateWatchActorCount {
		for kind := range udpRelayWatchCounterCount {
			counters.senderAdd(sender, udpRelayWatchCounter(kind), uint64(sender+1))
		}
		for stage := range udpRelayNativeStageCount {
			counters.senderNative(sender, udpRelayNativeStage(stage), presence)
		}
	}
	snapshot := counters.snapshot()
	private := snapshot.PrivateSixPlayerCumulative
	for kind := range udpRelayWatchCounterCount {
		if snapshot.Counts[kind] != 21 {
			t.Fatal("senderAdd duplicated or omitted original global count")
		}
		for sender := range udpPrivateWatchActorCount {
			if private.SenderCounts[sender][kind] != uint64(sender+1) {
				t.Fatal("sender fixed row lost an event")
			}
		}
	}
	for stage := range udpRelayNativeStageCount {
		if snapshot.NativeBatches[stage] != 6 || snapshot.SchemaTruncated[stage] != 6 {
			t.Fatal("legacy native stage semantics changed")
		}
		for category := range udpRelaySchemaCount {
			if snapshot.SchemaPresence[stage][category] != 6 {
				t.Fatal("legacy schema presence not once per batch")
			}
		}
		for sender := range udpPrivateWatchActorCount {
			if private.NativeBatches[sender][stage] != 1 || private.SchemaTruncated[sender][stage] != 1 {
				t.Fatal("private native stage mapped incorrectly")
			}
			for category := range udpRelaySchemaCount {
				if private.SchemaPresence[sender][stage][category] != 1 {
					t.Fatal("private schema presence not once per batch")
				}
			}
		}
	}
}

func TestUDPPrivateWatchSyntheticPeerMatrixAndUnknownTarget(t *testing.T) {
	var counters udpRelayWatchCounters
	presence := udpRelaySchemaPresence{mask: 1<<udpRelaySchemaMove | 1<<udpRelaySchemaPickupNotify, truncated: true}
	for sender := range udpPrivateWatchActorCount {
		for target := range udpPrivateWatchActorCount {
			for kind := range udpPrivatePeerCounterCount {
				counters.peer(sender, target, udpPrivatePeerCounter(kind), presence)
			}
		}
		for _, target := range []int{-1, 6, 99} {
			for kind := range udpPrivatePeerCounterCount {
				counters.peer(sender, target, udpPrivatePeerCounter(kind), presence)
			}
		}
	}
	snapshot := counters.snapshot()
	private := snapshot.PrivateSixPlayerCumulative
	for kind := range udpRelayWatchCounterCount {
		if snapshot.Counts[kind] != 0 {
			t.Fatal("peer helper silently duplicated a legacy global event")
		}
	}
	for sender := range udpPrivateWatchActorCount {
		for target := range udpPrivateWatchActorCount {
			for kind := range udpPrivatePeerCounterCount {
				if private.PeerCounts[sender][target][kind] != 1 {
					t.Fatal("pair outcome mixed with another pair or unknown target")
				}
			}
			if private.WriteBatches[sender][target] != 1 || private.WriteSchemaTruncated[sender][target] != 1 {
				t.Fatal("only successful write must increment successful batch/schema")
			}
			for category := range udpRelaySchemaCount {
				want := uint64(0)
				if category == udpRelaySchemaMove || category == udpRelaySchemaPickupNotify {
					want = 1
				}
				if private.WriteSchemaPresence[sender][target][category] != want {
					t.Fatal("pair success presence was counted per event or unknown category")
				}
			}
		}
		for kind := range udpPrivatePeerCounterCount {
			if private.UnknownTargetCounts[sender][kind] != 3 {
				t.Fatal("unknown targets were not kept in a sender-only row")
			}
		}
		if private.UnknownWriteBatches[sender] != 3 || private.UnknownWriteSchemaTruncated[sender] != 3 ||
			private.UnknownWriteSchemaPresence[sender][udpRelaySchemaMove] != 3 ||
			private.UnknownWriteSchemaPresence[sender][udpRelaySchemaBombPlace] != 0 {
			t.Fatal("unknown-target successful schemas were lost or broadened")
		}
	}
}

func TestUDPPrivateWatchSyntheticConcurrentAndAllocationFree(t *testing.T) {
	var counters udpRelayWatchCounters
	const iterations = 1000
	presence := udpRelaySchemaPresence{mask: 1 << udpRelaySchemaPlayerExploded}
	var joined sync.WaitGroup
	for sender := range udpPrivateWatchActorCount {
		joined.Add(1)
		go func(index int) {
			defer joined.Done()
			for range iterations {
				counters.senderAdd(index, udpRelayWriteCalls, 1)
				counters.senderNative(index, udpRelayNativePassed, presence)
				counters.peer(index, (index+1)%udpPrivateWatchActorCount, udpPrivatePeerWriteSucceeded, presence)
			}
		}(sender)
	}
	joined.Wait()
	snapshot := counters.snapshot()
	if snapshot.Counts[udpRelayWriteCalls] != udpPrivateWatchActorCount*iterations ||
		snapshot.NativeBatches[udpRelayNativePassed] != udpPrivateWatchActorCount*iterations {
		t.Fatal("concurrent atomic global accounting lost increments")
	}
	for sender := range udpPrivateWatchActorCount {
		private := snapshot.PrivateSixPlayerCumulative
		if private.SenderCounts[sender][udpRelayWriteCalls] != iterations ||
			private.SchemaPresence[sender][udpRelayNativePassed][udpRelaySchemaPlayerExploded] != iterations ||
			private.WriteBatches[sender][(sender+1)%udpPrivateWatchActorCount] != iterations {
			t.Fatal("concurrent private rows lost increments")
		}
	}
	if allocations := testing.AllocsPerRun(1000, func() {
		counters.senderAdd(0, udpRelayWriteCalls, 1)
		counters.senderNative(0, udpRelayNativePassed, presence)
		counters.peer(0, 1, udpPrivatePeerWriteSucceeded, presence)
		counters.peer(0, -1, udpPrivatePeerWriteSucceeded, presence)
	}); allocations != 0 {
		t.Fatalf("consumer counter operations allocated: %v", allocations)
	}
}

func TestUDPPrivateWatchSyntheticSampleByteBound(t *testing.T) {
	var counters udpRelayWatchCounters
	counters.private.active.Store(true)
	private := &counters.private
	for kind := range udpRelayWatchCounterCount {
		counters.counts[kind].Store(math.MaxUint64)
	}
	for stage := range udpRelayNativeStageCount {
		counters.nativeBatches[stage].Store(math.MaxUint64)
		counters.schemaTruncated[stage].Store(math.MaxUint64)
		for category := range udpRelaySchemaCount {
			counters.schemaPresence[stage][category].Store(math.MaxUint64)
		}
	}
	for sender := range udpPrivateWatchActorCount {
		for kind := range udpRelayWatchCounterCount {
			private.senderCounts[sender][kind].Store(math.MaxUint64)
		}
		for stage := range udpRelayNativeStageCount {
			private.nativeBatches[sender][stage].Store(math.MaxUint64)
			private.schemaTruncated[sender][stage].Store(math.MaxUint64)
			for category := range udpRelaySchemaCount {
				private.schemaPresence[sender][stage][category].Store(math.MaxUint64)
			}
		}
		for target := range udpPrivateWatchActorCount {
			for kind := range udpPrivatePeerCounterCount {
				private.peerCounts[sender][target][kind].Store(math.MaxUint64)
			}
			private.writeBatches[sender][target].Store(math.MaxUint64)
			private.writeSchemaTruncated[sender][target].Store(math.MaxUint64)
			for category := range udpRelaySchemaCount {
				private.writeSchemaPresence[sender][target][category].Store(math.MaxUint64)
			}
		}
		for kind := range udpPrivatePeerCounterCount {
			private.unknownTargetCounts[sender][kind].Store(math.MaxUint64)
		}
		private.unknownWriteBatches[sender].Store(math.MaxUint64)
		private.unknownWriteSchemaTruncated[sender].Store(math.MaxUint64)
		for category := range udpRelaySchemaCount {
			private.unknownWriteSchemaPresence[sender][category].Store(math.MaxUint64)
		}
	}
	// Mirrors the existing fixed observer metadata without invoking that
	// observer, timers, files or queues. Every integer is at maximum width.
	row, err := json.Marshal(struct {
		RelayGlobalCumulative udpRelayWatchSnapshot `json:"relay_global_cumulative"`
		Version               int                   `json:"version"`
		TimeUTC               string                `json:"time_utc"`
		ElapsedMS             int64                 `json:"elapsed_ms"`
		Phase                 string                `json:"phase"`
		PhaseAgeMS            float64               `json:"phase_age_ms"`
		QueueObservation      string                `json:"queue_observation"`
		QueuePackets          int64                 `json:"queue_packets"`
		QueueBytes            int64                 `json:"queue_bytes"`
		OldestAgeMS           float64               `json:"oldest_age_ms"`
	}{counters.snapshot(), 2, "2026-11-27T23:59:59.999999999Z", math.MaxInt64, "summary_log", math.MaxFloat64,
		"queue_lock_busy", math.MaxInt64, math.MaxInt64, math.MaxFloat64})
	if err != nil {
		t.Fatal(err)
	}
	const rowLimit = 32 << 10
	if len(row)+1 > rowLimit {
		t.Fatalf("fixed matrix sample exceeded %d bytes: %d", rowLimit, len(row)+1)
	}
	for _, forbidden := range []string{"uin", "room_id", "remote_address", "payload", "packet_number", "sequence", "127.0.0.1"} {
		if bytes.Contains(row, []byte(forbidden)) {
			t.Fatal("anonymous fixed sample included an identity/body/sequence field")
		}
	}
	var decoded map[string]json.RawMessage
	global, err := json.Marshal(counters.snapshot())
	if err != nil || json.Unmarshal(global, &decoded) != nil || decoded["private_six_player_cumulative"] == nil {
		t.Fatal("private cumulative snapshot field missing")
	}
	var inactive udpRelayWatchCounters
	ordinary, err := json.Marshal(inactive.snapshot())
	if err != nil || bytes.Contains(ordinary, []byte("private_six_player_cumulative")) {
		t.Fatal("inactive private rows bloated an ordinary global sample")
	}
	t.Logf("maximum-width synthetic JSONL sample=%d bytes; 120-row bound=%d bytes; existing128KiB cap fits at most%d such rows",
		len(row)+1, 120*(len(row)+1), (128<<10)/(len(row)+1))
}
