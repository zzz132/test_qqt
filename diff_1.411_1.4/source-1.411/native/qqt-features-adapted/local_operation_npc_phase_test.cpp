// Production WorldClock + NPC plan composition. This x86 offline fixture
// proves dispatch timing only; it is not a running-game movement claim.
#include "local_operation_rate.h"
#include "npc_tick_rate.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <initializer_list>

static unsigned checks=0,failures=0;
static void need(bool condition,const char* message) {
    ++checks;
    if(!condition) {++failures;std::fprintf(stderr,"FAIL %s\n",message);}
}

static void selectedPlan(unsigned hz,uint32_t phase) {
    qqt_local_operation_rate::WorldClock world;
    uint32_t now=phase;
    unsigned worlds=0,steps=0,zero=0,multi=0;
    for(unsigned i=1;i<=hz*10;++i) {
        const uint32_t next=phase+uint64_t(i)*1000/hz;
        const auto s=world.step(1,1,now,int(next-now));
        now=s.after;
        if(!s.full) continue;
        ++worlds;
        // New production operation-specific plan. Keep this named call in
        // the fixture so the runner can build an exact old-plan negative.
        const auto p=qqt_npc_tick_rate::operationPlan(s.after-s.elapsed,int(s.elapsed));
        steps+=p.count;
        zero+=!p.count;multi+=p.count>1;
        need(p.count==1,"one scheduled world dispatch must deliver exactly one NPC tick");
        // Canonical floor quanta may differ from a newly constructed
        // scene's first partial step; all complete periods still sum1000ms.
    }
    need(worlds==640 && steps==640 && !zero && !multi,"ten seconds retain64 NPC updates per second without0/2 bursts");
    std::printf("operation-cadence=%u start=%u world=%u npc=%u zero=%u multi=%u\n",hz,phase,worlds,steps,zero,multi);
}

alignas(4) static unsigned char fakeGame[0x5400],fakeActor[0x1000];
static uintptr_t fakeActors[1];
static unsigned activeFps=1024,sceneCalls=0,sceneMs=0,schedulerCalls=0,schedulerMs=0,allCalls=0,allMs=0;
static bool oldReplay=false;
static unsigned activeFPS() {return activeFps;}
static bool legacy1024() {return oldReplay;}
template<class T> static T& field(void* p,unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+offset);
}
static void __thiscall originalScene(void*,int dt) {++sceneCalls;sceneMs+=dt;}
static void __thiscall originalAll(void*,int dt) {++allCalls;allMs+=dt;}
static void __thiscall originalScheduler(void*,void*) {
    ++schedulerCalls;schedulerMs+=field<int32_t>(fakeGame,4);
}
static void composedCallbacks(bool legacy) {
    using namespace qqt_npc_tick_rate;
    state={};std::memset(fakeGame,0,sizeof fakeGame);std::memset(fakeActor,0,sizeof fakeActor);
    activeFps=1024;oldReplay=legacy;
    state.enabled=state.schedulerEnabled=true;
    state.hooks={nullptr,&activeFPS,&legacy1024};
    void* scene=fakeGame+0x1310;void* all=fakeGame+0x4f80;void* scheduler=fakeGame+0x4ec0;
    field<uint32_t>(fakeActor,0)=kVTable;
    field<void*>(fakeActor,kActorSceneOffset)=scene;
    field<void*>(all,kAllSceneOffset)=scene;
    fakeActors[0]=reinterpret_cast<uintptr_t>(fakeActor);
    field<uintptr_t>(all,kAllListBegin)=reinterpret_cast<uintptr_t>(fakeActors);
    field<uintptr_t>(all,kAllListEnd)=reinterpret_cast<uintptr_t>(fakeActors+1);
    sceneCalls=sceneMs=schedulerCalls=schedulerMs=allCalls=allMs=0;
    unsigned emptyWorld=0,doubleWorld=0,worlds=0;
    qqt_local_operation_rate::WorldClock world;
    uint32_t now=0;
    for(unsigned i=1;i<=10240;++i) {
        const uint32_t next=uint64_t(i)*1000/1024;
        const int dt=int(next-now);
        field<uint32_t>(fakeGame,kGameClockOffset)=now;
        field<int32_t>(fakeGame,kGameElapsedOffset)=dt;
        deliverScheduler(scheduler,fakeActor,1024,now,dt,&originalScheduler);
        need(field<int32_t>(fakeGame,kGameElapsedOffset)==dt,"scheduler must restore own-operation elapsed after world dispatch");
        runAll(all,dt,&originalAll);
        const auto s=world.step(1,1,now,dt);
        now=s.after;
        if(!s.full) continue;
        ++worlds;
        const unsigned before=sceneCalls;
        deliver(fakeActor,s.after-s.elapsed,int(s.elapsed),&originalScene);
        const unsigned issued=sceneCalls-before;
        emptyWorld+=!issued;doubleWorld+=issued>1;
        if(!legacy) need(issued==1,"actual NPC delivery cannot skip or double a64Hz world callback");
        field<uint32_t>(fakeGame,kGameClockOffset)=now;
    }
    need(worlds==640 && sceneCalls==640 && sceneMs==10000,"scene callback count and elapsed conservation");
    need(schedulerCalls==640 && schedulerMs==10000,"actual action scheduler retains64Hz and1000ms per second");
    need(allCalls==640 && allMs==10000,"actual all-monster AI retains64Hz and1000ms per second");
    need(legacy?(emptyWorld==80 && doubleWorld==80):(!emptyWorld && !doubleWorld),
         "old journal opts into precisely the historical NPC phase, live/new journal avoids0/2 bursts");
    std::printf("composed legacy=%u world=%u scene=%u/%ums scheduler=%u/%ums all=%u/%ums zero=%u multi=%u\n",
        unsigned(legacy),worlds,sceneCalls,sceneMs,schedulerCalls,schedulerMs,allCalls,allMs,emptyWorld,doubleWorld);
}

