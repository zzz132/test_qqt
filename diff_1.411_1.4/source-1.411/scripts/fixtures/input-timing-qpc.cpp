// Real QPC/timer A/B without a client, game DLL, window, keyboard or busy spin.
// The qualification callback makes real read-only foreground/module queries;
// it always permits this owned timing fixture, not an actual game operation.
#define WIN32_LEAN_AND_MEAN
#include "practice_frame_timing.h"
#include "local_operation_rate.h"
#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <vector>

namespace timing = qqt_practice_frame_timing;
static qqt_local_operation_rate::Deadline operation;
static std::vector<int64_t> completed;
static uint64_t queries = 0, guardReads = 0;
static volatile uint64_t guardSink = 0;
static unsigned repetitions = 1;
static int64_t frequency = 0;
static int64_t nextOperation(int64_t now) {
    ++queries;
    for (unsigned i = 0; i < repetitions; ++i) {
        DWORD pid = 0;
        GetWindowThreadProcessId(GetForegroundWindow(), &pid);
        guardSink ^= uintptr_t(GetModuleHandleW(L"user32.dll")) ^ pid;
        ++guardReads;
    }
    return operation.next ? operation.next : now;
}
static void pumpOperation() {
    // Match the actual dispatch boundary: the complete gate is read again
    // immediately before the callback consumes its one fresh deadline.
    DWORD pid = 0;
    GetWindowThreadProcessId(GetForegroundWindow(), &pid);
    guardSink ^= pid;
    ++guardReads;
    LARGE_INTEGER now{};
    QueryPerformanceCounter(&now);
    if (!operation.due(now.QuadPart)) return;
    operation.consumed(now.QuadPart);
    completed.push_back(now.QuadPart);
}
static uint64_t threadCpu100ns() {
    FILETIME create{}, exit{}, kernel{}, user{};
    if (!GetThreadTimes(GetCurrentThread(), &create, &exit, &kernel, &user)) return 0;
    return (uint64_t(kernel.dwHighDateTime) << 32 | kernel.dwLowDateTime) +
           (uint64_t(user.dwHighDateTime) << 32 | user.dwLowDateTime);
}
static double percentile(std::vector<double> values, double fraction) {
    if (values.empty()) return 0;
    std::sort(values.begin(), values.end());
    return values[static_cast<size_t>((values.size() - 1) * fraction)];
}

int main(int argc, char** argv) {
    const char* mode = argc > 1 ? argv[1] : "sleep";
    const unsigned setting = argc > 2 ? static_cast<unsigned>(std::atoi(argv[2])) : 1;
    repetitions = argc > 3 ? static_cast<unsigned>(std::atoi(argv[3])) : 1;
    const unsigned durationMs = argc > 4 ? static_cast<unsigned>(std::atoi(argv[4])) : 800;
    if (!setting || !repetitions || durationMs < 100) return 1;
    LARGE_INTEGER f{}, start{}, after{};
    if (!QueryPerformanceFrequency(&f) || !QueryPerformanceCounter(&start)) return 2;
    frequency = f.QuadPart;
    // Header's fixed import-slot literal alone is identically rebased in
    // the runner's audit copies, away from the standalone process heap.
    void* page = VirtualAlloc(reinterpret_cast<void*>(0x18600000), 0x10000,
                             MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    if (page != reinterpret_cast<void*>(0x18600000)) {
        std::printf("OWNED_FIXTURE_ALLOCATION_FAILED error=%lu actual=%p\n", GetLastError(), page);
        return 3;
    }
    *reinterpret_cast<timing::Tick*>(timing::kTickSlot) = &timing::clientTick;
    timing::state.enabled = true;
    timing::state.original = &GetTickCount;
    timing::state.originalSleep = &Sleep;
    timing::state.frequency = frequency;
    timing::state.origin = start.QuadPart;
    timing::state.originMs = 1000;
    timing::state.uiThread = GetCurrentThreadId();
    timing::state.operationNext = &nextOperation;
    timing::state.operationPump = &pumpOperation;
    timing::state.periodRequested = timeBeginPeriod(1) == TIMERR_NOERROR;
    timing::state.timer = CreateWaitableTimerExW(nullptr, nullptr, 2, TIMER_MODIFY_STATE | SYNCHRONIZE);
    const bool highres = timing::state.timer != nullptr;
    operation.frequency = frequency;
    completed.reserve(durationMs * 2);
    const uint64_t cpuBefore = threadCpu100ns();
    QueryPerformanceCounter(&start);
    unsigned outer = 0;
    for (;;) {
        LARGE_INTEGER now{};
        QueryPerformanceCounter(&now);
        if (std::strcmp(mode, "sleep") == 0) {
            timing::operationSleep(setting);
        } else {
            timing::state.fps = setting;
            timing::waitFrame(now.QuadPart);
            // A controlled blocked outer frame, not an actual rendering test.
            if (std::strcmp(mode, "stall") == 0 && outer && outer % 12 == 0) Sleep(5);
        }
        ++outer;
        QueryPerformanceCounter(&after);
        if ((after.QuadPart - start.QuadPart) * 1000 >= int64_t(durationMs) * frequency) break;
    }
    const uint64_t cpuAfter = threadCpu100ns();
    const double seconds = double(after.QuadPart - start.QuadPart) / frequency;
    std::vector<double> intervals;
    double maxUs = 0;
    unsigned under100us = 0, over2ms = 0;
    for (size_t i = 1; i < completed.size(); ++i) {
        const double us = double(completed[i] - completed[i - 1]) * 1000000 / frequency;
        intervals.push_back(us);
        maxUs = std::max(maxUs, us);
        under100us += us < 100;
        over2ms += us > 2000;
    }
    std::printf("{\"mode\":\"%s\",\"setting\":%u,\"gate_repetitions\":%u,\"seconds\":%.6f,"
                "\"operations\":%zu,\"hz\":%.3f,\"outer_calls\":%u,\"qualification_calls\":%llu,"
                "\"guard_reads\":%llu,\"thread_cpu_ms\":%.3f,\"interval_p50_us\":%.3f,"
                "\"interval_p95_us\":%.3f,\"interval_p99_us\":%.3f,\"interval_max_us\":%.3f,"
                "\"interval_under100us\":%u,\"interval_over2ms\":%u,\"high_resolution_timer\":%s}"
                "\n", mode, setting, repetitions, seconds, completed.size(),
                completed.size() / seconds, outer, static_cast<unsigned long long>(queries),
                static_cast<unsigned long long>(guardReads), (cpuAfter - cpuBefore) / 10000.0,
                percentile(intervals, 0.50), percentile(intervals, 0.95), percentile(intervals, 0.99),
                maxUs, under100us, over2ms, highres ? "true" : "false");
    timing::releaseTimer();
    VirtualFree(page, 0, MEM_RELEASE);
    return 0;
}
