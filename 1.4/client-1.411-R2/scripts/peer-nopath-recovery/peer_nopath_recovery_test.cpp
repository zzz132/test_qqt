// Offline product-path regression for the formal 1.31 NoPath/native-continuation
// candidate (peer-nopath-recovery-20261114).
//
// Scope: this harness compiles the real turn_receive.cpp / turn_draw.cpp /
// turn_predict.cpp / turn_autonomy.h pipeline from the tree given by -I. The
// native tick, plain advance, pathfinder, path free and region-prepare entries
// are owned stand-ins (named below). It is NOT a game, packet, map-collision or
// network acceptance; no Client.exe and no real actor memory are involved.
//
// The finder stand-in is a real BFS over the same 40x40 (column,row) grid and
// enforces the same region rectangle and walls. It is deliberately not an
// always-succeeding or empty finder: the failed cases below require it to
// reject out-of-region cells and blocked cells.
//
// The same file compiles against the frozen AF baseline and the candidate.
// The outside-region movement assertion is unconditional, so the frozen AF
// baseline must fail it; candidate-only diagnostics are guarded by the macro
// defined by the candidate header.
#define main HistoricalAnchorCasesNotInvoked
#include "turn_anchor_fixture.h"
#undef main

static int regionMinCol=12,regionMaxCol=23,regionMinRow=1,regionMaxRow=11;
static unsigned char regionBytes[12]={12,1,0,23,1,0,23,11,0,12,11,0};
static unsigned char preparedRegion[64];
static bool obstacle[40][40];
static bool finderBlocked;
static unsigned finderCalls,finderAllocations,finderReleases;
static unsigned caseFailures;
static int scriptStepX,scriptStepY;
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
    region.begin=regionBytes;region.end=region.capacity=regionBytes+sizeof regionBytes;
}
static void setRegion(int minCol,int maxCol,int minRow,int maxRow) {
    regionMinCol=minCol;regionMaxCol=maxCol;regionMinRow=minRow;regionMaxRow=maxRow;
    const unsigned char rectangle[12]={static_cast<unsigned char>(minCol),static_cast<unsigned char>(minRow),0,
        static_cast<unsigned char>(maxCol),static_cast<unsigned char>(minRow),0,
        static_cast<unsigned char>(maxCol),static_cast<unsigned char>(maxRow),0,
        static_cast<unsigned char>(minCol),static_cast<unsigned char>(maxRow),0};
    std::memcpy(regionBytes,rectangle,sizeof rectangle);
}
static void QQT_ROUTE_CALL scriptedAdvance(uintptr_t controller,int elapsed) {
    ++nativeAdvances;
    if(elapsed>0) {
        f<float>(npc,0x338)+=static_cast<float>(scriptStepX);
        f<float>(npc,0x33c)+=static_cast<float>(scriptStepY);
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

// 1. The observed shape: player is one row below the actor's region, native
// walks down inside the region, and the old local route has no first edge.
// AF freezes the private cursor; the candidate may consume only the observed
// small native delta, preserving the display-vs-native offset and proving the
// translated leg through the same finder.
static void outsideRegionContinuation() {
    begin("nopath_outside_region_native_continuation",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500; // cell (22,12) outside
    setCursor(900*real_turn::Q,110461); // observed display y=107.872
    const int startY=cursor().y;
    const int startOffset=startY-static_cast<int>(f<float>(npc,0x33c)*real_turn::Q);
    const unsigned startCalls=cursor().finderCalls;
    unsigned now=1000;ticks(now,24);
    const int nativeY=static_cast<int>(f<float>(npc,0x33c)*real_turn::Q);
    const int endOffset=cursor().y-nativeY;
    std::printf("outside_region native_y=%.3f display_y=%.3f offset_start=%d offset_end=%d calls=%u reason=%u\n",
        double(f<float>(npc,0x33c)),double(cursor().y)/real_turn::Q,startOffset,endOffset,
        cursor().finderCalls,unsigned(cursor().reason));
    need(cursor().y>startY+8*real_turn::Q,"outside-region display did not consume native motion");
    need(endOffset<=4*real_turn::Q,"display led the native after it had passed");
    need(real_turn::absint(endOffset)<real_turn::absint(startOffset),
         "display did not converge toward the current native pose");
    need(cursor().reason!=real_turn::AutonomyReason::NoPath,
         "outside-region continuation still reports NoPath while native moves");
    need(cursor().finderCalls>startCalls,"continuation did not prove its leg through the finder");
    need(finderAllocations==finderReleases,"outside-region continuation leaked a finder path");
    endCase();
}

// 2. An ordinary in-region target still uses the existing grid route. This
// guards against the continuation taking over when the player is reachable.
static void ordinaryStraightPath() {
    begin("nopath_ordinary_straight_path",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=140; // cell (22,3) inside
    setCursor(900*real_turn::Q,100*real_turn::Q);
    const int startY=cursor().y;
    unsigned now=1000;ticks(now,10);
    std::printf("ordinary_straight display_y=%.3f native_y=%.3f reason=%u\n",
        double(cursor().y)/real_turn::Q,double(f<float>(npc,0x33c)),unsigned(cursor().reason));
    need(cursor().y>startY+8*real_turn::Q,"ordinary in-region route did not move");
    need(cursor().reason!=real_turn::AutonomyReason::NoPath,"ordinary in-region route reported NoPath");
    need(finderCalls>0,"ordinary route never queried the owned finder");
    need(finderAllocations==finderReleases,"ordinary route leaked a finder path");
    endCase();
}

// 3. A blocked cell between the cursor and the translated native target must
// stop the continuation. The NoPath gate is not removed just because the
// player target is outside the region.
static void wallBlocksContinuation() {
    begin("nopath_wall_blocks_native_continuation",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,110461);
    obstacle[3][22]=true; // the passing native/display would enter this cell
    const unsigned calls=finderCalls;
    unsigned now=1000;ticks(now,24);
    std::printf("wall_block display_y=%.3f cell=%d reason=%u calls=%u\n",
        double(cursor().y)/real_turn::Q,real_turn::cell(cursor().y),unsigned(cursor().reason),finderCalls);
    need(real_turn::cell(cursor().y)<=2,"continuation crossed the blocked cell");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"blocked continuation lost NoPath");
    need(finderCalls>calls,"blocked continuation never exercised the finder");
    need(finderAllocations==finderReleases,"blocked continuation leaked a finder path");
    endCase();
}

// 4. A dead-end pocket: the native target is inside the region but separated
// by a wall from the current cursor. The translated leg must not be accepted
// and no allocation may survive.
static void deadEndBlocksContinuation() {
    begin("nopath_dead_end_blocks_native_continuation",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,110461);
    for(int col=20;col<=23;++col) obstacle[3][col]=true;
    obstacle[4][23]=true;obstacle[5][23]=true;
    unsigned now=1000;ticks(now,24);
    std::printf("dead_end display_y=%.3f cell=%d reason=%u alloc=%u free=%u\n",
        double(cursor().y)/real_turn::Q,real_turn::cell(cursor().y),unsigned(cursor().reason),
        finderAllocations,finderReleases);
    need(real_turn::cell(cursor().y)<=2,"dead-end continuation crossed the wall");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"dead-end continuation lost NoPath");
    need(finderAllocations==finderReleases,"dead-end continuation leaked a finder path");
    endCase();
}

// 5. Several native ticks without a draw cannot replay their elapsed interval
// at the next draw. The draw must publish the cursor accumulated by the ticks
// once, and a duplicate same-clock draw must not move it again.
static void multipleTicksThenDraw() {
    begin("nopath_multiple_ticks_then_draw",900,78);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,110461);
    const int startY=cursor().y;
    unsigned now=1000;
    for(int i=0;i<18;++i) {
        now+=16;f<uint32_t>(game,0x4b48)=now;
        real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),16);syncSprite();
    }
    const int tickY=cursor().y;
    const unsigned tickCalls=cursor().finderCalls;
    const Pose drawn=observeFrame(now,0,false);
    std::printf("ticks_then_draw tick_y=%.3f draw=(%d,%d) calls=%u\n",
        double(tickY)/real_turn::Q,drawn.x,drawn.y,cursor().finderCalls);
    need(tickY>startY+4*real_turn::Q,"eighteen native ticks did not advance the private cursor");
    need(cursor().y==tickY,"draw with no elapsed re-integrated native time");
    need(drawn.x==real_turn::pixel(cursor().x) && drawn.y==real_turn::pixel(cursor().y),
         "draw did not publish the accumulated private cursor");
    need(cursor().finderCalls==tickCalls,"draw duplicated the existing edge proof");
    observeFrame(now,0,false);
    need(cursor().y==tickY,"duplicate same-clock draw advanced the cursor");
    endCase();
}

