// Offline regression for the formal1.31 peer-autonomy receive gate.
//
// Scope: this harness compiles the real turn_receive.cpp/turn_draw.cpp/
// turn_predict.cpp/turn_autonomy.h pipeline of the tree given by -I and
// replaces only the already-declared native scalars (0x5d09d6 tick,
// 0x5d13c2 advance, 0x5f10d3 finder, 0x5f0c8a region prepare). It is NOT a
// game, packet or network acceptance: no Client.exe, no real actor memory.
//
// Every case is written against observable autonomy state that exists in the
// unmodified1.31 source, so the same file compiles and runs on both the frozen
// baseline and the candidate. `QQT_AUTONOMY_AUTHORITY_GATE` is defined by the
// candidate header and only adds field-level assertions (authorityTick).
#define main HistoricalAnchorCasesNotInvoked
#include "turn_anchor_fixture.h"
#undef main

static unsigned finderAllocations,finderReleases,finderCalls;
static bool finderBlocked;
static void QQT_ROUTE_CALL heldAdvance(uintptr_t,int);
static real_turn::Track* own();
static real_turn::AutonomyEntry& cursor();

static int QQT_ROUTE_CALL gatedFinder(uintptr_t,const unsigned char* from,const unsigned char* to,
                                      real_turn::NativePath* path) {
    ++finderCalls;
    if(finderBlocked || (from[0]==to[0] && from[1]==to[1])) return 0;
    // Native point ABI: byte0=column, byte1=row.
    const unsigned char direction=from[0]<to[0]?0:from[0]>to[0]?2:from[1]>to[1]?1:3;
    path->begin=static_cast<unsigned char*>(std::malloc(3));
    if(!path->begin) return 0;
    ++finderAllocations;
    path->begin[0]=from[0];path->begin[1]=from[1];path->begin[2]=direction;
    path->end=path->capacity=path->begin+3;return 1;
}
static void __cdecl gatedFree(void* p) {
    if(p) ++finderReleases;
    std::free(p);
}
// Stand-in for5f0c8a: copy the source polygon into finder+14, or build the
// default map rectangle for the source-empty case. The product code calls the
// real address; nothing here writes the prepared copy by itself.
static unsigned char gateRegion[12]={0,0,0,39,0,0,39,39,0,0,39,0};
static unsigned char preparedGateRegion[64];
static void QQT_ROUTE_CALL gatePrepareRegion(uintptr_t object,const real_turn::NativePath* source) {
    auto& output=real_turn::field<real_turn::NativePath>(object,0x14);
    unsigned length=source->begin?unsigned(source->end-source->begin):0;
    if(length && length<=sizeof preparedGateRegion) std::memcpy(preparedGateRegion,source->begin,length);
    else if(!length) {std::memcpy(preparedGateRegion,gateRegion,sizeof gateRegion);length=12;}
    output={};output.begin=preparedGateRegion;output.end=output.capacity=preparedGateRegion+length;
}
// A finder object with room for the verified +0x24 scene owner. The frozen
// fixture provides one word, so the test owns this scalar container.
static uintptr_t gateFinder[10];

