#include "local_operation_diagnostics.h"
#include <cstdio>
#include <cstdlib>
#include <new>

namespace d = qqt_local_operation_diagnostics;
static unsigned checks = 0, failures = 0;
static unsigned allocations = 0;
void* operator new(std::size_t size) {
    ++allocations;
    if (void* p = std::malloc(size ? size : 1)) return p;
    throw std::bad_alloc();
}
void operator delete(void* p) noexcept { std::free(p); }
void* operator new[](std::size_t size) { return ::operator new(size); }
void operator delete[](void* p) noexcept { ::operator delete(p); }

#define CHECK(test) do { ++checks; if (!(test)) { ++failures; \
    std::printf("FAIL line %u: %s\n", static_cast<unsigned>(__LINE__), #test); } } while (0)

static constexpr uintptr_t game = 0x12340000u;
static constexpr int64_t frequency = 10000000;
static const d::Distribution& distribution(const d::Snapshot& s, d::Channel c) {
    return s.metrics[static_cast<unsigned>(c)].values;
}

static void cadence() {
    d::Recorder r;
    CHECK(!r.snapshot().active);
    CHECK(!r.observeCompletion(d::Channel::Player, game, 1, 0));
    CHECK(r.start(frequency, game, 1));
    for (int64_t i = 0; i <= 1024; ++i)
        CHECK(r.observeCompletion(d::Channel::Player, game, 1, i * frequency / 1024));
    for (int64_t i = 0; i <= 64; ++i)
        CHECK(r.observeCompletion(d::Channel::World, game, 1, i * frequency / 64));
    const auto s = r.snapshot();
    const auto& p = distribution(s, d::Channel::Player);
    const auto& w = distribution(s, d::Channel::World);
    CHECK(s.schema == 1 && s.session == 1 && s.active && s.frequency == frequency);
    CHECK(s.metrics[0].completed == 1025 && p.count == 1024 && p.totalTicks == frequency);
    CHECK(p.minTicks == 9765 && p.maxTicks == 9766 && p.bins[3] == 1024);
    CHECK(s.metrics[1].completed == 65 && w.count == 64 && w.totalTicks == frequency);
    CHECK(w.minTicks == 156250 && w.maxTicks == 156250 && w.bins[9] == 64);
    CHECK(!s.clockErrors && !s.scopeDrops && !s.staleReturns);
    const auto again = r.snapshot();
    CHECK(again.metrics[0].completed == s.metrics[0].completed);
    CHECK(again.metrics[1].values.count == s.metrics[1].values.count);
}

static void tailsWithEqualMean() {
    d::Recorder uniform, stalled;
    CHECK(uniform.start(frequency, game, 2));
    CHECK(stalled.start(frequency, game, 2));
    int64_t a = 0, b = 0;
    uniform.observeCompletion(d::Channel::Player, game, 2, a);
    stalled.observeCompletion(d::Channel::Player, game, 2, b);
    for (unsigned i = 0; i < 100; ++i) {
        a += 10000;
        b += i < 95 ? 5000 : 105000;
        uniform.observeCompletion(d::Channel::Player, game, 2, a);
        stalled.observeCompletion(d::Channel::Player, game, 2, b);
    }
    const auto us = uniform.snapshot(), ss = stalled.snapshot();
    const auto& u = distribution(us, d::Channel::Player);
    const auto& s = distribution(ss, d::Channel::Player);
    CHECK(u.count == s.count && u.totalTicks == s.totalTicks);
    CHECK(u.maxTicks == 10000 && s.maxTicks == 105000);
    CHECK(u.bins[3] == 100 && s.bins[1] == 95 && s.bins[9] == 5);
    // A long stall is retained. The recorder does not clamp or relabel time.
    stalled.observeCompletion(d::Channel::Player, game, 2, b + 10000000);
    const auto longGap = stalled.snapshot();
    CHECK(distribution(longGap, d::Channel::Player).bins[15] == 1);
    CHECK(distribution(longGap, d::Channel::Player).maxTicks == 10000000);
}

static void boundariesAndLayer() {
    d::Recorder r;
    CHECK(r.start(frequency + 3, game, 3));
    r.observeCompletion(d::Channel::Player, game, 3, 0);
    r.observeCompletion(d::Channel::Player, game, 3, 2500);
    r.observeCompletion(d::Channel::Player, game, 3, 5001);
    r.observeCompletion(d::Channel::Player, game, 3, 5001);
    r.observeCompletion(d::Channel::Player, game, 3, 2505001);
    r.observeCompletion(d::Channel::Player, game, 3, 5005002);
    const auto s = r.snapshot();
    const auto& p = distribution(s, d::Channel::Player);
    CHECK(p.count == 5 && p.bins[0] == 2 && p.bins[1] == 1);
    CHECK(p.bins[14] == 1 && p.bins[15] == 1 && p.minTicks == 0);
    const auto token = r.beginLayer(game, 3, 9000000);
    CHECK(r.endLayer(token, game, 3, 9000040));
    const auto cost = r.snapshot();
    CHECK(cost.metrics[2].completed == 1 && cost.metrics[2].values.count == 1);
    CHECK(cost.metrics[2].values.totalTicks == 40 && cost.metrics[2].values.bins[0] == 1);
    CHECK(!r.observeCompletion(d::Channel::LayerInclusive, game, 3, 9000050));
    CHECK(!r.observeCompletion(static_cast<d::Channel>(99), game, 3, 9000050));
    CHECK(r.snapshot().metrics[2].completed == 1);
}

static void lifecycleAndBadClock() {
    d::Recorder r;
    CHECK(!r.start(0, game, 4));
    CHECK(!r.start(-1, game, 4));
    CHECK(!r.start(frequency, 0, 4));
    CHECK(!r.start(frequency, game, 0));
    CHECK(r.start(frequency, game, 4));
    CHECK(r.observeCompletion(d::Channel::Player, game, 4, 100));
    CHECK(r.observeCompletion(d::Channel::Player, game, 4, 200));
    CHECK(r.observeCompletion(d::Channel::Player, game, 4, 150));
    CHECK(r.observeCompletion(d::Channel::Player, game, 4, 250));
    CHECK(!r.observeCompletion(d::Channel::Player, game, 4, -1));
    CHECK(r.observeCompletion(d::Channel::Player, game, 4, 1000));
    const auto badLayer = r.beginLayer(game, 4, 2000);
    CHECK(!r.endLayer(badLayer, game, 4, 1999));
    auto s = r.snapshot();
    CHECK(s.clockErrors == 3 && s.metrics[0].completed == 6);
    CHECK(s.metrics[0].values.count == 2 && s.metrics[0].values.totalTicks == 200);
    CHECK(s.metrics[2].completed == 1 && s.metrics[2].values.count == 0);
    const auto oldToken = r.beginLayer(game, 4, 3000);
    const auto epoch = s.session;
    CHECK(r.start(frequency, game, 5)); // same address, new scene generation
    CHECK(!r.endLayer(oldToken, game, 5, 3100));
    s = r.snapshot();
    CHECK(s.session == epoch + 1 && s.staleReturns == 1 && !s.metrics[2].completed);
    CHECK(r.observeCompletion(d::Channel::Player, game, 5, 4000));
    CHECK(!r.observeCompletion(d::Channel::Player, game, 4, 5000));
    CHECK(!r.snapshot().active && r.snapshot().scopeDrops == 1);
    CHECK(!r.observeCompletion(d::Channel::Player, game, 5, 6000));
    CHECK(r.start(frequency, game + 4, 6));
    CHECK(r.observeCompletion(d::Channel::Player, game + 4, 6, 0));
    r.stop();
    CHECK(!r.observeCompletion(d::Channel::Player, game + 4, 6, 10000000));
    CHECK(!r.snapshot().metrics[0].values.count);
    CHECK(!r.start(0, game, 7));
    CHECK(!r.snapshot().active && r.snapshot().metrics[0].completed == 1);
}

static void arithmeticSaturation() {
    uint64_t ticks[d::kBinCount - 1]{};
    d::Distribution x;
    x.count = x.totalTicks = x.bins[15] = UINT64_MAX;
    x.add(1, ticks);
    CHECK(x.saturated && x.count == UINT64_MAX && x.totalTicks == UINT64_MAX);
    CHECK(x.bins[15] == UINT64_MAX);
    d::Recorder r;
    CHECK(r.start(INT64_MAX, game, 8));
    r.observeCompletion(d::Channel::World, game, 8, 0);
    r.observeCompletion(d::Channel::World, game, 8, INT64_MAX);
    const auto s = r.snapshot();
    CHECK(s.metrics[1].values.totalTicks == static_cast<uint64_t>(INT64_MAX));
    CHECK(s.metrics[1].values.bins[15] == 1 && !s.metrics[1].values.saturated);
}

int main() {
    static_assert(sizeof(void*) == 4, "run the actual x86 fixture");
    cadence();
    tailsWithEqualMean();
    boundariesAndLayer();
    lifecycleAndBadClock();
    arithmeticSaturation();
    CHECK(allocations == 0);
    std::printf("checks=%u failures=%u allocations=%u recorder_bytes=%u snapshot_bytes=%u\n",
        checks, failures, allocations, static_cast<unsigned>(sizeof(d::Recorder)),
        static_cast<unsigned>(sizeof(d::Snapshot)));
    return failures ? 1 : 0;
}
