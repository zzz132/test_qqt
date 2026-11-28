#define main HistoricalAnchorCasesNotInvoked
#include "turn_anchor_fixture.h"
#undef main

namespace real_turn {
static uint32_t autonomyFloatBits(float value) {
    uint32_t bits=0;std::memcpy(&bits,&value,sizeof bits);return bits;
}
}

static unsigned calls;
static void QQT_ROUTE_CALL scalarTick(uintptr_t controller,int dt) {
    ++calls;
    if(eventCount) {
        for(unsigned i=0;i<eventCount;++i) real_turn::receiveTurn(controller,reinterpret_cast<uintptr_t>(events[i]),0);
        eventCount=0;
    } else real_turn::advanceRemoteOnly(controller,dt);
}
static void QQT_ROUTE_CALL heldAdvance(uintptr_t,int) {++nativeAdvances;}
static real_turn::Track* own() {
    for(auto& t:real_turn::state().tracks) if(t.entity==reinterpret_cast<uintptr_t>(npc)) return &t;
    return nullptr;
}
static real_turn::AutonomyEntry& cursor() {return real_turn::autonomyFor(*own());}
static void begin(const char* label,float x=100,float y=100) {
    scenario=label;setup(x,y);calls=0;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&scalarTick);
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&heldAdvance);
    f<float>(player,0x338)=1500;f<float>(player,0x33c)=100;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
    need(own() && cursor().active,"private owner was not initialized");
}
static Pose observe(unsigned now,int elapsed,bool tick=true) {
    f<uint32_t>(game,0x4b48)=now;
    if(tick) real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),elapsed);
    syncSprite();
    const float nx=f<float>(npc,0x338),ny=f<float>(npc,0x33c);
    const unsigned serial=f<unsigned>(ctl,0x3c),count=calls;
    int x=f<int>(sprite,0x260),y=f<int>(sprite,0x264);
    need(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y),"private draw was lost");
    int x2=f<int>(sprite,0x260),y2=f<int>(sprite,0x264);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x2,&y2);
    need(x==x2 && y==y2,"same-clock draw consumed time twice");
    need(nx==f<float>(npc,0x338) && ny==f<float>(npc,0x33c) &&
         serial==f<unsigned>(ctl,0x3c) && count==calls,"draw modified native authority");
    return {x,y};
}
static void insideAllSources() {
    for(int error:{0,29,30}) for(unsigned variant=0;variant<6;++variant) {
        begin("strict_deadband_sources");observe(1004,4);
        auto& a=cursor();const int px=a.x,py=a.y,ex=a.nextX,ey=a.nextY;
        const unsigned char dir=a.direction;
        f<float>(npc,0x338)=float(px)/real_turn::Q;
        f<float>(npc,0x33c)=float(py)/real_turn::Q+error;syncSprite();
        if(variant==0) enqueue(f<unsigned>(ctl,0x3c)+1,int(f<float>(npc,0x338)),100+error,1);
        if(variant==1) f<int>(ctl,0x44)=2;
        if(variant==2) {f<unsigned>(ctl,0x3c)+=4;f<unsigned char>(ctl,0x20)=2;}
        if(variant==3) {f<int>(ctl,0x14)=2;f<uintptr_t>(ctl,0x10)=0x10000;}
        if(variant==4) {f<int>(ctl,0x24)=0;f<int>(ctl,0x28)=0;f<int>(ctl,0x2c)=900;f<int>(ctl,0x30)=900;}
        if(variant==5) {own()->held=1;own()->nativeAdjusting=1;own()->sourceUnknown=1;own()->hostChasing=1;}
        // Use the exact private X in the receive payload, avoiding an unrelated
        // fractional truncation that would put a30px Y error outside the ball.
        if(variant==0) {a.x=100*real_turn::Q;f<float>(npc,0x338)=100;f<int>(events[0],0x14)=100;}
        const int expectedX=a.x;
        observe(1004,0);
        need(!a.correcting && a.x==expectedX && a.y==py,"<=30 source rebound private position");
        need(a.edge && a.nextX==ex && a.nextY==ey && a.direction==dir,"<=30 source rebound private edge or heading");
        // Movement perpendicular to a point exactly on the circle leaves it.
        // The zero-time assertion above owns the boundary; continuation uses
        // a reference strictly inside throughout the following four ms.
        if(error==30) f<float>(npc,0x33c)=float(py)/real_turn::Q+29;
        const int before=a.x;observe(1008,4);
        need(a.x>before && a.y==py,"<=30 source stopped independent movement");
        (void)px;
    }
}
static void samplePrivate(unsigned now,bool moving,real_turn::NativeSampleSource source,float afterX,float afterY);
static void normalStop(unsigned now,int x=100,int y=100);
static void exactThreshold() {
    begin("strict_exact_threshold");auto& a=cursor();
    samplePrivate(1000,true,real_turn::NativeSampleSource::Normal,130,100);need(!a.correcting,"exact30 started chase");
    const float next=std::nextafter(130.0f,131.0f);
    samplePrivate(1000,true,real_turn::NativeSampleSource::Normal,next,100);need(a.correcting,"next binary32 after30 did not start chase");
    a.extraSpeed=20*real_turn::Q;
    samplePrivate(1000,true,real_turn::NativeSampleSource::Normal,130,100);
    need(!a.correcting && a.extraSpeed==20*real_turn::Q,"<=30 did not release chase without resetting speed");
    observe(1004,4);need(a.extraSpeed==18*real_turn::Q,"release speed did not decay at500px/s^2");
}
static void stopAndFailure() {
    begin("strict_stop_resume");observe(1016,16);auto& a=cursor();
    const int y=a.y;f<int>(ctl,0x1c)=0;
    for(unsigned n=1032;n<5000;n+=16) {
        if((n-1032)%128==0) normalStop(n);else observe(n,16);
    }
    const int stoppedX=a.x;
    need(stoppedX>129*real_turn::Q && stoppedX<=130*real_turn::Q && a.y==y && a.stopOwner &&
         !a.correcting && a.reason==real_turn::AutonomyReason::StopBoundary,
         "long Stop did not retain spatial ownership and stop at the native30px boundary");
    f<float>(npc,0x338)=float(stoppedX)/real_turn::Q+12;f<unsigned char>(ctl,0x20)=2;
    const int resumedX=stoppedX+(160*real_turn::Q*(5000-a.clock)+a.travelCarry)/1000;
    f<int>(ctl,0x1c)=1;observe(5000,16);
    need(a.x==resumedX && a.y==y,"resume replayed consumed boundary time or lost its legal new stopped interval");
    observe(5016,16);
    need(a.x>resumedX && a.x-resumedX<4*real_turn::Q && a.y==y,"resume rebound or failed to continue after its boundary");

    begin("strict_finder_failure");auto& b=cursor();routeUnavailable=true;
    f<float>(npc,0x338)=110;f<unsigned char>(ctl,0x20)=2;
    for(unsigned n=1016;n<=2000;n+=16) {
        samplePrivate(n,true,real_turn::NativeSampleSource::Normal,110,100);observe(n,0,false);
    }
    need(b.active && b.x==100*real_turn::Q && b.y==100*real_turn::Q,"finder failure fell back to host pose");
    need(b.finderCalls<40,"failed finder was retried every draw");
    b.extraSpeed=80*real_turn::Q;
    observe(b.clock+16,16);need(b.extraSpeed==72*real_turn::Q,"blocked motion did not consume the complete deceleration interval");
    routeUnavailable=false;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));
    samplePrivate(2016,true,real_turn::NativeSampleSource::Normal,110,100);observe(2016,0,false);
    need(b.x>100*real_turn::Q && b.x<104*real_turn::Q,"finder recovery did not continue from private point");
}
static void samplePrivate(unsigned now,bool moving,real_turn::NativeSampleSource source,
                          float afterX,float afterY) {
    f<uint32_t>(game,0x4b48)=now;
    real_turn::TickObservationIdentity before={},after={};
    need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),before),"before observation was invalid");
    f<int>(ctl,0x1c)=moving;f<unsigned>(ctl,0x3c)++;
    f<float>(npc,0x338)=afterX;f<float>(npc,0x33c)=afterY;
    need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),after),"after observation was invalid");
    need(real_turn::strictAutonomyTick(*own(),before,after,source),"private sample was rejected");
    syncSprite();
}
static void normalStop(unsigned now,int x,int y) {
    // Exercise the actual count==1 ordinary-stop source witness through
    // tickRemote, rather than labeling an unobserved stop Normal in this case.
    alignas(4) static uintptr_t head[2],node[3];
    enqueue(f<unsigned>(ctl,0x3c)+1,x,y,0,0,0);
    head[0]=head[1]=reinterpret_cast<uintptr_t>(node);
    node[0]=node[1]=reinterpret_cast<uintptr_t>(head);
    node[2]=reinterpret_cast<uintptr_t>(events[0]);
    f<uintptr_t>(ctl,0x10)=reinterpret_cast<uintptr_t>(head);f<unsigned>(ctl,0x14)=1;
    observe(now,now-cursor().clock);
    f<unsigned>(ctl,0x14)=0;f<uintptr_t>(ctl,0x10)=0;
}
static int spatialIntegral(unsigned ms,int& extra,int& carry) {
    int distance=0;
    while(ms--) {
        const int before=extra;extra=extra>real_turn::Q/2?extra-real_turn::Q/2:0;
        const int amount=160*real_turn::Q+(before+extra)/2+carry;
        distance+=amount/1000;carry=amount%1000;
    }
    return distance;
}
static void spatialStopClocks() {
    for(unsigned cadence:{1u,4u,16u,32u,48u}) {
        begin("strict_spatial_stop_continuous_integral");auto& a=cursor();
        a.extraSpeed=80*real_turn::Q;a.travelCarry=731;
        int extra=a.extraSpeed,carry=a.travelCarry;
        int expected=a.x+spatialIntegral(16,extra,carry);
        normalStop(1016);
        need(a.stopOwner && !a.moving && a.clock==1016 && a.x==expected && a.extraSpeed==extra && a.travelCarry==carry,
             "first Stop dropped the unconsumed moving-owner interval or reset its speed/carry");
        for(unsigned now=1016;now<1120;) {
            const unsigned dt=now+cadence>1120?1120-now:cadence;now+=dt;
            expected+=spatialIntegral(dt,extra,carry);observe(now,dt,false);
            need(a.x==expected && a.y==100*real_turn::Q && a.extraSpeed==extra && a.travelCarry==carry,
                 "continuous Stop changed the shared tick/draw integral or imposed an old32ms expiry");
            need(a.stopOwner && !a.moving && !a.correcting && a.reason==real_turn::AutonomyReason::SpatialStop,
                 "continuous spatial Stop lost ownership/native Stop or used the legacy grace reason");
        }
        expected+=spatialIntegral(8,extra,carry);
        samplePrivate(1128,true,real_turn::NativeSampleSource::Unknown,100,100);
        need(a.x==expected && !a.stopOwner && a.moving && a.extraSpeed==extra && a.travelCarry==carry,
             "resume did not settle the old stopped policy exactly once");
        expected+=spatialIntegral(8,extra,carry);observe(1136,8,false);
        need(a.x==expected && a.extraSpeed==extra,"resume replayed or lost its new moving interval");
    }
    begin("strict_spatial_stop_draw_clock_not_native_clock");
    observe(1012,12,false);const int x=cursor().x,carry=cursor().travelCarry;
    need(cursor().nativeTick==1000 && cursor().clock==1012,"draw refreshed the native moving witness");
    samplePrivate(1016,false,real_turn::NativeSampleSource::Unknown,100,100);
    need(cursor().x==x+(160*real_turn::Q*4+carry)/1000,
         "draw1012 then Stop1016 integrated16ms instead of only the unconsumed4ms");
    const int once=cursor().x;
    samplePrivate(1016,false,real_turn::NativeSampleSource::Normal,100,100);observe(1016,0,false);
    need(cursor().x==once && cursor().stopOwner,"same-clock serial/draw duplicated the first Stop interval");

    begin("strict_spatial_stop_clock_gap_is_consumed");normalStop(1000);
    observe(1200,200,false);
    need(cursor().x==100*real_turn::Q && cursor().reason==real_turn::AutonomyReason::ClockGap,
         "continuous Stop replayed a clock gap");
    samplePrivate(1216,false,real_turn::NativeSampleSource::Unknown,100,100);
    need(cursor().x==100*real_turn::Q+160*real_turn::Q*16/1000,"clock-gap recovery replayed consumed Stop time");
}
static void spatialStopSources() {
    for(auto source:{real_turn::NativeSampleSource::Unknown,real_turn::NativeSampleSource::Alignment,
                     real_turn::NativeSampleSource::Continuous,real_turn::NativeSampleSource::Normal}) {
        begin("strict_spatial_stop_owner_transition_all_nonexplicit_sources");
        f<int>(ctl,0x1c)=0; // Private moving witness can predate this native Stop.
        samplePrivate(1016,false,source,100,100);observe(1032,16,false);
        need(cursor().x==100*real_turn::Q+160*real_turn::Q*32/1000 && cursor().stopOwner,
             "fresh moving owner depended on transport source or before-native moving");
        samplePrivate(1056,false,real_turn::NativeSampleSource::Normal,100,100);
        need(cursor().x==100*real_turn::Q+160*real_turn::Q*56/1000 && cursor().stopOwner,
             "continuous Stop retained the obsolete32ms deadline");
    }
    begin("strict_spatial_stop_serial_preserves_speed_and_time");auto& a=cursor();
    a.extraSpeed=80*real_turn::Q;a.travelCarry=731;
    samplePrivate(1000,false,real_turn::NativeSampleSource::Unknown,100,100);
    int extra=a.extraSpeed,carry=a.travelCarry,expected=a.x;
    for(unsigned n=1008;n<=1120;n+=8) {
        const auto source=n%24==0?real_turn::NativeSampleSource::Alignment:
            n%16==0?real_turn::NativeSampleSource::Normal:real_turn::NativeSampleSource::Unknown;
        expected+=spatialIntegral(8,extra,carry);
        samplePrivate(n,false,source,100,100);observe(n,0,false);
        need(a.x==expected && a.extraSpeed==extra && a.travelCarry==carry && a.stopOwner,
             "continuous Stop serial/source change reset speed, carry, or duplicated elapsed");
    }
    begin("strict_spatial_stop_initial_idle_has_no_owner");
    real_turn::autonomyReset(cursor(),*own(),1000,100*real_turn::Q,100*real_turn::Q);
    f<int>(ctl,0x1c)=0;
    for(unsigned n=1016;n<=1208;n+=16) samplePrivate(n,false,real_turn::NativeSampleSource::Normal,100,100);
    need(cursor().x==100*real_turn::Q && !cursor().stopOwner,"initial idle NPC acquired autonomy without a moving witness");

    begin("strict_spatial_stop_explicit_cancellation");normalStop(1016);
    samplePrivate(1024,false,real_turn::NativeSampleSource::Explicit,300,100);
    const int explicitX=cursor().x;observe(1048,24,false);
    need(explicitX==300*real_turn::Q && cursor().x==explicitX && !cursor().stopOwner,
         "explicit displacement retained or reopened spatial Stop ownership");
    for(bool alreadyStopped:{false,true}) {
        begin("strict_spatial_stop_batch_middle_explicit_priority");
        if(alreadyStopped) samplePrivate(1000,false,real_turn::NativeSampleSource::Unknown,100,100);
        enqueue(1,101,100,0,0,1);enqueue(2,110,100,0,1,1);enqueue(3,111,100,0,0,0);
        f<unsigned>(ctl,0x14)=3;observe(1016,16);f<unsigned>(ctl,0x14)=0;
        need(cursor().x==111*real_turn::Q && !cursor().stopOwner && !cursor().moving,
             "ordinary Stop after a middle explicit obscured its discontinuity");
        observe(1048,32,false);
        need(cursor().x==111*real_turn::Q && !cursor().stopOwner,"explicit revocation later reopened a continuous Stop owner");
    }
}
static void spatialStopFreshness() {
    for(unsigned gap:{100u,101u}) {
        begin("strict_spatial_stop_fresh_native_owner_required");
        samplePrivate(1000+gap,false,real_turn::NativeSampleSource::Unknown,100,100);
        need(bool(cursor().stopOwner)==(gap==100),"Stop owner checked freshness after overwriting nativeTick");
        observe(1016+gap,16,false);
        need((cursor().x>100*real_turn::Q)==(gap==100),"stale moving witness acquired a Stop owner");
    }
    begin("strict_spatial_stop_recent_draw_is_not_native_freshness");
    observe(1100,100,false);const int x=cursor().x;
    need(cursor().clock==1100 && cursor().nativeTick==1000,"draw accidentally refreshed native observation time");
    samplePrivate(1101,false,real_turn::NativeSampleSource::Normal,100,100);observe(1117,16,false);
    need(cursor().x==x && !cursor().stopOwner,"draw1100 substituted for the101ms-old native witness at Stop1101");

    begin("strict_spatial_stop_stale_time_not_banked");normalStop(1000);
    observe(1100,100,false);observe(1200,100,false);const int before=cursor().x;
    observe(1251,51,false);
    need(cursor().x==before && cursor().reason==real_turn::AutonomyReason::Stale,"stale native reference kept moving during Stop");
    samplePrivate(1259,false,real_turn::NativeSampleSource::Unknown,float(before)/real_turn::Q,100);
    need(cursor().x==before && cursor().authorityTick==1000,
         "Unknown XY revived Stop authority or replayed its stale interval");
    samplePrivate(1259,false,real_turn::NativeSampleSource::Normal,float(before)/real_turn::Q,100);
    need(cursor().x==before && cursor().authorityTick==1259,"proved Stop recovery replayed its stale interval");
    observe(1267,8,false);
    need(cursor().x==before+160*real_turn::Q*8/1000,"fresh Stop failed to continue after consuming stale time");
}
static void spatialStopThresholds() {
    begin("strict_spatial_stop_first_old_interval_cannot_escape");auto& out=cursor();
    out.x=out.publishedX=130*real_turn::Q;
    samplePrivate(1016,false,real_turn::NativeSampleSource::Unknown,100,100);
    need(out.x==130*real_turn::Q && out.stopOwner && !out.correcting && !out.extraSpeed &&
         out.reason==real_turn::AutonomyReason::StopBoundary,
         "first Stop settled its old interval as unconstrained moving and manufactured a catch-up");
    const unsigned changes=out.modeChanges;
    const unsigned queries=out.finderCalls;
    for(unsigned n=1032;n<1400;n+=16) samplePrivate(n,false,(n-1032)%64==0?
        real_turn::NativeSampleSource::Normal:real_turn::NativeSampleSource::Alignment,100,100);
    need(out.x==130*real_turn::Q && !out.correcting && out.modeChanges==changes && out.finderCalls==queries,
         "same-target boundary serial churn oscillated or repeated finder queries");
    observe(1399,7,false);observe(1399,0,false);
    need(out.reason==real_turn::AutonomyReason::StopBoundary && out.finderCalls==queries,
         "same-clock draw lost Boundary or queried the unchanged local target");
    f<float>(player,0x338)=20;observe(1400,8,false);
    need(out.x<130*real_turn::Q && !out.correcting,"a safe local inward edge could not leave the boundary");

    begin("strict_spatial_stop_integer_draw_boundary");auto& raster=cursor();
    raster.x=raster.publishedX=int(121.4*real_turn::Q);raster.y=raster.publishedY=int(120.6*real_turn::Q);
    raster.edge=1;raster.nextX=140*real_turn::Q;raster.nextY=raster.y;
    const int rx=raster.x,ry=raster.y;
    need(real_turn::autonomyStopWithin30(real_turn::autonomyFloatBits(100.0f),real_turn::autonomyFloatBits(100.0f),rx,ry),
         "raster fixture starts outside its safe ball");
    samplePrivate(1016,false,real_turn::NativeSampleSource::Normal,100,100);observe(1048,32,false);
    need(raster.x==rx && raster.y==ry && !raster.correcting && raster.reason==real_turn::AutonomyReason::StopBoundary,
         "Q10-safe but raster-unsafe candidate escaped the30px gate");

    begin("strict_spatial_stop_first_reference_outside_can_catch_up");
    samplePrivate(1016,false,real_turn::NativeSampleSource::Unknown,200,100);
    need(cursor().stopOwner && !cursor().moving && cursor().correcting && cursor().x>100*real_turn::Q && cursor().extraSpeed>0,
         "first Stop outside30 was permanently frozen or lost bounded catch-up");
    const int before=cursor().x;f<float>(npc,0x338)=float(before)/real_turn::Q;
    observe(1032,16,false);
    need(!cursor().correcting && cursor().x>before && cursor().extraSpeed==0,
         "native reference moving back inside did not release catch-up and continuously decay extra speed");

    begin("strict_spatial_stop_exact_entry_rearbitrates_same_ms");auto& entry=cursor();
    entry.x=entry.publishedX=int(169.9*real_turn::Q);entry.extraSpeed=80*real_turn::Q;
    f<float>(player,0x338)=20;
    samplePrivate(1001,false,real_turn::NativeSampleSource::Unknown,200,100);
    need(entry.x==170*real_turn::Q && !entry.correcting && !entry.moving && entry.stopOwner &&
         entry.reason==real_turn::AutonomyReason::StopBoundary && entry.edge && entry.nextX<entry.x &&
         entry.extraSpeed==80*real_turn::Q+real_turn::Q/2,
         "entry into exact30 kept spending same-ms host budget instead of proving/rejecting a local edge");
    const int entered=entry.x;const unsigned modes=entry.modeChanges;
    samplePrivate(1017,false,real_turn::NativeSampleSource::Normal,200,100);
    need(entry.x==entered && entry.modeChanges==modes && entry.extraSpeed==72*real_turn::Q+real_turn::Q/2,
         "Stop boundary reset speed or re-entered host chasing");

    begin("strict_spatial_stop_q10_inside_raster_outside_shell");auto& shell=cursor();
    shell.x=shell.publishedX=int(121.6*real_turn::Q);shell.y=shell.publishedY=int(120.6*real_turn::Q);
    const int sx=shell.x,sy=shell.y;
    need(real_turn::ordinaryDisplayWithin30Bits(real_turn::autonomyFloatBits(100.0f),real_turn::autonomyFloatBits(100.0f),sx,sy) &&
         !real_turn::autonomyStopWithin30(real_turn::autonomyFloatBits(100.0f),real_turn::autonomyFloatBits(100.0f),sx,sy),
         "thin-shell fixture does not separate Q10 from rounded-pixel safety");
    shell.edge=1;shell.nextX=140*real_turn::Q;shell.nextY=sy;
    samplePrivate(1000,false,real_turn::NativeSampleSource::Unknown,100,100);
    observe(1001,1,false);
    need(shell.x==sx && shell.y==sy && !shell.correcting && shell.reason==real_turn::AutonomyReason::StopBoundary,
         "raster-only shell resumed host chasing toward an inner29px target");
    // A local candidate that reaches a safe rounded pixel may move inward;
    // current-pixel rejection must not prevent such a proven local step.
    shell.edge=1;shell.nextX=100*real_turn::Q;shell.nextY=sy;
    observe(1002,1,false);
    need(shell.x<sx && !shell.correcting && shell.reason==real_turn::AutonomyReason::SpatialStop,
         "raster-only shell rejected a dual-safe LOCAL inward candidate");

    begin("strict_spatial_stop_boundary_missing_target_then_new_cell");auto& recovered=cursor();
    recovered.x=recovered.publishedX=130*real_turn::Q;
    samplePrivate(1016,false,real_turn::NativeSampleSource::Unknown,100,100);
    need(recovered.edge && recovered.nextX>recovered.x && recovered.reason==real_turn::AutonomyReason::StopBoundary,
         "missing-target recovery fixture did not retain a rejected outgoing edge");
    f<uintptr_t>(game,0x4b34)=0;observe(1032,16,false);
    need(!recovered.edge && !recovered.failed && recovered.reason==real_turn::AutonomyReason::NoTarget,
         "NoTarget retained an obsolete boundary edge");
    f<float>(player,0x338)=20;f<uintptr_t>(game,0x4b34)=reinterpret_cast<uintptr_t>(player);
    const int start=recovered.x;const unsigned beforeQueries=recovered.finderCalls;
    observe(1040,8,false);
    need(recovered.x==start-160*real_turn::Q*8/1000 && recovered.finderCalls>beforeQueries && !recovered.correcting,
         "new-cell target recovery inherited the old outgoing edge or replayed NoTarget time");
}
static void spatialStopFractionalEntry() {
    for(unsigned axis:{0u,1u}) for(int sign:{-1,1}) for(bool highFraction:{false,true}) {
        begin("strict_spatial_stop_binary32_fractional_first_q10_entry");auto& a=cursor();
        const float native=highFraction?100.00075f:100.00023f,orthogonal=std::ldexp(1.0f,-28);
        const int floor=int(native*real_turn::Q),first=floor+(highFraction?1:0);
        const int main=floor-sign*103,orth=30*real_turn::Q;
        a.x=a.publishedX=axis?orth:main;a.y=a.publishedY=axis?main:orth;
        a.correcting=1;a.edge=1;
        a.nextX=a.x+(axis?0:sign*real_turn::Q);a.nextY=a.y+(axis?sign*real_turn::Q:0);
        f<float>(player,0x338)=axis?30:100;f<float>(player,0x33c)=axis?100:30;
        const uint32_t bits=real_turn::autonomyFloatBits(native),other=real_turn::autonomyFloatBits(orthogonal);
        const auto within=[&](int value) {
            return real_turn::ordinaryDisplayWithin30Bits(axis?other:bits,axis?bits:other,
                                                         axis?orth:value,axis?value:orth);
        };
        need(!within(main) && within(first) && !within(first-sign),
             "fractional native fixture failed to isolate the first Q10 unit inside30");
        samplePrivate(1001,false,real_turn::NativeSampleSource::Unknown,axis?orthogonal:native,axis?native:orthogonal);
        need((axis?a.y:a.x)==first && !a.correcting && a.stopOwner && !a.moving,
             "fractional native catch-up did not release at its FIRST exact Q10 entry on both axes/directions");
    }
}
static void spatialStopRouteAndLife() {
    begin("strict_spatial_stop_new_edge_at_corner",140,100);
    f<float>(player,0x338)=140;f<float>(player,0x33c)=20;
    need(!cursor().edge,"corner fixture unexpectedly had an outgoing edge");
    samplePrivate(1016,false,real_turn::NativeSampleSource::Unknown,140,100);observe(1048,32,false);
    need(cursor().x==140*real_turn::Q && cursor().y<100*real_turn::Q && cursor().finderCalls && cursor().stopOwner,
         "spatial Stop refused a provable next edge when the incoming edge had just ended");

    begin("strict_spatial_stop_blocked_time_not_banked");normalStop(1000);routeUnavailable=true;
    observe(1016,16,false);
    need(cursor().x==100*real_turn::Q && cursor().reason==real_turn::AutonomyReason::NoPath,
         "spatial Stop walked an unproved route");
    routeUnavailable=false;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));
    observe(1024,8,false);
    need(cursor().x==100*real_turn::Q+160*real_turn::Q*8/1000,"route recovery replayed blocked stopped time");
    observe(1048,24,false);
    need(cursor().x==100*real_turn::Q+160*real_turn::Q*32/1000 && cursor().stopOwner,
         "route recovery retained a32ms expiry instead of continuing the spatial owner");

    begin("strict_spatial_stop_death_revocation");normalStop(1016);
    f<int>(stats,0xe0)=0^0x1234;int sx=7,sy=9;
    need(!real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&sx,&sy) && own()==nullptr,
         "death retained a spatial Stop display owner");
    f<int>(stats,0xe0)=100^0x1234;f<float>(npc,0x338)=300;observe(1024,8);
    need(cursor().x==300*real_turn::Q && !cursor().stopOwner,"same-address revival inherited stopped locomotion");
}
static void blockedCatchUpDeceleration() {
    for(unsigned cadence:{1u,2u,4u,16u}) for(int initial:{0,80}) {
        begin("strict_blocked_catch_up_clock");
        real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&heldAdvance);
        auto& a=cursor();const int x=a.x,y=a.y;
        a.extraSpeed=initial*real_turn::Q;a.travelCarry=731;
        samplePrivate(1000,true,real_turn::NativeSampleSource::Normal,200,100);routeUnavailable=true;
        for(unsigned elapsed=cadence;elapsed<=320;elapsed+=cadence) {
            samplePrivate(1000+elapsed,true,real_turn::NativeSampleSource::Normal,200,100);
            observe(1000+elapsed,0,false);
            const int remaining=initial*real_turn::Q-int(elapsed)*real_turn::Q/2;
            need(a.correcting && a.reason==real_turn::AutonomyReason::NoPath,"blocked catch-up lost its mode/reason");
            need(a.x==x && a.y==y,"blocked catch-up moved the private cursor");
            need(a.extraSpeed==(remaining>0?remaining:0),"blocked catch-up did not decelerate by complete wall time");
            need(a.travelCarry==731,"blocked catch-up banked fractional distance");
        }
        routeUnavailable=false;real_turn::topologyChanged(reinterpret_cast<uintptr_t>(game));
        int carry=731,distance=0;
        for(unsigned ms=1;ms<=cadence;++ms) {
            const int amount=160*real_turn::Q+int(2*ms-1)*real_turn::Q/4+carry;
            distance+=amount/1000;carry=amount%1000;
        }
        observe(1320+cadence,cadence);
        need(a.x==x+distance && a.y==y,"blocked recovery replayed distance or inherited banked catch-up speed");
        need(a.extraSpeed==int(cadence)*real_turn::Q/2 && a.travelCarry==carry,
             "blocked recovery did not restart the proven acceleration/carry integral");
    }
    // A base speed below one Q10 unit/ms must not bypass NoPath handling.
    begin("strict_blocked_sub_q_speed");
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&heldAdvance);
    auto& slow=cursor();slow.extraSpeed=0;slow.travelCarry=1;
    samplePrivate(1000,true,real_turn::NativeSampleSource::Normal,200,100);
    f<float>(npc,0x3b0)=0.02f;routeUnavailable=true;
    for(unsigned now=1001;now<=1100;++now) observe(now,1);
    need(slow.extraSpeed==0 && slow.travelCarry==1,"sub-Q blocked intervals accumulated speed or carry");

    for(unsigned cadence:{1u,16u}) {
        begin("strict_partially_moved_then_blocked");
        real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&heldAdvance);
        auto& a=cursor();const int x=a.x,y=a.y;
        f<float>(npc,0x338)=200;routeUnavailable=true;
        a.correcting=1;a.extraSpeed=80*real_turn::Q;a.travelCarry=731;
        a.edge=1;a.nextX=x+20;a.nextY=y;
        const int carry=(160*real_turn::Q+80*real_turn::Q+real_turn::Q/4+731)%1000;
        observe(1000+cadence,cadence);
        need(a.x==x+20 && a.y==y && a.reason==real_turn::AutonomyReason::NoPath,
             "partial-ms blocker did not preserve the real movement before failure");
        const int expectedExtra=80*real_turn::Q+real_turn::Q/2-int(cadence-1)*real_turn::Q/2;
        need(a.extraSpeed==expectedExtra && a.travelCarry==carry,
             "partial-ms blocker did not retain exactly the moved millisecond");
        observe(1000+2*cadence,cadence);
        need(a.extraSpeed==expectedExtra-int(cadence)*real_turn::Q/2 && a.travelCarry==carry,
             "cached failure after partial motion did not consume complete wall time");
    }
}
static void nativeRegionPreparation() {
    begin("strict_native_region_prepare");
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&heldAdvance);
    need(f<uintptr_t>(finder,0x18)==0 && nativeRegionCopies==0,"fixture did not retain a real constructor-empty region");
    observe(1004,4);need(nativeRegionCopies==1 && cursor().x>100*real_turn::Q,"empty finder region was not prepared before movement");
    observe(1008,4);need(nativeRegionCopies==1,"unchanged region was rebuilt for an adjacent edge/draw");
    regionBytes[3]=38;observe(1012,4);
    need(nativeRegionCopies==2 && preparedRegionBytes[3]==38,"same-pointer source polygon edit reused stale preparation");
    preparedRegionBytes[3]=37;observe(1016,4);
    need(nativeRegionCopies==3 && preparedRegionBytes[3]==38,"external native polygon change revived a pointer cache");
    auto& source=f<real_turn::NativePath>(npc,0x91c);
    ++source.end;const int x=cursor().x;
    observe(1020,4);need(cursor().x==x && nativeRegionCopies==3 && cursor().reason==real_turn::AutonomyReason::NoPath,
                         "invalid polygon byte length reached native preparation");
    --source.end;f<uintptr_t>(finder,0x24)=0;
    observe(1024,4);need(cursor().x==x && nativeRegionCopies==3,"wrong-scene finder reached native preparation");
    f<uintptr_t>(finder,0x24)=reinterpret_cast<uintptr_t>(game)+0x1310;
    source={};observe(1028,4);
    need(nativeRegionCopies==4 && preparedRegionBytes[3]==39 && preparedRegionBytes[7]==39,
         "empty source did not preserve native default-rectangle preparation");
    real_turn::testMapColumns=30;real_turn::testMapRows=20;
    observe(1032,4);need(nativeRegionCopies==5 && preparedRegionBytes[3]==29 && preparedRegionBytes[7]==19,
                         "empty-source map size change reused an old rectangle");
    observe(1036,4);need(nativeRegionCopies==5,"default rectangle was rebuilt without content changes");
}
static int QQT_ROUTE_CALL regionCheckingFinder(uintptr_t object,const unsigned char* from,
                                               const unsigned char* to,real_turn::NativePath* path) {
    const auto& region=real_turn::field<real_turn::NativePath>(object,0x14);
    if(!region.begin || region.end-region.begin!=12) return 0;
    const auto inside=[&](const unsigned char* p) {
        return p[0]>=region.begin[0] && p[0]<=region.begin[3] &&
               p[1]>=region.begin[1] && p[1]<=region.begin[7];
    };
    return inside(from) && inside(to)?findPath(object,from,to,path):0;
}
static void nativeRegionInvalidation() {
    for(bool nativePrepared:{false,true}) {
        begin("strict_region_cached_edge_invalidation");
        real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&heldAdvance);
        vtable[1]=real_turn::testPathfind=reinterpret_cast<uintptr_t>(&regionCheckingFinder);
        observe(1004,4);auto& a=cursor();const int x=a.x;
        need(a.edge && a.nextX==140*real_turn::Q,"region invalidation fixture has no cached outgoing edge");
        regionBytes[3]=regionBytes[6]=2;
        if(nativePrepared) prepareRegion(reinterpret_cast<uintptr_t>(finder),&f<real_turn::NativePath>(npc,0x91c));
        const unsigned copies=nativeRegionCopies;
        observe(1008,4);
        need(a.x==x && !a.edge && a.failed && a.reason==real_turn::AutonomyReason::NoPath,
             "region shrink retained an edge outside the new polygon");
        need(nativeRegionCopies==copies+(nativePrepared?0:1),"native-prepared region caused a redundant copy");
        regionBytes[3]=regionBytes[6]=39;
        prepareRegion(reinterpret_cast<uintptr_t>(finder),&f<real_turn::NativePath>(npc,0x91c));
        // The old failed target is still in its32ms wait. Content version,
        // including a native-prepared change, must revoke that wait now.
        observe(1012,4);
        need(a.x>x && !a.failed,"reopened region retained stale NoPath retry suppression");
    }
    for(bool stopped:{false,true}) {
        begin("strict_region_unpublished_chord_invalidation");
        real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&heldAdvance);
        vtable[1]=real_turn::testPathfind=reinterpret_cast<uintptr_t>(&regionCheckingFinder);
        observe(1000,0);auto& a=cursor();const int shownX=a.publishedX,shownY=a.publishedY;
        for(unsigned now:{1062u,1124u,1132u}) {
            const unsigned elapsed=now-a.clock;f<uint32_t>(game,0x4b48)=now;
            real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),elapsed);
        }
        need(a.x>120*real_turn::Q && a.publishedX==shownX,"unpublished region fixture never crossed into the old next cell");
        regionBytes[3]=regionBytes[6]=2;
        prepareRegion(reinterpret_cast<uintptr_t>(finder),&f<real_turn::NativePath>(npc,0x91c));
        if(stopped) {
            f<int>(ctl,0x1c)=0;
            real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
        }
        const Pose displayed=observe(1132,0,false);
        need(a.x==shownX && a.y==shownY && displayed.x==real_turn::pixel(shownX) && displayed.y==real_turn::pixel(shownY),
             "same-clock draw published a chord outside the new region");
        need(!a.edge && !a.failed && !a.drawAxis && !a.drawDirection && a.travelCarry==a.publishedCarry,
             "region invalidation kept unpublished edge state or fractional distance");
    }
}
static void spatialStopGeometryAndInvalidation() {
    begin("strict_spatial_stop_unpublished_reversal");auto& reverse=cursor();
    reverse.edge=1;reverse.nextX=101*real_turn::Q;reverse.nextY=100*real_turn::Q;
    f<float>(player,0x338)=20;
    samplePrivate(1016,false,real_turn::NativeSampleSource::Unknown,100,100);
    need(reverse.x==101*real_turn::Q && reverse.publishedX==100*real_turn::Q,
         "spatial Stop cancelled an unseen outgoing leg with a180-degree reversal");
    samplePrivate(1032,false,real_turn::NativeSampleSource::Unknown,100,100);
    need(reverse.x==101*real_turn::Q,"another tick reversed before publishing the stopped owner's tip");
    const Pose tip=observe(1032,0,false);need(tip.x==101,"draw failed to publish the stopped reversal tip");
    const int carry=reverse.travelCarry;observe(1040,8,false);
    need(reverse.x==101*real_turn::Q-(160*real_turn::Q*8+carry)/1000 && !reverse.extraSpeed,
         "stopped reversal replayed the unpublished waiting interval");

    begin("strict_spatial_stop_open_corner_chord",139,100);auto& corner=cursor();
    corner.edge=1;corner.nextX=140*real_turn::Q;corner.nextY=100*real_turn::Q;
    f<float>(player,0x338)=140;f<float>(player,0x33c)=20;
    samplePrivate(1016,false,real_turn::NativeSampleSource::Unknown,139,100);
    samplePrivate(1032,false,real_turn::NativeSampleSource::Normal,139,100);
    need(corner.x==140*real_turn::Q && corner.y<100*real_turn::Q && corner.drawAxis==3,
         "spatial Stop refused a proven open90-degree chord across ticks");
    const Pose shown=observe(1032,0,false);need(shown.x==140 && shown.y<100,"open stopped corner failed to publish");

    for(bool nativePrepared:{false,true}) {
        begin("strict_spatial_stop_region_revokes_unpublished_motion",119,100);
        vtable[1]=real_turn::testPathfind=reinterpret_cast<uintptr_t>(&regionCheckingFinder);
        samplePrivate(1016,false,real_turn::NativeSampleSource::Unknown,119,100);auto& region=cursor();
        samplePrivate(1032,false,real_turn::NativeSampleSource::Normal,119,100);
        need(region.x>120*real_turn::Q && region.publishedX==119*real_turn::Q,
             "stopped region fixture never crossed the old edge");
        regionBytes[3]=regionBytes[6]=2;
        if(nativePrepared) prepareRegion(reinterpret_cast<uintptr_t>(finder),&f<real_turn::NativePath>(npc,0x91c));
        const Pose invalidated=observe(1032,0,false);
        need(region.x==119*real_turn::Q && invalidated.x==119 && !region.edge && !region.drawAxis,
             "spatial Stop published an edge proved under an obsolete region");
        observe(1048,16,false);
        need(region.x==119*real_turn::Q && region.reason==real_turn::AutonomyReason::NoPath,
             "invalid region resumed stopped locomotion");
    }
    begin("strict_spatial_stop_invalid_target_consumes_time");normalStop(1000);
    f<uintptr_t>(game,0x4b34)=0;observe(1016,16,false);
    need(cursor().x==100*real_turn::Q && cursor().reason==real_turn::AutonomyReason::NoTarget,
         "spatial Stop moved without a current local target");
    f<uintptr_t>(game,0x4b34)=reinterpret_cast<uintptr_t>(player);observe(1024,8,false);
    need(cursor().x==100*real_turn::Q+160*real_turn::Q*8/1000,"target recovery replayed missing-target stopped time");

    begin("strict_spatial_stop_identity_replacement");normalStop(1016);
    f<unsigned short>(npc,0x328)=20002;f<float>(npc,0x338)=300;observe(1024,8);
    need(cursor().id==20002 && cursor().x==300*real_turn::Q && !cursor().stopOwner,
         "replacement identity inherited stopped locomotion");
    begin("strict_spatial_stop_scene_clock_rewind");normalStop(1016);
    f<float>(npc,0x338)=300;observe(5,0);
    need(cursor().x==300*real_turn::Q && !cursor().stopOwner,"rewound scene inherited stopped locomotion");

    begin("strict_spatial_stop_clock_wrap");
    cursor().clock=cursor().nativeTick=cursor().authorityTick=0xffffffe0u;
    f<uint32_t>(game,0x4b48)=0xffffffe0u;real_turn::state().sceneTick=0xffffffe0u;
    samplePrivate(0xfffffff0u,false,real_turn::NativeSampleSource::Unknown,100,100);
    real_turn::state().sceneTick=0xfffffff0u;observe(0x20u,48,false);
    need(cursor().x==100*real_turn::Q+160*real_turn::Q*64/1000 && cursor().stopOwner,
         "unsigned game-clock wrap replayed elapsed or retained an obsolete32ms stop window");
}
static void longer(unsigned fps) {
    begin("strict_long_multi_corner");auto& a=cursor();
    const unsigned destinations[4][2]={{4,2},{4,4},{2,4},{2,2}};unsigned goal=0;
    unsigned long long travelled=0;unsigned turns=0;
    for(unsigned frame=1;frame<=fps*180;++frame) {
        const unsigned now=1000+frame*1000/fps;
        const unsigned* dest=destinations[goal];
        f<float>(player,0x338)=float(dest[0]*40+20);f<float>(player,0x33c)=float(dest[1]*40+20);
        // Vary serial/heading/alignment continuously, holding reference inside
        // the deadband. No field in this sequence may own the private route.
        const float nativeX=float(a.x)/real_turn::Q,nativeY=float(a.y)/real_turn::Q;
        f<unsigned char>(ctl,0x20)=static_cast<unsigned char>((frame+1)%4);
        f<unsigned>(ctl,0x3c)=frame*3;f<int>(ctl,0x44)=frame%7==0?2:0;
        // Change native pose AFTER the before snapshot. This is actual
        // position evidence, not a fake fresh packet inferred from a tick.
        const int px=a.x,py=a.y;samplePrivate(now,true,real_turn::NativeSampleSource::Unknown,nativeX,nativeY);
        observe(now,0,false);
        need(!a.correcting && a.active,"long session lost autonomous owner");
        const int distance=std::abs(a.x-px)+std::abs(a.y-py);
        travelled+=distance;
        need(distance<=4*real_turn::Q,"local corner introduced a jump");
        if(real_turn::cell(a.x)==int(dest[0]) && real_turn::cell(a.y)==int(dest[1]) && !a.edge) {goal=(goal+1)%4;++turns;}
    }
    // Calls scale with grid edges and turns, not with rendering frequency.
    need(a.finderCalls<=travelled/(40*real_turn::Q)*4+turns*2+16,"normal route performed per-frame pathfinding");
    need(travelled>20000ull*real_turn::Q && turns>200,"long session failed to sustain independent movement");
    std::printf("fps=%u travelled_px=%llu turns=%u finder_calls=%u\n",fps,travelled/real_turn::Q,turns,a.finderCalls);
}
static void lifecycle() {
    begin("strict_lifecycle");observe(1016,16);
    const int oldX=cursor().x;f<uint32_t>(game,0x4b48)=5;
    f<float>(npc,0x338)=300;real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
    need(cursor().x==300*real_turn::Q && cursor().x!=oldX,"scene rewind reused old private point");
    f<int>(stats,0xe0)=0^0x1234;
    int x=7,y=9;need(!real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y),"dead private actor still drawn");
    need(x==7 && y==9,"dead actor altered sprite");
    need(own()==nullptr,"draw-only death retained private actor identity");
    f<int>(stats,0xe0)=100^0x1234;f<float>(npc,0x338)=600;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);
    need(cursor().x==600*real_turn::Q,"same-address revival reused pre-death position");
    enqueue(f<unsigned>(ctl,0x3c)+1,900,100,0,1);observe(5,0);
    need(cursor().x==900*real_turn::Q,"explicit displacement was suppressed by private owner");
}
static void unpublishedReversal() {
    begin("strict_unpublished_reversal");observe(1000,0);
    f<uint32_t>(game,0x4b48)=1062;real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),62);
    const int tip=cursor().x;need(tip>109*real_turn::Q,"reversal fixture never advanced");
    samplePrivate(1070,true,real_turn::NativeSampleSource::Normal,60,100);
    need(cursor().x==tip,"unpublished outgoing leg was cancelled by reversal");
    const Pose shown=observe(1070,0,false);
    need(shown.x==real_turn::pixel(tip),"first reversal draw did not publish turning point");
    observe(1078,8);need(cursor().x<tip,"reversal did not resume after turning point publication");
}
#ifndef QQT_STRICT_TEST_MAIN
#define QQT_STRICT_TEST_MAIN main
#endif
int QQT_STRICT_TEST_MAIN() {
    static_assert(sizeof(real_turn::Track)==240 && sizeof(real_turn::State)==61480,"legacy ABI must remain");
    insideAllSources();exactThreshold();stopAndFailure();spatialStopClocks();spatialStopSources();spatialStopFreshness();
    spatialStopThresholds();spatialStopFractionalEntry();spatialStopRouteAndLife();blockedCatchUpDeceleration();nativeRegionPreparation();nativeRegionInvalidation();
    spatialStopGeometryAndInvalidation();lifecycle();unpublishedReversal();
    for(unsigned fps:{64u,128u,256u}) longer(fps);
    std::printf("checks=%u failures=%u\n",checks,failures);return failures?1:0;
}