// 6. Stop must not inherit the moving continuation. The stopped policy keeps
// its existing spatial handling and does not consume a new native delta.
static void stopReleasesContinuation() {
    begin("nopath_stop_releases_continuation",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    unsigned now=1000;ticks(now,4);
    const int before=cursor().y;
    need(before>80*real_turn::Q,"stop case never had a moving continuation to settle");
    f<int>(ctl,0x1c)=0;scriptStepY=0;
    now+=16;observeFrame(now,16);
    std::printf("stop release before=%.3f after=%.3f moving=%u reason=%u\n",
        double(before)/real_turn::Q,double(cursor().y)/real_turn::Q,
        unsigned(cursor().moving),unsigned(cursor().reason));
    need(!cursor().moving,"stop did not clear the moving owner");
    need(cursor().y==before,"moving continuation survived a native stop");
    endCase();
}

// 7. An explicit warp resets the private pose. No continuation may turn the
// explicit displacement into a local chase.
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
    begin("nopath_explicit_resets_pose",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    unsigned now=1000;ticks(now,2); // establish a pending native-pose follow edge
    const int before=cursor().y;
    need(before>80*real_turn::Q,"explicit case never established a continuation edge");
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&nativeTick);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&advance);
    queueOne(f<unsigned>(ctl,0x3c)+1,900,150,3,1,1);
    now+=16;observeFrame(now,0);
    std::printf("explicit before=%.3f cursor=(%.3f,%.3f) reason=%u correcting=%u\n",
        double(before)/real_turn::Q,double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        unsigned(cursor().reason),unsigned(cursor().correcting));
    need(cursor().x==900*real_turn::Q && cursor().y==150*real_turn::Q,
         "explicit displacement was turned into a private pose");
    need(cursor().reason==real_turn::AutonomyReason::Explicit,"explicit reason was lost");
    need(!cursor().correcting,"explicit warp started a correction");
    f<unsigned>(ctl,0x14)=0;f<uintptr_t>(ctl,0x10)=0;
    endCase();
}

