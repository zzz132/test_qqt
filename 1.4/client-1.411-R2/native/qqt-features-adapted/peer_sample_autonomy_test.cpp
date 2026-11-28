// Owned, bounded input controls for sample-driven display correction. The
// finder/normal receiver are the existing scalar fixture, not full native AI.
#define QQT_STRICT_TEST_MAIN HistoricalStrictRegressionCases
#include "peer_strict_autonomy_test.cpp"

static void fixedReference(bool ticks) {
    begin(ticks?"sample_old_pose_ticks":"sample_old_pose_draws");
    int carry=0,expected=100*real_turn::Q;
    unsigned reversals=0,still=0;int previous=cursor().x,previousSign=0,previousPixel=100;
    for(unsigned now=1008;now<=1248;now+=8) {
        expected+=(160*real_turn::Q*8+carry)/1000;carry=(160*real_turn::Q*8+carry)%1000;
        const Pose p=observe(now,8,ticks);auto& a=cursor();
        const int sign=a.x>previous?1:a.x<previous?-1:0;
        if(sign && previousSign && sign!=previousSign) ++reversals;
        if(sign) previousSign=sign;
        if(p.x==previousPixel) ++still;
        previous=a.x;previousPixel=p.x;
    }
    std::printf("old_reference ticks=%u elapsed=248 x=%.6f changes=%u reversals=%u integer_still_frames=%u\n",
                unsigned(ticks),double(cursor().x)/real_turn::Q,cursor().modeChanges,reversals,still);
    need(cursor().x==expected && !cursor().correcting && cursor().modeChanges==0 && !reversals,
         "old reference repeatedly steered a moving owner without a new qualifying observation");
}
static void delayedCorner() {
    begin("sample_delayed_L_turn");auto& a=cursor();
    // A previously drawn cursor29px ahead is a legal initial condition. The
    // old reference remains fixed for120ms; one ordinary sample then arrives.
    a.x=a.publishedX=129*real_turn::Q;
    f<float>(player,0x338)=140;f<float>(player,0x33c)=20;
    unsigned reversals=0,still=0;int previousX=a.x,previousY=a.y,lastDirection=-1;
    int previousPixelX=129,previousPixelY=100;
    for(unsigned now=1008;now<=1240;now+=8) {
        if(now==1120) enqueue(f<unsigned>(ctl,0x3c)+1,119,100,0);
        const Pose p=observe(now,8);
        const int direction=a.x>previousX?0:a.x<previousX?2:a.y<previousY?1:a.y>previousY?3:-1;
        if(direction>=0 && lastDirection>=0 && direction==(lastDirection^2)) ++reversals;
        if(direction>=0) lastDirection=direction;
        if(p.x==previousPixelX && p.y==previousPixelY) ++still;
        previousX=a.x;previousY=a.y;previousPixelX=p.x;previousPixelY=p.y;
    }
    std::printf("delayed_L elapsed=240 x=%.6f y=%.6f changes=%u reversals=%u integer_still_frames=%u\n",
                double(a.x)/real_turn::Q,double(a.y)/real_turn::Q,a.modeChanges,reversals,still);
    need(a.x==140*real_turn::Q && a.y<75*real_turn::Q && a.modeChanges==0 && !reversals,
         "delayed L-turn replaced the local corner with a boundary oscillation");
}
static void sameSpeedNative() {
    begin("sample_native_equal_speed");
    real_turn::testAdvanceMove=reinterpret_cast<uintptr_t>(&advance);
    for(unsigned now=1016;now<=2008;now+=16) {
        observe(now,16);auto& a=cursor();
        need(!a.correcting && !a.modeChanges && a.reason==real_turn::AutonomyReason::Moving,
             "actual same-speed native displacement created a spurious correction/stale pause");
        need(std::fabs(float(a.x)/real_turn::Q-f<float>(npc,0x338))<0.01f,
             "same-speed straight native movement diverged from its private integral");
        need(a.authorityTick==1000,"local native integration was mistaken for a newly received sample");
    }
}
static void observationEligibility() {
    for(auto source:{real_turn::NativeSampleSource::Unknown,real_turn::NativeSampleSource::Continuous,
                     real_turn::NativeSampleSource::Alignment}) {
        begin("sample_serial_is_not_position_evidence");auto& a=cursor();
        a.x=a.publishedX=131*real_turn::Q;
        samplePrivate(1016,true,source,100,100);
        need(!a.correcting && a.authorityTick==1000,"serial/source label without position evidence refreshed or started correction");
        const int x=a.x;samplePrivate(1016,true,real_turn::NativeSampleSource::Normal,100,100);
        need(a.correcting && a.authorityTick==1016 && a.x==x,
             "completed Normal with identical pose failed to decide correction at receipt");
        const int extra=a.extraSpeed;observe(1016,0,false);
        need(a.x==x && a.extraSpeed==extra,"same-clock qualified sample/draw duplicated movement");
    }
    for(bool vertical:{false,true}) {
        begin("sample_binary32_sub_Q10_position_change");auto& a=cursor();
        if(vertical) a.y=a.publishedY=131*real_turn::Q;else a.x=a.publishedX=131*real_turn::Q;
        const float next=std::nextafter(100.0f,101.0f);
        need(int(next*real_turn::Q)==100*real_turn::Q,"sub-Q10 native fixture lost its binary32-only change");
        samplePrivate(1000,true,real_turn::NativeSampleSource::Unknown,vertical?100:next,vertical?next:100);
        need(!a.correcting && a.authorityTick==1000,"binary32-only native change manufactured receipt qualification");
    }
    for(auto source:{real_turn::NativeSampleSource::Unknown,real_turn::NativeSampleSource::Continuous,
                     real_turn::NativeSampleSource::Alignment}) {
        begin("sample_full_native_XY_change_is_not_receipt");auto& a=cursor();
        samplePrivate(1016,true,source,200,100);
        need(!a.correcting && a.authorityTick==1000 && a.modeChanges==0,
             "same/changed serial Unknown or local advance used a full XY shift as a packet witness");
        samplePrivate(1016,true,real_turn::NativeSampleSource::Normal,200,100);
        need(a.correcting && a.authorityTick==1016 && a.modeChanges==1,
             "proved new Normal sample failed to decide outside error after rejecting local XY");
    }
    for(unsigned count:{0u,2u,4u}) {
        begin("sample_completed_Normal_with_backlog");auto& a=cursor();a.x=a.publishedX=131*real_turn::Q;
        // The native stand-in executes exactly one real normal-receive hook.
        // Queue-count>1 cannot supply a prefix witness, but that completed
        // normal branch is independent positive source evidence.
        f<unsigned>(ctl,0x14)=count;enqueue(1,100,100,0);observe(1016,16);f<unsigned>(ctl,0x14)=0;
        std::printf("normal_control queue=%u authority_tick=%u mode=%u commits=%u old=%u x=%.6f\n",count,
                    a.authorityTick,unsigned(a.correcting),nativeCommits,nativeOld,double(a.x)/real_turn::Q);
        need(a.authorityTick==1016 && a.modeChanges>=1 && nativeCommits==1,
             "valid completed Normal was rejected because the queue had a backlog");
    }
}
static void oneDecisionPerObservation() {
    begin("sample_inside_receipt_has_no_delayed_permission");auto& a=cursor();
    enqueue(1,100,100,0);observe(1008,8);
    need(a.authorityTick==1008 && !a.correcting,"inside Normal receipt failed its initial decision");
    for(unsigned now=1016;now<=1256;now+=8) observe(now,8,false);
    need(a.x>140*real_turn::Q && !a.correcting && !a.modeChanges,
         "inside observation left a delayed correction permission for later draws");
    enqueue(2,100,100,0);observe(1256,0);
    need(a.correcting && a.modeChanges==1,"next actual outside Normal receipt failed to start correction");

    begin("sample_first_exact_entry_consumes_observation");auto& b=cursor();
    b.x=b.publishedX=int(129.9*real_turn::Q);b.extraSpeed=80*real_turn::Q;
    f<float>(player,0x338)=20;
    samplePrivate(1001,true,real_turn::NativeSampleSource::Normal,160,100);
    need(b.x==130*real_turn::Q && !b.correcting && b.modeChanges==2 && b.edge && b.nextX<b.x,
         "first exact entry kept the old host edge or failed to prove a new local edge within the same ms");
    observe(1001,0,false);observe(1009,8,false);
    need(b.x<130*real_turn::Q && !b.correcting && b.modeChanges==2,
         "released observation re-entered correction after its local edge left30");
}
static void authorityFreshness() {
    {
        const bool stopped=true;
        begin("sample_Stop_authority_freshness");
        samplePrivate(1000,false,real_turn::NativeSampleSource::Normal,100,100);
        auto& a=cursor();
        for(unsigned now=1008;now<=1248;now+=8) {
            samplePrivate(now,!stopped,real_turn::NativeSampleSource::Unknown,100,100);observe(now,0,false);
        }
        samplePrivate(1250,!stopped,real_turn::NativeSampleSource::Unknown,100,100);
        need(a.nativeTick==1250 && a.authorityTick==1000 && a.reason!=real_turn::AutonomyReason::Stale,
             "authority250 boundary was shortened or refreshed by a plain native tick");
        const int x=a.x,y=a.y;
        for(unsigned now:{1251u,1300u,1400u}) {
            samplePrivate(now,!stopped,real_turn::NativeSampleSource::Unknown,100,100);
            need(a.x==x && a.y==y && a.reason==real_turn::AutonomyReason::Stale,
                 "continuing native ticks/serials bypassed authority expiry or followed an old reference");
        }
        // Restore a valid sample at the current cursor. Its first call only
        // consumes the expired8ms; the next8ms starts a new legal interval.
        samplePrivate(1408,!stopped,real_turn::NativeSampleSource::Normal,float(x)/real_turn::Q,float(y)/real_turn::Q);
        need(a.x==x && a.y==y && a.authorityTick==1408 && a.clock==1408,
             "new authority replayed an interval spent stale");
        const int carry=a.travelCarry;observe(1416,8,false);
        need(a.x==x+(160*real_turn::Q*8+carry)/1000 && a.y==y,
             "freshness recovery replayed consumed time or lost its new legal interval");
    }
    begin("sample_same_clock_freshness_recovery");auto& a=cursor();
    for(unsigned now:{1100u,1200u,1251u}) observe(now,now-a.clock);
    const int x=a.x,carry=a.travelCarry;
    samplePrivate(1251,true,real_turn::NativeSampleSource::Normal,float(x)/real_turn::Q,100);
    observe(1251,0,false);
    need(a.x==x && a.travelCarry==carry && a.authorityTick==1251,"same-clock recovery consumed time twice");

    begin("sample_qualified_restore_respects_clock_gap");auto& gap=cursor();
    samplePrivate(1400,true,real_turn::NativeSampleSource::Normal,100,100);
    need(gap.x==100*real_turn::Q && gap.clock==1400 && gap.authorityTick==1400 && !gap.edge,
         "new authority revived a greater-than100ms clock gap");

    begin("sample_moving_permission_uses_native_tick_not_qualification");auto& moving=cursor();
    for(unsigned now=1008;now<=1800;now+=8) {
        const int x=moving.x;
        samplePrivate(now,true,real_turn::NativeSampleSource::Unknown,100,100);observe(now,0,false);
        need(moving.x>x && moving.authorityTick==1000 && moving.nativeTick==now &&
             moving.reason==real_turn::AutonomyReason::Moving && !moving.correcting && !moving.modeChanges,
             "moving owner froze on an unqualified sample or drew a new correction from the old reference");
    }
    const int movingX=moving.x;
    samplePrivate(1800,true,real_turn::NativeSampleSource::Unknown,100,100);observe(1800,0,false);
    need(moving.x==movingX && moving.authorityTick==1000,"same-clock native tick consumed time or certified Unknown");

    begin("sample_old_correction_expires_to_local_route");auto& expired=cursor();
    f<float>(player,0x338)=20;
    samplePrivate(1000,true,real_turn::NativeSampleSource::Normal,200,100);
    need(expired.correcting,"fresh outside observation did not open its correction");
    for(unsigned now=1008;now<=1248;now+=8) {samplePrivate(now,true,real_turn::NativeSampleSource::Unknown,200,100);observe(now,0,false);}
    need(expired.correcting,"old correction expired before250ms");
    const int beforeExpiry=expired.x;
    samplePrivate(1251,true,real_turn::NativeSampleSource::Unknown,200,100);observe(1251,0,false);
    need(!expired.correcting && expired.modeChanges==2 && expired.authorityTick==1000 &&
         expired.reason!=real_turn::AutonomyReason::Stale && expired.x<=beforeExpiry,
         "expired correction kept steering the old host edge or froze local locomotion");
    const int localX=expired.x;
    samplePrivate(1259,true,real_turn::NativeSampleSource::Unknown,200,100);observe(1259,0,false);
    need(expired.x<localX && !expired.correcting && expired.modeChanges==2,
         "old reference reacquired correction without a new qualified observation");
    samplePrivate(1259,true,real_turn::NativeSampleSource::Normal,200,100);
    need(expired.correcting && expired.authorityTick==1259 && expired.modeChanges==3,
         "new qualified outside observation could not open a new correction after expiry");

    begin("sample_native_tick_gap_still_stops_moving_owner");auto& missing=cursor();
    for(unsigned now:{1100u,1200u,1251u}) observe(now,now-missing.clock,false);
    need(missing.reason==real_turn::AutonomyReason::Stale && missing.nativeTick==1000,
         "moving permission bypassed the original native-tick250 safety gate");

    begin("sample_first_Stop_after_unqualified_moving_interval");auto& firstStop=cursor();
    firstStop.x=firstStop.publishedX=int(129.9*real_turn::Q);
    firstStop.clock=firstStop.nativeTick=1250;
    samplePrivate(1251,false,real_turn::NativeSampleSource::Normal,100,100);
    std::printf("expired_first_Stop x=%.6f mode=%u changes=%u clock=%u\n",double(firstStop.x)/real_turn::Q,
                unsigned(firstStop.correcting),firstStop.modeChanges,firstStop.clock);
    need(firstStop.stopOwner && !firstStop.moving && !firstStop.correcting && firstStop.x<=130*real_turn::Q,
         "qualified first Stop settled its old interval as unrestricted moving and self-created a correction");

    begin("sample_expired_inside_receipt_decides_before_local_elapsed");auto& inside=cursor();
    inside.x=inside.publishedX=int(129.9*real_turn::Q);inside.clock=inside.nativeTick=1250;
    samplePrivate(1251,true,real_turn::NativeSampleSource::Normal,100,100);
    need(!inside.correcting && !inside.modeChanges && inside.x>130*real_turn::Q && inside.authorityTick==1251,
         "inside receipt was decided after unrestricted old elapsed moved the private cursor outside30");

    begin("sample_native_liveness_resume_consumes_pause");auto& nativePause=cursor();
    for(unsigned now:{1100u,1200u,1251u,1300u}) observe(now,now-nativePause.clock,false);
    const int pausedX=nativePause.x;
    samplePrivate(1308,true,real_turn::NativeSampleSource::Normal,float(pausedX)/real_turn::Q,100);
    need(nativePause.x==pausedX && nativePause.nativeTick==1308 && nativePause.authorityTick==1308,
         "qualified sample replayed time paused by the original native-tick gate");
    observe(1316,8,false);need(nativePause.x>pausedX,"native-liveness recovery did not resume its new interval");

    begin("sample_Stop_to_moving_releases_expired_steering");auto& stoppedCorrection=cursor();
    samplePrivate(1000,false,real_turn::NativeSampleSource::Normal,200,100);
    for(unsigned now=1008;now<=1248;now+=8) {
        samplePrivate(now,false,real_turn::NativeSampleSource::Unknown,200,100);observe(now,0,false);
    }
    samplePrivate(1251,false,real_turn::NativeSampleSource::Unknown,200,100);
    const int stoppedX=stoppedCorrection.x;
    samplePrivate(1252,true,real_turn::NativeSampleSource::Unknown,200,100);
    need(stoppedCorrection.x==stoppedX && !stoppedCorrection.correcting && stoppedCorrection.modeChanges==2 &&
         stoppedCorrection.authorityTick==1000,
         "moving resume retained expired Stop correction or replayed the paused interval");
}
static void singleCompletionWitness() {
    alignas(4) static uintptr_t head[2],node[3];
    alignas(4) static unsigned char packet[0x40];
    const auto queue=[&](unsigned serial,int moving=1,int explicitFlag=0,unsigned char direction=0) {
        std::memset(packet,0,sizeof packet);
        f<unsigned>(packet,0)=500000; // Event time is NOT proved to share the local game-clock epoch.
        f<unsigned>(packet,4)=serial;f<int>(packet,8)=moving;f<int>(packet,0xc)=explicitFlag;
        f<unsigned char>(packet,0x10)=direction;
        head[0]=head[1]=reinterpret_cast<uintptr_t>(node);
        node[0]=node[1]=reinterpret_cast<uintptr_t>(head);node[2]=reinterpret_cast<uintptr_t>(packet);
        f<uintptr_t>(ctl,0x10)=reinterpret_cast<uintptr_t>(head);f<unsigned>(ctl,0x14)=1;
    };
    for(unsigned delta:{2u,3u,6u}) {
        begin("single_ordinary_completion_separate_from_legacy_Normal");queue(delta);
        f<uint32_t>(game,0x4b48)=1016;
        real_turn::TickObservationIdentity before={};
        need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),before),"single before identity invalid");
        const auto observed=real_turn::captureNextSource(before,true);
        need(observed.ordinarySingle && !observed.ready && observed.ordinarySerial==delta,
             "single gap failed its independent candidate or relaxed legacy ready/+1");
        real_turn::CommitObservationWindow window={};window.before=before;
        auto after=before;after.serial=delta;
        need(real_turn::completedOrdinarySingle(observed,window,true,after),"proven same-pose sole ordinary commit rejected");
        need(real_turn::consumedSource(observed,window,true,after)==real_turn::NativeSampleSource::Unknown,
             "single gap completion changed legacy NativeSampleSource::Normal math");
        need(!real_turn::completedOrdinarySingle(observed,window,false,after),"revoked owner window was used");
        auto invalid=window;invalid.invalidated=1;
        need(!real_turn::completedOrdinarySingle(observed,invalid,true,after),"nested/invalidated owner window was used");
        invalid=window;invalid.advanceCalls=1;
        need(!real_turn::completedOrdinarySingle(observed,invalid,true,after),"mixed native advance certified a direct commit");
        invalid=window;invalid.sourceCalls=1;
        need(!real_turn::completedOrdinarySingle(observed,invalid,true,after),"normal-hook/mixed source borrowed single direct proof");
        invalid=window;invalid.sourceInvalid=1;
        need(!real_turn::completedOrdinarySingle(observed,invalid,true,after),"invalid source borrowed single direct proof");
        for(unsigned variant=0;variant<8;++variant) {
            auto rejected=after;
            if(variant==0) rejected.serial=before.serial;
            if(variant==1) ++rejected.serial;
            if(variant==2) ++rejected.now;
            if(variant==3) ++rejected.game;
            if(variant==4) ++rejected.id;
            if(variant==5) rejected.moving=0;
            if(variant==6) rejected.direction=2;
            if(variant==7) rejected.native44=2;
            need(!real_turn::completedOrdinarySingle(observed,window,true,rejected),
                 "unconsumed/changed-identity or mismatched native post-state certified completion");
        }
        cursor().x=cursor().publishedX=131*real_turn::Q;
        f<unsigned>(ctl,0x3c)=delta;
        need(real_turn::strictAutonomyTick(*own(),before,after,real_turn::NativeSampleSource::Unknown,
              real_turn::completedOrdinarySingle(observed,window,true,after)),"completed single private tick rejected");
        need(cursor().authorityTick==1016 && cursor().modeChanges>=1,
             "completed single gap did not refresh authority or decide its outside error now");
    }
    for(unsigned variant=0;variant<9;++variant) {
        begin("single_candidate_negative");queue(2);
        if(variant==0) queue(0);
        if(variant==1) queue(0xfffffffeu);
        if(variant==2) queue(0x80000000u);
        if(variant==3) queue(2,0);
        if(variant==4) queue(2,1,1);
        if(variant==5) queue(2,1,0,4);
        if(variant==6) f<unsigned>(ctl,0x14)=2;
        if(variant==7) head[1]=reinterpret_cast<uintptr_t>(head);
        if(variant==8) node[0]=reinterpret_cast<uintptr_t>(node);
        real_turn::TickObservationIdentity before={};
        need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),before),"negative before identity invalid");
        need(!real_turn::captureNextSource(before,true).ordinarySingle,
             "same/backward/ambiguous/explicit/malformed queue supplied ordinary completion permission");
    }
    begin("single_forward_serial_wrap");f<unsigned>(ctl,0x3c)=0xfffffffeu;queue(1);
    real_turn::TickObservationIdentity before={};
    need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),before),"wrap before identity invalid");
    const auto wrapped=real_turn::captureNextSource(before,true);auto after=before;after.serial=1;
    real_turn::CommitObservationWindow window={};window.before=before;
    need(wrapped.ordinarySingle && real_turn::completedOrdinarySingle(wrapped,window,true,after),
         "forward modulo serial wrap was mistaken for a backward event");
}
static void retainedPairCompletionWitness() {
    alignas(4) static uintptr_t head[2],first[3],last[3];
    alignas(4) static unsigned char prefix[0x40],tail[0x40];
    const auto queue=[&](unsigned delta) {
        std::memset(prefix,0,sizeof prefix);std::memset(tail,0,sizeof tail);
        f<unsigned>(prefix,0)=900000;f<unsigned>(tail,0)=900020;
        f<unsigned>(prefix,4)=f<unsigned>(ctl,0x3c);f<unsigned>(tail,4)=f<unsigned>(ctl,0x3c)+delta;
        f<int>(prefix,8)=f<int>(tail,8)=1;
        head[0]=reinterpret_cast<uintptr_t>(first);head[1]=reinterpret_cast<uintptr_t>(last);
        first[0]=head[1];first[1]=reinterpret_cast<uintptr_t>(head);first[2]=reinterpret_cast<uintptr_t>(prefix);
        last[0]=reinterpret_cast<uintptr_t>(head);last[1]=head[0];last[2]=reinterpret_cast<uintptr_t>(tail);
        f<uintptr_t>(ctl,0x10)=reinterpret_cast<uintptr_t>(head);f<unsigned>(ctl,0x14)=2;
    };
    for(unsigned delta:{2u,3u,6u}) {
        begin("retained_current_plus_sole_new_candidate");queue(delta);f<unsigned>(game,0x4b48)=1016;
        real_turn::TickObservationIdentity before={};
        need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),before),"pair before identity invalid");
        const auto observed=real_turn::captureNextSource(before,true);auto after=before;after.serial=delta;
        real_turn::CommitObservationWindow window={};window.before=before;
        need(observed.ordinarySingle && observed.queueCount==2 && !observed.ready && observed.ordinarySerial==delta,
             "retained current plus sole ordinary new tail was not a separate bounded candidate");
        need(real_turn::completedOrdinarySingle(observed,window,true,after),"pair native postconditions rejected completion");
        need(real_turn::consumedSource(observed,window,true,after)==real_turn::NativeSampleSource::Unknown,
             "pair candidate widened the legacy Normal/+1 contract");
        auto pending=after;pending.serial=before.serial;
        need(!real_turn::completedOrdinarySingle(observed,window,true,pending),"unconsumed pair tail refreshed qualification");
        auto nested=window;nested.invalidated=1;
        need(!real_turn::completedOrdinarySingle(observed,nested,true,after),"pair borrowed a nested/revoked window");
        cursor().x=cursor().publishedX=131*real_turn::Q;f<unsigned>(ctl,0x3c)=delta;
        need(real_turn::strictAutonomyTick(*own(),before,after,real_turn::NativeSampleSource::Unknown,
             real_turn::completedOrdinarySingle(observed,window,true,after)),"pair private tick rejected");
        need(cursor().authorityTick==1016 && cursor().modeChanges>=1,"completed pair did not qualify its one outside receipt");
    }
    for(unsigned variant=0;variant<20;++variant) {
        begin("retained_pair_candidate_negative");queue(2);
        if(variant==0) f<unsigned>(prefix,4)=1;
        if(variant==1) f<unsigned>(tail,4)=0;
        if(variant==2) f<unsigned>(tail,4)=0xfffffffeu;
        if(variant==3) f<unsigned>(tail,4)=0x80000000u;
        if(variant==4) f<int>(prefix,8)=0;
        if(variant==5) f<int>(tail,8)=0;
        if(variant==6) f<unsigned>(prefix,0xc)=1;
        if(variant==7) f<unsigned>(tail,0xc)=1;
        if(variant==8) f<unsigned char>(prefix,0x10)=4;
        if(variant==9) f<unsigned char>(tail,0x10)=4;
        if(variant==10) first[0]=reinterpret_cast<uintptr_t>(head);
        if(variant==11) first[1]=head[1];
        if(variant==12) last[0]=head[0];
        if(variant==13) last[1]=reinterpret_cast<uintptr_t>(head);
        if(variant==14) last[2]=first[2];
        if(variant==15) head[1]=head[0];
        if(variant==16) head[0]=reinterpret_cast<uintptr_t>(head);
        if(variant==17) f<unsigned>(ctl,0x14)=3;
        if(variant==18) first[2]=0;
        if(variant==19) last[2]=0;
        real_turn::TickObservationIdentity before={};
        need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),before),"pair negative identity invalid");
        need(!real_turn::captureNextSource(before,true).ordinarySingle,
             "noncurrent/multinew/explicit/Stop/malformed pair certified an ordinary receipt");
    }
}
int main() {
    fixedReference(false);fixedReference(true);delayedCorner();sameSpeedNative();
    observationEligibility();oneDecisionPerObservation();authorityFreshness();
    singleCompletionWitness();retainedPairCompletionWitness();
    std::printf("sample_checks=%u failures=%u\n",checks,failures);return failures?1:0;
}
