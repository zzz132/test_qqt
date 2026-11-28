#include <cassert>
#include <cstdio>
#include <windows.h>
#include "practice_peer.h"

static uint64_t testNow = 123456789;
static uint64_t __cdecl fakeClock() { return testNow; }

int main() {
    static_assert(sizeof(void*) == 4, "actual x86 ABI fixture");
    using namespace qqt_practice_peer;

    // The configured delay is one bounded value, not a negative/overflowing
    // tick count. Deadline arithmetic stays in 64-bit monotonic milliseconds.
    assert(!validLatency(-1));
    assert(validLatency(0));
    assert(validLatency(maximumLatencyMs));
    assert(!validLatency(maximumLatencyMs + 1));
    assert(clampLatency(-100) == 0);
    assert(clampLatency(500) == 500);
    assert(clampLatency(9000) == maximumLatencyMs);

    // A small positive modular delta is exactly what happens at DWORD wrap;
    // a signed subtraction check misses it and would move time backwards.
    TickExtender wrapping;
    assert(wrapping.sample(0xfffffff0u) == 0xfffffff0ull);
    assert(wrapping.sample(0x10u) == 0x100000010ull);
    assert(wrapping.sample(0x20u) == 0x100000020ull);
    TickExtender ordinary;
    assert(ordinary.sample(0u) == 0);
    assert(ordinary.sample(2000u) == 2000);

    setClockForTest(&fakeClock);
    assert(nowMs() == testNow);
    assert(deadline(nowMs(), 600) == testNow + 600);
    assert(deadline(nowMs(), 9000) == testNow + maximumLatencyMs);
    assert(reached(nowMs() + 600, deadline(nowMs(), 600)));
    assert(!reached(nowMs() + 599, deadline(nowMs(), 600)));
    testNow += 2000;
    assert(deadline(nowMs(), 2000) == testNow + 2000);

    // Production clock starts at the first local epoch and must never move
    // backwards. The QPC-failure fallback rebase is code-reviewed here but
    // cannot be forced by this fixture; it remains marked for review.
    setClockForTest(nullptr);
    const uint64_t first = nowMs();
    Sleep(2);
    const uint64_t second = nowMs();
    assert(second >= first);
    const uint64_t tickFirst = systemTickMs64();
    Sleep(1);
    const uint64_t tickSecond = systemTickMs64();
    assert(tickFirst > 0 && tickSecond >= tickFirst);

    // A scene is identified by pointer plus adapter generation. Reusing the
    // same allocation for a reopened stage must still invalidate old queues.
    int firstScene = 1, secondScene = 2;
    Session session;
    assert(!session.active());
    assert(session.observe(&firstScene, 7));
    assert(session.active() && session.resets == 1);
    assert(!session.observe(&firstScene, 7));
    assert(session.observe(&firstScene, 8));
    assert(session.resets == 2);
    assert(session.matches(&firstScene, 8));
    assert(session.observe(&secondScene, 8));
    assert(session.resets == 3);
    assert(session.observe(&firstScene, 7));
    assert(session.resets == 4);
    assert(session.observe(nullptr, 7));
    assert(!session.active() && session.resets == 5);
    session.clear();
    assert(!session.active() && session.resets == 5);

    std::printf("Practice peer: latency bounds, monotonic clock, deadline and scene generation PASS (resets=%u)\n",
                session.resets);
    return 0;
}
