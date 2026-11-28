#include <cassert>
#include <cmath>
#include <initializer_list>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <stdint.h>
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#define QQT_TURN_STATE_INTERNAL
#define QQT_TURN_TEST_GLOBALS
namespace real_turn {
#include "turn_receive.cpp"
#include "turn_draw.cpp"
#include "turn_predict.cpp"
}

static unsigned char game[0x5000],npc[0xa00],player[0x500],sprite[0x400],stats[0x100],controller[0x100];
static uintptr_t roster[1],finder[1],vtable[2];
static int hostX=100,hostY=100;
static bool nextPacket=false;
static int pathCalls=0,freedPaths=0;
static bool detour=false;
static bool routeUnavailable=false;
static int incompatibleCalls=0;
static int QQT_ROUTE_CALL incompatiblePath(uintptr_t,const unsigned char*,
    const unsigned char*,real_turn::NativePath* output) {
    ++incompatibleCalls;
    output->begin=reinterpret_cast<unsigned char*>(0x00080100);
    return 1;
}
static int QQT_ROUTE_CALL findPath(uintptr_t,const unsigned char* start,
    const unsigned char* target,real_turn::NativePath* output) {
    ++pathCalls;
    if(routeUnavailable) return 0;
    if(start[0]==target[0] && start[1]==target[1]) return 0;
    unsigned char direction=start[1]<target[1]?0:start[1]>target[1]?2:
        start[0]>target[0]?1:3;
    // The native route can turn away from the host's latest direction to
    // navigate a blocked edge. Prediction must use this path, not a heading.
    if(detour && start[0]==2 && start[1]==2) direction=1;
    output->begin=static_cast<unsigned char*>(malloc(3));
    output->begin[0]=start[0];output->begin[1]=start[1];output->begin[2]=direction;
    output->end=output->capacity=output->begin+3;
    return 1;
}
static void __cdecl freePath(void* ptr) {++freedPaths;free(ptr);}
static void QQT_ROUTE_CALL remoteTick(uintptr_t raw,int) {
    if(!nextPacket) return;
    nextPacket=false;
    real_turn::field<unsigned>(raw,0x3c)++;
    real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x338)=static_cast<float>(hostX);
    real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x33c)=static_cast<float>(hostY);
    real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x260)=hostX;
    real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x264)=hostY;
}
static void setup() {
    memset(game,0,sizeof game);memset(npc,0,sizeof npc);memset(player,0,sizeof player);
    memset(sprite,0,sizeof sprite);memset(stats,0,sizeof stats);memset(controller,0,sizeof controller);
    real_turn::localState={};
    real_turn::field<unsigned char>(0x806a89)=0;
    real_turn::field<unsigned char>(0x85d97c)=0;
    real_turn::field<uintptr_t>(0x80724c)=reinterpret_cast<uintptr_t>(game);
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&remoteTick);
    real_turn::testPathFree=reinterpret_cast<uintptr_t>(&freePath);
    real_turn::testPathfind=reinterpret_cast<uintptr_t>(&findPath);
    roster[0]=reinterpret_cast<uintptr_t>(npc);
    real_turn::field<uintptr_t>(reinterpret_cast<uintptr_t>(game),0x264c)=reinterpret_cast<uintptr_t>(roster);
    real_turn::field<uintptr_t>(reinterpret_cast<uintptr_t>(game),0x2650)=reinterpret_cast<uintptr_t>(roster+1);
    real_turn::field<uintptr_t>(reinterpret_cast<uintptr_t>(game),0x4b34)=reinterpret_cast<uintptr_t>(player);
    real_turn::field<uint32_t>(reinterpret_cast<uintptr_t>(game),0x4b48)=1000;
    real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x338)=140;
    real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x33c)=100;
    real_turn::field<unsigned short>(reinterpret_cast<uintptr_t>(npc),0x328)=20001;
    real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x338)=100;
    real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x33c)=100;
    real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x3b0)=4;
    real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x260)=100;
    real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x264)=100;
    real_turn::field<uintptr_t>(reinterpret_cast<uintptr_t>(npc),0x31c)=reinterpret_cast<uintptr_t>(sprite);
    real_turn::field<uintptr_t>(reinterpret_cast<uintptr_t>(npc),0x400)=reinterpret_cast<uintptr_t>(stats);
    real_turn::field<int>(reinterpret_cast<uintptr_t>(stats),0xe0)=100^0x1234;
    vtable[1]=reinterpret_cast<uintptr_t>(&findPath);finder[0]=reinterpret_cast<uintptr_t>(vtable);
    real_turn::field<uintptr_t>(reinterpret_cast<uintptr_t>(npc),0x8f8)=reinterpret_cast<uintptr_t>(finder);
    real_turn::field<uintptr_t>(reinterpret_cast<uintptr_t>(controller),4)=reinterpret_cast<uintptr_t>(npc);
    real_turn::field<int>(reinterpret_cast<uintptr_t>(controller),0x1c)=1;
    pathCalls=freedPaths=incompatibleCalls=0;nextPacket=false;hostX=hostY=100;detour=false;routeUnavailable=false;
}
static void step(unsigned now,int expectedX,int expectedY) {
    real_turn::field<uint32_t>(reinterpret_cast<uintptr_t>(game),0x4b48)=now;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(controller),static_cast<int>(now-1000));
    int x=real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x260);
    int y=real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x264);
    assert(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y));
    if(x!=expectedX || y!=expectedY) {
        fprintf(stderr,"at %u: got %d,%d expected %d,%d actor %.2f,%.2f sprite %d,%d\n",
            now,x,y,expectedX,expectedY,
            real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x338),
            real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x33c),
            real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x260),
            real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x264));
        for(const auto& t:real_turn::localState.tracks)
            if(t.entity==reinterpret_cast<uintptr_t>(npc))
                fprintf(stderr,"pred %d,%d off %d,%d correcting %u\n",t.predictedX,t.predictedY,
                    t.renderOffsetX,t.renderOffsetY,real_turn::localState.corrected);
    }
    assert(x==expectedX && y==expectedY);
}
int main() {
    static_assert(sizeof(void*)==4,"Native route ABI requires x86");
    // An unrelated executable virtual method must be rejected before it
    // can write the crash-report value into what we assume is a vector.
    setup();
    real_turn::field<unsigned short>(reinterpret_cast<uintptr_t>(npc),0x328)=30098;
    vtable[1]=reinterpret_cast<uintptr_t>(&incompatiblePath);
    unsigned char direction=3;
    assert(!real_turn::routeDirection(reinterpret_cast<uintptr_t>(npc),2,2,2,3,direction));
    assert(direction==3 && incompatibleCalls==0 && freedPaths==0);
    {
        auto* t=real_turn::track(reinterpret_cast<uintptr_t>(game),
            reinterpret_cast<uintptr_t>(npc),reinterpret_cast<uintptr_t>(sprite),30098,1000);
        assert(t);t->offsetX=10*real_turn::Q;
        int x=100,y=100;
        assert(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y));
        assert(x==110 && y==100 && real_turn::localState.predicted==0);
        assert(incompatibleCalls==0 && freedPaths==0);
    }
    // Boss IDs remain eligible when the object has the verified finder.
    setup();
    real_turn::field<unsigned short>(reinterpret_cast<uintptr_t>(npc),0x328)=30098;
    step(1000,100,100);
    step(1100,116,100);
    assert(pathCalls>0 && pathCalls==freedPaths);
    setup();detour=true;
    step(1000,100,100);
    step(1100,100,84); // Path turns up while the old host direction is right.
    assert(pathCalls==freedPaths);
    setup();
    step(1000,100,100);
    {
        // Preserve the native sprite's anchor relative to the actor.
        int x=110,y=113;
        assert(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y));
        assert(x==110 && y==113);
    }
    step(1100,116,100);
    {
        int x=110,y=113;
        assert(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y));
        assert(x==126 && y==113);
        assert(real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x338)==100);
    }
    real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x33c)=60;
    step(1200,132,100);
    step(1300,140,92);
    assert(real_turn::localState.corrected==0);
    hostX=140;hostY=100;nextPacket=true;
    step(1300,140,92); // Eight pixels: keep the local route.
    assert(real_turn::localState.corrected==0);
    hostX=200;hostY=140;nextPacket=true;
    step(1300,140,92); // Visible correction starts from the old pose.
    assert(real_turn::localState.corrected==1);
    bool found=false;
    for(const auto& t:real_turn::localState.tracks)
        if(t.entity==reinterpret_cast<uintptr_t>(npc)) {assert(t.predictedX==200*real_turn::Q);found=true;}
    assert(found);
    assert(pathCalls==freedPaths);
    real_turn::field<uint32_t>(reinterpret_cast<uintptr_t>(game),0x4b48)=1400;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(controller),100);
    int x=real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x260);
    int y=real_turn::field<int>(reinterpret_cast<uintptr_t>(sprite),0x264);
    assert(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y));
    assert(x>140); // The authoritative correction is smoothed, not teleported.
    assert(pathCalls==freedPaths);
    setup();
    step(1000,100,100);
    step(1100,116,100);
    hostX=146;hostY=100;nextPacket=true;
    step(1100,116,100);
    assert(real_turn::localState.corrected==0); // Exactly 0.75 of a 40px cell.
    hostX=147;nextPacket=true;
    step(1100,116,100);
    assert(real_turn::localState.corrected==1);
    assert(pathCalls==freedPaths);
    setup();
    step(1000,100,100);
    hostX=205;hostY=147;nextPacket=true;
    step(1000,100,100);
    real_turn::field<uint32_t>(reinterpret_cast<uintptr_t>(game),0x4b48)=1100;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(controller),100);
    {
        int x=hostX,y=hostY;
        assert(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y));
        // During >30px catch-up the native host path is the reference, even
        // when the independent finder points elsewhere. In this fixture the
        // host remains stationary, so only the <=100px/s correction may move
        // the old visible point (100,100) during this100ms frame.
        assert(std::hypot(double(x-hostX),double(y-hostY))<
               std::hypot(double(100-hostX),double(100-hostY)));
        assert(std::hypot(double(x-100),double(y-100))<=11.5);
        assert(real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x338)==hostX);
        assert(real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x33c)==hostY);
    }
    assert(pathCalls==freedPaths);
    // A restarted simulation may reuse all object pointers. Its old route
    // and render offset must be cleared before a fresh prediction starts.
    real_turn::field<uint32_t>(reinterpret_cast<uintptr_t>(game),0x4b48)=10;
    hostX=hostY=100;nextPacket=true;
    step(10,100,100);
    assert(real_turn::localState.corrected==0);
    real_turn::field<unsigned char>(0x806a89)=1;
    {int x=100,y=100;assert(!real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y));}
    real_turn::field<unsigned char>(0x806a89)=0;
    real_turn::field<unsigned char>(0x85d97c)=1;
    {int x=100,y=100;assert(!real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y));}
    real_turn::field<unsigned char>(0x85d97c)=0;
    // A valid local prediction reaches a corner while the native finder is
    // temporarily unavailable. Falling back must retain the last drawn pose.
    setup();
    step(1000,100,100);
    step(1100,116,100);
    step(1200,132,100);
    real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x33c)=60;
    routeUnavailable=true;
    real_turn::field<uint32_t>(reinterpret_cast<uintptr_t>(game),0x4b48)=1300;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(controller),100);
    int previousX=132,previousY=100;
    for(unsigned now: {1300u,1316u,1332u}) {
        real_turn::field<uint32_t>(reinterpret_cast<uintptr_t>(game),0x4b48)=now;
        real_turn::tickRemote(reinterpret_cast<uintptr_t>(controller),16);
        int currentX=100,currentY=100;
        real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&currentX,&currentY);
        int bound=now==1300?16:4;
        if(abs(currentX-previousX)>bound || abs(currentY-previousY)>bound) {
            fprintf(stderr,"FAIL corner prediction fallback: t=%u previous=%d,%d current=%d,%d bound=%d\n",
                    now,previousX,previousY,currentX,currentY,bound);
            return 23;
        }
        printf("corner sample t=%u visible=%d,%d\n",now,currentX,currentY);
        int againX=100,againY=100;
        real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&againX,&againY);
        assert(againX==currentX && againY==currentY);
        assert(real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x338)==100);
        assert(real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x33c)==100);
        previousX=currentX;previousY=currentY;
        if(now==1316) routeUnavailable=false;
    }
    assert(pathCalls>=freedPaths);
    puts("PASS: pathfinder ABI guard, Boss fallback, local tile route, obstacle detour, 30px boundary, smooth correction, scene restart and host/practice isolation");
}
