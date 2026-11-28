// Owned x86 cold-start fixture. The very first remote tick can run before the
// first draw, when State.scene is still empty. Production tickRemote must
// establish that scene/clock boundary before installing its source/commit
// window, otherwise source evidence is lost until a later certified update.
// Reuses turn_anchor_fixture.h and the source-boundary Binding consumer; every
// native consumer/finder behaviour remains an owned scalar stand-in.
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
// One production-like consumer body: an explicit node wins, otherwise exactly
// one ordinary head is consumed with an optional receiveTurn witness.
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
    } else {commitFor(ctl,reinterpret_cast<uintptr_t>(e),elapsed);advanceFor(ctl,elapsed);}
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
    f<unsigned>(e,0)=1000;f<unsigned>(e,4)=serial;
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
    f<uintptr_t>(ctl2,4)=reinterpret_cast<uintptr_t>(npc2);
    f<int>(ctl,0x1c)=1;f<unsigned char>(ctl,0x20)=3;
    f<int>(ctl2,0x1c)=1;f<unsigned char>(ctl2,0x20)=3;
    primary=Binding{};secondary=Binding{};
    primary.entity=npc;primary.sprite=sprite;primary.controller=ctl;primary.stats=stats;
    secondary.entity=npc2;secondary.sprite=sprite2;secondary.controller=ctl2;secondary.stats=stats2;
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
    sync(primary);sync(secondary);
    mirror(primary);mirror(secondary);
    f<uint32_t>(game,0x4b48)=1000;
}
// First remote tick of a scene: no displayTurn has run yet.
static void tickOnly(unsigned now,int dt=0) {
    f<uint32_t>(game,0x4b48)=now;
    for(auto* b:bindings) real_turn::tickRemote(reinterpret_cast<uintptr_t>(b->controller),dt);
}
static void drawOnly(unsigned now) {
    f<uint32_t>(game,0x4b48)=now;
    for(auto* b:bindings) {
        int x=f<int>(b->sprite,0x260),y=f<int>(b->sprite,0x264);
        real_turn::displayTurn(reinterpret_cast<uintptr_t>(b->sprite),&x,&y);
    }
}
static void coldTickBeforeDraw() {
    begin("cold_start_first_turn_tick_before_draw");
    need(real_turn::localState.scene==0,"fixture did not start before the first draw");
    enqueue(primary,1,105,100,0);
    enqueue(secondary,1,125,100,0);
    tickOnly(1000);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(b->commits==1,"cold first ordinary turn was not consumed once");
        need(t && !t->sourceUnknown,"cold first ordinary turn lost its source witness");
    }
    need(real_turn::localState.scene==reinterpret_cast<uintptr_t>(game),"tick did not establish the scene boundary");
    need(real_turn::localState.sceneTick==1000,"tick did not adopt the native clock");
    drawOnly(1000);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,
             "cold first ordinary turn did not predict on the first draw");
    }
}
static void coldControls() {
    begin("cold_start_no_first_packet");
    tickOnly(1000);
    drawOnly(1000);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,
             "empty first queue prevented the first draw from predicting");
    }
    begin("cold_start_first_turn_same_direction");
    f<unsigned char>(primary.controller,0x20)=0;f<unsigned char>(secondary.controller,0x20)=0;
    enqueue(primary,1,105,100,0);
    enqueue(secondary,1,125,100,0);
    tickOnly(1000);
    drawOnly(1000);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,
             "cold same-direction first turn did not predict");
    }
    begin("cold_start_draw_before_tick_control");
    drawOnly(1000);
    need(real_turn::localState.scene==reinterpret_cast<uintptr_t>(game),"draw-first control did not initialize the scene");
    enqueue(primary,1,105,100,0);
    enqueue(secondary,1,125,100,0);
    tickOnly(1000);
    drawOnly(1000);
    for(auto* b:bindings) {
        auto* t=trackFor(*b);
        need(t && t->predicting && !t->sourceUnknown,
             "draw-first control stopped predicting after the first turn");
    }
}
static void coldFailClosed() {
    begin("cold_start_nested_tick_fails_closed");
    enqueue(primary,1,103,100,0);
    enqueue(primary,2,105,100,0);
    enqueue(secondary,1,125,100,0);
    primary.nest=true;
    tickOnly(1000);
    auto* p=trackFor(primary);auto* s=trackFor(secondary);
    need(p && p->sourceUnknown && !p->predicting,
         "nested cold tick certified the outer cold start");
    need(s && !s->sourceUnknown,"nested cold tick disturbed the other monster");
    begin("cold_start_explicit_fails_closed");
    enqueue(primary,1,205,100,0,1);
    enqueue(secondary,1,125,100,0);
    tickOnly(1000);
    drawOnly(1000);
    p=trackFor(primary);s=trackFor(secondary);
    need(p && p->sourceUnknown && !p->predicting,
         "cold explicit first packet was accepted as an ordinary source");
    need(s && s->predicting && !s->sourceUnknown,
         "cold explicit first packet disturbed the other monster");
}
static void coldResetDoesNotRevive() {
    begin("cold_start_clock_reset_after_prediction");
    enqueue(primary,1,105,100,0);
    enqueue(secondary,1,125,100,0);
    tickOnly(1000);
    drawOnly(1000);
    need(trackFor(primary) && trackFor(primary)->predicting,"warm-up did not predict");
    enqueue(primary,2,110,100,0);
    primary.clockBackAfter=true;
    tickOnly(1016,16);
    drawOnly(10);
    need(trackFor(primary)==nullptr,"clock reset kept stale source/route evidence");
    begin("cold_start_scene_reset_keeps_fail_closed");
    enqueue(primary,1,105,100,0);
    enqueue(secondary,1,125,100,0);
    tickOnly(1000);
    drawOnly(1000);
    need(trackFor(primary) && trackFor(primary)->predicting,"scene warm-up did not predict");
    real_turn::localState.scene=0; // external reset between frames
    enqueue(primary,2,120,100,0,0,0);
    enqueue(secondary,2,140,100,0,0,0);
    f<uintptr_t>(primary.controller,0x10)=1; // unverified head, no witness
    tickOnly(1016,16);
    auto* p=trackFor(primary);
    need(p && p->sourceUnknown && !p->predicting,
         "scene reset revived stale evidence instead of failing closed");
}
int main() {
    static_assert(sizeof(void*)==4,"owned cold-start fixture is x86");
    std::freopen("NUL","w",stdout);
    coldTickBeforeDraw();
    coldControls();
    coldFailClosed();
    coldResetDoesNotRevive();
    std::fprintf(stderr,"COLD_START checks=%u failures=%u scope=owned_x86_tick_before_first_draw\n",
                 checks,failures);
    return failures?41:0;
}
