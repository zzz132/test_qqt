// Own-process field/Win32 seams around extracted production gate functions.
// No client, game DLL, foreground change, input injection or native address call.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include "local_operation_rate.h"
#include "local_operation_actors.h"
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <atomic>

static int64_t fakeNow = 100000, wakeAt = 0;
static unsigned timers = 0, waits = 0, counterCalls = 0, nativeLayerCalls = 0;
static unsigned currentGameReads = 0, editReads = 0, foregroundReads = 0;
static DWORD ownedThread = 7, foregroundPid = 42;
static bool editing = false, revokeOnWait = false, revokeOnCounter = false;
static unsigned failures = 0, checks = 0;
static void need(bool ok, const char* name) {
    ++checks;
    if (!ok) { ++failures; std::printf("FAIL %s\n", name); }
}
static BOOL WINAPI ownedCounter(LARGE_INTEGER* out) {
    ++counterCalls;
    if (revokeOnCounter) { foregroundPid = 0; revokeOnCounter = false; }
    out->QuadPart = fakeNow; return TRUE;
}
static BOOL WINAPI ownedArm(HANDLE, const LARGE_INTEGER* due, LONG, PTIMERAPCROUTINE, LPVOID, BOOL) {
    ++timers; wakeAt = fakeNow + (-due->QuadPart + 9) / 10; return TRUE;
}
static DWORD WINAPI ownedWait(HANDLE, DWORD) {
    ++waits;
    if (fakeNow < wakeAt) fakeNow = wakeAt;
    if (revokeOnWait) foregroundPid = 0;
    return WAIT_OBJECT_0;
}
static void WINAPI ownedSleep(DWORD ms) { fakeNow += int64_t(ms) * 1000; }
static DWORD WINAPI ownedThreadId() { return ownedThread; }
static HWND WINAPI ownedForeground() { ++foregroundReads; return reinterpret_cast<HWND>(uintptr_t(1)); }
static DWORD WINAPI ownedWindowPid(HWND, DWORD* pid) { *pid = foregroundPid; return 1; }
static DWORD WINAPI ownedProcessId() { return 42; }