static void wire() {
    real_turn::testPathfind=reinterpret_cast<uintptr_t>(&gatedFinder);
    real_turn::testPathFree=reinterpret_cast<uintptr_t>(&gatedFree);
    real_turn::testPrepareRegion=reinterpret_cast<uintptr_t>(&gatePrepareRegion);
    real_turn::testMapColumns=real_turn::testMapRows=40;
    vtable[1]=reinterpret_cast<uintptr_t>(&gatedFinder);
    std::memset(gateFinder,0,sizeof gateFinder);
    gateFinder[0]=reinterpret_cast<uintptr_t>(vtable);
    f<uintptr_t>(gateFinder,0x24)=reinterpret_cast<uintptr_t>(game)+0x1310;
    f<uintptr_t>(npc,0x8f8)=reinterpret_cast<uintptr_t>(gateFinder);
    auto& region=f<real_turn::NativePath>(npc,0x91c);
    region.begin=gateRegion;region.end=region.capacity=gateRegion+sizeof gateRegion;
    finderAllocations=finderReleases=finderCalls=0;finderBlocked=false;
}
static unsigned caseFailures;
static void begin(const char* label,float x=100,float y=100,bool staticNative=true) {
    scenario=label;caseFailures=failures;
    setup(x,y);
    wire();
    if(staticNative) real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&heldAdvance);
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
    need(own() && cursor().active,"private owner was not initialized");
}
static void endCase() {std::printf("%s %s\n",failures==caseFailures?"PASS":"FAIL",scenario);}
static void QQT_ROUTE_CALL heldAdvance(uintptr_t,int) {++nativeAdvances;}
static void QQT_ROUTE_CALL idleTick(uintptr_t,int) {++nativeAdvances;}
static real_turn::Track* own() {
    for(auto& t:real_turn::state().tracks) if(t.entity==reinterpret_cast<uintptr_t>(npc)) return &t;
    return nullptr;
}
static real_turn::AutonomyEntry& cursor() {return real_turn::autonomyFor(*own());}
static Pose observe(unsigned now,int elapsed,bool tick=true) {
    f<uint32_t>(game,0x4b48)=now;
    if(tick) real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),elapsed);
    syncSprite();
    const float nx=f<float>(npc,0x338),ny=f<float>(npc,0x33c);
    const unsigned serial=f<unsigned>(ctl,0x3c);
    int x=f<int>(sprite,0x260),y=f<int>(sprite,0x264);
    need(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y),"private draw was lost");
    int x2=f<int>(sprite,0x260),y2=f<int>(sprite,0x264);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x2,&y2);
    need(x==x2 && y==y2,"same-clock draw consumed time twice");
    need(nx==f<float>(npc,0x338) && ny==f<float>(npc,0x33c) && serial==f<unsigned>(ctl,0x3c),
         "draw modified native authority");
    return {x,y};
}
// Feed one decoded sample with an explicit transport label. The label is what
// consumedSource() returns in the product; gate_hook_witness separately proves
// the real receive hook produces Normal without a hand-written label.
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
static int plainIntegral(unsigned ms,int& carry) {
    int distance=0;
    while(ms--) {const int amount=160*real_turn::Q+carry;distance+=amount/1000;carry=amount%1000;}
    return distance;
}
// Build the native controller queue snapshot that captureNextSource() reads.
// enqueue() supplies the decoded event the native stand-in consumes; this
// chain supplies the pre-native head/node/event prefix. Both are needed for a
// real tickRemote receipt: one is the packet, the other is the observation.
static uintptr_t queueHead[2],queueNode[3],queueNode2[3];
static void queueOne(unsigned serial,int x,int y,unsigned char direction,int moving=1,int explicitFlag=0) {
    enqueue(serial,x,y,direction,explicitFlag,moving);
    auto* packet=events[eventCount-1];
    queueHead[0]=queueHead[1]=reinterpret_cast<uintptr_t>(queueNode);
    queueNode[0]=queueNode[1]=reinterpret_cast<uintptr_t>(queueHead);
    queueNode[2]=reinterpret_cast<uintptr_t>(packet);
    f<uintptr_t>(ctl,0x10)=reinterpret_cast<uintptr_t>(queueHead);
    f<unsigned>(ctl,0x14)=1;
}
static void queuePair(unsigned tailSerial,int x,int y,unsigned char direction) {
    enqueue(f<unsigned>(ctl,0x3c),x,y,direction);
    enqueue(tailSerial,x,y,direction);
    queueHead[0]=reinterpret_cast<uintptr_t>(queueNode);
    queueHead[1]=reinterpret_cast<uintptr_t>(queueNode2);
    queueNode[0]=reinterpret_cast<uintptr_t>(queueNode2);
    queueNode[1]=reinterpret_cast<uintptr_t>(queueHead);
    queueNode[2]=reinterpret_cast<uintptr_t>(events[0]);
    queueNode2[0]=reinterpret_cast<uintptr_t>(queueHead);
    queueNode2[1]=reinterpret_cast<uintptr_t>(queueNode);
    queueNode2[2]=reinterpret_cast<uintptr_t>(events[1]);
    f<uintptr_t>(ctl,0x10)=reinterpret_cast<uintptr_t>(queueHead);
    f<unsigned>(ctl,0x14)=2;
}
static void dropQueue() {f<unsigned>(ctl,0x14)=0;f<uintptr_t>(ctl,0x10)=0;}
static bool authorityIs(const real_turn::AutonomyEntry& a,uint32_t expected) {
#if defined(QQT_AUTONOMY_AUTHORITY_GATE)
    return a.authorityTick==expected;
#else
    (void)a;(void)expected;return true;
#endif
}