// 8. A correction older than 250ms hands back the local route without moving.
// This is the existing AF authority-gate contract; the continuation is gated
// on !correcting and cannot bypass it.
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
static void expiredCorrectionReleases() {
    begin("nopath_expired_correction_releases",100,100);
    f<float>(player,0x338)=20;f<float>(player,0x33c)=100;
    setCursor(60*real_turn::Q,100*real_turn::Q);
    finderBlocked=true;
    sample(1000,true,real_turn::NativeSampleSource::Normal,100,100);
    need(cursor().correcting,"fresh outside sample did not open a correction");
    for(unsigned now=1008;now<=1248;now+=8)
        sample(now,true,real_turn::NativeSampleSource::Unknown,100,100);
    need(cursor().correcting,"correction expired before its 250ms window");
    const int frozen=cursor().x;
    sample(1251,true,real_turn::NativeSampleSource::Unknown,100,100);
    std::printf("expiry correcting=%u x=%.3f frozen=%.3f\n",unsigned(cursor().correcting),
        double(cursor().x)/real_turn::Q,double(frozen)/real_turn::Q);
    need(!cursor().correcting,"expired correction still steered the cursor");
    need(cursor().x==frozen,"expiry moved the cursor instead of releasing it");
    finderBlocked=false;
    endCase();
}

// 9. A same-address scene rebuild resets from native, not from the old cursor
// or the new continuation cache.
static void sceneRebuildResets() {
    begin("nopath_scene_rebuild_resets",300,100);
    f<float>(player,0x338)=20;f<float>(player,0x33c)=100;
    setCursor(200*real_turn::Q,100*real_turn::Q);
    f<float>(npc,0x338)=300;f<uint32_t>(game,0x4b48)=5;
    unsigned now=5;observeFrame(now,0);
    std::printf("scene_rebuild cursor=%.3f native=%.3f correcting=%u\n",
        double(cursor().x)/real_turn::Q,double(f<float>(npc,0x338)),unsigned(cursor().correcting));
    need(cursor().x==300*real_turn::Q,"same-address scene rebuild inherited the old cursor");
    need(!cursor().correcting,"scene rebuild inherited correction");
    endCase();
}

