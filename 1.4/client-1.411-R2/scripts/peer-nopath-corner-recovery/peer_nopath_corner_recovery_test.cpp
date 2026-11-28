// Offline product-path regression for the peer NoPath corner continuation V2
// (peer-nopath-corner-recovery-20261114).
//
// Scope: this harness compiles the real turn_receive.cpp / turn_draw.cpp /
// turn_predict.cpp / turn_autonomy.h pipeline from the tree given by -I. The
// native tick, plain advance, pathfinder, path free and region-prepare entries
// are owned stand-ins (named below). It is NOT a game, packet, map-collision or
// network acceptance; no Client.exe and no real actor memory are involved.
//
// The same file compiles against the frozen AF baseline, the V1 candidate and
// the V2 candidate. V1 rejects every diagonal (two-axis) native target, so the
// legal-L cases must fail there; the corner/uncertain-geometry negatives must
// keep failing closed on V2.
#define main HistoricalAnchorCasesNotInvoked
#include "turn_anchor_fixture.h"
#undef main
#include <limits>

static int regionMinCol=12,regionMaxCol=23,regionMinRow=1,regionMaxRow=11;
static unsigned char cornerRegionBytes[12]={12,1,0,23,1,0,23,11,0,12,11,0};
static unsigned char preparedRegion[64];
static bool obstacle[40][40];
static bool finderBlocked;
static unsigned finderCalls,finderAllocations,finderReleases;
static unsigned caseFailures;
static float scriptStepX,scriptStepY;
static uintptr_t testFinder[10];
static unsigned char gateRectangle[12]={0,0,0,39,0,0,39,39,0,0,39,0};

static bool regionAllow(int row,int col) {
    return row>=regionMinRow && row<=regionMaxRow && col>=regionMinCol && col<=regionMaxCol &&
        !obstacle[row][col];
}
// Owned stand-in for the verified native finder. Point ABI is (column,row);
// directions are world right=0, up=1, left=2, down=3. It returns only the
// first edge of a BFS route, matching the product's path.begin[2] contract.
static int QQT_ROUTE_CALL regionFinder(uintptr_t,const unsigned char* from,
                                       const unsigned char* to,real_turn::NativePath* path) {
    ++finderCalls;
    if(finderBlocked) return 0;
    const int fromCol=from[0],fromRow=from[1],toCol=to[0],toRow=to[1];
    if(fromCol<0 || fromCol>=40 || fromRow<0 || fromRow>=40 ||
       toCol<0 || toCol>=40 || toRow<0 || toRow>=40) return 0;
    if(!regionAllow(fromRow,fromCol) || !regionAllow(toRow,toCol)) return 0;
    if(fromCol==toCol && fromRow==toRow) return 0;
    int queue[1600];unsigned char first[1600]={};bool seen[1600]={};
    unsigned head=0,tail=0;
    const int start=fromRow*40+fromCol,target=toRow*40+toCol;
    queue[tail++]=start;seen[start]=true;
    const int dr[]={0,-1,0,1},dc[]={1,0,-1,0};
    while(head<tail) {
        const int at=queue[head++],row=at/40,col=at%40;
        for(unsigned char direction=0;direction<4;++direction) {
            const int nextRow=row+dr[direction],nextCol=col+dc[direction];
            if(!regionAllow(nextRow,nextCol)) continue;
            const int next=nextRow*40+nextCol;
            if(seen[next]) continue;
            seen[next]=true;
            first[next]=at==start?direction:first[at];
            queue[tail++]=next;
            if(next==target) {
                path->begin=static_cast<unsigned char*>(std::malloc(3));
                if(!path->begin) return 0;
                ++finderAllocations;
                path->begin[0]=from[0];path->begin[1]=from[1];path->begin[2]=first[next];
                path->end=path->capacity=path->begin+3;return 1;
            }
        }
    }
    return 0;
}
static void __cdecl regionFree(void* p) {if(p) ++finderReleases;std::free(p);}
// Owned stand-in for 5f0c8a. It copies the source polygon into finder+0x14 or
// builds the default map rectangle for the empty-source branch.
static void QQT_ROUTE_CALL prepareRegionStandIn(uintptr_t object,const real_turn::NativePath* source) {
    auto& output=real_turn::field<real_turn::NativePath>(object,0x14);
    unsigned length=source->begin?unsigned(source->end-source->begin):0;
    if(length && length<=sizeof preparedRegion) std::memcpy(preparedRegion,source->begin,length);
    else if(!length) {
        std::memcpy(preparedRegion,gateRectangle,sizeof gateRectangle);length=12;
    } else length=0;
    output={};output.begin=preparedRegion;output.end=output.capacity=preparedRegion+length;
}
static void wire() {
    std::memset(testFinder,0,sizeof testFinder);
    std::memset(preparedRegion,0,sizeof preparedRegion);
    std::memset(obstacle,0,sizeof obstacle);
    finderBlocked=false;finderCalls=finderAllocations=finderReleases=0;
    real_turn::testPathfind=reinterpret_cast<uintptr_t>(&regionFinder);
    real_turn::testPathFree=reinterpret_cast<uintptr_t>(&regionFree);
    real_turn::testPrepareRegion=reinterpret_cast<uintptr_t>(&prepareRegionStandIn);
    real_turn::testMapColumns=real_turn::testMapRows=40;
    vtable[1]=reinterpret_cast<uintptr_t>(&regionFinder);
    testFinder[0]=reinterpret_cast<uintptr_t>(&vtable);
    f<uintptr_t>(testFinder,0x24)=reinterpret_cast<uintptr_t>(game)+0x1310;
    f<uintptr_t>(npc,0x8f8)=reinterpret_cast<uintptr_t>(testFinder);
    auto& region=f<real_turn::NativePath>(npc,0x91c);
    region.begin=cornerRegionBytes;region.end=region.capacity=cornerRegionBytes+sizeof cornerRegionBytes;
}
static void setRegion(int minCol,int maxCol,int minRow,int maxRow) {
    regionMinCol=minCol;regionMaxCol=maxCol;regionMinRow=minRow;regionMaxRow=maxRow;
    const unsigned char rectangle[12]={static_cast<unsigned char>(minCol),static_cast<unsigned char>(minRow),0,
        static_cast<unsigned char>(maxCol),static_cast<unsigned char>(minRow),0,
        static_cast<unsigned char>(maxCol),static_cast<unsigned char>(maxRow),0,
        static_cast<unsigned char>(minCol),static_cast<unsigned char>(maxRow),0};
    std::memcpy(cornerRegionBytes,rectangle,sizeof rectangle);
}
static void QQT_ROUTE_CALL scriptedAdvance(uintptr_t controller,int elapsed) {
    ++nativeAdvances;
    if(elapsed>0) {
        f<float>(npc,0x338)+=scriptStepX;
        f<float>(npc,0x33c)+=scriptStepY;
    }
    real_turn::field<unsigned>(controller,0x38)+=elapsed;
    syncSprite();
}
// The native tick is a stand-in: it performs the same plain advance call path
// and then increments the native serial to model the observed serial churn
// without supplying a receive witness. The queue remains empty.
static void QQT_ROUTE_CALL advanceOnlyTick(uintptr_t controller,int dt) {
    real_turn::advanceRemoteOnly(controller,dt);
    real_turn::field<unsigned>(controller,0x3c)+=1;
}
static real_turn::Track* own() {
    for(auto& t:real_turn::state().tracks) if(t.entity==reinterpret_cast<uintptr_t>(npc)) return &t;
    return nullptr;
}
static real_turn::AutonomyEntry& cursor() {return real_turn::autonomyFor(*own());}
static void begin(const char* label,float x,float y) {
    scenario=label;caseFailures=failures;
    setup(x,y);
    wire();
    setRegion(12,23,1,11);
    scriptStepX=0;scriptStepY=2;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&advanceOnlyTick);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&scriptedAdvance);
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
    need(own() && cursor().active,"private owner was not initialized");
}
static void setCursor(int x,int y) {
    auto& a=cursor();
    a.x=a.publishedX=x;a.y=a.publishedY=y;
    a.edge=a.failed=0;a.drawAxis=a.drawDirection=0;
}
static Pose observeFrame(unsigned now,int dt,bool tick=true) {
    f<uint32_t>(game,0x4b48)=now;
    if(tick) real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),dt);
    syncSprite();
    const float nativeX=f<float>(npc,0x338),nativeY=f<float>(npc,0x33c);
    const unsigned serial=f<unsigned>(ctl,0x3c);
    int x=f<int>(sprite,0x260),y=f<int>(sprite,0x264);
    const bool drawn=real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y);
    int againX=f<int>(sprite,0x260),againY=f<int>(sprite,0x264);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&againX,&againY);
    need(x==againX && y==againY,"same-clock duplicate draw advanced twice");
    need(nativeX==f<float>(npc,0x338) && nativeY==f<float>(npc,0x33c) &&
         serial==f<unsigned>(ctl,0x3c),"draw modified native authority");
    return drawn?Pose{x,y}:Pose{-999999,-999999};
}
static void endCase() {std::printf("%s %s\n",failures==caseFailures?"PASS":"FAIL",scenario);}
static void ticks(unsigned& now,unsigned count,int dt=16) {
    while(count--) {now+=dt;observeFrame(now,dt);}
}

