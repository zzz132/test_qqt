#define main HistoricalAnchorMainNotInvoked
#include "turn_anchor_fixture.h"
#undef main

// This test never registers the historical fixture's commit->advance oldMove.
// The selected native subpaths below are cross-checked against dd27 Unicorn
// traces. Spatial movement is open-space scalar ABI, not original collision.
static unsigned faithfulDirect=0,faithfulAdvanceAlign=0,faithfulCorrection=0;
static unsigned observedPacketElapsed=0;
static int continuousX=0,continuousY=0;
static void setPosition(float x,float y) {
    f<float>(npc,0x3a8)=f<float>(npc,0x338);f<float>(npc,0x3ac)=f<float>(npc,0x33c);
    f<float>(npc,0x338)=x;f<float>(npc,0x33c)=y;syncSprite();
}
static void QQT_ROUTE_CALL faithfulCommit(uintptr_t c,uintptr_t event,int dt) {
    const float x=f<float>(npc,0x338),y=f<float>(npc,0x33c);
    commit(c,event,dt);
    f<float>(npc,0x3a8)=x;f<float>(npc,0x3ac)=y;
}
static void QQT_ROUTE_CALL faithfulAdvance(uintptr_t c,int dt) {
    const int x=int(f<float>(npc,0x338)*real_turn::Q),y=int(f<float>(npc,0x33c)*real_turn::Q);
    const float px=f<float>(npc,0x338),py=f<float>(npc,0x33c);
    advance(c,dt);
    f<float>(npc,0x3a8)=px;f<float>(npc,0x3ac)=py;
    continuousX+=int(f<float>(npc,0x338)*real_turn::Q)-x;
    continuousY+=int(f<float>(npc,0x33c)*real_turn::Q)-y;
}
static void QQT_ROUTE_CALL faithfulOld(uintptr_t c,uintptr_t event,int dt) {
    ++nativeOld;
    const int entry44=f<int>(ctl,0x44);f<int>(ctl,0x44)=0;
    const unsigned d=f<unsigned char>(ctl,0x20);
    const int x=real_turn::field<int>(event,0x14),y=real_turn::field<int>(event,0x18);
    if(!f<int>(ctl,0x1c)) {
        // Only the original stopped-controller direct-commit subpath is used:
        // next direction's perpendicular delta <=8 (5D0C7E ->5D0D78).
        const int perpendicular=(real_turn::field<unsigned char>(event,0x10)&1)?
            std::abs(x-int(f<float>(npc,0x338))):std::abs(y-int(f<float>(npc,0x33c)));
        need(!entry44&&perpendicular<=8,"stopped-controller seed must use proven native direct-commit subpath");
        ++faithfulDirect;faithfulCommit(c,event,dt);return;
    }
    const int error=(d==0||d==2)?x-int(f<float>(npc,0x338)):y-int(f<float>(npc,0x33c));
    if(entry44 || std::abs(error)<=8) {
        ++faithfulDirect;faithfulCommit(c,event,dt);return;
    }
    const bool ahead=(d==0||d==3)?error>0:error<0;
    if(ahead) {
        ++faithfulAdvanceAlign;faithfulAdvance(c,dt);
        const int actual=(d==0||d==2)?int(f<float>(npc,0x338)):int(f<float>(npc,0x33c));
        const int target=(d==0||d==2)?x:y;
        const int tolerance=real_turn::field<int>(event,8)==1?1:8;
        if(std::abs(actual-target)<=tolerance) {
            if(d==0||d==2)setPosition(float(x),f<float>(npc,0x33c));
            else setPosition(f<float>(npc,0x338),float(y));
        }
        faithfulCommit(c,event,dt);return;
    }
    // Not used for continuity pass/fail: real native44 is tested by original
    // PE Unicorn, and remains UNKNOWN to this scalar presenter integration.
    ++faithfulCorrection;f<int>(ctl,0x44)=2;
    real_turn::field<unsigned>(c,0x3c)=real_turn::field<unsigned>(event,4);
}
static void QQT_ROUTE_CALL faithfulTick(uintptr_t c,int dt) {
    if(!eventCount) {faithfulAdvance(c,dt);return;}
    need(eventCount==1,"original native tick consumes at most one selected normal packet");
    const uintptr_t e=reinterpret_cast<uintptr_t>(events[0]);
    observedPacketElapsed=unsigned(dt);
    const unsigned next=real_turn::field<unsigned>(e,4);
    if(real_turn::field<int>(e,0xc)) {
        // Original5D0A65 handles warp before receive and clears the event flag.
        real_turn::field<int>(e,0xc)=0;
        faithfulCommit(c,e,dt);
        setPosition(float(real_turn::field<int>(e,0x1c)),float(real_turn::field<int>(e,0x20)));
    } else if(next!=real_turn::field<unsigned>(c,0x3c)+1) faithfulCommit(c,e,dt);
    else if(!real_turn::field<int>(e,8)) {
        // Original5D0A4D calls5D0D89; our stop seeds have same coordinates and
        // therefore reach its direct5D1179 subpath. No call to receive/oldMove.
        need(real_turn::field<int>(e,0x14)==int(f<float>(npc,0x338)) &&
             real_turn::field<int>(e,0x18)==int(f<float>(npc,0x33c)),"stop seed must use native same-coordinate branch");
        faithfulCommit(c,e,dt);
    } else real_turn::receiveTurn(c,e,dt);
    eventCount=0;
}
static real_turn::Track* ownTrack() {
    for(auto& t:real_turn::localState.tracks) if(t.entity==reinterpret_cast<uintptr_t>(npc))return &t;
    return nullptr;
}
static void ownSetup() {
    setup(500,500);
    real_turn::testOldMove=reinterpret_cast<uintptr_t>(&faithfulOld);
    real_turn::testCommitMove=reinterpret_cast<uintptr_t>(&faithfulCommit);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&faithfulAdvance);
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&faithfulTick);
    faithfulDirect=faithfulAdvanceAlign=faithfulCorrection=0;continuousX=continuousY=0;
    f<float>(player,0x338)=1500;f<float>(player,0x33c)=500;
}
// Additive owned queue-layout prerequisite only. The original faithful native
// consumer functions and all original continuity/warp assertions are unchanged.
alignas(4) static uintptr_t ownedQueueHead[2],ownedQueueNodes[8][3];
static void publishOwnedQueuePrerequisite() {
    const uintptr_t head=reinterpret_cast<uintptr_t>(ownedQueueHead);
    const unsigned count=eventCount;
    need(count<=8,"owned queue publication bound");
    if(count>8)return;
    ownedQueueHead[0]=count?reinterpret_cast<uintptr_t>(ownedQueueNodes[0]):head;
    ownedQueueHead[1]=count?reinterpret_cast<uintptr_t>(ownedQueueNodes[count-1]):head;
    for(unsigned i=0;i<count;++i) {
        ownedQueueNodes[i][0]=i+1<count?reinterpret_cast<uintptr_t>(ownedQueueNodes[i+1]):head;
        ownedQueueNodes[i][1]=i?reinterpret_cast<uintptr_t>(ownedQueueNodes[i-1]):head;
        ownedQueueNodes[i][2]=reinterpret_cast<uintptr_t>(events[i]);
    }
    f<uintptr_t>(ctl,0x10)=head;f<unsigned>(ctl,0x14)=count;
}
static void step(unsigned now,int dt) {
    f<unsigned>(game,0x4b48)=now;
    publishOwnedQueuePrerequisite();
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),dt);
    const float nx=f<float>(npc,0x338),ny=f<float>(npc,0x33c);
    const unsigned serial=f<unsigned>(ctl,0x3c),flags=f<unsigned>(ctl,0x44);
    const auto direction=f<unsigned char>(ctl,0x20);
    int x=f<int>(sprite,0x260),y=f<int>(sprite,0x264);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y);
    int x2=f<int>(sprite,0x260),y2=f<int>(sprite,0x264);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x2,&y2);
    need(x==x2&&y==y2,"two draw passes in one tick are not idempotent");
    need(nx==f<float>(npc,0x338)&&ny==f<float>(npc,0x33c)&&serial==f<unsigned>(ctl,0x3c)&&
         flags==f<unsigned>(ctl,0x44)&&direction==f<unsigned char>(ctl,0x20),"draw altered native movement state");
}
static void heldOnly() {
    ownSetup();step(1000,0);
    enqueue(1,500,500,0,0,0);step(1000,0);step(1080,0);
    auto* t=ownTrack();need(t&&t->held&&!t->resuming,"real native direct stop did not establish held presentation");
}
static void beginFreshFallback() {
    heldOnly();enqueue(2,596,500,0);step(1080,0);
    auto* t=ownTrack();need(t&&t->resuming&&!t->hostChasing,"real first move did not establish isolated fresh mode");
    need(faithfulDirect==1&&faithfulCorrection==0,"fresh seed went through native44 instead of native direct commit");
    routeUnavailable=true;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));
    for(unsigned elapsed=16;elapsed<=400;elapsed+=16)step(1080+elapsed,16);
    need(t->resuming&&!t->predicting,"finder failure did not produce an actual fresh fallback");
}
static void continuity(unsigned d,unsigned dt) {
    char name[64];std::snprintf(name,sizeof name,"faithful_fallback_d%u_dt%u",d,dt);scenario=name;
    beginFreshFallback();auto* t=ownTrack();if(!t)return;
    const int oldX=t->presentedX,oldY=t->presentedY,oldVx=t->resumeVx,oldVy=t->resumeVy;
    const float nx=f<float>(npc,0x338),ny=f<float>(npc,0x33c);
    continuousX=continuousY=0;
    enqueue(3,int(nx),int(ny),static_cast<unsigned char>(d));step(1480+dt,int(dt));
    const double ax=double(t->presentedX-oldX-continuousX)/real_turn::Q;
    const double ay=double(t->presentedY-oldY-continuousY)/real_turn::Q;
    need(observedPacketElapsed==dt,"receive caller did not supply selected positive elapsed");
    need(f<unsigned>(ctl,0x3c)==3&&f<unsigned char>(ctl,0x20)==d,"native packet was not consumed in the actual selected direction");
    need(t->resuming&&!t->hostChasing&&f<int>(ctl,0x44)==0,"ordinary sample changed native/source classification");
    if(!dt) {
        need(t->presentedX==oldX&&t->presentedY==oldY,"zero-time original caller jumped fresh fallback pose");
        need(t->resumeVx==oldVx&&t->resumeVy==oldVy,"zero-time original caller changed fresh velocity");
    } else need(std::hypot(ax,ay)<=100*dt*.001+2.0/real_turn::Q,
                "fresh correction lost observed native advance or exceeded100px/s");
    std::printf("CONTINUITY,d=%u,dt=%u,before=%d:%d,after=%d:%d,continuous=%d:%d,extra=%.9f:%.9f,direct=%u,advance_align=%u,native_commit=%u,native_advance=%u\n",
        d,dt,oldX,oldY,t->presentedX,t->presentedY,continuousX,continuousY,ax,ay,
        faithfulDirect,faithfulAdvanceAlign,nativeCommits,nativeAdvances);
}
static void warpBoundary() {
    scenario="faithful_native_warp_bypasses_receive";heldOnly();
    enqueue(2,596,500,0,1);f<int>(events[0],0x1c)=800;f<int>(events[0],0x20)=700;
    const unsigned before=real_turn::localState.accepted+real_turn::localState.bypassed;
    step(1080,0);auto* t=ownTrack();if(!t)return;
    need(real_turn::localState.accepted+real_turn::localState.bypassed==before,"explicit native warp unexpectedly entered receive hook");
    need(f<float>(npc,0x338)==800&&f<float>(npc,0x33c)==700&&f<unsigned>(ctl,0x3c)==2,
         "original native warp coordinates/consume changed");
    need(!t->resuming&&!t->hostChasing,"explicit native warp was classified as ordinary fresh hold resume");
    std::printf("WARP,resuming=%u,host_chase=%u,presented=%d:%d,native=%.3f:%.3f\n",
        unsigned(t->resuming),unsigned(t->hostChasing),t->presentedX,t->presentedY,
        double(f<float>(npc,0x338)),double(f<float>(npc,0x33c)));
}
int main(int argc,char** argv) {
    static_assert(sizeof(void*)==4,"requires native x86 ABI");
    if(argc!=2)return 99;
    if(!std::strcmp(argv[1],"zero"))for(unsigned d=0;d<4;++d)continuity(d,0);
    else if(!std::strcmp(argv[1],"elapsed"))for(unsigned dt:{1u,8u,16u})for(unsigned d=0;d<4;++d)continuity(d,dt);
    else if(!std::strcmp(argv[1],"warp"))warpBoundary();
    else return 98;
    std::fprintf(stderr,"FAITHFUL_CALLER checks=%u failures=%u\n",checks,failures);
    return failures?57:0;
}
