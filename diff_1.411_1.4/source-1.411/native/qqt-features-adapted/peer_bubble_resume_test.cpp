#include <cassert>
#include <initializer_list>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <stdint.h>
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#define QQT_TURN_STATE_INTERNAL
#define QQT_TURN_TEST_GLOBALS
#define QQT_GAMEPLAY_TEST
#define QQT_NPC_PREDICTION_TEST
#include "features.cpp"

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

static int capturedX,capturedY;
static void QQT_ROUTE_CALL captureDraw(void* object) {
    capturedX=field<int>(object,0x260);capturedY=field<int>(object,0x264);
}

static unsigned originalPlaceCalls=0,originalExplosionCalls=0;
static unsigned revisionInOriginal=0;
static unsigned routeRevision() {
#ifdef QQT_TURN_TOPOLOGY_REVISION
    return real_turn::localState.routeRevision;
#else
    return 0;
#endif
}
static void QQT_ROUTE_CALL inertPlace(void*,int row,int col) {
    assert(row==2 && col==3);++originalPlaceCalls;revisionInOriginal=routeRevision();
}
static void QQT_ROUTE_CALL inertExplosion(void*,int schema,void*) {
    assert(schema==0xfa4);++originalExplosionCalls;revisionInOriginal=routeRevision();
}
static uintptr_t gameplayTestAddress(uintptr_t address) {
    if(address==0x5df590) return reinterpret_cast<uintptr_t>(&inertPlace);
    if(address==0x606f28) return reinterpret_cast<uintptr_t>(&inertExplosion);
    return address;
}
#include <cmath>


