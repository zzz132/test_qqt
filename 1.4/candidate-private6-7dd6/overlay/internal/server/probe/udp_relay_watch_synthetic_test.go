package probe

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// Synthetic decoded value structs, local atomic pointers and temporary files
// only. No Server, handler, socket, identity, account or database is invoked.
func TestUDPRelayWatchSyntheticFixedCountersAndSharedCAS(t *testing.T) {
	var slot atomic.Pointer[udpRelayWatchCounters]
	var joined sync.WaitGroup
	results := make(chan *udpRelayWatchCounters, 8)
	for range 8 {
		joined.Add(1)
		go func() { defer joined.Done(); results <- installUDPRelayWatchCounters(&slot) }()
	}
	joined.Wait()
	close(results)
	counters := slot.Load()
	if counters == nil {
		t.Fatal("synthetic counter CAS did not install")
	}
	for candidate := range results {
		if candidate != counters {
			t.Fatal("listeners did not reuse one global object")
		}
	}
	for kind := range udpRelayWatchCounterCount {
		if udpRelayWatchCounterNames[kind] == "" {
			t.Fatal("fixed counter index has no legend")
		}
		counters.add(udpRelayWatchCounter(kind), uint64(kind+1))
	}
	snapshot := counters.snapshot()
	if snapshot.Scope != "server_global_cumulative" {
		t.Fatal("scope was not explicit")
	}
	for kind, value := range snapshot.Counts {
		if value != uint64(kind+1) {
			t.Fatal("fixed event counter mapped to wrong index")
		}
	}
}

func syntheticRelayBatch(ids ...uint32) game.GameplayBatch {
	batch := game.GameplayBatch{GameID: 987654321, Entries: []game.GameplayBatchEntry{{Package: game.GameplayDataPackage{PlayerID: 54321}}}}
	for _, id := range ids {
		batch.Entries[0].Package.Messages = append(batch.Entries[0].Package.Messages,
			game.BattleMessageData{DataID: id, Data: []byte("private-synthetic-body-marker"), Sequence: 876543210})
	}
	return batch
}

func TestUDPRelayWatchSyntheticSchemaPresenceAndBounds(t *testing.T) {
	batch := syntheticRelayBatch(uint32(game.PlayerMoveSchema), uint32(game.PlayerUseBomb), uint32(game.NotifyBombExplode),
		uint32(game.PlayerBeHarmed), uint32(game.NotifyPlayerDieEvent), uint32(game.RequestGetItem), uint32(game.NotifyPlayerGetItem),
		uint32(game.NotifyNPCUseSkill), 0xFFFF1234, uint32(game.PlayerMoveSchema), uint32(game.NotifyPlayerUseBomb), uint32(game.NotifyPlayerKilled), 0x0FA5, 0x0FA6)
	presence := udpRelayDecodedSchemaPresence(batch)
	if presence.mask != 1<<udpRelaySchemaCount-1 || presence.truncated {
		t.Fatalf("fixed schema groups wrong: %+v", presence)
	}
	var counters udpRelayWatchCounters
	counters.native(udpRelayNativeSeen, presence)
	counters.native(udpRelayNativeRejected, presence)
	for category := range udpRelaySchemaCount {
		if udpRelaySchemaNames[category] == "" || counters.schemaPresence[udpRelayNativeSeen][category].Load() != 1 ||
			counters.schemaPresence[udpRelayNativeRejected][category].Load() != 1 || counters.schemaPresence[udpRelayNativePassed][category].Load() != 0 {
			t.Fatal("presence must count once per category/batch, with separate validator outcomes")
		}
	}
	move := udpRelayDecodedSchemaPresence(syntheticRelayBatch(uint32(game.PlayerMoveSchema)))
	counters.native(udpRelayNativeSeen, move)
	counters.native(udpRelayNativePassed, move)
	if snapshot := counters.snapshot(); snapshot.NativeBatches != [udpRelayNativeStageCount]uint64{2, 1, 1} || snapshot.SchemaPresence[udpRelayNativeSeen][udpRelaySchemaMove] != 2 {
		t.Fatal("seen/rejected/passed batch counts did not remain separate")
	}
	// Unknown 32-bit DataID must not alias a known low 16-bit schema.
	if unknown := udpRelayDecodedSchemaPresence(syntheticRelayBatch(uint32(game.PlayerMoveSchema) | 1<<16)); unknown.mask != 1<<udpRelaySchemaOther {
		t.Fatal("unknown schema was narrowed into a known event")
	}
	for _, id := range []uint32{0x0FA5, 0x0FA6} {
		if exploded := udpRelayDecodedSchemaPresence(syntheticRelayBatch(id)); exploded.mask != 1<<udpRelaySchemaPlayerExploded || exploded.truncated {
			t.Fatalf("player_exploded schema 0x%X not counted independently", id)
		}
		if unknown := udpRelayDecodedSchemaPresence(syntheticRelayBatch(id | 1<<16)); unknown.mask != 1<<udpRelaySchemaOther {
			t.Fatal("unknown 32-bit exploded-like schema was narrowed into known event")
		}
	}
	ids := make([]uint32, udpRelaySchemaScanLimit+1)
	for index := range ids {
		ids[index] = uint32(game.PlayerMoveSchema)
	}
	ids[len(ids)-1] = uint32(game.RequestGetItem)
	bounded := udpRelayDecodedSchemaPresence(syntheticRelayBatch(ids...))
	if bounded.mask != 1<<udpRelaySchemaMove || !bounded.truncated {
		t.Fatal("schema scan read beyond first 64 messages")
	}
	counters.native(udpRelayNativeSeen, bounded)
	if counters.schemaTruncated[udpRelayNativeSeen].Load() != 1 {
		t.Fatal("truncation not counted")
	}
	emptyTail := game.GameplayBatch{Entries: make([]game.GameplayBatchEntry, udpRelaySchemaScanLimit+1)}
	emptyTail.Entries[udpRelaySchemaScanLimit].Package.Messages = []game.BattleMessageData{{DataID: uint32(game.RequestGetItem)}}
	if limited := udpRelayDecodedSchemaPresence(emptyTail); limited.mask != 0 || !limited.truncated {
		t.Fatal("empty outer entries defeated bounded extra traversal")
	}
	if allocations := testing.AllocsPerRun(1000, func() {
		mask := udpRelayDecodedSchemaPresence(batch)
		counters.native(udpRelayNativeSeen, mask)
	}); allocations != 0 {
		t.Fatalf("decoded schema count allocated on the consumer path: %v", allocations)
	}
}

