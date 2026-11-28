#pragma once
#include <windows.h>
#include <cstdint>

// Local timing and scene-lifetime support for the adventure-practice pseudo
// peer. Nothing here touches network sockets, game objects or native message
// layouts. The header is deliberately header-only so the x86 unit test can
// replace the clock with a deterministic fixture.
namespace qqt_practice_peer {
constexpr int minimumLatencyMs = 0;
constexpr int maximumLatencyMs = 2000;

using NowFn = uint64_t (__cdecl*)();

inline bool validLatency(int milliseconds) {
    return milliseconds >= minimumLatencyMs && milliseconds <= maximumLatencyMs;
}

inline int clampLatency(int milliseconds) {
    if (milliseconds < minimumLatencyMs) return minimumLatencyMs;
    if (milliseconds > maximumLatencyMs) return maximumLatencyMs;
    return milliseconds;
}

// QPC is the primary monotonic source. If it ever fails, switch permanently
// to the original 32-bit GetTickCount and extend its 49.7-day wrap; rebase the
// first fallback sample onto the last QPC-derived value so nowMs() cannot step
// backwards just because the two clocks have different origins.
struct TickExtender {
    uint32_t previous = 0;
    uint64_t high = 0;
    bool initialized = false;
    uint64_t sample(uint32_t current) {
        if (initialized && current < previous) high += 0x100000000ULL;
        previous = current;
        initialized = true;
        return high + current;
    }
};

inline uint64_t systemTickMs64() {
    static TickExtender clock;
    return clock.sample(GetTickCount());
}

inline uint64_t monotonicNowMs() {
    static const uint64_t scale = [] {
        LARGE_INTEGER frequency{};
        return QueryPerformanceFrequency(&frequency) && frequency.QuadPart > 0
            ? static_cast<uint64_t>(frequency.QuadPart) : uint64_t{0};
    }();
    static bool counterUsable = scale != 0;
    static bool initialized = false;
    static uint64_t origin = 0;
    static uint64_t last = 0;
    static int64_t tickOffset = 0;

    if (counterUsable) {
        LARGE_INTEGER counter{};
        if (QueryPerformanceCounter(&counter) && counter.QuadPart >= 0) {
            const uint64_t ticks = static_cast<uint64_t>(counter.QuadPart);
            const uint64_t milliseconds = (ticks / scale) * 1000 + ((ticks % scale) * 1000) / scale;
            if (!initialized) {
                origin = milliseconds;
                initialized = true;
            }
            uint64_t value = milliseconds >= origin ? milliseconds - origin : last;
            if (value < last) value = last;
            last = value;
            return value + 1;
        }
        // Do not poll QPC again after a failure: a recovered counter may
        // resume from an unrelated origin. Stick to the tick clock.
        counterUsable = false;
        tickOffset = static_cast<int64_t>(last) - static_cast<int64_t>(systemTickMs64());
    }

    const uint64_t raw = systemTickMs64();
    if (!initialized) {
        initialized = true;
        tickOffset = -static_cast<int64_t>(raw);
    }
    uint64_t value = static_cast<uint64_t>(static_cast<int64_t>(raw) + tickOffset);
    if (value < last) value = last;
    last = value;
    return value + 1;
}

inline NowFn& clockFunction() {
    static NowFn function = &monotonicNowMs;
    return function;
}

inline uint64_t nowMs() {
    return clockFunction()();
}

// Test-only hook. Passing nullptr restores the production QPC clock.
inline void setClockForTest(NowFn function) {
    clockFunction() = function ? function : &monotonicNowMs;
}

inline bool reached(uint64_t now, uint64_t due) {
    return now >= due;
}

inline uint64_t deadline(uint64_t now, int milliseconds) {
    return now + static_cast<uint64_t>(clampLatency(milliseconds));
}

// A practice scene is identified by the construction-factory generation and
// the constructed game pointer. The generation is a uint64 maintained by the
// adapter; game+0x10 is not used because it changes during a single live game.
struct Session {
    void* game = nullptr;
    uint64_t generation = 0;
    unsigned resets = 0;

    bool matches(const void* candidate, uint64_t candidateGeneration) const {
        return game && game == candidate && generation && generation == candidateGeneration;
    }
    bool active() const { return game != nullptr; }
    // Returns true when the caller must clear its scene-owned queues.
    bool observe(void* candidate, uint64_t candidateGeneration) {
        if (matches(candidate, candidateGeneration)) return false;
        ++resets;
        game = candidate;
        generation = candidateGeneration;
        return true;
    }
    void clear() {
        game = nullptr;
        generation = 0;
    }
};
} // namespace qqt_practice_peer
