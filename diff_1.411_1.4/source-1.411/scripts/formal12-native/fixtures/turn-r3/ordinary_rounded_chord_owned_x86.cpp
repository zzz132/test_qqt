// D independent test-only observer for the ordinary (non-routed) production path.
// Self-owned arrays/net-free fixture only; no game, external PID, file or UI inputs.
// The production source and all original tests remain unchanged. NOT_RUN by D.
#define main OldAnchorMainNotInvoked
#include "turn_anchor_fixture.h"
#undef main
#include "original-geometry-functions.inc"
#include "frame-chord-cases.inc"

int main() {
    static_assert(sizeof(void*)==4,"real fixture ABI must remain x86");
    static_assert(sizeof(real_turn::State)<=0x10000,"State budget must remain 64KiB");
    scenario="D_ordinary_host_chase_rounded_closed_boundary";
    std::memset(currentWalls,0,sizeof currentWalls);
    currentWalls[15][15]=true;
    auto& t=seedCurrent(665.0f,640.25f,595,640,4.0f);
    // An already-active, legitimate >30px ordinary correction; no receive,
    // auth, source-classification or native tick condition is bypassed here.
    // seedCurrent is the author's own geometry fixture; switch only its
    // geometry test's forced routed flag back to ordinary host chase.
    t.routedChase=0;t.predicting=0;t.hostChasing=t.catchingUp=1;
    t.predictedX=665*real_turn::Q;t.predictedY=640*real_turn::Q+real_turn::Q/4;
    t.renderOffsetX=-70*real_turn::Q;t.renderOffsetY=0;
    t.offsetX=t.offsetY=0;t.correctionVx=-100;t.correctionVy=0;
    t.correctionFractionX=t.correctionFractionY=0;
    t.presentedX=595*real_turn::Q;t.presentedY=640*real_turn::Q+real_turn::Q/4;
    t.predictTick=t.presentedTick=1000;t.hasPresentation=1;
    const int qx0=t.presentedX,qy0=t.presentedY;
    const int baseX=int(f<float>(npc,0x338)),baseY=int(f<float>(npc,0x33c));
    const int x0=baseX+real_turn::pixel(qx0-baseX*real_turn::Q);
    const int y0=baseY+real_turn::pixel(qy0-baseY*real_turn::Q);
    const unsigned beforeCalls=currentFinderCalls;
    need(t.hostChasing && t.catchingUp && !t.routedChase && !t.predicting && !t.sourceUnknown,
         "ordinary >30px production state precondition not established");
    need(qx0==595*real_turn::Q && qy0==640*real_turn::Q+real_turn::Q/4 && x0==595 && y0==640,
         "native-base signed rounding precondition differs");
    need(!real_turn::ordinaryDisplayWithin30Bits(f<uint32_t>(npc,0x338),f<uint32_t>(npc,0x33c),qx0,qy0),
         "chosen correction must be strictly outside original30px ball");
    need(independentChordOpen(qx0,qy0,601*real_turn::Q,qy0),
         "Q10 control must be clear of the closed blocked rectangle");
    need(!independentChordOpen(x0*real_turn::Q,y0*real_turn::Q,601*real_turn::Q,640*real_turn::Q),
         "integer control must touch the closed blocked rectangle");
    unsigned char savedNpc[sizeof npc],savedCtl[sizeof ctl],savedSprite[sizeof sprite];
    std::memcpy(savedNpc,npc,sizeof npc);std::memcpy(savedCtl,ctl,sizeof ctl);std::memcpy(savedSprite,sprite,sizeof sprite);
    f<uint32_t>(game,0x4b48)=1060;
    int x=baseX,y=baseY;
    // Actual unmodified displayTurn -> actual advancePrediction, with real
    // routeDirection/currentFinder callbacks and the original per-call budget.
    const bool shown=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y);
    const int qx1=t.presentedX,qy1=t.presentedY;
    const bool qOpen=independentChordOpen(qx0,qy0,qx1,qy1);
    const bool rasterOpen=independentChordOpen(x0*real_turn::Q,y0*real_turn::Q,x*real_turn::Q,y*real_turn::Q);
    const unsigned calls=currentFinderCalls-beforeCalls;
    need(shown,"actual displayTurn did not enter a tracked production display path");
    need(qOpen,"production Q10 frame chord crosses/touches blocked closed cell");
    need(rasterOpen,"production integer display chord crosses/touches blocked closed cell");
    need(calls>0 && calls<=64 && calls==real_turn::testLastChaseFinderCalls,
         "real finder call/budget evidence missing or inconsistent");
    need(!std::memcmp(savedNpc,npc,sizeof npc) && !std::memcmp(savedCtl,ctl,sizeof ctl) && !std::memcmp(savedSprite,sprite,sizeof sprite),
         "display wrote native actor/controller/sprite authority");
    int repeatX=baseX,repeatY=baseY;
    const bool repeatShown=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&repeatX,&repeatY);
    need(repeatShown && repeatX==x && repeatY==y,"same-tick duplicate draw advanced again");
    std::printf("D_ORDINARY_CHORD,q10_from=%d:%d,q10_to=%d:%d,native_base=%d:%d,raster_from=%d:%d,raster_to=%d:%d,host_before=1,routed_before=0,host_after=%u,routed_after=%u,Q10_open=%u,raster_open=%u,finder_calls=%u,remaining=%u,shown=%u\n",
        qx0,qy0,qx1,qy1,baseX,baseY,x0,y0,x,y,unsigned(t.hostChasing),unsigned(t.routedChase),unsigned(qOpen),unsigned(rasterOpen),calls,64-calls,unsigned(shown));
    std::fprintf(stderr,"D_ORDINARY_ROUNDED_CHORD checks=%u failures=%u; NOT real native collision/gameplay proof\n",checks,failures);
    return failures?47:0;
}
