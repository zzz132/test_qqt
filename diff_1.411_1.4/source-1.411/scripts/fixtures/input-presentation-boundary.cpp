#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <mmsystem.h>
#include <atomic>
#include <cstdio>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <cwchar>
#include <iterator>
#include <new>

// Owned fake QPC/IAT/WinAPI. This process never opens or starts a game, and no
// sleep/timer stub reads real time. The actual header is included below.
using OwnedTick = DWORD(WINAPI*)();
inline OwnedTick ownedTickSlot = nullptr;
static int64_t clockNow = 100000, armedAt = 0, wakeDelay = 0, nextAt = 100976, pumpCost = 0;
static unsigned waits = 0, nextCalls = 0, pumpAttempts = 0, realInputs = 0;
static unsigned checks = 0, failures = 0, nativeSleeps = 0, traces = 0;
static bool nextAllowed = true, pumpAllowed = true, pumpSawScope = false;
static bool changeNextOnWait = false, denyNextOnWait = false, denyPumpOnWait = false;
static bool virtualOnWait = false, virtualInNext = false, virtualInPump = false;
static bool recursiveSleep = false;
static bool lightHint = false, completedLight = false;
static int64_t hintCost = 0;
static DWORD WINAPI virtualTick() { return 424242; }
static BOOL WINAPI fakeCounter(LARGE_INTEGER* out);
static BOOL WINAPI fakeArm(HANDLE, const LARGE_INTEGER* due, LONG, PTIMERAPCROUTINE, LPVOID, BOOL) {
    armedAt = clockNow + (-due->QuadPart + 9) / 10;
    return TRUE;
}
static DWORD WINAPI fakeWait(HANDLE, DWORD) {
    if (++waits > 1000) std::abort();
    clockNow = armedAt + wakeDelay;
    if (changeNextOnWait) nextAt = 101500;
    if (denyNextOnWait) nextAllowed = false;
    if (denyPumpOnWait) pumpAllowed = false;
    if (virtualOnWait) ownedTickSlot = &virtualTick;
    return WAIT_OBJECT_0;
}
static void WINAPI fakeSleep(DWORD ms) { ++nativeSleeps; clockNow += int64_t(ms)*1000; }
static DWORD currentThread = 1;
static bool counterOk = true;
static int64_t counterStep = 0;
static BOOL WINAPI fakeCounter(LARGE_INTEGER* out) {
    if (!counterOk) return FALSE;
    clockNow += counterStep;
    out->QuadPart = clockNow; return TRUE;
}
static DWORD WINAPI fakeThread() { return currentThread; }
static DWORD WINAPI fakeTickCount() { return static_cast<DWORD>(clockNow/1000); }

#define QueryPerformanceCounter fakeCounter
#define SetWaitableTimer fakeArm
#define WaitForSingleObject fakeWait
#define Sleep fakeSleep
#define GetCurrentThreadId fakeThread
#define GetTickCount fakeTickCount
#include "@@HEADER@@"
#undef QueryPerformanceCounter
#undef SetWaitableTimer
#undef WaitForSingleObject
#undef Sleep
#undef GetCurrentThreadId
#undef GetTickCount
namespace timing = qqt_practice_frame_timing;
static bool forecastLight(int64_t) { clockNow += hintCost; return lightHint; }