// 10. A region edit must invalidate the cached outside-target proof. Before
// the edit the player row is outside (continuation follows native down); after
// extending the region upward to include it, the local route must go up.
static void regionChangeInvalidatesOutsideProof() {
    begin("nopath_region_change_invalidates_outside",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=20; // cell (22,0), above
    setCursor(900*real_turn::Q,80*real_turn::Q); // behind the native, so it follows down
    unsigned now=1000;ticks(now,4);
    const int before=cursor().y;
    const int nativeBefore=static_cast<int>(f<float>(npc,0x33c)*real_turn::Q);
    setRegion(12,23,0,11); // now row 0 is inside the activity region
    now+=16;observeFrame(now,16);
    std::printf("region_change before=%.3f after=%.3f native_before=%.3f\n",
        double(before)/real_turn::Q,double(cursor().y)/real_turn::Q,double(nativeBefore)/real_turn::Q);
    need(cursor().y<before,"region change did not hand the target back to the local route");
    need(cursor().reason!=real_turn::AutonomyReason::NoPath,"local route after region change reported NoPath");
    endCase();
}


// 11. A native movement observed on a same-clock call is pending: repeated
// 0ms draws must not consume it. A later 4/8/16ms call must still use it.
// This is the same-clock native/tick/draw ordering that the old lastNative
// update-at-entry lost before the !elapsed early return.
static void sameClockPendingNative() {
    begin("nopath_same_clock_pending_native",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500; // outside region
    setCursor(900*real_turn::Q,80*real_turn::Q); // behind native, open corridor
    scriptStepY=4;
    f<float>(npc,0x33c)=104.0f; // one native step observed at the same clock
    f<uint32_t>(game,0x4b48)=1000;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0); // native +4 at 0ms
    syncSprite();
    const int afterZero=cursor().y;
    need(afterZero==80*real_turn::Q,"0ms native tick moved the cursor");
    for(int i=0;i<4;++i) observeFrame(1000,0,false); // repeated 0ms draws
    need(cursor().y==afterZero,"0ms draws consumed the pending native displacement");
    f<uint32_t>(game,0x4b48)=1004;
    observeFrame(1004,0,false); // 4ms draw, no native tick
    const int after4=cursor().y;
    std::printf("same_clock after0=%.3f after4=%.3f clock=%u native=%d reason=%u correct=%u region=%u edge=%u calls=%u\n",
        double(afterZero)/real_turn::Q,double(after4)/real_turn::Q,cursor().clock,
        static_cast<int>(f<float>(npc,0x33c)*real_turn::Q),
        unsigned(cursor().reason),unsigned(cursor().correcting),unsigned(cursor().regionKnown),
        unsigned(cursor().edge),cursor().finderCalls);
    need(after4>afterZero,"4ms draw lost the pending native displacement");
    need(after4-afterZero<=2*real_turn::Q,"4ms draw overshot its speed interval");
    f<uint32_t>(game,0x4b48)=1012;
    observeFrame(1012,0,false);
    need(cursor().y>after4,"8ms follow did not continue");
    f<uint32_t>(game,0x4b48)=1028;
    observeFrame(1028,0,false);
    need(cursor().y>after4,"16ms follow did not continue");
    endCase();
}

// 12. 64/128/256Hz draw cadences over the same native movement must accumulate
// the same private travel. A per-tick remainder loss would make the slower
// cadence fall short; a replayed pending interval would make it overshoot.
static void cadenceAccumulation() {
    int end[3]={0,0,0};
    const unsigned cadence[3]={16,8,4};
    for(unsigned k=0;k<3;++k) {
        begin(k==0?"nopath_cadence64":k==1?"nopath_cadence128":"nopath_cadence256",900,100);
        f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
        setCursor(900*real_turn::Q,80*real_turn::Q);
        scriptStepY=2;
        // One native step before the first draw, so every cadence starts with
        // the same qualified motion instead of losing the pre-tick interval.
        f<float>(npc,0x33c)=102.0f;
        unsigned nativeDue=1032;
        for(unsigned elapsed=0;elapsed<128;elapsed+=cadence[k]) {
            const unsigned now=1000+elapsed+cadence[k];
            f<uint32_t>(game,0x4b48)=now;
            const bool nativeTick=now>=nativeDue;
            observeFrame(now,nativeTick?16:0,nativeTick);
            if(nativeTick) nativeDue+=16;
        }
        end[k]=cursor().y;
        std::printf("cadence dt=%u end=%.3f native=%.3f reason=%u edge=%u region=%u correct=%u calls=%u\n",cadence[k],double(end[k])/real_turn::Q,double(f<float>(npc,0x33c)),unsigned(cursor().reason),unsigned(cursor().edge),unsigned(cursor().regionKnown),unsigned(cursor().correcting),cursor().finderCalls);
        need(finderAllocations==finderReleases,"cadence case leaked a finder path");
        endCase();
    }
    need(real_turn::absint(end[0]-end[1])<=4*real_turn::Q,"64/128 cadence lost a remainder");
    need(real_turn::absint(end[0]-end[2])<=4*real_turn::Q,"64/256 cadence lost a remainder");
}

// 13. native44 must settle the pending continuation before the native
// correction takes over. No follow may survive into that branch.
static void native44Settles() {
    begin("nopath_native44_settles_continuation",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    unsigned now=1000;ticks(now,2); // establish a pending native-pose follow edge
    const int before=cursor().y;
    need(before>80*real_turn::Q,"native44 case never established a continuation edge");
    f<unsigned char>(ctl,0x44)=1;
    scriptStepY=2;
    now+=16;observeFrame(now,16);
    std::printf("native44 before=%.3f cursor=%.3f reason=%u\n",
        double(before)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().y==before,"native44 continuation survived into the correction branch");
    f<unsigned char>(ctl,0x44)=0;
    now+=16;observeFrame(now,16);
    need(cursor().y>before,"continuation did not resume after native44 cleared");
    endCase();
}

// 14. A zero-elapsed Stop settles the pending displacement; a later resume
// must not replay it as if the stopped interval were moving time.
static void stopSettlesPending() {
    begin("nopath_stop_settles_pending",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    scriptStepY=4;
    f<uint32_t>(game,0x4b48)=1000;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0); // pending +4
    syncSprite();
    f<int>(ctl,0x1c)=0;scriptStepY=0;
    f<uint32_t>(game,0x4b48)=1000;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0); // zero-elapsed stop
    syncSprite();
    const int stopped=cursor().y;
    std::printf("stop_pending stopped=%.3f reason=%u\n",double(stopped)/real_turn::Q,unsigned(cursor().reason));
    need(stopped==80*real_turn::Q,"zero-elapsed stop replayed the pending displacement");
    f<int>(ctl,0x1c)=1;
    f<uint32_t>(game,0x4b48)=1016;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),16);
    syncSprite();
    need(cursor().y==stopped,"resume replayed the stopped pending displacement");
    endCase();
}

