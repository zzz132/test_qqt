#pragma once
#include "memory_patch_journal_contract_v2.h"
#include "memory_patch_observer_win32_v2.h"
#include "memory_catalog_artifact_v2.h"
#include <memory>
#include <set>

namespace QqtMemoryWindowV2 {
namespace PatchObserver=QqtMemoryPatchObserverV2;
namespace PatchNative=QqtMemoryPatchObservationV2;
struct RetainedPatchModule {
    uint32_t id=0,timestamp=0,imageSize=0;
    HMODULE handle=nullptr;
    std::string fileSHA256;
};

inline bool ReadOwnPatchRoleArtifact(HMODULE sampler,std::string& bytes){
    bytes.clear();std::wstring directory;
    if(!CatalogArtifactDirectory(sampler,directory))return false;
    CatalogArtifactObservation observed;
    return ReadCatalogArtifact(directory,"qqt-memory-v2.patch-roles",maxPatchRoleBytes,0,bytes,observed);
}
inline std::string PatchRoleSHA256(const std::string& bytes){
    if(bytes.empty()||bytes.size()>maxPatchRoleBytes)return {};
    BCRYPT_ALG_HANDLE algorithm=nullptr;BCRYPT_HASH_HANDLE hash=nullptr;
    std::array<unsigned char,32> digest{};std::vector<unsigned char> object;DWORD size=0,read=0;bool ok=false;
    try{
        if(BCryptOpenAlgorithmProvider(&algorithm,BCRYPT_SHA256_ALGORITHM,nullptr,0)>=0&&
           BCryptGetProperty(algorithm,BCRYPT_OBJECT_LENGTH,reinterpret_cast<PUCHAR>(&size),sizeof(size),&read,0)>=0&&read==sizeof(size)&&size){
            object.resize(size);
            ok=BCryptCreateHash(algorithm,&hash,object.data(),size,nullptr,0,0)>=0&&
                BCryptHashData(hash,reinterpret_cast<PUCHAR>(const_cast<char*>(bytes.data())),ULONG(bytes.size()),0)>=0&&
                BCryptFinishHash(hash,digest.data(),ULONG(digest.size()),0)>=0;
        }
    }catch(...){ok=false;}
    if(hash)BCryptDestroyHash(hash);
    if(algorithm)BCryptCloseAlgorithmProvider(algorithm,0);
    if(!ok)return {};
    constexpr char hex[]="0123456789abcdef";std::string out;out.reserve(64);for(auto b:digest){out+=hex[b>>4];out+=hex[b&15];}return out;
}
inline bool PatchImageAddress(const void* address,size_t width,HMODULE expected,bool code){
    MEMORY_BASIC_INFORMATION first{};bool nonExecutable=false;
    return PatchNative::InspectRegions(reinterpret_cast<uintptr_t>(address),width,first,nonExecutable)&&
        first.Type==MEM_IMAGE&&first.AllocationBase==reinterpret_cast<void*>(expected)&&(!code||!nonExecutable);
}

// One fresh broker for ONE retained aggregate sampling lease. The short module
// serial is never rebound into a long-lived Registry or called a loader epoch.
class ProcessPatchLease {
public:
    ProcessPatchLease()=default;ProcessPatchLease(const ProcessPatchLease&)=delete;ProcessPatchLease& operator=(const ProcessPatchLease&)=delete;
    ~ProcessPatchLease(){
        if(live_)live_->store(false,std::memory_order_release);
        // Every Unwatch synchronizes with the observer's callback lock. The
        // caller retains these DLLs until this destructor has completely ended.
        for(auto& observer:observers_)if(observer.handle){observer.api.unwatch(observer.handle);observer.handle=0;}
    }
    bool Alive()const{
        return live_&&live_->load(std::memory_order_acquire)&&registry_.Validate(snapshot_);
    }
    void Apply(QualificationMeasurement& out)const{
        out.patchRegistryStable=Alive();out.patchGeneration=snapshot_.ownerGeneration;
        out.patchCatalogSHA256=snapshot_.catalogSHA256.data();out.patchLifetimeAlive=snapshot_.lifetimeAlive;
    }
    static std::unique_ptr<ProcessPatchLease> Acquire(const Catalog& catalog,const PatchRoles& roles,
        const std::vector<RetainedPatchModule>& modules,uint64_t leaseSerial){
        try{
            auto out=std::make_unique<ProcessPatchLease>();
            if(!out->Build(catalog,roles,modules,leaseSerial))return {};
            return out;
        }catch(...){return {};}
    }
private:
    struct ObservedComponent {
        uint32_t id=0;HMODULE module=nullptr;PatchObserver::Api api{};PatchObserver::Snapshot state{};
        std::vector<PatchObserver::Entry> entries;uint64_t handle=0;
    };
    static void Revoke(void* context)noexcept{
        // No other registry, journal, monitor, loader operation or IO here.
        static_cast<std::atomic<bool>*>(context)->store(false,std::memory_order_release);
    }
    static bool SnapshotShape(const PatchObserver::Snapshot& s){
        return s.version==PatchObserver::abiVersion&&s.bytes==sizeof(s)&&s.entryBytes==sizeof(PatchObserver::Entry)&&
            s.entryCount<=PatchObserver::maxEntries&&s.ownerCookie&&s.epoch&&!s.active&&!s.fault&&s.started==s.finished&&s.firstUseObserved==1&&!s.reserved;
    }
    static bool LoadObserver(const RetainedPatchModule& module,const PatchComponentRole& role,
        const PatchRoles& roles,ObservedComponent& out){
        out.id=module.id;out.module=module.handle;
        FARPROC exportAddress=GetProcAddress(module.handle,"QQT_MemoryPatchObserverV2");
        if(!exportAddress)exportAddress=GetProcAddress(module.handle,"_QQT_MemoryPatchObserverV2");
        if(!exportAddress||!PatchImageAddress(reinterpret_cast<const void*>(exportAddress),1,module.handle,true))return false;
        using GetApi=const PatchObserver::Api*(__cdecl*)();
        const auto* supplied=reinterpret_cast<GetApi>(exportAddress)();
        if(!supplied||!PatchImageAddress(supplied,sizeof(out.api),module.handle,false)||
           !PatchNative::ReadOwn(supplied,&out.api,sizeof(out.api)))return false;
        const auto& api=out.api;
        if(api.version!=2||api.bytes!=sizeof(api)||api.snapshotBytes!=sizeof(PatchObserver::Snapshot)||api.entryBytes!=sizeof(PatchObserver::Entry)||
           api.writerCoverageSHA256[64]!='\0'||std::string(api.writerCoverageSHA256)!=role.reviewSHA256||
           !api.writerCount||api.writerCount>api.writerIDs.size()||api.reserved||!api.snapshot||!api.watch||!api.unwatch)return false;
        const auto declared=PatchRoleWriters(roles,module.id);
        if(declared.size()!=api.writerCount)return false;
        for(size_t i=0;i<api.writerIDs.size();++i){
            if(i<api.writerCount){if(api.writerIDs[i]!=declared[i]||(i&&api.writerIDs[i]<=api.writerIDs[i-1]))return false;}
            else if(api.writerIDs[i])return false;
        }
        if(!PatchImageAddress(reinterpret_cast<const void*>(api.snapshot),1,module.handle,true)||
           !PatchImageAddress(reinterpret_cast<const void*>(api.watch),1,module.handle,true)||
           !PatchImageAddress(reinterpret_cast<const void*>(api.unwatch),1,module.handle,true))return false;
        PatchObserver::Snapshot first{};
        (void)api.snapshot(&first,nullptr,0); // Header is always filled, even when capacity is insufficient.
        if(!SnapshotShape(first))return false;
        out.entries.resize(first.entryCount);
        if(!api.snapshot(&out.state,out.entries.data(),static_cast<uint32_t>(out.entries.size()))||!SnapshotShape(out.state)||
           out.state.ownerCookie!=first.ownerCookie||out.state.entryCount!=out.entries.size())return false;
        uint64_t observedWrites=0;
        for(const auto& entry:out.entries){
            if(entry.observedWrites>UINT64_MAX-observedWrites)return false;
            observedWrites+=entry.observedWrites;
        }
        if(observedWrites!=out.state.started)return false;
        return true;
    }
    bool ReplayEntry(const ObservedComponent& observer,const PatchObserver::Entry& entry,
        const PatchRoles& roles,const std::vector<RetainedPatchModule>& modules,uint64_t leaseSerial){
        const auto& target=entry.target;
        if(!CanonicalJournalEntry(entry,observer.state,observer.api,roles,observer.id))return false;
        // All canonical identity/policy checks run before this freed-memory
        // exception. Never read an address after its observed retirement.
        if(entry.state==PatchObserver::Retired)return true;
        const bool image=(target.flags&PatchObserver::Image)!=0;
        MEMORY_BASIC_INFORMATION region{};bool nonExecutable=false;
        if(!PatchNative::InspectRegions(static_cast<uintptr_t>(target.address),static_cast<size_t>(target.width),region,nonExecutable)||
           reinterpret_cast<uintptr_t>(region.AllocationBase)!=target.allocationBase)return false;
        std::array<unsigned char,PatchObserver::maxWriteBytes> current{};
        if(!PatchNative::ReadOwn(reinterpret_cast<const void*>(static_cast<uintptr_t>(target.address)),current.data(),static_cast<size_t>(target.width))||
           std::memcmp(current.data(),entry.desired.data(),entry.desiredSize))return false;
        PatchRegistry::WriteRequest request;request.component=observer.id;request.writer=entry.writer;
        request.componentGeneration=observer.state.ownerCookie;request.address=target.address;request.width=target.width;
        request.allocationBase=target.allocationBase;request.allocationSize=target.allocationSize;
        if(image){
            if(region.Type!=MEM_IMAGE||target.allocationGeneration)return false;
            const auto module=std::find_if(modules.begin(),modules.end(),[&](const RetainedPatchModule& x){return reinterpret_cast<uintptr_t>(x.handle)==target.allocationBase;});
            if(module==modules.end()||target.imageTimestamp!=module->timestamp||target.imageSize!=module->imageSize||target.allocationSize!=module->imageSize)return false;
            request.module=module->id;request.moduleBase=target.allocationBase;request.moduleGeneration=leaseSerial;request.regionNonExecutable=nonExecutable;
        }else{
            if(region.Type!=MEM_PRIVATE||!target.allocationGeneration||target.imageSize||target.imageTimestamp)return false;
            request.privateAllocationOwned=true; // Exact live allocation was registered by this signed observer before its write.
        }
        const auto ticket=registry_.Begin(request);
        return ticket.tracked&&registry_.Finish(ticket,{PatchRegistry::Result::Applied,true,true});
    }
    bool Build(const Catalog& catalog,const PatchRoles& roles,const std::vector<RetainedPatchModule>& modules,uint64_t serial){
        if(modules.size()!=catalog.components.size()||roles.components.size()!=modules.size())return false;
        for(size_t i=0;i<modules.size();++i){const auto& m=modules[i];const auto& c=catalog.components[i];
            if(m.id!=c.id||!m.handle||m.timestamp!=c.timestamp||m.imageSize!=c.imageSize||m.fileSHA256!=c.fileSHA256)return false;
        }
        PatchRegistry::CatalogDefinition definition;
        if(!RegistryDefinition(roles,catalog,serial,definition)||!registry_.Configure(definition))return false;
        for(const auto& m:modules)if(!registry_.BindModule({m.id,reinterpret_cast<uintptr_t>(m.handle),m.imageSize,serial,true}))return false;
        // Passive roles must be explicit signed declarations. No ABI absence,
        // module name, macro string or sampled byte creates a passive role.
        for(size_t i=0;i<roles.components.size();++i)if(roles.components[i].observerABI==2){
            ObservedComponent observer;if(!LoadObserver(modules[i],roles.components[i],roles,observer))return false;
            PatchRegistry::ComponentRegistration registration;registration.id=observer.id;registration.generation=observer.state.ownerCookie;
            if(!PatchRegistry::ReadDigest(modules[i].fileSHA256.c_str(),registration.imageSHA256)||
               !PatchRegistry::ReadDigest(roles.components[i].reviewSHA256.c_str(),registration.writerCoverageSHA256))return false;
            registration.instrumentedBeforeFirstWrite=observer.state.firstUseObserved==1;
            if(!registry_.RegisterComponent(registration))return false;
            observers_.push_back(std::move(observer));
        }
        // Every historical uncertain/overflow/unknown write is sticky in the
        // source journal; only latest canonical states are replayed. This is
        // explicit writer intent/outcome, never a first-read sample baseline.
        for(const auto& observer:observers_)for(const auto& entry:observer.entries)if(!ReplayEntry(observer,entry,roles,modules,serial))return false;
        snapshot_=registry_.Capture();live_=snapshot_.lifetimeAlive.lock();
        if(!live_||!live_->load(std::memory_order_acquire))return false;
        // A write since any copied snapshot makes Watch fail atomically. Once
        // subscribed, a later Begin synchronously revokes this same object.
        // Never replace or reset live_ after the first subscription.
        for(auto& observer:observers_)if(!observer.api.watch(observer.state.ownerCookie,observer.state.epoch,&Revoke,live_.get(),&observer.handle)||!observer.handle)return false;
        return Alive();
    }
    PatchRegistry::Registry registry_;
    PatchRegistry::Snapshot snapshot_{};
    std::shared_ptr<std::atomic<bool>> live_;
    std::vector<ObservedComponent> observers_;
};
} // namespace QqtMemoryWindowV2
