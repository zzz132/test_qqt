#pragma once
#include "memory_cold_worker_win32.h"

// Included after ModuleCache is defined. These two original base files are
// deliberately included even for caps8-only, BEFORE the catalog stage.
namespace QqtIntegrity15 {
struct ColdModuleEvidence {
    HMODULE module=nullptr;std::wstring path;BY_HANDLE_FILE_INFORMATION facts{};
    int64_t changed=0;bool present=false;
};
inline bool SameColdModule(const ColdModuleEvidence& a,const ColdModuleEvidence& b){
    const auto& x=a.facts;const auto& y=b.facts;
    return a.present&&b.present&&a.module==b.module&&a.path==b.path&&a.changed==b.changed&&
        x.dwFileAttributes==y.dwFileAttributes&&x.dwVolumeSerialNumber==y.dwVolumeSerialNumber&&
        x.nNumberOfLinks==y.nNumberOfLinks&&x.nFileIndexHigh==y.nFileIndexHigh&&x.nFileIndexLow==y.nFileIndexLow&&
        x.nFileSizeHigh==y.nFileSizeHigh&&x.nFileSizeLow==y.nFileSizeLow&&
        CompareFileTime(&x.ftCreationTime,&y.ftCreationTime)==0&&CompareFileTime(&x.ftLastWriteTime,&y.ftLastWriteTime)==0;
}
struct ColdModuleMeasurement {std::array<ModuleView,2> views{};std::array<ColdModuleEvidence,2> evidence{};bool stable=false;};
struct ColdModuleRequest {std::array<HMODULE,2> handles{};std::shared_ptr<QqtMemoryCold::Epoch> epoch;};
class ColdModuleWorkerState {
public:
    static ColdModuleWorkerState& Instance(){static auto* value=new ColdModuleWorkerState;return *value;}
    ColdModuleMeasurement Before(const std::shared_ptr<ColdModuleRequest>& request){
        ReleaseAll();active_=request;
        if(!QqtMemoryCold::Current(request->epoch)||reinterpret_cast<uintptr_t>(request->handles[0])!=moduleSpecs[0].preferredBase)return {};
        for(size_t i=0;i<held_.size();++i){
            if(!request->handles[i]||!QqtMemoryCold::RetainedModules::Instance().Retain(request->handles[i],held_[i])||held_[i]!=request->handles[i])return {};
        }
        before_=Measure();return before_;
    }
    ColdModuleMeasurement After(const std::shared_ptr<ColdModuleRequest>& request){
        if(active_.lock()!=request||!QqtMemoryCold::Current(request->epoch))return {};
        auto out=Measure();out.stable=true;
        for(size_t i=0;i<held_.size();++i)out.stable=out.stable&&SameColdModule(before_.evidence[i],out.evidence[i])&&
            before_.views[i].verified&&out.views[i].verified&&before_.views[i].base==out.views[i].base;
        return out;
    }
    void Release(const std::shared_ptr<ColdModuleRequest>& request){if(active_.lock()==request)ReleaseAll();}
private:
    ColdModuleWorkerState(){if(!QqtMemoryCold::Worker::Instance().RegisterRetirement(&Sweep))throw std::runtime_error("cold legacy retirement slots exhausted");}
    static void Sweep(){auto& state=Instance();if(QqtMemoryCold::Retired(state.active_))state.ReleaseAll();}
    ColdModuleMeasurement Measure(){
        ColdModuleMeasurement out;
        if(GetModuleHandleW(nullptr)!=held_[0]||GetModuleHandleW(L"QQTSection.dll")!=held_[1])return out;
        for(size_t i=0;i<held_.size();++i){
            // The actual original legacy cache/hash implementation is called;
            // no preverified/empty module fixture substitutes this path.
            out.views[i]=caches_[i].Inspect(held_[i],moduleSpecs[i]);
            auto& evidence=out.evidence[i];evidence.module=held_[i];
            evidence.present=out.views[i].verified&&caches_[i].ObservedVersion(out.views[i].base,evidence.path,evidence.facts,evidence.changed);
            if(!evidence.present)out.views[i].verified=false;
        }
        return out;
    }
    void ReleaseAll(){for(auto& handle:held_)if(handle){QqtMemoryCold::RetainedModules::Instance().Release(handle);handle=nullptr;}active_.reset();before_={};}
    std::array<ModuleCache,2> caches_{};std::array<HMODULE,2> held_{};
    std::weak_ptr<ColdModuleRequest> active_;ColdModuleMeasurement before_;
};
} // namespace QqtIntegrity15
