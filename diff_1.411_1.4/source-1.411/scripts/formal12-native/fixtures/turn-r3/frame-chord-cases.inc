// Shared test bodies: included both by the explicit Linux geometry adapter and
// by the unchanged x86 native fixture wrapper. These tests do not alter the
// original two geometry functions or their original vector-metric assertion.
static bool clipsBlockedCell(int x0,int y0,int x1,int y1,int row,int col) {
    long double lower=0,upper=1;
    const int starts[]={x0,y0},ends[]={x1,y1};
    const int lows[]={col*40*real_turn::Q,row*40*real_turn::Q};
    for(unsigned axis=0;axis<2;++axis) {
        const int delta=ends[axis]-starts[axis];
        const int high=lows[axis]+40*real_turn::Q;
        if(!delta) {if(starts[axis]<lows[axis] || starts[axis]>high) return false;continue;}
        long double a=static_cast<long double>(lows[axis]-starts[axis])/delta;
        long double b=static_cast<long double>(high-starts[axis])/delta;
        if(a>b) {const long double temp=a;a=b;b=temp;}
        if(a>lower) lower=a;
        if(b<upper) upper=b;
        if(lower>upper) return false;
    }
    return true;
}
static bool independentChordOpen(int x0,int y0,int x1,int y1) {
    if(!freeCurrentPoint(double(x0)/real_turn::Q,double(y0)/real_turn::Q) ||
       !freeCurrentPoint(double(x1)/real_turn::Q,double(y1)/real_turn::Q)) return false;
    for(int r=0;r<40;++r) for(int c=0;c<40;++c)
        if(currentWalls[r][c] && clipsBlockedCell(x0,y0,x1,y1,r,c)) return false;
    return true;
}
static void verifyShownChord(int x0,int y0,int x1,int y1) {
    need(independentChordOpen(x0,y0,x1,y1),"independent rectangle oracle: Q10 frame chord crosses/touches blocked cell");
    // Derive the actual rounding from two representative integer native bases.
    // At an exact half tie these span both signs of the real draw offset.
    const int source[]={x0,y0,x1,y1};int rounded[4][2];
    for(unsigned i=0;i<4;++i) for(unsigned side=0;side<2;++side) {
        const int base=side?1600:0,delta=source[i]-base*real_turn::Q;
        const int offset=delta>=0?(delta+real_turn::Q/2)/real_turn::Q:-((-delta+real_turn::Q/2)/real_turn::Q);
        rounded[i][side]=(base+offset)*real_turn::Q;
    }
    for(unsigned a=0;a<2;++a) for(unsigned b=0;b<2;++b)
        for(unsigned c=0;c<2;++c) for(unsigned d=0;d<2;++d)
            need(independentChordOpen(rounded[0][a],rounded[1][b],rounded[2][c],rounded[3][d]),
                 "independent rectangle oracle: integer draw chord crosses/touches blocked cell");
}
static void transformPoint(int mode,int& x,int& y) {
    if(mode&4) x=1600-x;
    for(int n=0;n<(mode&3);++n) {const int oldX=x;x=1600-y;y=oldX;}
}
static real_turn::Track& seedL(int mode,float decoded=20) {
    std::memset(currentWalls,1,sizeof currentWalls);
    for(int r=15;r<=18;++r) for(int c=13;c<=15;++c) {
        if(r!=15 && c!=15) continue;
        int x=c*40+20,y=r*40+20;transformPoint(mode,x,y);
        currentWalls[y/40][x/40]=false;
    }
    int hx=620,hy=700,x=575,y=620,nx=580,ny=620;
    transformPoint(mode,hx,hy);transformPoint(mode,x,y);transformPoint(mode,nx,ny);
    auto& t=seedCurrent(float(hx),float(hy),x,y,decoded);
    t.atWaypoint=0;t.nextX=nx*real_turn::Q;t.nextY=ny*real_turn::Q;t.correctionVx=100;
    return t;
}
static int shownX(const real_turn::Track& t) {return t.predictedX+t.renderOffsetX;}
static int shownY(const real_turn::Track& t) {return t.predictedY+t.renderOffsetY;}
static void continuedLProgress() {
    scenario="C_L_frame_progress_8_symmetries";
    for(int mode=0;mode<8;++mode) {
        auto& t=seedL(mode);unsigned frame=0;double total=0;
        const float hostX=f<float>(npc,0x338),hostY=f<float>(npc,0x33c);
        while(t.routedChase && frame<12) {
            const int x0=shownX(t),y0=shownY(t);const unsigned before=currentFinderCalls;
            unsigned budget=64;real_turn::routedHostChase(t,1100+frame*100,100,budget);
            const int x1=shownX(t),y1=shownY(t);
            verifyShownChord(x0,y0,x1,y1);
            need(currentFinderCalls-before<=64 && currentFinderCalls-before==64-budget,"actual finder budget exceeded/miscounted");
            need(real_turn::localState.pathFailures==0,"valid L route reported native path failure");
            const double distance=std::hypot(double(x1-x0)/real_turn::Q,double(y1-y0)/real_turn::Q);
            need(distance>0 || !t.routedChase,"same-frame rejection stranded a valid L route");
            need(distance<=90.002,"routed display distance exceeded decoded20 plus scalar100 bound");
            need(!t.routedChase || (t.correctionVx<=100 && t.correctionVy==0),"scalar routed correction cap changed");
            need(f<float>(npc,0x338)==hostX && f<float>(npc,0x33c)==hostY,"route candidate wrote native coordinates");
            t.presentedX=x1;t.presentedY=y1;total+=distance;++frame;
        }
        need(!t.routedChase,"valid stable L route did not finish within12 displayed frames");
        need(std::hypot(double(shownX(t))/real_turn::Q-hostX,double(shownY(t))/real_turn::Q-hostY)<=1.001,"L route arrival outside original one-pixel handoff");
        std::printf("C_PROGRESS,mode=%d,frames=%u,travel=%.9f,finder_calls=%u,arrived=%u\n",mode,frame,total,currentFinderCalls,unsigned(!t.routedChase));
    }
}
static void samePresentationOrigin() {
    scenario="C_multiple_advance_before_draw";
    auto& t=seedL(0);const int x0=t.presentedX,y0=t.presentedY;
    unsigned budget=64;real_turn::routedHostChase(t,1100,100,budget);
    budget=64;real_turn::routedHostChase(t,1200,100,budget);
    verifyShownChord(x0,y0,shownX(t),shownY(t));
    const int x1=shownX(t),y1=shownY(t);
    t.presentedX=x1;t.presentedY=y1;
    budget=64;real_turn::routedHostChase(t,1300,100,budget);
    verifyShownChord(x1,y1,shownX(t),shownY(t));
    need(shownX(t)!=x1 || shownY(t)!=y1,"publication of next frame did not release corner progress");
}
static void chordRejectionBeforeBudgetLimit() {
    scenario="C_illegal_frame_chord_reached_with_budget_remaining";
    // Still inside the unchanged accepted decoded domain. The faster owned
    // cursor reaches the forbidden frame chord before the 64-query budget can
    // stop it. This distinguishes geometry rejection from budget-only luck.
    auto& t=seedL(0,99.0f);const int x0=t.presentedX,y0=t.presentedY;
    need(!independentChordOpen(x0,y0,620*real_turn::Q,660*real_turn::Q),"probe must target the blocked L-corner chord");
    unsigned budget=64;real_turn::routedHostChase(t,1100,100,budget);
    const unsigned calls=currentFinderCalls;
    need(budget>0 && calls==64-budget,"forbidden chord not reached before budget-only termination");
    need(t.routedChase && !t.atWaypoint && t.nextX==620*real_turn::Q && t.nextY==660*real_turn::Q,
         "frame-chord rejection did not retain the current next waypoint");
    need(real_turn::localState.pathFailures==0,"frame geometry limit counted as native path failure");
    verifyShownChord(x0,y0,shownX(t),shownY(t));
    const int x1=shownX(t),y1=shownY(t);t.presentedX=x1;t.presentedY=y1;
    budget=64;real_turn::routedHostChase(t,1200,100,budget);
    verifyShownChord(x1,y1,shownX(t),shownY(t));
    need(shownX(t)!=x1 || shownY(t)!=y1,"geometry-limited frame failed to resume on the next presentation");
    std::printf("C_GEOMETRY_REJECTION,first=%d:%d,calls=%u,budget_remaining=%u,next_progress=%u\n",x1,y1,calls,64-calls,unsigned(shownX(t)!=x1 || shownY(t)!=y1));
}
static void fractionsAndZeroTime() {
    scenario="C_fraction_and_zero_dt";
    for(int mode=0;mode<8;++mode) {
        auto& t=seedL(mode);
        t.presentedX+=real_turn::Q/2;t.predictedX=t.presentedX;
        t.presentedY+=real_turn::Q/2;t.predictedY=t.presentedY;
        t.correctionFractionX=0.25/real_turn::Q;t.correctionFractionY=-0.25/real_turn::Q;
        const int x0=t.presentedX,y0=t.presentedY;const double vx=t.correctionVx;
        unsigned budget=64;real_turn::routedHostChase(t,1000,0,budget);
        need(currentFinderCalls==0 && budget==64 && shownX(t)==x0 && shownY(t)==y0 && t.correctionVx==vx,"zero dt moved/query route");
        budget=64;real_turn::routedHostChase(t,1100,100,budget);
        verifyShownChord(x0,y0,shownX(t),shownY(t));
        need(currentFinderCalls<=64 && real_turn::localState.pathFailures==0,"fractional start changed route/budget contract");
    }
}
static void budgetAndFailure() {
    scenario="C_budget_and_actual_blockage";
    auto& t=seedL(0);const int x0=shownX(t),y0=shownY(t);
    unsigned budget=0;real_turn::routedHostChase(t,1100,100,budget);
    need(currentFinderCalls==0 && shownX(t)==x0 && shownY(t)==y0 && real_turn::localState.pathFailures==0,"exhausted caller budget must retain current frame");
    budget=64;real_turn::routedHostChase(t,1200,100,budget);
    need(shownX(t)!=x0 || shownY(t)!=y0,"fresh budget did not resume valid cursor");
    verifyShownChord(x0,y0,shownX(t),shownY(t));
    std::memset(currentWalls,0,sizeof currentWalls);
    auto& fast=seedCurrent(1400,620,100,620,99.99f);fast.correctionVx=100;
    budget=64;real_turn::routedHostChase(fast,1100,100,budget);
    need(currentFinderCalls<=64,"accepted high decoded input exceeded finder budget");
    need(shownX(fast)>100*real_turn::Q && real_turn::localState.pathFailures==0,"budget exhaustion confused with obstacle/no progress");
    verifyShownChord(100*real_turn::Q,620*real_turn::Q,shownX(fast),shownY(fast));
    std::memset(currentWalls,1,sizeof currentWalls);currentWalls[15][14]=false;currentWalls[17][15]=false;
    auto& blocked=seedCurrent(620,700,580,620,20);blocked.correctionVx=100;
    budget=64;real_turn::routedHostChase(blocked,1100,100,budget);
    need(shownX(blocked)==580*real_turn::Q && shownY(blocked)==620*real_turn::Q,"blocked native edge permitted movement");
    need(real_turn::localState.pathFailures==1 && currentFinderCalls==1,"actual unavailable route lost original path-failure diagnostic");
}
static void runNewGeometryCases() {
    continuedLProgress();samePresentationOrigin();chordRejectionBeforeBudgetLimit();fractionsAndZeroTime();budgetAndFailure();
}
