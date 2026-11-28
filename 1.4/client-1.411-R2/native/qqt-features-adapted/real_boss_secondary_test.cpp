#include <cstdlib>
#include <cassert>
#include <cstdio>
#include <cstring>
#include <stdint.h>
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#define QQT_TURN_STATE_INTERNAL
#define QQT_TURN_TEST_GLOBALS
namespace real_turn {
#include "turn_receive.cpp"
#include "turn_draw.cpp"
#include "turn_predict.cpp"
}
using real_turn::field;
template<class T> static T& field(void* p, unsigned off = 0) {
    return real_turn::field<T>(reinterpret_cast<uintptr_t>(p), off);
}

alignas(4) static unsigned char g[0x5000], e[0x500], s[0x400], c[0x100], m[0x40], stats[0x100];
static void* roster[1];
static_assert(sizeof(real_turn::Track) == 240, "Track ABI");
static_assert(sizeof(real_turn::State) == 61480, "State ABI");
static unsigned commitCalls, advanceCalls, oldCalls, tickCalls, pathfindCalls, pathFreeCalls;
static unsigned checks;

static void QQT_ROUTE_CALL commitStub(uintptr_t rawCtl, uintptr_t rawEvent, int) {
    ++commitCalls;
    uintptr_t ctl = rawCtl;
    uintptr_t event = rawEvent;
    field<unsigned char>(ctl, 0x20) = field<unsigned char>(event, 0x10);
    field<unsigned>(ctl, 0x3c) = field<unsigned>(event, 4);
    field<int>(ctl, 0x44) = 0;
    uintptr_t entity = field<uintptr_t>(ctl, 4);
    field<float>(entity, 0x338) = static_cast<float>(field<int>(event, 0x14));
    field<float>(entity, 0x33c) = static_cast<float>(field<int>(event, 0x18));
}
static void QQT_ROUTE_CALL advanceStub(uintptr_t rawCtl, int dt) {
    ++advanceCalls;
    uintptr_t ctl = rawCtl;
    uintptr_t entity = field<uintptr_t>(ctl, 4);
    const unsigned dir = field<unsigned char>(ctl, 0x20);
    const float step = static_cast<float>(dt) / 10.0f;
    field<float>(entity, 0x338) += dir == 0 ? step : dir == 2 ? -step : 0;
    field<float>(entity, 0x33c) += dir == 3 ? step : dir == 1 ? -step : 0;
    field<int>(s, 0x260) = static_cast<int>(field<float>(entity, 0x338));
    field<int>(s, 0x264) = static_cast<int>(field<float>(entity, 0x33c));
}
static void QQT_ROUTE_CALL oldMoveStub(uintptr_t, uintptr_t, int) { ++oldCalls; }
static void QQT_ROUTE_CALL tickStub(uintptr_t, int) { ++tickCalls; }
static void QQT_ROUTE_CALL tickWithTurn(uintptr_t, int) {
    ++tickCalls;
    real_turn::receiveTurn(reinterpret_cast<uintptr_t>(c), reinterpret_cast<uintptr_t>(m), 10);
}
static void QQT_ROUTE_CALL tickMove(uintptr_t rawCtl, int) {
    ++tickCalls;
    uintptr_t ctl = rawCtl;
    uintptr_t entity = field<uintptr_t>(ctl, 4);
    field<float>(entity, 0x338) += 1.0f;
    field<int>(s, 0x260) = static_cast<int>(field<float>(entity, 0x338));
}
static int QQT_ROUTE_CALL pathfindStub(uintptr_t, const unsigned char*, const unsigned char*,
                                       real_turn::NativePath*) {
    ++pathfindCalls;
    return 0;
}
static void __cdecl freeStub(void*) { ++pathFreeCalls; }

