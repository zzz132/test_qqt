#pragma once
// Bounded per-tick history of the local practice player's position. The
// pseudo-secondary mode uses it to let the native monster chase logic target
// the player's position n milliseconds ago without touching the live actor,
// its collision or the native target-selection call sites' ownership.
#include <cstdint>

namespace qqt_practice_target {

// Lead the delayed target by 35 ms, without predicting a future position.
// Historical checkpoint prefixes retain their original full-delay target.
inline uint32_t chaseDelayMs(uint32_t latencyMs, bool legacy = false) {
    return legacy ? latencyMs : (latencyMs > 35 ? latencyMs - 35 : 0);
}

// 2000 ms at the client's 128 Hz simulation clock (7.8 ms/tick) needs at
// most 257 distinct ticks; the game clock can also advance every 1 ms in a
// slowed frame, so 2048 samples cover a full 2000 ms window with margin.
// Storage is bounded and never allocated.
constexpr unsigned kCapacity = 2048;

struct Sample {
    uint32_t tick = 0;
    int row = 0;
    int col = 0;
    float x = 0.0f;
    float y = 0.0f;
};

// Records at most one sample per distinct game clock value. A clock that
// moves backwards (checkpoint rebuild, scene restart, recorded-time rollback)
// clears the history before accepting the new sample. Selection returns the
// newest sample whose tick is at or before now-delay; if the whole history is
// newer than that cutoff (the scene is younger than n), the oldest available
// sample is used. No wall clock enters either operation.
class History {
public:
    void reset() {
        begin_ = count_ = 0;
        lastTick_ = 0;
        hasTick_ = false;
    }
    bool observe(uint32_t tick, int row, int col, float x, float y) {
        if (hasTick_ && static_cast<int32_t>(tick - lastTick_) < 0) reset();
        if (hasTick_ && tick == lastTick_) return false;
        Sample& slot = samples_[(begin_ + count_) % kCapacity];
        slot.tick = tick;
        slot.row = row;
        slot.col = col;
        slot.x = x;
        slot.y = y;
        if (count_ == kCapacity) begin_ = (begin_ + 1) % kCapacity;
        else ++count_;
        lastTick_ = tick;
        hasTick_ = true;
        return true;
    }
    // Newest sample at or before now-delay; if the scene is younger than the
    // delay, the oldest available sample. Returns the sample so callers can
    // report the exact history clock that was used.
    const Sample* pick(uint32_t now, uint32_t delayMs) const {
        if (!count_) return nullptr;
        const uint32_t cutoff = now - delayMs;
        for (unsigned i = count_; i-- > 0;) {
            const Sample& sample = at(i);
            if (static_cast<int32_t>(sample.tick - cutoff) <= 0) return &sample;
        }
        return &at(0);
    }
    bool select(uint32_t now, uint32_t delayMs, int& row, int& col) const {
        const Sample* sample = pick(now, delayMs);
        if (!sample) return false;
        row = sample->row;
        col = sample->col;
        return true;
    }
    unsigned count() const { return count_; }
    bool empty() const { return count_ == 0; }
    uint32_t lastTick() const { return lastTick_; }
    bool hasTick() const { return hasTick_; }
    const Sample& at(unsigned index) const {
        return samples_[(begin_ + index) % kCapacity];
    }

private:
    Sample samples_[kCapacity];
    unsigned begin_ = 0;
    unsigned count_ = 0;
    uint32_t lastTick_ = 0;
    bool hasTick_ = false;
};

// Native 0x6200CE truncates the float (not floorf); practice coordinates are
// validated finite and non-negative before this helper, so the integer
// conversion followed by signed division by 40 is numerically identical.
inline int cellOf(float value) {
    return static_cast<int>(value) / 40;
}

// Gate for the real chase substitution. Every flag is filled by the caller
// from the reviewed client fields (see the 0x7A1F54 class evidence): the
// state-4 body 0x5BB33A writes actor+0x8EC/0x8ED from the target actor's live
// cell, so the delay may only touch an actor that is provably this scene's
// chase NPC whose target is the local player. This helper fixes the accepted
// combination so the decision table is testable without the engine.
struct ChaseGate {
    bool pseudoMode = false;      // practice+dventure+pseudo client, n > 0
    bool scene = false;           // game == activeConstructedGame, same generation
    bool owner = false;           // actor+0x3FC == game+0x1310
    bool actorClass = false;      // actor vtable == 0x7A1F54
    bool chaseFlag = false;       // actor+0x8A8 == 1
    bool targetIsPlayer = false;  // actor+0x8E4 == game+0x4B34, actor != player
    bool history = false;         // at least one sampled tick
};
inline bool chaseEligible(const ChaseGate& gate) {
    return gate.pseudoMode && gate.scene && gate.owner && gate.actorClass &&
           gate.chaseFlag && gate.targetIsPlayer && gate.history;
}

// Cell the path finder must receive. When the gate is open the sample is
// authoritative; an out-of-range sample leaves the native live cell in place
// instead of handing the path finder a cell it never accepted.
struct ChaseGoal {
    bool replace = false;
    int col = 0;
    int row = 0;
};
inline ChaseGoal delayedGoal(const Sample* sample, int maxCell) {
    ChaseGoal goal;
    if (!sample || sample->col < 0 || sample->col > maxCell ||
        sample->row < 0 || sample->row > maxCell) return goal;
    goal.replace = true;
    goal.col = sample->col;
    goal.row = sample->row;
    return goal;
}

}  // namespace qqt_practice_target