func TestUDPRelayWatchSyntheticOptInGlobalSampleAndByteLimit(t *testing.T) {
	var slot atomic.Pointer[udpRelayWatchCounters]
	t.Setenv(udpWatchEnvironment, "")
	t.Setenv(udpWatchDelayEnv, "")
	if watch := startUDPIngressWatch(t.Context(), nil, &slot); watch != nil || slot.Load() != nil {
		t.Fatal("disabled observer installed counters")
	}
	dir := t.TempDir()
	t.Setenv(udpWatchEnvironment, filepath.Join(dir, "absent"))
	missing := startUDPIngressWatch(t.Context(), nil, &slot)
	if missing == nil {
		t.Fatal("missing-directory setup request not constructed")
	}
	waitSyntheticWatchDone(t, missing.done)
	missing.cancel()
	if slot.Load() != nil {
		t.Fatal("invalid directory installed relay counters")
	}
	t.Setenv(udpWatchEnvironment, dir)
	t.Setenv(udpWatchDelayEnv, "3600")
	delayed := startUDPIngressWatch(t.Context(), nil, &slot)
	if delayed == nil {
		t.Fatal("valid delayed request rejected")
	}
	delayed.cancel()
	waitSyntheticWatchDone(t, delayed.done)
	if slot.Load() != nil {
		t.Fatal("cancellation before delayed activation installed counters")
	}
	t.Setenv(udpWatchDelayEnv, "")
	watch := startUDPIngressWatch(t.Context(), nil, &slot)
	if watch == nil {
		t.Fatal("valid local request rejected")
	}
	defer watch.cancel()
	deadline := time.Now().Add(2 * time.Second)
	for slot.Load() == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	counters := slot.Load()
	if counters == nil {
		t.Fatal("successful local file activation did not install counters")
	}
	counters.add(udpRelayMulticastEntered, 7)
	path := filepath.Join(dir, "udp-watch-001.jsonl")
	var samples []udpWatchSample
	for time.Now().Before(deadline) {
		samples = readSyntheticWatchSamples(path)
		if len(samples) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	watch.cancel()
	waitSyntheticWatchDone(t, watch.done)
	if len(samples) == 0 || samples[0].Version != 3 || samples[0].RelayGlobalCumulative == nil ||
		samples[0].RelayGlobalCumulative.Scope != "server_global_cumulative" || samples[0].RelayGlobalCumulative.Counts[udpRelayMulticastEntered] != 7 {
		t.Fatal("real local observation row omitted explicit global cumulative counters")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{dir, "private-synthetic-body-marker", "127.0.0.1", "uin", "room_id", "subject", "sequence"} {
		if bytes.Contains(data, []byte(private)) {
			t.Fatal("identity, path or body content appeared in aggregate sample")
		}
	}
	// Maximum-width integers keep even the enlarged observation row bounded.
	for index := range udpRelayWatchCounterCount {
		counters.counts[index].Store(math.MaxUint64)
	}
	for stage := range udpRelayNativeStageCount {
		counters.nativeBatches[stage].Store(math.MaxUint64)
		counters.schemaTruncated[stage].Store(math.MaxUint64)
		for category := range udpRelaySchemaCount {
			counters.schemaPresence[stage][category].Store(math.MaxUint64)
		}
	}
	observer := &udpIngressWatch{origin: time.Now(), relayCounters: counters}
	row, err := json.Marshal(observer.snapshot(nil))
	if err != nil {
		t.Fatal(err)
	}
	limit := 2 * (len(row) + 64)
	var bounded bytes.Buffer
	observer.run(t.Context(), nil, &bounded, time.Now(), time.Millisecond, 20*time.Millisecond, limit)
	if bounded.Len() == 0 || bounded.Len() > limit {
		t.Fatal("global counter rows escaped hard byte limit")
	}
}
