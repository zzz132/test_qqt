// Exercise the 1.4 native-tick and display entry points. Geometry and native
// progression are controlled by the same fixture as the frozen V2 regression.
#define QQT_CORNER_ENTRY_TEST
#include "peer_nopath_corner_recovery_test.cpp"

static unsigned originalTicks;
static void QQT_ROUTE_CALL originalTick(uintptr_t controller,int elapsed) {
    ++originalTicks;
    scriptedAdvance(controller,elapsed);
}

static void startCorner(const char* label) {
    scenario=label;
    setup(919,79);
    wire();
    setRegion(12,23,1,11);
    f<uintptr_t>(npc,0)=0x7a1f54;
    f<float>(player,0x338)=900;
    f<float>(player,0x33c)=500;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&originalTick);
    originalTicks=0;
    scriptStepX=scriptStepY=0;
    real_turn::tickNativeCorner(reinterpret_cast<uintptr_t>(ctl),0,true);
    need(originalTicks==1,"seed did not call the original tick exactly once");
}

static void stepCorner(unsigned now,int elapsed,float dx,float dy,bool adventure=true) {
    f<unsigned>(game,0x4b48)=now;
    scriptStepX=dx;scriptStepY=dy;
    const unsigned before=originalTicks;
    real_turn::tickNativeCorner(reinterpret_cast<uintptr_t>(ctl),elapsed,adventure);
    need(originalTicks==before+1,"original tick count changed");
}

static Pose drawCorner(bool expected) {
    const float nativeX=f<float>(npc,0x338),nativeY=f<float>(npc,0x33c);
    Pose result={f<int>(sprite,0x260),f<int>(sprite,0x264)};
    const bool rendered=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&result.x,&result.y,true);
    need(rendered==expected,"wrong display owner");
    need(f<float>(npc,0x338)==nativeX && f<float>(npc,0x33c)==nativeY,"draw changed collision coordinates");
    return result;
}

static void nativeWallsAndOpenRoute() {
    startCorner("productive native L");
    stepCorner(1032,32,2,2);
    auto p=drawCorner(true);
    need(p.x==921 && p.y==81,"legal L did not reach the native pose");

    startCorner("one blocked side");
    obstacle[1][23]=true;
    stepCorner(1032,32,2,2);
    p=drawCorner(true);
    need(p.x<921 && p.y==81,"one draw cut the blocked corner");
    stepCorner(1048,16,0,0);
    p=drawCorner(true);
    need(p.x==921 && p.y==81,"second display frame lost the remaining leg");
    need(finderReleases==finderAllocations,"finder path leak");

    startCorner("sealed corner");
    obstacle[1][23]=obstacle[2][22]=true;
    stepCorner(1032,32,2,2);
    p=drawCorner(true);
    need(p.x==919 && p.y==79,"display crossed two blocked legs");
    need(f<float>(npc,0x338)==921 && f<float>(npc,0x33c)==81,"fixture did not exercise real display separation");
    f<float>(player,0x33c)=80;
    p=drawCorner(false);
    need(p.x==921 && p.y==81,"re-entry into the activity region retained a display override");
}

static void nativeHandoffs() {
    for(int which=0;which<9;which++) {
        startCorner("handoff to native");
        obstacle[1][23]=true;
        stepCorner(1032,32,2,2);
        drawCorner(true);
        if(which==0) f<float>(player,0x33c)=80;
        if(which==1) real_turn::testHost=1;
        if(which==2) f<uintptr_t>(npc,0)=0x7a1d2c; // independent competitive Boss
        if(which==3) f<uintptr_t>(npc,0)=0x7a0000; // other actor
        if(which==4) f<int>(ctl,0x44)=1;
        if(which==5) f<int>(ctl,0x1c)=0;
        if(which==6) f<unsigned>(ctl,0x14)=3; // possibly contains an explicit move
        if(which==7) real_turn::testPractice=1;
        stepCorner(1048,16,1,0,which!=8);
        const auto p=drawCorner(false);
        need(p.x==922 && p.y==81,"scope exit did not return native coordinates");
    }
    startCorner("clock restarted");
    stepCorner(1032,32,2,2);
    drawCorner(true);
    f<unsigned>(game,0x4b48)=10;
    drawCorner(false);

    startCorner("range limit");
    stepCorner(1032,32,32,0);
    drawCorner(false);

    startCorner("explicit queue boundary");
    alignas(4) unsigned char head[8]={}, node[12]={}, event[32]={};
    f<uintptr_t>(head,0)=f<uintptr_t>(head,4)=reinterpret_cast<uintptr_t>(node);
    f<uintptr_t>(node,0)=f<uintptr_t>(node,4)=reinterpret_cast<uintptr_t>(head);
    f<uintptr_t>(node,8)=reinterpret_cast<uintptr_t>(event);
    f<uintptr_t>(ctl,0x10)=reinterpret_cast<uintptr_t>(head);f<unsigned>(ctl,0x14)=1;
    f<int>(event,8)=1;
    // A sole retained ordinary node must not disable continuation between packets.
    stepCorner(1032,32,2,2);
    drawCorner(true);
    f<unsigned>(event,4)=f<unsigned>(ctl,0x3c)+1;
    f<unsigned>(event,0xc)=1;
    stepCorner(1048,16,2,2);
    drawCorner(false);
}

int main() {
    static_assert(sizeof(void*)==4,"32-bit entry test");
    nativeWallsAndOpenRoute();
    nativeHandoffs();
    std::printf("native corner tick and display: checks=%u failures=%u\n",checks,failures);
    return failures?1:0;
}
