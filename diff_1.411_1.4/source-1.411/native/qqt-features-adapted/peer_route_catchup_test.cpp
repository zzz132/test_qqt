#define main SupersededHostAnchorOraclesNotInvoked
#include "turn_anchor_fixture.h"
#undef main
static real_turn::Track* currentTrack() {
    for(auto& t:real_turn::localState.tracks)
        if(t.entity==reinterpret_cast<uintptr_t>(npc))return &t;
    return nullptr;
}
static double error(const real_turn::Track& t) {
    return std::hypot(double(t.presentedX)/real_turn::Q-f<float>(npc,0x338),
                      double(t.presentedY)/real_turn::Q-f<float>(npc,0x33c));
}
static void test(unsigned cadence,unsigned kind) {
    char name[100];std::snprintf(name,sizeof name,"C16_actual_distance_%ums_kind%u",cadence,kind);scenario=name;
    const int x=kind==2?627:620,y=kind==2?633:620;
    const unsigned initialMs=kind==0?500:kind==1?704:464;
    setup(float(x),float(y));f<float>(player,0x338)=1500;f<float>(player,0x33c)=float(y);
    frame(1000,0);enqueue(1,x,y,kind==1?1:2);frame(1000,0);
    unsigned now=1000;
    while(now<1000+initialMs) {
        const unsigned dt=(1000+initialMs-now)<16?(1000+initialMs-now):16;
        now+=dt;frame(now,int(dt));
    }
    auto* t=currentTrack();need(t!=nullptr,"missing actual track");if(!t)return;
    const double initialError=error(*t);
    need(initialError>30 && initialError<=160,"initial actual distance is not within the agreed finite radius");
    const int hx=int(std::lround(f<float>(npc,0x338))),hy=int(std::lround(f<float>(npc,0x33c)));
    need(std::hypot(hx-f<float>(npc,0x338),hy-f<float>(npc,0x33c))<1.1,"trigger introduced a native teleport");
    const int oldX=t->presentedX,oldY=t->presentedY;
    // Force a conflicting future finder target. A true>30 chase may temporarily
    // follow the host; replacing an offset with zero is not the arrival oracle.
    f<float>(player,0x338)=100;f<float>(player,0x33c)=float(hy);
    enqueue(2,hx,hy,0);frame(now,0);
    need(nativeCommits==2 && !f<int>(ctl,0x44),"not two ordinary small committed native events");
    need(t->hostChasing && !t->resuming,"ordinary correction did not use its separate host phase");
    need(t->presentedX==oldX && t->presentedY==oldY,"same-clock trigger snapped the visible pose");
    const unsigned start=now;
    unsigned nextPacket=64,releasedAt=0;double minimum=error(*t),peak=0;
    for(unsigned elapsed=0;elapsed<2000;) {
        const unsigned dt=(2000-elapsed)<cadence?2000-elapsed:cadence;
        const int px=t->presentedX,py=t->presentedY;
        const int nx=int(f<float>(npc,0x338)*real_turn::Q),ny=int(f<float>(npc,0x33c)*real_turn::Q);
        elapsed+=dt;now=start+elapsed;frame(now,int(dt));
        const int ndx=int(f<float>(npc,0x338)*real_turn::Q)-nx,ndy=int(f<float>(npc,0x33c)*real_turn::Q)-ny;
        const double applied=std::hypot(double(t->presentedX-px-ndx),double(t->presentedY-py-ndy));
        const double speed=applied*1000/(real_turn::Q*dt);if(speed>peak)peak=speed;
        need(applied<=100.0*real_turn::Q*dt/1000+3,"real draw correction exceeded100px/s plus3Q quantization");
        double actual=error(*t);if(actual<minimum)minimum=actual;
        if(!t->hostChasing) {
            releasedAt=elapsed;
            need(actual<=1.5,"host phase ended without actual pixel-close host arrival");
            need(t->predicting,"available independent finder was not restored");
            break;
        }
        if(elapsed>=nextPacket) {
            const int stableX=int(std::lround(hx+0.16*elapsed));
            need(std::abs(stableX-f<float>(npc,0x338))<1.1,"independent absolute host clock jumped");
            const int beforeX=t->presentedX,beforeY=t->presentedY;
            const double vx=t->correctionVx,vy=t->correctionVy;
            enqueue(f<unsigned>(ctl,0x3c)+1,stableX,hy,0);frame(now,0);
            need(t->presentedX==beforeX && t->presentedY==beforeY,"normal native commit caused a same-clock visible jump");
            need(t->correctionVx==vx && t->correctionVy==vy,"normal native commit reset correction velocity");
            // The normal-packet callback is a second real display at this
            // same clock. It can complete pixel-close handoff even though
            // the earlier display above was still chasing. Observe both.
            actual=error(*t);if(actual<minimum)minimum=actual;
            if(!t->hostChasing) {
                releasedAt=elapsed;
                need(actual<=1.5,"host phase ended without actual pixel-close host arrival");
                need(t->predicting,"available independent finder was not restored");
                break;
            }
            nextPacket+=64;
        }
    }
    need(releasedAt!=0 && releasedAt<=2000,"finite <=160px actual chase did not arrive and release within2s");
    std::printf("C16distance,cadence=%u,kind=%u,initial=%.6f,min=%.6f,released_ms=%u,peak_quantized_px_s=%.6f\n",
                cadence,kind,initialError,minimum,releasedAt,peak);
}
int main() {
    static_assert(sizeof(void*)==4,"Win32 scalar contract");
    for(unsigned cadence:{1u,8u,16u,33u,50u,100u})
        for(unsigned kind=0;kind<3;++kind)test(cadence,kind);
    std::fprintf(stderr,"C16distance_checks=%u failures=%u\n",checks,failures);
    return failures?39:0;
}
