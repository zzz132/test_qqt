#pragma once
// Fixed 64 Hz NPC logic while the player/UI frame cap keeps following the
// 64/128/256 menu value.
//
// Evidence (same-version Client.exe, read-only disassembly by Root/this worker):
//   * 0x7A1F54 is the NPC vtable; its +0x30 slot (0x7A1F84) is the only dword
//     in the image that holds 0x5BACC0.
//   * 0x5BACC0 is CNPCActor's scene tick: __thiscall(this, int elapsed), ret 4.
//   * Its only caller is the scene actor loop in SceneTick 0x5B8009
//     (`call *0x30(%eax)` at 0x5B8039); SceneTick first adds elapsed to
//     scene+0x3838 (game+0x4B48), so the engine clock is already advanced when
//     the NPC tick runs.  Hence `before = sceneClock - elapsed` at hook time.
//   * Root's live client check: the real player actor table is 0x7A1E60 and
//     its +0x30 is 0x5B9F1C, not 0x5BACC0, so this hook cannot throttle
//     player input/movement.  (0x7A2198 is only a getter table and does not
//     represent the player actor.)
//   * The AI "all monsters" controller is game+0x4F80; controller+4 is the
//     owning scene, and its NPC vector begin/end live at +0x90/+0x94.  The
//     native 0x5F3D0A (__thiscall, ret 4) runs before SceneTick, i.e. while
//     scene+0x3838 still holds the pre-frame clock.  0x5F3810 is the
//     single-player-id controller and is never routed through this file.
//
// Scheduling policy (R3): a *pure function* of (beforeClock, elapsed).  No
// anchor, no lastClock, no tick counter and no hidden phase are kept for
// scheduling; restoring/reconstructing the same scene clock and frame dt
// reproduces exactly the same step list.  The step boundaries are the 64 Hz
// quantised integer-millisecond edges:
//   first = floor(before * 64 / 1000)
//   last  = floor((before + elapsed) * 64 / 1000)
//   step k -> ceil((k+1)*1000/64) - ceil(k*1000/64)  (15 or 16 ms)
// Every due boundary in [first, last) is delivered; nothing is dropped after
// a few steps (150 ms of native elapsed yields at most 11 steps, and the
// per-frame sums telescope across frames).  Zero dt delivers nothing.  A
// 32-bit clock rollover becomes one native pass instead of a giant loop.
// Statistics are recorded for diagnostics only and never feed the plan.
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <windows.h>
#include "../qqt-features/memory_patch_observer_win32_v2.h"
#include "local_operation_rate.h"
#include "local_operation_actors.h"

