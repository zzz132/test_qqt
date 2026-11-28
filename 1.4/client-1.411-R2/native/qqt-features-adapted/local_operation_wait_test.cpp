// Real Windows timer tests; this executable never loads or writes Client.exe.
// The import-slot page is an allocation inside this test process only.
#define WIN32_LEAN_AND_MEAN
#include "practice_frame_timing.h"
#include "local_operation_rate.h"
#include <cstdio>
#include <cstdlib>

namespace timing = qqt_practice_frame_timing;
static qqt_local_operation_rate::Deadline deadline;
static unsigned pumps = 0, nativeCalls = 0;
static DWORD nativeMs = 0;
static bool allowed = true;
static void need(bool ok, const char* text) {
    if (!ok) { std::fprintf(stderr, "FAIL %s\n", text); std::exit(1); }
}
static int64_t nextOperation(int64_t now) { return allowed ? (deadline.next ? deadline.next : now) : 0; }
static void pumpOperation() {
    need(timing::state.operationPumping && qqtPracticeFrameActive, "callback owns the UI-frame clock scope");
    need(timing::clientTick() == timing::state.frameMs, "input/game share the frozen callback clock");
    LARGE_INTEGER now{}; QueryPerformanceCounter(&now);
    deadline.consumed(now.QuadPart); ++pumps;
}
static void WINAPI nativeSleepStub(DWORD ms) { ++nativeCalls; nativeMs = ms; }
static DWORD WINAPI background(void*) { timing::operationSleep(7); return 0; }

int main() {
    LARGE_INTEGER frequency{}, start{}, after{};
    need(QueryPerformanceFrequency(&frequency) && QueryPerformanceCounter(&start), "real QPC");
    void* page = VirtualAlloc(reinterpret_cast<void*>(0x860000), 0x20000,
        MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    need(page == reinterpret_cast<void*>(0x860000), "allocate the import-slot fixture in this test only");
    auto* slot = reinterpret_cast<timing::Tick*>(timing::kTickSlot);
    *slot = &timing::clientTick;
    timing::state.enabled = true;
    timing::state.original = &GetTickCount;
    timing::state.originalSleep = &Sleep;
    timing::state.frequency = frequency.QuadPart;
    timing::state.origin = start.QuadPart;
    timing::state.originMs = 1000;
    timing::state.frameMs = 777;
    timing::state.uiThread = GetCurrentThreadId();
    timing::state.operationNext = &nextOperation;
    timing::state.operationPump = &pumpOperation;
    timing::state.periodRequested = timeBeginPeriod(1) == TIMERR_NOERROR;
    timing::state.timer = CreateWaitableTimerExW(nullptr, nullptr, 2, TIMER_MODIFY_STATE | SYNCHRONIZE);
    deadline.frequency = frequency.QuadPart;
    timing::operationSleep(80);
    QueryPerformanceCounter(&after);
    const double elapsed = static_cast<double>(after.QuadPart - start.QuadPart) / frequency.QuadPart;
    need(elapsed >= 0.080, "cooperative native wait is never shortened");
    need(pumps >= 40 && pumps <= 100, "real wait services local deadlines without catch-up bursts");
    need(timing::state.frameMs == 777 && !qqtPracticeFrameActive && !timing::state.operationPumping,
        "callback restores the parent's frozen clock and reentrancy flag");
    std::printf("PASS real wait %.3f seconds, %u UI-thread operations, parent clock restored\n", elapsed, pumps);

    const unsigned prior = pumps;
    timing::state.originalSleep = &nativeSleepStub;
    timing::operationSleep(0);
    need(nativeCalls == 1 && nativeMs == 0 && pumps == prior, "zero/yield stays native");
    timing::operationSleep(151);
    need(nativeCalls == 2 && nativeMs == 151 && pumps == prior, "long wait stays native");
    HANDLE thread = CreateThread(nullptr, 0, &background, nullptr, 0, nullptr);
    need(thread && WaitForSingleObject(thread, 5000) == WAIT_OBJECT_0, "background-thread fixture completes");
    CloseHandle(thread);
    need(nativeCalls == 3 && nativeMs == 7 && pumps == prior, "other threads never run game operations");
    timing::state.operationPumping = true;
    timing::operationSleep(7);
    timing::state.operationPumping = false;
    need(nativeCalls == 4 && pumps == prior, "nested native wait cannot recurse into the game");
    *slot = &GetTickCount;
    timing::operationSleep(7);
    need(nativeCalls == 5 && pumps == prior, "virtual/replay clock owner disables the pump");
    *slot = &timing::clientTick;
    allowed = false;
    timing::operationSleep(7);
    need(nativeCalls == 6 && pumps == prior, "inactive scene/focus guard retains native wait");
    timing::releaseTimer();
    need(VirtualFree(page, 0, MEM_RELEASE) != FALSE, "release own fixture page");
    std::puts("PASS zero/long waits, other threads, reentrancy, replay and inactive scope remain native");
    return 0;
}