// 1. A legal L inside one draw: the cursor is one pixel from a grid corner,
// the native target is diagonally two pixels away, and both axis legs are
// open. V1 rejects the two-axis target; V2 must walk the L and stop exactly
// at the current native pose. This is the smallest product-path L.
static void legalLCompletesInDraw() {
    begin("corner_legal_l_completes_in_draw",919,79);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(919*real_turn::Q,79*real_turn::Q);
    scriptStepX=2;scriptStepY=2;
    unsigned now=1000;ticks(now,1,32); // both 2px axis legs fit the 32ms base budget
    std::printf("legal_l cursor=(%.3f,%.3f) native=(%.3f,%.3f) reason=%u calls=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        double(f<float>(npc,0x338)),double(f<float>(npc,0x33c)),
        unsigned(cursor().reason),cursor().finderCalls);
    need(cursor().x==921*real_turn::Q,"legal L did not finish its second axis leg");
    need(cursor().y==81*real_turn::Q,"legal L did not finish its first axis leg");
    need(cursor().reason!=real_turn::AutonomyReason::NoPath,"legal L kept NoPath");
    need(cursor().finderCalls>0,"legal L was not proved through the finder");
    need(finderAllocations==finderReleases,"legal L leaked a finder path");
    endCase();
}

// 2. The same geometry with the upper-right cell blocked. Both axis legs are
// still open, so V2 may move, but a frame that draws the two legs together
// would cut the blocked corner. The existing last-published chord supercover
// must stop the first draw at the waypoint. The next actual draw starts a new
// frame and may finish the horizontal leg.
static void frameChordBlocksCorner() {
    begin("corner_frame_chord_blocks_corner",919,79);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(919*real_turn::Q,79*real_turn::Q);
    obstacle[1][23]=true; // the diagonal chord touches this cell; vertical-first L does not
    scriptStepX=2;scriptStepY=2;
    unsigned now=1000;ticks(now,1,32); // reach the waypoint and attempt the second leg in this draw
    const int afterFirstX=cursor().x,afterFirstY=cursor().y;
    std::printf("frame_chord first=(%.3f,%.3f) x=%.3f y=%.3f reason=%u\n",
        double(afterFirstX)/real_turn::Q,double(afterFirstY)/real_turn::Q,
        double(f<float>(npc,0x338)),double(f<float>(npc,0x33c)),unsigned(cursor().reason));
    need(afterFirstY==81*real_turn::Q,"first axis leg did not reach the waypoint");
    need(afterFirstX<921*real_turn::Q,"same-draw chord cut the blocked corner");
    scriptStepX=0;scriptStepY=0;
    now+=16;observeFrame(now,16);
    std::printf("frame_chord second=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().x==921*real_turn::Q,"next draw did not finish the proved horizontal leg");
    need(cursor().y==81*real_turn::Q,"next draw moved off the proved waypoint row");
    need(finderAllocations==finderReleases,"frame chord case leaked a finder path");
    endCase();
}

// 3. Corner pocket: both intermediate cells are blocked. Neither L order is
// provable, so the cursor must not move and must keep NoPath. This is the
// "uncertain / corner" negative that V1 and V2 share.
static void cornerPocketNoMotion() {
    begin("corner_pocket_no_motion",919,79);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(919*real_turn::Q,79*real_turn::Q);
    obstacle[1][23]=true;obstacle[2][22]=true;
    scriptStepX=2;scriptStepY=2;
    unsigned now=1000;ticks(now,4);
    std::printf("corner_pocket cursor=(%.3f,%.3f) reason=%u calls=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        unsigned(cursor().reason),cursor().finderCalls);
    need(cursor().x==919*real_turn::Q && cursor().y==79*real_turn::Q,
         "corner pocket moved through a blocked corner");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"corner pocket lost NoPath");
    need(cursor().finderCalls>0,"corner pocket never exercised the finder");
    need(finderAllocations==finderReleases,"corner pocket leaked a finder path");
    endCase();
}

// 4. One blocked corner cell only: the alternate L order is legal and must be
// used. V1 rejects the target as diagonal; V2 chooses vertical-first and walks
// around the blocked upper-right cell without entering it.
static void aroundBlockedCornerMoves() {
    begin("corner_around_blocked_corner_moves",919,79);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(919*real_turn::Q,79*real_turn::Q);
    obstacle[1][23]=true;
    scriptStepX=2;scriptStepY=2;
    unsigned now=1000;ticks(now,4);
    std::printf("around_corner cursor=(%.3f,%.3f) native=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        double(f<float>(npc,0x338)),double(f<float>(npc,0x33c)),unsigned(cursor().reason));
    need(cursor().x>920*real_turn::Q,"around-corner L did not cross the column boundary");
    need(cursor().y>80*real_turn::Q,"around-corner L did not cross the row boundary");
    need(!obstacle[real_turn::cell(cursor().y)][real_turn::cell(cursor().x)],
         "around-corner L entered the blocked cell");
    need(finderAllocations==finderReleases,"around-corner L leaked a finder path");
    endCase();
}

// 5. The reported product residue: a straight follower accumulates a small
// perpendicular native step (0.24px/tick). V1 freezes as soon as both axes
// differ; V2 continues and keeps the perpendicular axis within one pixel.
static void tinyPerpendicularContinues() {
    begin("corner_tiny_perpendicular_continues",900,70);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    scriptStepY=2;
    unsigned now=1000;ticks(now,3);
    const int beforeY=cursor().y;
    scriptStepX=0;scriptStepY=2;
    f<float>(npc,0x338)=900.24f; // observed turn: +0.24px perpendicular
    f<uint32_t>(game,0x4b48)=now+16;real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),16);syncSprite();
    const int afterTurn=cursor().x;
    for(int i=0;i<6;++i) {
        now+=16;f<uint32_t>(game,0x4b48)=now;
        real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),16);syncSprite();
        f<float>(npc,0x338)+=0.24f; // native continues on both axes
        f<float>(npc,0x33c)+=2.0f;
        observeFrame(now,0,false);
    }
    std::printf("tiny_perp beforeY=%.3f afterX=%.3f endX=%.3f endY=%.3f native=(%.3f,%.3f)\n",
        double(beforeY)/real_turn::Q,double(afterTurn)/real_turn::Q,
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        double(f<float>(npc,0x338)),double(f<float>(npc,0x33c)));
    need(cursor().y>beforeY+6*real_turn::Q,"tiny perpendicular turn stopped the main axis");
    need(cursor().x>900*real_turn::Q+100,"tiny perpendicular residual was never consumed");
    need(real_turn::absint(cursor().x-static_cast<int>(f<float>(npc,0x338)*real_turn::Q))<=2*real_turn::Q,
         "tiny perpendicular residual kept a visible offset");
    need(cursor().reason!=real_turn::AutonomyReason::NoPath,"tiny perpendicular turn kept NoPath");
    endCase();
}

