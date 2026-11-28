#define main HistoricalAnchorCasesNotInvoked
#include "turn_anchor_fixture.h"
#undef main

static unsigned finderCalls,tickCalls;
static unsigned endpointAdvanceCalls;
static int phaseAtAdvance;
static void QQT_ROUTE_CALL endpointAdvance(uintptr_t controller,int) {
    ++endpointAdvanceCalls;phaseAtAdvance=f<int>(reinterpret_cast<void*>(controller),0x34);
}
static int QQT_ROUTE_CALL forbiddenFinder(uintptr_t,const unsigned char*,const unsigned char*,real_turn::NativePath*) {
    ++finderCalls;return 0;
}
static void QQT_ROUTE_CALL observedTick(uintptr_t controller,int dt) {
    ++tickCalls;
    if(eventCount) {
        auto event=reinterpret_cast<uintptr_t>(events[0]);
        if(f<int>(events[0],0xc) || !f<int>(events[0],8)) oldMove(controller,event,0);
        else real_turn::receiveTurn(controller,event,dt);
        eventCount=0;
    } else real_turn::advanceRemoteOnly(controller,dt);
}
static real_turn::Track* currentTrack() {
    for(auto& t:real_turn::state().tracks) if(t.entity==reinterpret_cast<uintptr_t>(npc)) return &t;
    return nullptr;
}
static Pose draw(unsigned now,int dt) {
    f<uint32_t>(game,0x4b48)=now;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),dt);
    const float x=f<float>(npc,0x338),y=f<float>(npc,0x33c);
    const unsigned serial=f<unsigned>(ctl,0x3c),count=tickCalls;
    int drawX=f<int>(sprite,0x260),drawY=f<int>(sprite,0x264);
    bool shown=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&drawX,&drawY);
    auto* t=currentTrack();
    need(shown && t,"unified presenter not reached");
    need(x==f<float>(npc,0x338) && y==f<float>(npc,0x33c) && serial==f<unsigned>(ctl,0x3c) && count==tickCalls,
         "draw changed native state or repeated native update");
    if(t) need(!t->predicting && !t->hostChasing && !t->routedChase && !t->sourceUnknown,
               "legacy route regained presentation ownership");
    int againX=f<int>(sprite,0x260),againY=f<int>(sprite,0x264);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&againX,&againY);
    need(drawX==againX && drawY==againY,"duplicate draw advanced twice");
    return {drawX,drawY};
}
static void cases(unsigned fps) {
    scenario="production_native_trajectory_without_finder";setup(100,100);
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&observedTick);
    // Unsupported classes retain the native-only presenter. A verified finder
    // temporarily returning no path must instead retain its private owner.
    vtable[1]=reinterpret_cast<uintptr_t>(&forbiddenFinder);finderCalls=tickCalls=0;
    unsigned previous=0;int lastQ=100*real_turn::Q;
    for(unsigned n=0;n<=fps*3;++n) {
        const unsigned ms=n*1000/fps;auto p=draw(1000+ms,ms-previous);previous=ms;
        if(ms>100) {need(currentTrack() && currentTrack()->presentedX>lastQ,"native motion stalled with unavailable finder");need(p.y==100,"native straight changed axis");}
        lastQ=currentTrack()?currentTrack()->presentedX:0;
    }
    need(finderCalls==0,"new presenter called autonomous route finder");
    need(tickCalls==fps*3+1,"native tick count changed");
    // Actual native stop followed by continuous movement cannot pin a held pose.
    enqueue(1,int(f<float>(npc,0x338)),100,0,0,0);draw(4020,0);
    f<int>(ctl,0x1c)=1;
    const float before=f<float>(npc,0x338);
    for(unsigned ms=4036;ms<4300;ms+=4) draw(ms,4);
    need(currentTrack() && currentTrack()->presentedX>int(before*real_turn::Q),"hold/resume permanently froze");
    // Identity revocation: no old curve can be drawn after death/removal.
    f<int>(stats,0xe0)=0^0x1234;
    int x=0,y=0;need(!real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y),"dead actor retained presentation");
}
static void endpointCases() {
    for(unsigned direction=0;direction<4;++direction) for(unsigned variant=0;variant<13;++variant) {
        scenario="same_serial_completed_endpoint_latch";setup(340,340);
        real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&observedTick);
        real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&endpointAdvance);
        endpointAdvanceCalls=0;phaseAtAdvance=99;
        f<unsigned char>(ctl,0x20)=static_cast<unsigned char>(direction);
        f<int>(ctl,0x34)=1;f<int>(ctl,0x24)=340;f<int>(ctl,0x28)=340;
        f<int>(ctl,0x2c)=direction%2?500:340;
        f<int>(ctl,0x30)=direction%2?340:180;
        int elapsed=16;
        switch(variant) {
        case 1:f<int>(ctl,0x1c)=0;break;
        case 2:f<int>(ctl,0x44)=1;break;
        case 3:f<int>(ctl,0x34)=0;break;
        case 4:f<int>(ctl,0x34)=-1;break;
        case 5:f<float>(npc,0x338)=339.5f;break;
        case 6:f<float>(npc,0x33c)=340.5f;break;
        case 7:f<int>(ctl,0x24)=0;break;
        case 8:f<int>(ctl,0x2c)=1600;break;
        case 9:f<int>(ctl,0x2c)=f<int>(ctl,0x30)=340;break;
        case 10:elapsed=0;break;
        case 11:elapsed=101;break;
        case 12:f<unsigned char>(ctl,0x20)=4;break;
        }
        const unsigned repaired=real_turn::endpointRepairDiagnostics.published;
        const int originalPhase=f<int>(ctl,0x34);
        const float x=f<float>(npc,0x338),y=f<float>(npc,0x33c);
        const unsigned serial=f<unsigned>(ctl,0x3c);
        real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),elapsed);
        need(endpointAdvanceCalls==1,"endpoint repair duplicated/suppressed native advance");
        need(phaseAtAdvance==(variant?originalPhase:-1),"endpoint repair escaped exact completed-corner domain");
        need(real_turn::endpointRepairDiagnostics.published==repaired+(variant==0),"endpoint repair count disagrees");
        need(x==f<float>(npc,0x338) && y==f<float>(npc,0x33c) && serial==f<unsigned>(ctl,0x3c),
             "endpoint repair rewrote position/serial instead of native path phase");
    }
}
int main() {
    static_assert(sizeof(real_turn::Track)==240 && sizeof(real_turn::State)==61480,"legacy x86 diagnostic ABI");
    static_assert(sizeof(real_turn::TrajectoryRecord)==76 && sizeof(real_turn::TrajectoryDiagnostics)==77856,
                  "bounded scalar diagnostic reader ABI");
    static_assert(sizeof(real_turn::EndpointRepairRecord)==64 && sizeof(real_turn::EndpointRepairDiagnostics)==4100,
                  "bounded endpoint repair reader ABI");
    for(unsigned fps:{64u,128u,256u}) cases(fps);
    endpointCases();
    std::printf("checks=%u failures=%u\n",checks,failures);return failures?1:0;
}
