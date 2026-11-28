#define main OriginalAuthorHeadingOraclesNotInvoked
#include "turn_anchor_fixture.h"
#undef main

template<class T> static auto catchState(const T& t,int) -> decltype(t.catchingUp) {return t.catchingUp;}
template<class T> static unsigned char catchState(const T&,long) {return 0;}
static real_turn::Track* ownTrack() {
    for(auto& t:real_turn::localState.tracks) if(t.entity==reinterpret_cast<uintptr_t>(npc)) return &t;
    return nullptr;
}
static void beginEast(const char* label) {
    scenario=label;setup(100,100);
    f<float>(player,0x338)=1500;f<float>(player,0x33c)=100;
    frame(1000,0);need(ownTrack()!=nullptr,"missing initial independent track");
}
static void inclusiveRoute(int delta,unsigned char hostDirection) {
    char label[80];std::snprintf(label,sizeof label,"C16_independent_delta%d_heading%u",delta,unsigned(hostDirection));
    beginEast(label);
    const unsigned calls=nativeCommits;
    enqueue(1,100+delta,100,hostDirection);frame(1000,0);
    auto* t=ownTrack();if(!t) return;
    need(nativeCommits==calls+1,"real receive did not commit once");
    need(!catchState(*t,0),"inclusive deadband started correction");
    const unsigned before=real_turn::localState.corrected;
    for(unsigned now=1016;now<=1256;now+=16) {
        const Pose p=frame(now);
        need(p.y==100,"future draw consumed conflicting host turn");
        need(t->direction==0,"host heading replaced local finder direction");
        need(!t->turnSegment && t->turnCount==0,"host route observation survived as active route");
    }
    need(real_turn::localState.corrected==before,"ordinary deadband unexpectedly rebound route");
    need(real_turn::pixel(t->predictedX)>130,"independent route did not cross host turn point");
}
static void catchupVector(int dx,int dy) {
    char label[80];std::snprintf(label,sizeof label,"C16_catchup_%d_%d",dx,dy);
    beginEast(label);
    enqueue(1,100+dx,100+dy,0);const Pose first=frame(1000,0);
    auto* t=ownTrack();if(!t)return;
    need(first.x==100 && first.y==100,"trigger frame snapped rather than keeping the drawn pose");
    need(catchState(*t,0)!=0 && !t->resuming,"ordinary >30 did not use independent catch-up state");
    need(t->resumeVx==0 && t->resumeVy==0,"first catch-up did not accelerate from zero");
    int oldVisibleX=t->presentedX,oldVisibleY=t->presentedY;
    int vx=t->resumeVx,vy=t->resumeVy;
    bool sawSpeed=false,finished=false;
    for(unsigned now=1016;now<=3000;now+=16) {
        frame(now);const int currentX=t->presentedX,currentY=t->presentedY;
        // The local open route is east at the original160px/s. Subtract that
        // nominal production route step to observe only the applied correction.
        const int nominal=static_cast<int>(4.0f*16.0f*0.04f*real_turn::Q);
        const long long ax=currentX-oldVisibleX-nominal,ay=currentY-oldVisibleY;
        need(ax*ax+ay*ay<=static_cast<long long>(256*16+2)*(256*16+2),
             "actual applied correction exceeded250px/s vector bound");
        need(t->resumeVx*t->resumeVx+t->resumeVy*t->resumeVy<=256*256,"stored correction velocity exceeded Euclidean cap");
        if(now==1016) need(std::abs(t->resumeVx)<=128 && std::abs(t->resumeVy)<=128,
                           "first applied frame skipped acceleration bound");
        if(std::abs(t->resumeVx)+std::abs(t->resumeVy)>0)sawSpeed=true;
        if(now==1064 || now==1128) {
            const int priorVx=t->resumeVx,priorVy=t->resumeVy;
            const int priorX=t->presentedX,priorY=t->presentedY;
            enqueue(f<unsigned>(ctl,0x3c)+1,static_cast<int>(f<float>(npc,0x338)),
                    static_cast<int>(f<float>(npc,0x33c)),0);
            frame(now,0);
            need(t->resumeVx==priorVx && t->resumeVy==priorVy,"same-clock later sample restarted catch-up velocity");
            need(t->presentedX==priorX && t->presentedY==priorY,"same-clock later sample shifted visible pose");
        }
        vx=t->resumeVx;vy=t->resumeVy;(void)vx;(void)vy;
        oldVisibleX=t->presentedX;oldVisibleY=t->presentedY;
        if(!catchState(*t,0)) {
            need(t->renderOffsetX==0 && t->renderOffsetY==0,"catch-up exited before residual reached zero");
            finished=true;break;
        }
    }
    need(sawSpeed,"no actual accelerated correction was observed");
    need(finished,"finite ordinary error did not converge and release catch-up");
}
static void failureRecovery() {
    beginEast("C16_catchup_finder_loss_recovery");
    enqueue(1,131,100,0);frame(1000,0);frame(1016);frame(1032);
    auto* t=ownTrack();if(!t)return;
    routeUnavailable=true;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));
    Pose last=frame(1048);
    need(!t->predicting && catchState(*t,0),"finder loss did not keep owned catch-up fallback");
    for(unsigned now=1064;now<=1096;now+=16) {
        Pose current=frame(now);
        need(std::hypot(current.x-last.x,current.y-last.y)<=8,"finder-loss fallback jumped");
        last=current;
    }
    const int beforeX=t->presentedX,beforeY=t->presentedY;
    const int beforeVx=t->resumeVx,beforeVy=t->resumeVy;
    // Current host receives another normal point while the finder is absent.
    enqueue(2,static_cast<int>(f<float>(npc,0x338))+12,static_cast<int>(f<float>(npc,0x33c)),0);
    frame(1096,0);
    need(t->presentedX==beforeX && t->presentedY==beforeY,"fallback new sample lost the previous native-relative pose");
    need(t->resumeVx==beforeVx && t->resumeVy==beforeVy,"fallback later sample reset acceleration");
    routeUnavailable=false;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));
    last={real_turn::pixel(t->presentedX),real_turn::pixel(t->presentedY)};
    for(unsigned now=1112;now<=1192;now+=16) {
        Pose current=frame(now);
        need(std::hypot(current.x-last.x,current.y-last.y)<=8,"route recovery snapped presentation");
        last=current;
    }
    need(t->predicting,"ordinary catch-up latch prevented route recovery");
}
static void isolated() {
    for(unsigned which=0;which<2;++which) {
        beginEast(which?"C16_practice_excluded":"C16_host_excluded");
        if(which)real_turn::testPractice=1;else real_turn::testHost=1;
        enqueue(1,131,100,1);frame(1000,0);
        int x=123,y=456;need(!real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y),"ineligible host/practice entered presenter");
        need(x==123 && y==456,"ineligible presenter changed draw coordinates");
        need(nativeCommits==1,"exclusion changed original native consumer");
    }
}
int main(int argc,char** argv) {
    static_assert(sizeof(void*)==4,"actual component fixture requires x86");
    if(argc!=2)return 99;
    if(!std::strcmp(argv[1],"route")) {
        for(int d:{29,30})for(unsigned char h:{static_cast<unsigned char>(1),static_cast<unsigned char>(2),static_cast<unsigned char>(3)})inclusiveRoute(d,h);
    } else if(!std::strcmp(argv[1],"catch")) {
        catchupVector(31,0);catchupVector(-31,0);catchupVector(0,31);catchupVector(0,-31);catchupVector(24,24);
    } else if(!std::strcmp(argv[1],"recovery")) {failureRecovery();isolated();}
    else return 99;
    std::fprintf(stderr,"C16checks=%u failures=%u\n",checks,failures);
    return failures?23:0;
}
