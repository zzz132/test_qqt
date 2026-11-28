#pragma once
#include <cstdint>
#include <limits>

// Public diagnostics contain counters/clock/TIDs only. No account, session,
// key, producer nonce, addresses, sampled bytes or arbitrary memory payload.
namespace QqtMemoryRuntime {
enum class HealthState : uint32_t { Unavailable=0, Registered=1, Callback=2, Sampled=3, Stopped=4 };
enum class UnavailableReason : uint32_t {
    None=0, PinFailed=1, WindowFailed=2, TimerFailed=3, OwnerMismatch=4,
    GenerationExhausted=5, NoticeUnavailable=6, CallbackMissing=7,
    NoSession=8, Exception=9, StopFailed=10, RetryPostFailed=11,
    SamplingUnavailable=12, LeaseUnavailable=13, GenerationChanged=14,
    OwnerRetryExhausted=15, StartupOnlyMode=16
};
struct RuntimeHealth {
    uint32_t version=1;
    HealthState state=HealthState::Unavailable;
    UnavailableReason reason=UnavailableReason::None;
    uint32_t registrationThread=0, callbackThread=0, timerGeneration=0;
    uint32_t callbackGeneration=0, sampledGeneration=0;
    uint64_t registeredAt=0, callbacks=0, lastTick=0, generationLastTick=0, callbackRejected=0;
    uint64_t registrationAttempts=0, registrationFailures=0, ownerRetries=0, ownerRejected=0;
    uint64_t samplingAttempted=0, samplingCompleted=0, leaseRejected=0;
    uint64_t samplingUnavailable=0, nativeSendAttempts=0, closeCount=0;
    uint64_t materialEpoch=0, samplingEpoch=0, sampledMaterialEpoch=0, sampledSamplingEpoch=0;
    uint64_t materialClears=0;
    uint32_t samplingChannels=0;
    bool timerRegistered=false, sessionAvailable=false;
};
inline void Increment(uint64_t& value) {
    if(value!=std::numeric_limits<uint64_t>::max())++value;
}
// A registration, a callback, and a completed sample are different facts.
// The runtime fills this snapshot from two locked sources; epoch mismatches
// are conservative and can only downgrade an observation, never invent one.
inline RuntimeHealth DeriveHealth(RuntimeHealth value,uint64_t now) {
    if(!value.timerRegistered){
        // The timer/session fields may be newer than the locked runtime copy.
        // Keep explicit failure/stop diagnostics, but no old running state can
        // describe a live registration, callback or sample without a timer.
        switch(value.state){
        case HealthState::Unavailable:
        case HealthState::Stopped:
            break;
        default:
            value.state=HealthState::Unavailable;
            value.reason=UnavailableReason::GenerationChanged;
            break;
        }
        return value;
    }
    const bool currentCallback=value.callbackGeneration==value.timerGeneration&&value.generationLastTick;
    const uint64_t observed=currentCallback?value.generationLastTick:value.registeredAt;
    if(now<observed||now-observed>1500){
        value.state=HealthState::Unavailable;value.reason=UnavailableReason::CallbackMissing;return value;
    }
    if(!currentCallback){value.state=HealthState::Registered;value.reason=UnavailableReason::None;return value;}
    if(!value.sessionAvailable){value.state=HealthState::Unavailable;value.reason=UnavailableReason::NoSession;return value;}
    const bool sampled=value.sampledGeneration==value.timerGeneration&&value.samplingChannels&&
        value.sampledMaterialEpoch==value.materialEpoch&&value.sampledSamplingEpoch==value.samplingEpoch;
    if(sampled){value.state=HealthState::Sampled;value.reason=UnavailableReason::None;return value;}
    // Epoch invalidation must not inherit the previous session's Sampled flag.
    if(value.state==HealthState::Sampled){value.state=HealthState::Callback;value.reason=UnavailableReason::None;}
    return value;
}
// All IDs belong to one private message window. Never reuse an ID even after
// SetTimer/KillTimer failure or window recreation; exhaustion is unavailable.
// The actual runtime serializes this object on its immutable owner thread.
class TimerLifetime {
public:
    uint32_t Reserve() {
        active_=0;
        if(last_==std::numeric_limits<uint32_t>::max())return 0;
        return ++last_;
    }
    bool Activate(uint32_t reserved,uint32_t returned) {
        if(!reserved||reserved!=last_||returned!=reserved)return false;
        active_=reserved;return true;
    }
    void Stop(){active_=0;}
    bool Accept(uint32_t incoming)const{return active_&&incoming==active_&&active_==last_;}
    uint32_t Generation()const{return last_;}
    uint32_t Active()const{return active_;}
#if defined(QQT_MEMORY_RUNTIME_FIXTURE)
    void TestExhaust(){last_=std::numeric_limits<uint32_t>::max();active_=0;}
#endif
private:
    uint32_t last_=0,active_=0;
};
}
