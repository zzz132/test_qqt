// Offline tests for npc_tick_rate.h.
//
// These do not load the game.  They drive the same pure Plan() the native
// wrapper uses (64/128/256 caps, zero dt, 150 ms worst case, DWORD rollover,
// 15/16 ms quanta) and the same deliver()/runAll() paths against synthetic
// memory, so purity and the pure-NPC-list gate are covered without the EXE.
// Installation is only reported by the in-game trace/statistics.
#include "npc_tick_rate.h"
#include <cstdio>
#include <initializer_list>

namespace rate = qqt_npc_tick_rate;

static int failures = 0;
#define CHECK(cond) do { if (!(cond)) { std::printf("FAIL %s:%d %s\n", __FILE__, __LINE__, #cond); ++failures; } } while (0)

struct FrameSim {
    uint64_t steps = 0;
    uint64_t ms = 0;
    unsigned maxFrame = 0;
};

// One second of integer-millisecond frames; plan() is fed the pre-frame clock.
static FrameSim runFps(unsigned fps) {
    FrameSim sim;
    uint32_t clock = 0;
    uint32_t previous = 0;
    for (unsigned i = 1; i <= fps; ++i) {
        const uint32_t target = i * 1000u / fps;
        const uint32_t dt = target - previous;
        previous = target;
        const rate::Plan p = rate::plan(clock, static_cast<int>(dt));
        clock += dt;
        sim.steps += p.count;
        for (unsigned k = 0; k < p.count; ++k) sim.ms += p.elapsed[k];
        if (p.count > sim.maxFrame) sim.maxFrame = p.count;
    }
    return sim;
}

struct FakeNpc {
    uint32_t vtable = rate::kVTable;
    unsigned char body[0x8b0] = {};
};

struct FakeController {
    unsigned char bytes[0x98] = {};
};

static unsigned char fakeScene[0x3840] = {};
static FakeController fakeController;
static FakeNpc fakeNpcs[3];
static uint32_t fakeList[3] = {};

static void pointController(unsigned count, bool mixed) {
    const uint32_t scene = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(fakeScene));
    const uint32_t list = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(fakeList));
    for (unsigned i = 0; i < 3; ++i) {
        fakeNpcs[i].vtable = (mixed && i == 2) ? 0x7a2198u : static_cast<uint32_t>(rate::kVTable);
        fakeList[i] = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(&fakeNpcs[i]));
    }
    std::memcpy(fakeController.bytes + 4, &scene, sizeof(scene));
    if (count == 0) {
        const uint32_t zero = 0;
        std::memcpy(fakeController.bytes + 0x90, &zero, sizeof(zero));
        std::memcpy(fakeController.bytes + 0x94, &zero, sizeof(zero));
    } else {
        std::memcpy(fakeController.bytes + 0x90, &list, sizeof(list));
        const uint32_t end = list + count * 4u;
        std::memcpy(fakeController.bytes + 0x94, &end, sizeof(end));
    }
}

static unsigned nativeCalls = 0;
static unsigned nativeMs[32] = {};
static void recordNative(int elapsed) {
    if (nativeCalls < 32) nativeMs[nativeCalls] = elapsed > 0 ? static_cast<unsigned>(elapsed) : 0u;
    ++nativeCalls;
}
static void __thiscall nativeThisStub(void*, int elapsed) { recordNative(elapsed); }
static void __thiscall nativeAllStub(void*, int elapsed) { recordNative(elapsed); }