static void reset() {
    std::memset(g, 0, sizeof(g)); std::memset(e, 0, sizeof(e));
    std::memset(s, 0, sizeof(s)); std::memset(c, 0, sizeof(c));
    std::memset(m, 0, sizeof(m)); std::memset(stats, 0, sizeof(stats));
    real_turn::localState = {};
    real_turn::bossDiag = {};
    field<unsigned char>(0x806a89) = 0;
    field<unsigned char>(0x85d97c) = 0;
    field<void*>(0x80724c) = g;
    roster[0] = e;
    field<void**>(g, 0x264c) = roster;
    field<void**>(g, 0x2650) = roster + 1;
    field<uint32_t>(g, 0x4b48) = 1000;
    field<unsigned>(e, 0) = real_turn::CompetitiveBossVTable;
    field<void*>(e, 0x31c) = s;
    field<unsigned short>(e, 0x328) = 30001;
    field<float>(e, 0x338) = 100.0f;
    field<float>(e, 0x33c) = 100.0f;
    field<void*>(e, 0x400) = stats;
    field<int>(stats, 0xe0) = 0x1234 ^ 1;
    field<int>(s, 0x260) = 100;
    field<int>(s, 0x264) = 100;
    field<void*>(c, 4) = e;
    field<int>(c, 0x1c) = 1;
    field<unsigned char>(c, 0x20) = 0;
    field<unsigned>(c, 0x3c) = 100;
    field<int>(c, 0x44) = 0;
    field<unsigned>(m, 4) = 101;
    field<int>(m, 8) = 1;
    field<int>(m, 0xc) = 0;
    field<unsigned char>(m, 0x10) = 1;
    field<int>(m, 0x14) = 115;
    field<int>(m, 0x18) = 100;
    commitCalls = advanceCalls = oldCalls = tickCalls = pathfindCalls = pathFreeCalls = 0;
}
static real_turn::Track* bossTrack() {
    for (auto& t : real_turn::state().tracks)
        if (t.id == 30001 && t.entity == reinterpret_cast<uintptr_t>(e)) return &t;
    return nullptr;
}
static void receive(int dt = 10) {
    real_turn::receiveTurn(reinterpret_cast<uintptr_t>(c), reinterpret_cast<uintptr_t>(m), dt);
}
static bool draw(int& x, int& y) {
    x = field<int>(s, 0x260); y = field<int>(s, 0x264);
    return real_turn::displayTurn(reinterpret_cast<uintptr_t>(s), &x, &y);
}
static void check(bool value, const char* what) {
    ++checks;
    if (!value) { std::fprintf(stderr, "FAILED: %s\n", what); std::abort(); }
}

