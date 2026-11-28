#pragma once
#include <stdint.h>
#define INLINE inline
#if defined(_MSC_VER) && defined(QQT_TURN_TEST_GLOBALS)
// Standalone MSVC fixtures use free cdecl functions for native stand-ins.
#define QQT_ROUTE_CALL __cdecl
#else
#define QQT_ROUTE_CALL __thiscall
#endif
#ifdef QQT_TURN_TEST_GLOBALS
static unsigned char testHost,testPractice;
static uintptr_t testGame;
static uintptr_t testOldMove,testCommitMove,testAdvanceMove,testAdjustMove,testRemoteTick,testPathFree,testPathfind;
static uintptr_t testPrepareRegion;
static unsigned char testMapColumns=40,testMapRows=40;
#endif
static INLINE uintptr_t nativeAddress(uintptr_t p) {
#ifdef QQT_TURN_TEST_GLOBALS
    if(p==0x5d0b55) return testOldMove;
    if(p==0x5d1179) return testCommitMove;
    if(p==0x5d13c2) return testAdvanceMove;
    if(p==0x5d0f2b) return testAdjustMove;
    if(p==0x5d09d6) return testRemoteTick;
    if(p==0x61fe7f) return testPathFree;
    if(p==0x5f10d3) return testPathfind;
    if(p==0x5f0c8a) return testPrepareRegion;
#endif
    return p;
}
template<class T> static INLINE T& field(uintptr_t p,unsigned off=0) {
    uintptr_t address=p+off;
#ifdef QQT_TURN_TEST_GLOBALS
    if(address==0x806a89) address=reinterpret_cast<uintptr_t>(&testHost);
    if(address==0x85d97c) address=reinterpret_cast<uintptr_t>(&testPractice);
    if(address==0x80724c) address=reinterpret_cast<uintptr_t>(&testGame);
    if(address==0x7f6a7c) address=reinterpret_cast<uintptr_t>(&testMapColumns);
    if(address==0x7f6a7d) address=reinterpret_cast<uintptr_t>(&testMapRows);
#endif
    return *reinterpret_cast<T*>(address);
}
constexpr uintptr_t StateAddress=0x01142000;
constexpr int Q=1024;
// Optional authenticated host target. The callback copies scalars only and
// never changes native collision/skill/ownership state. Null is the legacy path.
struct RouteIntent {
    uint64_t generation;
    uint32_t scene,incarnation,sequence;
    int x,y;
    uint32_t speed;
    unsigned char col,row,moving,hasTarget;
    uint64_t localRevision;
};
static bool (*readRouteIntent)(uintptr_t,uintptr_t,unsigned,RouteIntent&)=nullptr;
static void (*invalidateRouteIntent)(uintptr_t,uintptr_t,unsigned)=nullptr;
// Observed, normally committed turn points, in native serial order.
// This queue changes presentation only; the native event/position is untouched.
struct TurnPoint {
    int x,y;
    unsigned serial;
    unsigned char incoming,direction;
};
struct Track {
    uintptr_t game,entity,sprite,controller;
    unsigned id,serial;
    unsigned routeRevision,discontinuitySerial,routeFailureRevision;
    uint32_t tick,predictTick,presentedTick,routeFailureTick;
    int offsetX,offsetY;
    int predictedX,predictedY,renderOffsetX,renderOffsetY;
    int targetRow,targetCol,nextX,nextY;
    int presentedX,presentedY,resumeVx,resumeVy;
    unsigned char direction,predicting,moving,atWaypoint;
    unsigned char hasPresentation,held,resuming,discontinuitySet,nativeAdjusting,routeFailureSet;
    // Ordinary >30px correction is independent from a witnessed hold/resume.
    unsigned char catchingUp;
    // A normally committed moving route keeps bounded grid alignment even
    // after catch-up finishes while its finder is still unavailable.
    unsigned char ordinaryRoute;
    // Only an ordinary>30px error may temporarily follow native motion.
    // A small grid alignment uses the same integrator without this switch.
    unsigned char hostChasing;
    // A failed/unsupported source observation cannot silently become ordinary.
    unsigned char sourceUnknown;
    // Ordinary correction only: px/s and sub-Q10 position remainder. Preserve
    // these across received samples; the separate hold/resume ABI is unchanged.
    double correctionVx,correctionVy,correctionFractionX,correctionFractionY;
    uint32_t correctionStarted;
    TurnPoint turns[4];
    unsigned turnSerial;
    unsigned char turnCount,turnSegment,turnOverflow,routedChase;
};
// Competitive Boss (water11 sailor and the same 0x7A1D2C actor class) is a
// secondary-controller actor, but it is not a PVE monster: it has no verified
// +0x8F8 pathfinder contract and must never borrow the PVE chase/Unknown
// fallback.  Its presentation is only a short residual from the native turn
// commit/advance that was actually received.  Keep every helper below
// stateless with respect to layout: Track/State sizes stay unchanged.
constexpr uintptr_t CompetitiveBossVTable = 0x7a1d2c;
// Diagnostics are read-only, separate from Track/State, and never read by
// scheduling/presentation decisions.
struct BossDiagnostics {
    unsigned receiveAccepted;   // accepted turn branch
    unsigned receiveBypassed;   // explicit/gap/native44 warp reset branch
    unsigned tickCalls;         // bossSecondaryTick entries
    unsigned drawCalls;         // boss display cut applied a residual
    unsigned drawNative;        // boss display cut returned native coords
    unsigned lastId;
    int lastNativeX, lastNativeY; // sprite coords before the display cut
    int lastDrawX, lastDrawY;     // values returned at the display cut, before drawCharacter
    int lastOffsetX, lastOffsetY; // Q10 residual at the cut
    unsigned lastClock;
};
static BossDiagnostics bossDiag{};
// The existing receiveTurn accept radius is 30px (deltaX^2+deltaY^2<=900).
// Reuse that exact radius as the residual bound: a normal 15.1px turn is kept
// in full (no 3px snap from a smaller cap), while cross-turn lag cannot grow
// beyond one accepted turn and is faded by the existing 100px/s path.
constexpr int kBossPresentationLimit = 30 * Q;
static INLINE bool competitiveBossEntity(uintptr_t entity) {
    return entity && field<uint32_t>(entity, 0) == CompetitiveBossVTable;
}
static INLINE int clampBossQ10(int value) {
    return value < -kBossPresentationLimit ? -kBossPresentationLimit :
           value > kBossPresentationLimit ? kBossPresentationLimit : value;
}
static INLINE void resetBossPresentation(Track& t, uint32_t now) {
    t.offsetX = t.offsetY = 0;
    t.renderOffsetX = t.renderOffsetY = 0;
    t.correctionVx = t.correctionVy = 0;
    t.correctionFractionX = t.correctionFractionY = 0;
    t.predicting = t.catchingUp = t.hostChasing = t.routedChase = 0;
    t.sourceUnknown = t.held = t.resuming = t.ordinaryRoute = 0;
    t.atWaypoint = 0;
    t.targetRow = t.targetCol = -1;
    t.turnCount = t.turnSegment = t.turnOverflow = 0;
    t.resumeVx = t.resumeVy = 0;
    t.presentedTick = t.predictTick = now;
    t.hasPresentation = 0;
}
static INLINE void setBossPresentation(Track& t, uintptr_t entity, uint32_t now,
                                       int offsetX, int offsetY) {
    t.offsetX = clampBossQ10(offsetX);
    t.offsetY = clampBossQ10(offsetY);
    t.renderOffsetX = t.renderOffsetY = 0;
    t.predictedX = static_cast<int>(field<float>(entity, 0x338) * Q);
    t.predictedY = static_cast<int>(field<float>(entity, 0x33c) * Q);
    t.correctionVx = t.correctionVy = 0;
    t.correctionFractionX = t.correctionFractionY = 0;
    t.predicting = t.catchingUp = t.hostChasing = t.routedChase = 0;
    t.sourceUnknown = t.held = t.resuming = t.ordinaryRoute = 0;
    t.atWaypoint = 0;
    t.targetRow = t.targetCol = -1;
    t.turnCount = t.turnSegment = t.turnOverflow = 0;
    t.resumeVx = t.resumeVy = 0;
    // This is the intended visible pose for the same tick, not a stale
    // post-draw sample.  A second packet in the same tick must build on the
    // first packet's advance credit rather than freeze it.
    t.presentedX = t.predictedX + t.offsetX;
    t.presentedY = t.predictedY + t.offsetY;
    t.presentedTick = now;
    t.predictTick = now;
    t.hasPresentation = (t.offsetX || t.offsetY) ? 1 : 0;
}
static INLINE void preserveCommittedHostJump(Track& t,int dx,int dy) {
    if(!t.hostChasing || t.routedChase) return;
    // A verified packet commit changes the base but cannot jump the drawn
    // point. Subsequent native advancement remains real160px/s locomotion.
    t.predictedX+=dx;t.predictedY+=dy;
    t.renderOffsetX-=dx;t.renderOffsetY-=dy;
    t.offsetX=t.offsetY=0;
}
// A stack-owned, current tick observation; no decoded event/node survives a
// native call and no per-track trajectory buffer is added.
struct TickObservationIdentity {
    uintptr_t game,entity,sprite,controller;
    unsigned id,serial;
    uint32_t now;
    int nativeX,nativeY,integerX,integerY,moving,native44;
    float x,y;
    unsigned char direction;
};
struct CommitObservationWindow {
    TickObservationIdentity before;
    CommitObservationWindow* previous;
    int commitX,commitY;
    unsigned serial;
    unsigned char active,recorded,invalidated,attempted;
    // Independent scalar witness for the native 0x5d0a54 normal branch
    // (serial+1, moving, no explicit flag). It is separate from the
    // fresh-fallback commit contract above: no event/node pointer survives,
    // and it only becomes valid after the native commit actually took.
    unsigned sourceSerial;
    unsigned char sourceDirection,sourceCalls,sourceValid,sourceInvalid,sourceAligned;
    int sourceCornerX,sourceCornerY;
    unsigned char sourceCornerValid;
    // The pinned 0x5d0a5b call performs plain native advance, not a packet
    // commit. Keep its measured motion separate from the source witness.
    int advanceX,advanceY;
    unsigned char advanceCalls,advanceValid,advanceInvalid,advanceKind;
};
struct CommitObservationCut {
    CommitObservationWindow* window;
    int nativeX,nativeY;
    float x,y;
    unsigned serial;
    unsigned char direction,valid;
};
static CommitObservationCut beginCommitObservation(uintptr_t controller,unsigned serial,unsigned char direction);
static void finishCommitObservation(const CommitObservationCut& cut,bool checkLastSetter);
static void noteNormalReceiveSource(uintptr_t controller,uintptr_t event,int dt);
static void finishNormalReceiveSource(uintptr_t controller,unsigned serial,unsigned char direction);

