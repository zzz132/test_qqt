// Production tick/receive/draw entries, owned x86 native consumers. The
// retained same-serial queue follows 5d110f's skip-without-removal contract.
// No process injection or gameplay claim is made by this fixture.
#define QQT_SOURCE_BOUNDARY_MAIN EarlierSourceCasesNotInvoked
#include "peer_route_source_boundary_test.cpp"
#undef QQT_SOURCE_BOUNDARY_MAIN

static unsigned nativeSteps,alignmentSteps;
static bool deferAlignment,completeAlignment,receiveDuringAlignment;

static void QQT_ROUTE_CALL alignmentStep(uintptr_t raw,int) {
    ++alignmentSteps;
    auto* b=bindingFor(pf<uintptr_t>(raw,4));if(!b)return;
    f<float>(b->entity,0x338)+=1;
    if(completeAlignment) pf<int>(raw,0x44)=0;
    sync(*b);
}
static void QQT_ROUTE_CALL alignmentMove(uintptr_t raw,uintptr_t event,int dt) {
    if(!deferAlignment) {oldMoveFor(raw,event,dt);return;}
    pf<unsigned>(raw,0x3c)=pf<unsigned>(event,4);
    pf<unsigned>(raw,0x38)=pf<unsigned>(event,0);
    pf<int>(raw,0x1c)=1;pf<int>(raw,0x44)=2;
}
static void QQT_ROUTE_CALL retainedTick(uintptr_t raw,int dt) {
    ++nativeSteps;
    auto* b=bindingFor(pf<uintptr_t>(raw,4));if(!b)return;
    if(pf<int>(raw,0x44) && !receiveDuringAlignment) {
#ifdef QQT_TURN_CONTINUOUS_SOURCE
        real_turn::adjustRemoteOnly(raw,dt);
#else
        alignmentStep(raw,dt);
#endif
        return;
    }
    for(unsigned i=b->count;i-- >0;)
        if(f<int>(b->events[i],0xc)) {explicitConsume(*b,i);return;}
    for(unsigned i=0;i<b->count;++i) {
        auto* e=b->events[i];
        if(f<unsigned>(e,4)==pf<unsigned>(raw,0x3c)) continue;
        if(f<unsigned>(e,4)==pf<unsigned>(raw,0x3c)+1 && f<int>(e,8)==1)
            real_turn::receiveTurn(raw,reinterpret_cast<uintptr_t>(e),dt);
        else oldMoveFor(raw,reinterpret_cast<uintptr_t>(e),dt);
        return; // Native keeps its latest baseline node after consumption.
    }
#ifdef QQT_TURN_PLAIN_ADVANCE_OBSERVATION
    real_turn::advanceRemoteOnly(raw,dt);
#else
    advanceFor(raw,dt);
#endif
}
static void startRetained(const char* label) {
    begin(label);nativeSteps=alignmentSteps=0;
    deferAlignment=completeAlignment=receiveDuringAlignment=false;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&retainedTick);
    real_turn::testOldMove=reinterpret_cast<uintptr_t>(&alignmentMove);
#ifdef QQT_TURN_CONTINUOUS_SOURCE
    real_turn::testAdjustMove=reinterpret_cast<uintptr_t>(&alignmentStep);