static int64_t nextOperation(int64_t) {
    if (++nextCalls > 1000) std::abort();
    if (virtualInNext && nextCalls == 2) ownedTickSlot = &virtualTick;
    if (!nextAllowed || ownedTickSlot != &timing::clientTick) return 0;
    return nextAt;
}
static void operation() {
    ++pumpAttempts;
    pumpSawScope = timing::state.frameMs == timing::wallMs() &&
                   qqtPracticeFrameActive == 1 && timing::state.operationPumping;
    // Callback guard contract: this represents the full production MayPump
    // denial, not the implementation or acceptance of the actual game guards.
    if (!pumpAllowed || ownedTickSlot != &timing::clientTick) return;
    ++realInputs;
    nextAt = clockNow + 1000;
    clockNow += pumpCost;
    timing::state.operationCompletedLight = completedLight;
    if (virtualInPump) ownedTickSlot = &virtualTick;
    if (recursiveSleep) timing::operationSleep(1);
}
static void trace(const char*) { ++traces; }
static void reset() {
    currentThread = 1; counterOk = true; counterStep = 0;
    lightHint = completedLight = false; hintCost = 0;
    clockNow = 100000; armedAt = wakeDelay = pumpCost = 0; nextAt = 100976;
    waits = nextCalls = pumpAttempts = realInputs = nativeSleeps = traces = 0;
    nextAllowed = pumpAllowed = true; pumpSawScope = false;
    changeNextOnWait = denyNextOnWait = denyPumpOnWait = false;
    virtualOnWait = virtualInNext = virtualInPump = recursiveSleep = false;
    timing::state.~State(); new (&timing::state) timing::State;
    timing::state.enabled = true; timing::state.uiThread = 1;
    timing::state.origin = 100000; timing::state.originMs = 500;
    timing::state.frequency = 1000000; timing::state.fps = 256;
    timing::state.operationPolicy = 1;
    timing::state.deadline = 101000; timing::state.frameMs = 666;
    timing::state.timer = reinterpret_cast<HANDLE>(uintptr_t(1));
    timing::state.original = &fakeTickCount;
    timing::state.originalSleep = &fakeSleep;
    timing::state.operationNext = &nextOperation;
    timing::state.operationPump = &operation;
    ownedTickSlot = &timing::clientTick;
    qqtPracticeFrameActive = 0;
}
static void need(bool pass, const char* name) {
    ++checks; if (!pass) ++failures;
    std::printf("%s %s\n",pass ? "PASS" : "FAIL",name);
}
static void late() { wakeDelay = 80; timing::waitFrame(clockNow); }