// 15b. A two-axis native target must never create a native leg for the
// legacy axis integrator. It would add the same step to both axes, double the
// travel and leave the proved straight segment. Conservative rejection is the
// current product contract.
static void diagonalNativeLegRejected() {
    begin("nopath_diagonal_native_leg_rejected",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(890*real_turn::Q,90*real_turn::Q); // both axes differ from native
    f<float>(npc,0x33c)=102.0f; // native (900,102); distance15.6px
    f<uint32_t>(game,0x4b48)=1004;
    observeFrame(1004,0,false);
    need(cursor().x==890*real_turn::Q && cursor().y==90*real_turn::Q,
         "diagonal native leg moved the cursor");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"diagonal native leg lost NoPath");
    for(int i=1;i<=3;++i) {
        f<uint32_t>(game,0x4b48)=1004+i*4;
        observeFrame(1004+i*4,0,false);
        need(cursor().x==890*real_turn::Q && cursor().y==90*real_turn::Q,
             "zero-delta frame re-opened a rejected diagonal native leg");
    }
    std::printf("diagonal_leg cursor=(%.3f,%.3f) reason=%u\n",
        double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    endCase();
}

// 15c. After a valid vertical follow, a diagonal native offset (turn plus
// lateral correction) must stop the native leg rather than move both axes.
// This is an actual tick/draw sequence, not a direct setter call.
static void turnToDiagonalStops() {
    begin("nopath_turn_to_diagonal_stops",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    unsigned now=1000;ticks(now,2); // valid vertical native edge
    const int beforeY=cursor().y;
    need(beforeY>80*real_turn::Q,"turn case never established a vertical native edge");
    scriptStepX=2;scriptStepY=2;
    now+=16;observeFrame(now,16); // native moves to (902,106): both axes differ, small delta
    std::printf("turn_diagonal beforeY=%.3f cursor=(%.3f,%.3f) reason=%u\n",
        double(beforeY)/real_turn::Q,double(cursor().x)/real_turn::Q,double(cursor().y)/real_turn::Q,
        unsigned(cursor().reason));
    need(cursor().x==900*real_turn::Q,"diagonal turn moved the perpendicular axis");
    need(cursor().y==beforeY,"diagonal turn continued the old vertical leg");
    for(int i=1;i<=3;++i) {
        now+=4;observeFrame(now,0,false);
        need(cursor().x==900*real_turn::Q && cursor().y==beforeY,
             "zero-delta frame re-opened the diagonal turn");
    }
    endCase();
}

// 16. A moving delta that is under30px but exceeds the speed/elapsed proof
// must not be followed, and the next zero-delta frame must not bypass the
// rejection. A later small qualified motion may re-establish the follow.
static void largeDeltaNoZeroBypass() {
    begin("nopath_large_delta_zero_frame_rejected",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    f<float>(npc,0x33c)=108.0f; // 8px in one4ms interval; expected+4 is4.64px
    f<uint32_t>(game,0x4b48)=1004;
    observeFrame(1004,0,false);
    const int afterLarge=cursor().y;
    need(afterLarge==80*real_turn::Q,"oversized native delta was followed");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"oversized delta lost NoPath");
    f<uint32_t>(game,0x4b48)=1008;
    observeFrame(1008,0,false);
    std::printf("large_delta afterLarge=%.3f zero=%.3f reason=%u\n",
        double(afterLarge)/real_turn::Q,double(cursor().y)/real_turn::Q,unsigned(cursor().reason));
    need(cursor().y==80*real_turn::Q,"zero-delta frame bypassed the rejected large delta");
    f<float>(npc,0x33c)=109.5f; // 1.5px later; well inside the speed proof
    f<uint32_t>(game,0x4b48)=1012;
    observeFrame(1012,0,false);
    need(cursor().y>80*real_turn::Q,"a new qualified motion did not re-establish the follow");
    endCase();
}

// 17. A cursor ahead of the native must not be steered by a forward native
// step, and the following 4ms zero-delta frames must not re-open a target
// behind the cursor. The local target is outside the region, so a rejected
// follow must remain NoPath rather than publish reverse motion.
static void aheadStepNoZeroBypass() {
    begin("nopath_ahead_step_zero_frames_rejected",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,108*real_turn::Q); // ahead of native100
    scriptStepY=2;
    f<uint32_t>(game,0x4b48)=1016;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),16);
    syncSprite();
    const int afterStep=cursor().y;
    need(afterStep==108*real_turn::Q,"forward native step moved an already-ahead cursor");
    need(cursor().reason==real_turn::AutonomyReason::NoPath,"ahead step lost NoPath");
    for(int i=1;i<=3;++i) {
        f<uint32_t>(game,0x4b48)=1016+i*4;
        observeFrame(1016+i*4,0,false);
        need(cursor().y==108*real_turn::Q,"zero-delta frame bypassed the ahead rejection");
        need(cursor().reason==real_turn::AutonomyReason::NoPath,"zero-delta frame moved without a proved target");
    }
    std::printf("ahead_step afterStep=%.3f after3=%.3f\n",
        double(afterStep)/real_turn::Q,double(cursor().y)/real_turn::Q);
    endCase();
}

