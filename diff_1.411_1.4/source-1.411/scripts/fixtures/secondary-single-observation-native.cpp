// Offline Unicorn facade. All scene/controller bytes are owned test inputs;
// the caller maps pinned Client instructions and known owned ABI sinks.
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
#define QQT_FIXTURE_EXPORT extern "C" __declspec(dllexport)
QQT_FIXTURE_EXPORT void __cdecl ReplayInit(uintptr_t game) {
    using namespace real_turn;
    localState={};std::memset(autonomyEntries,0,sizeof autonomyEntries);autonomyDiagnostics={};
    testGame=game;testHost=testPractice=0;
    testOldMove=0x5d0b55;testCommitMove=0x5d1179;testAdvanceMove=0x5d13c2;
    testAdjustMove=0x5d0f2b;testRemoteTick=0x5d09d6;
    testPathfind=0x5f10d3;testPathFree=0x61fe7f;testPrepareRegion=0x5f0c8a;
}
QQT_FIXTURE_EXPORT void __cdecl ReplayTick(uintptr_t controller,int elapsed) {real_turn::tickRemote(controller,elapsed);}
#ifndef QQT_REPLAY_LEGACY_C12
QQT_FIXTURE_EXPORT void __cdecl ReplayCandidate(uintptr_t controller,int* out) {
    real_turn::TickObservationIdentity before={};
    const bool valid=real_turn::tickObservationIdentity(controller,before);
    const auto candidate=real_turn::captureNextSource(before,valid);
    out[0]=candidate.ordinarySingle;out[1]=candidate.ready;out[2]=int(candidate.queueCount);
}
#endif
QQT_FIXTURE_EXPORT void __thiscall ReplayReceive(uintptr_t controller,uintptr_t event,int elapsed) {
    real_turn::receiveTurn(controller,event,elapsed);
}
QQT_FIXTURE_EXPORT int __cdecl ReplayDraw(uintptr_t sprite,int* out) {
    out[0]=real_turn::field<int>(sprite,0x260);out[1]=real_turn::field<int>(sprite,0x264);
    return real_turn::displayTurn(sprite,out,out+1);
}
QQT_FIXTURE_EXPORT void __cdecl ReplaySnapshot(uintptr_t entity,int* out) {
    for(auto& t:real_turn::state().tracks) if(t.entity==entity) {
        const auto& a=real_turn::autonomyFor(t);
        const int values[]={int(a.authorityTick),a.x,a.y,int(a.reason),int(a.modeChanges),
                            int(a.correcting),int(a.moving),int(a.nativeTick),int(a.clock)};
        std::memcpy(out,values,sizeof values);return;
    }
    for(unsigned n=0;n<9;++n) out[n]=-1;
}
