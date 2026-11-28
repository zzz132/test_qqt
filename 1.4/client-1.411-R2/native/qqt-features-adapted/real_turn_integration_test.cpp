#include <cassert>
#include <cstdio>
#include <stdint.h>
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cstring>
#define QQT_TURN_STATE_INTERNAL
#define QQT_TURN_TEST_GLOBALS
#define QQT_NPC_PREDICTION_TEST
#include "features.cpp"
static unsigned groups=0,oldCalls=0,commitCalls=0,advanceCalls=0,remoteCalls=0;
static unsigned char g[0x5000],e[0x500],s[0x400],c[0x100],m[0x40];
static void* roster[1];
static int drawnX,drawnY;
static void QQT_ROUTE_CALL draw(void* sprite) {drawnX=field<int>(sprite,0x260);drawnY=field<int>(sprite,0x264);}


static void QQT_ROUTE_CALL oldMove(uintptr_t,uintptr_t,int) {++oldCalls;}
static void QQT_ROUTE_CALL commit(uintptr_t rawCtl,uintptr_t event,int) {
    void* ctl=reinterpret_cast<void*>(rawCtl);
    ++commitCalls;
    field<unsigned char>(ctl,0x20)=real_turn::field<unsigned char>(event,0x10);
    field<unsigned>(ctl,0x3c)=real_turn::field<unsigned>(event,4);
    field<unsigned>(ctl,0x38)=real_turn::field<unsigned>(event,0);
    field<int>(ctl,0x44)=0;
    void* entity=field<void*>(ctl,4);
    field<float>(entity,0x338)=static_cast<float>(real_turn::field<int>(event,0x14));
    field<float>(entity,0x33c)=static_cast<float>(real_turn::field<int>(event,0x18));
}
static void QQT_ROUTE_CALL advance(uintptr_t rawCtl,int dt) {
    void* ctl=reinterpret_cast<void*>(rawCtl);
    ++advanceCalls;
    void* entity=field<void*>(ctl,4);
    unsigned dir=field<unsigned char>(ctl,0x20);
    float step=static_cast<float>(dt)/10;
    field<float>(entity,0x338)+=dir==0?step:dir==2?-step:0;
    field<float>(entity,0x33c)+=dir==3?step:dir==1?-step:0;
    field<int>(s,0x260)=static_cast<int>(field<float>(entity,0x338));
    field<int>(s,0x264)=static_cast<int>(field<float>(entity,0x33c));
}
static void setup(unsigned from=0,unsigned to=3,int dx=10,int dy=0) {
    memset(g,0,sizeof g);memset(e,0,sizeof e);memset(s,0,sizeof s);
    memset(c,0,sizeof c);memset(m,0,sizeof m);real_turn::localState={};
    real_turn::field<unsigned char>(0x806a89)=0;
    real_turn::field<unsigned char>(0x85d97c)=0;
    real_turn::field<void*>(0x80724c)=g;
    roster[0]=e;field<void**>(g,0x264c)=roster;field<void**>(g,0x2650)=roster+1;
    field<uint32_t>(g,0x4b48)=1000;
    field<void*>(e,0x31c)=s;field<unsigned short>(e,0x328)=20001;
    field<float>(e,0x338)=100;field<float>(e,0x33c)=100;
    field<int>(s,0x260)=100;field<int>(s,0x264)=100;
    field<void*>(c,4)=e;field<int>(c,0x1c)=1;field<unsigned char>(c,0x20)=static_cast<unsigned char>(from);
    field<unsigned>(c,0x3c)=100;
    field<unsigned>(m,4)=101;field<int>(m,8)=1;field<unsigned char>(m,0x10)=static_cast<unsigned char>(to);
    field<int>(m,0x14)=100+dx;field<int>(m,0x18)=100+dy;
    oldCalls=commitCalls=advanceCalls=0;
}
static void receive(int dt=10) {
    realSecondaryReceiveTurn(reinterpret_cast<uintptr_t>(c),0,reinterpret_cast<uintptr_t>(m),dt);
}
static void QQT_ROUTE_CALL remoteTickStub(uintptr_t controller,int dt) {
    assert(controller==reinterpret_cast<uintptr_t>(c) && dt==17);++remoteCalls;
}
static void bypass() {receive();assert(oldCalls==1 && !commitCalls && !advanceCalls);++groups;}
static LONG WINAPI failed(EXCEPTION_POINTERS* p) {
    fprintf(stderr,"exception at %p reading %p\n",p->ExceptionRecord->ExceptionAddress,reinterpret_cast<void*>(p->ExceptionRecord->ExceptionInformation[1]));return EXCEPTION_EXECUTE_HANDLER;
}
int main() {
    SetUnhandledExceptionFilter(failed);
    realSecondaryRoutesInstalled=true;
    predictorTestDrawAddress=reinterpret_cast<uintptr_t>(&draw);
    static_assert(sizeof(void*)==4,"x86 ABI test");
    real_turn::testOldMove=reinterpret_cast<uintptr_t>(&oldMove);
    real_turn::testCommitMove=reinterpret_cast<uintptr_t>(&commit);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&advance);
    for(unsigned from=0;from<4;++from) for(unsigned to=0;to<4;++to) if(from!=to) {
        fprintf(stderr,"turn %u -> %u\n",from,to);
        setup(from,to);receive();
        assert(commitCalls==1 && advanceCalls==1 && !oldCalls);
        assert(field<unsigned char>(c,0x20)==to && field<unsigned>(c,0x3c)==101);
        const int rawX=field<int>(s,0x260),rawY=field<int>(s,0x264);
        drawCharacter(s,nullptr);
        assert(drawnX==100+(to==0?1:to==2?-1:0));
        assert(drawnY==100+(to==3?1:to==1?-1:0));
        assert(field<int>(s,0x260)==rawX && field<int>(s,0x264)==rawY);
        int firstX=drawnX,firstY=drawnY;drawCharacter(s,nullptr);
        assert(drawnX==firstX && drawnY==firstY); // second render cannot advance twice
        field<uint32_t>(g,0x4b48)=1010;drawCharacter(s,nullptr);
        assert(abs(drawnX-firstX)<=3 && drawnY==firstY);
        field<uint32_t>(g,0x4b48)=1100;drawCharacter(s,nullptr);
        assert(drawnX==rawX && drawnY==rawY); // converged, original sprite restored
        ++groups;
    }
    setup(0,3,18,24);receive();assert(commitCalls==1);++groups;
    setup(0,3,19,24);bypass();
    setup(0,3,31,0);bypass();
    setup();real_turn::field<unsigned char>(0x806a89)=1;bypass();
    setup();real_turn::field<unsigned char>(0x85d97c)=1;bypass();
    setup();field<unsigned short>(e,0x328)=1;bypass();
    setup(0,0);bypass();
    setup();field<unsigned>(m,4)=105;bypass();
    setup();field<int>(m,0xc)=1;bypass();
    setup();field<int>(m,8)=0;bypass();
    setup();field<int>(c,0x44)=2;bypass();
    setup();receive();field<uint32_t>(g,0x4b48)=10;drawCharacter(s,nullptr);
    assert(drawnX==field<int>(s,0x260));++groups; // new scene clock
    setup();receive();field<unsigned short>(e,0x328)=20002;drawCharacter(s,nullptr);
    assert(drawnX==field<int>(s,0x260));++groups; // ID reused
    setup();receive();roster[0]=nullptr;drawCharacter(s,nullptr);
    assert(drawnX==field<int>(s,0x260));++groups; // monster removed
    setup();real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&remoteTickStub);
    realSecondaryTick(reinterpret_cast<uintptr_t>(c),0,17);
    assert(remoteCalls==1);++groups; // production fastcall -> native thiscall bridge
    puts("Real-secondary native ABI, turn direction, bounds, draw restoration and isolation tests passed.");
    printf("%u groups passed (including all 12 direction transitions).\n",groups);
}

