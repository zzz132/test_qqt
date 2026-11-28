#include "local_operation_rate.h"
#include <cstdio>
#include <cstdlib>
#include <initializer_list>

using namespace qqt_local_operation_rate;
static void need(bool value, const char* message) {
    if (!value) { std::fprintf(stderr, "FAIL %s\n", message); std::exit(1); }
}

int main() {
    RateWindow rate{};
    need(rate.observe(1, 1, 100, 10) == 0, "HUD waits for a measured interval");
    need(!rate.ready && rate.displayValue() == 0, "in-game warm-up cannot invent the requested rate");
    need(rate.observe(1, 1, 1099, 1033) == 0, "HUD does not publish a partial second");
    need(rate.observe(1, 1, 1100, 1034) == 1024, "HUD reports actual completed updates");
    need(rate.observe(1, 1, 2350, 2034) == 800, "HUD uses actual elapsed time, not the target or draw cap");
    need(rate.observe(1, 1, 3350, 2034) == 0, "no completed operations displays zero");
    need(rate.ready && rate.displayValue() == 0, "a real zero-rate measurement is not replaced with a target");
    need(rate.observe(1, 2, 3350, 2034) == 0, "same-address reconstruction resets the measurement");
    need(rate.observe(1, 2, 4350, 10) == 0, "a reset completion counter cannot underflow");
    rate.observe(0, 0, 4350, 10);
    rate.observe(1, 3, 0xffffff00u, 0);
    need(rate.observe(1, 3, 744, 64) == 64, "HUD measurement survives DWORD rollover");
    need(rate.observe(0, 0, 1000, 9999) == 0, "no live local actor clears the HUD");
    need(!rate.ready && rate.displayValue() == 0, "cleared measurement cannot publish a stale or synthetic rate");
    std::puts("PASS actual local-update diagnostic rates, irregular draws, pause and lifecycle");

    CosmeticRate cosmetic{};
    const unsigned firstCosmetic = cosmetic.observe(0xffffff00u, 0);
    need(firstCosmetic >= 1012 && firstCosmetic <= 1024, "first cosmetic value is bounded even with a zero seed");
    need(cosmetic.observe(493, 99) == firstCosmetic, "cosmetic value is held across draws and DWORD rollover");
    unsigned seen = 0;
    uint32_t displayTime = 494;
    for (unsigned i = 0; i < 1024; ++i, displayTime += 750) {
        const unsigned value = cosmetic.observe(displayTime, i);
        need(value >= 1012 && value <= 1024, "cosmetic lobby rate stays in the inclusive requested range");
        seen |= 1u << (value - 1012);
        need(cosmetic.observe(displayTime + 749, i) == value, "high render rates cannot accelerate cosmetic changes");
    }
    need(seen == 0x1fffu, "both range endpoints and all intermediate values are reachable");
    need(rate.observe(2, 1, 1000, 0) == 0 && rate.observe(2, 1, 2000, 64) == 64,
        "cosmetic redraws leave the actual diagnostic measurement independent");
    std::puts("PASS cosmetic FPS bounds, refresh cadence, rollover and independent diagnostics");

    Deadline due{};
    due.frequency = 10000000;
    int64_t now = 10000000, start = now;
    for (unsigned i = 1; i <= 1024 * 60; ++i) {
        need(due.due(now), "scheduled operation is due");
        due.consumed(now);
        const int64_t error = due.next - (start + static_cast<int64_t>(i) * due.frequency / 1024);
        need(error >= -1 && error <= 1, "fractional QPC periods must not drift");
        need(!due.due(due.next - 1), "do not dispatch early");
        now = due.next;
    }
    now += due.frequency * 30;
    due.consumed(now);
    need(due.next > now && due.next - now <= due.frequency / 1024 + 1,
        "long pause discards old deadlines instead of bursting");
    std::puts("PASS QPC cadence, fractional remainder and no catch-up burst");

    LayerClock layer{};
    need(layer.consume(1, 1, 100, 7) == 7, "initial native elapsed is preserved");
    int sum = 0;
    for (uint32_t t = 101; t <= 104; ++t) sum += layer.consume(1, 1, t, 4);
    need(sum == 4, "three extra operations plus render operation consume four ms, not seven");
    need(layer.consume(1, 1, 104, 4) == 0, "same millisecond adds no game time");
    need(layer.alreadySampled(1, 1, 104), "consumed millisecond coalesces extra work");
    need(!layer.alreadySampled(1, 1, 105) && !layer.alreadySampled(1, 2, 104) &&
         !layer.alreadySampled(2, 1, 104), "fresh time, scene or owner never inherits an old sample");
    need(layer.consume(1, 2, 104, 3) == 3, "same-address new generation starts a native boundary");
    need(layer.consume(1, 2, 10000, 150) == 150, "native long-stall clamp is retained");
    layer.reset();
    layer.consume(1, 3, 0xffffffffu, 1);
    need(layer.consume(1, 3, 0, 4) == 1, "wall clock DWORD rollover conserves one ms");
    std::puts("PASS no duplicated layer time, lifecycle and wall clock rollover");

    for (const int64_t f : {1000ll, 1000000ll, 10000003ll}) {
        const int64_t origin = 1234567;
        for (uint64_t ms = 0; ms < 2000; ++ms) {
            const int64_t tick = origin + static_cast<int64_t>((ms * f + 999u) / 1000u);
            const int64_t next = nextMillisecond(tick, origin, f, ms);
            need(next > tick, "coalesced extra operation always waits for a future edge");
            need((next - origin) * 1000 / f == static_cast<int64_t>(ms + 1),
                 "next edge advances exactly one native millisecond");
            need((next - origin - 1) * 1000 / f == static_cast<int64_t>(ms),
                 "non-divisible frequencies never round to an early edge");
        }
    }
    need(nextMillisecond(100000, 0, 1000000, 102) == 103000,
         "later monotonic sample from another thread moves the edge forward");
    need(nextMillisecond(90000000, 0, 1000000, 1) == 90001000,
         "stalls discard historical deadlines and wait only for the current edge");
    need(nextMillisecond(100, 101, 1000000, 0) == 0 &&
         nextMillisecond(100, 0, 0, 0) == 0 &&
         nextMillisecond(100, 0, INT64_MAX, 0) == 0 &&
         nextMillisecond(100, 0, 1000000, UINT64_MAX) == 0 &&
         nextMillisecond(INT64_MAX, INT64_MAX - 10, 1000000, 0) == 0,
         "invalid or overflowing clock cannot create a spin deadline");
    need(nextMillisecond(4294967296000ll, 0, 1000000, 4294967296ull) == 4294967297000ll,
         "QPC scheduling survives the native DWORD clock rollover");
    std::puts("PASS native-ms edge coalescing, exact rounding, stalls and overflow");

    for (unsigned hz : {64u, 128u, 256u, 1024u}) {
        WorldClock world{};
        uint32_t clock = 0;
        uint64_t worldMs = 0, localMs = 0;
        unsigned full = 0, zeros = 0;
        for (unsigned i = 1; i <= hz * 10; ++i) {
            const uint32_t next = static_cast<uint64_t>(i) * 1000u / hz;
            const int dt = static_cast<int>(next - clock);
            const auto result = world.step(1, 1, clock, dt);
            need(!result.fallback, "normal cadence is never a fallback");
            need(result.after == next, "scene clock advances every local step");
            if (!dt) ++zeros;
            if (result.full) { ++full; worldMs += result.elapsed; }
            localMs += dt;
            clock = result.after;
        }
        need(full == 640, "all requested local cadences dispatch exactly 64 world updates per second");
        need(worldMs == 10000 && localMs == 10000, "world and local consume the same ten real seconds");
        need(hz != 1024 || zeros == 240, "1024 callbacks retain zero-ms substeps rather than inventing time");
    }
    std::puts("PASS 64/128/256/1024 cadence, world rate and elapsed-time conservation");

    WorldClock world{};
    world.step(10, 1, 0, 14);
    auto fresh = world.step(10, 2, 0, 1);
    need(!fresh.full && fresh.after == 1, "same address rebuilt scene discards old partial world interval");
    auto first = world.step(10, 2, 1, 15);
    need(first.full && first.elapsed == 16, "rebuilt scene has its own first complete world step");
    auto jump = world.step(10, 2, 1000, 16);
    need(jump.full && jump.elapsed == 16, "external clock restoration has no stale catch-up debt");
    auto stall = world.step(10, 2, 1016, 4000);
    need(stall.full && stall.fallback && stall.elapsed == 4000, "out-of-contract caller retains one native call");
    auto wrap = world.step(10, 3, 0xfffffffcu, 8);
    need(wrap.full && wrap.fallback && wrap.after == 4, "scene rollover cannot create a huge loop");
    auto negative = world.step(10, 4, 100, -1);
    need(negative.full && negative.fallback, "unknown negative elapsed passes through explicitly");
    world.reset();
    world.step(10, 5, 0, 14);
    auto clamped = world.step(10, 5, 14, 150);
    need(clamped.full && !clamped.fallback && clamped.after == 164 && clamped.elapsed == 150,
        "pending partial world time never exceeds the verified native step bound");
    auto remainder = world.step(10, 5, 164, 7);
    need(remainder.full && remainder.elapsed == 21 && remainder.after == 171,
        "partial time before a long stall is carried, not dropped");
    std::puts("PASS reconstructed identity, restored clock, stall and rollover boundaries");
    LayerClock forecastLayer{};
    WorldClock forecastWorld{};
    need(!remainsLocalThrough(forecastLayer, forecastWorld, 1, 1, 0, 1),
         "unbound clocks cannot authorize a light budget");
    forecastLayer.consume(1, 1, 500, 0);
    forecastWorld.step(1, 1, 0, 0);
    need(remainsLocalThrough(forecastLayer, forecastWorld, 1, 1, 0, 514),
         "a known horizon ending before the first world boundary stays local");
    need(!remainsLocalThrough(forecastLayer, forecastWorld, 1, 1, 0, 515),
         "including a world boundary always selects the common peak");
    need(!remainsLocalThrough(forecastLayer, forecastWorld, 2, 1, 0, 501) &&
         !remainsLocalThrough(forecastLayer, forecastWorld, 1, 2, 0, 501) &&
         !remainsLocalThrough(forecastLayer, forecastWorld, 1, 1, 1, 501),
         "foreign owner, rebuilt epoch and externally changed scene clock are unknown");
    need(!remainsLocalThrough(forecastLayer, forecastWorld, 1, 1, 0, 499) &&
         !remainsLocalThrough(forecastLayer, forecastWorld, 1, 1, 0, 651),
         "backwards wall time and native elapsed overflow cannot predict light work");
    forecastLayer.reset(); forecastWorld.reset();
    forecastLayer.consume(1, 1, 0xffffffffu, 0);
    forecastWorld.step(1, 1, 1, 0);
    need(remainsLocalThrough(forecastLayer, forecastWorld, 1, 1, 1, 0),
         "a genuine DWORD wall rollover preserves a short horizon");
    unsigned localForecasts = 0;
    for (uint32_t before = 0; before <= 1000; ++before) {
        LayerClock l{}; WorldClock w{};
        l.consume(7, 9, 2000, 0); w.step(7, 9, before, 0);
        for (uint32_t dt = 0; dt <= 32; ++dt) {
            if (!remainsLocalThrough(l, w, 7, 9, before, 2000 + dt)) continue;
            ++localForecasts;
            for (uint32_t prefix = 0; prefix <= dt; ++prefix) {
                WorldClock check = w;
                const auto projected = check.step(7, 9, before, static_cast<int>(prefix));
                need(!projected.full && !projected.fallback,
                     "an accepted horizon has no world update at any earlier dispatch");
            }
        }
        // Prediction must not consume game time or partial world debt.
        WorldClock reference{}; reference.step(7, 9, before, 0);
        const auto actual = w.step(7, 9, before, 32);
        const auto expected = reference.step(7, 9, before, 32);
        need(actual.full == expected.full && actual.elapsed == expected.elapsed && actual.after == expected.after,
             "forecasting leaves the actual world clock unchanged");
    }
    need(localForecasts > 1000, "horizon property checks exercised local intervals");
    std::puts("PASS conservative full-horizon forecast, identity, boundaries and nonmutation");
    return 0;
}
