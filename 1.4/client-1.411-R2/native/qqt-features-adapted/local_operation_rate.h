#pragma once
#include <cstdint>

// Three separate clocks: presentation retains its selected 64/128/256 cap;
// the UI-thread operation pump uses native millisecond steps; non-local scene work targets
// 64 Hz. No clock is sped up and no historical input is replayed in a burst.
namespace qqt_local_operation_rate {
constexpr unsigned kOperationHz = 1024;
constexpr unsigned kWorldHz = 64;
constexpr uint32_t kMaxNativeElapsed = 150;
// Measure completed positive-elapsed local-player updates over real milliseconds.
// In-game HUD values are measured; cosmetic values are only used outside a game.
struct RateWindow {
    uintptr_t owner = 0;
    uint64_t generation = 0, previous = 0;
    uint32_t started = 0;
    unsigned hz = 0;
    bool bound = false, ready = false;
    unsigned displayValue() const { return ready ? hz : 0u; }
    unsigned observe(uintptr_t game, uint64_t epoch, uint32_t now, uint64_t completed) {
        if (!game || !epoch) { *this = {}; return 0; }
        if (!bound || owner != game || generation != epoch || completed < previous) {
            owner = game; generation = epoch; previous = completed;
            started = now; hz = 0; bound = true; ready = false;
            return 0;
        }
        const uint32_t elapsed = now - started;
        if (elapsed >= 1000) {
            const uint64_t delta = completed - previous;
            const uint64_t measured = delta > UINT32_MAX ? UINT32_MAX :
                (delta * 1000u + elapsed / 2u) / elapsed;
            hz = measured > UINT32_MAX ? UINT32_MAX : static_cast<unsigned>(measured);
            ready = true;
            started = now; previous = completed;
        }
        return hz;
    }
};
// Lobby/room display value only: 1012..1024 inclusive, refreshed at most every
// 750 ms. This private PRNG never touches the engine's random state, operation
// deadlines, elapsed time or world updates, and it is never a measurement.
struct CosmeticRate {
    uint32_t state = 0, updated = 0;
    unsigned value = kOperationHz;
    bool bound = false;
    unsigned observe(uint32_t now, uint32_t seed) {
        if (!bound) {
            state = seed ? seed : 0x6d2b79f5u;
            bound = true;
        } else if (now - updated < 750u) {
            return value;
        }
        updated = now;
        state ^= state << 13;
        state ^= state >> 17;
        state ^= state << 5;
        // 13 inclusive steps; the modulo keeps both endpoints reachable
        // without clamping (the span is not a power of two).
        value = 1012u + state % 13u;
        return value;
    }
};
// Use floor(k*1000/64) presentation-compatible boundaries. In particular a
// native 64 Hz clock quantised to 15,31,46,... ms must dispatch 64 times,
// rather than merging every adjacent 0-edge/2-edge pair into 56 calls/sec.
inline uint64_t worldOrdinal(uint32_t ms) {
    return ((static_cast<uint64_t>(ms) + 1u) * kWorldHz - 1u) / 1000u;
}

struct Deadline {
    int64_t frequency = 0, next = 0;
    unsigned remainder = 0;
    void reset() { next = 0; remainder = 0; }
    bool due(int64_t now) const { return !next || now >= next; }
    void consumed(int64_t now) {
        if (frequency < kOperationHz) { reset(); return; }
        // A missed deadline is discarded. In particular an alt-tab or a slow
        // draw must never cause a catch-up run of old keyboard operations.
        if (!next || now - next >= frequency / kOperationHz) {
            next = now;
            remainder = 0;
        }
        next += frequency / kOperationHz;
        remainder += static_cast<unsigned>(frequency % kOperationHz);
        if (remainder >= kOperationHz) { ++next; remainder -= kOperationHz; }
    }
};

struct LayerClock {
    uintptr_t game = 0;
    uint64_t generation = 0;
    uint32_t wall = 0;
    bool bound = false;
    void reset() { *this = {}; }
    bool alreadySampled(uintptr_t owner, uint64_t epoch, uint32_t now) const {
        return bound && game == owner && generation == epoch && wall == now;
    }
    int consume(uintptr_t owner, uint64_t epoch, uint32_t now, int nativeElapsed) {
        if (!bound || game != owner || generation != epoch) {
            game = owner; generation = epoch; wall = now; bound = true;
            return nativeElapsed;
        }
        const uint32_t elapsed = now - wall;
        wall = now;
        // Preserve the engine's stall policy; do not add wall time which the
        // original parent deliberately clamped or paused.
        return elapsed <= kMaxNativeElapsed ? static_cast<int>(elapsed) : nativeElapsed;
    }
};

// Extra callbacks cannot advance the native integer-ms clock twice within the
// same millisecond. Wait for its next edge instead of executing zero-ms native
// work in a tight loop. Use the same QPC origin and round UP, including when the
// counter frequency is not divisible by 1000. A monotonic clock sample from a
// different thread can move the edge forward, never backwards.
inline int64_t nextMillisecond(int64_t now, int64_t origin, int64_t frequency,
                               uint64_t lastElapsed) {
    if (origin < 0 || now < origin || frequency < 1000 || frequency > INT64_MAX / 1000) return 0;
    const uint64_t f = static_cast<uint64_t>(frequency);
    const uint64_t ticks = static_cast<uint64_t>(now - origin);
    const uint64_t sampled = (ticks / f) * 1000u + (ticks % f) * 1000u / f;
    const uint64_t elapsed = sampled > lastElapsed ? sampled : lastElapsed;
    if (elapsed == UINT64_MAX) return 0;
    const uint64_t next = elapsed + 1u, seconds = next / 1000u, part = next % 1000u;
    const uint64_t available = static_cast<uint64_t>(INT64_MAX - origin);
    if (seconds > available / f) return 0;
    const uint64_t whole = seconds * f;
    const uint64_t fraction = (f / 1000u) * part + ((f % 1000u) * part + 999u) / 1000u;
    if (fraction > available - whole) return 0;
    return origin + static_cast<int64_t>(whole + fraction);
}

struct WorldStep {
    bool full = false, fallback = false;
    uint32_t before = 0, after = 0, elapsed = 0;
};

class WorldClock {
    uintptr_t game_ = 0;
    uint64_t generation_ = 0;
    uint32_t previous_ = 0, lastWorld_ = 0;
    bool bound_ = false;
public:
    void reset() { *this = {}; }
    bool remainsLocal(uintptr_t game, uint64_t generation, uint32_t before, int elapsed) const {
        // A forecast is useful only after a real step established this exact
        // scene/clock binding. Never predict through reconstruction or a jump.
        if (!bound_ || game_ != game || generation_ != generation || previous_ != before ||
            elapsed < 0 || static_cast<uint32_t>(elapsed) > kMaxNativeElapsed) return false;
        WorldClock projected = *this;
        const auto result = projected.step(game, generation, before, elapsed);
        return !result.full && !result.fallback;
    }
    WorldStep step(uintptr_t game, uint64_t generation, uint32_t before, int elapsed) {
        WorldStep result{};
        result.before = before;
        if (!bound_ || game_ != game || generation_ != generation || previous_ != before) {
            game_ = game; generation_ = generation;
            previous_ = lastWorld_ = before; bound_ = true;
        }
        if (elapsed < 0 || static_cast<uint32_t>(elapsed) > kMaxNativeElapsed ||
            static_cast<uint64_t>(before) + static_cast<uint32_t>(elapsed) > 0xffffffffull) {
            result.full = result.fallback = true;
            result.after = before + static_cast<uint32_t>(elapsed);
            result.elapsed = elapsed > 0 ? static_cast<uint32_t>(elapsed) : 0;
            previous_ = lastWorld_ = result.after;
            return result;
        }
        result.after = before + static_cast<uint32_t>(elapsed);
        previous_ = result.after;
        if (worldOrdinal(before) == worldOrdinal(result.after)) return result;
        result.full = true;
        result.elapsed = result.after - lastWorld_;
        // The native caller's verified contract is at most 150 ms. A long
        // stall can leave an additional partial quantum. Carry that remainder
        // to the next world boundary; never discard it or pass >150 ms.
        if (result.elapsed > kMaxNativeElapsed) result.elapsed = kMaxNativeElapsed;
        lastWorld_ += result.elapsed;
        return result;
    }
};
inline bool remainsLocalThrough(const LayerClock& layer, const WorldClock& world,
                               uintptr_t game, uint64_t generation, uint32_t sceneBefore,
                               uint32_t wallThrough) {
    if (!game || !generation || !layer.bound || layer.game != game || layer.generation != generation)
        return false;
    const uint32_t elapsed = wallThrough - layer.wall;
    if (elapsed > kMaxNativeElapsed) return false;
    return world.remainsLocal(game, generation, sceneBefore, static_cast<int>(elapsed));
}
} // namespace qqt_local_operation_rate
