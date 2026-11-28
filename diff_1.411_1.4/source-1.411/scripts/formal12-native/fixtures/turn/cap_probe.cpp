// D18 independent real-caller, presentation-only correction-cap probe.
// Production four-source r3 composition is included unchanged through the
// previously verified aligned own-queue fixture. No game DLL, external PID,
// network, installed file, native collision engine, or UI is used.
#include "faithful-with-owned-queue-functions.inc"

static double distanceQ(int x,int y) {
    return std::hypot(double(x)/real_turn::Q,double(y)/real_turn::Q);
}
static void divergedIndependentRoute() {
    ownSetup();
    need((reinterpret_cast<uintptr_t>(events)&3)==0,"owned event ABI alignment prerequisite");
    // Legitimate separate directions: the native secondary controller goes
    // left, its independently found local presentation route goes right.
    // Native tick receives each actual elapsed16; no stopped-clock shortcut.
    f<unsigned char>(ctl,0x20)=2;
    step(1000,0);
    for(unsigned n=1;n<=16;++n) step(1000+n*16,16);
    auto* t=ownTrack();
    need(t && t->predicting && !t->resuming && !t->catchingUp && !t->hostChasing,
         "ordinary independent route prerequisite missing");
    if(!t) return;
    need(t->direction==0 && f<unsigned char>(ctl,0x20)==2,
         "native/local route directions not genuinely independent");
    need(distanceQ(t->presentedX-int(f<float>(npc,0x338))*real_turn::Q,
                   t->presentedY-int(f<float>(npc,0x33c))*real_turn::Q)>30,
         "actual presentation must be outside30 before lifecycle transition");
    need(!t->nativeAdjusting && !t->sourceUnknown && f<int>(ctl,0x44)==0,
         "seed must not be warp/44/unknown correction");
}
static void stoppedCorrection() {
    scenario="D18_normal_stop_350_fade";
    divergedIndependentRoute();auto* t=ownTrack();if(!t)return;
    const int nx=int(f<float>(npc,0x338)),ny=int(f<float>(npc,0x33c));
    enqueue(1,nx,ny,2,0,0);step(1256,0);
    need(t->held && t->predicting && !t->moving && !t->resuming && !t->catchingUp &&
         !t->hostChasing && !t->sourceUnknown && !t->nativeAdjusting,
         "normal native same-coordinate stop did not reach unbounded fade branch");
    need(f<unsigned>(ctl,0x3c)==1 && f<int>(ctl,0x1c)==0 && nativeCommits==1,
         "normal stop must be consumed once by original native subpath");
    const int x=t->presentedX,y=t->presentedY;
    const float nativeX=f<float>(npc,0x338),nativeY=f<float>(npc,0x33c);
    const int ox=t->renderOffsetX,oy=t->renderOffsetY;
    step(1272,16);
    const double extra=distanceQ(t->presentedX-x,t->presentedY-y);
    need(nativeX==f<float>(npc,0x338) && nativeY==f<float>(npc,0x33c),
         "stopped native moved, invalidating independent extra-speed oracle");
    need(extra<=100*.016+2.0/real_turn::Q,
         "normal stop presentation correction exceeds100px/s");
    std::printf("STOP,dt=16,beforeQ=%d:%d,afterQ=%d:%d,native=%.6f:%.6f,offsetQ=%d:%d->%d:%d,extra_px=%.9f,extra_pxps=%.9f,held=%u,resuming=%u,catching=%u,host=%u\n",
        x,y,t->presentedX,t->presentedY,double(nativeX),double(nativeY),ox,oy,
        t->renderOffsetX,t->renderOffsetY,extra,extra/.016,unsigned(t->held),
        unsigned(t->resuming),unsigned(t->catchingUp),unsigned(t->hostChasing));
}
static real_turn::Track* failedIndependentRoute() {
    divergedIndependentRoute();auto* t=ownTrack();if(!t)return nullptr;
    routeUnavailable=true;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));
    step(1272,16);
    need(!t->predicting && !t->resuming && !t->catchingUp && !t->hostChasing &&
         !t->sourceUnknown && !t->nativeAdjusting && t->hasPresentation &&
         distanceQ(t->offsetX,t->offsetY)>30 && real_turn::state().pathFailures>0,
         "real finder failure did not establish legacy >30 offset fallback");
    return t;
}
static void legacyDecay(unsigned dt) {
    scenario=dt==16?"D18_finder_failure_205_decay":"D18_finder_failure_251_clear";
    auto* t=failedIndependentRoute();if(!t)return;
    const int ox=t->offsetX,oy=t->offsetY,x=t->presentedX,y=t->presentedY;
    const int baseX=int(f<float>(npc,0x338))*real_turn::Q;
    const int baseY=int(f<float>(npc,0x33c))*real_turn::Q;
    step(1272+dt,int(dt));
    const int nextBaseX=int(f<float>(npc,0x338))*real_turn::Q;
    const int nextBaseY=int(f<float>(npc,0x33c))*real_turn::Q;
    const int ex=t->presentedX-x-(nextBaseX-baseX);
    const int ey=t->presentedY-y-(nextBaseY-baseY);
    const double extra=distanceQ(ex,ey);
    need(!t->predicting && !t->resuming && !t->catchingUp && !t->hostChasing,
         "legacy decay observation changed branch");
    need(ex==t->offsetX-ox && ey==t->offsetY-oy,
         "extra correction must equal exact shown offset change after native integer-base subtraction");
    need(extra<=100*dt*.001+2.0/real_turn::Q,
         "legacy fallback presentation correction exceeds100px/s");
    std::printf("LEGACY,dt=%u,beforeQ=%d:%d,afterQ=%d:%d,native_base_deltaQ=%d:%d,offsetQ=%d:%d->%d:%d,extra_px=%.9f,extra_pxps=%.9f\n",
        dt,x,y,t->presentedX,t->presentedY,nextBaseX-baseX,nextBaseY-baseY,
        ox,oy,t->offsetX,t->offsetY,extra,extra/(dt*.001));
}
static void routeRecovery() {
    scenario="D18_route_recovery_205_then350";
    auto* t=failedIndependentRoute();if(!t)return;
    routeUnavailable=false;
    int ox=t->offsetX,oy=t->offsetY;
    step(1288,16);
    need(t->predicting && !t->resuming && !t->catchingUp && !t->hostChasing &&
         !t->offsetX && !t->offsetY && distanceQ(t->renderOffsetX,t->renderOffsetY)>30,
         "real route recovery did not transfer legacy offset into render offset");
    const double handoff=distanceQ(t->renderOffsetX-ox,t->renderOffsetY-oy);
    need(handoff<=100*.016+2.0/real_turn::Q,
         "route recovery legacy handoff exceeds100px/s correction budget");
    ox=t->renderOffsetX;oy=t->renderOffsetY;
    const int px=t->predictedX,py=t->predictedY;
    const int sx=t->presentedX,sy=t->presentedY;
    step(1304,16);
    const int extraX=t->presentedX-sx-(t->predictedX-px);
    const int extraY=t->presentedY-sy-(t->predictedY-py);
    const double extra=distanceQ(extraX,extraY);
    need(t->predicting && !t->resuming && !t->catchingUp && !t->hostChasing,
         "recovered route unexpectedly entered100px/s corrected branch");
    need(extraX==t->renderOffsetX-ox && extraY==t->renderOffsetY-oy,
         "recovered correction not separated from actual independent local movement");
    need(extra<=100*.016+2.0/real_turn::Q,
         "recovered route render-offset correction exceeds100px/s");
    std::printf("RECOVERY,dt=16,handoff_extra_px=%.9f,handoff_pxps=%.9f,fade_extra_px=%.9f,fade_pxps=%.9f,local_stepQ=%d:%d,flags=%u:%u:%u:%u\n",
        handoff,handoff/.016,extra,extra/.016,t->predictedX-px,t->predictedY-py,
        unsigned(t->predicting),unsigned(t->resuming),unsigned(t->catchingUp),unsigned(t->hostChasing));
}
int main() {
    static_assert(sizeof(void*)==4,"original x86 ABI required");
    static_assert(sizeof(real_turn::State)<=0x10000,"64KiB State budget");
    stoppedCorrection();legacyDecay(16);legacyDecay(251);routeRecovery();
    std::fprintf(stderr,"D18checks=%u failures=%u; scalar native/finder stand-ins, real production presentation callers\n",checks,failures);
    return failures?51:0;
}
