// Deterministic timing seams around the unmodified production Windows header.
// Every fixed address is reserved only in this standalone x86 process.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <mmsystem.h>
#include <cstdint>
#include <cstdio>

static int64_t fakeNow = 100000, armed = 0, firstWake = 0;
static int64_t operationAt = 105000, queryCost = 0;
static unsigned queries = 0, arms = 0, waits = 0, sleeps = 0, pumps = 0, firstArmQueries = 0;
static bool allowed = true, loseFocusOnWake = false, failCounter = false;
static BOOL WINAPI controlledCounter(LARGE_INTEGER* out) {
    if (failCounter) { failCounter = false; return FALSE; }
    out->QuadPart = fakeNow; return TRUE;
}
static BOOL WINAPI controlledArm(HANDLE, const LARGE_INTEGER* due, LONG,
                                PTIMERAPCROUTINE, LPVOID, BOOL) {
    ++arms;
    if (arms == 1) firstArmQueries = queries;
    armed = fakeNow + (-due->QuadPart + 9) / 10; // 1 MHz QPC, 100 ns timer units
    return TRUE;
}
static DWORD WINAPI controlledWait(HANDLE, DWORD) {
    ++waits;
    if (fakeNow < armed) fakeNow = armed;
    if (!firstWake) firstWake = fakeNow;
    if (loseFocusOnWake) allowed = false;
    return WAIT_OBJECT_0;
}
static void WINAPI controlledSleep(DWORD ms) { ++sleeps; fakeNow += int64_t(ms) * 1000; }

#define QueryPerformanceCounter controlledCounter
#define SetWaitableTimer controlledArm
#define WaitForSingleObject controlledWait
#define Sleep controlledSleep
#include "practice_frame_timing.h"
#undef QueryPerformanceCounter
#undef SetWaitableTimer
#undef WaitForSingleObject
#undef Sleep

namespace timing = qqt_practice_frame_timing;
static unsigned failed = 0, checks = 0;
static void need(bool ok, const char* name) {
    ++checks;
    std::printf("%s %s\n", ok ? "PASS" : "FAIL", name);
    if (!ok) ++failed;
}
static int64_t nextOperation(int64_t) {
    ++queries; fakeNow += queryCost;
    return allowed ? operationAt : 0;
}
static void pumpOperation() {
    need(timing::state.operationPumping && qqtPracticeFrameActive, "pump has scoped frame ownership");
    need(timing::clientTick() == timing::state.frameMs, "pump keeps one frozen native clock");
    ++pumps; operationAt = fakeNow + 1000;
}
static void reset() {
    fakeNow = 100000; armed = firstWake = 0;
    operationAt = 105000; queryCost = 0;
    queries = arms = waits = sleeps = pumps = firstArmQueries = 0;
    allowed = true; loseFocusOnWake = failCounter = false;
    timing::state.enabled = true;
    timing::state.uiThread = GetCurrentThreadId();
    timing::state.frequency = 1000000;
    timing::state.origin = 0;
    timing::state.originMs = 1000;
    timing::state.frameMs = 777;
    timing::state.original = &GetTickCount;
    timing::state.originalSleep = &controlledSleep;
    timing::state.operationNext = &nextOperation;
    timing::state.operationPump = &pumpOperation;
    timing::state.operationPumping = false;
    timing::state.timer = reinterpret_cast<HANDLE>(uintptr_t(1));
    timing::state.lastElapsed.store(0);
    qqtPracticeFrameActive = 0;
    *reinterpret_cast<timing::Tick*>(timing::kTickSlot) = &timing::clientTick;
}

int main() {
    // The runner rebases only the header's import-slot literal in an owned
    // audit copy, identically for baseline/candidate. Production is unchanged.
    void* page = VirtualAlloc(reinterpret_cast<void*>(0x18600000), 0x10000,
                             MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    if (page != reinterpret_cast<void*>(0x18600000)) {
        std::printf("OWNED_FIXTURE_ALLOCATION_FAILED error=%lu actual=%p\n", GetLastError(), page);
        return 100;
    }
    reset(); queryCost = 500;
    int64_t now = fakeNow;
    timing::waitOperationsUntil(now, 110000);
    need(firstWake == 105000, "eligibility time is deducted before relative timer arm");
    need(fakeNow == 110000, "last wait does not add eligibility cost to parent deadline");
    need(timing::state.frameMs == 777 && !qqtPracticeFrameActive && !timing::state.operationPumping,
         "parent clock and reentrancy state restored");

    reset(); operationAt = 200000;
    timing::operationSleep(10);
    need(firstArmQueries == 1, "native Sleep reuses its first eligibility query");
    need(fakeNow == 110000 && pumps == 0, "native wait is not shortened or supplied historical operations");

    reset(); operationAt = 200000; queryCost = 20000;
    now = 100000;
    timing::waitOperationsUntil(now, 110000);
    need(arms == 0 && fakeNow == 120000, "slow qualification crossing parent deadline adds no further wait");

    reset(); loseFocusOnWake = true;
    now = fakeNow;
    timing::waitOperationsUntil(now, 110000);
    need(pumps == 0 && waits >= 1, "focus revoked at a wake is rechecked before any pump");

    reset(); failCounter = true;
    now = fakeNow;
    timing::waitOperationsUntil(now, 110000);
    need(arms == 0 && pumps == 0, "failed fresh QPC cannot arm or dispatch from stale time");

    reset(); timing::state.operationPumping = true;
    timing::operationSleep(7);
    need(sleeps == 1 && queries == 0 && pumps == 0, "nested wait remains native");
    reset();
    *reinterpret_cast<timing::Tick*>(timing::kTickSlot) = &GetTickCount;
    timing::operationSleep(7);
    need(sleeps == 1 && queries == 0 && pumps == 0, "virtual/replay clock stays outside operation pumping");
    reset();
    timing::operationSleep(0); timing::operationSleep(151);
    need(sleeps == 2 && queries == 0, "zero and long sleeps retain the original route");
    reset(); allowed = false;
    timing::operationSleep(7);
    need(sleeps == 1 && pumps == 0 && queries == 1, "initial focus refusal retains native sleep");

    timing::state.timer = nullptr;
    VirtualFree(page, 0, MEM_RELEASE);
    std::printf("RESULT checks=%u failures=%u\n", checks, failed);
    return failed ? 1 : 0;
}
