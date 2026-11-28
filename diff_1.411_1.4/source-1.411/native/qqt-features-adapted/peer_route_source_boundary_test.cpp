// Owned x86 source-boundary fixture. It uses the production receive/predict
// translation units and a real one-node queue header/node ABI, but all native
// consumer/finder behaviour is an owned scalar stand-in. Two independent
// monsters keep separate controllers, queues, sprites and tracks.
#define main EarlierSourceBoundaryFixtureNotInvoked
#include "turn_anchor_fixture.h"
#undef main


struct QueueHead {uintptr_t first,last;};
struct QueueNode {uintptr_t next,previous,event;};
struct Binding {
    unsigned char* entity;
    unsigned char* sprite;
    unsigned char* controller;
    unsigned char* stats;
    alignas(8) unsigned char events[8][0x40];
    QueueHead head;
    QueueNode nodes[8];
    unsigned count;
    bool waits;
    bool nest;
    bool setNative44After;
    bool replaceAfter;
    bool clockBackAfter;
    unsigned commits;
};
static Binding primary{},secondary{};
alignas(4) static unsigned char npc2[0xa00],sprite2[0x400],stats2[0x100],ctl2[0x100];
alignas(4) static uintptr_t roster2[2];
static Binding* bindings[2]={&primary,&secondary};

