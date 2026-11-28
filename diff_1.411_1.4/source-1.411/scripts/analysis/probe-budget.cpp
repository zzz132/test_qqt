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
#include "headers/qqt-features-adapted/local_operation_rate.h"

// All timer functions operate on injected time, not actual wall-clock time.
using OwnedTick = DWORD(WINAPI*)();
inline OwnedTick ownedTickSlot = nullptr;
static constexpr int64_t frequency = 10000000;
static int64_t clockNow = frequency, armedAt = 0;
static uint64_t waitCount = 0, pumpCount = 0, accepted = 0, worldCount = 0;
static uint64_t extraWorlds = 0, parentWorlds = 0;
static uint32_t sceneMs = 0, previousMs = 0;
static unsigned lightUs = 20, worldUs = 20;
static qqt_local_operation_rate::Deadline cadence;
static qqt_local_operation_rate::WorldClock world;
static BOOL WINAPI fakeCounter(LARGE_INTEGER* out) { out->QuadPart = clockNow; return TRUE; }
static BOOL WINAPI fakeArm(HANDLE, const LARGE_INTEGER* due, LONG period, PTIMERAPCROUTINE, LPVOID, BOOL) {
    if (due->QuadPart >= 0 || period != 0) std::abort();
    armedAt = clockNow - due->QuadPart;
    return TRUE;
}
static DWORD WINAPI fakeWait(HANDLE, DWORD) {
    if (++waitCount > 10000000 || armedAt <= clockNow) std::abort();
    clockNow = armedAt;
    return WAIT_OBJECT_0;
}
static void WINAPI fakeSleep(DWORD) { std::abort(); }
static DWORD WINAPI fakeThread() { return 1; }
static DWORD WINAPI fakeTickCount() { return static_cast<DWORD>(clockNow/10000); }
#define QueryPerformanceCounter fakeCounter
#define SetWaitableTimer fakeArm
#define WaitForSingleObject fakeWait
#define Sleep fakeSleep
#define GetCurrentThreadId fakeThread
#define GetTickCount fakeTickCount
#include "headers/qqt-features-adapted/practice_frame_timing.h"
#undef QueryPerformanceCounter
#undef SetWaitableTimer
#undef WaitForSingleObject
#undef Sleep
#undef GetCurrentThreadId
#undef GetTickCount
namespace t = qqt_practice_frame_timing;

static int64_t nextOperation(int64_t now) { return cadence.next ? cadence.next : now; }
static void operation() {
    if (!cadence.due(clockNow)) return;
    cadence.consumed(clockNow);
    ++accepted;
    const uint32_t currentMs = t::wallMs();
    const int dt = static_cast<int>(currentMs-previousMs);
    previousMs = currentMs;
    const auto step = world.step(1, 1, sceneMs, dt);
    sceneMs = step.after;
    if (step.full) {
        ++worldCount;
        if (t::state.operationPumping) ++extraWorlds; else ++parentWorlds;
    }
    clockNow += static_cast<int64_t>(step.full ? worldUs : lightUs)*10;
}
static void pump() { ++pumpCount; operation(); }
static void reset(unsigned fps) {
    clockNow = frequency; armedAt = 0;
    waitCount = pumpCount = accepted = worldCount = 0;
    extraWorlds = parentWorlds = 0;
    previousMs = sceneMs = 0;
    cadence = {}; cadence.frequency = frequency;
    world.reset();
    t::state.~State(); new (&t::state) t::State;
    t::state.enabled = true; t::state.uiThread = 1;
    t::state.frequency = frequency; t::state.fps = fps;
    t::state.origin = frequency; t::state.originMs = 0;
    t::state.timer = reinterpret_cast<HANDLE>(uintptr_t(1));
    t::state.original = &fakeTickCount;
    t::state.originalSleep = &fakeSleep;
    t::state.operationNext = &nextOperation;
    t::state.operationPump = &pump;
    ownedTickSlot = &t::clientTick;
    qqtPracticeFrameActive = 0;
}

int main() {
    static_assert(sizeof(void*) == 4, "x86 fixture required");
    // Known-light callback, sufficient actual room, old expensive sample.
    reset(256); lightUs = worldUs = 20;
    t::state.operationCostTicks = 20000; // 2ms previously observed; not current work.
    int64_t now = clockNow;
    const int64_t edge = now+7500; // 750us until drawing, 20us actual callback.
    t::waitOperationsUntil(now, edge, -1, true);
    std::printf("{\"one_boundary\":{\"room_us\":750,\"known_callback_us\":20,"
                "\"old_peak_us\":2000,\"callbacks\":%llu,\"waits\":%llu,\"late_ticks\":%lld},\"simulation\":[",
        static_cast<unsigned long long>(accepted), static_cast<unsigned long long>(waitCount),
        static_cast<long long>(now-edge));
    bool comma = false;
    for (unsigned fps : {64u,128u,256u}) for (unsigned heavy : {20u,1200u,2400u})
    for (unsigned drawUs : {0u,400u}) for (unsigned phase : {0u,7u}) {
        reset(fps); lightUs = 20; worldUs = heavy;
        sceneMs = phase;
        uint64_t countBefore = 0, worldsBefore = 0;
        uint64_t extraBefore = 0, parentsBefore = 0;
        int64_t start = 0, maximumLate = 0;
        unsigned lateFrames = 0;
        // Drawing and world phase are controlled counterfactuals, not measured
        // native game cost. Zero drawing isolates guard/Deadline logic.
        // Parent operation comes BEFORE frame wait, matching the verified
        // 43e440 -> update, 43e461 -> draw/frameStart native call order.
        for (unsigned frame = 0; frame < fps*6; ++frame) {
            operation();
            const int64_t target = t::state.deadline;
            t::waitFrame(clockNow);
            if (frame == fps*2-1) {
                start = clockNow; countBefore = accepted; worldsBefore = worldCount;
                extraBefore = extraWorlds; parentsBefore = parentWorlds;
            } else if (frame >= fps*2) {
                const int64_t late = target && clockNow > target ? clockNow-target : 0;
                if (late) ++lateFrames;
                if (late > maximumLate) maximumLate = late;
            }
            if (frame+1 < fps*6) clockNow += static_cast<int64_t>(drawUs)*10;
        }
        const double seconds = static_cast<double>(clockNow-start)/frequency;
        if (comma) std::putchar(',');
        comma = true;
        std::printf("{\"render_cap\":%u,\"light_us\":20,\"synthetic_world_us\":%u,"
                    "\"synthetic_draw_us\":%u,\"initial_scene_phase_ms\":%u,"
                    "\"seconds\":%.6f,\"synthetic_player_hz\":%.6f,\"synthetic_world_hz\":%.6f,"
                    "\"worlds_in_extra_callback\":%llu,\"worlds_in_parent_callback\":%llu,"
                    "\"frames_late\":%u,\"max_frame_late_us\":%.3f,\"end_budget_us\":%.3f}",
            fps, heavy, drawUs, phase, seconds, (accepted-countBefore)/seconds, (worldCount-worldsBefore)/seconds,
            static_cast<unsigned long long>(extraWorlds-extraBefore), static_cast<unsigned long long>(parentWorlds-parentsBefore),
            lateFrames, static_cast<double>(maximumLate)/10, static_cast<double>(t::operationBudgetTicks())/10);
    }
    std::puts("]}");
    return 0;
}
