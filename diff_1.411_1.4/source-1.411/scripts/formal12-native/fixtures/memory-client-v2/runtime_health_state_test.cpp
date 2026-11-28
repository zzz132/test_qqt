// Portable diagnostic/timer-ID state contract only. No Win32 API, Monitor,
// BCrypt, original PE, process memory, socket, game or production behavior.
#define QQT_MEMORY_RUNTIME_FIXTURE 1
#include "memory_runtime_health.h"
#include <cstdio>

namespace {
unsigned checks=0, failures=0;
void Check(bool ok,const char* label){++checks;if(!ok){++failures;std::printf("FAIL %s\n",label);}}
}
int main(){
    using namespace QqtMemoryRuntime;
    TimerLifetime life;
    Check(!life.Accept(0)&&!life.Accept(1),"unregistered rejects callback IDs");
    const uint32_t first=life.Reserve();
    Check(first==1&&!life.Accept(first),"reservation is not registration");
    Check(!life.Activate(first,first+1)&&!life.Accept(first),"unexpected SetTimer ID rejected");
    Check(life.Activate(first,first)&&life.Accept(first),"exact private HWND timer ID accepted");
    life.Stop();Check(!life.Accept(first),"stopped rejects already queued generation");
    const uint32_t next=life.Reserve();
    Check(next>first&&life.Activate(next,next),"restart spends a new generation");
    Check(!life.Accept(first)&&life.Accept(next),"late old callback cannot match restart");
    for(unsigned i=0;i<1000;++i){
        const auto previous=life.Generation();life.Stop();const auto current=life.Reserve();
        if(current<=previous||!life.Activate(current,current)||life.Accept(previous))++failures;
    }
    ++checks;
    life.TestExhaust();Check(!life.Reserve()&&!life.Active()&&!life.Accept(UINT32_MAX),"ID exhaustion is unavailable, never wraps");
    uint64_t saturated=UINT64_MAX;Increment(saturated);Check(saturated==UINT64_MAX,"diagnostic counter saturates");

    RuntimeHealth h;h.timerRegistered=true;h.timerGeneration=7;h.registeredAt=1000;
    h.registrationThread=42;h.sessionAvailable=true;h.state=HealthState::Registered;
    Check(DeriveHealth(h,1200).state==HealthState::Registered,"successful registration does not invent callback");
    auto missing=DeriveHealth(h,2501);
    Check(missing.state==HealthState::Unavailable&&missing.reason==UnavailableReason::CallbackMissing,"no message pump becomes visible unavailable");
    h.callbacks=1;h.callbackThread=42;h.callbackGeneration=7;h.generationLastTick=1300;h.lastTick=1300;
    h.state=HealthState::Callback;
    Check(DeriveHealth(h,1400).state==HealthState::Callback,"actual callback alone does not invent sample");
    h.materialEpoch=3;h.samplingEpoch=9;h.sampledGeneration=7;h.sampledMaterialEpoch=3;h.sampledSamplingEpoch=9;h.samplingChannels=1;
    Check(DeriveHealth(h,1400).state==HealthState::Sampled,"matching actual callback and sampling epochs produce Sampled");
    h.state=HealthState::Sampled;h.materialEpoch=4;
    Check(DeriveHealth(h,1400).state==HealthState::Callback,"new login cannot inherit prior Sampled");
    h.materialEpoch=3;h.samplingEpoch=10;
    Check(DeriveHealth(h,1400).state==HealthState::Callback,"new scope cannot inherit prior Sampled");
    h.samplingEpoch=9;h.samplingChannels=0;
    Check(DeriveHealth(h,1400).state==HealthState::Callback,"missing actual read completion cannot inherit Sampled");
    h.samplingChannels=1;h.sessionAvailable=false;
    Check(DeriveHealth(h,1400).reason==UnavailableReason::NoSession,"Close overrides old complete counters");
    h.sessionAvailable=true;h.timerGeneration=8;h.registeredAt=1500;h.generationLastTick=0;
    const auto restarted=DeriveHealth(h,1600);
    Check(restarted.state==HealthState::Registered&&restarted.lastTick==1300,"restart keeps monotonic last actual tick but requires new callback");
    Check(DeriveHealth(h,3101).reason==UnavailableReason::CallbackMissing,"old-generation callback cannot hide missing new pump");
    h.callbackGeneration=8;h.generationLastTick=1800;h.lastTick=1800;h.state=HealthState::Callback;
    Check(DeriveHealth(h,1850).state==HealthState::Callback,"new callback still requires new-generation sample");
    h.sampledGeneration=8;
    Check(DeriveHealth(h,1850).state==HealthState::Sampled,"new-generation completion is observable");
    h.timerRegistered=false;h.state=HealthState::Stopped;
    Check(DeriveHealth(h,100000).state==HealthState::Stopped,"explicit stop remains distinct from unavailable");
    h.timerRegistered=true;h.state=HealthState::Sampled;
    Check(DeriveHealth(h,1700).reason==UnavailableReason::CallbackMissing,"backward time cannot manufacture freshness");
    std::printf("{\"checks\":%u,\"failures\":%u,\"contract_only\":true,\"win32_or_monitor_executed\":false}\n",checks,failures);
    return failures?1:0;
}