// Shared-scheduler fixtures: same (controller, actor) contract as 0x5F43B1.
struct FakePlayer {
    uint32_t vtable = 0x7a1e60u;
    unsigned char body[0x8b0] = {};
};
static FakePlayer fakePlayer;
static FakePlayer remotePlayer;
static FakeNpc schedNpcs[3];
static unsigned schedCalls[3] = {};
static unsigned schedPlayerCalls = 0;
static unsigned remotePlayerCalls = 0;
static unsigned schedBossCalls = 0;
static uint64_t schedulerElapsed = 0;
static unsigned g_testFps = 0;
static unsigned char fakeGame[0x5000] = {};
static unsigned testActiveFps() { return g_testFps; }
static void __thiscall schedBossStub(void*, void*) { ++schedBossCalls; }
static void __thiscall schedStub(void* controller, void* actor) {
    schedulerElapsed += rate::readAt<uint32_t>(
        static_cast<unsigned char*>(controller) - rate::kSchedulerControllerOffset, 4);
    for (unsigned i = 0; i < 3; ++i) {
        if (actor == &schedNpcs[i]) {
            ++schedCalls[i];
            return;
        }
    }
    if (actor == &fakePlayer) ++schedPlayerCalls;
    if (actor == &remotePlayer) ++remotePlayerCalls;
}

