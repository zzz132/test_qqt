#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <cmath>
#include <initializer_list>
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

alignas(4) static unsigned char game[0x5000], npc[0xa00], player[0x500], sprite[0x400], stats[0x100], ctl[0x100];
alignas(4) static uintptr_t roster[1], finder[10], vtable[2];
alignas(4) static unsigned char regionBytes[1600*3],preparedRegionBytes[1600*3];
static unsigned nativeRegionCopies;
static unsigned checks=0, failures=0, nativeCommits=0, nativeAdvances=0, nativeOld=0;
static const char* scenario="";
alignas(4) static unsigned char events[8][0x40];
static unsigned eventCount=0;
static bool routeUnavailable=false;
template<class T> static T& f(void* p,unsigned off) {return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+off);}
static void need(bool value,const char* message) {
    ++checks;
    if(!value) {++failures;std::fprintf(stderr,"FAIL %s: %s\n",scenario,message);}
}
static int QQT_ROUTE_CALL findPath(uintptr_t,const unsigned char* from,const unsigned char* to,real_turn::NativePath* path) {
    if(routeUnavailable || (from[0]==to[0] && from[1]==to[1])) return 0;
    // Native point ABI: byte0=column, byte1=row (actual5f1643 directions).
    const unsigned char direction=from[0]<to[0]?0:from[0]>to[0]?2:from[1]>to[1]?1:3;
    path->begin=static_cast<unsigned char*>(std::malloc(3));
    path->begin[0]=from[0];path->begin[1]=from[1];path->begin[2]=direction;
    path->end=path->capacity=path->begin+3;return 1;
}
static void __cdecl freePath(void* p) {std::free(p);}
static void QQT_ROUTE_CALL prepareRegion(uintptr_t object,const real_turn::NativePath* source) {
    ++nativeRegionCopies;
    auto& output=real_turn::field<real_turn::NativePath>(object,0x14);
    unsigned length=source->begin?unsigned(source->end-source->begin):0;
    if(length) std::memcpy(preparedRegionBytes,source->begin,length);
    else {
        const unsigned char c=real_turn::testMapColumns-1,r=real_turn::testMapRows-1;
        const unsigned char rectangle[12]={0,0,0,c,0,0,c,r,0,0,r,0};
        std::memcpy(preparedRegionBytes,rectangle,sizeof rectangle);length=12;
    }
    output={};output.begin=preparedRegionBytes;output.end=output.capacity=preparedRegionBytes+length;
}
static void syncSprite() {
    f<int>(sprite,0x260)=static_cast<int>(f<float>(npc,0x338));
    f<int>(sprite,0x264)=static_cast<int>(f<float>(npc,0x33c));
}
// These stand-ins implement only the independently disassembled scalar contract.
// Collision/end-point clipping is absent; vectors stay on open owned cells.
static void QQT_ROUTE_CALL commit(uintptr_t controller,uintptr_t event,int) {
    ++nativeCommits;
    real_turn::field<unsigned>(controller,0x3c)=real_turn::field<unsigned>(event,4);
    real_turn::field<unsigned>(controller,0x38)=real_turn::field<unsigned>(event,0);
    real_turn::field<int>(controller,0x1c)=real_turn::field<int>(event,8);
    real_turn::field<unsigned char>(controller,0x20)=real_turn::field<unsigned char>(event,0x10);
    real_turn::field<unsigned char>(controller,0x21)=real_turn::field<unsigned char>(event,0x11);
    // Fixture speed byte 4 is the pinned fixture's already-decoded native speed.
    f<float>(npc,0x3b0)=static_cast<float>(real_turn::field<unsigned char>(event,0x11));
    f<float>(npc,0x338)=static_cast<float>(real_turn::field<int>(event,0x14));
    f<float>(npc,0x33c)=static_cast<float>(real_turn::field<int>(event,0x18));
    for(unsigned off: {0x24u,0x28u,0x2cu,0x30u})
        real_turn::field<int>(controller,off)=real_turn::field<int>(event,off);
    real_turn::field<int>(controller,0x44)=0;syncSprite();
}
static void QQT_ROUTE_CALL advance(uintptr_t controller,int elapsed) {
    ++nativeAdvances;
    if(real_turn::field<int>(controller,0x1c)) {
        const unsigned char d=real_turn::field<unsigned char>(controller,0x20);
        const float move=f<float>(npc,0x3b0)*elapsed*0.04f;
        if(d==0) f<float>(npc,0x338)+=move;
        if(d==2) f<float>(npc,0x338)-=move;
        if(d==1) f<float>(npc,0x33c)-=move;
        if(d==3) f<float>(npc,0x33c)+=move;
    }
    real_turn::field<unsigned>(controller,0x38)+=elapsed;syncSprite();
}
static void QQT_ROUTE_CALL oldMove(uintptr_t controller,uintptr_t event,int elapsed) {
    ++nativeOld;commit(controller,event,elapsed);advance(controller,elapsed);
}
static void QQT_ROUTE_CALL nativeTick(uintptr_t controller,int elapsed) {
    if(!eventCount) {advance(controller,elapsed);return;}
    for(unsigned i=0;i<eventCount;++i) {
        const uintptr_t e=reinterpret_cast<uintptr_t>(events[i]);
        const unsigned serial=real_turn::field<unsigned>(e,4);
        if(serial<=real_turn::field<unsigned>(controller,0x3c)) continue;
        // Native sequence-gap / explicit warp paths bypass the receive call.
        if(serial!=real_turn::field<unsigned>(controller,0x3c)+1 || real_turn::field<int>(e,0xc))
            oldMove(controller,e,0);
        else real_turn::receiveTurn(controller,e,0);
    }
    eventCount=0;
}
static void setup(float x=128,float y=100) {
    std::memset(game,0,sizeof game);std::memset(npc,0,sizeof npc);std::memset(player,0,sizeof player);
    std::memset(sprite,0,sizeof sprite);std::memset(stats,0,sizeof stats);std::memset(ctl,0,sizeof ctl);
    real_turn::localState={};real_turn::testHost=real_turn::testPractice=0;
    real_turn::testGame=reinterpret_cast<uintptr_t>(game);
    real_turn::testOldMove=reinterpret_cast<uintptr_t>(&oldMove);
    real_turn::testCommitMove=reinterpret_cast<uintptr_t>(&commit);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&advance);
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&nativeTick);
    real_turn::testPathFree=reinterpret_cast<uintptr_t>(&freePath);
    real_turn::testPathfind=reinterpret_cast<uintptr_t>(&findPath);
    real_turn::testPrepareRegion=reinterpret_cast<uintptr_t>(&prepareRegion);
    real_turn::testMapColumns=real_turn::testMapRows=40;nativeRegionCopies=0;
    std::memset(finder,0,sizeof finder);
    const unsigned char rectangle[12]={0,0,0,39,0,0,39,39,0,0,39,0};
    std::memcpy(regionBytes,rectangle,sizeof rectangle);
    auto& region=f<real_turn::NativePath>(npc,0x91c);
    region.begin=regionBytes;region.end=region.capacity=regionBytes+12;
    f<uintptr_t>(game,0x264c)=reinterpret_cast<uintptr_t>(roster);
    f<uintptr_t>(game,0x2650)=reinterpret_cast<uintptr_t>(roster+1);roster[0]=reinterpret_cast<uintptr_t>(npc);
    f<uintptr_t>(game,0x4b34)=reinterpret_cast<uintptr_t>(player);f<uint32_t>(game,0x4b48)=1000;
    f<float>(player,0x338)=180;f<float>(player,0x33c)=60;
    f<unsigned short>(npc,0x328)=20001;f<float>(npc,0x338)=x;f<float>(npc,0x33c)=y;f<float>(npc,0x3b0)=4;
    f<uintptr_t>(npc,0x31c)=reinterpret_cast<uintptr_t>(sprite);
    f<uintptr_t>(npc,0x400)=reinterpret_cast<uintptr_t>(stats);f<int>(stats,0xe0)=100^0x1234;
    vtable[1]=reinterpret_cast<uintptr_t>(&findPath);finder[0]=reinterpret_cast<uintptr_t>(vtable);
    f<uintptr_t>(finder,0x24)=reinterpret_cast<uintptr_t>(game)+0x1310;
    f<uintptr_t>(npc,0x8f8)=reinterpret_cast<uintptr_t>(finder);
    f<uintptr_t>(ctl,4)=reinterpret_cast<uintptr_t>(npc);f<int>(ctl,0x1c)=1;
    f<unsigned char>(ctl,0x20)=0;syncSprite();
    eventCount=nativeCommits=nativeAdvances=nativeOld=0;routeUnavailable=false;
}
static void enqueue(unsigned serial,int x,int y,unsigned char direction,int flag=0,int moving=1) {
    need(eventCount<8,"fixture queue bound");if(eventCount>=8) return;
    auto* p=events[eventCount++];std::memset(p,0,0x40);
    f<unsigned>(p,0)=f<uint32_t>(game,0x4b48);f<unsigned>(p,4)=serial;
    f<int>(p,8)=moving;f<int>(p,0xc)=flag;f<unsigned char>(p,0x10)=direction;
    f<unsigned char>(p,0x11)=4;f<int>(p,0x14)=x;f<int>(p,0x18)=y;
}
struct Pose {int x,y;};
static Pose frame(unsigned now,int dt=16) {
    f<uint32_t>(game,0x4b48)=now;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),dt);
    const float nativeX=f<float>(npc,0x338),nativeY=f<float>(npc,0x33c);
    const unsigned nativeSerial=f<unsigned>(ctl,0x3c);
    const unsigned char nativeDirection=f<unsigned char>(ctl,0x20);
    int x=f<int>(sprite,0x260),y=f<int>(sprite,0x264);
    const bool displayed=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y);
    int againX=f<int>(sprite,0x260),againY=f<int>(sprite,0x264);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&againX,&againY);
    need(x==againX && y==againY,"same tick duplicate draw advanced twice");
    need(nativeX==f<float>(npc,0x338) && nativeY==f<float>(npc,0x33c) &&
         nativeSerial==f<unsigned>(ctl,0x3c) && nativeDirection==f<unsigned char>(ctl,0x20),
         "presenter changed native authority");
    real_turn::Track* t=nullptr;
    for(auto& entry:real_turn::localState.tracks) if(entry.entity==reinterpret_cast<uintptr_t>(npc)) t=&entry;
    const double ex=x-nativeX,ey=y-nativeY;
    std::printf("%s,%u,%.5f,%.5f,%u,%u,%d,%d,%.5f,%u,%u,%u,%u,%u,%u\n",
        scenario,now,nativeX,nativeY,nativeSerial,unsigned(nativeDirection),x,y,std::sqrt(ex*ex+ey*ey),
        unsigned(displayed),t?unsigned(t->direction):99u,t?unsigned(t->atWaypoint):99u,
        real_turn::localState.accepted,real_turn::localState.bypassed,real_turn::localState.corrected);
    return {x,y};
}
static void warm() {frame(1000,0);frame(1016);frame(1032);frame(1048);}
static void turnCase(unsigned char direction) {
    scenario=direction==1?"ordinary90_inside30":"ordinary180_inside30";
    setup();warm();enqueue(1,140,100,direction);frame(1064,0);
    Pose previous={0,0};
    for(unsigned now=1080;now<=1160;now+=16) {
        Pose p=frame(now);
        need(p.x<=140,"presentation overshot verified turn anchor in old direction");
        if(now>=1096) {
            if(direction==1) need(p.y<100,"presentation did not enter verified new segment");
            else need(p.x<140,"presentation did not reverse after anchor");
        }
        if(now>1080) need(std::abs(p.x-previous.x)<=5 && std::abs(p.y-previous.y)<=5,
                          "ordinary turn introduced a visible jump");
        need(std::hypot(p.x-f<float>(npc,0x338),p.y-f<float>(npc,0x33c))<=6,
             "turn change added authority/display lag beyond vector budget");
        previous=p;
    }
    need(real_turn::localState.accepted==1 && nativeCommits==1,"ordinary next turn not committed exactly once");
}
int main() {
    static_assert(sizeof(void*)==4,"native fixture must be x86");
    std::puts("scenario,tick,native_x,native_y,serial,native_dir,visible_x,visible_y,error_px,displayed,predict_dir,waypoint,accepted,bypassed,corrected");
    turnCase(1);turnCase(2);
    std::fprintf(stderr,"checks=%u failures=%u\n",checks,failures);
    return failures?23:0;
}
