#include "practice_target_history.h"
#include <cassert>
#include <cstdio>

using qqt_practice_target::History;

int main() {
    History h;
    int row = -1, col = -1;
    assert(!h.select(0, 0, row, col));

    // One sample per distinct native clock tick.
    assert(h.observe(100, 2, 3, 120.0f, 80.0f));
    assert(!h.observe(100, 9, 9, 360.0f, 360.0f));
    assert(h.observe(116, 2, 4, 160.0f, 80.0f));
    assert(h.observe(132, 2, 5, 200.0f, 80.0f));
    assert(h.count() == 3);

    // Exact cutoff selects the sample at now-delay and reports its clock.
    assert(h.select(132, 32, row, col) && row == 2 && col == 3);
    assert(h.pick(132, 32) && h.pick(132, 32)->tick == 100);
    assert(h.pick(132, 48) && h.pick(132, 48)->tick == 100);
    assert(!History().pick(0, 0));
    // Latest sample at or before a cutoff between two samples.
    assert(h.select(140, 32, row, col) && row == 2 && col == 3);
    // Delay zero observes the newest sample.
    assert(h.select(132, 0, row, col) && row == 2 && col == 5);
    // A scene younger than n uses the oldest available sample.
    assert(h.select(132, 200, row, col) && row == 2 && col == 3);
    // Dynamic n reuses the same history without reseeding it.
    assert(h.select(132, 16, row, col) && row == 2 && col == 4);

    // The tick wraps as a uint32; signed differences keep ordering.
    History wrap;
    assert(wrap.observe(0xfffffff0u, 1, 1, 40.0f, 40.0f));
    assert(wrap.observe(0x00000000u, 1, 2, 80.0f, 40.0f));
    assert(wrap.observe(0x00000010u, 1, 3, 120.0f, 40.0f));
    assert(wrap.select(0x00000010u, 0x20u, row, col) && row == 1 && col == 1);
    assert(wrap.select(0x00000010u, 0x10u, row, col) && row == 1 && col == 2);

    // A backwards clock (rollback/restart with a stale generation) clears all
    // older samples instead of selecting across the discontinuity.
    assert(wrap.observe(0x00000004u, 3, 7, 280.0f, 120.0f));
    assert(wrap.count() == 1);
    assert(wrap.select(0x00000004u, 0, row, col) && row == 3 && col == 7);

    // Capacity is fixed and evicts oldest first.
    History full;
    for (unsigned tick = 0; tick <= qqt_practice_target::kCapacity; ++tick)
        assert(full.observe(tick, 0, static_cast<int>(tick & 0x3f), 0.0f, 0.0f));
    assert(full.count() == qqt_practice_target::kCapacity);
    assert(full.at(0).tick == 1);
    assert(full.lastTick() == qqt_practice_target::kCapacity);

    // Cell conversion matches floorf then signed division by 40.
    assert(qqt_practice_target::cellOf(0.0f) == 0);
    assert(qqt_practice_target::cellOf(39.9f) == 0);
    assert(qqt_practice_target::cellOf(40.0f) == 1);
    assert(qqt_practice_target::cellOf(79.99f) == 1);
    assert(qqt_practice_target::cellOf(80.0f) == 2);

    // Real state-4 chase gate: only the exact reviewed combination may hand
    // the path finder the delayed cell. A single missing precondition keeps
    // the native live cell, so patrol/other classes/other targets stay native.
    qqt_practice_target::ChaseGate gate;
    gate.pseudoMode = gate.scene = gate.owner = gate.actorClass = gate.chaseFlag =
        gate.targetIsPlayer = gate.history = true;
    assert(qqt_practice_target::chaseEligible(gate));
    bool* flags[] = {&gate.pseudoMode, &gate.scene, &gate.owner, &gate.actorClass,
                     &gate.chaseFlag, &gate.targetIsPlayer, &gate.history};
    for (bool* flag : flags) {
        *flag = false;
        assert(!qqt_practice_target::chaseEligible(gate));
        *flag = true;
        assert(qqt_practice_target::chaseEligible(gate));
    }

    // Delayed goal cell: used only for an in-range sample; null, negative and
    // oversize samples leave the native live cell in place.
    qqt_practice_target::Sample sample;
    sample.col = 14;
    sample.row = 11;
    auto goal = qqt_practice_target::delayedGoal(&sample, 63);
    assert(goal.replace && goal.col == 14 && goal.row == 11);
    assert(!qqt_practice_target::delayedGoal(nullptr, 63).replace);
    sample.col = 64;
    assert(!qqt_practice_target::delayedGoal(&sample, 63).replace);
    sample.col = -1;
    assert(!qqt_practice_target::delayedGoal(&sample, 63).replace);
    sample.col = 0;
    sample.row = 63;
    assert(qqt_practice_target::delayedGoal(&sample, 63).replace);
    sample.row = 64;
    assert(!qqt_practice_target::delayedGoal(&sample, 63).replace);

    // Distinguish now-n+35 from now-n-35, and clamp the default35 at now.
    History led;
    for (uint32_t tick = 0; tick <= 200; ++tick)
        led.observe(tick, 0, static_cast<int>(tick), float(tick), 0);
    const uint32_t latencies[] = {0, 1, 34, 35, 36, 49, 50, 100, 200, 2000};
    const uint32_t cutoffs[] = {200, 200, 200, 200, 199, 186, 185, 135, 35, 0};
    for (unsigned i = 0; i < sizeof(latencies) / sizeof(latencies[0]); ++i) {
        assert(led.pick(200, qqt_practice_target::chaseDelayMs(latencies[i]))->tick == cutoffs[i]);
        assert(qqt_practice_target::chaseDelayMs(latencies[i], true) == latencies[i]);
    }
    std::puts("PASS target history: per-tick sampling, newest <= cutoff, history bounds, 35ms lead/clamp, legacy delay, wrap/reset, chase gates");
    return 0;
}