int main() {
    real_turn::testOldMove = reinterpret_cast<uintptr_t>(&oldMoveStub);
    real_turn::testCommitMove = reinterpret_cast<uintptr_t>(&commitStub);
    real_turn::testAdvanceMove = reinterpret_cast<uintptr_t>(&advanceStub);
    real_turn::testRemoteTick = reinterpret_cast<uintptr_t>(&tickStub);
    real_turn::testPathfind = reinterpret_cast<uintptr_t>(&pathfindStub);
    real_turn::testPathFree = reinterpret_cast<uintptr_t>(&freeStub);

    // A. Ordinary 15px turn: commit/advance exactly once, no PVE finder, the
    // full 15px residual is kept (the old 12px cap would have exposed 3px).
    reset();
    real_turn::receiveTurn(reinterpret_cast<uintptr_t>(c), reinterpret_cast<uintptr_t>(m), 10);
    check(commitCalls == 1 && advanceCalls == 1 && oldCalls == 0, "one commit+advance");
    check(pathfindCalls == 0 && pathFreeCalls == 0, "no PVE pathfinder");
    real_turn::Track* t = bossTrack();
    check(t && !t->sourceUnknown && !t->predicting && !t->catchingUp, "boss passive state");
    check(t->targetRow == -1 && t->targetCol == -1, "no chase target");
    check(t->offsetX >= -30 * real_turn::Q && t->offsetX <= 30 * real_turn::Q, "offset cap");
    check(t->offsetX <= -15 * real_turn::Q && t->offsetX > -16 * real_turn::Q, "15px not clipped to 12");
    check(real_turn::bossDiag.receiveAccepted == 1, "receive diagnostic");
    int x, y;
    check(draw(x, y), "boss draw applies residual");
    check(x == 100 && y == 99, "draw keeps this turn's native advance");
    check(real_turn::bossDiag.drawCalls == 1 && real_turn::bossDiag.lastDrawX == 100 &&
          real_turn::bossDiag.lastDrawY == 99, "actual boss draw cut");
    field<uint32_t>(g, 0x4b48) = 1200;
    draw(x, y);
    check(x == 115 && y == 99, "15px residual fades to native without tail");
    check(real_turn::bossDiag.lastOffsetX == 0 && real_turn::bossDiag.lastOffsetY == 0, "no tail");

    // B. Repeated ordinary packets keep the residual bounded, never a 160px
    // unknown-source trail; each native commit/advance is still one call.
    reset();
    int maxOffset = 0;
    for (unsigned i = 0; i < 8; ++i) {
        field<unsigned>(m, 4) = 101 + i;
        field<unsigned char>(m, 0x10) = static_cast<unsigned char>(i % 2 ? 0 : 1);
        field<int>(m, 0x14) = 105 + static_cast<int>(i) * 3;
        field<int>(m, 0x18) = 100;
        receive();
        t = bossTrack();
        check(commitCalls == i + 1 && advanceCalls == i + 1 && oldCalls == 0, "repeat one native pair");
        check(pathfindCalls == 0, "repeat no finder");
        int ax, ay;
        draw(ax, ay);
        if (t && (t->offsetX > maxOffset || -t->offsetX > maxOffset))
            maxOffset = t->offsetX > 0 ? t->offsetX : -t->offsetX;
        check(t->offsetX <= 30 * real_turn::Q && t->offsetX >= -30 * real_turn::Q, "repeat bounded");
        field<uint32_t>(g, 0x4b48) += 20;
    }
    check(maxOffset <= 30 * real_turn::Q, "repeat never accumulates past one turn");
    for (int i = 0; i < 10; ++i) { field<uint32_t>(g, 0x4b48) += 50; int ax, ay; draw(ax, ay); }
    check(t->offsetX == 0 && t->offsetY == 0, "repeat tail cleared");

    // B2. Zero dt: the commit is smoothed, the advance is zero.
    reset();
    real_turn::receiveTurn(reinterpret_cast<uintptr_t>(c), reinterpret_cast<uintptr_t>(m), 0);
    check(commitCalls == 1 && advanceCalls == 1, "zero-dt native pair once");
    t = bossTrack();
    check(t && t->offsetX == -15 * real_turn::Q && t->offsetY == 0, "zero-dt offset is commit only");
    check(draw(x, y) && x == 100 && y == 100, "zero-dt draw has no frozen advance");

    // B3. Two ordinary packets in one tick: the second must retain the first
    // packet's advance, not freeze it behind a stale presented sample.
    reset();
    real_turn::receiveTurn(reinterpret_cast<uintptr_t>(c), reinterpret_cast<uintptr_t>(m), 10);
    field<unsigned>(m, 4) = 102;
    field<unsigned char>(m, 0x10) = 0;
    field<int>(m, 0x14) = 118;
    field<int>(m, 0x18) = 99;
    real_turn::receiveTurn(reinterpret_cast<uintptr_t>(c), reinterpret_cast<uintptr_t>(m), 10);
    check(commitCalls == 2 && advanceCalls == 2, "same-tick native pairs");
    t = bossTrack();
    check(t && t->offsetX == -18 * real_turn::Q && t->offsetY == 0, "same-tick offset bounded");
    check(draw(x, y) && x == 101 && y == 99, "same-tick retains both advances");

    // B4. Unsupported null ctl/event must retain the native one-call fallback
    // and must not read the Boss-only fields.
    reset();
    real_turn::receiveTurn(0, 0, 10);
    check(oldCalls == 1 && commitCalls == 0 && advanceCalls == 0, "null/null native fallback");
    reset();
    real_turn::receiveTurn(reinterpret_cast<uintptr_t>(c), 0, 10);
    check(oldCalls == 1 && commitCalls == 0 && advanceCalls == 0, "null event native fallback");
    reset();
    real_turn::receiveTurn(0, reinterpret_cast<uintptr_t>(m), 10);
    check(oldCalls == 1 && commitCalls == 0 && advanceCalls == 0, "null ctl native fallback");

    // C. Stop/go does not restart or grow a tail.
    reset();
    receive();
    int sx, sy;
    draw(sx, sy);
    field<int>(c, 0x1c) = 0;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(c), 17);
    check(commitCalls == 1 && advanceCalls == 1, "stop tick does not commit");
    check(t->offsetX <= 30 * real_turn::Q && t->offsetX >= -30 * real_turn::Q, "stop bounded");
    field<int>(c, 0x1c) = 1;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(c), 17);
    check(t->offsetX <= 30 * real_turn::Q && t->offsetX >= -30 * real_turn::Q, "go bounded");

    // D. Explicit warp and serial gap clear the residual instead of smoothing
    // through the discontinuity.
    reset();
    receive();
    check(bossTrack() && bossTrack()->offsetX != 0, "pre-warp residual");
    field<int>(m, 0xc) = 1;
    field<unsigned>(m, 4) = 102;
    receive();
    check(oldCalls == 1 && commitCalls == 1, "explicit warp uses native oldMove");
    check(bossTrack()->offsetX == 0 && bossTrack()->offsetY == 0, "explicit warp clears offset");
    real_turn::bossDiag.receiveBypassed = 0;
    reset();
    receive();
    field<unsigned>(m, 4) = 105;
    receive();
    check(oldCalls == 1 && commitCalls == 1, "gap uses native oldMove");
    check(bossTrack()->offsetX == 0 && bossTrack()->offsetY == 0, "gap clears offset");

    // E. Same-address actor/sprite rebuild and scene-clock reset expose native.
    reset();
    receive();
    int rx, ry;
    check(draw(rx, ry), "pre-rebuild draw");
    field<unsigned short>(e, 0x328) = 30002;
    check(!draw(rx, ry), "same-address id rebuild uses native");
    check(rx == field<int>(s, 0x260), "rebuild draw x native");
    reset();
    receive();
    field<uint32_t>(g, 0x4b48) = 10;
    check(!draw(rx, ry), "scene clock reset uses native");

    // F. Tick path: one native tick, one receive commit/advance, no PVE
    // source capture or finder; the actual boss draw counter advances at the
    // same cut that returns to drawCharacter.
    reset();
    // Make the tick stub deliver one real turn, as the native secondary tick
    // does through its 0x5D0A54 call.
    real_turn::testRemoteTick = reinterpret_cast<uintptr_t>(&tickWithTurn);
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(c), 17);
    check(tickCalls == 1 && commitCalls == 1 && advanceCalls == 1, "tick+receive once");
    check(pathfindCalls == 0, "tick no finder");
    check(real_turn::bossDiag.tickCalls == 1, "tick diagnostic");
    check(bossTrack() && !bossTrack()->sourceUnknown && !bossTrack()->catchingUp, "tick keeps passive state");
    check(draw(x, y) && real_turn::bossDiag.drawCalls == 1, "tick boss draw diagnostic");

    // G. Unknown next-source tick (stub moves without a serial) must not enter
    // the PVE Unknown fallback or accumulate offset.
    reset();
    real_turn::testRemoteTick = reinterpret_cast<uintptr_t>(&tickMove);
    receive();
    int beforeOffset = bossTrack()->offsetX;
    for (unsigned i = 0; i < 20; ++i) {
        real_turn::tickRemote(reinterpret_cast<uintptr_t>(c), 17);
        check(pathfindCalls == 0, "unknown tick no finder");
        check(bossTrack()->offsetX <= 30 * real_turn::Q && bossTrack()->offsetX >= -30 * real_turn::Q,
              "unknown tick bounded");
    }
    check(bossTrack()->offsetX <= beforeOffset + 30 * real_turn::Q, "unknown tick no long tail");

    std::printf("competitive Boss secondary presentation tests passed: %u checks\n", checks);
    return 0;
}
