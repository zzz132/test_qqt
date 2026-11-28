#pragma once
// Included after realAdventureRetryGame. All native reads/callbacks run on
// the UI thread. Only the proved CNPCActor target/finder layout is supported.
namespace native_npc_intent {
struct Life {
    uintptr_t entity=0,sprite=0;unsigned id=0;bool retired=false,seen=false;
    bool poseKnown=false;uint32_t poseX=0,poseY=0,progressAt=0;
    QqtNPCIntent::Observation cached;
};
static Life lives[256];
static uintptr_t scene=0;
static uint32_t sampledAt=0,sequence=0;
static bool sampled=false;
static bool refreshAfterGap(uint32_t now) {
    if(!sampled || now-sampledAt<=QqtNPCIntent::FreshMs)return false;
    sampled=false;
    QqtUDPRecovery::Hooks::Instance().npcIntent.RequestFreshBinding();
    for(auto& e:lives)e.cached={};
    return true;
}
static bool hostRole(uintptr_t game) {
    uintptr_t local=0,arbitrator=0;
    return real_turn::observationRead(game,0x4b34,local) && real_turn::observationRead(game,0x4b40,arbitrator) && local && local==arbitrator;
}
static bool locomotion(uintptr_t entity,int ai,unsigned char& direction) {
    uintptr_t control=0,current=0;unsigned char kind=0;
    // Native 6113a0 dispatches states1/2/3/5 to path movement; all use +8ec.
    // 5c07fe->5c0854 selects the shared walking state at0x860070. Respect
    // actual native state, including idle/skills/death, instead of guessing
    // that an AI goal means the actor is currently permitted to walk.
    if(ai!=1 && ai!=2 && ai!=3 && ai!=5)return false;
    return real_turn::observationRead(entity,0x36c,control) && real_turn::observationRead(control,4,current) && current==0x860070 &&
        real_turn::observationRead(entity,0x3b7,kind) && (kind==1 || kind==11) &&
        real_turn::observationRead(entity,0x3b4,direction) && direction<4;
}
struct Status {uint32_t bytes,enabled,scene,host,sampled,published,quarantined,reads;QqtNPCIntent::Diagnostics transport;};
static Status status{};
static void constructed(void* game) {
    scene=reinterpret_cast<uintptr_t>(game);for(auto& e:lives)e={};sampled=false;sequence=0;
    QqtUDPRecovery::Hooks::Instance().npcIntent.SceneConstructed();
    ++status.scene;
}
static Life* life(uintptr_t entity,unsigned id,uintptr_t sprite) {
    Life* empty=nullptr;
    for(auto& e:lives){
        if(e.id==id){if(e.entity!=entity || e.sprite!=sprite)e.retired=true;e.seen=true;return &e;}
        if(!e.id && !empty)empty=&e;
    }
    if(empty){*empty={};empty->entity=entity;empty->sprite=sprite;empty->id=id;empty->seen=true;return empty;}return nullptr;
}
static void invalidate(uintptr_t game,uintptr_t entity,unsigned id) {
    auto& adapter=QqtUDPRecovery::Hooks::Instance().npcIntent;
    uintptr_t table=0;unsigned short actual=0;
    if(!adapter.Enabled() || game!=scene || hostRole(game) ||
        !real_turn::observationRead(entity,0,table) || table!=0x7a1f54 ||
        !real_turn::observationRead(entity,0x328,actual) || actual!=id)return;
    adapter.RequestFreshBinding();for(auto& e:lives)e.cached={};
}
static bool read(uintptr_t game,uintptr_t entity,unsigned id,real_turn::RouteIntent& out) {
    auto& adapter=QqtUDPRecovery::Hooks::Instance().npcIntent;
    if(!adapter.Enabled() || game!=scene || hostRole(game) || id>65535)return false;
    refreshAfterGap(GetTickCount());
    uintptr_t sprite=0,table=0;
    if(!real_turn::observationRead(entity,0,table) || table!=0x7a1f54 || !real_turn::observationRead(entity,0x31c,sprite))return false;
    Life* bound=life(entity,id,sprite);if(!bound || bound->retired)return false;
    const uint64_t now=GetTickCount64();QqtNPCIntent::Observation sample;
    const auto result=adapter.Latest(uint16_t(id),QqtAdventureSecurity::NativeHooks::Instance().adapter.Stage(),now,sample);
    if(result==QqtNPCIntent::ReadResult::Fresh)bound->cached=sample;
    else if(result==QqtNPCIntent::ReadResult::Missing){bound->cached={};return false;}
    else {
        // A busy network callback is not an expired lease. Reuse only the
        // original authenticated observation's remaining lifetime, never now.
        sample=bound->cached;
        if(!adapter.Current(sample,now))return false;
    }
    if(!adapter.Current(sample,now)){bound->cached={};return false;}
    const auto& r=sample.record;
    out={sample.generation,sample.scene,r.incarnation,r.sequence,int(r.x),int(r.y),r.speed,r.col,r.row,
         static_cast<unsigned char>(r.flags&1),static_cast<unsigned char>((r.flags>>1)&1),sample.localRevision};
    ++status.reads;return true;
}
static void tick(void* opaque) {
    auto& adapter=QqtUDPRecovery::Hooks::Instance().npcIntent;
    if(!adapter.Enabled() || !realAdventureRetryGame(opaque))return;
    const uintptr_t game=reinterpret_cast<uintptr_t>(opaque);if(game!=scene)return;
    const uint32_t now=GetTickCount();refreshAfterGap(now);if(sampled && now-sampledAt<32)return;sampled=true;sampledAt=now;
    status.bytes=sizeof(status);status.enabled=1;status.host=hostRole(game);
    adapter.Inspect(status.transport);++status.sampled;
    uintptr_t begin=0,end=0;if(!real_turn::observationRead(game,0x264c,begin) || !real_turn::observationRead(game,0x2650,end) ||
        !begin || end<begin || end-begin>256*4 || (end-begin)%4 || !real_turn::readable(begin,unsigned(end-begin)))return;
    for(auto& e:lives)e.seen=false;
    QqtNPCIntent::Record records[256];size_t count=0;
    if(!++sequence)++sequence;
    for(uintptr_t at=begin;at<end;at+=4) {
        uintptr_t entity=0,table=0,sprite=0;unsigned short id=0;
        if(!real_turn::observationRead(at,0,entity) || !real_turn::observationRead(entity,0,table) || table!=0x7a1f54 ||
            !real_turn::observationRead(entity,0x328,id) || id<20000 || !real_turn::observationRead(entity,0x31c,sprite))continue;
        Life* bound=life(entity,id,sprite);if(!bound)continue;
        if(!real_turn::liveMonster(entity))bound->retired=true;
        // Observed death, removal, or address/sprite replacement quarantines
        // that native ID until the next real construction. No guessed spawn
        // generation can reauthorize an old record for a revived/reused ID.
        if(bound->retired || !status.host || !real_turn::autonomyFinder(entity))continue;
        float x=0,y=0;int ai=0;unsigned char col=0,row=0;
        if(!real_turn::observationRead(entity,0x338,x) || !real_turn::observationRead(entity,0x33c,y) ||
            !real_turn::observationRead(entity,0x8a0,ai) ||
            !real_turn::observationRead(entity,0x8ec,col) || !real_turn::observationRead(entity,0x8ed,row) ||
            !(x>=0 && x<1600 && y>=0 && y<1600))continue;
        QqtNPCIntent::Record r;r.id=id;r.incarnation=1;r.sequence=sequence;
        r.x=uint32_t(x*1024);r.y=uint32_t(y*1024);
        // Native 5d13a8 writes +3b0 only on remote movement receipt. Its
        // host contents are not speed and can be zero, tiny or non-finite.
        // Keep the proven remote native speed rather than guessing a host
        // stat getter. The sideband supplies target/pose and locomotion state.
        r.speed=0;
        // Native roaming/fleeing and chasing share the verified goal vector.
        // State4 acquisition and non-walking action states remain a real stop.
        unsigned char direction=0;
        if(!bound->poseKnown || bound->poseX!=r.x || bound->poseY!=r.y) {
            bound->poseKnown=true;bound->poseX=r.x;bound->poseY=r.y;bound->progressAt=now;
        }
        if(locomotion(entity,ai,direction) && col<40 && row<40){
            // A walking controller may remain selected while native collision
            // holds the actor still. Do not make the peer walk toward its old
            // goal and repeatedly catch up to the same stationary host pose.
            // Three32ms sampling intervals without Q10 progress mean hold;
            // actual position progress restores locomotion on the next sample.
            r.flags=now-bound->progressAt>=96?2:3;r.col=col;r.row=row;r.direction=direction;
        }
        if(QqtNPCIntent::Valid(r))records[count++]=r;
    }
    status.quarantined=0;
    for(auto& e:lives){if(e.id && !e.seen)e.retired=true;if(e.retired)++status.quarantined;}
    // Simulation clocks can lose time during a long local frame. Queue-age
    // filtering therefore uses monotonic wall time, never game+4b48.
    if(status.host && adapter.Publish(records,count,now,GetTickCount64()))++status.published;
}
}