namespace qqt_practice_frame_timing {
using Tick = DWORD(WINAPI*)();
inline DWORD WINAPI clientTick() { return static_cast<DWORD>(fakeNow / 1000); }
inline DWORD WINAPI otherTick() { return 0; }
inline Tick ownedTickSlot = &clientTick;
inline uintptr_t kTickSlot = reinterpret_cast<uintptr_t>(&ownedTickSlot);
struct State {
    bool enabled = true;
    DWORD uiThread = 7, frameMs = 777;
    int64_t frequency = 1000000;
    int64_t origin = 0;
    struct Elapsed {
        uint64_t load(std::memory_order) const { return static_cast<uint64_t>(fakeNow / 1000); }
    } lastElapsed;
    int64_t operationCostTicks = 0;
    bool (*operationLightThrough)(int64_t) = nullptr;
    int64_t operationLightCostTicks = 0;
    bool operationCompletedLight = false;
    unsigned operationWaitTailUs = 0;
    int64_t (*operationNext)(int64_t) = nullptr;
    void (*operationPump)() = nullptr;
    bool operationPumping = false;
    HANDLE timer = reinterpret_cast<HANDLE>(uintptr_t(1));
};
inline State state;
inline DWORD wallMs() { return static_cast<DWORD>(fakeNow / 1000); }
}
inline volatile unsigned char qqtPracticeFrameActive = 0;
namespace practice_checkpoint {
enum class Phase { Idle, Rebuild, Replay, Verify, Failed, PlaybackHold };
inline Phase value = Phase::Idle;
inline bool g_watchOnly = false;
inline Phase phase() { return value; }
}
alignas(16) static unsigned char gameBytes[0x5000], layerBytes[0x57008];
alignas(16) static unsigned char actorBytes[0x1000], statsBytes[0x500];
static void* fixtureGame = gameBytes;
static bool localOperationEnabled = true;
static unsigned localOperationMode = 1;
static uint64_t localOperationSceneGeneration = 1;
static void* localOperationConstructedGame = gameBytes;
static qqt_local_operation_rate::Deadline localOperationDeadline;
static qqt_local_operation_rate::LayerClock localOperationLayerClock;
struct LocalOperationCounters { uint64_t extra = 0, local = 0, localMs = 0; };
static LocalOperationCounters localOperationCounters;
[[maybe_unused]] static void* localOperationFullGame = nullptr;
[[maybe_unused]] static void* localOperationFullActor = nullptr;
[[maybe_unused]] static int localOperationLocalElapsed = 0;
static uint64_t localOperationHUDCompleted = 0;
static unsigned nativePlayerCalls = 0;
using OneArg = void(*)(void*, int);
static void ownedPlayerTick(void*, int) { ++nativePlayerCalls; }
template<class T> static T native(uintptr_t address) {
    need(address == 0x5b9f1c, "actual PlayerTick retains the verified native entry");
    return &ownedPlayerTick;
}
namespace qqt_local_operation_diagnostics { enum class Channel { Player, World }; }
static void localOperationTimingCompleted(qqt_local_operation_diagnostics::Channel, void*, uint64_t) {}
template<class T> static T& field(void* object, size_t offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
static void* currentGame() { ++currentGameReads; return fixtureGame; }
static void* clientLayer() { return layerBytes; }
static bool practiceMp4EditFocusNative() { ++editReads; return editing; }
static void __fastcall localOperationLayerTick(void* object, void*, int elapsed) {
    need(object == clientLayer(), "native layer boundary receives the actual layer object");
    need(elapsed == 0 || elapsed == 150, "native layer boundary retains its original elapsed fallback");
    // The real LayerTick has this same Deadline gate before calling native.
    // Native execution itself remains an owned counter in this test.
    if (localOperationMode != 2) {
        if (!localOperationDeadline.due(fakeNow)) return;
        localOperationDeadline.consumed(fakeNow);
    } else localOperationDeadline.reset();
    ++nativeLayerCalls;
}

#define QueryPerformanceCounter ownedCounter
#define SetWaitableTimer ownedArm
#define WaitForSingleObject ownedWait
#define Sleep ownedSleep
#define GetCurrentThreadId ownedThreadId
#define GetForegroundWindow ownedForeground
#define GetWindowThreadProcessId ownedWindowPid
#define GetCurrentProcessId ownedProcessId

// <ACTUAL-FUNCTIONS>

static void reset() {
    fakeNow = 100000; wakeAt = 0;
    timers = waits = counterCalls = nativeLayerCalls = 0;
    currentGameReads = editReads = foregroundReads = 0;
    editing = revokeOnWait = revokeOnCounter = false;
    ownedThread = 7; foregroundPid = 42;
    fixtureGame = gameBytes;
    localOperationEnabled = true; localOperationMode = 1; localOperationSceneGeneration = 1;
    localOperationConstructedGame = gameBytes;
    localOperationDeadline = {}; localOperationDeadline.frequency = 1000000;
    localOperationDeadline.next = 105000;
    localOperationLayerClock = {};
    localOperationCounters = {};
    localOperationFullGame = localOperationFullActor = nullptr;
    localOperationLocalElapsed = 0; localOperationHUDCompleted = 0; nativePlayerCalls = 0;
    std::memset(gameBytes, 0, sizeof(gameBytes));
    std::memset(actorBytes, 0, sizeof(actorBytes));
    field<int>(gameBytes, 8) = 1;
    field<void*>(gameBytes, 0x4b34) = actorBytes;
    field<uintptr_t>(actorBytes, 0) = 0x7a1e60;
    field<void*>(actorBytes, 0x3fc) = gameBytes + 0x1310;
    field<void*>(actorBytes, 0x400) = statsBytes;
    field<int>(layerBytes, 0x56ee4) = 2;
    field<int>(layerBytes, 0x56ee0) = 1;
    practice_checkpoint::value = practice_checkpoint::Phase::Idle;
    practice_checkpoint::g_watchOnly = false;
    qqt_practice_frame_timing::state = {};
    qqt_practice_frame_timing::ownedTickSlot = &qqt_practice_frame_timing::clientTick;
    qqt_practice_frame_timing::state.operationNext = &localOperationNext;
    qqt_practice_frame_timing::state.operationPump = &localOperationPump;
    qqtPracticeFrameActive = 0;
}
static constexpr unsigned kFaults = 16;
static void fault(unsigned kind) {
    switch (kind) {
    case 0: foregroundPid = 43; break;
    case 1: editing = true; break;
    case 2: fixtureGame = nullptr; break;
    case 3: localOperationConstructedGame = nullptr; break;
    case 4: localOperationSceneGeneration = 0; break;
    case 5: field<int>(gameBytes, 8) = 0; break;
    case 6: field<uintptr_t>(actorBytes, 0) = 0x7a0000; break;
    case 7: field<void*>(actorBytes, 0x3fc) = nullptr; break;
    case 8: field<void*>(actorBytes, 0x400) = nullptr; break;
    case 9: field<int>(layerBytes, 0x56ee4) = 0; break;
    case 10: field<int>(layerBytes, 0x56ee0) = 3; break;
    case 11: practice_checkpoint::value = practice_checkpoint::Phase::Replay; break;
    case 12: practice_checkpoint::g_watchOnly = true; break;
    case 13: qqt_practice_frame_timing::ownedTickSlot = &qqt_practice_frame_timing::otherTick; break;
    case 14: ownedThread = 8; break;
    case 15: localOperationEnabled = false; break;
    }
}

int main() {
    reset();
    localOperationPlayerTick(actorBytes, nullptr, 0);
    need(nativePlayerCalls == 1 && localOperationHUDCompleted == 0,
         "zero-ms native player callback is preserved but never inflates FPS");
    localOperationPlayerTick(actorBytes, nullptr, 2);
    need(nativePlayerCalls == 2 && localOperationHUDCompleted == 1 && localOperationCounters.localMs == 2,
         "FPS counts one completed advancing callback regardless of elapsed size");
    localOperationFullGame = gameBytes; localOperationFullActor = actorBytes;
    field<int>(gameBytes, 4) = 16;
    localOperationLocalElapsed = 0;
    localOperationPlayerTick(actorBytes, nullptr, 16);
    need(nativePlayerCalls == 3 && localOperationHUDCompleted == 1 && field<int>(gameBytes, 4) == 16,
         "world step cannot count a zero-ms local override as effective FPS");
    localOperationLocalElapsed = 1;
    localOperationPlayerTick(actorBytes, nullptr, 16);
    need(nativePlayerCalls == 4 && localOperationHUDCompleted == 2 && localOperationCounters.localMs == 3,
         "world player override counts its actual positive local elapsed");
    for (unsigned kind = 0; kind < kFaults; ++kind) {
        reset(); localOperationMode = 2; fault(kind);
        need(localOperationNext(fakeNow) == 0 && localOperationDeadline.next == 0,
             "unlimited mode retains every scope clock foreground edit and replay gate");
        localOperationPump();
        need(nativeLayerCalls == 0 && localOperationCounters.extra == 0,
             "unlimited mode cannot bypass the actual Pump gate");
        reset(); localOperationMode = 2;
        need(localOperationNext(fakeNow) == fakeNow, "unlimited mode ignores a stale future 1024 deadline");
        fault(kind); localOperationPump();
        need(nativeLayerCalls == 0, "unlimited mode rechecks eligibility between Next and Pump");
    }
    reset(); localOperationMode = 2;
    localOperationLayerClock.consume(reinterpret_cast<uintptr_t>(gameBytes), 1, 100, 0);
    need(localOperationNext(fakeNow) == 101000, "same-ms extra work sleeps to the next native time edge");
    localOperationPump();
    need(nativeLayerCalls == 0 && localOperationCounters.extra == 0,
         "Pump rechecks whether a native frame already consumed this millisecond");
    fakeNow = 101000;
    need(localOperationNext(fakeNow) == fakeNow, "new native millisecond is immediately eligible");
    localOperationPump();
    need(nativeLayerCalls == 1 && localOperationDeadline.next == 0,
         "smooth dispatch preserves the fresh native callback without a historical rate debt");
    for (unsigned kind = 0; kind < kFaults; ++kind) {
        reset(); localOperationMode = 2;
        localOperationLayerClock.consume(reinterpret_cast<uintptr_t>(gameBytes), 1, 100, 0);
        need(localOperationNext(fakeNow) == 101000, "coalescing schedules a future edge");
        fakeNow = 101000; fault(kind); localOperationPump();
        need(nativeLayerCalls == 0, "smooth waiting never bypasses a guard revoked before wake");
    }
    reset(); localOperationMode = 2;
    localOperationLayerClock.consume(reinterpret_cast<uintptr_t>(gameBytes), 2, 100, 0);
    need(localOperationNext(fakeNow) == fakeNow, "same-address reconstructed scene cannot retain a coalesced deadline");
    localOperationPump();
    need(nativeLayerCalls == 1, "reconstructed scene receives its fresh native callback");
    for (unsigned kind = 0; kind < kFaults; ++kind) {
        reset(); fault(kind);
        need(localOperationNext(fakeNow) == 105000, "future deadline authorizes waiting only, regardless of current input eligibility");
        need(currentGameReads == 0 && editReads == 0 && foregroundReads == 0 && nativeLayerCalls == 0,
             "future announcement performs no full gate scan or native execution");
        fakeNow = 105000;
        need(localOperationNext(fakeNow) == 0 && localOperationDeadline.next == 0,
             "due query rechecks every guard and clears refused deadline");
        localOperationPump();
        need(nativeLayerCalls == 0 && localOperationCounters.extra == 0, "refused actual Pump cannot invoke native layer");

        reset(); fakeNow = 105000;
        need(localOperationNext(fakeNow) == fakeNow, "valid due query announces one fresh operation");
        fault(kind); localOperationPump();
        need(nativeLayerCalls == 0 && localOperationCounters.extra == 0,
             "eligibility revoked between Next and Pump is rechecked before native layer");

        reset(); fault(kind);
        int64_t now = fakeNow;
        qqt_practice_frame_timing::waitOperationsUntil(now, 110000);
        need(nativeLayerCalls == 0 && localOperationCounters.extra == 0, "invalid scope/focus/replay never dispatches through production wait loop");
        need(timers <= 2 && waits <= 2 && counterCalls <= 5 && fakeNow == 110000,
             "denied due query blocks out parent slice instead of busy looping");
    }
    reset(); fakeNow = 105000;
    need(localOperationNext(fakeNow) == fakeNow && editReads == 1 && foregroundReads == 1,
         "due Next performs original edit/foreground checks");
    localOperationPump();
    need(nativeLayerCalls == 1 && editReads == 2 && foregroundReads == 2,
         "actual Pump repeats complete original edit/foreground checks");
    need(localOperationDeadline.next > fakeNow, "one operation schedules only a future deadline");

    reset(); revokeOnWait = true;
    int64_t now = fakeNow;
    qqt_practice_frame_timing::waitOperationsUntil(now, 110000);
    need(nativeLayerCalls == 0 && waits == 2, "focus lost during a timer wait cannot run input after wake");
    reset(); localOperationDeadline.next = fakeNow; revokeOnCounter = true;
    now = fakeNow;
    qqt_practice_frame_timing::waitOperationsUntil(now, 110000);
    need(nativeLayerCalls == 0 && timers == 1 && counterCalls <= 5,
         "focus lost after due eligibility, before Pump, remains bounded and inactive");

    reset(); fakeNow += 30000000;
    need(localOperationNext(fakeNow) <= fakeNow, "long stall permits a current sample");
    localOperationPump();
    need(nativeLayerCalls == 1 && localOperationDeadline.next > fakeNow,
         "long stall discards all historical input deadlines");
    std::printf("RESULT checks=%u failures=%u\n", checks, failures);
    return failures ? 1 : 0;
}