static bool same(const qqt_npc_tick_rate::Plan& a,const qqt_npc_tick_rate::Plan& b) {
    if(a.count!=b.count || a.zero!=b.zero || a.wrapped!=b.wrapped || a.passthrough!=b.passthrough) return false;
    for(unsigned i=0;i<a.count;++i) if(a.elapsed[i]!=b.elapsed[i]) return false;
    return true;
}
static void retainedModes() {
    using namespace qqt_npc_tick_rate;
    state={};state.hooks={nullptr,&activeFPS,&legacy1024};oldReplay=false;
    for(unsigned fps:{0u,64u,128u,256u}) for(uint32_t clock=0;clock<2000;clock+=7)
        for(int elapsed:{-1,0,1,4,15,16,31,32,150,151})
            need(same(plan(clock,elapsed),planForActiveCadence(clock,elapsed,fps)),"ordinary frame modes must preserve the legacy plan exactly");
    activeFps=1024;oldReplay=true;
    for(uint32_t clock=0;clock<2000;clock+=7) for(int elapsed:{-1,0,1,4,15,16,31,32,150,151})
        need(same(plan(clock,elapsed),planForActiveCadence(clock,elapsed)),"legacy full replay must select the historical plan exactly");
    oldReplay=false;
    for(uint32_t clock:{0xfffffff0u,0xffffffffu}) for(int elapsed:{-1,0,16,150,151})
        need(same(plan(clock,elapsed),operationPlan(clock,elapsed)),"out-of-contract/wrapped elapsed keeps one native fallback");
}

int main() {
    static_assert(sizeof(void*)==4,"x86 fixture required");
    for(unsigned hz:{64u,128u,256u,1024u}) selectedPlan(hz,0);
    for(uint32_t phase:{1u,14u,15u,16u,124u,125u,999u,1000u}) selectedPlan(1024,phase);
    composedCallbacks(false);composedCallbacks(true);retainedModes();
    std::printf("checks=%u failures=%u\n",checks,failures);
    return failures?1:0;
}