// 6. Consecutive right/down/left/up L turns (a square) with a small
// perpendicular residue on every leg. V1 freezes on the first two-axis tick;
// V2 must follow all four phases without a jump and without leaving30px.
static void fourWayLSequence() {
    begin("corner_four_way_l_sequence",900,150);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,150*real_turn::Q);
    unsigned now=1000;
    int startX=cursor().x,startY=cursor().y;
    int lastX=startX,lastY=startY,maxStep=0;
    const auto phase=[&](const char* name,float stepX,float stepY) {
        scriptStepX=stepX;scriptStepY=stepY;
        const int beforeX=cursor().x,beforeY=cursor().y;
        for(int i=0;i<6;++i) {
            now+=16;observeFrame(now,16);
            const int dx=real_turn::absint(cursor().x-lastX),dy=real_turn::absint(cursor().y-lastY);
            if(dx+dy>maxStep) maxStep=dx+dy;
            lastX=cursor().x;lastY=cursor().y;
        }
        std::printf("four_way %s d=(%.3f,%.3f) cursor=(%.3f,%.3f) reason=%u\n",name,
            double(cursor().x-beforeX)/real_turn::Q,double(cursor().y-beforeY)/real_turn::Q,
            double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
        return Pose{cursor().x,cursor().y};
    };
    const Pose right=phase("right",2,0.24f);
    const Pose down=phase("down",0.24f,2);
    const Pose left=phase("left",-2,0.24f);
    const Pose up=phase("up",0.24f,-2);
    const long long path=real_turn::absint(right.x-startX)+real_turn::absint(down.y-right.y)+
        real_turn::absint(left.x-down.x)+real_turn::absint(up.y-left.y);
    std::printf("four_way path=%lld maxStep=%d start=(%.3f,%.3f) end=(%.3f,%.3f)\n",
        path,maxStep,double(startX)/real_turn::Q,double(startY)/real_turn::Q,
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q);
    need(right.x>startX+6*real_turn::Q,"right phase did not advance");
    need(down.y>right.y+6*real_turn::Q,"down phase did not advance");
    need(left.x<down.x-6*real_turn::Q,"left phase did not advance");
    need(up.y<left.y-6*real_turn::Q,"up phase did not advance");
    need(path>30*real_turn::Q,"four-way L did not accumulate a visible path");
    need(maxStep<=4*real_turn::Q,"four-way L introduced a visible jump");
    need(real_turn::absint(cursor().x-startX)<8*real_turn::Q &&
         real_turn::absint(cursor().y-startY)<8*real_turn::Q,"square path did not close");
    need(finderAllocations==finderReleases,"four-way L leaked a finder path");
    endCase();
}

// 7. A pending L keeps its waypoint remainder across zero-delta frames. The
// first qualified displacement creates the goal; later draws with no native
// delta must continue to that exact current native pose, not drop the second
// axis leg because nextX/nextY is still a waypoint.
static void zeroDeltaKeepsWaypoint() {
    begin("corner_zero_delta_keeps_waypoint",900,70);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    scriptStepX=3;scriptStepY=2;
    unsigned now=1000;ticks(now,1); // native (903,72), one 16ms draw
    const int goalX=static_cast<int>(f<float>(npc,0x338)*real_turn::Q);
    const int goalY=static_cast<int>(f<float>(npc,0x33c)*real_turn::Q);
    const int afterFirstX=cursor().x,afterFirstY=cursor().y;
    need((afterFirstX>900*real_turn::Q || afterFirstY>70*real_turn::Q) &&
         (afterFirstX!=goalX || afterFirstY!=goalY),"pending L was not left mid-way");
    scriptStepX=0;scriptStepY=0;
    unsigned zeroFrames=0;
    while(cursor().x!=goalX || cursor().y!=goalY) {
        need(zeroFrames<32,"zero-delta continuation never reached the current native pose");
        if(zeroFrames>=32) break;
        now+=4;observeFrame(now,0,false);
        need(cursor().x<=goalX,"zero-delta continuation overshot the native x");
        need(cursor().y<=goalY,"zero-delta continuation overshot the native y");
        ++zeroFrames;
    }
    std::printf("zero_delta_wp afterFirst=(%.3f,%.3f) final=(%.3f,%.3f) goal=(%.3f,%.3f) frames=%u reason=%u\n",
        double(afterFirstX)/real_turn::Q,double(afterFirstY)/real_turn::Q,double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        double(goalX)/real_turn::Q,double(goalY)/real_turn::Q,zeroFrames,unsigned(cursor().reason));
    need(zeroFrames>0,"zero-delta continuation required no frame");
    need(cursor().reason!=real_turn::AutonomyReason::NoPath,"converged L kept NoPath");
    endCase();
}

