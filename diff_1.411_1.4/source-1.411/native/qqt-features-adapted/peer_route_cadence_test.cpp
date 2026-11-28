#define main EarlierHostAnchorOraclesNotInvoked
#include "turn_anchor_fixture.h"
#undef main
#include <algorithm>
#include <chrono>

static double correctionX(const real_turn::Track& t) {
    return double(t.renderOffsetX)/real_turn::Q+t.correctionFractionX;
}
static double correctionY(const real_turn::Track& t) {
    return double(t.renderOffsetY)/real_turn::Q+t.correctionFractionY;
}
static real_turn::Track* current() {
    for(auto& t:real_turn::localState.tracks)
        if(t.entity==reinterpret_cast<uintptr_t>(npc)) return &t;
    return nullptr;
}
static void cadence(double x,double y,unsigned dt) {
    scenario="finite_distance_ordinary_cadence";
    real_turn::Track t={};
    t.renderOffsetX=static_cast<int>(x*real_turn::Q);
    t.renderOffsetY=static_cast<int>(y*real_turn::Q);
    real_turn::beginOrdinaryCorrection(t,900);
    unsigned elapsed=0;double maximumSpeed=0,maximumAcceleration=0;
    while(t.catchingUp && elapsed<2050) {
        const double beforeX=correctionX(t),beforeY=correctionY(t);
        const double vx=t.correctionVx,vy=t.correctionVy;
        real_turn::resumeFade(t,dt);elapsed+=dt;
        const double applied=std::hypot(correctionX(t)-beforeX,correctionY(t)-beforeY);
        const double speed=std::hypot(t.correctionVx,t.correctionVy);
        const double acceleration=std::hypot(t.correctionVx-vx,t.correctionVy-vy)/(dt*0.001);
        maximumSpeed=std::max(maximumSpeed,speed);
        maximumAcceleration=std::max(maximumAcceleration,acceleration);
        need(speed<=100.000001,"ordinary Euclidean velocity exceeded100px/s");
        need(acceleration<=500.000001,"ordinary vector acceleration exceeded500px/s^2");
        need(applied<=100*dt*0.001+1.0/real_turn::Q,"ordinary applied motion exceeded velocity bound");
        need(t.correctionStarted==900,"draw restarted correction time");
    }
    need(!t.catchingUp && elapsed<=2000,"stationary Euclidean error<=160 did not settle within2s");
    need(!t.renderOffsetX && !t.renderOffsetY && !t.correctionVx && !t.correctionVy &&
         !t.correctionFractionX && !t.correctionFractionY,"arrival retained a residual or velocity");
    std::printf("CADENCE x=%.6f y=%.6f dt=%u settled_ms=%u peak_px_s=%.9f peak_px_s2=%.9f\n",
                x,y,dt,elapsed,maximumSpeed,maximumAcceleration);
}
static void finiteCadences() {
    for(unsigned dt:{1u,8u,16u,33u}) {
        for(double d:{31.0,60.0,100.0,159.0,160.0}) {
            cadence(d,0,dt);cadence(-d,0,dt);cadence(0,d,dt);cadence(0,-d,dt);
        }
        // Euclidean160, rather than allowing160 on both independent axes.
        cadence(96,128,dt);cadence(-96,128,dt);cadence(96,-128,dt);
    }
    scenario="dt_limit_and_fractional_acceleration";
    real_turn::Track t={};t.renderOffsetX=160*real_turn::Q;
    real_turn::beginOrdinaryCorrection(t,123);
    const auto before=t;real_turn::resumeFade(t,101);
    need(!std::memcmp(&t,&before,sizeof t),"dt>100 performed unbounded catch-up work");
    real_turn::resumeFade(t,1);
    need(t.correctionVx>0 && t.correctionVx<=0.500001,"1ms acceleration was truncated or exceeded bound");
    need(correctionX(t)<160,"1ms fractional integration made no progress");
    const double v=t.correctionVx;
    real_turn::beginOrdinaryCorrection(t,456);
    need(t.correctionStarted==123 && t.correctionVx==v,"later sample restarted time or velocity");
}
static void reverseRetarget() {
    scenario="continuous_reverse_retarget_preserves_vector_velocity";
    real_turn::Track t={};t.renderOffsetX=160*real_turn::Q;
    real_turn::beginOrdinaryCorrection(t,1000);
    for(unsigned i=0;i<20;++i) real_turn::resumeFade(t,8);
    double vx=t.correctionVx,vy=t.correctionVy;
    t.renderOffsetX=-60*real_turn::Q;t.renderOffsetY=80*real_turn::Q;
    real_turn::beginOrdinaryCorrection(t,1160);
    need(t.correctionVx==vx && t.correctionVy==vy && t.correctionStarted==1000,
         "reverse target reset velocity or the original time");
    for(unsigned now=0;now<2400 && t.catchingUp;++now) {
        const double x=correctionX(t),y=correctionY(t);
        vx=t.correctionVx;vy=t.correctionVy;
        real_turn::resumeFade(t,1);
        need(std::hypot(t.correctionVx,t.correctionVy)<=100.000001,"reverse exceeded vector speed");
        need(std::hypot(t.correctionVx-vx,t.correctionVy-vy)<=0.500001,"reverse skipped bounded deceleration");
        need(std::hypot(correctionX(t)-x,correctionY(t)-y)<=0.101,"reverse jumped visible correction");
    }
    need(!t.catchingUp,"finite reverse target never converged");
}
static void realCommittedCadence(unsigned dt) {
    scenario="actual_receive_draw_small_commits_then_low_speed_catchup";
    setup(500,500);f<float>(player,0x338)=1500;f<float>(player,0x33c)=500;
    frame(1000,0);enqueue(1,500,500,1);frame(1000,0);
    unsigned now=1000;
    for(unsigned elapsed=dt;elapsed<700;elapsed+=dt) {now+=dt;frame(now,dt);}
    // Both events use the production receive/commit path with<=1px native
    // delta. Display error came from earlier divergent motion, not a warp.
    const int hostX=static_cast<int>(f<float>(npc,0x338));
    const int hostY=static_cast<int>(f<float>(npc,0x33c));
    enqueue(2,hostX,hostY,0);frame(now,0);
    auto* t=current();need(t!=nullptr,"actual draw track missing");if(!t)return;
    need(nativeCommits==2 && nativeOld==0 && f<int>(ctl,0x44)==0,"ordinary trigger bypassed real native commits");
    need(t->catchingUp && !t->resuming,"actual ordinary trigger used the wrong mode");
    const uint32_t began=t->correctionStarted;
    int oldX=t->presentedX,oldY=t->presentedY;
    const unsigned trigger=now;
    unsigned serial=2,settled=0;
    double peakApplied=0;
    double oldNativeX=f<float>(npc,0x338),oldNativeY=f<float>(npc,0x33c);
    const double initialError=std::hypot(double(t->presentedX)/real_turn::Q-oldNativeX,
                                         double(t->presentedY)/real_turn::Q-oldNativeY);
    need(initialError>30 && initialError<=160,"actual vector outside Euclidean30..160 test contract");
    for(unsigned elapsed=dt;elapsed<=2200;elapsed+=dt) {
        now+=dt;frame(now,dt);
        // During ordinary host chase subtract the actual continuous native
        // base, not a guessed independent finder direction.
        const double nativeX=f<float>(npc,0x338),nativeY=f<float>(npc,0x33c);
        const double ax=double(t->presentedX-oldX)/real_turn::Q-(nativeX-oldNativeX);
        const double ay=double(t->presentedY-oldY)/real_turn::Q-(nativeY-oldNativeY);
        oldNativeX=nativeX;oldNativeY=nativeY;
        peakApplied=std::max(peakApplied,std::hypot(ax,ay)/(dt*0.001));
        need(std::hypot(ax,ay)<=100*dt*0.001+2.0/real_turn::Q,"actual draw correction exceeded100px/s");
        need(std::hypot(t->correctionVx,t->correctionVy)<=100.000001,"actual draw velocity exceeded100px/s");
        oldX=t->presentedX;oldY=t->presentedY;
        if(t->hostChasing && elapsed%(dt*4)==0) {
            const double vx=t->correctionVx,vy=t->correctionVy;
            const int priorX=t->presentedX,priorY=t->presentedY;
            const int x=static_cast<int>(std::lround(hostX+0.16*(now-trigger)));
            enqueue(++serial,x,hostY,0);
            frame(now,0);
            need(t->correctionVx==vx && t->correctionVy==vy,"actual later native sample restarted velocity");
            need(t->presentedX==priorX && t->presentedY==priorY,"actual later native sample jumped pose");
            need(t->correctionStarted==began,"actual later native sample restarted time");
            oldNativeX=f<float>(npc,0x338);oldNativeY=f<float>(npc,0x33c);
        }
        if(!t->hostChasing) {
            settled=elapsed;
            need(std::hypot(double(t->presentedX)/real_turn::Q-f<float>(npc,0x338),
                            double(t->presentedY)/real_turn::Q-f<float>(npc,0x33c))<=1.01,
                 "host chase exited before actual world error reached one display pixel");
            break;
        }
    }
    need(settled && settled<=2000,"actual stable ordinary error did not settle within2s");
    need(t->predicting && !t->resuming,"ordinary completion blocked independent route");
    std::printf("ACTUAL dt=%u initial_error_px=%.9f handoff_ms=%u peak_applied_px_s=%.9f native_commits=%u old=%u sizeof_track=%zu sizeof_state=%zu\n",
                dt,initialError,settled,peakApplied,nativeCommits,nativeOld,sizeof(real_turn::Track),sizeof(real_turn::State));
}
static void workload() {
    scenario="bounded_many_track_cold_hot_workload";
    static real_turn::Track tracks[256];
    const auto begin=std::chrono::steady_clock::now();
    for(auto& t:tracks) {t={};t.renderOffsetX=96*real_turn::Q;t.renderOffsetY=128*real_turn::Q;real_turn::beginOrdinaryCorrection(t,1000);real_turn::resumeFade(t,100);}
    const auto cold=std::chrono::steady_clock::now();
    for(unsigned frameIndex=0;frameIndex<64;++frameIndex)
        for(auto& t:tracks) if(t.catchingUp) real_turn::resumeFade(t,16);
    const auto hot=std::chrono::steady_clock::now();
    std::printf("WORKLOAD tracks=256 cold_dt=100 cold_ms=%.6f hot_frames=64 hot_dt=16 hot_ms=%.6f max_substeps_per_call=100\n",
                std::chrono::duration<double,std::milli>(cold-begin).count(),
                std::chrono::duration<double,std::milli>(hot-cold).count());
    need(sizeof(real_turn::State)<=0x10000,"internal fixed State capacity exceeded64KiB");
}
int main() {
    static_assert(sizeof(void*)==4,"x86 scalar ABI fixture");
    finiteCadences();reverseRetarget();
    for(unsigned dt:{1u,8u,16u,33u}) realCommittedCadence(dt);
    workload();
    std::fprintf(stderr,"cadence_checks=%u failures=%u\n",checks,failures);
    return failures?25:0;
}