static unsigned scriptedSkip=0, nativeMoveCalls=0;
static bool scriptedFlag=false;
static void QQT_ROUTE_CALL applyNativeEvent(uintptr_t ctl,uintptr_t event,int) {
    ++nativeMoveCalls;
    real_turn::field<unsigned>(ctl,0x3c)=real_turn::field<unsigned>(event,4);
    real_turn::field<int>(ctl,0x1c)=real_turn::field<int>(event,8);
    real_turn::field<unsigned char>(ctl,0x20)=real_turn::field<unsigned char>(event,0x10);
    const uintptr_t n=reinterpret_cast<uintptr_t>(npc),s=reinterpret_cast<uintptr_t>(sprite);
    hostX=real_turn::field<int>(event,0x14);hostY=real_turn::field<int>(event,0x18);
    real_turn::field<float>(n,0x338)=static_cast<float>(hostX);
    real_turn::field<float>(n,0x33c)=static_cast<float>(hostY);
    real_turn::field<int>(s,0x260)=hostX;real_turn::field<int>(s,0x264)=hostY;
}
static void QQT_ROUTE_CALL scriptedNativeTick(uintptr_t ctl,int elapsed) {
    bool has=nextPacket;
    if(has && scriptedFlag) {
        unsigned char event[0x40]={};const uintptr_t e=reinterpret_cast<uintptr_t>(event);
        real_turn::field<unsigned>(e,4)=real_turn::field<unsigned>(ctl,0x3c)+1;
        real_turn::field<int>(e,8)=1;real_turn::field<int>(e,0xc)=1;
        real_turn::field<unsigned char>(e,0x10)=0;
        real_turn::field<int>(e,0x14)=hostX;real_turn::field<int>(e,0x18)=hostY;
        real_turn::testOldMove=reinterpret_cast<uintptr_t>(&applyNativeEvent);
        real_turn::receiveTurn(ctl,e,elapsed);nextPacket=false;
    } else {
        remoteTick(ctl,elapsed);
        if(has) real_turn::field<unsigned>(ctl,0x3c)+=scriptedSkip;
    }
}
static unsigned failures = 0, checks = 0;
static const char* scenario = "";
static bool strict = false;
static void need(bool value, const char* message) {
    ++checks;
    if (!value) {
        ++failures;
        std::fprintf(stderr, "FAIL %s: %s\n", scenario, message);
    }
}
struct Pose { int x, y; };
static real_turn::Track* current() {
    for (auto& t : real_turn::localState.tracks)
        if (t.entity == reinterpret_cast<uintptr_t>(npc)) return &t;
    return nullptr;
}
static Pose frame(unsigned now, bool packet = false, int hx = 100, int hy = 100,
                  int moving = 1) {
    const uintptr_t g = reinterpret_cast<uintptr_t>(game);
    const uintptr_t n = reinterpret_cast<uintptr_t>(npc);
    const uintptr_t s = reinterpret_cast<uintptr_t>(sprite);
    real_turn::field<uint32_t>(g, 0x4b48) = now;
    real_turn::field<int>(reinterpret_cast<uintptr_t>(controller), 0x1c) = moving;
    hostX = hx; hostY = hy; nextPacket = packet;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(controller), 16);
    const float beforeX = real_turn::field<float>(n, 0x338);
    const float beforeY = real_turn::field<float>(n, 0x33c);
    int x = real_turn::field<int>(s, 0x260), y = real_turn::field<int>(s, 0x264);
    drawCharacter(sprite,nullptr);
    x=capturedX;y=capturedY;
    need(real_turn::field<int>(s,0x260)==static_cast<int>(beforeX) &&
         real_turn::field<int>(s,0x264)==static_cast<int>(beforeY),
         "production draw wrapper did not restore the native sprite");
    int againX = real_turn::field<int>(s, 0x260), againY = real_turn::field<int>(s, 0x264);
    drawCharacter(sprite,nullptr);againX=capturedX;againY=capturedY;
    need(x == againX && y == againY, "duplicate draw advanced presentation twice");
    need(real_turn::field<float>(n, 0x338) == beforeX &&
         real_turn::field<float>(n, 0x33c) == beforeY,
         "presentation wrote authority coordinates");
    auto* t = current();
    std::printf("%s,%u,%.3f,%.3f,%d,%d,%d,%d,%d,%d,%d,%u,%u,%u\n",
        scenario, now, beforeX, beforeY, moving, x, y,
        t ? t->predictedX : 0, t ? t->predictedY : 0,
        t ? t->renderOffsetX + t->offsetX : 0,
        t ? t->renderOffsetY + t->offsetY : 0,
        t ? t->predicting : 0, real_turn::localState.corrected,
        real_turn::localState.pathFailures);
    return {x,y};
}
static void verifyRevisionBoundaries() {
    setup();scenario="reachable_hold_diagonal_sample_turn";
    real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x338)=1500;
    real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x33c)=1500;
    frame(1000,false,100,100,0);frame(1016,false,100,100,0);
    frame(1032,true,420,420,1);
    need(current()&&current()->resuming,"ordinary hold/move did not establish catch-up");
    routeUnavailable=true;pseudoPlaceBubble(nullptr,nullptr,2,3);
    // Only the original-controller model writes host samples. No Track,
    // velocity or offset is assigned to create the formerly excessive pair.
    for(unsigned i=1;i<=25;++i) frame(1032+i);
    auto* t=current();
    need(t&&t->resumeVx==-180&&t->resumeVy==-180,
         "diagonal velocity was not reached through production draw");
    frame(1066,true,740,106,1);frame(1075);
    t=current();
    if(t) {
        const int64_t square=static_cast<int64_t>(t->resumeVx)*t->resumeVx+
                             static_cast<int64_t>(t->resumeVy)*t->resumeVy;
        need(square<=256*256,"reachable catch-up turn exceeded250px/s vector limit");
    } else need(false,"catch-up track disappeared");

    setup();scenario="failed_route_cache_clock_revision_serial";
    frame(1000);frame(1100);routeUnavailable=true;
    pseudoPlaceBubble(nullptr,nullptr,2,3);const int previous=pathCalls;
    frame(1116);
    need(pathCalls==previous+1,"changed edge queried more than once across draw passes");
    frame(1116);
    need(pathCalls==previous+1,"same tick and revision re-queried a failed route");
    frame(1117);
    need(pathCalls==previous+2,"new tick did not permit one route retry");
    pseudoPlaceBubble(nullptr,nullptr,2,3);frame(1117);
    need(pathCalls==previous+3,"new revision did not permit one same-tick retry");
    frame(1117);
    need(pathCalls==previous+3,"same updated revision repeated its route retry");
    routeUnavailable=false;frame(1117,true,100,100,1);
    need(pathCalls==previous+4,"new accepted serial did not permit same-tick retry");
    need(current()&&current()->predicting,"route cache blocked legitimate recovery");

    // A nonzero fractional pixel must not keep resuming=true forever and
    // prevent route recovery after the native finder becomes available.
    setup();scenario="actual_resume_and_route_recovery";
    real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x338)=1000;
    frame(1000,false,100,100,0);frame(1016,false,100,100,0);
    frame(1032,true,320,100,1);
    routeUnavailable=true;pseudoPlaceBubble(nullptr,nullptr,2,3);
    for(unsigned now=1048;now<=16008;now+=16)frame(now);
    t=current();
    need(t&&!t->resuming,"ordinary resume did not finish after15seconds of draw time");
    const int before=pathCalls;
    routeUnavailable=false;
    for(unsigned now=16024;now<=16104;now+=16)frame(now);
    t=current();
    need(t&&t->predicting&&pathCalls>before,"available route never recovered after catch-up residual");
}