// 8. A native displacement observed at 0ms is pending. Repeated 0ms draws must
// not consume it; a later 4ms draw must walk the L. This preserves the V1
// same-clock rule for the new two-axis target.
static void sameClockPendingL() {
    begin("corner_same_clock_pending_l",900,70);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x338)=901.5f;f<float>(npc,0x33c)=71.5f; // 2.1px diagonal at the same clock
    f<uint32_t>(game,0x4b48)=1000;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
    syncSprite();
    const int afterZero=cursor().x;
    need(afterZero==900*real_turn::Q,"0ms native tick moved the cursor");
    for(int i=0;i<4;++i) observeFrame(1000,0,false);
    need(cursor().x==900*real_turn::Q && cursor().y==70*real_turn::Q,
         "0ms draws consumed the pending diagonal displacement");
    f<uint32_t>(game,0x4b48)=1004;
    observeFrame(1004,0,false);
    std::printf("same_clock_l after0=%.3f after4=(%.3f,%.3f) reason=%u\n",
        double(afterZero)/real_turn::Q,double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        unsigned(cursor().reason));
    need(cursor().x>900*real_turn::Q || cursor().y>70*real_turn::Q,
         "4ms draw lost the pending diagonal displacement");
    need(cursor().x-900*real_turn::Q<=2*real_turn::Q && cursor().y-70*real_turn::Q<=2*real_turn::Q,
         "4ms draw overshot its speed interval");
    endCase();
}

// 9. The same native motion at 64/128/256Hz draws must accumulate the same
// travel. A per-draw remainder loss would make the slow cadence fall short;
// a replayed pending interval would make it overshoot.
static void cadenceAccumulation() {
    int end[3]={0,0,0};
    const unsigned cadence[3]={16,8,4};
    for(unsigned k=0;k<3;++k) {
        begin(k==0?"corner_cadence64":k==1?"corner_cadence128":"corner_cadence256",900,70);
        f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
        setCursor(900*real_turn::Q,70*real_turn::Q);
        f<float>(npc,0x338)=901.0f;f<float>(npc,0x33c)=71.0f;
        scriptStepX=1;scriptStepY=1;
        unsigned nativeDue=1016;
        for(unsigned elapsed=0;elapsed<128;elapsed+=cadence[k]) {
            const unsigned now=1000+elapsed+cadence[k];
            f<uint32_t>(game,0x4b48)=now;
            const bool nativeTick=now>=nativeDue;
            observeFrame(now,nativeTick?16:0,nativeTick);
            if(nativeTick) nativeDue+=16;
        }
        end[k]=cursor().y;
        std::printf("cadence_l dt=%u end=(%.3f,%.3f) native=(%.3f,%.3f) reason=%u\n",cadence[k],
            double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
            double(f<float>(npc,0x338)),double(f<float>(npc,0x33c)),unsigned(cursor().reason));
        need(cursor().x>900*real_turn::Q+7*real_turn::Q,"cadence L did not follow native x");
        need(cursor().y>70*real_turn::Q+7*real_turn::Q,"cadence L did not follow native y");
        need(finderAllocations==finderReleases,"cadence L leaked a finder path");
        endCase();
    }
    need(real_turn::absint(end[0]-end[1])<=4*real_turn::Q,"64/128 cadence lost a remainder");
    need(real_turn::absint(end[0]-end[2])<=4*real_turn::Q,"64/256 cadence lost a remainder");
}

// 10. A stop must drop the pending L. A zero-delta resume must not replay it.
static void stopDropsPending() {
    begin("corner_stop_drops_pending",900,70);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    scriptStepX=3;scriptStepY=3;
    unsigned now=1000;ticks(now,1);
    const int beforeX=cursor().x,beforeY=cursor().y;
    need(beforeX>900*real_turn::Q || beforeY>70*real_turn::Q,"stop case never moved");
    f<int>(ctl,0x1c)=0;scriptStepX=0;scriptStepY=0;
    now+=16;observeFrame(now,16,true); // a tick observes the Stop
    const int stoppedX=cursor().x,stoppedY=cursor().y;
    std::printf("stop_l before=(%.3f,%.3f) stopped=(%.3f,%.3f) moving=%u reason=%u\n",
        double(beforeX)/real_turn::Q,double(beforeY)/real_turn::Q,
        double(stoppedX)/real_turn::Q,double(stoppedY)/real_turn::Q,
        unsigned(cursor().moving),unsigned(cursor().reason));
    need(!cursor().moving,"stop did not clear the moving owner");
    need(stoppedX==beforeX && stoppedY==beforeY,"pending L survived a native stop");
    now+=16;observeFrame(now,0,false);
    need(cursor().x==stoppedX && cursor().y==stoppedY,"zero-delta stop frame replayed the pending L");
    f<int>(ctl,0x1c)=1;
    now+=16;observeFrame(now,16,true);
    need(cursor().x==stoppedX && cursor().y==stoppedY,"resume replayed the stopped pending L");
    endCase();
}

