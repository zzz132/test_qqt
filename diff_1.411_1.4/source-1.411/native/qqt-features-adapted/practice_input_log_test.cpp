// Offline tests for the PQIL codec and the fast-forward driver. The fake engine
// models only a clock and an input trace, so passing tests prove codec bounds,
// boundary preflight and clock verification, not gameplay.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <cassert>
#include <cstdio>

#include "practice_input_log.h"

using namespace qqt_practice_input;

namespace {

Log sample() {
    Log log;
    log.firstTick = 1000;
    log.count = 5;
    log.entries[0] = {1, 0x01, 0};   // step
    log.entries[1] = {16, 0x01, 0};  // keep stepping
    log.entries[2] = {16, 0x10, 3};  // item slot 3
    log.entries[3] = {8, 0x20, 2};   // bubble power 2
    log.entries[4] = {40, 0x00, 0 }; // release (boundaries: 1000,1001,1017,1033,1041,1081)
    return log;
}

void expectEncode(const Log& log, Result expected) {
    unsigned char bytes[kMaxFileBytes];
    unsigned size = 0;
    assert(encode(log, bytes, sizeof(bytes), size) == expected);
}

void testCodec() {
    const Log log = sample();
    unsigned char bytes[kMaxFileBytes];
    unsigned size = 0;
    assert(encode(log, bytes, sizeof(bytes), size) == Result::Ok);
    assert(size == kHeaderBytes + log.count * kEntryBytes);
    Log decoded;
    assert(decode(bytes, size, decoded) == Result::Ok);
    assert(decoded.firstTick == log.firstTick && decoded.count == log.count);
    for (unsigned i = 0; i < log.count; ++i) {
        assert(decoded.entries[i].tickDelta == log.entries[i].tickDelta);
        assert(decoded.entries[i].mask == log.entries[i].mask);
        assert(decoded.entries[i].param == log.entries[i].param);
    }
    unsigned char again[kMaxFileBytes];
    unsigned size2 = 0;
    assert(encode(decoded, again, sizeof(again), size2) == Result::Ok);
    assert(size2 == size && !std::memcmp(bytes, again, size));
    // Every truncation is refused.
    for (unsigned cut = 0; cut < size; ++cut) {
        Log ignored;
        assert(decode(bytes, cut, ignored) != Result::Ok);
    }
    unsigned char copy[kMaxFileBytes];
    std::memcpy(copy, bytes, size);
    copy[0] = 'X';
    Log ignored;
    assert(decode(copy, size, ignored) == Result::BadMagic);
    std::memcpy(copy, bytes, size);
    copy[4] = 9;
    assert(decode(copy, size, ignored) == Result::BadVersion);
    std::memcpy(copy, bytes, size);
    copy[6] = 0x88;  // 5000 > kMaxEntries
    copy[7] = 0x13;
    assert(decode(copy, size, ignored) == Result::BadCount);
    std::memcpy(copy, bytes, size);
    copy[kHeaderBytes + 3] ^= 1;
    assert(decode(copy, size, ignored) == Result::BadCrc);
    // Legal delta boundaries survive encode and decode unchanged.
    const uint16_t deltas[3] = {0, 1, kMaxTickDelta};
    for (uint16_t delta : deltas) {
        Log edge;
        edge.firstTick = 7;
        edge.count = 1;
        edge.entries[0] = {delta, 0x02, 0};
        unsigned char raw[kMaxFileBytes];
        unsigned rawSize = 0;
        assert(encode(edge, raw, sizeof(raw), rawSize) == Result::Ok);
        Log back;
        assert(decode(raw, rawSize, back) == Result::Ok);
        assert(back.entries[0].tickDelta == delta);
    }
    // Input bit / parameter rules.
    Log bad = sample();
    bad.entries[0].mask = 0x03;  // two directions at once
    expectEncode(bad, Result::BadMask);
    bad = sample();
    bad.entries[0].mask = 0x30;  // item and bubble together
    expectEncode(bad, Result::BadMask);
    bad = sample();
    bad.entries[0].mask = 0x40;  // unknown bit
    expectEncode(bad, Result::BadMask);
    bad = sample();
    bad.entries[0] = {1, 0x10, 0};  // item without a slot
    expectEncode(bad, Result::BadParam);
    bad = sample();
    bad.entries[0] = {1, 0x10, 9};  // slot out of range
    expectEncode(bad, Result::BadParam);
    bad = sample();
    bad.entries[0] = {1, 0x20, 17};  // bubble power out of range
    expectEncode(bad, Result::BadParam);
    bad = sample();
    bad.entries[0] = {1, 0x01, 2};  // direction with a parameter
    expectEncode(bad, Result::BadParam);
    bad = sample();
    bad.count = 10;
    for (unsigned i = 0; i < 10; ++i) bad.entries[i] = {0, 0x01, 0};  // 10 same-tick
    expectEncode(bad, Result::TooManySameTick);
    bad = sample();
    bad.count = 0;
    expectEncode(bad, Result::BadCount);
    bad = sample();
    bad.firstTick = 0;
    expectEncode(bad, Result::BadEntry);
    // Clock overflow is refused by the codec, not only by the driver.
    Log overflow = sample();
    overflow.firstTick = 0xfffffff0u;
    overflow.count = 2;
    overflow.entries[0] = {0x10, 0x01, 0};
    overflow.entries[1] = {0x20, 0x01, 0};
    expectEncode(overflow, Result::Overflow);
}

enum class ClockMode { Follow, Stall, Skip, Rewind };

struct Fake {
    uint32_t tick = 1000;
    bool live = true;
    ClockMode mode = ClockMode::Follow;
    bool refuseAt = false;
    unsigned refuseIndex = 0;
    unsigned applies = 0;
    uint32_t traceHash = 0x811c9dc5u;
};

bool fakeApply(void* context, const Entry& entry, uint16_t delta) {
    auto& fake = *static_cast<Fake*>(context);
    if (fake.refuseAt && fake.applies == fake.refuseIndex) return false;
    ++fake.applies;
    fake.traceHash = (fake.traceHash ^ entry.mask) * 0x01000193u;
    fake.traceHash = (fake.traceHash ^ entry.param) * 0x01000193u;
    fake.traceHash = (fake.traceHash ^ delta) * 0x01000193u;
    switch (fake.mode) {
    case ClockMode::Follow: fake.tick += delta; break;
    case ClockMode::Stall: break;
    case ClockMode::Skip: fake.tick += delta + 1; break;
    case ClockMode::Rewind: fake.tick -= 1; break;
    }
    return true;
}
uint32_t fakeTick(void* context) { return static_cast<Fake*>(context)->tick; }
bool fakeLive(void* context) { return static_cast<Fake*>(context)->live; }

Engine fakeEngine(Fake& fake) {
    Engine engine;
    engine.context = &fake;
    engine.apply = &fakeApply;
    engine.tick = &fakeTick;
    engine.live = &fakeLive;
    return engine;
}

void testDriver() {
    const Log log = sample();
    {
        Fake fake;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1081, 64, report) == Result::Ok);
        assert(report.reachedTarget && report.tick == 1081 && report.applied == 5);
        assert(!report.controlReady);
        assert(takeControl(fakeEngine(fake), 1081, report) == Result::Ok);
        assert(report.controlReady);
        const uint32_t hash = fake.traceHash;
        Fake again;
        StepReport second;
        assert(fastForward(log, fakeEngine(again), 1081, 64, second) == Result::Ok);
        assert(again.traceHash == hash);
    }
    {
        // Partial replay to an inner boundary, then control at the wrong tick.
        Fake fake;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1041, 64, report) == Result::Ok);
        assert(report.reachedTarget && report.tick == 1041 && report.applied == 4);
        assert(takeControl(fakeEngine(fake), 1040, report) == Result::TargetUnreachable);
        assert(!report.controlReady);
    }
    {
        // The target lands inside a long hold: refused before any apply.
        Fake fake;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1060, 64, report) == Result::TargetNotBoundary);
        assert(fake.applies == 0 && report.applied == 0 && !report.reachedTarget);
    }
    {
        // Target beyond the log: refused, never extrapolated, nothing applied.
        Fake fake;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1200, 64, report) == Result::TargetNotBoundary);
        assert(fake.applies == 0);
    }
    {
        // Catch-up cap leaves the engine mid-log and refuses control.
        Fake fake;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1081, 2, report) == Result::CatchUpLimit);
        assert(report.applied == 2 && report.tick == 1017);
        assert(takeControl(fakeEngine(fake), 1081, report) == Result::TargetUnreachable);
    }
    {
        // Rebuilt scene not at the log origin.
        Fake fake;
        fake.tick = 999;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1081, 64, report) == Result::NotLive);
        assert(fake.applies == 0);
    }
    {
        // Dead/leaving scene: refuse before applying anything.
        Fake fake;
        fake.live = false;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1081, 64, report) == Result::NotLive);
        assert(fake.applies == 0);
    }
    {
        // Engine refuses mid-log.
        Fake fake;
        fake.refuseAt = true;
        fake.refuseIndex = 2;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1081, 64, report) == Result::ApplyFailed);
        assert(report.failedIndex == 2 && report.tick == 1017 && !report.controlReady);
    }
    {
        // apply() returns true but the clock never moves.
        Fake fake;
        fake.mode = ClockMode::Stall;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1081, 64, report) == Result::ClockMismatch);
        assert(report.failedIndex == 0 && !report.reachedTarget && !report.controlReady);
    }
    {
        // The clock jumps past the expected boundary.
        Fake fake;
        fake.mode = ClockMode::Skip;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1081, 64, report) == Result::ClockMismatch);
        assert(report.failedIndex == 0);
    }
    {
        // The clock rewinds.
        Fake fake;
        fake.mode = ClockMode::Rewind;
        StepReport report;
        assert(fastForward(log, fakeEngine(fake), 1081, 64, report) == Result::ClockMismatch);
        assert(report.failedIndex == 0);
    }
    {
        // Overflow is refused before any apply.
        Log overflow = sample();
        overflow.firstTick = 0xfffffff0u;
        overflow.count = 2;
        overflow.entries[0] = {0x10, 0x01, 0};
        overflow.entries[1] = {0x20, 0x01, 0};
        Fake fake;
        fake.tick = overflow.firstTick;
        StepReport report;
        assert(fastForward(overflow, fakeEngine(fake), 0xffffffffu, 8, report) == Result::Overflow);
        assert(fake.applies == 0);
    }
    {
        Engine empty;
        StepReport report;
        assert(fastForward(log, empty, 1081, 64, report) == Result::NotLive);
    }
}

}  // namespace

int main() {
    testCodec();
    testDriver();
    std::printf("practice input log tests passed\n");
    return 0;
}