namespace qqt_npc_tick_rate {

constexpr uintptr_t kVTable = 0x7a1f54;
constexpr uintptr_t kTickSlot = kVTable + 0x30;      // 0x7A1F84
constexpr uintptr_t kTickOriginal = 0x5bacc0;        // NPC scene tick, ret 4
constexpr uintptr_t kAllOriginal = 0x5f3d0a;         // AI all-monsters, ret 4
constexpr uintptr_t kSingleOriginal = 0x5f3810;      // player id 1: never routed
constexpr uintptr_t kActorSceneOffset = 0x3fc;       // actor -> owning scene
constexpr uintptr_t kSceneClockOffset = 0x3838;      // scene clock == game+0x4B48
constexpr uintptr_t kAllSceneOffset = 0x4;           // controller+4 -> scene
// Second, independent NPC scheduler (Root live measurement 2026-11-06):
// the shared scene action registry at game+0x4EC0 runs 17 type-1 tasks for one
// actor context per call.  Frame driver 0x5C87B0 calls the registry processor
// 0x5F43B1 (__thiscall(controller, actor*), ret 4) from exactly two call
// sites - 0x5C8AE6 (current actor context) and 0x5C8B56 (each of the scene
// +0x134C entries) - before 0x5F3D0A/0x5B8009 in the same frame.  Only one of
// the 17 tasks (0x6112AF) is the AI think, but all 17 belong to the NPC actor
// scheduler, so gating the two callsite entries controls every NPC decision
// task while preserving the native task order.  The 0x6112AF counter is
// call-count based (JLE 5 -> the 7th qualifying call thinks; game state 8
// uses 10 -> the 12th; a think returning 9 skips the counter reset), which is
// why 256 fps produced ~3.88x the 64 fps chase count while 0x5BACC0 and
// 0x5F3D0A stayed at 64/s.  We gate the two callsites on the pure 64 Hz
// scene-clock plan and never touch that counter or any per-actor state.
constexpr uintptr_t kSchedulerOriginal = 0x5f43b1;
constexpr uintptr_t kSchedulerCallsite1 = 0x5c8ae6;
constexpr uintptr_t kSchedulerCallsite2 = 0x5c8b56;
constexpr uintptr_t kSchedulerControllerOffset = 0x4ec0;  // controller = game+0x4EC0
constexpr uintptr_t kGameElapsedOffset = 0x04;            // game+4 = frame elapsed ms
constexpr uintptr_t kGameSceneOffset = 0x1310;            // scene = game+0x1310
constexpr uintptr_t kGameClockOffset = 0x4b48;            // game clock == scene+0x3838
constexpr unsigned kSchedulerWriter = 29;                 // dedicated observer writer
constexpr uintptr_t kAllListBegin = 0x90;            // NPC vector begin
constexpr uintptr_t kAllListEnd = 0x94;              // NPC vector end
constexpr unsigned kWriter = 28;                     // dedicated observer writer
constexpr unsigned kQuantum = 64;                    // 64 Hz
constexpr unsigned kNativeMaxElapsed = 150;          // observed native bound
constexpr unsigned kPlanCapacity = 16;               // > 11 worst-case steps
constexpr unsigned kMaxListActors = 256;             // real vector bound (256 cap)
constexpr unsigned kActorCapacity = 128;
constexpr uint32_t kSnapshotVersion = 2;

static_assert(kSingleOriginal == 0x5f3810u, "single-player controller stays native");
static_assert(kSchedulerControllerOffset == 0x4ec0u, "controller is game+0x4EC0");
static_assert(kGameElapsedOffset == 4u, "game+4 carries the frame elapsed");
static_assert(kGameSceneOffset == 0x1310u, "scene is game+0x1310");

// ---------------------------------------------------------------------------
// Pure scheduler
// ---------------------------------------------------------------------------
inline uint64_t boundaryCeil(uint64_t tick) {
    // ceil(tick * 1000 / 64): integer millisecond of the tick edge.
    return (tick * 1000ull + (kQuantum - 1)) / kQuantum;
}

inline unsigned stepMs(uint64_t tick) {
    return static_cast<unsigned>(boundaryCeil(tick + 1) - boundaryCeil(tick));
}

inline uint64_t floorTicks(uint64_t clockMs) {
    return clockMs * kQuantum / 1000ull;
}

struct Plan {
    unsigned count = 0;
    bool zero = false;         // elapsed <= 0: no edge, nothing delivered
    bool wrapped = false;      // DWORD clock rollover: single native pass
    bool passthrough = false;  // elapsed outside the observed 1..150 contract
    unsigned elapsed[kPlanCapacity] = {};
};

// Pure: same (beforeClock, elapsed) always yields the same plan.
inline Plan plan(uint32_t beforeClock, int elapsed) {
    Plan result{};
    if (elapsed <= 0) {
        result.zero = true;
        return result;
    }
    const uint32_t delta = static_cast<uint32_t>(elapsed);
    if (delta > kNativeMaxElapsed) {
        // Outside the verified native contract.  Never loop over an unbounded
        // range: hand the full dt to one native call so no time is invented.
        result.count = 1;
        result.passthrough = true;
        result.elapsed[0] = delta;
        return result;
    }
    const uint64_t before = beforeClock;
    const uint64_t after = before + delta;
    if (after > 0xffffffffull) {
        // The engine clock is uint32 and wraps after ~49.7 days.  Deriving
        // first/last across the wrap would invert the range; one native pass
        // keeps continuity and cannot spin.
        result.count = 1;
        result.wrapped = true;
        result.elapsed[0] = delta;
        return result;
    }
    const uint64_t first = floorTicks(before);
    const uint64_t last = floorTicks(after);
    if (last <= first) return result;  // no 64 Hz edge inside this frame
    const uint64_t count = last - first;
    if (count > kPlanCapacity) {
        // Defensive only; the native elapsed bound above makes this unreachable.
        result.count = 1;
        result.passthrough = true;
        result.elapsed[0] = delta;
        return result;
    }
    result.count = static_cast<unsigned>(count);
    for (uint64_t i = 0; i < count; ++i) result.elapsed[i] = stepMs(first + i);
    return result;
}

// The own-operation scene dispatcher already selects the floor-quantised
// 15,31,46,...ms world edges. Applying the legacy ceil plan to that world
// step skips eight NPC updates and doubles eight others each second. Keep
// the existing plan for ordinary frame modes and historical replay, and use
// this matching phase only for the 1024-operation context.
inline Plan operationPlan(uint32_t beforeClock, int elapsed) {
    Plan result=plan(beforeClock,elapsed);
    if(result.zero || result.wrapped || result.passthrough) return result;
    const uint64_t first=qqt_local_operation_rate::worldOrdinal(beforeClock);
    const uint64_t last=qqt_local_operation_rate::worldOrdinal(beforeClock+static_cast<uint32_t>(elapsed));
    result={};
    if(last<=first) return result;
    const uint64_t count=last-first;
    if(count>kPlanCapacity) {
        result.count=1;result.passthrough=true;result.elapsed[0]=static_cast<unsigned>(elapsed);
        return result;
    }
    result.count=static_cast<unsigned>(count);
    for(unsigned i=0;i<result.count;++i) {
        const uint64_t tick=first+i;
        result.elapsed[i]=static_cast<unsigned>((tick+1)*1000/kQuantum-tick*1000/kQuantum);
    }
    return result;
}

// ---------------------------------------------------------------------------
// Statistics (diagnostics only; never read by plan())
// ---------------------------------------------------------------------------
struct SceneStats {
    uint64_t calls = 0;        // NPC tick invocations seen by the hook
    uint64_t steps = 0;        // native 0x5BACC0 calls issued
    uint64_t skipped = 0;      // invocations with no due 64 Hz edge
    uint64_t zero = 0;         // skipped because elapsed <= 0
    uint64_t passthrough = 0;  // elapsed outside 1..150, one native call
    uint64_t wrapped = 0;      // 32-bit clock rollover, one native call
    uint64_t unsupported = 0;  // no owning scene pointer, native passthrough
    uint64_t passedMs = 0;     // sum of dt handed to 0x5BACC0
    uint32_t actors = 0;       // distinct actor pointers recorded
    uint32_t lastClock = 0;    // beforeClock of the last invocation
    uint32_t lastStepMs = 0;
};

// Statistics for the shared NPC scheduler gate (two 0x5F43B1 callsites).
// Diagnostics only; they never feed the gate decision.
struct SchedulerStats {
    uint64_t calls = 0;        // gated callsite entries seen
    uint64_t passed = 0;       // whole-frame NPC dispatch allowed
    uint64_t skipped = 0;      // whole-frame NPC dispatch skipped (no 64 Hz edge)
    uint64_t noEdge = 0;       // skipped because plan() had no due edge
    uint64_t passthrough = 0;  // non-NPC actor: native at every selected frame
    uint64_t unsupported = 0;  // bad game/scene relation: native
    uint64_t inside = 0;       // reentrant call: native
    uint64_t wrap = 0;         // 32-bit clock rollover: one native pass
    uint32_t lastClock = 0;    // pre-frame scene clock
    int32_t lastElapsed = 0;   // game+4 frame elapsed
    uint32_t lastFps = 0;      // active frame cap reported by Hooks
};

struct AiStats {
    uint64_t frames = 0;          // runAll invocations
    uint64_t disabledFrames = 0;  // hook not installed: native passthrough
    uint64_t steps = 0;           // native 0x5F3D0A calls issued
    uint64_t passedMs = 0;        // sum of dt handed to 0x5F3D0A
    uint64_t skippedFrames = 0;   // no due edge (or elapsed <= 0)
    uint64_t emptyFrames = 0;     // pure but empty NPC list: one native call
    uint64_t refusedFrames = 0;   // mixed/unsupported: one native passthrough
    uint64_t wrapFrames = 0;
    uint64_t passthroughFrames = 0;
    uint32_t refusalScene = 0;    // controller+4 unreadable / null
    uint32_t refusalClock = 0;    // scene+0x3838 unreadable
    uint32_t refusalList = 0;     // list range/unreadable
    uint32_t refusalNonNpc = 0;   // an entry's vtable is not 0x7A1F54
    uint32_t listActors = 0;      // actors in the last accepted pure list
    uint32_t lastClock = 0;
    uint32_t lastStepMs = 0;
};

struct ActorStat {
    const void* actor = nullptr;
    uint32_t id = 0;           // uint16 at NPC+0x328, widened for the snapshot
    int32_t aiClass = 0;       // NPC+0x8A8 state snapshot
    uint32_t firstClock = 0;
    uint32_t lastClock = 0;
    uint64_t ticks = 0;        // native 0x5BACC0 calls for this actor
    uint64_t passedMs = 0;
    uint32_t lastStepMs = 0;
};

using Tick = void(__thiscall*)(void*, int);
using TickAll = void(__thiscall*)(void*, int);  // 0x5F3D0A passes this in ecx

struct Hooks {
    void (*trace)(const char*) = nullptr;
    // Active frame cap of this process (64/128/256/512).  The header never reads
    // INI or engine memory itself: features.cpp supplies the in-memory value.
    // 0/unknown means "native passthrough" and is fail-safe.
    unsigned (*activeFPS)() = nullptr;
    // Old full-checkpoint journals recorded the legacy ceil NPC phase.
    // Root binds this to the checkpoint's actual package-version/lifecycle
    // predicate; a live game or new journal always uses the matching phase.
    bool (*legacy1024Cadence)() = nullptr;
};

struct State {
    bool enabled = false;
    bool installAttempted = false;
    unsigned installCode = 0;
    bool sceneInside = false;
    bool allInside = false;
    bool schedulerEnabled = false;
    bool schedulerInside = false;
    bool schedulerInstallAttempted = false;
    unsigned schedulerInstallCode = 0;
    DWORD summaryTick = 0;
    SceneStats scene{};
    AiStats aiAll{};
    SchedulerStats scheduler{};
    ActorStat actors[kActorCapacity] = {};
    uint32_t actorCount = 0;
    uint64_t actorOverflow = 0;
    Hooks hooks{};
};
inline State state;

inline Plan planForActiveCadence(uint32_t beforeClock,int elapsed,unsigned fps) {
    if(fps!=qqt_local_operation_rate::kOperationHz) return plan(beforeClock,elapsed);
    const bool legacy=state.hooks.legacy1024Cadence && state.hooks.legacy1024Cadence();
    return !legacy
        ? operationPlan(beforeClock,elapsed) : plan(beforeClock,elapsed);
}
inline Plan planForActiveCadence(uint32_t beforeClock,int elapsed) {
    return planForActiveCadence(beforeClock,elapsed,state.hooks.activeFPS?state.hooks.activeFPS():0u);
}

template <class T>
inline T readAt(const void* base, size_t offset) {
    T value{};
    if (base) std::memcpy(&value, static_cast<const unsigned char*>(base) + offset, sizeof(value));
    return value;
}

inline bool plausiblePointer(uint32_t value) {
    return value >= 0x10000u && value < 0x7ffe0000u && (value & 3u) == 0;
}

struct ListProbe {
    bool pure = false;
    const char* reason = "";
    unsigned count = 0;
    uint32_t begin = 0;
    uint32_t end = 0;
};

// The list is read with plain loads on the game/UI thread, the same way the
// native 0x5F3D0A walks it (Root verified controller+4=scene and the
// +0x90/+0x94 NPC vector).  No ReadProcessMemory syscall is issued per NPC
// per frame; only bounded, plausibility-checked plain reads are used, and an
// implausible range is refused back to the native controller.
inline ListProbe probeAllList(void* controller) {
    ListProbe probe;
    if (!controller) {
        probe.reason = "list-unreadable";
        return probe;
    }
    const uint32_t begin = readAt<uint32_t>(controller, kAllListBegin);
    const uint32_t end = readAt<uint32_t>(controller, kAllListEnd);
    probe.begin = begin;
    probe.end = end;
    if (!begin && !end) {
        probe.pure = true;
        probe.reason = "empty";
        return probe;
    }
    if (!plausiblePointer(begin) || !plausiblePointer(end) || end < begin || ((end - begin) & 3u) != 0 ||
        (end - begin) / 4u > kMaxListActors) {
        probe.reason = "list-range";
        return probe;
    }
    const unsigned count = (end - begin) / 4u;
    for (unsigned i = 0; i < count; ++i) {
        const uint32_t actor = readAt<uint32_t>(reinterpret_cast<const void*>(static_cast<uintptr_t>(begin) + i * 4u), 0);
        if (!plausiblePointer(actor) || readAt<uint32_t>(reinterpret_cast<const void*>(static_cast<uintptr_t>(actor)), 0) != kVTable) {
            probe.reason = plausiblePointer(actor) ? "non-npc" : "actor-unreadable";
            return probe;
        }
    }
    probe.pure = true;
    probe.count = count;
    probe.reason = "ok";
    return probe;
}

inline ActorStat* actorRecord(void* actor, uint32_t clock) {
    for (uint32_t i = 0; i < state.actorCount; ++i) {
        if (state.actors[i].actor == actor) return &state.actors[i];
    }
    if (state.actorCount >= kActorCapacity) {
        ++state.actorOverflow;
        return nullptr;
    }
    ActorStat* record = &state.actors[state.actorCount++];
    record->actor = actor;
    record->id = readAt<uint16_t>(actor, 0x328);
    record->aiClass = readAt<int32_t>(actor, 0x8a8);
    record->firstClock = clock;
    record->lastClock = clock;
    ++state.scene.actors;
    return record;
}

// Deliver the plan for one actor.  Kept separate from the vtable wrapper so
// the offline test can drive the exact same scheduling path.
inline void deliver(void* actor, uint32_t beforeClock, int elapsed, Tick original) {
    SceneStats& stats = state.scene;
    ++stats.calls;
    stats.lastClock = beforeClock;
    ActorStat* record = actorRecord(actor, beforeClock);
    const Plan steps = planForActiveCadence(beforeClock, elapsed);
    if (steps.count == 0) {
        ++stats.skipped;
        if (steps.zero) ++stats.zero;
        return;
    }
    if (steps.passthrough) ++stats.passthrough;
    if (steps.wrapped) ++stats.wrapped;
    for (unsigned i = 0; i < steps.count; ++i) {
        const unsigned dt = steps.elapsed[i];
        ++stats.steps;
        stats.passedMs += dt;
        stats.lastStepMs = dt;
        if (record) {
            ++record->ticks;
            record->passedMs += dt;
            record->lastStepMs = dt;
            record->lastClock = beforeClock;
        }
        original(actor, static_cast<int>(dt));
    }
}

using Scheduler = void(__thiscall*)(void*, void*);

// Pure whole-frame gate for the shared NPC scheduler.  The two patched
// callsites (0x5C8AE6 / 0x5C8B56) run before SceneTick, so game+0x4B48 still
// holds the pre-frame clock and game+4 holds this frame's elapsed.  plan() is
// a pure function of those two values: every NPC actor dispatched in the same
// frame sees the same answer, and no per-actor state, counter or substep is
// kept.  Players and every non-NPC actor take the native call untouched.
inline void deliverScheduler(void* controller, void* actor, unsigned fps, uint32_t clock,
                             int elapsed, Scheduler original) {
    SchedulerStats& stats = state.scheduler;
    ++stats.calls;
    stats.lastClock = clock;
    stats.lastElapsed = elapsed;
    stats.lastFps = fps;
    if (state.schedulerInside) {
        ++stats.inside;
        original(controller, actor);
        return;
    }
    auto native = [&]() {
        state.schedulerInside = true;
        original(controller, actor);
        state.schedulerInside = false;
    };
    if (!controller) {
        ++stats.unsupported;
        native();
        return;
    }
    if (!state.schedulerEnabled || !actor || !controller) {
        ++stats.unsupported;
        native();
        return;
    }
    void* game = static_cast<unsigned char*>(controller) - kSchedulerControllerOffset;
    const bool localOperation = fps == 1024u;
    const uint32_t actorTable = readAt<uint32_t>(actor, 0);
    const bool monster = actorTable == kVTable || actorTable == qqt_local_operation_actors::kCompetitiveBoss;
    const bool knownActor = monster || qqt_local_operation_actors::player(actorTable);
    if ((!localOperation && !monster) ||
        (localOperation && (!knownActor || actor == readAt<void*>(game, 0x4b34)))) {
        ++stats.passthrough;
        native();
        return;
    }
    if (readAt<void*>(actor, kActorSceneOffset) !=
            static_cast<unsigned char*>(game) + kGameSceneOffset) {
        ++stats.unsupported;
        native();
        return;
    }
    if (fps != 128u && fps != 256u && fps != 512u && fps != 1024u) {
        // Keep the original 64 menu cadence and unknown caps exactly native.
        // Classify these NPC passes separately from the player's passes so
        // read-only diagnostics measure both sides at every selected rate.
        ++stats.passed;
        native();
        return;
    }
    const Plan steps = planForActiveCadence(clock, elapsed, fps);
    if (steps.count == 0) {
        ++stats.skipped;
        ++stats.noEdge;
        return;
    }
    if (steps.wrapped) ++stats.wrap;
    ++stats.passed;
    if (localOperation && !steps.passthrough && !steps.wrapped) {
        // Action handlers take no elapsed argument. During a 64 Hz dispatch
        // they must read a 64 Hz dt, not the most recent 0/1 ms local substep.
        unsigned worldElapsed = 0;
        for (unsigned i = 0; i < steps.count; ++i) worldElapsed += steps.elapsed[i];
        const int32_t saved = readAt<int32_t>(game, kGameElapsedOffset);
        auto* elapsedField = reinterpret_cast<int32_t*>(static_cast<unsigned char*>(game) + kGameElapsedOffset);
        *elapsedField = static_cast<int32_t>(worldElapsed);
        native();
        *elapsedField = saved;
        return;
    }
    native();
}

// Replaces the two 5-byte `call 0x5F43B1` instructions.  __fastcall mirrors
// __thiscall(controller=ecx, actor=stack) and returns with ret 4, exactly like
// the original 0x5F43B1.
inline void __fastcall npcScheduler(void* controller, void* /*edx*/, void* actor) {
    Scheduler original = reinterpret_cast<Scheduler>(kSchedulerOriginal);
    if (!state.schedulerEnabled) {
        ++state.scheduler.passthrough;
        original(controller, actor);
        return;
    }
    const unsigned fps = state.hooks.activeFPS ? state.hooks.activeFPS() : 0u;
    void* game = controller ? static_cast<unsigned char*>(controller) - kSchedulerControllerOffset : nullptr;
    if (!game) {
        ++state.scheduler.unsupported;
        original(controller, actor);
        return;
    }
    deliverScheduler(controller, actor, fps, readAt<uint32_t>(game, kGameClockOffset),
                     readAt<int32_t>(game, kGameElapsedOffset), original);
}

inline void summarize() {
    if (!state.hooks.trace) return;
    const DWORD now = GetTickCount();
    if (!state.summaryTick) {
        state.summaryTick = now;
        return;
    }
    if (now - state.summaryTick < 5000) return;
    state.summaryTick = now;
    char text[320];
    const SceneStats& s = state.scene;
    const AiStats& a = state.aiAll;
    std::snprintf(text, sizeof(text),
        "npc-rate scene calls=%llu steps=%llu skip=%llu zero=%llu pass=%llu wrap=%llu unsup=%llu ms=%llu actors=%u clock=%u"
        " | ai-all frames=%llu steps=%llu skip=%llu refuse=%llu empty=%llu disabled=%llu ms=%llu list=%u"
        " | sched calls=%llu pass=%llu skip=%llu other=%llu unsup=%llu inside=%llu wrap=%llu fps=%u clock=%u dt=%d",
        static_cast<unsigned long long>(s.calls), static_cast<unsigned long long>(s.steps),
        static_cast<unsigned long long>(s.skipped), static_cast<unsigned long long>(s.zero),
        static_cast<unsigned long long>(s.passthrough), static_cast<unsigned long long>(s.wrapped),
        static_cast<unsigned long long>(s.unsupported), static_cast<unsigned long long>(s.passedMs),
        s.actors, s.lastClock,
        static_cast<unsigned long long>(a.frames), static_cast<unsigned long long>(a.steps),
        static_cast<unsigned long long>(a.skippedFrames), static_cast<unsigned long long>(a.refusedFrames),
        static_cast<unsigned long long>(a.emptyFrames), static_cast<unsigned long long>(a.disabledFrames),
        static_cast<unsigned long long>(a.passedMs), a.listActors,
        static_cast<unsigned long long>(state.scheduler.calls), static_cast<unsigned long long>(state.scheduler.passed),
        static_cast<unsigned long long>(state.scheduler.skipped), static_cast<unsigned long long>(state.scheduler.passthrough),
        static_cast<unsigned long long>(state.scheduler.unsupported), static_cast<unsigned long long>(state.scheduler.inside),
        static_cast<unsigned long long>(state.scheduler.wrap), state.scheduler.lastFps,
        state.scheduler.lastClock, state.scheduler.lastElapsed);
    state.hooks.trace(text);
}

// Replaces NPC vtable+0x30 only.  __fastcall mirrors __thiscall(ecx=actor,
// stack=elapsed) and returns with ret 4, like 0x5BACC0.
inline void __fastcall npcSceneTick(void* actor, void* /*edx*/, int elapsed) {
    if (!state.enabled || state.sceneInside) {
        reinterpret_cast<Tick>(kTickOriginal)(actor, elapsed);
        return;
    }
    void* scene = readAt<void*>(actor, kActorSceneOffset);
    if (!scene) {
        ++state.scene.unsupported;
        reinterpret_cast<Tick>(kTickOriginal)(actor, elapsed);
        return;
    }
    const uint32_t afterClock = readAt<uint32_t>(scene, kSceneClockOffset);
    const uint32_t beforeClock = afterClock - static_cast<uint32_t>(elapsed);
    state.sceneInside = true;
    deliver(actor, beforeClock, elapsed, reinterpret_cast<Tick>(kTickOriginal));
    state.sceneInside = false;
    summarize();
}

inline void aiPassNative(void* controller, int elapsed, TickAll original, AiStats& ai) {
    ++ai.steps;
    ai.passedMs += elapsed > 0 ? static_cast<uint32_t>(elapsed) : 0u;
    ai.lastStepMs = elapsed > 0 ? static_cast<uint32_t>(elapsed) : 0u;
    original(controller, elapsed);
}

// Wraps 0x5F3D0A.  Only a list that provably contains nothing but NPC actors
// (vtable 0x7A1F54) is stepped at 64 Hz; any mixed/unknown state is passed to
// the native controller exactly once per frame, matching the old behaviour.
inline void runAll(void* controller, int elapsed, TickAll original = reinterpret_cast<TickAll>(kAllOriginal)) {
    AiStats& ai = state.aiAll;
    ++ai.frames;
    if (!state.enabled) {
        // The NPC vtable hook is not installed.  AI must not be down-clocked
        // on its own: keep the exact native per-frame behaviour.
        ++ai.disabledFrames;
        aiPassNative(controller, elapsed, original, ai);
        return;
    }
    if (state.allInside) {
        ++ai.refusedFrames;
        ++ai.refusalScene;
        aiPassNative(controller, elapsed, original, ai);
        return;
    }
    if (elapsed <= 0) {
        ++ai.skippedFrames;
        return;
    }
    void* scene = controller ? readAt<void*>(controller, kAllSceneOffset) : nullptr;
    if (!scene) {
        ++ai.refusedFrames;
        ++ai.refusalScene;
        aiPassNative(controller, elapsed, original, ai);
        return;
    }
    const uint32_t beforeClock = readAt<uint32_t>(scene, kSceneClockOffset);
    const ListProbe probe = probeAllList(controller);
    if (!probe.pure) {
        ++ai.refusedFrames;
        if (std::strcmp(probe.reason, "non-npc") == 0) ++ai.refusalNonNpc;
        else ++ai.refusalList;
        aiPassNative(controller, elapsed, original, ai);
        return;
    }
    ai.listActors = probe.count;
    if (probe.count == 0) {
        ++ai.emptyFrames;
        aiPassNative(controller, elapsed, original, ai);
        return;
    }
    const Plan steps = planForActiveCadence(beforeClock, elapsed);
    if (steps.count == 0) {
        ++ai.skippedFrames;
        ai.lastClock = beforeClock;
        return;
    }
    if (steps.wrapped) ++ai.wrapFrames;
    if (steps.passthrough) ++ai.passthroughFrames;
    state.allInside = true;
    for (unsigned i = 0; i < steps.count; ++i) {
        const unsigned dt = steps.elapsed[i];
        ++ai.steps;
        ai.passedMs += dt;
        ai.lastStepMs = dt;
        ai.lastClock = beforeClock;
        original(controller, static_cast<int>(dt));
    }
    state.allInside = false;
}

// ---------------------------------------------------------------------------
// Read-only snapshot: Root wires this into Python later.
// ---------------------------------------------------------------------------
struct Snapshot {
    uint32_t version = 0;
    uint32_t size = 0;
    uint32_t installed = 0;
    uint32_t installCode = 0;
    uint32_t actorCount = 0;
    uint32_t actorCapacity = 0;
    uint64_t actorOverflow = 0;
    uint32_t schedulerInstalled = 0;
    uint32_t schedulerInstallCode = 0;
    SceneStats scene{};
    AiStats aiAll{};
    SchedulerStats scheduler{};
    ActorStat actors[kActorCapacity] = {};
};

inline Snapshot snapshot() {
    Snapshot copy;
    copy.version = kSnapshotVersion;
    copy.size = static_cast<uint32_t>(sizeof(Snapshot));
    copy.installed = state.enabled ? 1u : 0u;
    copy.installCode = state.installCode;
    copy.actorCount = state.actorCount;
    copy.actorCapacity = kActorCapacity;
    copy.actorOverflow = state.actorOverflow;
    copy.schedulerInstalled = state.schedulerEnabled ? 1u : 0u;
    copy.schedulerInstallCode = state.schedulerInstallCode;
    copy.scene = state.scene;
    copy.aiAll = state.aiAll;
    copy.scheduler = state.scheduler;
    for (uint32_t i = 0; i < state.actorCount; ++i) copy.actors[i] = state.actors[i];
    return copy;
}

extern "C" __declspec(dllexport) unsigned __cdecl QqtNpcTickRateSnapshot(void* output, unsigned capacity) {
    if (!output || capacity < sizeof(Snapshot)) return 0;
    const Snapshot copy = snapshot();
    std::memcpy(output, &copy, sizeof(copy));
    return static_cast<unsigned>(sizeof(copy));
}

// ---------------------------------------------------------------------------
// Installation: dedicated writer 28, strict original-value check, and an
// explicit failure (never a claimed success) if the protection restore fails.
// ---------------------------------------------------------------------------
inline bool install(Hooks hooks) {
    if (state.enabled) return true;
    state.hooks = hooks;
    if (state.installAttempted) return false;
    state.installAttempted = true;
    auto fail = [](unsigned code, const char* reason) {
        state.installCode = code;
        if (state.hooks.trace) {
            char text[192];
            std::snprintf(text, sizeof(text),
                "npc-rate install FAILED code=%u reason=%s slot=%x expected=%x writer=%u",
                code, reason, static_cast<unsigned>(kTickSlot), static_cast<unsigned>(kTickOriginal), kWriter);
            state.hooks.trace(text);
        }
        return false;
    };
    if (reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)) != 0x400000) return fail(1, "wrong-base");
    uintptr_t current = 0;
    if (!QqtMemoryPatchObservationV2::ReadOwn(reinterpret_cast<const void*>(kTickSlot), &current, sizeof(current)))
        return fail(2, "slot-unreadable");
    if (current != kTickOriginal) return fail(3, "slot-mismatch");
    const uintptr_t replacement = reinterpret_cast<uintptr_t>(&npcSceneTick);
    QqtMemoryPatchObservationV2::WriteGuard guard(kWriter, reinterpret_cast<void*>(kTickSlot),
                                                  &replacement, sizeof(replacement));
    DWORD oldProtect = 0;
    if (!VirtualProtect(reinterpret_cast<void*>(kTickSlot), sizeof(uintptr_t), PAGE_READWRITE, &oldProtect))
        return fail(4, "protect-readwrite");
    *reinterpret_cast<uintptr_t*>(kTickSlot) = replacement;
    FlushInstructionCache(GetCurrentProcess(), reinterpret_cast<void*>(kTickSlot), sizeof(uintptr_t));
    uintptr_t written = 0;
    const bool verified = QqtMemoryPatchObservationV2::ReadOwn(
                              reinterpret_cast<const void*>(kTickSlot), &written, sizeof(written)) &&
                          written == replacement;
    DWORD unused = 0;
    const BOOL restored = VirtualProtect(reinterpret_cast<void*>(kTickSlot), sizeof(uintptr_t), oldProtect, &unused);
    if (!verified || !restored) {
        // Roll the slot back while the page can still be made writable, then
        // restore the original protection again.  The observer entry is closed
        // as failed; install() reports false either way.
        DWORD writable = 0;
        if (VirtualProtect(reinterpret_cast<void*>(kTickSlot), sizeof(uintptr_t), PAGE_READWRITE, &writable)) {
            *reinterpret_cast<uintptr_t*>(kTickSlot) = kTickOriginal;
            FlushInstructionCache(GetCurrentProcess(), reinterpret_cast<void*>(kTickSlot), sizeof(uintptr_t));
            DWORD again = 0;
            VirtualProtect(reinterpret_cast<void*>(kTickSlot), sizeof(uintptr_t), oldProtect, &again);
        }
        guard.Complete(false);
        return fail(verified ? 5 : 6, verified ? "protect-restore" : "write-verify");
    }
    guard.Complete(TRUE);
    state.enabled = true;
    state.installCode = 0;
    if (state.hooks.trace) {
        char text[192];
        std::snprintf(text, sizeof(text),
            "npc-rate installed slot=%x original=%x replacement=%x writer=%u npc_hz=64 player=menu single=native",
            static_cast<unsigned>(kTickSlot), static_cast<unsigned>(kTickOriginal),
            static_cast<unsigned>(replacement), kWriter);
        state.hooks.trace(text);
    }
    return true;
}