static void mirror(Binding& b) {
    const uintptr_t head=reinterpret_cast<uintptr_t>(&b.head);
    b.head.first=b.count?reinterpret_cast<uintptr_t>(&b.nodes[b.count-1]):head;
    b.head.last=b.count?reinterpret_cast<uintptr_t>(&b.nodes[0]):head;
    for(unsigned i=0;i<b.count;++i) {
        b.nodes[i].next=i?reinterpret_cast<uintptr_t>(&b.nodes[i-1]):head;
        b.nodes[i].previous=i+1<b.count?reinterpret_cast<uintptr_t>(&b.nodes[i+1]):head;
        b.nodes[i].event=reinterpret_cast<uintptr_t>(&b.events[i]);
    }
    f<uintptr_t>(b.controller,0x10)=head;
    f<unsigned>(b.controller,0x14)=b.count;
}
template<class T> static T& pf(uintptr_t p,unsigned off=0) {
    return *reinterpret_cast<T*>(p+off);
}
static Binding* bindingFor(uintptr_t entity) {
    for(auto* b:bindings) if(reinterpret_cast<uintptr_t>(b->entity)==entity) return b;
    return nullptr;
}
static void sync(Binding& b) {
    f<int>(b.sprite,0x260)=static_cast<int>(f<float>(b.entity,0x338));
    f<int>(b.sprite,0x264)=static_cast<int>(f<float>(b.entity,0x33c));
}
static void QQT_ROUTE_CALL commitFor(uintptr_t ctl,uintptr_t event,int) {
    Binding* b=bindingFor(pf<uintptr_t>(ctl,4));
    if(!b) return;
    ++b->commits;
    pf<unsigned>(ctl,0x3c)=pf<unsigned>(event,4);
    pf<unsigned>(ctl,0x38)=pf<unsigned>(event,0);
    pf<int>(ctl,0x1c)=pf<int>(event,8);
    pf<unsigned char>(ctl,0x20)=pf<unsigned char>(event,0x10);
    pf<unsigned char>(ctl,0x21)=pf<unsigned char>(event,0x11);
    f<float>(b->entity,0x3b0)=static_cast<float>(pf<unsigned char>(event,0x11));
    f<float>(b->entity,0x338)=static_cast<float>(pf<int>(event,0x14));
    f<float>(b->entity,0x33c)=static_cast<float>(pf<int>(event,0x18));
    for(unsigned off:{0x24u,0x28u,0x2cu,0x30u})
        pf<int>(ctl,off)=pf<int>(event,off);
    pf<int>(ctl,0x44)=0;
    sync(*b);
}
static void QQT_ROUTE_CALL advanceFor(uintptr_t ctl,int elapsed) {
    Binding* b=bindingFor(pf<uintptr_t>(ctl,4));
    if(!b) return;
    if(pf<int>(ctl,0x1c)) {
        const unsigned char d=pf<unsigned char>(ctl,0x20);
        const float move=f<float>(b->entity,0x3b0)*static_cast<float>(elapsed)*0.04f;
        if(d==0) f<float>(b->entity,0x338)+=move;
        if(d==2) f<float>(b->entity,0x338)-=move;
        if(d==1) f<float>(b->entity,0x33c)-=move;
        if(d==3) f<float>(b->entity,0x33c)+=move;
    }
    pf<unsigned>(ctl,0x38)+=elapsed;
    sync(*b);
    if(b->setNative44After) pf<int>(ctl,0x44)=1;
    if(b->replaceAfter) pf<uintptr_t>(ctl,4)=0;
    if(b->clockBackAfter) f<uint32_t>(game,0x4b48)=10;
}
static void QQT_ROUTE_CALL oldMoveFor(uintptr_t ctl,uintptr_t event,int elapsed) {
    commitFor(ctl,event,elapsed);advanceFor(ctl,elapsed);
}
static void removeEvent(Binding& b,unsigned at) {
    for(unsigned i=at;i+1<b.count;++i) std::memcpy(b.events[i],b.events[i+1],sizeof b.events[0]);
    if(b.count) --b.count;
    mirror(b);
}
static void explicitConsume(Binding& b,unsigned at) {
    auto* e=b.events[at];
    f<int>(e,0xc)=0;
    f<unsigned>(b.controller,0x3c)=f<unsigned>(e,4);
    f<unsigned>(b.controller,0x38)=f<unsigned>(e,0);
    f<int>(b.controller,0x1c)=f<int>(e,8);
    f<unsigned char>(b.controller,0x20)=f<unsigned char>(e,0x10);
    f<int>(b.controller,0x44)=0;
    f<float>(b.entity,0x338)=static_cast<float>(f<int>(e,0x14));
    f<float>(b.entity,0x33c)=static_cast<float>(f<int>(e,0x18));
    sync(b);
    removeEvent(b,at);
}
// One production-like 0x5d09d6 body: newest-to-oldest explicit scan first, then
// exactly one ordinary head consume. No drain-all loop.
static void tickBinding(Binding& b,int elapsed) {
    const uintptr_t ctl=reinterpret_cast<uintptr_t>(b.controller);
    if(b.nest) {
        b.nest=false;
        real_turn::tickRemote(ctl,elapsed);
    }
    if(b.waits || !b.count) {advanceFor(ctl,elapsed);return;}
    for(unsigned i=b.count;i-- >0;) {
        if(f<int>(b.events[i],0xc)) {explicitConsume(b,i);return;}
    }
    auto* e=b.events[0];
    const unsigned serial=f<unsigned>(e,4);
    if(serial==pf<unsigned>(ctl,0x3c)+1 && !f<int>(e,0xc)) {
        if(f<int>(e,8)==1) real_turn::receiveTurn(ctl,reinterpret_cast<uintptr_t>(e),elapsed);
        else {commitFor(ctl,reinterpret_cast<uintptr_t>(e),elapsed);advanceFor(ctl,elapsed);}
    } else oldMoveFor(ctl,reinterpret_cast<uintptr_t>(e),elapsed);
    removeEvent(b,0);
}
static void QQT_ROUTE_CALL remoteTick(uintptr_t ctl,int elapsed) {
    Binding* b=bindingFor(pf<uintptr_t>(ctl,4));
    if(b) tickBinding(*b,elapsed);
}
static void enqueue(Binding& b,unsigned serial,int x,int y,unsigned char direction,
                    int flag=0,int moving=1) {
    need(b.count<8,"owned queue bound");if(b.count>=8) return;
    auto* e=b.events[b.count++];
    std::memset(e,0,sizeof b.events[0]);
    f<unsigned>(e,0)=f<uint32_t>(game,0x4b48);f<unsigned>(e,4)=serial;
    f<int>(e,8)=moving;f<int>(e,0xc)=flag;f<unsigned char>(e,0x10)=direction;
    f<unsigned char>(e,0x11)=4;f<int>(e,0x14)=x;f<int>(e,0x18)=y;
    mirror(b);
}
static real_turn::Track* trackFor(Binding& b) {
    for(auto& t:real_turn::localState.tracks)
        if(t.entity==reinterpret_cast<uintptr_t>(b.entity)) return &t;
    return nullptr;
}
static void begin(const char* label) {
    scenario=label;
    setup(100,100);
    std::memset(npc2,0,sizeof npc2);std::memset(sprite2,0,sizeof sprite2);
    std::memset(stats2,0,sizeof stats2);std::memset(ctl2,0,sizeof ctl2);
    f<unsigned short>(npc2,0x328)=20002;f<float>(npc2,0x338)=120;f<float>(npc2,0x33c)=100;
    f<float>(npc2,0x3b0)=4;f<uintptr_t>(npc2,0x31c)=reinterpret_cast<uintptr_t>(sprite2);
    f<uintptr_t>(npc2,0x400)=reinterpret_cast<uintptr_t>(stats2);
    f<int>(stats2,0xe0)=100^0x1234;
    f<uintptr_t>(npc2,0x8f8)=reinterpret_cast<uintptr_t>(finder);
    f<uintptr_t>(ctl2,4)=reinterpret_cast<uintptr_t>(npc2);f<int>(ctl2,0x1c)=1;
    primary=Binding{};secondary=Binding{};
    primary.entity=npc;primary.sprite=sprite;primary.controller=ctl;primary.stats=stats;
    secondary.entity=npc2;secondary.sprite=sprite2;secondary.controller=ctl2;secondary.stats=stats2;
    primary.count=secondary.count=0;
    primary.waits=secondary.waits=false;
    primary.nest=secondary.nest=false;
    primary.setNative44After=secondary.setNative44After=false;
    primary.replaceAfter=secondary.replaceAfter=false;
    primary.clockBackAfter=secondary.clockBackAfter=false;
    primary.commits=secondary.commits=0;
    roster2[0]=reinterpret_cast<uintptr_t>(npc);roster2[1]=reinterpret_cast<uintptr_t>(npc2);
    f<uintptr_t>(game,0x264c)=reinterpret_cast<uintptr_t>(roster2);
    f<uintptr_t>(game,0x2650)=reinterpret_cast<uintptr_t>(roster2+2);
    real_turn::localState={};
    f<float>(player,0x338)=1500;f<float>(player,0x33c)=100;
    real_turn::testCommitMove=reinterpret_cast<uintptr_t>(&commitFor);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&advanceFor);
    real_turn::testOldMove=reinterpret_cast<uintptr_t>(&oldMoveFor);
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&remoteTick);
    real_turn::testPathfind=reinterpret_cast<uintptr_t>(&findPath);
    real_turn::testPathFree=reinterpret_cast<uintptr_t>(&freePath);
    const int x=f<int>(sprite,0x260),y=f<int>(sprite,0x264);
    (void)x;(void)y;
    sync(primary);sync(secondary);
    mirror(primary);mirror(secondary);
    f<uint32_t>(game,0x4b48)=1000;
}
static void frameBoth(unsigned now,int dt=16) {
    f<uint32_t>(game,0x4b48)=now;
    for(auto* b:bindings) real_turn::tickRemote(reinterpret_cast<uintptr_t>(b->controller),dt);
    for(auto* b:bindings) {
        int x=f<int>(b->sprite,0x260),y=f<int>(b->sprite,0x264);
        real_turn::displayTurn(reinterpret_cast<uintptr_t>(b->sprite),&x,&y);
        int againX=f<int>(b->sprite,0x260),againY=f<int>(b->sprite,0x264);
        real_turn::displayTurn(reinterpret_cast<uintptr_t>(b->sprite),&againX,&againY);
        need(x==againX && y==againY,"duplicate draw advanced a monster twice");
    }
}
static void normalPair(const char* label,int delta=5) {
    begin(label);
    frameBoth(1000,0);
    enqueue(primary,1,100+delta,100,0);
    enqueue(secondary,1,120+delta,100,0);
    frameBoth(1000,0);
}
static void singleAndMulti() {
    normalPair("two_monsters_single_normal");
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,"single normal did not keep prediction");
        need(b->commits==1,"single normal did not consume exactly once");
    }
    begin("two_monsters_two_queued_one_each_tick");
    frameBoth(1000,0);
    enqueue(primary,1,103,100,0);enqueue(primary,2,105,100,0);
    enqueue(secondary,1,123,100,0);enqueue(secondary,2,125,100,0);
    frameBoth(1000,0);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,"first of two queued ordinary packets stopped prediction");
        need(b->commits==1,"count>=2 queue did not consume exactly one");
    }
    frameBoth(1016,16);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,"second queued ordinary packet stopped prediction");
        need(b->commits==2,"second queued ordinary packet was not consumed");
    }
    begin("pending_ordinary_not_consumed");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    primary.waits=secondary.waits=true;
    frameBoth(1016,16);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,"unconsumed pending ordinary packet was treated as a boundary");
        need(b->commits==0,"waiting consumer unexpectedly committed");
    }
    primary.waits=secondary.waits=false;
    frameBoth(1032,16);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,"later proven consumption did not retain Normal");
        need(b->commits==1,"later pending packet was not consumed");
    }
}
static void stopAndResume() {
    begin("ordinary_stop_then_resume");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    frameBoth(1000,0);
    enqueue(primary,2,105,100,0,0,0);enqueue(secondary,2,125,100,0,0,0);
    frameBoth(1016,16);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && !t->sourceUnknown,"ordinary moving->stop became Unknown");
        need(!t->moving,"stop packet did not set native stop");
    }
    const int px=static_cast<int>(f<float>(npc,0x338)),py=static_cast<int>(f<float>(npc,0x33c));
    const int sx=static_cast<int>(f<float>(npc2,0x338)),sy=static_cast<int>(f<float>(npc2,0x33c));
    enqueue(primary,3,px+4,py,0);enqueue(secondary,3,sx+4,sy,0);
    frameBoth(1032,16);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,"resume after ordinary stop did not return to Normal");
    }
}
static void explicitAndNegative() {
    begin("explicit_only_primary_isolated");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    frameBoth(1000,0);
    enqueue(primary,2,205,100,0,1);enqueue(secondary,2,129,100,0);
    frameBoth(1016,16);
    auto* p=trackFor(primary);auto* s=trackFor(secondary);
    need(p && p->sourceUnknown && !p->predicting,"consumed explicit did not fail closed");
    need(s && !s->sourceUnknown && s->predicting,"explicit on one monster stopped the other");
    begin("same_serial_explicit");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    frameBoth(1000,0);
    enqueue(primary,1,205,100,0,1);
    frameBoth(1016,16);
    p=trackFor(primary);s=trackFor(secondary);
    need(p && p->sourceUnknown && !p->predicting,"same-serial explicit was accepted as Normal");
    need(s && !s->sourceUnknown && s->predicting,"same-serial explicit disturbed the other monster");
    begin("serial_duplicate");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    frameBoth(1000,0);
    enqueue(primary,1,145,100,0);
    frameBoth(1016,16);
    p=trackFor(primary);s=trackFor(secondary);
    need(p && p->sourceUnknown && !p->predicting,"duplicate serial was accepted as Normal");
    need(s && !s->sourceUnknown && s->predicting,"duplicate serial disturbed the other monster");
    begin("serial_gap");
    frameBoth(1000,0);
    enqueue(primary,3,105,100,0);enqueue(secondary,1,125,100,0);
    frameBoth(1016,16);
    p=trackFor(primary);s=trackFor(secondary);
    need(p && p->sourceUnknown && !p->predicting,"serial gap was accepted as Normal");
    need(s && !s->sourceUnknown && s->predicting,"serial gap disturbed the other monster");
    begin("moving_value_two_is_not_normal");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0,0,2);
    frameBoth(1016,16);
    p=trackFor(primary);
    need(p && p->sourceUnknown && !p->predicting,"moving==2 was accepted as a normal witness");
    begin("moving_value_negative_is_not_normal");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0,0,-1);
    frameBoth(1016,16);
    p=trackFor(primary);
    need(p && p->sourceUnknown && !p->predicting,"negative moving was accepted as a normal witness");
    begin("explicit_newest_shares_ordinary_head_serial");
    frameBoth(1000,0);
    enqueue(primary,2,105,100,0);          // oldest ordinary, serial 2
    enqueue(primary,2,205,100,0,1);        // newest explicit, same serial
    frameBoth(1016,16);
    p=trackFor(primary);
    need(p && p->sourceUnknown && !p->predicting,
         "explicit handled before an equal-serial ordinary head was accepted as Normal");
}
static void queueUnreadable() {
    begin("unreadable_queue_head_with_witness");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    f<uintptr_t>(primary.controller,0x10)=1; // no readable head; count stays 1
    frameBoth(1016,16);
    auto* p=trackFor(primary);auto* s=trackFor(secondary);
    need(p && p->predicting && !p->sourceUnknown,"valid receive witness was lost with an unreadable queue head");
    need(s && s->predicting && !s->sourceUnknown,"queue failure on one monster stopped the other");
    // A stop packet has no receiveTurn witness, so the unverified queue must
    // fail closed instead of pretending the source is known.
    enqueue(primary,2,105,100,0,0,0);
    f<uintptr_t>(primary.controller,0x10)=1;
    frameBoth(1032,16);
    p=trackFor(primary);
    need(p && p->sourceUnknown && !p->predicting,"unreadable queue without a witness did not fail closed");
}
static void countReadFailure() {
    scenario="controller_count_read_failure";
    SYSTEM_INFO info{};
    GetSystemInfo(&info);
    auto* pages=static_cast<unsigned char*>(VirtualAlloc(nullptr,info.dwPageSize*2,
        MEM_RESERVE|MEM_COMMIT,PAGE_READWRITE));
    need(pages!=nullptr,"guard allocation failed");if(!pages) return;
    DWORD old=0;
    need(VirtualProtect(pages+info.dwPageSize,info.dwPageSize,PAGE_NOACCESS,&old)!=FALSE,
         "guard protection failed");
    real_turn::TickObservationIdentity before{};
    before.controller=reinterpret_cast<uintptr_t>(pages+info.dwPageSize-0x14);
    const auto observed=real_turn::captureNextSource(before,true);
    need(!observed.countKnown && !observed.ready,"controller+0x14 read failure was not marked unknown");
    // tickRemote treats !countKnown as a source boundary; this direct helper
    // test isolates the read failure because a full valid tick also reads the
    // same controller page.
    VirtualFree(pages,0,MEM_RELEASE);
}
static void native44AndLifecycle() {
    begin("native44_entry");
    f<int>(primary.controller,0x44)=2;f<int>(secondary.controller,0x44)=2;
    frameBoth(1000,0);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->nativeAdjusting && !t->predicting && !t->sourceUnknown,
             "entry native44 did not suspend presentation independently");
    }
    f<int>(primary.controller,0x44)=0;f<int>(secondary.controller,0x44)=0;
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    frameBoth(1016,16);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,"normal packet after native44 did not recover");
    }
    begin("native44_after");
    primary.setNative44After=true;
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    frameBoth(1000,0);
    auto* p=trackFor(primary);auto* s=trackFor(secondary);
    need(p && p->nativeAdjusting && !p->sourceUnknown,"post-callback native44 was accepted as Normal");
    need(s && s->predicting && !s->sourceUnknown,"post-callback native44 disturbed the other monster");
    primary.setNative44After=false;f<int>(primary.controller,0x44)=0;
    enqueue(primary,2,105,100,0);
    frameBoth(1016,16);
    p=trackFor(primary);
    need(p && p->predicting && !p->sourceUnknown,"native44 recovery did not return to Normal");
    begin("nested_tick_revokes_pending_exemption");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    primary.waits=secondary.waits=true;primary.nest=true;
    frameBoth(1016,16);
    p=trackFor(primary);s=trackFor(secondary);
    need(p && p->sourceUnknown && !p->predicting,
         "revoked owner window still allowed a pending ordinary packet");
    need(s && s->predicting && !s->sourceUnknown,
         "nested tick on one monster changed the other pending decision");
    begin("nested_tick_with_consumption");
    enqueue(primary,1,103,100,0);enqueue(primary,2,105,100,0);
    enqueue(secondary,1,125,100,0);
    primary.nest=true;
    frameBoth(1000,0);
    p=trackFor(primary);s=trackFor(secondary);
    need(p && p->sourceUnknown && !p->predicting,"nested consumption certified the outer tick");
    need(s && s->predicting && !s->sourceUnknown,"nested consumption disturbed the other monster");
    begin("replaced_actor");
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    primary.replaceAfter=true;
    frameBoth(1000,0);
    need(trackFor(primary)==nullptr,"replaced actor kept its old presentation track");
    s=trackFor(secondary);
    need(s && s->predicting && !s->sourceUnknown,"actor replacement disturbed the other monster");
    begin("clock_reset");
    enqueue(primary,1,105,100,0);enqueue(secondary,1,125,100,0);
    primary.clockBackAfter=true;
    frameBoth(1000,0);
    need(trackFor(primary)==nullptr,"clock reset kept the old source/route track");
    s=trackFor(secondary);
    need(s && s->predicting && !s->sourceUnknown,"clock reset on one monster disturbed the other");
}
static void boundaryPolicy() {
    for(int delta:{29,30,31}) {
        char label[80];std::snprintf(label,sizeof label,"ordinary_delta_%d",delta);
        begin(label);
        frameBoth(1000,0);
        enqueue(primary,1,100+delta,100,0);
        enqueue(secondary,1,120+delta,100,0);
        frameBoth(1000,0);
        for(auto* b:bindings) {
            auto* t=trackFor(*b);
            need(t && !t->sourceUnknown,"ordinary <=31px sample became Unknown");
            if(delta<=30) need(t->predicting && !t->hostChasing,
                "inclusive 29/30px sample did not keep the independent route");
            else need(!t->predicting && t->hostChasing,
                "31px sample did not enter bounded catch-up");
        }
    }
    begin("ordinary_dt150_source_witness");
    frameBoth(1000,0);
    enqueue(primary,1,105,100,0);
    enqueue(secondary,1,125,100,0);
    frameBoth(1150,150);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && !t->sourceUnknown,"150ms normal packet was misclassified as Unknown");
        need(b->commits==1,"150ms normal packet was not consumed natively");
    }
}
#ifndef QQT_SOURCE_BOUNDARY_MAIN
#define QQT_SOURCE_BOUNDARY_MAIN main
#endif
int QQT_SOURCE_BOUNDARY_MAIN() {
    static_assert(sizeof(void*)==4,"owned source-boundary fixture is x86");
    std::freopen("NUL","w",stdout);
    singleAndMulti();
    stopAndResume();
    explicitAndNegative();
    queueUnreadable();
    countReadFailure();
    native44AndLifecycle();
    boundaryPolicy();
    std::fprintf(stderr,"SOURCE_BOUNDARY checks=%u failures=%u scope=owned_x86_two_monsters_no_game\n",
                 checks,failures);
    return failures?41:0;
}
