// Static-review counterexample input; reviewer has NOT compiled or executed.
// Include the frozen S03 A03 candidate header directly with -I at compile time.
// Expected on header SHA 981672f889fe503186ce60f2b758f50228be8f8c6ff233f3961356b634555290:
// first two diagnostic-contract checks fail. This is not a native/proof test.
#include "memory_runtime_health.h"
#include <cstdio>

namespace {
unsigned checks=0, failures=0;
void Check(bool condition,const char* label) {
    ++checks;
    if(!condition) { ++failures; std::printf("FAIL %s\n",label); }
}
QqtMemoryRuntime::RuntimeHealth PreviouslySampled() {
    using namespace QqtMemoryRuntime;
    RuntimeHealth value;
    value.state=HealthState::Sampled;
    value.timerRegistered=true;
    value.sessionAvailable=true;
    value.timerGeneration=value.callbackGeneration=value.sampledGeneration=7;
    value.registeredAt=1000;
    value.callbacks=1;
    value.lastTick=value.generationLastTick=1200;
    value.materialEpoch=value.sampledMaterialEpoch=3;
    value.samplingEpoch=value.sampledSamplingEpoch=9;
    value.samplingChannels=4;
    return value;
}
}
int main() {
    using namespace QqtMemoryRuntime;
    // Health(runtime.h:327) copied the OLD runtime state, then owner Stop
    // completed before it read SamplingHealth/timer (328..341).
    auto stopped=PreviouslySampled();
    stopped.timerRegistered=false;
    stopped.sessionAvailable=false;
    stopped.samplingChannels=0;
    stopped.materialEpoch=4;
    stopped.samplingEpoch=10;
    const auto mixedStop=DeriveHealth(stopped,1300);
    Check(mixedStop.state!=HealthState::Sampled,
          "mixed old Sampled/new stopped timer and cleared session must downgrade");

    // An old runtime copy followed by WM_NCDESTROY/InvalidateRound: login
    // material may remain, but the timer and current sample are no longer live.
    auto windowLost=PreviouslySampled();
    windowLost.timerRegistered=false;
    windowLost.samplingChannels=0;
    windowLost.samplingEpoch=10;
    const auto mixedWindow=DeriveHealth(windowLost,1300);
    Check(mixedWindow.state!=HealthState::Sampled,
          "mixed old Sampled/new destroyed-window epoch must downgrade");

    // Controls retain meaningful coherent diagnostic states.
    auto coherentStop=stopped;
    coherentStop.state=HealthState::Stopped;
    Check(DeriveHealth(coherentStop,1300).state==HealthState::Stopped,
          "coherent explicit Stop remains Stopped");
    Check(DeriveHealth(PreviouslySampled(),1300).state==HealthState::Sampled,
          "coherent live callback plus current channel4 sample remains Sampled");
    auto registration=PreviouslySampled();
    registration.state=HealthState::Registered;
    registration.callbackGeneration=0;
    registration.generationLastTick=0;
    Check(DeriveHealth(registration,1300).state==HealthState::Registered,
          "new registration without callback cannot inherit sampled state");
    std::printf("{\"checks\":%u,\"failures\":%u,\"pure_struct_input\":true,"
                "\"native_or_proof_execution\":false}\n",checks,failures);
    return failures?23:0;
}