// 18. The existing gap/stale boundaries must settle and drop a pending
// native leg; a later zero-delta frame must not publish it.
static void gapAndStaleFrames() {
    begin("nopath_stale_frame_stops",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    unsigned now=1000;ticks(now,1); // native102 creates a vertical edge
    while(now<1264) {now+=16;observeFrame(now,0,false);} // no native tick
    now=1280;observeFrame(now,0,false); // now-nativeTick=264
    need(cursor().reason==real_turn::AutonomyReason::Stale,"stale native tick did not stop the frame");
    const int stale=cursor().y;
    now=1284;observeFrame(now,0,false);
    need(cursor().y==stale,"stale interval published motion");
    endCase();

    begin("nopath_clock_gap_stops",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    now=1000;ticks(now,1);
    const int before=cursor().y;
    now+=128;observeFrame(now,0,false);
    need(cursor().reason==real_turn::AutonomyReason::ClockGap,"long frame did not take the clock-gap rule");
    need(cursor().y==before,"clock gap replayed a pending segment");
    now+=4;observeFrame(now,0,false);
    need(cursor().y==before,"zero-delta after gap re-opened a target");
    endCase();
}

// 19. The finite/range guard must keep an invalid native coordinate out of
// the fallback and out of the integer conversion. This calls the product draw
// entry directly because the normal sprite validator would reject it earlier.
static void invalidNativeCoordGuard() {
    begin("nopath_invalid_native_coord_guard",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    unsigned now=1000;ticks(now,1);
    const int before=cursor().y;
    real_turn::Track* t=own();
    f<float>(npc,0x33c)=std::nanf("");
    int x=0,y=0;
    const bool first=real_turn::strictAutonomyDraw(*t,now+4,&x,&y);
    const bool second=real_turn::strictAutonomyDraw(*t,now+8,&x,&y);
    std::printf("invalid_native drawn=%u,%u cursor=%.3f\n",unsigned(first),unsigned(second),
        double(cursor().y)/real_turn::Q);
    need(cursor().y==before,"invalid native coordinate published motion");
    f<float>(npc,0x33c)=102.0f;syncSprite();
    endCase();
}

static int sameClockSequence(bool zeroDraws) {
    begin(zeroDraws?"nopath_same_clock_control_zero":"nopath_same_clock_control_plain",900,100);
    f<float>(player,0x338)=900;f<float>(player,0x33c)=500;
    setCursor(900*real_turn::Q,80*real_turn::Q);
    f<float>(npc,0x33c)=104.0f; // one native step observed at the same clock
    f<uint32_t>(game,0x4b48)=1000;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
    syncSprite();
    if(zeroDraws) for(int i=0;i<4;++i) observeFrame(1000,0,false);
    for(unsigned t=4;t<=28;t+=8) observeFrame(1000+t,0,false);
    return cursor().y;
}
// 15. The same native step with and without repeated 0ms draws must produce
// the same final cursor. This distinguishes "pending interval is not replayed"
// from both "0ms draw consumed it" and "each draw re-applied it".
static void sameClockNoReplay() {
    const int withZero=sameClockSequence(true);
    const int without=sameClockSequence(false);
    std::printf("same_clock_control with0=%.3f without=%.3f\n",
        double(withZero)/real_turn::Q,double(without)/real_turn::Q);
    need(withZero==without,"0ms draws replayed or lost the pending interval");
    need(withZero>80*real_turn::Q,"neither same-clock sequence followed the pending native step");
    endCase();
}

int main() {
    static_assert(sizeof(void*)==4,"fixture must be x86");
    std::puts("peer_nopath_recovery: offline harness over the real turn_* sources");
    outsideRegionContinuation();ordinaryStraightPath();wallBlocksContinuation();
    deadEndBlocksContinuation();multipleTicksThenDraw();stopReleasesContinuation();
    explicitResetsPose();expiredCorrectionReleases();sceneRebuildResets();
    regionChangeInvalidatesOutsideProof();diagonalNativeLegRejected();turnToDiagonalStops();
    largeDeltaNoZeroBypass();aheadStepNoZeroBypass();
    sameClockPendingNative();sameClockNoReplay();gapAndStaleFrames();invalidNativeCoordGuard();
    cadenceAccumulation();native44Settles();stopSettlesPending();
    need(finderAllocations==finderReleases,"global finder allocation leak");
    std::printf("finder calls=%u alloc=%u free=%u\n",finderCalls,finderAllocations,finderReleases);
    std::printf("checks=%u failures=%u\n",checks,failures);
    return failures?1:0;
}