int main() {
    static_assert(sizeof(void*) == 4, "x86 fixture required");
    need(timing::migrateOperationMode(-1, 1024) == 0 && timing::migrateOperationMode(-1, 0) == 0 &&
         timing::migrateOperationMode(0, 1024) == 0 && timing::migrateOperationMode(1, 0) == 0 &&
         timing::migrateOperationMode(2, 0) == 0 && timing::configuredOperationMode(nullptr) == 0,
         "old 1024/smooth operation settings migrate to disabled for this product");
    need(timing::migrateOperationMode(3, 1024) == 0 && timing::migrateOperationMode(-2, 0) == 0,
         "invalid explicit modes cannot enable operation scheduling either");
    timing::State defaults{};
    need(defaults.operationPolicy == 0 && timing::configuredOperationPolicy(nullptr) == 0,
         "the paused operation policy is off without a stored preference");
    need(timing::migrateOperationPolicy(0) == 0 && timing::migrateOperationPolicy(1) == 0 &&
         timing::migrateOperationPolicy(-1) == 0 && timing::migrateOperationPolicy(2) == 0,
         "policy migration cannot select render priority or classic scheduling");
    reset(); timing::state.operationPolicy = 0; nextAt = 100900;
    timing::waitFrame(clockNow);
    need(realInputs == 1 && clockNow == 101000,
         "classic policy admits a due operation close to presentation");
    reset(); timing::state.operationPolicy = 0; nextAt = 100900; pumpCost = 1500;
    timing::waitFrame(clockNow);
    need(realInputs == 1 && clockNow == 102400,
         "classic scheduling retains its measured late-frame tradeoff without catchup bursts");
    reset(); nextAt = 100900; pumpCost = 1500;
    timing::waitFrame(clockNow);
    need(realInputs == 0 && clockNow == 101000,
         "selecting render priority retains the existing drawing reservation");
    reset(); timing::state.operationPolicy = 0; nextAt = 100900; virtualInPump = true;
    need(timing::frameStart() == 424242 && timing::state.deadline == 0,
         "classic policy retains the current F9 virtual-clock reload protection");
    reset(); timing::state.operationWaitTailUs = 50;
    need(timing::operationWaitTailTicks() == 50, "tail quota is capped in QPC ticks without changing operation cadence");
    timing::state.operationWaitTailUs = 51;
    need(timing::operationWaitTailTicks() == 0, "an unsupported tail request cannot create unbounded waiting");
    reset(); counterStep = 10;
    int64_t tailNow = clockNow, spent = 0;
    need(timing::finishOperationWaitTail(clockNow + 40, tailNow, spent, 50) && spent == 40 &&
         tailNow == clockNow && realInputs == 0,
         "short tail waits to its target without executing an early operation");
    need(timing::finishOperationWaitTail(clockNow + 30, tailNow, spent, 50) && spent == 50,
         "a repeated wait at one operation deadline cannot exceed its remaining tail quota");
    const int64_t stopped = clockNow;
    need(timing::finishOperationWaitTail(clockNow + 30, tailNow, spent, 50) && clockNow == stopped,
         "exhausted quota returns to the blocking wait rather than spinning again");
    reset(); counterOk = false; tailNow = clockNow; spent = 0;
    need(!timing::finishOperationWaitTail(clockNow + 40, tailNow, spent, 50) && spent == 50,
         "QPC failure cancels the tail");
    reset(); counterStep = -1; tailNow = clockNow; spent = 0;
    need(!timing::finishOperationWaitTail(clockNow + 40, tailNow, spent, 50) && spent == 50,
         "a backwards QPC cannot spin or authorize input");
    reset(); tailNow = clockNow; spent = 0;
    need(timing::finishOperationWaitTail(clockNow + 40, tailNow, spent, 50) && spent == 50,
         "nonadvancing QPC has a finite iteration escape and no second tail");
    reset(); timing::state.operationWaitTailUs = 50; nextAt = 100500; counterStep = 1;
    timing::waitFrame(clockNow);
    need(realInputs == 1 && clockNow >= 101000 && clockNow < 101020,
         "hybrid waiting runs one current operation and leaves the parent frame paced");
    reset(); nextAt = 100500; timing::state.operationCostTicks = 700;
    timing::state.operationLightCostTicks = 20;
    timing::state.operationLightThrough = &forecastLight; lightHint = true;
    timing::waitFrame(clockNow);
    need(realInputs == 1 && clockNow == 101000,
         "a proven light horizon uses its own budget despite a recent heavy callback");
    reset(); nextAt = 100500; timing::state.operationCostTicks = 700;
    timing::state.operationLightCostTicks = 20;
    timing::state.operationLightThrough = &forecastLight;
    timing::waitFrame(clockNow);
    need(realInputs == 0 && waits == 1,
         "an unknown or world-crossing horizon retains the common peak");
    reset(); nextAt = 100100; lightHint = true; hintCost = 800;
    timing::state.operationLightThrough = &forecastLight;
    timing::waitFrame(clockNow);
    need(realInputs == 0 && clockNow == 101000,
         "forecast query time is excluded from the fresh admission and relative wait");
    reset(); nextAt = 100100; pumpCost = 450; completedLight = true;
    timing::waitFrame(clockNow);
    need(timing::state.operationCostTicks == 450 && timing::state.operationLightCostTicks == 450,
         "only a completed light callback contributes to the light peak");
    reset(); nextAt = 100100; pumpCost = 450;
    timing::state.operationLightCostTicks = 100;
    timing::waitFrame(clockNow);
    need(timing::state.operationCostTicks == 450 && timing::state.operationLightCostTicks < 100,
         "a heavy or denied callback cannot replace the light cost estimate");
    reset(); ownedTickSlot = &virtualTick;
    timing::state.operationCostTicks = 800; timing::state.operationLightCostTicks = 400;
    timing::state.operationCompletedLight = true;
    timing::frameStart();
    need(timing::state.operationCostTicks == 0 && timing::state.operationLightCostTicks == 0 &&
         !timing::state.operationCompletedLight,
         "virtual clock entry invalidates both peak estimates and pending light classification");
    reset(); late();
    need(realInputs == 0 && pumpAttempts == 0 && waits == 1,
         "late timer proceeds to presentation without an extra input pump");
    reset(); clockNow = 101056; timing::waitFrame(clockNow);
    need(pumpAttempts == 0 && nextCalls == 0 && waits == 0,
         "expired presentation deadline never starts waiting or extra input");
    reset(); nextAt = 100800; timing::waitFrame(clockNow);
    need(pumpAttempts == 0 && waits == 1 && clockNow == 101000,
         "future input too close to presentation sleeps directly to drawing");
    reset(); nextAt = clockNow = 100800; timing::waitFrame(clockNow);
    need(pumpAttempts == 0 && waits == 1 && clockNow == 101000,
         "already due input with insufficient render budget yields to drawing");
    reset(); nextAt = 101500; late();
    need(pumpAttempts == 0, "future input beyond parent is never serviced early");
    reset(); nextAt = 100100; timing::waitFrame(clockNow);
    need(realInputs == 1 && pumpAttempts == 1 && clockNow == 101000,
         "spare time still runs current input without lowering the display cap");
    need(pumpSawScope && timing::state.frameMs == 666 && qqtPracticeFrameActive == 0 &&
         !timing::state.operationPumping, "input restores wall scope after running in spare time");
    reset(); nextAt = 100100; pumpCost = 450; timing::waitFrame(clockNow);
    need(timing::state.operationCostTicks == 450 && clockNow == 101000,
         "budget learns the full measured callback duration");
    reset(); nextAt = 100500; timing::state.operationCostTicks = 700;
    timing::waitFrame(clockNow);
    need(pumpAttempts == 0 && waits == 1,
         "recent slow callback reserves more than the initial minimum");
    reset(); nextAt = 100100; pumpCost = 10000; timing::waitFrame(clockNow);
    need(pumpAttempts == 1 && timing::state.operationCostTicks == 10000,
         "unexpected long callback is measured and never caught up in a burst");
    const unsigned initialInputs = realInputs;
    pumpCost = 0;
    for (unsigned frame = 0; frame < 80 && realInputs == initialInputs; ++frame)
        timing::waitFrame(clockNow);
    need(realInputs > initialInputs,
         "a callback longer than a frame eventually recovers without needing another cost sample");
    reset(); timing::state.operationNext = nullptr; late();
    need(pumpAttempts == 0 && waits == 1, "missing Next retains one parent wait");
    reset(); timing::state.operationPump = nullptr; late();
    need(pumpAttempts == 0 && nextCalls == 0, "missing Pump does not query input eligibility");
    reset(); nextAt = 0; late();
    need(pumpAttempts == 0 && nextCalls == 1 && waits == 1, "ineligible input has no late retry");
    reset(); timing::state.operationPumping = true; late();
    need(pumpAttempts == 0 && timing::state.operationPumping, "reentrant pump is never invoked");
    reset(); nextAt = 100100; recursiveSleep = true; timing::waitFrame(clockNow);
    need(pumpAttempts == 1 && nativeSleeps == 1 && !timing::state.operationPumping,
         "Sleep inside a pump stays native without recursive input");
    reset(); nextAt = 100800; timing::state.operationCostTicks = 10000; timing::operationSleep(1);
    need(realInputs == 1 && waits == 2,
         "native Sleep keeps its original idle-input path without presentation reservation");
    reset(); wakeDelay = 80; timing::operationSleep(1);
    need(pumpAttempts == 0 && waits == 1, "late native Sleep never receives a presentation handoff");
    reset(); currentThread = 2; timing::operationSleep(1);
    need(nativeSleeps == 1 && pumpAttempts == 0 && nextCalls == 0,
         "non-UI Sleep stays native");
    reset(); ownedTickSlot = &virtualTick;
    const DWORD entryVirtual = timing::frameStart();
    need(entryVirtual == 424242 && timing::state.deadline == 0 && waits == 0 && pumpAttempts == 0,
         "virtual frame entry skips pacing and returns its virtual clock");
    reset(); virtualOnWait = true; timing::state.trace = &trace;
    const DWORD waitVirtual = timing::frameStart();
    const bool waitFixed = waitVirtual == 424242 && timing::state.deadline == 0 && traces == 0;
    need(waitFixed && pumpAttempts == 0,
         "frameStart reloads IAT after waiting before returning or tracing");
    reset(); virtualInPump = true; nextAt = 100100; timing::state.trace = &trace;
    const DWORD pumpVirtual = timing::frameStart();
    const bool pumpFixed = pumpVirtual == 424242 && timing::state.deadline == 0 && traces == 0;
    need(pumpFixed && realInputs == 1,
         "frameStart reloads IAT after an input pump before returning or tracing");
    reset(); virtualInPump = true; nextAt = 100100; pumpCost = 3000000;
    timing::state.operationCostTicks = 400;
    need(timing::frameStart() == 424242 && timing::state.operationCostTicks == 0,
         "virtual replay work clears the live input cost estimate");
    virtualInPump = false; pumpCost = 0; ownedTickSlot = &timing::clientTick;
    nextAt = clockNow + 100;
    timing::frameStart();
    timing::frameStart();
    need(realInputs > 1, "returning from a slow virtual replay resumes spare-time input");
    for (unsigned fps : {64u, 128u, 256u}) {
        reset(); timing::state.fps = fps;
        const DWORD returned = timing::frameStart();
        need(returned == timing::state.frameMs && returned == 501 && timing::state.deadline > clockNow &&
             ownedTickSlot == &timing::clientTick, "live frame keeps selected cap and clock");
    }
    std::printf("{\"passed\":%s,\"checks\":%u,\"failures\":%u,\"wait_IAT_fix_present\":%s,"
                "\"pump_IAT_fix_present\":%s,\"clock\":\"injected-only\",\"game_started\":false}\n",
        failures ? "false" : "true", checks, failures, waitFixed ? "true" : "false", pumpFixed ? "true" : "false");
    return failures ? 1 : 0;
}