struct State {
    unsigned accepted,bypassed,draws,predicted,corrected,pathFailures;
    unsigned routeRevision;
    uintptr_t scene;
    uint32_t sceneTick;
    CommitObservationWindow* commitWindow; // Only an active tick stack address.
    Track tracks[256];
};
static_assert(sizeof(State)<=0x10000,"state size");
#ifdef QQT_TURN_STATE_INTERNAL
static State localState;
static INLINE State& state() {return localState;}
#else
static INLINE State& state() {return *reinterpret_cast<State*>(StateAddress);}
#endif
static INLINE bool eligible() {return !field<unsigned char>(0x806a89) && !field<unsigned char>(0x85d97c);}
static INLINE int absint(int a) {return a<0?-a:a;}
static INLINE int pixel(int v) {return v>=0?(v+Q/2)/Q:-((-v+Q/2)/Q);}
// Legacy/stop/recovery presentation offsets share the same Euclidean
// 100px/s ceiling as ordinary/fresh catch-up. No native state is touched.
static INLINE void fadePresentationOffset(int& x,int& y,uint32_t dt) {
    // A missed observation preserves its current offset. It is never an
    // instruction to erase the residual and expose an older native position.
    if(!dt || dt>250 || (!x && !y)) return;
    const uint64_t ax=x<0?static_cast<uint64_t>(-static_cast<int64_t>(x)):static_cast<uint64_t>(x);
    const uint64_t ay=y<0?static_cast<uint64_t>(-static_cast<int64_t>(y)):static_cast<uint64_t>(y);
    uint64_t remainder=ax*ax+ay*ay,root=0;
    // Exact floor sqrt, at most32 fixed iterations; round the denominator up.
    // Each component then rounds its applied movement toward zero, so the
    // total Q10 displacement cannot exceed floor(100*Q*dt/1000).
    for(uint64_t bit=uint64_t(1)<<62;bit;bit>>=2) {
        if(remainder>=root+bit) {remainder-=root+bit;root=(root>>1)+bit;}
        else root>>=1;
    }
    if(remainder) ++root;
    const uint64_t amount=static_cast<uint64_t>(dt)*100*Q/1000;
    if(amount>=root) {x=y=0;return;}
    const int dx=static_cast<int>(ax*amount/root),dy=static_cast<int>(ay*amount/root);
    x+=x<0?dx:-dx;y+=y<0?dy:-dy;
}
static INLINE void decay(Track& t,uint32_t now) {
    uint32_t dt=now-t.tick;t.tick=now;
    fadePresentationOffset(t.offsetX,t.offsetY,dt);
}
static INLINE Track* track(uintptr_t game,uintptr_t entity,uintptr_t sprite,unsigned id,uint32_t now) {
    // A new round can reuse both the game and actor addresses. Reset routes
    // when its simulation clock restarts, rather than drawing an old route.
    if(state().scene!=game || static_cast<int32_t>(now-state().sceneTick)<0) {
        state()={};state().scene=game;
    }
    state().sceneTick=now;
    Track* empty=nullptr;
    for(auto& t:state().tracks) {
        if(t.game==game && t.entity==entity && t.sprite==sprite && t.id==id) {decay(t,now);return &t;}
        if(!t.entity || now-t.tick>250) empty=&t;
    }
    if(empty) {*empty={}; empty->game=game; empty->entity=entity; empty->sprite=sprite;
        empty->id=id; empty->tick=now; empty->predictTick=now; empty->targetRow=-1; empty->targetCol=-1;}
    return empty;
}
