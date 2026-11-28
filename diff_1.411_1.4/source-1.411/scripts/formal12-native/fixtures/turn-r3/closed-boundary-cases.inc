// Additive cases. The prior clipsBlockedCell/independentChordOpen and all
// original L/vector bodies remain byte-identical and are included unchanged.
static void transformQPoint(int mode,int& x,int& y) {
    if(mode&4) x=1600*real_turn::Q-x;
    for(int n=0;n<(mode&3);++n) {const int oldX=x;x=1600*real_turn::Q-y;y=oldX;}
}
static void singleTransformedWall(int mode) {
    std::memset(currentWalls,0,sizeof currentWalls);
    int x=620,y=620;transformPoint(mode,x,y);currentWalls[y/40][x/40]=true;
}
static real_turn::Track& seedExactQ(int hx,int hy,int x,int y,float decoded=99.0f) {
    auto& t=seedCurrent(float(hx)/real_turn::Q,float(hy)/real_turn::Q,x/real_turn::Q,y/real_turn::Q,decoded);
    t.presentedX=t.predictedX=x;t.presentedY=t.predictedY=y;t.correctionVx=100;return t;
}
static void independentBoundaryReproductions() {
    scenario="C_closed_boundary_original_reproductions_and_progress";
    for(int fractional=0;fractional<2;++fractional) for(int mode=0;mode<8;++mode) {
        singleTransformedWall(mode);
        int x=580*real_turn::Q,y=640*real_turn::Q+(fractional?real_turn::Q/4:0);
        int hx=660*real_turn::Q,hy=y;transformQPoint(mode,x,y);transformQPoint(mode,hx,hy);
        auto& t=seedExactQ(hx,hy,x,y);unsigned frame=0;
        while(t.routedChase && frame<12) {
            const int x0=t.presentedX,y0=t.presentedY;unsigned budget=64;const auto before=currentFinderCalls;
            real_turn::routedHostChase(t,1100+frame*100,100,budget);
            const int x1=shownX(t),y1=shownY(t);verifyShownChord(x0,y0,x1,y1);
            need(currentFinderCalls-before==64-budget && currentFinderCalls-before<=64,"closed boundary exceeded shared finder budget");
            need(x1!=x0 || y1!=y0 || !t.routedChase,"closed boundary retained no legal prefix progress");
            need(real_turn::localState.pathFailures==0,"valid boundary detour became a native path failure");
            need(f<float>(npc,0x338)==float(hx)/real_turn::Q && f<float>(npc,0x33c)==float(hy)/real_turn::Q,"boundary candidate wrote native position");
            if(!frame) std::printf("C_BOUNDARY,fractional=%d,mode=%d,from=%d:%d,to=%d:%d,calls=%u,remaining=%u\n",
                fractional,mode,x0,y0,x1,y1,currentFinderCalls-before,budget);
            t.presentedX=x1;t.presentedY=y1;++frame;
        }
        need(!t.routedChase,"stable boundary detour did not finish within12 displayed frames");
    }
}
static void directClosedTouchCases() {
    scenario="C_closed_point_line_corner_and_rounded_touch";
    const int Q=real_turn::Q;
    const int segments[][4]={
        {580*Q,640*Q,660*Q,640*Q},
        {620*Q,660*Q,600*Q,640*Q},
        {600*Q,640*Q,620*Q,660*Q},
        {620*Q,660*Q,620*Q,640*Q},
        {620*Q,640*Q,620*Q,660*Q},
        {660*Q,620*Q,640*Q,600*Q},
        {600*Q,640*Q,600*Q,640*Q}
    };
    for(int mode=0;mode<8;++mode) for(const auto& segment:segments) {
        singleTransformedWall(mode);int x0=segment[0],y0=segment[1],x1=segment[2],y1=segment[3];
        transformQPoint(mode,x0,y0);transformQPoint(mode,x1,y1);auto& t=seedExactQ(x1,y1,x0,y0);
        need(!independentChordOpen(x0,y0,x1,y1),"closed touch fixture must be rejected by unchanged rectangle oracle");
        unsigned budget=64;const bool accepted=real_turn::chaseSegmentOpen(t,x0,y0,x1,y1,budget);
        need(!accepted,"closed Q10 endpoint/parallel strip/corner omitted");
        need(budget>0,"closed touch rejection must be reached before budget exhaustion");
        need(currentFinderCalls==64-budget && currentFinderCalls<=64,"direct closed proof miscounted finder calls");
    }
    const int fractional[][4]={{580*Q,640*Q+Q/4,660*Q,640*Q+Q/4},
                               {620*Q,660*Q,600*Q+Q/4,640*Q+Q/4}};
    for(const auto& segment:fractional) {
        singleTransformedWall(0);auto& t=seedExactQ(segment[2],segment[3],segment[0],segment[1]);
        need(independentChordOpen(segment[0],segment[1],segment[2],segment[3]),"fractional control must be Q10-open");
        unsigned budget=64;need(!real_turn::chaseFrameSegmentOpen(t,segment[0],segment[1],segment[2],segment[3],budget),
                                "integer draw touch must reject otherwise-open Q10 chord");
        need(budget>0,"rounded touch rejection must be reached before budget exhaustion");
        need(currentFinderCalls==64-budget,"rounded touch proof escaped shared budget");
    }
    std::memset(currentWalls,0,sizeof currentWalls);auto& t=seedExactQ(660*Q,660*Q,600*Q,640*Q);
    unsigned budget=0;const auto before=currentFinderCalls;
    need(!real_turn::chaseSegmentOpen(t,600*Q,640*Q,600*Q,640*Q,budget) && currentFinderCalls==before,
         "zero finder budget must not certify unobserved closed point");
    budget=1;need(!real_turn::chaseSegmentOpen(t,600*Q,640*Q,600*Q,640*Q,budget) && budget==0 && currentFinderCalls==before+1,
                  "partial incident-edge proof must not certify a corner");
}
static void openBoundaryProgress() {
    scenario="C_open_grid_boundary_and_rounding_progress";const int Q=real_turn::Q;
    const int direct[][4]={{580*Q,640*Q,660*Q,640*Q},{640*Q,580*Q,640*Q,660*Q},
        {600*Q,640*Q,600*Q,640*Q},{0,640*Q,80*Q,640*Q},
        {639*Q+Q/2,639*Q+Q/2,641*Q+Q/2,641*Q+Q/2},
        {639*Q+Q/2,639*Q+Q/2,643*Q+Q/2,639*Q+Q/2}};
    for(const auto& segment:direct) {
        std::memset(currentWalls,0,sizeof currentWalls);auto& t=seedExactQ(segment[2],segment[3],segment[0],segment[1]);
        unsigned budget=64;need(real_turn::chaseFrameSegmentOpen(t,segment[0],segment[1],segment[2],segment[3],budget),
                                "open closed-boundary/half-tie proof must fit64 calls");
        need(currentFinderCalls==64-budget && currentFinderCalls<=64,"open proof finder budget miscounted");
        verifyShownChord(segment[0],segment[1],segment[2],segment[3]);
        std::printf("C_OPEN_DIRECT,from=%d:%d,to=%d:%d,calls=%u\n",segment[0],segment[1],segment[2],segment[3],currentFinderCalls);
    }
    for(unsigned kind=0;kind<3;++kind) {
        std::memset(currentWalls,0,sizeof currentWalls);
        const int x=kind==2?639*Q+Q/2:580*Q,y=kind==2?639*Q+Q/2:640*Q;
        auto& t=seedExactQ(700*Q,kind==2?700*Q:y,x,y,kind==2?97.5f:99.0f);
        // A controlled open diagonal also exercises all half-tie draw variants.
        if(kind==2){t.atWaypoint=0;t.nextX=t.nextY=660*Q;}
        unsigned frame=0;
        while(t.routedChase && frame<20) {
            const int x0=shownX(t),y0=shownY(t);const auto before=currentFinderCalls;unsigned budget=64;
            real_turn::routedHostChase(t,1100+frame*100,kind==1?16:100,budget);
            const int x1=shownX(t),y1=shownY(t);verifyShownChord(x0,y0,x1,y1);
            need(x1!=x0 || y1!=y0 || !t.routedChase,"open grid boundary is permanently frozen");
            need(currentFinderCalls-before==64-budget && currentFinderCalls-before<=64,"open progress exceeded64 finder calls");
            need(real_turn::localState.pathFailures==0,"open boundary reported native path failure");
            t.presentedX=x1;t.presentedY=y1;++frame;
        }
        need(!t.routedChase,"open boundary did not make bounded finite progress");
        std::printf("C_OPEN_PROGRESS,kind=%u,frames=%u,arrived=%u,calls=%u\n",kind,frame,unsigned(!t.routedChase),currentFinderCalls);
    }
}
static void runClosedBoundaryCases() {independentBoundaryReproductions();directClosedTouchCases();}
