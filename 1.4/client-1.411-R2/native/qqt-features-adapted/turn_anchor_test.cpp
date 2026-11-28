// Uses the exact frozen D fixture's scalar native stand-ins, with independent
// turn vectors/oracles. No native engine, process, hook or network is executed.
#define main FrozenDAuthorCasesNotInvoked
#include "turn_anchor_fixture.h"
#undef main

static int signX(unsigned d) {return d==0?1:d==2?-1:0;}
static int signY(unsigned d) {return d==3?1:d==1?-1:0;}
static void target(int x,int y) {need(x>=0 && y>=0 && x<1600 && y<1600,"fixture target outside legitimate map range");f<float>(player,0x338)=float(x);f<float>(player,0x33c)=float(y);}
static void ordinaryVector(unsigned from,unsigned to) {
    char label[80];std::snprintf(label,sizeof(label),"independent_direction_%u_to_%u",from,to);scenario=label;
    const int ax=(from==0||from==2)?140:100;
    const int ay=(from==1||from==3)?140:100;
    const int ix=ax-signX(from)*12,iy=ay-signY(from)*12;
    setup(float(ix),float(iy));
    f<unsigned char>(ctl,0x20)=static_cast<unsigned char>(from);
    target(ax+80*signX(from),ay+80*signY(from));
    warm();target(ax+80*signX(to),ay+80*signY(to));
    enqueue(1,ax,ay,static_cast<unsigned char>(to));frame(1064,0);
    Pose previous{0,0};
    for(unsigned now=1080;now<=1192;now+=16) {
        const Pose p=frame(now);
        const int alongOld=(p.x-ax)*signX(from)+(p.y-ay)*signY(from);
        const int alongNew=(p.x-ax)*signX(to)+(p.y-ay)*signY(to);
        need(alongOld<=0,"visible movement crossed old heading beyond received turn anchor");
        if(now>=1096) need(alongNew>0,"visible movement did not follow received new heading promptly");
        need(std::hypot(p.x-f<float>(npc,0x338),p.y-f<float>(npc,0x33c))<=6,
             "new turn added more than6px display/authority discrepancy");
        if(now>1080) need(std::hypot(p.x-previous.x,p.y-previous.y)<=6,
                         "new turn snapped instead of keeping bounded presentation");
        previous=p;
    }
    need(nativeCommits==1 && real_turn::localState.accepted==1 && nativeOld==0,
         "ordinary received turn was not accepted and committed exactly once");
}

static void control(unsigned kind) {
    static const char* labels[]={"control_no_event","control_same_direction","control_sequence_gap",
        "control_explicit_flag","control_beyond30","control_native44","control_host",
        "control_practice","control_topology_route_missing","control_late_and_duplicate",
        "control_stopped","control_clock_restart"};
    scenario=labels[kind];setup();warm();
    if(kind==1) enqueue(1,140,100,0);
    if(kind==2) enqueue(3,140,100,1);
    if(kind==3) enqueue(1,140,100,1,1);
    if(kind==4) enqueue(1,166,100,1);
    if(kind==5) f<int>(ctl,0x44)=2;
    if(kind==6) real_turn::testHost=1;
    if(kind==7) real_turn::testPractice=1;
    if(kind==8) {routeUnavailable=true;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));}
    if(kind==9) {enqueue(0,140,100,1);enqueue(0,140,100,2);}
    if(kind==10) enqueue(1,140,100,0,0,0);
    if(kind==11) {f<uint32_t>(game,0x4b48)=10;frame(10,0);}
    frame(1064,0);for(unsigned now=1080;now<=1160;now+=16) frame(now);
}

int main(int argc,char**argv) {
    static_assert(sizeof(void*)==4,"x86-only original scalar layout");
    if(argc!=2) return 99;
    if(!std::strcmp(argv[1],"ordinary")) {
        for(unsigned from=0;from<4;++from) for(unsigned to=0;to<4;++to)
            if(from!=to) ordinaryVector(from,to);
    } else if(!std::strcmp(argv[1],"controls")) {
        for(unsigned c=0;c<12;++c) control(c);
    } else return 98;
    std::fprintf(stderr,"independent_checks=%u failures=%u\n",checks,failures);
    return failures?24:0;
}