// 11. An oversized native delta inside the30px ball is still rejected by the
// speed/elapsed proof. The following zero-delta frames must not re-open the
// dropped goal; a later qualified delta may start a fresh one.
static void largeDeltaDropsPending() {
    begin("corner_large_delta_drops_pending",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    scriptStepX=2;scriptStepY=2;
    unsigned now=1000;ticks(now,1); // pending goal at (902,80)
    const int afterFirstX=cursor().x,afterFirstY=cursor().y;
    f<float>(npc,0x338)=910.0f;f<float>(npc,0x33c)=88.0f; // 11.3px in one 4ms interval
    now+=4;observeFrame(now,4);
    const int afterLargeX=cursor().x,afterLargeY=cursor().y;
    std::printf("large_l afterFirst=(%.3f,%.3f) afterLarge=(%.3f,%.3f) reason=%u\n",
        double(afterFirstX)/real_turn::Q,double(afterFirstY)/real_turn::Q,
        double(afterLargeX)/real_turn::Q,double(afterLargeY)/real_turn::Q,unsigned(cursor().reason));
    need(afterLargeX==afterFirstX && afterLargeY==afterFirstY,"oversized delta was followed");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"oversized delta lost NoPath");
    now+=4;observeFrame(now,0,false);
    need(cursor().x==afterLargeX && cursor().y==afterLargeY,"zero-delta frame bypassed the oversized rejection");
    f<float>(npc,0x338)=910.5f;f<float>(npc,0x33c)=88.5f;
    now+=4;observeFrame(now,4);
    need(cursor().x>afterLargeX || cursor().y>afterLargeY,"a new qualified delta did not re-establish the L");
    endCase();
}

// 12. A cursor ahead of the native along the observed heading must wait, not
// lead or reverse. Zero-delta frames cannot turn the wait into a chase.
static void aheadStepNoBypass() {
    begin("corner_ahead_step_no_bypass",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,90*real_turn::Q);
    scriptStepX=2;scriptStepY=2;
    unsigned now=1000;ticks(now,1);
    const int afterX=cursor().x,afterY=cursor().y;
    std::printf("ahead_l after=(%.3f,%.3f) reason=%u\n",
        double(afterX)/real_turn::Q,double(afterY)/real_turn::Q,unsigned(cursor().reason));
    need(afterX==900*real_turn::Q && afterY==90*real_turn::Q,"forward diagonal step moved an ahead cursor");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"ahead diagonal step lost NoPath");
    for(int i=0;i<3;++i) {
        now+=4;observeFrame(now,0,false);
        need(cursor().x==900*real_turn::Q && cursor().y==90*real_turn::Q,
             "zero-delta frame bypassed the ahead rejection");
    }
    endCase();
}