// 1. A cursor that extrapolates itself past30px must not open a correction
// from its own draws or from plain native ticks. Only the receiving path may.
static void oldPoseCannotSteer() {
    for(bool ticks:{false,true}) {
        begin(ticks?"gate_old_pose_native_ticks":"gate_old_pose_draws");
        f<float>(player,0x338)=1500;f<float>(player,0x33c)=100;
        int carry=0,expected=100*real_turn::Q;unsigned reversals=0,still=0;
        int previousPixel=100,previousSign=0,previous=cursor().x;
        for(unsigned now=1008;now<=1248;now+=8) {
            expected+=plainIntegral(8,carry);
            const Pose p=observe(now,8,ticks);auto& a=cursor();
            const int sign=a.x>previous?1:a.x<previous?-1:0;
            if(sign && previousSign && sign!=previousSign) ++reversals;
            if(sign) previousSign=sign;
            if(p.x==previousPixel) ++still;
            previous=a.x;previousPixel=p.x;
        }
        std::printf("old_pose ticks=%u x=%.6f changes=%u reversals=%u still=%u\n",unsigned(ticks),
                    double(cursor().x)/real_turn::Q,cursor().modeChanges,reversals,still);
        need(cursor().x==expected,"self-extrapolated cursor lost its own legal route");
        need(!cursor().correcting && cursor().modeChanges==0 && !reversals,
             "draw/native extrapolation opened and steered a correction toward an old pose");
#if defined(QQT_AUTONOMY_AUTHORITY_GATE)
        need(cursor().authorityTick==1000,"draw/native extrapolation refreshed the authority reference");
#endif
        endCase();
    }
}
// 2. Native XY really advancing (the observed1-2px/tick walk) is still not a
// receipt. The local route stays in charge until a proved ordinary sample.
static void nativeMotionIsNotAWitness() {
    begin("gate_native_xy_is_not_a_witness",100,100,false);
    f<float>(player,0x338)=20;f<float>(player,0x33c)=100;
    f<unsigned char>(ctl,0x20)=0; // native walks right, away from the local target
    int carry=0;
    for(unsigned now=1008;now<=1240;now+=8) {
        plainIntegral(8,carry);
        observe(now,8);
        need(!cursor().correcting && cursor().modeChanges==0,
             "advancing native XY was treated as a received ordinary sample");
    }
    const double privateX=double(cursor().x)/real_turn::Q;
    std::printf("native_xy native=%.3f private=%.3f changes=%u\n",double(f<float>(npc,0x338)),
                privateX,cursor().modeChanges);
    need(f<float>(npc,0x338)>105.0f,"fixture native never advanced");
    need(cursor().x<70*real_turn::Q,"local route toward the target was lost to native observation");
    need(double(f<float>(npc,0x338))-privateX>30.0,
         "fixture never separated native from the private cursor by more than30px");
    endCase();
}
// 3. Only a proved ordinary (Normal) receive may open catch-up; plain advance,
// alignment and same-serial churn may not, and an exact30px receipt may not.
static void receiptGate() {
    begin("gate_receipt_sources");
    auto& a=cursor();a.x=a.publishedX=131*real_turn::Q;
    for(auto source:{real_turn::NativeSampleSource::Unknown,real_turn::NativeSampleSource::Continuous,
                     real_turn::NativeSampleSource::Alignment}) {
        sample(1016,true,source,100,100);
        need(!a.correcting && a.modeChanges==0,
             "non-Normal source opened a correction outside30px");
#if defined(QQT_AUTONOMY_AUTHORITY_GATE)
        need(a.authorityTick==1000,"non-Normal source refreshed the authority reference");
#endif
    }
    sample(1016,true,real_turn::NativeSampleSource::Normal,100,100);
    need(a.correcting && a.modeChanges==1,"proved Normal receipt did not open correction outside30");
#if defined(QQT_AUTONOMY_AUTHORITY_GATE)
    need(a.authorityTick==1016,"proved Normal receipt did not refresh authority");
#endif
    const int afterReceipt=a.x,extra=a.extraSpeed;
    observe(1016,0,false);
    need(a.x==afterReceipt && a.extraSpeed==extra,"same-clock draw duplicated the receipt decision");
    endCase();

    begin("gate_exact_thirty");
    auto& b=cursor();b.x=b.publishedX=100*real_turn::Q;
    sample(1000,true,real_turn::NativeSampleSource::Normal,130,100);
    need(!b.correcting,"exact30 receipt started a chase");
    const float next=std::nextafter(130.0f,131.0f);
    sample(1000,true,real_turn::NativeSampleSource::Normal,next,100);
    need(b.correcting,"next binary32 after30 did not start a chase");
    b.extraSpeed=20*real_turn::Q;
    sample(1000,true,real_turn::NativeSampleSource::Normal,130,100);
    need(!b.correcting && b.extraSpeed==20*real_turn::Q,"<=30 did not release without resetting speed");
    endCase();
}
// 4. A correction reference older than250ms must be dropped without moving the
// cursor and without inventing a new decision; a later Normal receipt may open
// a fresh correction. The local target is placed opposite to the old pose so
// the direction (not only the flag) proves which reference is steering.
static void authorityExpiry() {
    begin("gate_authority_expiry");
    f<float>(player,0x338)=20;f<float>(player,0x33c)=100;
    auto& a=cursor();a.x=a.publishedX=60*real_turn::Q;
    finderBlocked=true; // keep the cursor still so convergence cannot mask expiry
    sample(1000,true,real_turn::NativeSampleSource::Normal,100,100);
    need(a.correcting,"fresh outside observation did not open its correction");
    for(unsigned now=1008;now<=1248;now+=8) sample(now,true,real_turn::NativeSampleSource::Unknown,100,100);
    need(a.correcting,"correction expired before its250ms reference window");
    const int frozenX=a.x;
    sample(1251,true,real_turn::NativeSampleSource::Unknown,100,100);
#if defined(QQT_AUTONOMY_AUTHORITY_GATE)
    need(a.authorityTick==1000,"plain native sample refreshed the expired reference");
#endif
    need(!a.correcting && a.modeChanges==2,"expired correction reference still steered the cursor");
    need(a.x==frozenX,"expiry moved the cursor instead of handing back the local route");
    finderBlocked=false;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));
    observe(1259,8,false);
    need(a.x<frozenX,"expired correction steered toward the old host pose instead of the local target");
    need(!a.correcting && a.modeChanges==2,"expired reference reacquired correction without a receipt");
    sample(1259,true,real_turn::NativeSampleSource::Normal,100,100);
    need(a.correcting && a.modeChanges==3,"new outside Normal receipt could not open a new correction");
    endCase();
}
// 5. Stop must not manufacture catch-up from an unqualified witness, and a
// fresh Stop witness must keep the existing bounded spatial owner.
static void stopOwnership() {
    begin("gate_stop_stale_witness");
    auto& a=cursor();
    observe(1016,16);
    a.x=a.publishedX=131*real_turn::Q;
    sample(1130,false,real_turn::NativeSampleSource::Unknown,100,100);
    need(!a.stopOwner && !a.correcting,"stale moving witness acquired Stop catch-up");
    observe(1146,16,false);
    need(a.x==131*real_turn::Q,"a stopped owner without a witness moved the cursor");
    endCase();

    begin("gate_stop_fresh_witness");
    auto& b=cursor();
    observe(1016,16);
    b.x=b.publishedX=200*real_turn::Q;
    const unsigned entered=real_turn::autonomyDiagnostics.entered;
    sample(1032,false,real_turn::NativeSampleSource::Normal,100,100);
    need(b.stopOwner && b.correcting && real_turn::autonomyDiagnostics.entered==entered+1,
         "fresh Stop outside30 lost its bounded catch-up");
    need(b.x>100*real_turn::Q,"fresh Stop catch-up snapped the cursor to the native pose");
    endCase();
}
// 6. Same-address scene rebuild must reset from native, not inherit a cursor.
static void sceneRebuild() {
    begin("gate_scene_rebuild_same_address");
    observe(1016,16);
    const int oldX=cursor().x;
    f<float>(npc,0x338)=300;f<uint32_t>(game,0x4b48)=5;
    observe(5,0);
    need(cursor().x==300*real_turn::Q && cursor().x!=oldX && !cursor().correcting,
         "same-address scene rebuild inherited the old private point");
#if defined(QQT_AUTONOMY_AUTHORITY_GATE)
    need(cursor().authorityTick==5,"scene rebuild did not reset the authority reference");
#endif
    endCase();
}
// 7. A blocked finder (wall/bubble/sealed cell) may not move the cursor, may
// not transplant a native-only displacement, may not bank blocked time, and
// must release every allocated path.
static void blockedRoute() {
    begin("gate_blocked_route_no_transplant");
    f<float>(player,0x338)=20;f<float>(player,0x33c)=100;
    auto& a=cursor();a.x=a.publishedX=60*real_turn::Q;
    a.extraSpeed=80*real_turn::Q;a.travelCarry=731;
    finderBlocked=true;
    sample(1000,true,real_turn::NativeSampleSource::Normal,100,100);
    for(unsigned now=1008;now<=1240;now+=8) {
        sample(now,true,real_turn::NativeSampleSource::Unknown,100,100);
        observe(now,0,false);
        need(a.x==60*real_turn::Q && a.y==100*real_turn::Q,"blocked catch-up moved the private cursor");
        need(a.reason==real_turn::AutonomyReason::NoPath,"blocked catch-up lost its NoPath reason");
        need(a.travelCarry==731,"blocked catch-up banked fractional distance");
    }
    need(a.extraSpeed==0,"blocked catch-up kept banking acceleration");
    need(a.x!=100*real_turn::Q,"blocked cursor was snapped to the native pose");
    std::printf("blocked finder_calls=%u alloc=%u free=%u x=%.3f\n",a.finderCalls,
                finderAllocations,finderReleases,double(a.x)/real_turn::Q);
    need(a.finderCalls<60,"blocked route queried the finder on every draw");
    need(finderAllocations==finderReleases,"blocked route leaked a finder path allocation");
    sample(1251,true,real_turn::NativeSampleSource::Unknown,100,100);
    need(!a.correcting,"blocked correction survived its250ms reference window");
    finderBlocked=false;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));
    observe(1259,8,false);
    need(a.x<60*real_turn::Q && a.x>57*real_turn::Q,"recovered route walked toward the host or snapped");
    need(a.reason==real_turn::AutonomyReason::Moving,"recovered route did not resume the local target");
    need(finderAllocations==finderReleases,"recovered route leaked a finder path allocation");
    endCase();
}
// 8. The existing64ms integration and the >100ms clock-gap rule must not move.
static void frameCadence() {
    begin("gate_frame_cadence");
    f<float>(player,0x338)=1500;f<float>(player,0x33c)=100;
    int carry=0,expected=100*real_turn::Q;
    for(unsigned now=1064;now<=1192;now+=64) {
        expected+=plainIntegral(64,carry);
        observe(now,64);
        need(cursor().x==expected,"64ms draw did not integrate its exact elapsed interval");
    }
    for(unsigned gap:{128u,256u}) {
        const int before=cursor().x;
        observe(cursor().clock+gap,gap);
        need(cursor().x==before && cursor().reason==real_turn::AutonomyReason::ClockGap,
             "a long frame replayed time instead of taking the existing clock-gap rule");
        need(cursor().travelCarry==carry,"clock gap changed the retained fractional distance");
    }
    expected+=plainIntegral(64,carry);
    observe(cursor().clock+64,64);
    need(cursor().x==expected,"post-gap64ms draw replayed or lost its new interval");
    endCase();
}
// 9. The Normal witness must come from the real receive hook, and a plain
// native advance must not be able to refresh it.
static void hookWitness() {
    begin("gate_hook_witness");
    auto& a=cursor();a.x=a.publishedX=200*real_turn::Q;
    const unsigned entered=real_turn::autonomyDiagnostics.entered;
    enqueue(f<unsigned>(ctl,0x3c)+1,100,100,2);
    observe(1016,16);
    need(nativeCommits==1,"fixture did not execute the normal receive branch");
    need(a.correcting && real_turn::autonomyDiagnostics.entered==entered+1,
         "real ordinary receive outside30 did not open correction");
#if defined(QQT_AUTONOMY_AUTHORITY_GATE)
    need(a.authorityTick==1016,"real ordinary receive did not refresh authority");
#endif
    observe(1032,16);
    need(real_turn::autonomyDiagnostics.entered==entered+1,
         "plain native advance opened a new correction");
    need(authorityIs(a,1016),"plain native advance refreshed the receive authority");
    endCase();
}