// ---------------------------------------------------------------------------
// Shared NPC scheduler hook: the two `call 0x5F43B1` instructions at
// 0x5C8AE6 / 0x5C8B56, writer 29 (two 5-byte callsite descriptors).  Separate
// from the NPC vtable slot above so a failure here leaves both the primary
// path and the untouched native scheduler behaviour in place.
// ---------------------------------------------------------------------------
inline bool installScheduler(Hooks hooks) {
    if (!hooks.trace) hooks.trace = state.hooks.trace;
    state.hooks = hooks;
    if (state.schedulerEnabled) return true;
    if (state.schedulerInstallAttempted) return false;
    state.schedulerInstallAttempted = true;
    auto fail = [](unsigned code, const char* reason, uintptr_t site) {
        state.schedulerInstallCode = code;
        if (state.hooks.trace) {
            char text[208];
            std::snprintf(text, sizeof(text),
                "npc-rate scheduler-install FAILED code=%u reason=%s site=%x expected=%x writer=%u",
                code, reason, static_cast<unsigned>(site), static_cast<unsigned>(kSchedulerOriginal),
                kSchedulerWriter);
            state.hooks.trace(text);
        }
        return false;
    };
    if (reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)) != 0x400000) return fail(1, "wrong-base", 0);
    const uintptr_t sites[2] = {kSchedulerCallsite1, kSchedulerCallsite2};
    const uintptr_t replacement = reinterpret_cast<uintptr_t>(&npcScheduler);
    auto buildCall = [](uintptr_t site, uintptr_t target, unsigned char out[5]) {
        out[0] = 0xe8;
        const int64_t delta = static_cast<int64_t>(target) - static_cast<int64_t>(site) - 5;
        if (delta < INT32_MIN || delta > INT32_MAX) return false;
        const int32_t displacement = static_cast<int32_t>(delta);
        std::memcpy(out + 1, &displacement, sizeof(displacement));
        return true;
    };
    unsigned char wrapperCall[2][5] = {};
    unsigned char originalCall[2][5] = {};
    for (unsigned i = 0; i < 2; ++i) {
        if (!buildCall(sites[i], replacement, wrapperCall[i])) return fail(5, "veneer-out-of-range", sites[i]);
        if (!buildCall(sites[i], kSchedulerOriginal, originalCall[i]))
            return fail(6, "original-out-of-range", sites[i]);
    }
    // Verify BOTH callsites before changing either one.
    for (unsigned i = 0; i < 2; ++i) {
        unsigned char current[5] = {};
        if (!QqtMemoryPatchObservationV2::ReadOwn(reinterpret_cast<const void*>(sites[i]), current, sizeof(current)))
            return fail(2, "callsite-unreadable", sites[i]);
        if (std::memcmp(current, originalCall[i], sizeof(current)) != 0)
            return fail(3, "callsite-mismatch", sites[i]);
    }
    // Rollback restores every site touched so far (including the failing one),
    // so a partial install can never leave one callsite redirected while the
    // wrapper is reported disabled.
    auto rollback = [&](unsigned upto) {
        for (unsigned j = 0; j < 2 && j <= upto; ++j) {
            unsigned char current[5] = {};
            if (!QqtMemoryPatchObservationV2::ReadOwn(reinterpret_cast<const void*>(sites[j]), current,
                                                      sizeof(current)) ||
                std::memcmp(current, wrapperCall[j], sizeof(current)) != 0)
                continue;
            DWORD writable = 0;
            if (!VirtualProtect(reinterpret_cast<void*>(sites[j]), sizeof(current), PAGE_EXECUTE_READWRITE,
                                &writable))
                continue;
            std::memcpy(reinterpret_cast<void*>(sites[j]), originalCall[j], sizeof(originalCall[j]));
            FlushInstructionCache(GetCurrentProcess(), reinterpret_cast<void*>(sites[j]), sizeof(originalCall[j]));
            DWORD again = 0;
            VirtualProtect(reinterpret_cast<void*>(sites[j]), sizeof(current), writable, &again);
        }
    };
    for (unsigned i = 0; i < 2; ++i) {
        const uintptr_t site = sites[i];
        QqtMemoryPatchObservationV2::WriteGuard guard(kSchedulerWriter, reinterpret_cast<void*>(site),
                                                      wrapperCall[i], sizeof(wrapperCall[i]));
        DWORD oldProtect = 0;
        if (!VirtualProtect(reinterpret_cast<void*>(site), sizeof(wrapperCall[i]), PAGE_EXECUTE_READWRITE,
                            &oldProtect)) {
            guard.Complete(false);
            rollback(i);
            return fail(7, "protect-readwrite", site);
        }
        std::memcpy(reinterpret_cast<void*>(site), wrapperCall[i], sizeof(wrapperCall[i]));
        FlushInstructionCache(GetCurrentProcess(), reinterpret_cast<void*>(site), sizeof(wrapperCall[i]));
        unsigned char written[5] = {};
        const bool verified = QqtMemoryPatchObservationV2::ReadOwn(reinterpret_cast<const void*>(site), written,
                                                                  sizeof(written)) &&
                              std::memcmp(written, wrapperCall[i], sizeof(written)) == 0;
        DWORD unused = 0;
        const BOOL restored = VirtualProtect(reinterpret_cast<void*>(site), sizeof(wrapperCall[i]), oldProtect,
                                             &unused);
        if (!verified || !restored) {
            guard.Complete(false);
            rollback(i);
            return fail(verified ? 9 : 8, verified ? "protect-restore" : "write-verify", site);
        }
        guard.Complete(TRUE);
    }
    state.schedulerEnabled = true;
    state.schedulerInstallCode = 0;
    if (state.hooks.trace) {
        char text[208];
        std::snprintf(text, sizeof(text),
            "npc-rate scheduler-installed site1=%x site2=%x replacement=%x writer=%u npc_actor=%x rule=64hz-plan player=native",
            static_cast<unsigned>(kSchedulerCallsite1), static_cast<unsigned>(kSchedulerCallsite2),
            static_cast<unsigned>(replacement), kSchedulerWriter, static_cast<unsigned>(kVTable));
        state.hooks.trace(text);
    }
    return true;
}

}  // namespace qqt_npc_tick_rate
