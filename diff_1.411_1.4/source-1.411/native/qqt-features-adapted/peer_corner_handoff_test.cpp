// Actual turn tick/draw entry points with owned native stand-ins. This is
// not a game test. The correction consumer changes only its own fixture.
#define QQT_SOURCE_BOUNDARY_MAIN EarlierSourceBoundaryCasesNotInvoked
#include "peer_route_source_boundary_test.cpp"
#undef QQT_SOURCE_BOUNDARY_MAIN

static int correctionShiftX,correctionShiftY;
static bool finishNativeCorrection;
static unsigned plainAdvanceMode;

static void QQT_ROUTE_CALL plainAdvanceConsumer(uintptr_t raw,int elapsed) {
    if(plainAdvanceMode==4) {
        plainAdvanceMode=0;
        real_turn::tickRemote(raw,0);
        plainAdvanceMode=4;
    }
    if(plainAdvanceMode==3) primary.setNative44After=true;
#ifdef QQT_TURN_PLAIN_ADVANCE_OBSERVATION
    real_turn::advanceRemoteOnly(raw,elapsed);
    if(plainAdvanceMode==1) real_turn::advanceRemoteOnly(raw,elapsed);
    if(plainAdvanceMode==2) pf<unsigned>(raw,0x3c)++;
#else
    advanceFor(raw,elapsed);
    if(plainAdvanceMode==1) advanceFor(raw,elapsed);
    if(plainAdvanceMode==2) pf<unsigned>(raw,0x3c)++;
#endif
}

static void QQT_ROUTE_CALL correctionConsumer(uintptr_t raw,int elapsed) {
    Binding* b=bindingFor(pf<uintptr_t>(raw,4));
    if(!b) return;
    if(pf<int>(raw,0x44)) {
        f<float>(b->entity,0x338)+=static_cast<float>(correctionShiftX);
        f<float>(b->entity,0x33c)+=static_cast<float>(correctionShiftY);
        if(finishNativeCorrection) pf<int>(raw,0x44)=0;
        sync(*b);return;
    }
    tickBinding(*b,elapsed);
}

static Pose drawPrimary() {
    int x=f<int>(primary.sprite,0x260),y=f<int>(primary.sprite,0x264);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(primary.sprite),&x,&y);
    return {x,y};
}

static void correctionRebase(bool clearAfter,unsigned delta) {
    begin(clearAfter?"fallback_native44_cleared_before_return":"fallback_native44_remains_set");
    frameBoth(1000,0);
    // A real source boundary creates the retained fallback, rather than a
    // hand-filled expected implementation state.
    enqueue(primary,1,200,100,0,1);
    frameBoth(1000,0);
    auto* t=trackFor(primary);
    need(t && t->sourceUnknown && t->catchingUp && !t->predicting,
         "explicit source did not create a conservative fallback");
    const Pose before=drawPrimary();
    const float nativeBefore=f<float>(primary.entity,0x338);
    correctionShiftX=16;correctionShiftY=0;finishNativeCorrection=clearAfter;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&correctionConsumer);
    f<int>(primary.controller,0x44)=1;
    f<uint32_t>(game,0x4b48)=1000+delta;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(primary.controller),static_cast<int>(delta));
    const Pose after=drawPrimary();
    const double distance=std::hypot(double(after.x-before.x),double(after.y-before.y));
    need(distance<=double(delta)*.1+1.0,
         "native correction jumped through the previously retained fallback offset");
    need(t->nativeAdjusting && !t->predicting && !t->hostChasing,
         "native correction enabled an independent route");
    need(f<float>(primary.entity,0x338)==nativeBefore+16,
         "presentation changed the native correction destination");
    need(f<int>(primary.controller,0x44)==(clearAfter?0:1),
         "presentation rewrote native correction state");
    const Pose again=drawPrimary();
    need(again.x==after.x && again.y==after.y,"duplicate draw consumed correction twice");
}

static void plainNativeWalking(unsigned mode) {
    begin(mode?"unproved_advance_must_not_credit":"unknown_plain_native_walking_keeps_speed");
    frameBoth(1000,0);
    enqueue(primary,1,200,100,0,1);
    frameBoth(1000,0);
    auto* t=trackFor(primary);
    need(t && t->sourceUnknown && t->catchingUp,"plain walking prerequisite missing");
    const int beforeX=t->presentedX,beforeY=t->presentedY;
    const float nativeBefore=f<float>(primary.entity,0x338);
    plainAdvanceMode=mode;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&plainAdvanceConsumer);
    f<uint32_t>(game,0x4b48)=1016;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(primary.controller),16);
    drawPrimary();
    const double visibleMove=std::hypot(double(t->presentedX-beforeX),double(t->presentedY-beforeY))/real_turn::Q;
    const double nativeMove=f<float>(primary.entity,0x338)-nativeBefore;
    if(!mode) {
        need(visibleMove>=nativeMove-1.0/real_turn::Q,
             "Unknown fallback erased witnessed native walking and capped all motion at correction speed");
        need(visibleMove<=nativeMove+1.6+1.0/real_turn::Q,"native walking bypassed correction speed limit");
        need(!t->sourceUnknown && t->hostChasing && t->routedChase,
             "positive no-commit branch did not recover through bounded >30px catch-up");
    } else {
        need(visibleMove<=1.6+1.0/real_turn::Q,
             "invalid advance witness was used as native movement credit");
    }
    if(mode) need(t->sourceUnknown && !t->predicting && !t->hostChasing,
         "invalid plain advance was promoted to a continuous native source");
    need(nativeMove>2.5,"plain native consumer did not run");
}

static void plainAdvanceWithoutOwner() {
    begin("plain_advance_without_owner_is_passthrough");
    const auto before=real_turn::localState;
    const float x=f<float>(primary.entity,0x338);
#ifdef QQT_TURN_PLAIN_ADVANCE_OBSERVATION
    real_turn::advanceRemoteOnly(reinterpret_cast<uintptr_t>(primary.controller),16);
#else
    advanceFor(reinterpret_cast<uintptr_t>(primary.controller),16);
#endif
    need(!std::memcmp(&before,&real_turn::localState,sizeof before),
         "an unowned plain advance mutated presentation state");
    need(std::abs(double(f<float>(primary.entity,0x338)-x)-2.56)<.001,
         "unowned native advance was suppressed or called more than once");
}

int main() {
    static_assert(sizeof(void*)==4,"owned corner fixture requires x86");
    for(bool clear:{false,true}) for(unsigned dt:{0u,1u,4u,16u}) correctionRebase(clear,dt);
    for(unsigned mode:{0u,1u,2u,3u,4u}) plainNativeWalking(mode);
    plainAdvanceWithoutOwner();
    std::fprintf(stderr,"CORNER_HANDOFF checks=%u failures=%u scope=owned_native44_plain_advance_tick_draw_no_game\n",checks,failures);
    return failures?43:0;
}
