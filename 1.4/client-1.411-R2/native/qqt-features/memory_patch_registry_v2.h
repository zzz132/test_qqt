#pragma once
#include <array>
#include <atomic>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <limits>
#include <memory>
#include <mutex>

// Bounded, passive bookkeeping for an explicitly owned registry broker.
// There is deliberately NO inline/global Registry here: a copy in each DLL
// cannot certify a process-wide writer inventory. The native adapter owns the
// broker and validates its complete component/writer declarations separately.
// A Ticket NEVER authorizes or vetoes the original gameplay write. Callers
// preserve that write and its return value even when this registry is unknown.
namespace QqtMemoryPatchRegistryV2 {
inline constexpr size_t maxComponents=64,maxWriters=512,maxModules=64,maxActiveWrites=64;
using Digest=std::array<char,65>;
inline bool CanonicalDigest(const Digest& d){
    bool nonzero=false;
    for(size_t i=0;i<64;++i){const char c=d[i];if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')))return false;nonzero|=c!='0';}
    return nonzero&&d[64]=='\0';
}
inline bool ReadDigest(const char* text,Digest& out){
    out={};if(!text)return false;
    for(size_t i=0;i<64;++i){if(!text[i])return false;out[i]=text[i];}
    if(text[64]!='\0'||!CanonicalDigest(out)){out={};return false;}return true;
}
inline bool AdvanceEpoch(uint64_t& epoch){
    if(epoch==std::numeric_limits<uint64_t>::max())return false;
    ++epoch;return epoch!=0;
}
inline void Count(uint64_t& n){if(n!=std::numeric_limits<uint64_t>::max())++n;}

struct ProtectedWindow{uint32_t module,rva,width;};
// Exact Root oracle: original fourteen instructions (51 bytes), then three
// additional complete TAB gates (7 bytes). Writable legacy point 8 is absent.
inline constexpr std::array<ProtectedWindow,17> protectedWindows{{
    {1,0x2113a5,2},{1,0x1b7e25,2},{1,0x1b7e4e,2},{1,0x210c45,6},
    {1,0x1ad1c0,2},{1,0x20c1aa,6},{1,0x1bc949,2},{1,0x1a3cb0,2},
    {1,0x02ed61,6},{1,0x1aa0e4,5},{1,0x20468f,2},{1,0x1cccf6,6},
    {1,0x210cdf,6},{2,0x00aa6e,2},{1,0x210d82,2},{1,0x210d84,2},{1,0x210d86,3}
}};
inline constexpr std::array<uint32_t,2> sampledImageSizes{{0x00d64000,0x00081000}};
inline bool RangeInside(uint64_t at,uint64_t size,uint64_t base,uint64_t extent){
    // x86 exclusive upper bound; no wrapping pointer/range arithmetic.
    constexpr uint64_t limit=uint64_t(1)<<32;
    return size&&extent&&base<limit&&extent<=limit-base&&at>=base&&at<base+extent&&size<=base+extent-at;
}
inline bool Intersects(uint64_t a,uint64_t an,uint64_t b,uint64_t bn){
    return an&&bn&&a<b+bn&&b<a+an; // called only for already bounded ranges
}
inline bool IntersectsProtected(uint32_t module,uint64_t rva,uint64_t width){
    for(const auto& w:protectedWindows)if(w.module==module&&Intersects(rva,width,w.rva,w.width))return true;
    return false;
}
enum class TargetKind:uint32_t{ImageRange=1,NonExecutableImage=2,OwnedPrivateAllocation=3};
struct ComponentRequirement{
    uint32_t id=0;
    Digest imageSHA256{},writerCoverageSHA256{};
};
struct WriterPolicy{
    uint32_t component=0,writer=0,module=0;
    TargetKind kind=TargetKind::ImageRange;
    uint32_t rva=0,width=0;
};
struct CatalogDefinition{
    // Digest of the exact reviewed writer-policy catalog; not a digest of a
    // first read or of current patched bytes. Immutable for this broker life.
    Digest catalogSHA256{};
    uint64_t ownerGeneration=0;
    size_t componentCount=0,writerCount=0;
    std::array<ComponentRequirement,maxComponents> components{};
    std::array<WriterPolicy,maxWriters> writers{};
};
struct ComponentRegistration{
    uint32_t id=0;uint64_t generation=0;
    Digest imageSHA256{},writerCoverageSHA256{};
    // The adapter may assert this only when the exact reviewed source reaches
    // registration before its FIRST writer. Late discovery is not a baseline.
    bool instrumentedBeforeFirstWrite=false;
};
struct ModuleBinding{
    uint32_t id=0;uint64_t base=0,size=0,generation=0;
    // Derived by the native adapter from retained, exact-identity own modules.
    // Registry never learns this from a successful write or read of a window.
    bool identityAndLifetimeProved=false;
};
struct WriteRequest{
    uint32_t component=0,writer=0,module=0;
    uint64_t componentGeneration=0,moduleGeneration=0,moduleBase=0;
    uint64_t address=0,width=0,allocationBase=0,allocationSize=0;
    // Observations of the complete target range, not policy declarations.
    // The Win32 adapter must inspect all VirtualQuery regions, and retain the
    // owning module/allocation while the original writer uses it.
    bool regionNonExecutable=false,privateAllocationOwned=false;
};
enum class Result:uint32_t{Unchanged=1,Applied=2,RolledBack=3,Uncertain=4};
struct WriteOutcome{
    Result result=Result::Uncertain;
    bool protectionRestored=false,postconditionVerified=false;
};
struct Ticket{
    uint64_t ownerGeneration=0,serial=0;uint32_t slot=uint32_t(maxActiveWrites);
    bool tracked=false;
    // Tickets stay within the owning C++ broker. POD cross-DLL journals must
    // not export this object. Equal externally supplied generations and slot
    // numbers in another broker do not make its outstanding write ours.
    std::weak_ptr<std::atomic<bool>> brokerAlive;
};
enum class Failure:uint32_t{
    None=0,Unconfigured,InvalidCatalog,MissingComponent,UnknownComponent,
    ComponentMismatch,EarlyWrite,UnknownWriter,UnboundModule,GenerationMismatch,
    RangeUnproved,ProtectedWindowOverlap,ActiveLimit,EpochExhausted,
    UncertainWrite,ProtectionNotRestored,InvalidTicket,ComponentRevoked,
    AllocationFailure,ExplicitInvalidation
};
struct Snapshot{
    bool stable=false;uint64_t ownerGeneration=0,epoch=0;
    uint32_t activeWrites=0,registeredComponents=0,requiredComponents=0;
    Digest catalogSHA256{};
    std::weak_ptr<std::atomic<bool>> lifetimeAlive;
};
inline bool SnapshotAlive(const Snapshot& s){
    const auto alive=s.lifetimeAlive.lock();
    return s.stable&&s.ownerGeneration&&s.epoch&&alive&&alive->load(std::memory_order_acquire);
}
struct Diagnostics{
    bool configured=false,poisoned=false;Failure failure=Failure::None;
    uint64_t ownerGeneration=0,epoch=0,started=0,finished=0,applied=0,unchanged=0,rolledBack=0;
    uint32_t activeWrites=0,registeredComponents=0,requiredComponents=0;
};

class Registry{
public:
    Registry()=default;Registry(const Registry&)=delete;Registry& operator=(const Registry&)=delete;
    ~Registry(){
        if(brokerAlive_)brokerAlive_->store(false,std::memory_order_release);
        if(witness_)witness_->store(false,std::memory_order_release);
    }
    bool Configure(const CatalogDefinition& d){
        std::lock_guard<std::mutex> lock(mutex_);
        if(configured_){Poison(Failure::InvalidCatalog);return false;}
        if(!ValidateCatalog(d)){Poison(Failure::InvalidCatalog);return false;}
        try{brokerAlive_=std::make_shared<std::atomic<bool>>(true);}
        catch(...){Poison(Failure::AllocationFailure);return false;}
        catalog_=d;configured_=true;Bump();return !poisoned_;
    }
    bool RegisterComponent(const ComponentRegistration& c){
        std::lock_guard<std::mutex> lock(mutex_);
        if(!configured_){Poison(Failure::Unconfigured);return false;}
        const size_t index=Component(c.id);
        if(index==maxComponents){Poison(Failure::UnknownComponent);return false;}
        const auto& expected=catalog_.components[index];
        if(!c.generation||c.imageSHA256!=expected.imageSHA256||c.writerCoverageSHA256!=expected.writerCoverageSHA256){Poison(Failure::ComponentMismatch);return false;}
        if(!c.instrumentedBeforeFirstWrite){Poison(Failure::EarlyWrite);return false;}
        if(registered_[index]){
            if(componentGenerations_[index]!=c.generation){Poison(Failure::GenerationMismatch);return false;}
            return !poisoned_; // Exact idempotent declaration, never resurrects.
        }
        Bump();registered_[index]=true;componentGenerations_[index]=c.generation;
        ++registeredCount_;return !poisoned_;
    }
    bool BindModule(const ModuleBinding& m){
        std::lock_guard<std::mutex> lock(mutex_);
        if(!configured_){Poison(Failure::Unconfigured);return false;}
        if(!m.id||!m.generation||!m.identityAndLifetimeProved||!RangeInside(m.base,m.size,m.base,m.size)||
           (m.id<=2&&(m.size!=sampledImageSizes[m.id-1]||(m.id==1&&m.base!=0x00400000)))){Poison(Failure::UnboundModule);return false;}
        const size_t existing=Module(m.id);
        if(existing!=maxModules){
            const auto& old=modules_[existing];
            if(old.base!=m.base||old.size!=m.size||old.generation!=m.generation){Poison(Failure::GenerationMismatch);return false;}
            return !poisoned_;
        }
        if(moduleCount_==maxModules){Poison(Failure::UnboundModule);return false;}
        for(size_t i=0;i<moduleCount_;++i)if(Intersects(m.base,m.size,modules_[i].base,modules_[i].size)){Poison(Failure::UnboundModule);return false;}
        Bump();modules_[moduleCount_++]=m;return !poisoned_;
    }
    Ticket Begin(const WriteRequest& request){
        std::lock_guard<std::mutex> lock(mutex_);
        // Revoke BEFORE returning to the original writer, including unknown
        // writers and failures. No registry lock is retained over that write.
        Bump();Count(started_);
        const Failure reason=CheckRequest(request);if(reason!=Failure::None)Poison(reason);
        if(activeCount_==maxActiveWrites){Poison(Failure::ActiveLimit);return {};}
        if(!epoch_||exhausted_){Poison(Failure::EpochExhausted);return {};}
        if(!brokerAlive_)return {};
        size_t slot=0;while(slot<maxActiveWrites&&active_[slot])++slot;
        active_[slot]=epoch_;++activeCount_;
        return {catalog_.ownerGeneration,epoch_,static_cast<uint32_t>(slot),true,brokerAlive_};
    }
    bool Finish(const Ticket& ticket,const WriteOutcome& outcome){
        std::lock_guard<std::mutex> lock(mutex_);
        const auto broker=ticket.brokerAlive.lock();
        if(!ticket.tracked||ticket.slot>=maxActiveWrites||ticket.ownerGeneration!=catalog_.ownerGeneration||
           !ticket.serial||active_[ticket.slot]!=ticket.serial||!broker||broker!=brokerAlive_||
           !broker->load(std::memory_order_acquire)){Poison(Failure::InvalidTicket);return false;}
        Bump();active_[ticket.slot]=0;--activeCount_;Count(finished_);
        if(!outcome.protectionRestored){Poison(Failure::ProtectionNotRestored);return false;}
        if(!outcome.postconditionVerified){Poison(Failure::UncertainWrite);return false;}
        switch(outcome.result){
        case Result::Unchanged:Count(unchanged_);break;
        case Result::Applied:Count(applied_);break;
        case Result::RolledBack:Count(rolledBack_);break;
        default:Poison(Failure::UncertainWrite);return false;
        }
        return !poisoned_;
    }
    void RevokeComponent(uint32_t id,uint64_t generation){
        std::lock_guard<std::mutex> lock(mutex_);
        const auto index=Component(id);
        if(index==maxComponents||!registered_[index]||componentGenerations_[index]!=generation){Poison(Failure::ComponentMismatch);return;}
        // No same-process re-learn/reset after an unload or ambiguous lifetime.
        registered_[index]=false;--registeredCount_;Poison(Failure::ComponentRevoked);
    }
    void Invalidate(Failure reason=Failure::ExplicitInvalidation){
        std::lock_guard<std::mutex> lock(mutex_);Poison(reason==Failure::None?Failure::ExplicitInvalidation:reason);
    }
    Snapshot Capture(){
        std::lock_guard<std::mutex> lock(mutex_);Snapshot out;
        out.ownerGeneration=catalog_.ownerGeneration;out.epoch=epoch_;out.activeWrites=activeCount_;
        out.registeredComponents=registeredCount_;out.requiredComponents=static_cast<uint32_t>(catalog_.componentCount);
        out.catalogSHA256=catalog_.catalogSHA256;
        if(!Stable())return out;
        if(!witness_){
            try{witness_=std::make_shared<std::atomic<bool>>(true);}
            catch(...){Poison(Failure::AllocationFailure);return out;}
        }
        out.stable=true;out.lifetimeAlive=witness_;return out;
    }
    bool Validate(const Snapshot& snapshot)const{
        std::lock_guard<std::mutex> lock(mutex_);
        return Stable()&&SnapshotAlive(snapshot)&&snapshot.ownerGeneration==catalog_.ownerGeneration&&snapshot.epoch==epoch_&&
            snapshot.catalogSHA256==catalog_.catalogSHA256&&snapshot.lifetimeAlive.lock()==witness_;
    }
    Diagnostics Inspect()const{
        std::lock_guard<std::mutex> lock(mutex_);
        return {configured_,poisoned_,failure_,catalog_.ownerGeneration,epoch_,started_,finished_,applied_,unchanged_,rolledBack_,
            activeCount_,registeredCount_,static_cast<uint32_t>(catalog_.componentCount)};
    }
private:
    static bool ValidateCatalog(const CatalogDefinition& d){
        if(!d.ownerGeneration||!CanonicalDigest(d.catalogSHA256)||!d.componentCount||d.componentCount>maxComponents||!d.writerCount||d.writerCount>maxWriters)return false;
        uint32_t previous=0;
        for(size_t i=0;i<d.componentCount;++i){const auto& c=d.components[i];
            if(c.id<=previous||!CanonicalDigest(c.imageSHA256)||!CanonicalDigest(c.writerCoverageSHA256))return false;
            previous=c.id;
        }
        for(size_t i=0;i<d.writerCount;++i){const auto& w=d.writers[i];bool component=false;
            for(size_t j=0;j<d.componentCount;++j)component|=d.components[j].id==w.component;
            if(!component||!w.writer)return false;
            // One reviewed helper may write several exact ranges. Distinct
            // policies form a union; duplicate clauses are rejected.
            for(size_t j=0;j<i;++j){const auto& old=d.writers[j];
                if(old.component==w.component&&old.writer==w.writer&&old.module==w.module&&old.kind==w.kind&&old.rva==w.rva&&old.width==w.width)return false;
            }
            switch(w.kind){
            case TargetKind::ImageRange:
                if(!w.module||!RangeInside(w.rva,w.width,0,uint64_t(1)<<32)||IntersectsProtected(w.module,w.rva,w.width))return false;
                break;
            case TargetKind::NonExecutableImage:
                if(!w.module||w.rva||w.width)return false;
                break;
            case TargetKind::OwnedPrivateAllocation:
                if(w.module||w.rva||w.width)return false;
                break;
            default:return false;
            }
        }
        return true;
    }
    size_t Component(uint32_t id)const{
        for(size_t i=0;i<catalog_.componentCount;++i)if(catalog_.components[i].id==id)return i;
        return maxComponents;
    }
    size_t Module(uint32_t id)const{
        for(size_t i=0;i<moduleCount_;++i)if(modules_[i].id==id)return i;
        return maxModules;
    }
    Failure CheckRequest(const WriteRequest& r)const{
        if(!configured_)return Failure::Unconfigured;
        const auto c=Component(r.component);
        if(c==maxComponents)return Failure::UnknownComponent;
        if(!registered_[c])return Failure::MissingComponent;
        if(componentGenerations_[c]!=r.componentGeneration)return Failure::GenerationMismatch;
        bool knownWriter=false;
        for(size_t i=0;i<catalog_.writerCount;++i)knownWriter|=catalog_.writers[i].component==r.component&&catalog_.writers[i].writer==r.writer;
        if(!knownWriter)return Failure::UnknownWriter;
        if(!RangeInside(r.address,r.width,r.allocationBase,r.allocationSize))return Failure::RangeUnproved;
        if(!r.module){
            if(r.moduleGeneration||r.moduleBase||!r.privateAllocationOwned)return Failure::RangeUnproved;
            for(size_t i=0;i<moduleCount_;++i)if(Intersects(r.allocationBase,r.allocationSize,modules_[i].base,modules_[i].size))return Failure::RangeUnproved;
            for(size_t i=0;i<catalog_.writerCount;++i){const auto& p=catalog_.writers[i];
                if(p.component==r.component&&p.writer==r.writer&&p.kind==TargetKind::OwnedPrivateAllocation)return Failure::None;
            }
            return Failure::RangeUnproved;
        }
        const auto m=Module(r.module);if(m==maxModules)return Failure::UnboundModule;
        const auto& binding=modules_[m];
        if(binding.generation!=r.moduleGeneration||binding.base!=r.moduleBase)return Failure::GenerationMismatch;
        if(r.allocationBase!=binding.base||r.allocationSize!=binding.size||!RangeInside(r.address,r.width,binding.base,binding.size))return Failure::RangeUnproved;
        const uint64_t rva=r.address-binding.base;
        // Always reject an actual overlap, including a dishonest/non-executable
        // classification of a dynamic target; policy flags cannot waive it.
        if(IntersectsProtected(r.module,rva,r.width))return Failure::ProtectedWindowOverlap;
        bool targetModule=false;
        for(size_t i=0;i<catalog_.writerCount;++i){const auto& p=catalog_.writers[i];
            if(p.component!=r.component||p.writer!=r.writer||p.module!=r.module)continue;
            targetModule=true;
            if(p.kind==TargetKind::NonExecutableImage&&r.regionNonExecutable)return Failure::None;
            if(p.kind==TargetKind::ImageRange&&RangeInside(rva,r.width,p.rva,p.width))return Failure::None;
        }
        return targetModule?Failure::RangeUnproved:Failure::UnboundModule;
    }
    bool Stable()const{
        if(!configured_||poisoned_||exhausted_||activeCount_||!epoch_||registeredCount_!=catalog_.componentCount||Module(1)==maxModules||Module(2)==maxModules)return false;
        for(size_t i=0;i<catalog_.writerCount;++i)if(catalog_.writers[i].module&&Module(catalog_.writers[i].module)==maxModules)return false;
        return true;
    }
    void Bump(){
        if(witness_){witness_->store(false,std::memory_order_release);witness_.reset();}
        if(!AdvanceEpoch(epoch_)){exhausted_=poisoned_=true;if(failure_==Failure::None)failure_=Failure::EpochExhausted;}
    }
    void Poison(Failure reason){
        Bump();poisoned_=true;if(failure_==Failure::None)failure_=reason;
    }
    mutable std::mutex mutex_;
    CatalogDefinition catalog_{};
    std::array<bool,maxComponents> registered_{};
    std::array<uint64_t,maxComponents> componentGenerations_{};
    std::array<ModuleBinding,maxModules> modules_{};
    std::array<uint64_t,maxActiveWrites> active_{};
    size_t moduleCount_=0;uint32_t registeredCount_=0,activeCount_=0;
    uint64_t epoch_=0,started_=0,finished_=0,applied_=0,unchanged_=0,rolledBack_=0;
    bool configured_=false,poisoned_=false,exhausted_=false;Failure failure_=Failure::None;
    std::shared_ptr<std::atomic<bool>> witness_;
    std::shared_ptr<std::atomic<bool>> brokerAlive_;
};
} // namespace QqtMemoryPatchRegistryV2