int main() {
    static_assert(sizeof(void*) == 4, "exact native x86 layout");
    strict = true;
    setup();scenario="finder_abi_guard";
    vtable[1]=reinterpret_cast<uintptr_t>(&incompatiblePath);
    unsigned char ignored=0;
    need(!real_turn::routeDirection(reinterpret_cast<uintptr_t>(npc),2,2,2,3,ignored) &&
         !incompatibleCalls,"unverified finder ABI was invoked");
    setup();step(1000,100,100);
    field<void*>(predictorTestLayer,0x7d4)=game;
    realSecondaryRoutesInstalled=true;
    predictorTestDrawAddress=reinterpret_cast<uintptr_t>(&captureDraw);
    std::puts("scenario,tick,native_x,native_y,moving,visible_x,visible_y,pred_qx,pred_qy,offset_qx,offset_qy,predicting,corrections,path_failures");

    // A normal native-speed trajectory. The actor/sprite samples here are
    // synthetic; the 0.04 multiplier is separately read from the pinned PE.
    for (int speed : {2,4,8}) {
        setup(); scenario = speed == 2 ? "speed2" : speed == 4 ? "speed4" : "speed8";
        real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x338)=1500;
        real_turn::field<float>(reinterpret_cast<uintptr_t>(npc),0x3b0)=static_cast<float>(speed);
        Pose initial=frame(1000), last=initial;
        for (unsigned i=1;i<=60;++i) {
            unsigned now=1000+i*16;
            int expected=100+static_cast<int>(speed*0.04f*(now-1000));
            last=frame(now,true,expected,100);
        }
        need(std::abs(last.x-initial.x-speed*0.04f*960)<=2,
             "steady-state speed differs from the source speed budget");
    }

    // The native finder starts returning no-route while a previously chosen
    // edge is still in progress. No Windows game pathfinder is executed.
    setup(); scenario="bubble_route_lost_mid_edge";
    frame(1000); Pose before=frame(1100);
    routeUnavailable=true;
    unsigned revisionBefore=routeRevision();
    pseudoPlaceBubble(nullptr,nullptr,2,3);
    need(originalPlaceCalls>0 && revisionInOriginal==revisionBefore,
         "placement original was not observed before route invalidation");
    need(routeRevision()==revisionBefore+1,"production placement did not invalidate the route");
    Pose blocked=frame(1200);
    if(strict) need(blocked.x<=before.x,
                    "continued into an edge after the native route was lost");
    for(unsigned now=1216;now<=1600;now+=16) frame(now);

    // A stationary/skill phase followed by an ordinary moving sample 220px
    // ahead. A legal explicit discontinuity is tested separately below.
    setup(); scenario="hold_then_ordinary_resume";
    real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x338)=1000;
    frame(1000,false,100,100,0);
    for(unsigned now=1016;now<=1992;now+=16) frame(now,false,100,100,0);
    Pose held=frame(2000,false,100,100,0);
    Pose resume=frame(2016,true,320,100,1);
    if(strict) need(std::abs(resume.x-held.x)<=8,
                    "ordinary moving resume jumped after the held phase");
    Pose prior=resume;
    for(unsigned now=2032;now<=2640;now+=16) {
        Pose next=frame(now,(now-2016)%64==0,320,100,1);
        if(strict) need(next.x>=prior.x && next.x-prior.x<=8,
                        "ordinary resume exceeded bounded forward catch-up speed");
        prior=next;
    }

    // A fresh native stop packet inside the usual 30px corridor must not leave
    // the predicted route parked ahead of the actual stop forever.
    setup(); scenario="fresh_stop_inside_deadband";
    frame(1000); frame(1100);
    frame(1116,true,108,100,0);
    Pose stop={};
    for(unsigned now=1132;now<=1516;now+=16) stop=frame(now,false,108,100,0);
    if(strict) need(std::abs(stop.x-108)<=1,
                    "fresh stop did not converge to the native stop position");

    // Native controller correction modes must not run a competing route.
    for(int mode : {1,2}) {
        setup();scenario=mode==1?"native_correction_mode1":"native_correction_mode2";
        real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x338)=1000;
        frame(1000);Pose last=frame(1100);
        real_turn::field<int>(reinterpret_cast<uintptr_t>(controller),0x44)=mode;
        unsigned predicted=real_turn::localState.predicted;
        for(unsigned now=1116;now<=1244;now+=16) {
            Pose next=frame(now);
            if(strict) need(next.x<=last.x,"route kept chasing during native correction");
            last=next;
        }
        if(strict) need(real_turn::localState.predicted==predicted,
                        "native correction did not suspend route presentation");
    }

    for(int kind : {0,1}) {
        setup();scenario=kind==0?"hold_then_sequence_gap":"hold_then_native_flag";
        real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x338)=1000;
        frame(1000,false,100,100,0);frame(1016,false,100,100,0);
        scriptedSkip=kind==0?3:0;scriptedFlag=kind==1;nativeMoveCalls=0;
        real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&scriptedNativeTick);
        Pose jumped=frame(1032,true,320,100,1);
        need(jumped.x==160,"native explicit/gap branch changed from original policy");
        if(kind==1) need(nativeMoveCalls==1,"original flagged native move was not forwarded exactly once");
        scriptedSkip=0;scriptedFlag=false;
    }

    // Losing a local route a second time during held-resume must not reapply
    // the ordinary 160px clamp to this already continuous catch-up.
    setup();scenario="resume_then_bubble_route_lost";
    real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x338)=1000;
    frame(1000,false,100,100,0);frame(1016,false,100,100,0);
    Pose last=frame(1032,true,320,100,1);
    routeUnavailable=true;
    unsigned char receiver[8]={};field<void*>(receiver,4)=game;
    revisionBefore=routeRevision();
    pseudoExplosion(receiver,nullptr,0xfa4,nullptr);
    need(originalExplosionCalls==1 && revisionInOriginal==revisionBefore,
         "explosion original was not observed before route invalidation");
    need(routeRevision()==revisionBefore+1,"production explosion did not invalidate the route");
    for(unsigned now=1048;now<=1240;now+=16) {
        Pose next=frame(now,false,320,100,1);
        if(strict) need(std::abs(next.x-last.x)<=8,"catch-up route fallback jumped");
        last=next;
    }

    // No new serial is needed to witness that the original controller has
    // stopped. The second case receives a fresh stationary sample each frame.
    for(int repeated : {0,1}) {
        setup();scenario=repeated?"repeated_stop_samples":"stop_without_new_serial";
        frame(1000);frame(1100);
        frame(1116,repeated!=0,108,100,0);
        Pose finalStop={};
        for(unsigned now=1132;now<=1516;now+=16)
            finalStop=frame(now,repeated!=0,108,100,0);
        const int target=repeated?108:100;
        need(std::abs(finalStop.x-target)<=1,"native stop was pinned by repeated/no-serial samples");
    }
    // Route invalidation remains local: host/practice and a different scene
    // must not change the active peer route revision.
    setup();scenario="topology_scope_guards";frame(1000);
    unsigned revision=routeRevision();
    real_turn::field<unsigned char>(0x806a89)=1;
    pseudoPlaceBubble(nullptr,nullptr,2,3);
    need(routeRevision()==revision,"host placement changed peer route state");
    real_turn::field<unsigned char>(0x806a89)=0;
    real_turn::field<unsigned char>(0x85d97c)=1;
    pseudoPlaceBubble(nullptr,nullptr,2,3);
    need(routeRevision()==revision,"practice placement changed peer route state");
    real_turn::field<unsigned char>(0x85d97c)=0;

    // A retained pose is eligible for held-resume only inside the existing
    // 250ms presentation lifetime. Offscreen/stale poses retain native policy.
    for(unsigned gap : {250u,251u,1000u}) {
        setup();scenario=gap==250?"recent_hold_250ms":gap==251?"stale_hold_251ms":"stale_hold_1000ms";
        real_turn::field<float>(reinterpret_cast<uintptr_t>(player),0x338)=1000;
        frame(1000,false,100,100,0);frame(1016,false,100,100,0);
        Pose resumed=frame(1016+gap,true,320,100,1);
        const int expected=gap<=250?100:160;
        need(resumed.x==expected,"held-resume ignored the presentation freshness boundary");
    }

    verifyRevisionBoundaries();
    std::fprintf(stderr,"checks=%u failures=%u strict=%u\n",checks,failures,unsigned(strict));
    return failures ? 23 : 0;
}