// 13. Stale native ticks and clock gaps drop the pending L. The following
// zero-delta frame must not publish the remainder.
static void staleAndGapDropsPending() {
    begin("corner_stale_drops_pending",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=1;scriptStepY=0;
    unsigned now=1000;ticks(now,1); // qualified small goal, then native stays
    scriptStepX=0;
    while(now<1280) {now+=16;observeFrame(now,0,false);} // no native ticks
    const int staleX=cursor().x;
    std::printf("stale_l stale=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().reason==real_turn::AutonomyReason::Stale,"stale native tick did not stop the frame");
    now+=4;observeFrame(now,0,false);
    need(cursor().x==staleX,"stale zero-delta frame re-opened the L");
    endCase();

    begin("corner_gap_drops_pending",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=1;scriptStepY=0;
    now=1000;ticks(now,1);
    scriptStepX=0;
    const int gapX=cursor().x;
    now+=128;observeFrame(now,0,false);
    std::printf("gap_l gap=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().reason==real_turn::AutonomyReason::ClockGap,"long frame did not take the clock-gap rule");
    need(cursor().x==gapX,"clock gap replayed the pending L");
    now+=4;observeFrame(now,0,false);
    need(cursor().x==gapX,"zero-delta after gap re-opened the L");
    endCase();
}

// 14. native44 is a native correction discontinuity. It must settle and drop
// the pending L; clearing it must not revive the old goal.
static void native44DropsPending() {
    begin("corner_native44_drops_pending",900,70);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=2;scriptStepY=1;
    unsigned now=1000;ticks(now,1);
    const int beforeX=cursor().x,beforeY=cursor().y;
    need(beforeX>900*real_turn::Q || beforeY>70*real_turn::Q,"native44 case never had a pending L");
    f<unsigned char>(ctl,0x44)=1;
    now+=16;observeFrame(now,16,true); // a tick observes the native44 latch
    const int correctedX=cursor().x,correctedY=cursor().y;
    std::printf("native44_l before=(%.3f,%.3f) corrected=(%.3f,%.3f) reason=%u\n",
        double(beforeX)/real_turn::Q,double(beforeY)/real_turn::Q,
        double(correctedX)/real_turn::Q,double(correctedY)/real_turn::Q,unsigned(cursor().reason));
    need(correctedX==beforeX && correctedY==beforeY,"pending L survived native44");
    f<unsigned char>(ctl,0x44)=0;
    now+=16;observeFrame(now,0,false);
    need(cursor().x==correctedX && cursor().y==correctedY,"zero-delta frame revived the native44 goal");
    scriptStepX=0;scriptStepY=0;
    f<float>(npc,0x338)=905.0f;f<float>(npc,0x33c)=73.0f; // forward fresh qualified goal may start
    now+=16;observeFrame(now,16,true);
    need(cursor().x>correctedX || cursor().y>correctedY,"fresh delta after native44 did not resume");
    endCase();
}

// 15. A region rebuild invalidates a pending L even when the native polygon
// now excludes the native target cell. Zero-delta frames must not revive it.
static void regionEditDropsPending() {
    begin("corner_region_edit_drops_pending",900,70);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=2;scriptStepY=1;
    unsigned now=1000;ticks(now,1);
    const int beforeX=cursor().x,beforeY=cursor().y;
    need(beforeX>900*real_turn::Q || beforeY>70*real_turn::Q,"region case never had a pending L");
    setRegion(12,23,4,11); // native target row1 is now outside the activity region
    now+=16;observeFrame(now,16);
    const int editedX=cursor().x,editedY=cursor().y;
    std::printf("region_edit before=(%.3f,%.3f) after=(%.3f,%.3f) reason=%u\n",
        double(beforeX)/real_turn::Q,double(beforeY)/real_turn::Q,
        double(editedX)/real_turn::Q,double(editedY)/real_turn::Q,unsigned(cursor().reason));
    need(editedX==beforeX && editedY==beforeY,"region edit kept consuming the old L proof");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"region edit did not report NoPath");
    now+=16;observeFrame(now,0,false);
    need(cursor().x==editedX && cursor().y==editedY,"zero-delta frame revived the region-edited L");
    endCase();
}

// 16. An explicit warp resets the private pose. The pending L must not be
// turned into a local chase of the explicit displacement.
static uintptr_t queueHead[2],queueNode[3];
static void queueOne(unsigned serial,int x,int y,unsigned char direction,int moving=1,int explicitFlag=1) {
    enqueue(serial,x,y,direction,explicitFlag,moving);
    auto* packet=events[eventCount-1];
    queueHead[0]=queueHead[1]=reinterpret_cast<uintptr_t>(queueNode);
    queueNode[0]=queueNode[1]=reinterpret_cast<uintptr_t>(queueHead);
    queueNode[2]=reinterpret_cast<uintptr_t>(packet);
    f<uintptr_t>(ctl,0x10)=reinterpret_cast<uintptr_t>(queueHead);
    f<unsigned>(ctl,0x14)=1;
}
static void explicitResetsPose() {
    begin("corner_explicit_resets_pose",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    scriptStepX=2;scriptStepY=1;
    unsigned now=1000;ticks(now,1);
    need(cursor().y>70*real_turn::Q,"explicit case never established a pending L");
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&nativeTick);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&advance);
    queueOne(f<unsigned>(ctl,0x3c)+1,900,150,3,1,1);
    now+=16;observeFrame(now,0);
    std::printf("explicit_l cursor=(%.3f,%.3f) reason=%u correcting=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        unsigned(cursor().reason),unsigned(cursor().correcting));
    need(cursor().x==900*real_turn::Q && cursor().y==150*real_turn::Q,
         "explicit displacement was turned into a private L pose");
    need(cursor().reason==real_turn::AutonomyReason::Explicit,"explicit reason was lost");
    need(!cursor().correcting,"explicit warp started a correction");
    f<unsigned>(ctl,0x14)=0;f<uintptr_t>(ctl,0x10)=0;
    endCase();
}

// 17. The existing30px ball is unchanged: even an axis-aligned target 31px
// away is not followed, and no L may bring it inside the ball by walking.
static void over30NoFollow() {
    begin("corner_over30_no_follow",900,101);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q); // 31px above the native
    scriptStepX=1;scriptStepY=0;
    unsigned now=1000;ticks(now,2);
    std::printf("over30 cursor=(%.3f,%.3f) native=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        double(f<float>(npc,0x338)),double(f<float>(npc,0x33c)),unsigned(cursor().reason));
    need(cursor().x==900*real_turn::Q && cursor().y==70*real_turn::Q,
         "30px ball allowed an outside target");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"outside30 target lost NoPath");
    endCase();
}

// 18. A failed L proof owns the whole pending goal. Opening the geometry and
// then sending only zero-delta frames must not revive the failed target; a
// fresh moving delta is the only way to start a new continuation.
static void failureThenZeroNoRevive() {
    begin("corner_failure_then_zero_no_revive",919,79);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(919*real_turn::Q,79*real_turn::Q);
    obstacle[1][23]=true;obstacle[2][22]=true; // both L orders fail
    scriptStepX=2;scriptStepY=2;
    unsigned now=1000;ticks(now,1);
    const int failedX=cursor().x,failedY=cursor().y;
    need(failedX==919*real_turn::Q && failedY==79*real_turn::Q,"failed L moved before any proof");
    obstacle[1][23]=false;obstacle[2][22]=false; // geometry becomes open
    scriptStepX=0;scriptStepY=0;
    for(int i=0;i<4;++i) {
        now+=4;observeFrame(now,0,false);
        need(cursor().x==failedX && cursor().y==failedY,
             "zero-delta frame revived a failed L after the geometry opened");
    }
    std::printf("failure_zero cursor=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    // A genuinely new native displacement may start a fresh L (and must not
    // be confused with replaying the failed one).
    f<float>(npc,0x338)+=1.0f;f<float>(npc,0x33c)+=1.0f;
    now+=4;observeFrame(now,4,false);
    need(cursor().x>failedX || cursor().y>failedY,"fresh delta did not start a new L after the failure");
    endCase();
}

// 19. A region-prepare failure revokes the unpublished pose and the pending
// continuation token. Restoring the prepared region and sending a zero-delta
// frame must not consume the old goal; only a fresh moving delta may.
static void regionFailureNoRevive() {
    begin("corner_region_failure_no_revive",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=2;scriptStepY=1;
    unsigned now=1000;ticks(now,1);
    const int beforeX=cursor().x,beforeY=cursor().y;
    need(beforeX>900*real_turn::Q || beforeY>70*real_turn::Q,"region failure case never had a pending L");
    f<uintptr_t>(testFinder,0x24)=0; // prepareAutonomyRegion owner mismatch
    now+=16;observeFrame(now,16,false);
    const int failedX=cursor().x,failedY=cursor().y;
    std::printf("region_failure failed=(%.3f,%.3f) reason=%u\n",
        double(failedX)/real_turn::Q,double(failedY)/real_turn::Q,unsigned(cursor().reason));
    need(failedX==beforeX && failedY==beforeY,"region prepare failure moved the published pose");
    f<uintptr_t>(testFinder,0x24)=reinterpret_cast<uintptr_t>(game)+0x1310;
    now+=4;observeFrame(now,0,false);
    need(cursor().x==failedX && cursor().y==failedY,
         "zero-delta frame revived a region-failed pending goal");
    f<float>(npc,0x338)+=1.0f;f<float>(npc,0x33c)+=0.5f;
    now+=4;observeFrame(now,4,false);
    need(cursor().x>failedX || cursor().y>failedY,"fresh delta after region failure did not resume");
    endCase();
}

// 20. A 0ms draw must apply the same pending-continuation boundaries as a
// positive interval. NoTarget, invalid native coordinates and a failed
// region prepare each drop the old goal; restoring the state must not let a
// zero-delta frame revive it. A fresh qualified displacement is required.
static void zeroClockBoundariesDropPending() {
    begin("corner_zero_clock_notarget_drop",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=2;scriptStepY=1;
    unsigned now=1000;ticks(now,1);
    const int pendingX=cursor().x,pendingY=cursor().y;
    need(pendingX>900*real_turn::Q || pendingY>70*real_turn::Q,
         "0ms NoTarget case never had a pending L");
    f<float>(player,0x338)=std::nanf("");
    observeFrame(now,0,false); // same-clock draw with an invalid local target
    f<float>(player,0x338)=900;
    need(cursor().x==pendingX && cursor().y==pendingY,"0ms NoTarget draw moved the cursor");
    now+=16;observeFrame(now,0,false); // target recovered, native delta still zero
    std::printf("zero_clock_notarget recovered=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().x==pendingX && cursor().y==pendingY,
         "recovered target revived a 0ms NoTarget pending goal");
    for(int i=0;i<2;++i) {
        observeFrame(now,0,false);
        need(cursor().x==pendingX && cursor().y==pendingY,
             "duplicate zero-delta frame revived the 0ms NoTarget goal");
    }
    f<float>(npc,0x338)+=1.0f;f<float>(npc,0x33c)+=0.5f;
    now+=4;observeFrame(now,4,false);
    need(cursor().x>pendingX || cursor().y>pendingY,
         "fresh delta after 0ms NoTarget did not start a new L");
    endCase();

    begin("corner_zero_clock_invalid_native_drop",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=2;scriptStepY=1;
    now=1000;ticks(now,1);
    const int validX=cursor().x,validY=cursor().y;
    need(validX>900*real_turn::Q || validY>70*real_turn::Q,
         "0ms invalid-native case never had a pending L");
    const float savedY=f<float>(npc,0x33c);
    f<float>(npc,0x33c)=std::nanf("");
    // The normal sprite validator rejects a NaN base before the turn path.
    // Call the real draw entry directly, as the V1 invalid-coordinate case
    // does, so this still exercises the0ms autonomy boundary.
    int invalidX=0,invalidY=0;
    need(real_turn::strictAutonomyDraw(*own(),now,&invalidX,&invalidY),
         "0ms invalid-native draw was rejected");
    f<float>(npc,0x33c)=savedY;
    now+=16;observeFrame(now,0,false); // pose recovered, native delta still zero
    std::printf("zero_clock_native recovered=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().x==validX && cursor().y==validY,
         "recovered native coordinate revived a 0ms invalid-pose goal");
    f<float>(npc,0x338)+=1.0f;f<float>(npc,0x33c)+=0.5f;
    now+=4;observeFrame(now,4,false);
    need(cursor().x>validX || cursor().y>validY,
         "fresh delta after 0ms invalid native did not start a new L");
    endCase();

    begin("corner_zero_clock_region_failure_drop",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=2;scriptStepY=1;
    now=1000;ticks(now,1);
    const int regionX=cursor().x,regionY=cursor().y;
    need(regionX>900*real_turn::Q || regionY>70*real_turn::Q,
         "0ms region case never had a pending L");
    f<uintptr_t>(testFinder,0x24)=0; // prepareAutonomyRegion owner mismatch
    observeFrame(now,0,false); // same-clock draw with a failed region prepare
    f<uintptr_t>(testFinder,0x24)=reinterpret_cast<uintptr_t>(game)+0x1310;
    now+=16;observeFrame(now,0,false); // region recovered, native delta still zero
    std::printf("zero_clock_region recovered=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().x==regionX && cursor().y==regionY,
         "recovered region revived a 0ms region-failed pending goal");
    f<float>(npc,0x338)+=1.0f;f<float>(npc,0x33c)+=0.5f;
    now+=4;observeFrame(now,4,false);
    need(cursor().x>regionX || cursor().y>regionY,
         "fresh delta after 0ms region failure did not start a new L");
    endCase();

    // Positive-elapsed invalid native: the same boundary must drop the
    // pending goal, not only the0ms path.
    begin("corner_native_positive_invalid_drop",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=2;scriptStepY=1;
    now=1000;ticks(now,1);
    const int positiveX=cursor().x,positiveY=cursor().y;
    need(positiveX>900*real_turn::Q || positiveY>70*real_turn::Q,
         "positive invalid-native case never had a pending L");
    const float positiveSavedY=f<float>(npc,0x33c);
    f<float>(npc,0x33c)=std::nanf("");
    int positiveDrawX=0,positiveDrawY=0;
    need(real_turn::strictAutonomyDraw(*own(),now+16,&positiveDrawX,&positiveDrawY),
         "positive invalid-native draw was rejected");
    f<float>(npc,0x33c)=positiveSavedY;
    now+=16;observeFrame(now,0,false);
    std::printf("positive_invalid recovered=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().x==positiveX && cursor().y==positiveY,
         "recovered native coordinate revived a positive invalid-pose goal");
    f<float>(npc,0x338)+=1.0f;f<float>(npc,0x33c)+=0.5f;
    now+=4;observeFrame(now,4,false);
    need(cursor().x>positiveX || cursor().y>positiveY,
         "fresh delta after positive invalid native did not start a new L");
    endCase();

    // Positive control: a valid pending L must survive duplicate same-clock
    // draws and continue on the next positive-interval zero-delta frame.
    begin("corner_zero_clock_keeps_valid_pending",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,70*real_turn::Q);
    f<float>(npc,0x3b0)=0.5f;
    scriptStepX=2;scriptStepY=1;
    now=1000;ticks(now,1);
    const int keptX=cursor().x,keptY=cursor().y;
    need(keptX>900*real_turn::Q || keptY>70*real_turn::Q,
         "0ms positive control never had a pending L");
    observeFrame(now,0,false);
    observeFrame(now,0,false);
    need(cursor().x==keptX && cursor().y==keptY,"duplicate 0ms draws moved the cursor");
    now+=16;observeFrame(now,0,false);
    std::printf("zero_clock_kept after=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().x>keptX || cursor().y>keptY,
         "valid pending goal was dropped by duplicate 0ms draws");
    endCase();
}

// 21. Finite guard for a correcting owner: a real ordinary witness opens
// correcting==1, then a NaN/Inf native pose must not become the autonomyQ10
// (0,0) host. With a full-map activity region and a reachable finder, the
// private cursor must hold still; no new permission is granted while the
// native pose is invalid. A later valid ordinary witness must still recover
// through the original rules.
static void sample(unsigned now,bool moving,real_turn::NativeSampleSource source,float afterX,float afterY) {
    f<uint32_t>(game,0x4b48)=now;
    real_turn::TickObservationIdentity before={},after={};
    need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),before),"before observation was invalid");
    f<int>(ctl,0x1c)=moving;f<unsigned>(ctl,0x3c)++;
    f<float>(npc,0x338)=afterX;f<float>(npc,0x33c)=afterY;
    need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),after),"after observation was invalid");
    need(real_turn::strictAutonomyTick(*own(),before,after,source),"private sample was rejected");
    syncSprite();
}
static void invalidNativeCorrectionHolds() {
    begin("corner_invalid_native_correction_holds",100,100);
    f<float>(player,0x338)=20;f<float>(player,0x33c)=100;
    setRegion(0,39,0,39); // full map, so the clamped (0,0) target is reachable
    setCursor(60*real_turn::Q,100*real_turn::Q); // 40px outside30
    sample(1000,true,real_turn::NativeSampleSource::Normal,100,100);
    need(cursor().correcting,"ordinary witness did not open correcting");
    const int startX=cursor().x,startY=cursor().y;
    // NaN pose, positive-elapsed real draw entry.
    f<float>(npc,0x338)=std::nanf("");f<float>(npc,0x33c)=std::nanf("");
    int drawX=0,drawY=0;
    need(real_turn::strictAutonomyDraw(*own(),1008,&drawX,&drawY),
         "NaN native draw was rejected");
    const int nanX=cursor().x,nanY=cursor().y;
    std::printf("finite_nan cursor=(%.3f,%.3f) start=(%.3f,%.3f) correcting=%u reason=%u\n",
        double(nanX)/real_turn::Q,double(nanY)/real_turn::Q,
        double(startX)/real_turn::Q,double(startY)/real_turn::Q,
        unsigned(cursor().correcting),unsigned(cursor().reason));
    need(nanX==startX && nanY==startY,"NaN native was clamped to (0,0) and moved the correcting cursor");
    need(cursor().correcting,"NaN native silently changed the correction mode");
    // Inf pose, positive-elapsed real draw entry.
    f<float>(npc,0x338)=std::numeric_limits<float>::infinity();
    f<float>(npc,0x33c)=std::numeric_limits<float>::infinity();
    need(real_turn::strictAutonomyDraw(*own(),1016,&drawX,&drawY),
         "Inf native draw was rejected");
    const int infX=cursor().x,infY=cursor().y;
    std::printf("finite_inf cursor=(%.3f,%.3f) correcting=%u reason=%u\n",
        double(infX)/real_turn::Q,double(infY)/real_turn::Q,
        unsigned(cursor().correcting),unsigned(cursor().reason));
    need(infX==startX && infY==startY,"Inf native was clamped to (0,0) and moved the correcting cursor");
    // Valid recovery: the original ordinary witness must still steer toward
    // the actual host pose, not the invalid (0,0) clamp. Restore the valid
    // pose before the witness identity read (the invalid pose is not a
    // readable observation).
    f<float>(npc,0x338)=100;f<float>(npc,0x33c)=100;
    sample(1016,true,real_turn::NativeSampleSource::Normal,100,100);
    need(cursor().correcting,"valid recovery lost the ordinary-witness correction");
    observeFrame(1024,0,false);
    std::printf("finite_recover cursor=(%.3f,%.3f) host=(100.000,100.000)\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q);
    need(cursor().x>startX,"valid recovery did not steer back toward the real host pose");
    need(cursor().x<=100*real_turn::Q,"valid recovery overshot the real host pose");
    endCase();
}

// 22. An invalid native hold must consume the elapsed catch-up decay like a
// blocked interval: extraSpeed>0 is reduced by the same 100ms rule, never
// banked for the recovery; a0ms invalid call decays nothing; an ordinary
// witness whose live pose became invalid must not update authorityTick.
static void invalidNativeHoldDecaysCatchup() {
    begin("corner_invalid_native_hold_decays",100,100);
    f<float>(player,0x338)=20;f<float>(player,0x33c)=100;
    setRegion(0,39,0,39);
    setCursor(60*real_turn::Q,100*real_turn::Q);
    sample(1000,true,real_turn::NativeSampleSource::Normal,100,100);
    need(cursor().correcting,"extraSpeed case did not establish correcting");
    auto& a=cursor();
    a.extraSpeed=80*real_turn::Q;
    const int startX=a.x,startY=a.y;
    const unsigned authority=a.authorityTick;
    // 0ms invalid draw: hold without decay.
    f<float>(npc,0x338)=std::nanf("");f<float>(npc,0x33c)=std::nanf("");
    int x=0,y=0;
    need(real_turn::strictAutonomyDraw(*own(),1000,&x,&y),"0ms invalid decay draw was rejected");
    need(a.x==startX && a.y==startY,"0ms invalid decay moved the cursor");
    need(a.extraSpeed==80*real_turn::Q,"0ms invalid decay consumed extraSpeed");
    // Valid ordinary witness identity, then the live pose becomes invalid
    // before strictAutonomyTick reads it. It must not rewrite authorityTick.
    f<float>(npc,0x338)=100;f<float>(npc,0x33c)=100;
    f<uint32_t>(game,0x4b48)=1100;
    real_turn::TickObservationIdentity before={},after={};
    need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),before),"before observation was invalid");
    f<int>(ctl,0x1c)=1;f<unsigned>(ctl,0x3c)++;
    need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),after),"after observation was invalid");
    f<float>(npc,0x338)=std::nanf("");f<float>(npc,0x33c)=std::nanf("");
    need(real_turn::strictAutonomyTick(*own(),before,after,real_turn::NativeSampleSource::Normal),
         "invalid-pose ordinary witness was rejected");
    need(a.x==startX && a.y==startY,"invalid ordinary witness moved the cursor");
    need(a.authorityTick==authority,"invalid ordinary witness rewrote authorityTick");
    std::printf("finite_decay extra_before=80.000 extra_after=%.3f authority_same=%u\n",
        double(a.extraSpeed)/real_turn::Q,unsigned(a.authorityTick==authority));
    need(a.extraSpeed==30*real_turn::Q,"100ms invalid hold did not consume50Q of catch-up speed");
    // Valid recovery through the original ordinary witness. The decayed
    // catch-up must not be re-banked; the cursor moves toward the real host.
    f<float>(npc,0x338)=100;f<float>(npc,0x33c)=100;
    sample(1100,true,real_turn::NativeSampleSource::Normal,100,100);
    need(cursor().correcting,"valid recovery lost correcting");
    observeFrame(1108,0,false);
    std::printf("finite_decay_recover cursor=(%.3f,%.3f) extra=%.3f host=(100.000,100.000)\n",
        double(a.x)/real_turn::Q,double(a.y)/real_turn::Q,double(a.extraSpeed)/real_turn::Q);
    need(a.x>startX,"valid recovery did not move toward the real host");
    need(a.x<=100*real_turn::Q,"valid recovery overshot the real host");
    endCase();
}

#ifdef QQT_CORNER_ENTRY_TEST
int historicalCornerSuite() {
#else
int main() {
#endif
    static_assert(sizeof(void*)==4,"fixture must be x86");
    std::puts("peer_nopath_corner_recovery: offline harness over the real turn_* sources");
    legalLCompletesInDraw();frameChordBlocksCorner();cornerPocketNoMotion();
    aroundBlockedCornerMoves();tinyPerpendicularContinues();fourWayLSequence();
    zeroDeltaKeepsWaypoint();sameClockPendingL();cadenceAccumulation();
    stopDropsPending();largeDeltaDropsPending();aheadStepNoBypass();
    staleAndGapDropsPending();native44DropsPending();regionEditDropsPending();
    explicitResetsPose();over30NoFollow();
    failureThenZeroNoRevive();regionFailureNoRevive();
    zeroClockBoundariesDropPending();invalidNativeCorrectionHolds();invalidNativeHoldDecaysCatchup();
    need(finderAllocations==finderReleases,"global finder allocation leak");
    std::printf("finder calls=%u alloc=%u free=%u\n",finderCalls,finderAllocations,finderReleases);
    std::printf("checks=%u failures=%u\n",checks,failures);
    return failures?1:0;
}
