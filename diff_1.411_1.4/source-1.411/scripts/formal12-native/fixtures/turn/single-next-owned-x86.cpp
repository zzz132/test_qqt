// Root-only x86. Production queue reader, tick, receive and display; owned
// faithful scalar native stand-ins. AUTHOR NOT_COMPILED / NOT_RUN.
#include "faithful-with-owned-queue-functions.inc"

static void rawTick(unsigned now,int dt) {
    f<unsigned>(game,0x4b48)=now;
    real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),dt);
    const float nx=f<float>(npc,0x338),ny=f<float>(npc,0x33c);
    const unsigned serial=f<unsigned>(ctl,0x3c),flags=f<unsigned>(ctl,0x44);
    const unsigned char direction=f<unsigned char>(ctl,0x20);
    int x=f<int>(sprite,0x260),y=f<int>(sprite,0x264);
    int againX=x,againY=y;
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y);
    real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&againX,&againY);
    need(x==againX&&y==againY,"UNKNOWN/known source duplicate draw is idempotent");
    need(nx==f<float>(npc,0x338)&&ny==f<float>(npc,0x33c)&&serial==f<unsigned>(ctl,0x3c)&&
         flags==f<unsigned>(ctl,0x44)&&direction==f<unsigned char>(ctl,0x20),"source presentation never changes native authority");
    need(real_turn::state().commitWindow==nullptr,"source observation window cleared after native call");
}
static void prepareHeldNext(unsigned serial=2,int explicitFlag=0) {
    heldOnly();enqueue(serial,596,500,0,explicitFlag);
    if(explicitFlag) {f<int>(events[0],0x1c)=800;f<int>(events[0],0x20)=700;}
    publishOwnedQueuePrerequisite();
}
static void ordinaryAndWrap() {
    scenario="canonical_normal_next_source";prepareHeldNext();
    const unsigned commitCount=nativeCommits;
    rawTick(1080,0);auto* t=ownTrack();
    need(t&&t->resuming&&!t->sourceUnknown&&t->ordinaryRoute&&!t->hostChasing,"single normal consumed next admits witnessed fresh transition");
    need(nativeCommits==commitCount+1&&f<unsigned>(ctl,0x3c)==2,"normal native consume exactly once");

    scenario="normal_next_unsigned_wrap";heldOnly();
    f<unsigned>(ctl,0x3c)=0xffffffffu;t=ownTrack();need(t!=nullptr,"wrap prior track");if(!t)return;
    t->serial=0xffffffffu;enqueue(0,596,500,0);publishOwnedQueuePrerequisite();rawTick(1080,0);t=ownTrack();
    need(f<unsigned>(ctl,0x3c)==0&&t&&t->resuming&&!t->sourceUnknown,"UINT32_MAX to zero is exactly next, not default-zero evidence");

    scenario="explicit_next_unsigned_wrap";heldOnly();
    f<unsigned>(ctl,0x3c)=0xffffffffu;t=ownTrack();need(t!=nullptr,"explicit wrap prior track");if(!t)return;
    t->serial=0xffffffffu;enqueue(0,596,500,0,1);f<int>(events[0],0x1c)=800;f<int>(events[0],0x20)=700;
    publishOwnedQueuePrerequisite();rawTick(1080,0);t=ownTrack();
    need(t&&!t->resuming&&!t->hostChasing&&!t->ordinaryRoute&&!t->sourceUnknown,"known explicit wrap stays discontinuity after native clears event flag");
    need(f<unsigned>(ctl,0x3c)==0&&f<float>(npc,0x338)==800&&f<float>(npc,0x33c)==700,"explicit wrap leaves native authority unchanged");
}
static void expectUnknown(const char* label) {
    scenario=label;const unsigned commits=nativeCommits;
    const auto* before=ownTrack();need(before!=nullptr,"unknown prior track prerequisite");if(!before)return;
    const int beforeX=before->presentedX,beforeY=before->presentedY;
    rawTick(1080,0);auto* t=ownTrack();
    need(t&&t->sourceUnknown&&!t->ordinaryRoute&&!t->resuming&&!t->hostChasing&&!t->held,"unsupported queue cannot become ordinary or fresh");
    need(t&&t->presentedX==beforeX&&t->presentedY==beforeY,"UNKNOWN zero-dt retains exact previous visible point");
    need(nativeCommits==commits+1&&f<unsigned>(ctl,0x3c)==2,"unknown observer does not block original owned native consume");
}
static void malformedSources() {
    prepareHeldNext();f<unsigned>(ctl,0x14)=0;expectUnknown("empty_header_but_native_consumed_is_UNKNOWN");
    prepareHeldNext();f<unsigned>(ctl,0x14)=2;expectUnknown("multiple_count_no_walk");
    prepareHeldNext();f<uintptr_t>(ctl,0x10)=0;expectUnknown("null_head");
    prepareHeldNext();f<uintptr_t>(ctl,0x10)=3;expectUnknown("unaligned_head");
    prepareHeldNext();f<uintptr_t>(ctl,0x10)=0xfffffffcu;expectUnknown("head_range_addition_overflow");
    prepareHeldNext();ownedQueueHead[0]=reinterpret_cast<uintptr_t>(ownedQueueHead);expectUnknown("head_self_alias");
    prepareHeldNext();ownedQueueHead[1]=reinterpret_cast<uintptr_t>(ownedQueueNodes[1]);expectUnknown("different_first_last");
    prepareHeldNext();ownedQueueNodes[0][0]=reinterpret_cast<uintptr_t>(ownedQueueNodes[0]);expectUnknown("broken_next_backlink");
    prepareHeldNext();ownedQueueNodes[0][1]=reinterpret_cast<uintptr_t>(ownedQueueNodes[0]);expectUnknown("broken_previous_backlink");
    prepareHeldNext();ownedQueueNodes[0][2]=3;expectUnknown("unaligned_event");

    void* inaccessible=VirtualAlloc(nullptr,4096,MEM_RESERVE,PAGE_NOACCESS);
    need(inaccessible!=nullptr,"owned inaccessible reservation prerequisite");
    if(inaccessible) {
        prepareHeldNext();f<uintptr_t>(ctl,0x10)=reinterpret_cast<uintptr_t>(inaccessible);expectUnknown("actual_unreadable_head_page");
        prepareHeldNext();ownedQueueNodes[0][2]=reinterpret_cast<uintptr_t>(inaccessible);expectUnknown("actual_unreadable_event_page");
        need(VirtualFree(inaccessible,0,MEM_RELEASE)!=FALSE,"release only owned inaccessible reservation");
    }

    // These input serials may be committed by the owned native stand-in, but
    // cannot satisfy next-consumption proof. No post-event read is needed.
    for(unsigned serial:{1u,3u}) {
        scenario=serial==1?"duplicate_serial":"serial_gap";heldOnly();
        enqueue(serial,500,500,0);publishOwnedQueuePrerequisite();rawTick(1080,0);
        auto* t=ownTrack();need(t&&t->sourceUnknown&&!t->ordinaryRoute&&!t->resuming,"duplicate/gap stays UNKNOWN");
    }
}
static void unknownSourceProgress() {
    scenario="UNKNOWN_positive_dt_bounded_without_claiming_native_advance";beginFreshFallback();
    auto* t=ownTrack();need(t!=nullptr,"positive UNKNOWN fresh prerequisite");if(!t)return;
    unsigned started=0;
    for(unsigned index=0;index<2;++index) {
        const int x=t->presentedX,y=t->presentedY;
        enqueue(3+index,int(f<float>(npc,0x338)),int(f<float>(npc,0x33c)),static_cast<unsigned char>(1+index));
        publishOwnedQueuePrerequisite();f<uintptr_t>(ctl,0x10)=3;
        rawTick(1496+index*16,16);t=ownTrack();need(t!=nullptr,"positive UNKNOWN track retained");if(!t)return;
        need(t->sourceUnknown&&!t->resuming&&!t->ordinaryRoute&&!t->hostChasing,"positive UNKNOWN does not certify fresh or ordinary");
        // No subtraction of native advance: it is intentionally not claimed.
        need(std::hypot(double(t->presentedX-x),double(t->presentedY-y))/real_turn::Q<=1.6+2.0/real_turn::Q,
             "UNKNOWN visible change alone obeys100px/s limit");
        if(!index)started=t->correctionStarted;
        else need(t->correctionStarted==started,"new UNKNOWN packet cannot restart correction clock");
    }
    publishOwnedQueuePrerequisite();rawTick(1528,16);t=ownTrack();
    need(t&&t->sourceUnknown&&!t->ordinaryRoute&&!t->resuming,"an empty later tick cannot promote the missing source");
    enqueue(5,int(f<float>(npc,0x338)),int(f<float>(npc,0x33c)),0);
    publishOwnedQueuePrerequisite();rawTick(1544,16);t=ownTrack();
    need(t&&!t->sourceUnknown&&t->ordinaryRoute&&!t->resuming,"later actually consumed canonical normal source clears UNKNOWN without inventing a held edge");
}
static void QQT_ROUTE_CALL noConsume(uintptr_t,int) {}
static void QQT_ROUTE_CALL replaceActorID(uintptr_t c,int dt) {
    faithfulTick(c,dt);++f<unsigned short>(npc,0x328);
}
static void QQT_ROUTE_CALL replaceSprite(uintptr_t c,int dt) {
    faithfulTick(c,dt);f<uintptr_t>(npc,0x31c)=reinterpret_cast<uintptr_t>(sprite)+4;
}
static void QQT_ROUTE_CALL rewindSceneClock(uintptr_t c,int dt) {
    faithfulTick(c,dt);f<unsigned>(game,0x4b48)=1;
}
static unsigned restoredEntryNativeCalls=0;
static void QQT_ROUTE_CALL restoreMissingEntryIdentity(uintptr_t c,int dt) {
    ++restoredEntryNativeCalls;
    f<uintptr_t>(ctl,4)=reinterpret_cast<uintptr_t>(npc);
    faithfulTick(c,dt);
}
static void sourceLifetimes() {
    scenario="pending_next_not_consumed";prepareHeldNext();
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&noConsume);const unsigned commits=nativeCommits;
    rawTick(1080,0);auto* t=ownTrack();
    need(f<unsigned>(ctl,0x3c)==1&&nativeCommits==commits&&eventCount==1,"unconsumed native state and queue retained");
    need(t&&t->sourceUnknown&&!t->ordinaryRoute&&!t->resuming,"snapshot alone does not prove consumption");

    scenario="failed_entry_identity_then_native_restores_and_warps";beginFreshFallback();
    enqueue(3,596,500,0,1);f<int>(events[0],0x1c)=800;f<int>(events[0],0x20)=700;
    publishOwnedQueuePrerequisite();f<uintptr_t>(ctl,4)=0;restoredEntryNativeCalls=0;
    const unsigned beforeRestoredCommits=nativeCommits;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&restoreMissingEntryIdentity);rawTick(1480,0);
    t=ownTrack();
    need(restoredEntryNativeCalls==1&&nativeCommits==beforeRestoredCommits+1,"entry failure retains exactly one original owned native call and actual consume");
    need(!t||(!t->resuming&&!t->ordinaryRoute&&!t->hostChasing),"post-only recovery cannot keep old fresh/ordinary source proof");
    need(f<unsigned>(ctl,0x3c)==3&&f<float>(npc,0x338)==800&&f<float>(npc,0x33c)==700,"failed observation leaves restored native explicit result unchanged");

    for(auto callback:{&replaceActorID,&replaceSprite,&rewindSceneClock}) {
        scenario="same_address_changed_identity_or_scene";prepareHeldNext();
        real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(callback);rawTick(1080,0);
        t=ownTrack();need(!t||(!t->resuming&&!t->ordinaryRoute&&!t->hostChasing),"changed identity cannot inherit prior fresh/ordinary proof");
    }

    scenario="entry44_survives_native_post_clear";beginFreshFallback();
    f<int>(ctl,0x44)=2;enqueue(3,int(f<float>(npc,0x338)),int(f<float>(npc,0x33c)),0);
    publishOwnedQueuePrerequisite();rawTick(1480,0);t=ownTrack();
    need(f<int>(ctl,0x44)==0&&f<unsigned>(ctl,0x3c)==3,"faithful native really cleared entry44 and consumed next");
    need(t&&t->nativeAdjusting&&!t->ordinaryRoute&&!t->held&&!t->hostChasing,"captured entry44 keeps original C02 correction boundary despite post44 zero");
}
static void* ownedEventAllocation=nullptr;
static void* ownedNodeAllocation=nullptr;
static bool releasedEvent=false,releasedNode=false;
static void QQT_ROUTE_CALL consumeThenFree(uintptr_t c,int dt) {
    const uintptr_t event=reinterpret_cast<uintptr_t>(ownedEventAllocation);
    // Same selected original explicit branch: clear flag, commit, reset pose.
    real_turn::field<int>(event,0xc)=0;
    faithfulCommit(c,event,dt);
    const int x=real_turn::field<int>(event,0x1c),y=real_turn::field<int>(event,0x20);
    setPosition(float(x),float(y));eventCount=0;
    releasedEvent=VirtualFree(ownedEventAllocation,0,MEM_RELEASE)!=FALSE;
    releasedNode=VirtualFree(ownedNodeAllocation,0,MEM_RELEASE)!=FALSE;
    if(releasedEvent)ownedEventAllocation=nullptr;
    if(releasedNode)ownedNodeAllocation=nullptr;
}
static void deletedEventAfterConsume() {
    scenario="explicit_consumed_then_event_and_node_unmapped";prepareHeldNext(2,1);
    ownedEventAllocation=VirtualAlloc(nullptr,4096,MEM_RESERVE|MEM_COMMIT,PAGE_READWRITE);
    ownedNodeAllocation=VirtualAlloc(nullptr,4096,MEM_RESERVE|MEM_COMMIT,PAGE_READWRITE);
    need(ownedEventAllocation&&ownedNodeAllocation,"owned event/node allocation prerequisite");
    if(!ownedEventAllocation||!ownedNodeAllocation) {
        if(ownedEventAllocation)VirtualFree(ownedEventAllocation,0,MEM_RELEASE);
        if(ownedNodeAllocation)VirtualFree(ownedNodeAllocation,0,MEM_RELEASE);
        ownedEventAllocation=ownedNodeAllocation=nullptr;return;
    }
    std::memcpy(ownedEventAllocation,events[0],0x40);
    auto* node=static_cast<uintptr_t*>(ownedNodeAllocation);
    const uintptr_t head=reinterpret_cast<uintptr_t>(ownedQueueHead);
    node[0]=node[1]=head;node[2]=reinterpret_cast<uintptr_t>(ownedEventAllocation);
    ownedQueueHead[0]=ownedQueueHead[1]=reinterpret_cast<uintptr_t>(ownedNodeAllocation);
    releasedEvent=releasedNode=false;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&consumeThenFree);rawTick(1080,0);
    auto* t=ownTrack();need(releasedEvent&&releasedNode,"native stand-in freed both decoded allocations before production post-bind");
    need(t&&!t->resuming&&!t->hostChasing&&!t->ordinaryRoute&&!t->sourceUnknown,"scalar explicit witness survives deletion with no post-event or post-node dereference");
    need(f<unsigned>(ctl,0x3c)==2&&f<float>(npc,0x338)==800&&f<float>(npc,0x33c)==700,"freed-event binding preserves exact native result");
    if(ownedEventAllocation)need(VirtualFree(ownedEventAllocation,0,MEM_RELEASE)!=FALSE,"cleanup still-owned event after failed first release");
    if(ownedNodeAllocation)need(VirtualFree(ownedNodeAllocation,0,MEM_RELEASE)!=FALSE,"cleanup still-owned node after failed first release");
    ownedEventAllocation=ownedNodeAllocation=nullptr;
}
int main(int argc,char** argv) {
    static_assert(sizeof(void*)==4,"requires actual x86 ABI");
    static_assert(sizeof(real_turn::State)<=65536,"actual production State must remain bounded");
    if(argc!=2)return 99;
    if(!std::strcmp(argv[1],"normal-wrap"))ordinaryAndWrap();
    else if(!std::strcmp(argv[1],"malformed"))malformedSources();
    else if(!std::strcmp(argv[1],"unknown-fade"))unknownSourceProgress();
    else if(!std::strcmp(argv[1],"lifetime"))sourceLifetimes();
    else if(!std::strcmp(argv[1],"freed"))deletedEventAfterConsume();
    else return 98;
    std::printf("M03_AB_STATE_BYTES=%u TRACK_BYTES=%u\n",unsigned(sizeof(real_turn::State)),unsigned(sizeof(real_turn::Track)));
    std::fprintf(stderr,"M03_B_OWNED checks=%u failures=%u\n",checks,failures);
    return failures?57:0;
}
