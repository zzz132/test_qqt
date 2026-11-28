// Additional a28 recovery cases. Original Root12 probe remains a separate unchanged executable.
// Real production displayTurn/advancePrediction; own controlled arrays and own finder.
// No native game, real collision engine, external process, network or file IO.
#define main OldAnchorMainNotInvoked
#include "turn_anchor_fixture.h"
#undef main
#include "original-geometry-functions.inc"
#include "frame-chord-cases.inc"

static void ordinaryTransformQ10(int mode,int& x,int& y) {
    const int extent=1600*real_turn::Q;
    if(mode&4) x=extent-x;
    for(int n=0;n<(mode&3);++n) {const int oldX=x;x=extent-y;y=oldX;}
}
static void ordinaryTransformVector(int mode,double& x,double& y) {
    if(mode&4) x=-x;
    for(int n=0;n<(mode&3);++n) {const double oldX=x;x=-y;y=oldX;}
}
static real_turn::Track& ordinaryRoundedSeed(int mode,bool blocked) {
    std::memset(currentWalls,0,sizeof currentWalls);
    int wallX=620*real_turn::Q,wallY=620*real_turn::Q;
    ordinaryTransformQ10(mode,wallX,wallY);
    if(blocked) currentWalls[wallY/(40*real_turn::Q)][wallX/(40*real_turn::Q)]=true;
    int hx=665*real_turn::Q,hy=640*real_turn::Q+real_turn::Q/4;
    int sx=595*real_turn::Q,sy=640*real_turn::Q+real_turn::Q/4;
    ordinaryTransformQ10(mode,hx,hy);ordinaryTransformQ10(mode,sx,sy);
    auto& t=seedCurrent(float(hx)/real_turn::Q,float(hy)/real_turn::Q,
                        sx/real_turn::Q,sy/real_turn::Q,4.0f);
    t.routedChase=0;t.predicting=0;t.hostChasing=t.catchingUp=1;
    t.predictedX=hx;t.predictedY=hy;
    t.renderOffsetX=sx-hx;t.renderOffsetY=sy-hy;
    t.offsetX=t.offsetY=0;
    double vx=-100,vy=0;ordinaryTransformVector(mode,vx,vy);
    t.correctionVx=vx;t.correctionVy=vy;
    t.correctionFractionX=t.correctionFractionY=0;
    t.presentedX=sx;t.presentedY=sy;
    t.predictTick=t.presentedTick=1000;t.hasPresentation=1;
    return t;
}
static void ordinaryRoundedProgress(int mode,bool blocked) {
    scenario=blocked?"C_ordinary_rounded_8way_continued_display":"C_ordinary_open_8way_control";
    auto& t=ordinaryRoundedSeed(mode,blocked);
    const int baseX=int(f<float>(npc,0x338)),baseY=int(f<float>(npc,0x33c));
    int priorQX=t.presentedX,priorQY=t.presentedY;
    int priorX=baseX+real_turn::pixel(priorQX-baseX*real_turn::Q);
    int priorY=baseY+real_turn::pixel(priorQY-baseY*real_turn::Q);
    need(t.hostChasing && t.catchingUp && !t.routedChase && !t.predicting && !t.sourceUnknown,
         "ordinary source state precondition missing");
    need(!real_turn::ordinaryDisplayWithin30Bits(f<uint32_t>(npc,0x338),f<uint32_t>(npc,0x33c),priorQX,priorQY),
         "ordinary source state must be outside original30px deadband");
    need(independentChordOpen(priorQX,priorQY,priorQX,priorQY),
         "initial Q10 presentation must be legal");
    need(independentChordOpen(priorX*real_turn::Q,priorY*real_turn::Q,
                               priorX*real_turn::Q,priorY*real_turn::Q),
         "initial actual integer presentation must be legal");
    unsigned char savedNpc[sizeof npc],savedCtl[sizeof ctl],savedSprite[sizeof sprite];
    std::memcpy(savedNpc,npc,sizeof npc);std::memcpy(savedCtl,ctl,sizeof ctl);
    std::memcpy(savedSprite,sprite,sizeof sprite);
    unsigned frames=0,progressFrames=0,maxFinder=0;bool routedObserved=false;
    const unsigned limit=blocked?64:32;
    while(t.hostChasing && frames<limit) {
        const uint32_t now=1000+60*(frames+1);
        f<uint32_t>(game,0x4b48)=now;
        const unsigned before=currentFinderCalls;
        int x=baseX,y=baseY;
        const bool shown=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y);
        const unsigned calls=currentFinderCalls-before;
        if(calls>maxFinder) maxFinder=calls;
        const int qx=t.presentedX,qy=t.presentedY;
        need(shown,"actual tracked displayTurn not reached");
        need(independentChordOpen(priorQX,priorQY,qx,qy),"Q10 displayed chord crosses closed blocked cell");
        need(independentChordOpen(priorX*real_turn::Q,priorY*real_turn::Q,
                                   x*real_turn::Q,y*real_turn::Q),
             "actual integer displayed chord crosses closed blocked cell");
        need(calls<=64 && real_turn::testLastChaseFinderCalls<=64,
             "display or chase exceeded original64 finder bound");
        if(t.hostChasing)
            need(calls==real_turn::testLastChaseFinderCalls,
                 "live chase finder accounting differs from actual callbacks");
        // The existing handoff may activate the independent route. Record
        // total display callbacks separately; do not relabel them as a chase.
        need(real_turn::testLastChaseFinderCalls<=calls,
             "chase accounting exceeds total actual display callbacks");
        const double travel=std::hypot(double(qx-priorQX)/real_turn::Q,
                                        double(qy-priorQY)/real_turn::Q);
        need(travel<=15.603,"60ms frame exceeded decoded4*40 plus scalar100 bound");
        need(real_turn::localState.pathFailures==0,"valid stable own route became path failure");
        need(!std::memcmp(savedNpc,npc,sizeof npc) && !std::memcmp(savedCtl,ctl,sizeof ctl) &&
             !std::memcmp(savedSprite,sprite,sizeof sprite),"display changed native authority arrays");
        if(qx!=priorQX || qy!=priorQY) ++progressFrames;
        routedObserved=routedObserved || t.routedChase;
        if(!blocked) need(!t.routedChase,"open control unnecessarily entered routed chase");
        int duplicateX=baseX,duplicateY=baseY;
        const unsigned beforeDuplicate=currentFinderCalls;
        const bool duplicateShown=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&duplicateX,&duplicateY);
        need(duplicateShown && duplicateX==x && duplicateY==y &&
             t.presentedX==qx && t.presentedY==qy,
             "same-tick duplicate draw advanced presentation again");
        if(t.hostChasing)
            need(currentFinderCalls==beforeDuplicate,"zero-dt live chase called finder again");
        std::printf("C_ORDINARY_R3,mode=%d,blocked=%u,frame=%u,from_q=%d:%d,to_q=%d:%d,from_px=%d:%d,to_px=%d:%d,calls=%u,chase_after=%u,routed_after=%u\n",
                    mode,unsigned(blocked),frames,priorQX,priorQY,qx,qy,priorX,priorY,x,y,calls,
                    unsigned(t.hostChasing),unsigned(t.routedChase));
        priorQX=qx;priorQY=qy;priorX=x;priorY=y;++frames;
    }
    need(!t.hostChasing,"valid route did not finish within bounded displayed frames");
    need(progressFrames>1,"legal prefix did not continue on a later displayed frame");
    if(blocked) need(routedObserved,"rounded blocked control never reached the existing routed recovery");
    need(std::hypot(double(t.presentedX)/real_turn::Q-f<float>(npc,0x338),
                    double(t.presentedY)/real_turn::Q-f<float>(npc,0x33c))<=1.001,
         "final pose did not use original one-pixel host handoff");
    std::printf("C_ORDINARY_R3_SUMMARY,mode=%d,blocked=%u,frames=%u,progress_frames=%u,max_finder=%u,arrived=%u\n",
                mode,unsigned(blocked),frames,progressFrames,maxFinder,unsigned(!t.hostChasing));
}
int main() {
    static_assert(sizeof(void*)==4,"real fixture ABI must remain x86");
    static_assert(sizeof(real_turn::State)<=0x10000,"State budget must remain64KiB");
    for(int mode=0;mode<8;++mode) ordinaryRoundedProgress(mode,true);
    for(int mode=0;mode<8;++mode) ordinaryRoundedProgress(mode,false);
    std::fprintf(stderr,"M03_ORDINARY_R3_PROGRESS checks=%u failures=%u; owned production path only, NOT native gameplay\n",
                 checks,failures);
    return failures?48:0;
}
