#pragma once
#include "memory_catalog_runtime_v2.h"
#include "memory_cold_worker_win32.h"

namespace QqtMemoryWindowV2 {
struct ColdCatalogRequest {
    HMODULE sampler=nullptr;CatalogTrustAnchor anchor;
    std::array<ModuleState,2> fallback{};
    std::shared_ptr<QqtMemoryCold::Epoch> epoch;
};
// Accessed exclusively by the fixed measurement worker. A maximum of ONE
// retained inventory64 and one Source exist, across all Stop/restart epochs.
class ColdCatalogWorkerState {
public:
    static ColdCatalogWorkerState& Instance(){static auto* value=new ColdCatalogWorkerState;return *value;}
    Input Before(const std::shared_ptr<ColdCatalogRequest>& request){
        lease_.reset();active_=request;
        if(!QqtMemoryCold::Current(request->epoch))return {};
        if(!configured_||sampler_!=request->sampler||anchor_.publicXY!=request->anchor.publicXY||
           anchor_.minimumCatalogSetGeneration!=request->anchor.minimumCatalogSetGeneration){
            sampler_=request->sampler;anchor_=request->anchor;
            source_.Configure(sampler_,anchor_);configured_=true;
        }
        lease_=source_.Begin();
        auto input=source_.Observe({},request->fallback,lease_.get());
        if(lease_&&!request->epoch->Attach(input.measurement.moduleLifetimeAlive))lease_.reset();
        if(!QqtMemoryCold::Current(request->epoch)){lease_.reset();return {};}
        return input;
    }
    Input After(const std::shared_ptr<ColdCatalogRequest>& request){
        if(active_.lock()!=request||!QqtMemoryCold::Current(request->epoch))return {};
        // Full current artifact presence, complete file identities, retained
        // module/patch witnesses and signature verification remain unchanged.
        return source_.Observe({},request->fallback,lease_.get());
    }
    void Release(const std::shared_ptr<ColdCatalogRequest>& request){
        if(active_.lock()==request){lease_.reset();active_.reset();}
    }
private:
    ColdCatalogWorkerState(){if(!QqtMemoryCold::Worker::Instance().RegisterRetirement(&Sweep))throw std::runtime_error("cold catalog retirement slots exhausted");}
    static void Sweep(){auto& state=Instance();if(QqtMemoryCold::Retired(state.active_)){state.lease_.reset();state.active_.reset();}}
    RuntimeQualificationSource source_;std::unique_ptr<OwnCatalogLease> lease_;
    std::weak_ptr<ColdCatalogRequest> active_;HMODULE sampler_=nullptr;
    CatalogTrustAnchor anchor_;bool configured_=false;
};

// Owner-only continuation. Worker jobs never receive the context function,
// its Monitor pointer, a key, sender, game callback or window reader.
class ColdCatalogPipeline {
public:
    void Configure(HMODULE sampler,const CatalogTrustAnchor& anchor){Retire();sampler_=sampler;anchor_=anchor;}
    void Retire() noexcept {
        request_.reset();result_.reset();prepared_={};started_={};afterRead_={};phase_=0;lastNow_=0;
        QqtMemoryCold::WakeWorker();
    }
    Snapshot Poll(Context(*context)(void*),void* argument,const std::array<ModuleState,2>& fallback,
        const std::shared_ptr<QqtMemoryCold::Epoch>& epoch,bool baseMeasured){
        if(!context)return {};
        const auto current=context(argument);const auto now=GetTickCount64();
        if(!Live(current)||!QqtMemoryCold::Current(epoch)){Retire();return {};}
        if(request_&&(request_->epoch!=epoch||!(started_==current)||now<lastNow_)){Retire();}
        lastNow_=now;
        if(!request_){
            // An empty array before the legacy worker answers is Pending,
            // not a measured ModuleUnknown. Bind only this attempt's actual
            // legacy result, preserving ProfileUnverified for zero anchor.
            if(!baseMeasured)return Pending(current);
            auto request=std::make_shared<ColdCatalogRequest>();request->sampler=sampler_;request->anchor=anchor_;
            request->fallback=fallback;request->epoch=epoch;
            auto result=QqtMemoryCold::Submit<Input>([request]{return ColdCatalogWorkerState::Instance().Before(request);});
            if(!result)return {};
            request_=std::move(request);result_=std::move(result);started_=current;phase_=1;
            return Pending(current);
        }
        if(!result_||!result_->Ready())return Pending(current);
        if(!result_->succeeded||!QqtMemoryCold::Current(epoch)){Retire();return {};}
        if(phase_==1){
            Input before=result_->value;
            before.context=context(argument);before.measurement.monotonicNow=GetTickCount64();
            if(!(before.context==started_)||!Live(before.context)||!epoch->Live()){Retire();return {};}
            ReadState state{context,argument,started_,epoch,GetTickCount64()};
            // Both fixed reads remain on the original owner. Each read checks
            // scope/epoch again; no expired scope starts a memory read.
            prepared_=BeginSample(before,&Read,&state);afterRead_=context(argument);
            if(!(afterRead_==started_)||!Live(afterRead_)||!epoch->Live()){Retire();return {};}
            const auto request=request_;
            auto next=QqtMemoryCold::Submit<Input>([request]{return ColdCatalogWorkerState::Instance().After(request);});
            if(!next){Retire();return {};}
            result_=std::move(next);phase_=2;return Pending(current);
        }
        Input after=result_->value;
        after.context=context(argument);after.measurement.monotonicNow=GetTickCount64();
        Snapshot out;
        if(afterRead_==after.context&&started_==after.context&&Live(after.context)&&epoch->Live())
            out=FinishSample(prepared_,after);
        // Release is a worker sweep, independent of queue capacity: no
        // Unwatch/FreeLibrary moves under the Monitor lock on consumption.
        Retire();return out;
    }
private:
    static Snapshot Pending(const Context& context){Snapshot out;out.before=out.after=context;out.pending=true;return out;}
    struct ReadState {Context(*context)(void*);void* argument;Context expected;std::shared_ptr<QqtMemoryCold::Epoch> epoch;uint64_t lastNow;};
    static bool Read(uintptr_t address,void* output,size_t size,size_t& count,void* argument){
        auto& state=*static_cast<ReadState*>(argument);count=0;
        const auto current=state.context(state.argument);const auto now=GetTickCount64();
        if(!QqtMemoryCold::Current(state.epoch)||!Live(current)||!(current==state.expected)||now<state.lastNow)return false;
        state.lastNow=now;return ReadOwnWindow(address,output,size,count,nullptr);
    }
    HMODULE sampler_=nullptr;CatalogTrustAnchor anchor_;
    Context started_{},afterRead_{};PreparedSample prepared_;uint64_t lastNow_=0;unsigned phase_=0;
    std::shared_ptr<ColdCatalogRequest> request_;std::shared_ptr<QqtMemoryCold::Result<Input>> result_;
};
} // namespace QqtMemoryWindowV2
