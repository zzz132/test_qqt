// Owned geometry/native-controller fixture. Real wire authentication and
// localhost server relay have separate tests; this is not gameplay acceptance.
#define QQT_STRICT_TEST_MAIN HistoricalStrictCases
#include "peer_strict_autonomy_test.cpp"
static real_turn::RouteIntent hostIntent{};
static bool available;
static bool intentReader(uintptr_t g,uintptr_t e,unsigned id,real_turn::RouteIntent& out){
    if(!available || g!=reinterpret_cast<uintptr_t>(game) || e!=reinterpret_cast<uintptr_t>(npc) || id!=20001)return false;
    out=hostIntent;return true;
}
static void startIntent(const char* name){
    real_turn::readRouteIntent=nullptr;begin(name);available=true;
    hostIntent={123,1,1,1,100*real_turn::Q,100*real_turn::Q,160*real_turn::Q,37,2,1,1,1};
    f<float>(player,0x338)=20;f<float>(player,0x33c)=100;
    real_turn::readRouteIntent=&intentReader;observe(1000,0);
    need(cursor().intentActive,"host intent was not installed");
}
static void intentBeatsDelayedNormal(){
    startIntent("host_goal_not_secondary_player");
    for(unsigned now=1008;now<=1600;now+=8){
        if((now-1000)%32==0){++hostIntent.sequence;hostIntent.x=100*real_turn::Q+int((uint64_t(now-1000)*160*real_turn::Q)/1000);}
        // Every legacy packet says move upward or stop at an old point.
        // They remain native state, but are not new presentation authority.
        samplePrivate(now,(now/8)%2!=0,real_turn::NativeSampleSource::Normal,100,100);
        f<unsigned char>(ctl,0x20)=1;observe(now,0,false);
        need(cursor().y==100*real_turn::Q && cursor().moving && !cursor().correcting && !cursor().modeChanges,
             "legacy stop/heading/pose overrode fresh host target");
    }
    need(cursor().x==196*real_turn::Q,"host goal route did not retain160px/s while local player was opposite");
}
static void newSamplesOnlyAndFallback(){
    startIntent("host_sample_is_single_qualification");auto& a=cursor();
    a.x=a.publishedX=130*real_turn::Q;observe(1000,0);need(!a.correcting,"exact30 started host correction");
    for(unsigned now=1008;now<=1248;now+=8)observe(now,8);
    need(!a.correcting && !a.modeChanges,"same host sequence repeatedly qualified an old reference");
    ++hostIntent.sequence;observe(1248,0);need(a.correcting,"fresh outside sample failed to start bounded convergence");
    const int x=a.x,y=a.y;available=false;observe(1248,0);
    need(!a.intentActive && a.x==x && a.y==y && !a.correcting,"sideband expiry snapped point or retained host edge");
    available=true;++hostIntent.sequence;hostIntent.x=a.x;observe(1248,0);
    need(a.intentActive && a.x==x && a.y==y,"sideband recovery snapped point");
    hostIntent.moving=hostIntent.hasTarget=0;++hostIntent.sequence;observe(1256,8);
    const int stopX=a.x,stopY=a.y;observe(1272,16);
    need(!a.moving && a.x==stopX && a.y==stopY,"host stop was replaced by local player's goal");
}
static void nativeDiscontinuityWins(){
    startIntent("host_snapshot_cannot_undo_native_explicit");
    samplePrivate(1008,true,real_turn::NativeSampleSource::Explicit,300,300);auto& a=cursor();
    need(!a.intentActive && a.intentDisabled && a.x==300*real_turn::Q && a.y==300*real_turn::Q,"explicit did not reset optional route");
    ++hostIntent.sequence;observe(1008,0);
    need(!a.intentActive && a.intentDisabled,"late ordinary snapshot undid native explicit move");
    ++hostIntent.localRevision;observe(1008,0);
    need(!a.intentActive && a.intentDisabled,"new epoch at an old faraway pose undid native explicit move");
    hostIntent.x=hostIntent.y=300*real_turn::Q;observe(1008,0);
    need(a.intentActive && !a.intentDisabled && a.x==300*real_turn::Q && a.y==300*real_turn::Q,
         "fresh nearby authority failed to rearm after a warp without a scene restart");
}
static void retainsProvenNativeRemoteSpeed(){
    startIntent("host_goal_with_native_remote_speed");hostIntent.speed=0;++hostIntent.sequence;
    f<float>(npc,0x3b0)=3.5f;observe(1000,0);
    for(unsigned now=1001;now<=1100;++now)observe(now,1);
    need(cursor().moving && cursor().x==114*real_turn::Q,"zero sideband speed stopped native140px/s locomotion");
    f<float>(npc,0x3b0)=7;
    for(unsigned now=1101;now<=1200;++now)observe(now,1);
    need(cursor().x==142*real_turn::Q,"host target overrode a real native speed update");
}
static void synchronizedGoalDoesNotStopAtCellEntry(){
    startIntent("synchronized_goal_changes_inside_cell");
    for(unsigned dt=1;dt<=250;++dt){
        // A fresh goal update (or correction release) invalidates an edge
        // after the display has already entered its destination cell.
        if(dt==201){hostIntent.col=3;hostIntent.row=2;}
        ++hostIntent.sequence;hostIntent.x=100*real_turn::Q+int(uint64_t(dt)*160*real_turn::Q/1000);
        observe(1000+dt,1);
        if(dt==225)need(cursor().x>132*real_turn::Q,"synchronized route stopped inside target cell instead of continuing its legal leg");
    }
    need(cursor().x==140*real_turn::Q && cursor().y==100*real_turn::Q,"synchronized waypoint center was not reached at native speed");
}
static void stationaryHostGoalDoesNotBounceAtThirty(){
    startIntent("stationary_native_walk_goal_is_a_hold");auto& a=cursor();
    hostIntent.x=500*real_turn::Q;hostIntent.y=460*real_turn::Q;
    hostIntent.col=11;hostIntent.row=11;hostIntent.moving=0;hostIntent.hasTarget=1;
    a.x=a.publishedX=471*real_turn::Q;a.y=a.publishedY=460*real_turn::Q;
    ++hostIntent.sequence;observe(1000,0);
    int settledX=0,settledY=0;
    for(unsigned dt=1;dt<=2000;++dt){
        if(dt%32==0)++hostIntent.sequence;
        // Native still reports a walking controller and ordinary directions.
        samplePrivate(1000+dt,true,real_turn::NativeSampleSource::Normal,500,460);
        observe(1000+dt,0,false);
        need(!a.moving && !a.correcting && !a.modeChanges,"stationary host caused repeated30px catch-up cycles");
        if(dt==100){settledX=a.x;settledY=a.y;}
        if(dt>100)need(a.x==settledX && a.y==settledY,"held destination kept pulling the peer out of its30px ball");
    }
}
static void longCorners(unsigned fps){
    startIntent("host_goal_long_corners");auto& a=cursor();unsigned now=1000,previous=1000,changes=0;
    for(unsigned frame=1;frame<=fps*180;++frame){
        now=1000+uint32_t(uint64_t(frame)*1000/fps);
        if(now-previous>=32){
            previous=now;++hostIntent.sequence;hostIntent.x=a.x;hostIntent.y=a.y;
            const unsigned leg=(now-1000)/1000%4;
            const unsigned char cols[]={7,7,2,2},rows[]={2,7,7,2};
            if(hostIntent.col!=cols[leg] || hostIntent.row!=rows[leg])++changes;
            hostIntent.col=cols[leg];hostIntent.row=rows[leg];
        }
        const int x=a.x,y=a.y;observe(now,now-a.clock);
        const int d=std::abs(a.x-x)+std::abs(a.y-y);
        need(d<=160*real_turn::Q*17/1000+2,"normal corner exceeded cadence/speed bound");
        need(a.active && a.intentActive && !a.correcting && !a.modeChanges,"long host-target route fell into old native correction");
    }
    need(changes>=175,"long test did not change target cells");
    std::printf("host_intent fps=%u duration_ms=180000 target_changes=%u finder=%u mode_changes=%u\n",fps,changes,a.finderCalls,a.modeChanges);
}
int main(){
#ifdef QQT_INTENT_GOAL_ALIGNMENT_ONLY
    synchronizedGoalDoesNotStopAtCellEntry();
#else
    intentBeatsDelayedNormal();newSamplesOnlyAndFallback();nativeDiscontinuityWins();retainsProvenNativeRemoteSpeed();
    synchronizedGoalDoesNotStopAtCellEntry();stationaryHostGoalDoesNotBounceAtThirty();
    for(unsigned fps:{64u,128u,256u})longCorners(fps);
#endif
    real_turn::readRouteIntent=nullptr;
    std::printf("host_intent checks=%u failures=%u\n",checks,failures);return failures?1:0;
}