int main() {
    // 1) Quantum pattern and boundary maths.
    unsigned sum = 0;
    for (unsigned k = 0; k < 8; ++k) {
        const unsigned ms = rate::stepMs(k);
        CHECK(ms == 15 || ms == 16);
        sum += ms;
    }
    CHECK(sum == 125);
    CHECK(rate::stepMs(0) == 16 && rate::stepMs(2) == 15 && rate::stepMs(7) == 15);
    CHECK(rate::boundaryCeil(0) == 0 && rate::boundaryCeil(1) == 16 && rate::boundaryCeil(64) == 1000);

    // 2) Pure: identical inputs give identical plans, independent of history.
    const rate::Plan a = rate::plan(1005, 16);
    const rate::Plan b = rate::plan(1005, 16);
    CHECK(a.count == b.count && a.zero == b.zero && a.wrapped == b.wrapped && a.passthrough == b.passthrough);
    for (unsigned i = 0; i < a.count; ++i) CHECK(a.elapsed[i] == b.elapsed[i]);
    CHECK(a.count >= 1);
    for (unsigned i = 0; i < 1000; ++i) (void)rate::plan(static_cast<uint32_t>(i * 7919u), static_cast<int>(i % 151));
    const rate::Plan c = rate::plan(1005, 16);
    CHECK(c.count == a.count);
    for (unsigned i = 0; i < a.count; ++i) CHECK(a.elapsed[i] == c.elapsed[i]);

    // 3) 64/128/256 caps over one second: exactly 64 quanta, 1000 ms, and no
    //    per-frame burst beyond what the frame dt itself spans.
    const FrameSim f64 = runFps(64), f128 = runFps(128), f256 = runFps(256);
    std::printf("caps: 64=%llu/%llums 128=%llu/%llums 256=%llu/%llums\n",
                static_cast<unsigned long long>(f64.steps), static_cast<unsigned long long>(f64.ms),
                static_cast<unsigned long long>(f128.steps), static_cast<unsigned long long>(f128.ms),
                static_cast<unsigned long long>(f256.steps), static_cast<unsigned long long>(f256.ms));
    CHECK(f64.steps == 64 && f128.steps == 64 && f256.steps == 64);
    CHECK(f64.ms == 1000 && f128.ms == 1000 && f256.ms == 1000);
    CHECK(f64.maxFrame <= 2 && f128.maxFrame <= 2 && f256.maxFrame <= 1);

    // 4) Zero dt never advances or delivers.
    const rate::Plan zero = rate::plan(5000, 0);
    CHECK(zero.count == 0 && zero.zero && !zero.wrapped && !zero.passthrough);

    // 5) 150 ms worst case: every due edge is covered (<=11 steps) and the
    //    delivered time differs from the frame dt by less than one quantum.
    for (uint32_t before = 900; before < 4000; before += 37) {
        const rate::Plan p = rate::plan(before, 150);
        CHECK(p.count >= 9 && p.count <= 11);
        CHECK(!p.passthrough && !p.wrapped);
        uint64_t total = 0;
        for (unsigned i = 0; i < p.count; ++i) total += p.elapsed[i];
        CHECK(total + 16 > 150 && total < 150 + 16);
        const uint64_t first = rate::floorTicks(before);
        const uint64_t last = rate::floorTicks(static_cast<uint64_t>(before) + 150);
        CHECK(p.count == last - first);
    }

    // 6) A 32-bit clock rollover degrades to one native pass, never a giant
    //    or inverted loop.
    const rate::Plan wrap = rate::plan(0xfffffff8u, 16);
    CHECK(wrap.count == 1 && wrap.wrapped && !wrap.passthrough);
    CHECK(wrap.elapsed[0] == 16);
    const rate::Plan wrapBig = rate::plan(0xffffffc0u, 150);
    CHECK(wrapBig.count == 1 && wrapBig.wrapped && wrapBig.elapsed[0] == 150);

    // 7) Defensive pass-through outside the observed native bound keeps the
    //    full dt in one call rather than inventing or dropping time.
    const rate::Plan huge = rate::plan(1000, 151);
    CHECK(huge.count == 1 && huge.passthrough && huge.elapsed[0] == 151);

    // 8) deliver(): per-actor steps/ms, identical repeated calls (no hidden
    //    phase), and separate counters for separate actors.
    rate::state = rate::State{};
    fakeNpcs[0].vtable = static_cast<uint32_t>(rate::kVTable);
    uint32_t sceneAddress = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(fakeScene));
    std::memcpy(fakeNpcs[0].body + (rate::kActorSceneOffset - 4), &sceneAddress, sizeof(sceneAddress));
    const uint16_t npcId = 0x765c;  // 30300: read as uint16 from NPC+0x328
    std::memcpy(fakeNpcs[0].body + (0x328 - 4), &npcId, sizeof(npcId));
    const uint32_t after = 1016;
    std::memcpy(fakeScene + rate::kSceneClockOffset, &after, sizeof(after));
    nativeCalls = 0;
    rate::deliver(&fakeNpcs[0], 1000, 16, &nativeThisStub);
    CHECK(nativeCalls == 1 && nativeMs[0] == 16);
    CHECK(rate::state.scene.steps == 1 && rate::state.scene.passedMs == 16 && rate::state.scene.skipped == 0);
    CHECK(rate::state.actorCount == 1 && rate::state.actors[0].ticks == 1);
    CHECK(rate::state.actors[0].id == npcId);
    nativeCalls = 0;
    rate::deliver(&fakeNpcs[0], 1000, 16, &nativeThisStub);
    CHECK(nativeCalls == 1 && nativeMs[0] == 16);
    CHECK(rate::state.actors[0].ticks == 2);
    nativeCalls = 0;
    rate::deliver(&fakeNpcs[1], 1000, 0, &nativeThisStub);
    CHECK(nativeCalls == 0);
    CHECK(rate::state.scene.zero == 1 && rate::state.actorCount == 2 && rate::state.actors[1].ticks == 0);

    // 9) runAll(): pure NPC list follows the same plan.
    rate::state = rate::State{};
    rate::state.enabled = true;
    pointController(3, false);
    uint32_t beforeClock = 1000;
    std::memcpy(fakeScene + rate::kSceneClockOffset, &beforeClock, sizeof(beforeClock));
    nativeCalls = 0;
    rate::runAll(&fakeController, 16, &nativeAllStub);
    std::printf("ai-all pure: calls=%u steps=%llu ms=%llu list=%u\n", nativeCalls,
                static_cast<unsigned long long>(rate::state.aiAll.steps),
                static_cast<unsigned long long>(rate::state.aiAll.passedMs),
                rate::state.aiAll.listActors);
    CHECK(nativeCalls == 1 && nativeMs[0] == 16);
    CHECK(rate::state.aiAll.frames == 1 && rate::state.aiAll.steps == 1);
    CHECK(rate::state.aiAll.passedMs == 16 && rate::state.aiAll.listActors == 3);
    CHECK(rate::state.aiAll.refusedFrames == 0);

    // 10) runAll(): a mixed list (player vtable) is refused and passed native
    //     exactly once with the original dt.
    rate::state = rate::State{};
    rate::state.enabled = true;
    pointController(3, true);
    nativeCalls = 0;
    rate::runAll(&fakeController, 16, &nativeAllStub);
    CHECK(nativeCalls == 1 && nativeMs[0] == 16);
    CHECK(rate::state.aiAll.refusedFrames == 1 && rate::state.aiAll.refusalNonNpc == 1);
    CHECK(rate::state.aiAll.steps == 1 && rate::state.aiAll.passedMs == 16);

    // 11) runAll(): empty pure list makes one native call; a null scene is
    //     refused; zero dt does nothing.
    rate::state = rate::State{};
    rate::state.enabled = true;
    pointController(0, false);
    nativeCalls = 0;
    rate::runAll(&fakeController, 16, &nativeAllStub);
    CHECK(nativeCalls == 1 && rate::state.aiAll.emptyFrames == 1);
    rate::state = rate::State{};
    rate::state.enabled = true;
    rate::runAll(nullptr, 16, &nativeAllStub);
    CHECK(nativeCalls == 2 && rate::state.aiAll.refusedFrames == 1 && rate::state.aiAll.refusalScene == 1);
    rate::state = rate::State{};
    rate::state.enabled = true;
    nativeCalls = 0;
    rate::runAll(&fakeController, 0, &nativeAllStub);
    CHECK(nativeCalls == 0 && rate::state.aiAll.skippedFrames == 1);
    // A failed vtable install must keep the native AI cadence, not silently
    // down-clock it: disabled -> exactly one native call with the full dt.
    rate::state = rate::State{};
    pointController(3, false);
    nativeCalls = 0;
    rate::runAll(&fakeController, 16, &nativeAllStub);
    CHECK(nativeCalls == 1 && nativeMs[0] == 16);
    CHECK(rate::state.aiAll.disabledFrames == 1 && rate::state.aiAll.steps == 1);

    // 12) runAll() 150 ms frame: all due edges delivered, no refusal.
    rate::state = rate::State{};
    rate::state.enabled = true;
    pointController(3, false);
    beforeClock = 1016;
    std::memcpy(fakeScene + rate::kSceneClockOffset, &beforeClock, sizeof(beforeClock));
    nativeCalls = 0;
    rate::runAll(&fakeController, 150, &nativeAllStub);
    CHECK(nativeCalls >= 9 && nativeCalls <= 11);
    CHECK(rate::state.aiAll.refusedFrames == 0 && rate::state.aiAll.passthroughFrames == 0);
    CHECK(rate::state.aiAll.steps == nativeCalls);

    // 13) Snapshot is a read-only export with the expected header.
    const rate::Snapshot snap = rate::snapshot();
    CHECK(snap.version == rate::kSnapshotVersion && snap.size == sizeof(rate::Snapshot));
    CHECK(snap.installed == 1 && snap.actorCapacity == rate::kActorCapacity);
    CHECK(snap.aiAll.frames == 1 && snap.aiAll.steps == nativeCalls);
    unsigned char buffer[sizeof(rate::Snapshot) + 8] = {};
    CHECK(rate::QqtNpcTickRateSnapshot(buffer, sizeof(buffer)) == sizeof(rate::Snapshot));
    CHECK(rate::QqtNpcTickRateSnapshot(buffer, 4) == 0);

    // 14) Shared NPC scheduler gate (0x5F43B1 at 0x5C8AE6 / 0x5C8B56).  The
    //     gate is a pure whole-frame function of (pre-frame clock, game+4
    //     elapsed): no per-actor state, no counter, no substeps.  Ordinary NPC
    //     actors and the competitive Boss are gated at 128/256/512; players,
    //     unknown caps and 64 stay native.
    void* fakeScene = fakeGame + 0x1310;
    void* fakeController = fakeGame + 0x4EC0;
    for (auto& npc : schedNpcs) {
        npc.vtable = static_cast<uint32_t>(rate::kVTable);
        std::memcpy(npc.body + (rate::kActorSceneOffset - 4), &fakeScene, sizeof(fakeScene));
    }
    fakePlayer.vtable = 0x7a1e60u;

    auto runSchedulerSecond = [&](unsigned fps, unsigned& npc0, unsigned& npc1, unsigned& npc2,
                                  unsigned& player) {
        rate::state = rate::State{};
        rate::state.schedulerEnabled = true;
        g_testFps = fps;
        rate::state.hooks.activeFPS = &testActiveFps;
        for (unsigned i = 0; i < 3; ++i) schedCalls[i] = 0;
        schedPlayerCalls = 0;
        uint32_t clock = 0;
        uint32_t previous = 0;
        for (unsigned frame = 1; frame <= fps; ++frame) {
            const uint32_t target = frame * 1000u / fps;
            const uint32_t dt = target - previous;
            previous = target;
            std::memcpy(fakeGame + rate::kGameElapsedOffset, &dt, sizeof(dt));
            std::memcpy(fakeGame + rate::kGameClockOffset, &clock, sizeof(clock));
            // Whole frame: the same answer for every actor call, no state.
            for (auto& npc : schedNpcs)
                rate::deliverScheduler(fakeController, &npc, fps, clock, static_cast<int>(dt), &schedStub);
            rate::deliverScheduler(fakeController, &fakePlayer, fps, clock, static_cast<int>(dt), &schedStub);
            clock += dt;
        }
        npc0 = schedCalls[0];
        npc1 = schedCalls[1];
        npc2 = schedCalls[2];
        player = schedPlayerCalls;
    };

    unsigned n64[3] = {}, p64 = 0, n128[3] = {}, p128 = 0, n256[3] = {}, p256 = 0,
             n512[3] = {}, p512 = 0;
    runSchedulerSecond(64, n64[0], n64[1], n64[2], p64);
    runSchedulerSecond(128, n128[0], n128[1], n128[2], p128);
    runSchedulerSecond(256, n256[0], n256[1], n256[2], p256);
    runSchedulerSecond(512, n512[0], n512[1], n512[2], p512);
    std::printf("sched gate: 64=%u/%u/%u player=%u | 128=%u/%u/%u player=%u | 256=%u/%u/%u player=%u | 512=%u/%u/%u player=%u\n",
                n64[0], n64[1], n64[2], p64, n128[0], n128[1], n128[2], p128,
                n256[0], n256[1], n256[2], p256, n512[0], n512[1], n512[2], p512);
    // 64 fps is native: one call per frame per actor/player.
    CHECK(n64[0] == 64 && n64[1] == 64 && n64[2] == 64 && p64 == 64);
    // 128/256/512: one allowed call per actor per 64 Hz edge (~64/s), never
    // one per rendered frame; the player is never gated.
    for (unsigned i = 0; i < 3; ++i) {
        CHECK(n128[i] == 64);
        CHECK(n256[i] == 64);
        CHECK(n512[i] == 64);
        CHECK(n128[i] == n256[i] && n256[i] == n512[i]);
    }
    CHECK(p128 == 128 && p256 == 256 && p512 == 512);
    CHECK(rate::state.scheduler.passthrough == 512);

    // Unknown cap (0) and a 64 menu cap pass every actor natively.
    rate::state = rate::State{};
    rate::state.schedulerEnabled = true;
    g_testFps = 0;
    schedCalls[0] = 0;
    rate::deliverScheduler(fakeController, &schedNpcs[0], 0, 1000, 16, &schedStub);
    CHECK(schedCalls[0] == 1 && rate::state.scheduler.passed == 1);

    // Wrong scene and non-NPC vtable are native even at 256.
    rate::state = rate::State{};
    rate::state.schedulerEnabled = true;
    schedCalls[0] = 0;
    FakeNpc stray = schedNpcs[0];
    void* noScene = nullptr;
    std::memcpy(stray.body + (rate::kActorSceneOffset - 4), &noScene, sizeof(noScene));
    rate::deliverScheduler(fakeController, &stray, 256, 1000, 16, &schedStub);
    CHECK(schedCalls[0] == 0 && rate::state.scheduler.unsupported == 1);

    // Clock wrap falls back to the conservative plan() single pass.
    rate::state = rate::State{};
    rate::state.schedulerEnabled = true;
    schedCalls[0] = 0;
    rate::deliverScheduler(fakeController, &schedNpcs[0], 256, 0xfffffff8u, 16, &schedStub);
    CHECK(schedCalls[0] == 1 && rate::state.scheduler.wrap == 1);

    // 14b) The competitive Boss is the second native actor class this product
    // gates (0x7A1D2C). It must be limited exactly like ordinary NPCs at every
    // selected cap, so a higher picture rate cannot speed up its decisions.
    for (unsigned fps : {128u, 256u, 512u}) {
        rate::state = rate::State{};
        rate::state.schedulerEnabled = true;
        g_testFps = fps;
        rate::state.hooks.activeFPS = &testActiveFps;
        schedCalls[0] = 0;
        schedBossCalls = 0;
        FakeNpc boss = schedNpcs[0];
        boss.vtable = static_cast<uint32_t>(qqt_local_operation_actors::kCompetitiveBoss);
        uint32_t clock = 0, previous = 0;
        for (unsigned frame = 1; frame <= fps; ++frame) {
            const uint32_t target = frame * 1000u / fps;
            const uint32_t dt = target - previous;
            previous = target;
            std::memcpy(fakeGame + rate::kGameElapsedOffset, &dt, sizeof(dt));
            std::memcpy(fakeGame + rate::kGameClockOffset, &clock, sizeof(clock));
            rate::deliverScheduler(fakeController, &boss, fps, clock, static_cast<int>(dt), &schedBossStub);
            clock += dt;
        }
        CHECK(schedBossCalls == 64);
        std::printf("competitive boss cap=%u dispatch=%u\n", fps, schedBossCalls);
    }

    // Zero elapsed skips the whole frame; reentrancy stays native.
    rate::state = rate::State{};
    rate::state.schedulerEnabled = true;
    schedCalls[0] = 0;
    rate::deliverScheduler(fakeController, &schedNpcs[0], 256, 1000, 0, &schedStub);
    CHECK(schedCalls[0] == 0 && rate::state.scheduler.noEdge == 1);
    rate::state.schedulerInside = true;
    rate::deliverScheduler(fakeController, &schedNpcs[0], 256, 1000, 16, &schedStub);
    CHECK(schedCalls[0] == 1 && rate::state.scheduler.inside == 1);

    // Restoring an earlier scene clock or repeating the same eligible
    // dispatch must not be affected by diagnostic history or actor capacity.
    rate::state = rate::State{};
    rate::state.schedulerEnabled = true;
    rate::state.actorCount = rate::kActorCapacity;
    schedCalls[0] = 0;
    rate::deliverScheduler(fakeController, &schedNpcs[0], 256, 1000, 4, &schedStub);
    CHECK(schedCalls[0] == 0);
    rate::deliverScheduler(fakeController, &schedNpcs[0], 256, 1012, 4, &schedStub);
    rate::deliverScheduler(fakeController, &schedNpcs[0], 256, 1012, 4, &schedStub);
    CHECK(schedCalls[0] == 2);
    rate::deliverScheduler(fakeController, &schedNpcs[0], 256, 1000, 4, &schedStub);
    CHECK(schedCalls[0] == 2 && rate::state.scheduler.skipped == 2);

    // Independent 1024 Hz operation mode: the actual local player remains
    // native, while the same-scene remote player and NPC dispatch at 64 Hz.
    // Their handlers read a full 15/16 ms world dt from game+4. That temporary
    // value must be restored before the next local player's task runs.
    rate::state = rate::State{};
    rate::state.schedulerEnabled = true;
    void* local = &fakePlayer;
    std::memcpy(fakeGame + 0x4b34, &local, sizeof(local));
    std::memcpy(fakePlayer.body + rate::kActorSceneOffset - 4, &fakeScene, sizeof(fakeScene));
    std::memcpy(remotePlayer.body + rate::kActorSceneOffset - 4, &fakeScene, sizeof(fakeScene));
    schedCalls[0] = schedPlayerCalls = remotePlayerCalls = 0;
    uint64_t npcMs = 0, remoteMs = 0, localMs = 0;
    uint32_t clock = 0;
    for (unsigned i = 1; i <= 10240; ++i) {
        const uint32_t after = static_cast<uint64_t>(i) * 1000 / 1024;
        const uint32_t dt = after - clock;
        std::memcpy(fakeGame + 4, &dt, sizeof(dt));
        schedulerElapsed = 0;
        rate::deliverScheduler(fakeController, &schedNpcs[0], 1024, clock, dt, &schedStub);
        npcMs += schedulerElapsed;
        CHECK(rate::readAt<uint32_t>(fakeGame, 4) == dt);
        schedulerElapsed = 0;
        rate::deliverScheduler(fakeController, &remotePlayer, 1024, clock, dt, &schedStub);
        remoteMs += schedulerElapsed;
        CHECK(rate::readAt<uint32_t>(fakeGame, 4) == dt);
        schedulerElapsed = 0;
        rate::deliverScheduler(fakeController, &fakePlayer, 1024, clock, dt, &schedStub);
        localMs += schedulerElapsed;
        clock = after;
    }
    CHECK(schedCalls[0] == 640 && remotePlayerCalls == 640 && schedPlayerCalls == 10240);
    CHECK(npcMs == 10000 && remoteMs == 10000 && localMs == 10000);
    // Scope changes and same-address clock restoration do not retain a gate
    // history; only this call's verified clock/identity controls dispatch.
    remotePlayerCalls = 0;
    rate::deliverScheduler(fakeController, &remotePlayer, 1024, 1012, 4, &schedStub);
    rate::deliverScheduler(fakeController, &remotePlayer, 1024, 1000, 4, &schedStub);
    CHECK(remotePlayerCalls == 1);
    std::printf("1024 mode: local=10240 npc=640 remote=640, each elapsed=10000ms\n");

    // Competitive mine base player/Boss share the native scene/scheduler
    // contract. The local player keeps every input dispatch; Boss decisions
    // stay at 64 Hz, including when operation splitting is disabled.
    fakePlayer.vtable = static_cast<uint32_t>(qqt_local_operation_actors::kCompetitive.table);
    remotePlayer.vtable = fakePlayer.vtable;
    schedNpcs[0].vtable = static_cast<uint32_t>(qqt_local_operation_actors::kCompetitiveBoss);
    for (unsigned fps : {128u, 256u, 1024u}) {
        rate::state = rate::State{};
        rate::state.schedulerEnabled = true;
        schedCalls[0] = schedPlayerCalls = remotePlayerCalls = 0;
        uint32_t before = 0;
        for (unsigned frame = 1; frame <= fps; ++frame) {
            const uint32_t after = static_cast<uint64_t>(frame) * 1000 / fps;
            const uint32_t dt = after - before;
            std::memcpy(fakeGame + 4, &dt, sizeof(dt));
            rate::deliverScheduler(fakeController, &schedNpcs[0], fps, before, dt, &schedStub);
            CHECK(rate::readAt<uint32_t>(fakeGame, 4) == dt);
            rate::deliverScheduler(fakeController, &remotePlayer, fps, before, dt, &schedStub);
            rate::deliverScheduler(fakeController, &fakePlayer, fps, before, dt, &schedStub);
            before = after;
        }
        CHECK(schedCalls[0] == 64 && schedPlayerCalls == fps);
        CHECK(remotePlayerCalls == (fps == 1024 ? 64u : fps));
    }

    if (failures) {
        std::printf("%d failure(s)\n", failures);
        return 1;
    }
    std::printf("npc_tick_rate_test OK\n");
    return 0;
}
