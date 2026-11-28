#pragma once
#include <cstdint>

// Presentation only. No game pointers, collisions, damage, or bubble messages.
namespace qqt_npc_prediction {
constexpr int32_t fixedOne = 256;
constexpr int32_t deadbandPixels = 30;
constexpr uint32_t velocityWindowMs = 48;
constexpr int32_t catchupMs = 120;
constexpr int32_t maximumCatchup = 64; // Q8 pixels/ms = 250 pixels/sec.
constexpr int32_t acceleration = 2;   // Q8 velocity change per millisecond.

struct Sample {
    uint32_t tick = 0;
    int x = 0;
    int y = 0;
};
struct State {
    bool ready = false;
    uint32_t tick = 0;
    int64_t x = 0;
    int64_t y = 0;
    int32_t vx = 0;
    int32_t vy = 0;
};
inline int32_t limit(int64_t value, int32_t maximum) {
    return value > maximum ? maximum : (value < -maximum ? -maximum : static_cast<int32_t>(value));
}
inline int pixel(int64_t value) {
    return static_cast<int>(value >= 0 ? (value + 128) / fixedOne : -((-value + 128) / fixedOne));
}
inline void boundedCorrection(int64_t dx, int64_t dy, int32_t& x, int32_t& y) {
    // Bound first so malformed coordinates cannot overflow the squared norm.
    x = limit(dx * fixedOne / catchupMs, maximumCatchup);
    y = limit(dy * fixedOne / catchupMs, maximumCatchup);
    const int square = x * x + y * y;
    if (square <= maximumCatchup * maximumCatchup) return;
    int length = maximumCatchup + 1;
    while (length * length < square) ++length;
    x = x * maximumCatchup / length;
    y = y * maximumCatchup / length;
}
inline void advance(int32_t target, uint32_t frame, int32_t& speed, int64_t& position) {
    speed += limit(static_cast<int64_t>(target) - speed, acceleration * static_cast<int32_t>(frame));
    position += static_cast<int64_t>(speed) * frame;
}

template<unsigned Capacity>
bool position(const Sample (&samples)[Capacity], unsigned count, unsigned next,
              State& state, uint32_t now, uint32_t latency, int& x, int& y) {
    static_assert(Capacity >= 2, "history needs multiple samples");
    if (!count || count > Capacity || next >= Capacity || latency < 1 || latency > 2000) return false;
    const unsigned oldest = (next + Capacity - count) % Capacity;
    const uint32_t target = now - latency;
    unsigned chosen = oldest;
    bool arrived = false;
    for (unsigned i = 0; i < count; ++i) {
        const unsigned index = (next + Capacity - 1 - i) % Capacity;
        if (static_cast<int32_t>(samples[index].tick - target) <= 0) {
            chosen = index;
            arrived = true;
            break;
        }
    }
    const Sample& host = samples[chosen];
    if (!state.ready || now - state.tick > 500) {
        state = {};
        state.ready = true;
        state.tick = now;
        state.x = static_cast<int64_t>(host.x) * fixedOne;
        state.y = static_cast<int64_t>(host.y) * fixedOne;
    }
    // A newly spawned NPC has no older history. Hold its birth position until
    // a sample actually arrives; never interpolate toward a future host sample.
    if (!arrived) {
        state.tick = now;
        x = pixel(state.x);
        y = pixel(state.y);
        return true;
    }
    unsigned previous = chosen;
    while (previous != oldest && host.tick - samples[previous].tick < velocityWindowMs)
        previous = (previous + Capacity - 1) % Capacity;
    const Sample& before = samples[previous];
    const uint32_t span = host.tick - before.tick;
    int32_t vx = 0, vy = 0;
    if (span > 0 && span <= 250) {
        vx = limit((static_cast<int64_t>(host.x) - before.x) * fixedOne / span, 256);
        vy = limit((static_cast<int64_t>(host.y) - before.y) * fixedOne / span, 256);
    }
    uint32_t frame = now - state.tick;
    if (frame > 100) frame = 100;
    state.tick = now;
    const int64_t dx = static_cast<int64_t>(host.x) - pixel(state.x);
    const int64_t dy = static_cast<int64_t>(host.y) - pixel(state.y);
    // Avoid overflow even for deliberately malformed samples in a replay.
    const bool catchup = dx > deadbandPixels || dx < -deadbandPixels ||
                         dy > deadbandPixels || dy < -deadbandPixels ||
                         dx * dx + dy * dy > deadbandPixels * deadbandPixels;
    if (catchup) {
        int32_t correctionX = 0, correctionY = 0;
        boundedCorrection(dx, dy, correctionX, correctionY);
        vx += correctionX;
        vy += correctionY;
    }
    // The only ongoing position update is velocity integration. Initializing
    // a new/hidden track above is separate from correcting an active track.
    advance(vx, frame, state.vx, state.x);
    advance(vy, frame, state.vy, state.y);
    x = pixel(state.x);
    y = pixel(state.y);
    return true;
}
} // namespace qqt_npc_prediction
