#pragma once
#include <windows.h>
#include <mmsystem.h>
#include <atomic>
#include <cstdio>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <cwchar>
#include <iterator>
#include "display_refresh_rate.h"
#include "../qqt-features/memory_patch_observer_win32_v2.h"

#ifdef _MSC_VER
#pragma comment(lib, "winmm.lib")
#endif

extern "C" inline volatile unsigned char qqtPracticeFrameActive = 0;

// Opt-in local hand-feel trial. Keep the native millisecond ABI and elapsed
// time scale, but stop using the system's coarse GetTickCount sampling grid.
// The main frame samples QPC once; native UI/game calls share that sample.
// Restore may temporarily replace the same IAT slot with its virtual clock.
namespace qqt_practice_frame_timing {
constexpr uintptr_t kTickSlot = 0x861f04;
constexpr uintptr_t kFrameCall = 0x4321ff;
constexpr uintptr_t kFrameEnd = 0x432625;
constexpr unsigned kDefaultFramesPerSecond = 256;
using Tick = DWORD(WINAPI*)();
using SleepCall = void(WINAPI*)(DWORD);
// The login screen stores a fixed 64/128/256 presentation cap in
// options/limitfps. Each value is a real fixed target, not a follow-display
// sentinel. Unknown values use the reviewed 256 default of this composition.
// The Go launcher normalizes the same key before native startup so the early
// features bootstrap never reads a retired value first.
// Shared pacing is mandatory so historical off settings cannot bypass policy.
inline bool highResolutionClockEnabled(int configured) {
    (void)configured;
    return true;
}
inline unsigned migrateFramesPerSecond(int configured) {
    switch (configured) {
        case 64: case 128: case 256: return static_cast<unsigned>(configured);
        case 512: return 128;
        default: return kDefaultFramesPerSecond;
    }
}
// The optional high-rate switch is a plain on/off: GameCFG.ini
// [Timing] local1024Enabled. Missing means off, and no old implicit 1024
// configuration can enable it. The display selector above stays independent.
inline unsigned migrateOperationPolicy(int configured) {
    (void)configured;
    return 0u;
}
inline unsigned configuredOperationPolicy(const wchar_t* path) {
    (void)path;
    return 0u;
}
// Older installations could have an implicit preference through
// localOperationHz/localOperationMode. Only the explicit new key enables the
// independent pump, so a legacy configuration stays off.
inline unsigned migrateOperationMode(int configured, int legacyHz) {
    (void)legacyHz;
    return configured == 1 ? 1u : 0u;
}
inline unsigned configuredOperationMode(const wchar_t* path) {
    return path && GetPrivateProfileIntW(L"Timing", L"local1024Enabled", 0, path) == 1 ? 1u : 0u;
}
inline bool operationApiAllows(int value) {
    // The Python bridge uses this same decision for login_operation_* writes.
    // Only the explicit on/off switch is reachable; retired smooth/unlimited
    // modes and an arbitrary Hz cannot be selected through the old API.
    return value == 0 || value == 1;
}
struct State {
    bool enabled = false, periodRequested = false;
    DWORD uiThread = 0, originMs = 0, frameMs = 0;
    int64_t origin = 0, frequency = 0, deadline = 0;
    unsigned fps = kDefaultFramesPerSecond;
    uint64_t remainder = 0;
    // Diagnostic layout compatibility. These fields stay in their reviewed
    // positions/types for internal/framewatch profiles, but the product never
    // enables follow-display or calls a refresh-rate query while pacing.
    bool followDisplay = false;
    qqt_display_refresh::Rate displayRate{};
    int64_t displayCheckAt = 0;
    unsigned displaySource = 0;
    Tick original = nullptr;
    HANDLE timer = nullptr;
    std::atomic<uint64_t> lastElapsed{0};
    void (*trace)(const char*) = nullptr;
    int64_t statsStart = 0, previousFrame = 0;
    uint64_t minInterval = UINT64_MAX, maxInterval = 0;
    unsigned frames = 0;
    // Optional UI-thread operation work between presentation deadlines. This
    // never starts a rendering frame or changes the configured display cap.
    int64_t (*operationNext)(int64_t) = nullptr;
    void (*operationPump)() = nullptr;
    SleepCall originalSleep = nullptr;
    bool operationPumping = false;
    int64_t operationCostTicks = 0;
    // Optional proof that EVERY possible dispatch up to this presentation
    // deadline stays outside a world boundary. Missing/unknown uses the peak
    // of all callbacks. This hint does not authorize an operation or skip guards.
    bool (*operationLightThrough)(int64_t) = nullptr;
    int64_t operationLightCostTicks = 0;
    bool operationCompletedLight = false;
    unsigned operationWaitTailUs = 0;
    unsigned operationPolicy = 0;
};
inline State state;

inline uint64_t counterMs(uint64_t ticks) {
    const auto frequency = static_cast<uint64_t>(state.frequency);
    return (ticks / frequency) * 1000u + (ticks % frequency) * 1000u / frequency;
}
inline DWORD wallMs() {
    if (!state.enabled) return GetTickCount();
    LARGE_INTEGER counter{};
    uint64_t elapsed = 0;
    if (QueryPerformanceCounter(&counter) && counter.QuadPart >= state.origin)
        elapsed = counterMs(static_cast<uint64_t>(counter.QuadPart - state.origin));
    else
        elapsed = static_cast<DWORD>(state.original() - state.originMs);
    uint64_t previous = state.lastElapsed.load(std::memory_order_relaxed);
    while (elapsed > previous && !state.lastElapsed.compare_exchange_weak(
            previous, elapsed, std::memory_order_relaxed)) {}
    return state.originMs + static_cast<DWORD>(elapsed > previous ? elapsed : previous);
}
inline DWORD WINAPI clientTick() {
    if (state.enabled && qqtPracticeFrameActive && GetCurrentThreadId() == state.uiThread)
        return state.frameMs;
    return wallMs();
}
inline void releaseTimer() {
    if (state.periodRequested) { timeEndPeriod(1); state.periodRequested = false; }
    if (state.timer) { CloseHandle(state.timer); state.timer = nullptr; }
}
inline int64_t operationBudgetTicks(bool light = false) {
    // Reserve the recent peak callback cost, including world work, rather
    // than an average which can hide a slow 64 Hz world update. The peak
    // decays with presentation intervals so one OS interruption cannot disable input
    // indefinitely. A first sample gets one quarter of an operation period.
    const int64_t minimum = state.frequency / 4096;
    const int64_t measured = (light ? state.operationLightCostTicks : state.operationCostTicks) +
                            state.frequency / 20000;
    return measured > minimum ? measured : minimum;
}
inline int64_t operationWaitTailTicks() {
    const unsigned us = state.operationWaitTailUs;
    if (!us || us > 50 || state.frequency <= 0) return 0;
    return (state.frequency / 1000000) * us + (state.frequency % 1000000) * us / 1000000;
}
inline bool finishOperationWaitTail(int64_t target, int64_t& now, int64_t& spent, int64_t quota) {
    if (quota <= spent || now >= target) return true;
    const int64_t started = now, available = quota - spent;
    unsigned iterations = 0;
    while (now < target && now - started < available && iterations < 2048) {
        ++iterations;
        YieldProcessor();
        LARGE_INTEGER q{};
        if (!QueryPerformanceCounter(&q) || q.QuadPart < now) { spent = quota; return false; }
        now = q.QuadPart;
    }
    spent += now - started;
    // A broken/nonadvancing QPC must never turn a bounded tail into a busy
    // loop. No second tail is allowed for this same operation deadline.
    if (iterations == 2048 && now < target) spent = quota;
    return true;
}
inline void waitOperationsUntil(int64_t& now, int64_t deadline, int64_t firstOperationAt = -1,
                                bool reservePresentation = false) {
    int64_t tailTarget = 0, tailSpent = 0;
    const int64_t tailQuota = operationWaitTailTicks();
    if (now < deadline) {
        // A one-shot high-resolution wait avoids both a 15.625 ms Sleep and
        // a busy spin. Unsupported timer flags fall back to the 1 ms request.
        for (;;) {
            const int64_t remaining = deadline - now;
            if (remaining <= 0) break;
            int64_t wakeAt = deadline;
            if (state.operationNext && state.operationPump && !state.operationPumping) {
                // operationSleep has just queried the same callback. Reuse
                // that result only until the first wait/pump boundary; every
                // later wake still rechecks scene, replay and focus guards.
                const int64_t operationAt = firstOperationAt >= 0 ? firstOperationAt : state.operationNext(now);
                firstOperationAt = -1;
                const bool light = reservePresentation && state.operationLightThrough &&
                                   state.operationLightThrough(deadline);
                // A relative timer starts when armed, not when `now` was
                // sampled. Exclude the eligibility query's elapsed time or
                // its cost is added to every input/presentation deadline.
                LARGE_INTEGER current{};
                if (!QueryPerformanceCounter(&current)) break;
                now = current.QuadPart;
                if (now >= deadline) break;
                if (operationAt > 0 && operationAt < wakeAt) {
                    const int64_t readyAt = operationAt > now ? operationAt : now;
                    // Leave the presentation edge to drawing. A rejected
                    // operation sleeps directly to that edge, without a spin
                    // or a late input handoff which could delay the picture.
                    if (reservePresentation && deadline - readyAt <= operationBudgetTicks(light)) {
                        wakeAt = deadline;
                    }
                    else if (operationAt <= now) {
                        const DWORD savedMs = state.frameMs;
                        const unsigned char savedActive = qqtPracticeFrameActive;
                        state.frameMs = wallMs();
                        qqtPracticeFrameActive = 1;
                        state.operationPumping = true;
                        state.operationCompletedLight = false;
                        state.operationPump();
                        state.operationPumping = false;
                        qqtPracticeFrameActive = savedActive;
                        state.frameMs = savedMs;
                        LARGE_INTEGER after{};
                        if (!QueryPerformanceCounter(&after)) break;
                        if (after.QuadPart >= now && *reinterpret_cast<Tick*>(kTickSlot) == &clientTick) {
                            const int64_t cost = after.QuadPart - now;
                            if (cost > state.operationCostTicks) state.operationCostTicks = cost;
                            if (state.operationCompletedLight && cost > state.operationLightCostTicks)
                                state.operationLightCostTicks = cost;
                        }
                        now = after.QuadPart;
                        continue;
                    }
                    else wakeAt = operationAt;
                }
            }
            else {
                LARGE_INTEGER current{};
                if (!QueryPerformanceCounter(&current)) break;
                now = current.QuadPart;
                if (now >= deadline) break;
            }
            const uint64_t frequency = static_cast<uint64_t>(state.frequency);
            const bool inputTail = tailQuota > 0 && wakeAt < deadline;
            if (wakeAt != tailTarget) { tailTarget = wakeAt; tailSpent = 0; }
            const int64_t allowance = inputTail && tailQuota > tailSpent ? tailQuota - tailSpent : 0;
            int64_t armAt = wakeAt;
            if (allowance) armAt = wakeAt - now > allowance ? wakeAt - allowance : now + 1;
            const uint64_t ticks = static_cast<uint64_t>(armAt - now);
            const uint64_t units = (ticks / frequency) * 10000000u +
                                  (ticks % frequency) * 10000000u / frequency;
            LARGE_INTEGER due{};
            due.QuadPart = -static_cast<int64_t>(units ? units : 1u);
            if (!state.timer || !SetWaitableTimer(state.timer, &due, 0, nullptr, nullptr, FALSE) ||
                WaitForSingleObject(state.timer, 50) != WAIT_OBJECT_0) Sleep(1);
            LARGE_INTEGER counter{};
            if (!QueryPerformanceCounter(&counter)) break;
            if (inputTail && counter.QuadPart < wakeAt) {
                if (*reinterpret_cast<Tick*>(kTickSlot) != &clientTick) break;
                int64_t tailNow = counter.QuadPart;
                if (!finishOperationWaitTail(wakeAt, tailNow, tailSpent, tailQuota)) break;
                counter.QuadPart = tailNow;
            }
            now = counter.QuadPart;
        }
    }
}
// Some native waits live outside the presentation limiter. Keep their exact
// requested deadline, but use the idle UI-thread time for local operations.
// Other threads, zero/yield, long waits and virtual replay clocks stay native.
inline void WINAPI operationSleep(DWORD ms) {
    const auto original = state.originalSleep;
    if (!original) { Sleep(ms); return; }
    // Inside an already started picture keep the native wait: an operation pump
    // nested in that frame would restore the old frame time on return. Waits
    // between two frameStart calls still go through the operation pump below.
    if (!ms || ms > 150 || GetCurrentThreadId() != state.uiThread ||
        state.operationPumping || qqtPracticeFrameActive ||
        !state.operationNext || !state.operationPump ||
        *reinterpret_cast<Tick*>(kTickSlot) != &clientTick) { original(ms); return; }
    LARGE_INTEGER counter{};
    if (!QueryPerformanceCounter(&counter)) {
        original(ms); return;
    }
    const int64_t operationAt = state.operationNext(counter.QuadPart);
    if (!operationAt) { original(ms); return; }
    int64_t now = counter.QuadPart;
    waitOperationsUntil(now, now + static_cast<int64_t>(ms) * state.frequency / 1000, operationAt);
}
inline void waitFrame(int64_t now) {
    if (!state.fps) return;
    state.operationCostTicks -= (state.operationCostTicks + 31) / 32;
    state.operationLightCostTicks -= (state.operationLightCostTicks + 31) / 32;
    if (!state.deadline || now - state.deadline > state.frequency / 4) {
        state.deadline = now;
        state.remainder = 0;
    }
    const int64_t presentationDeadline = state.deadline;
    waitOperationsUntil(now, presentationDeadline, -1, state.operationPolicy == 1);
    const int64_t period = state.frequency / state.fps;
    // A late frame starts a fresh interval; do not burst historical frames.
    if (now - state.deadline > period)
        state.deadline = now;
    state.deadline += period;
    state.remainder += static_cast<uint64_t>(state.frequency % state.fps);
    if (state.remainder >= state.fps) {
        ++state.deadline;
        state.remainder -= state.fps;
    }
}
// Runtime policy never changes the saved preference or shared QPC clock.
enum class FrameScope { Interface, Competitive, Adventure };
inline FrameScope (*runtimeFrameScope)() = nullptr;
inline unsigned preferredFrameCap = 0;
inline unsigned effectiveFrameCap(unsigned preferred, FrameScope scope) {
    if (scope == FrameScope::Competitive) return preferred > 128u ? 128u : preferred;
    if (scope == FrameScope::Adventure) return preferred;
    return preferred > 128u ? 128u : preferred;
}
inline DWORD WINAPI frameStart() {
    if (runtimeFrameScope) {
        if (!preferredFrameCap) preferredFrameCap = state.fps;
        const unsigned next = effectiveFrameCap(preferredFrameCap, runtimeFrameScope());
        if (state.fps != next) { state.fps = next; state.deadline = 0; state.remainder = 0; }
    }
    auto tick = *reinterpret_cast<Tick*>(kTickSlot);
    LARGE_INTEGER counter{};
    if (tick == &clientTick && QueryPerformanceCounter(&counter)) waitFrame(counter.QuadPart);
    else state.deadline = 0; // reconstruction owns time and must not be paced
    // F9/replay may take over the clock inside an operation pump.
    tick = *reinterpret_cast<Tick*>(kTickSlot);
    if (tick != &clientTick) {
        state.deadline = 0;
        state.operationCostTicks = state.operationLightCostTicks = 0;
        state.operationCompletedLight = false;
    }
    state.frameMs = wallMs();
    qqtPracticeFrameActive = 1;
    if (state.trace && tick == &clientTick && QueryPerformanceCounter(&counter)) {
        const int64_t now = counter.QuadPart;
        if (!state.statsStart) state.statsStart = now;
        if (state.previousFrame && now >= state.previousFrame) {
            const uint64_t us = static_cast<uint64_t>(now - state.previousFrame) * 1000000u /
                                static_cast<uint64_t>(state.frequency);
            if (us < state.minInterval) state.minInterval = us;
            if (us > state.maxInterval) state.maxInterval = us;
            ++state.frames;
        }
        state.previousFrame = now;
        if (now - state.statsStart >= state.frequency * 3) {
            char text[192];
            const double seconds = static_cast<double>(now - state.statsStart) / state.frequency;
            std::snprintf(text, sizeof(text),
                "client-timing cap=%u update_hz=%.2f interval_us=%llu..%llu",
                state.fps, state.frames / seconds, static_cast<unsigned long long>(state.minInterval),
                static_cast<unsigned long long>(state.maxInterval));
            state.trace(text);
            state.statsStart = now; state.frames = 0;
            state.minInterval = UINT64_MAX; state.maxInterval = 0;
        }
    }
    return tick == &clientTick ? state.frameMs : tick();
}
#ifdef _MSC_VER
__declspec(naked) inline void frameEnd() {
    __asm {
        mov qqtPracticeFrameActive, 0
        pop edi
        pop esi
        pop ebx
        mov esp, ebp
        pop ebp
        ret
    }
}
#else
__attribute__((naked)) inline void frameEnd() {
    __asm__("movb $0, _qqtPracticeFrameActive\n\t"
            "popl %edi\n\tpopl %esi\n\tpopl %ebx\n\t"
            "movl %ebp, %esp\n\tpopl %ebp\n\tret");
}
#endif
inline unsigned configuredFramesPerSecond(const wchar_t* path) {
    if (!path) return kDefaultFramesPerSecond;
    return migrateFramesPerSecond(GetPrivateProfileIntW(
        L"options", L"limitfps", kDefaultFramesPerSecond, path));
}
inline bool install(void (*trace)(const char*)) {
    if (state.enabled) return true;
    if (reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)) != 0x400000) return false;
    wchar_t path[MAX_PATH]{};
    const DWORD length = GetModuleFileNameW(nullptr, path, MAX_PATH);
    wchar_t* slash = length && length < MAX_PATH ? wcsrchr(path, L'\\') : nullptr;
    constexpr wchar_t relative[] = L"config\\GameCFG.ini";
    if (!slash || static_cast<size_t>(slash + 1 - path) + std::size(relative) > MAX_PATH) return false;
    std::memcpy(slash + 1, relative, sizeof(relative));
    const unsigned fps = configuredFramesPerSecond(path);
    const int configuredHighRes = static_cast<int>(GetPrivateProfileIntW(
        L"Timing", L"highResolutionClock", 1, path));
    if (!highResolutionClockEnabled(configuredHighRes)) return false;
    const unsigned char expected[6] = {0xff, 0x15, 0x04, 0x1f, 0x86, 0x00};
    const unsigned char expectedEnd[7] = {0x5f, 0x5e, 0x5b, 0x8b, 0xe5, 0x5d, 0xc3};
    auto* site = reinterpret_cast<unsigned char*>(kFrameCall);
    auto* end = reinterpret_cast<unsigned char*>(kFrameEnd);
    auto* slot = reinterpret_cast<Tick*>(kTickSlot);
    const auto original = reinterpret_cast<Tick>(GetProcAddress(GetModuleHandleW(L"kernel32.dll"), "GetTickCount"));
    if (!original || *slot != original || std::memcmp(site, expected, sizeof(expected)) ||
        std::memcmp(end, expectedEnd, sizeof(expectedEnd))) return false;
    LARGE_INTEGER frequency{}, counter{};
    if (!QueryPerformanceFrequency(&frequency) || frequency.QuadPart <= 0 ||
        frequency.QuadPart > INT64_MAX / 10000000 || !QueryPerformanceCounter(&counter)) return false;
    const DWORD originMs = original();
    unsigned char replacement[6] = {0xe8, 0, 0, 0, 0, 0x90};
    const uint32_t delta = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(&frameStart) - kFrameCall - 5);
    std::memcpy(replacement + 1, &delta, 4);
    unsigned char endReplacement[7] = {0xe9, 0, 0, 0, 0, 0x90, 0x90};
    const uint32_t endDelta = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(&frameEnd) - kFrameEnd - 5);
    std::memcpy(endReplacement + 1, &endDelta, 4);
    Tick replacementTick = &clientTick;
    QqtMemoryPatchObservationV2::WriteGuard frameWrite(1, site, replacement, sizeof(replacement));
    QqtMemoryPatchObservationV2::WriteGuard endWrite(1, end, endReplacement, sizeof(endReplacement));
    QqtMemoryPatchObservationV2::WriteGuard clockWrite(1, slot, &replacementTick, sizeof(replacementTick));
    DWORD siteProtect = 0, slotProtect = 0;
    constexpr size_t patchSpan = kFrameEnd + sizeof(expectedEnd) - kFrameCall;
    if (!VirtualProtect(site, patchSpan, PAGE_EXECUTE_READWRITE, &siteProtect)) return false;
    if (!VirtualProtect(slot, sizeof(*slot), PAGE_READWRITE, &slotProtect)) {
        DWORD unused = 0; VirtualProtect(site, patchSpan, siteProtect, &unused); return false;
    }
    state.original = original; state.frequency = frequency.QuadPart;
    state.origin = counter.QuadPart; state.originMs = originMs;
    state.fps = fps; // 64/128/256 are fixed presentation targets.
    state.followDisplay = false;
    state.displayRate = {};
    state.displayCheckAt = 0;
    state.displaySource = 0;
    state.operationPolicy = configuredOperationPolicy(path);
    state.uiThread = GetCurrentThreadId(); state.trace = trace;
    state.periodRequested = timeBeginPeriod(1) == TIMERR_NOERROR;
    state.timer = CreateWaitableTimerExW(nullptr, nullptr, 0x00000002u, TIMER_MODIFY_STATE | SYNCHRONIZE);
    state.enabled = true;
    *slot = replacementTick;
    std::memcpy(site, replacement, sizeof(replacement));
    std::memcpy(end, endReplacement, sizeof(endReplacement));
    DWORD unused = 0;
    const BOOL slotRestored = VirtualProtect(slot, sizeof(*slot), slotProtect, &unused);
    const BOOL siteRestored = VirtualProtect(site, patchSpan, siteProtect, &unused);
    const bool restored = slotRestored != FALSE && siteRestored != FALSE;
    frameWrite.Complete(restored); endWrite.Complete(restored); clockWrite.Complete(restored);
    FlushInstructionCache(GetCurrentProcess(), site, patchSpan);
    std::atexit(&releaseTimer);
    if (trace) {
        char message[160];
        std::snprintf(message, sizeof(message), "client-timing installed cap=%u QPC=%lld timer_1ms=%d highres_wait=%d",
            state.fps, static_cast<long long>(state.frequency), state.periodRequested ? 1 : 0, state.timer ? 1 : 0);
        trace(message);
    }
    return true;
}
} // namespace qqt_practice_frame_timing