#endif
}
static Pose drawOnly(Binding& b) {
    int x=f<int>(b.sprite,0x260),y=f<int>(b.sprite,0x264);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(b.sprite),&x,&y);
    return {x,y};
}
static void retainedBaseline() {
    startRetained("retained_same_serial_is_not_a_permanent_unknown");
    enqueue(primary,0,100,100,0);enqueue(secondary,0,120,100,0);
    frameBoth(1000,0);
    auto* t=trackFor(primary);
    need(t && !t->sourceUnknown && t->predicting,"retained baseline disabled autonomous route");
    for(unsigned tick=1;tick<=180;++tick) {
        frameBoth(1000+tick*4,4);
        need(t && !t->sourceUnknown && t->predicting,"retained baseline later disabled autonomy");
        need(primary.count==1 && f<unsigned>(primary.controller,0x3c)==0,
             "presentation consumed/rewrote retained native queue");
        if(tick==60) {
            f<int>(secondary.stats,0xe0)=0^0x1234;
            f<uintptr_t>(game,0x2650)=reinterpret_cast<uintptr_t>(roster2+1);
        }
    }
    need(nativeSteps==362,"native tick was suppressed or invoked more than once");
}
static void recoverAfterUnknown(int error) {
    startRetained("positive_advance_recovers_after_unknown");
    frameBoth(1000,0);
    enqueue(primary,0,100+error,100,0,1);
    frameBoth(1000,0);
    auto* t=trackFor(primary);
    need(t && t->sourceUnknown,"explicit boundary prerequisite missing");
    const Pose p=drawOnly(primary);
    frameBoth(1000,0);
    need(t && !t->sourceUnknown,"positive plain branch did not recover stale Unknown");
    const Pose q=drawOnly(primary);
    need(p.x==q.x && p.y==q.y,"recovery moved visible pose at zero elapsed");
    if(error<=30) need(t && t->predicting && !t->hostChasing,"inclusive deadband did not recover independent route");
    else need(t && t->hostChasing && t->routedChase,"larger recovery error bypassed bounded routed correction");
}
static void normalAlignment() {
    startRetained("normal_receive_alignment_keeps_independent_route");
    frameBoth(1000,0);deferAlignment=true;
    enqueue(primary,1,140,100,0);
    frameBoth(1000,0);
    auto* t=trackFor(primary);
    need(t && t->predicting && !t->nativeAdjusting && !t->sourceUnknown,
         "proven normal receive entering alignment disabled independent route");
    for(unsigned n=1;n<=12;++n) {
        completeAlignment=n==12;
        frameBoth(1000+n*4,4);
        need(t && t->predicting && !t->nativeAdjusting && !t->sourceUnknown,
             "native alignment interrupted independent route inside 30px");
    }
    need(alignmentSteps==12,"native alignment not invoked exactly once per tick");
    need(f<int>(primary.controller,0x44)==0 && f<unsigned>(primary.controller,0x3c)==1,
         "presentation changed native alignment completion or serial");
}
static void alignmentWithoutOwner() {
    startRetained("alignment_without_owner_is_passthrough");
    const auto before=real_turn::localState;
#ifdef QQT_TURN_CONTINUOUS_SOURCE
    real_turn::adjustRemoteOnly(reinterpret_cast<uintptr_t>(primary.controller),4);
#else
    alignmentStep(reinterpret_cast<uintptr_t>(primary.controller),4);
#endif
    need(!std::memcmp(&before,&real_turn::localState,sizeof before),"unowned alignment changed presentation");
    need(alignmentSteps==1,"unowned alignment called native incorrectly");
}
static void newNormalDuringAlignment() {
    startRetained("new_normal_receive_during_existing_alignment");
    frameBoth(1000,0);deferAlignment=true;
    enqueue(primary,1,140,100,0);frameBoth(1000,0);
    auto* t=trackFor(primary);
    receiveDuringAlignment=true;
    enqueue(primary,2,141,100,0);frameBoth(1004,4);
    need(t && t->predicting && !t->sourceUnknown && !t->nativeAdjusting,
         "fresh normal source during alignment revoked autonomy");
    need(f<unsigned>(primary.controller,0x3c)==2 && f<int>(primary.controller,0x44)==2,
         "new normal source was not left to native authority");
}
int main() {
    static_assert(sizeof(void*)==4,"retained route fixture requires x86");
    retainedBaseline();
    for(int error:{0,29,30,31,100}) recoverAfterUnknown(error);
    normalAlignment();newNormalDuringAlignment();alignmentWithoutOwner();
    std::fprintf(stderr,"ROUTE_CONTINUITY checks=%u failures=%u scope=owned_native_branch_tick_draw_no_game\n",checks,failures);
    return failures?44:0;
}