static void QQT_ROUTE_CALL advanceOnlyTick(uintptr_t controller,int dt) {real_turn::advanceRemoteOnly(controller,dt);}
// 10. Every witness asserted here is produced by the real tickRemote path:
// captureNextSource() reads the queue snapshot before the native owner call,
// the fixture stand-in consumes exactly one packet, and consumedSource()
// classifies the result. No case hand-labels a transport source.
static void beginFarOffset(const char* label) {
    begin(label);
    auto& a=cursor();a.x=a.publishedX=200*real_turn::Q;
}
static void realConsumption() {
    beginFarOffset("gate_real_serial_plus_one");
    queueOne(f<unsigned>(ctl,0x3c)+1,100,100,2);
    observe(1016,16);
    need(nativeCommits==1 && cursor().correcting,
         "real serial+1 ordinary receive did not open correction outside30");
    dropQueue();endCase();

    for(unsigned delta:{2u,6u}) {
        beginFarOffset(delta==2?"gate_real_serial_gap2":"gate_real_serial_gap6");
        queueOne(f<unsigned>(ctl,0x3c)+delta,100,100,2);
        observe(1016,16);
        need(nativeCommits==1,"fixture did not execute the gap commit");
        need(cursor().correcting && cursor().modeChanges==1,
             "proved sole-node gap completion did not grant moving authority");
#if defined(QQT_AUTONOMY_AUTHORITY_GATE)
        need(cursor().authorityTick==1016,"gap completion did not refresh authority");
#endif
        dropQueue();endCase();
    }

    beginFarOffset("gate_real_retained_pair_gap3");
    queuePair(f<unsigned>(ctl,0x3c)+3,100,100,2);
    observe(1016,16);
    need(nativeCommits==1,"fixture did not consume the retained pair tail");
    need(cursor().correcting && cursor().modeChanges==1,
         "proved retained-pair completion did not grant moving authority");
    dropQueue();endCase();

    beginFarOffset("gate_real_gap_but_only_plain_advance");
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&advanceOnlyTick);
    queueOne(f<unsigned>(ctl,0x3c)+2,100,100,2);
    observe(1016,16);
    need(cursor().correcting==0 && cursor().modeChanges==0,
         "a queued gap node plus native-only advance manufactured authority");
    need(authorityIs(cursor(),1000),
         "native-only advance refreshed authority from a queued node it never consumed");
    dropQueue();endCase();

    beginFarOffset("gate_real_explicit_wins");
    queueOne(f<unsigned>(ctl,0x3c)+1,100,100,2,1,1);
    observe(1016,16);
    need(cursor().x==100*real_turn::Q && !cursor().correcting,
         "explicit displacement was turned into a private chase");
    dropQueue();endCase();

    beginFarOffset("gate_real_backward_serial");
    queueOne(f<unsigned>(ctl,0x3c)-1,100,100,2);
    observe(1016,16);
    need(!cursor().correcting && cursor().modeChanges==0 && cursor().x>100*real_turn::Q,
         "a backward serial granted authority or moved the cursor");
    dropQueue();endCase();

    beginFarOffset("gate_real_malformed_queue");
    queueOne(f<unsigned>(ctl,0x3c)+2,100,100,2);
    queueHead[0]=queueHead[1]=reinterpret_cast<uintptr_t>(queueHead); // self-linked head
    observe(1016,16);
    need(!cursor().correcting && cursor().modeChanges==0,
         "a malformed queue supplied an ordinary completion witness");
    dropQueue();endCase();
}
// 11. Evidence for the stopped-owner freshness tradeoff. A stopped owner keeps
// finishing its bounded leg inside the30px ball from native-tick liveness; it
// does not need a new ordinary receipt. Freezing it on authority age is the
// dev behaviour and is deliberately NOT ported here (see the QA note).
static void stopDisplayLong() {
    begin("gate_stop_long_display_inside_ball");
    f<float>(player,0x338)=1500;f<float>(player,0x33c)=100;
    auto& a=cursor();a.x=a.publishedX=71*real_turn::Q;
    queueOne(f<unsigned>(ctl,0x3c)+1,100,100,0,0);
    observe(1000,0);
    need(a.stopOwner && !a.moving,"real stop event did not establish the spatial owner");
    dropQueue();
    // From here native ticks keep flowing but there is no packet and no native
    // displacement, so authority can only age.
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&idleTick);
    for(unsigned now=1016;now<=1283;now+=16) observe(now,16);
    const int atExpiry=a.x;
    observe(1299,16);
    std::printf("stop_display expiry_x=%.3f next_x=%.3f reason=%u\n",double(atExpiry)/real_turn::Q,
                double(a.x)/real_turn::Q,unsigned(a.reason));
    need(a.x>atExpiry,"stopped display froze when its reference aged past250ms");
    need(a.reason!=real_turn::AutonomyReason::Stale,"stopped display was reclassified stale while native ticks continued");
    endCase();
}

int main() {
    static_assert(sizeof(void*)==4,"fixture must be x86");
    std::puts("peer_receive_gate: offline harness over the real turn_* sources");
    oldPoseCannotSteer();nativeMotionIsNotAWitness();receiptGate();authorityExpiry();
    stopOwnership();sceneRebuild();blockedRoute();frameCadence();hookWitness();
    realConsumption();stopDisplayLong();
    need(finderAllocations==finderReleases,"global finder allocation leak");
    std::printf("finder alloc=%u free=%u\n",finderAllocations,finderReleases);
    need(finderAllocations>0,"no case ever reached a successful finder allocation");
    std::printf("checks=%u failures=%u\n",checks,failures);
    return failures?1:0;
}
