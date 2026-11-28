#pragma once
#include <array>
#include <atomic>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <limits>
#include <mutex>
#include <type_traits>

// A journal belongs to ONE actual native image. It is not a process registry,
// a permission to write, a learned baseline, or a completeness declaration.
// The sampler independently checks the signed per-image role catalog, retains
// every image, and combines all required observers before issuing a witness.
namespace QqtMemoryPatchObserverV2 {
inline constexpr uint32_t abiVersion=2;
inline constexpr size_t maxEntries=1024,maxActiveWrites=256,maxWatchers=64,
    maxAllocations=256,maxWriteBytes=512;
// These counters are image-local, not a claim of process-wide identity. The
// sampler additionally binds every API/snapshot to its exact retained image.
// Saturation never wraps and never reissues an instance/subscription identity.
inline std::atomic<uint64_t> nextObserverIdentity{0},nextSubscriptionIdentity{0};
inline uint64_t UniqueIdentity(std::atomic<uint64_t>& counter)noexcept{
    uint64_t before=counter.load(std::memory_order_relaxed);
    while(before!=std::numeric_limits<uint64_t>::max()){
        if(counter.compare_exchange_weak(before,before+1,std::memory_order_relaxed))return before+1;
    }
    return 0;
}
enum Fact:uint32_t{Measured=1,Image=2,NonExecutable=4,OwnedPrivate=8};
enum State:uint32_t{Uncertain=0,Applied=1,Retired=2};
enum Fault:uint32_t{None=0,BadTarget=1,Capacity=2,EpochExhausted=3,BadTicket=4,
    IncompleteWrite=5,UnrestoredProtection=6,AllocationOwnership=7,ExplicitUnknown=8};
struct Target {
    uint64_t address=0,width=0,allocationBase=0,allocationSize=0;
    uint64_t allocationGeneration=0;
    uint32_t imageTimestamp=0,imageSize=0,flags=0,reserved=0;
};
struct Entry {
    Target target{};
    uint32_t writer=0,state=Uncertain;
    uint64_t revision=0,observedWrites=0;
    uint32_t desiredSize=0,reserved=0;
    std::array<unsigned char,maxWriteBytes> desired{};
};
struct Snapshot {
    uint32_t version=abiVersion,bytes=sizeof(Snapshot),entryBytes=sizeof(Entry),entryCount=0;
    uint64_t ownerCookie=0,epoch=0,started=0,finished=0;
    uint32_t active=0,fault=None,firstUseObserved=0,reserved=0;
};
struct Ticket {uint64_t ownerCookie=0,serial=0;uint32_t slot=maxActiveWrites,entry=maxEntries;};
// Callback/context are POD across the image boundary. The only allowed
// callback body is an atomic store(false) in the sampler's retained image.
// It MUST NOT acquire a registry/monitor/loader lock or perform IO.
using Revoke=void(*)(void*);
struct Api {
    uint32_t version=abiVersion,bytes=sizeof(Api),snapshotBytes=sizeof(Snapshot),entryBytes=sizeof(Entry);
    char writerCoverageSHA256[65]{};
    uint32_t writerCount=0;
    std::array<uint32_t,64> writerIDs{};
    uint32_t reserved=0;
    int (*snapshot)(Snapshot*,Entry*,uint32_t)=nullptr;
    int (*watch)(uint64_t,uint64_t,Revoke,void*,uint64_t*)=nullptr;
    void (*unwatch)(uint64_t)=nullptr;
};
static_assert(std::is_standard_layout<Target>::value&&std::is_standard_layout<Entry>::value&&
    std::is_standard_layout<Snapshot>::value&&std::is_standard_layout<Api>::value,"POD observer ABI");
inline bool BoundedRange(uint64_t address,uint64_t width,uint64_t base,uint64_t size){
    constexpr uint64_t end=uint64_t(1)<<32;
    return width&&size&&base<end&&size<=end-base&&address>=base&&address<base+size&&width<=base+size-address;
}
inline bool Overlap(uint64_t a,uint64_t an,uint64_t b,uint64_t bn){return an&&bn&&a<b+bn&&b<a+an;}

template<class Mutex=std::mutex> class Observer {
public:
    Observer()noexcept:ownerIdentity_(UniqueIdentity(nextObserverIdentity)){
        if(!ownerIdentity_)fault_=EpochExhausted;
    }
    Observer(const Observer&)=delete;Observer& operator=(const Observer&)=delete;
    ~Observer(){std::lock_guard<Mutex> held(mutex_);RevokeLocked();}
    Ticket Begin(uint32_t writer,const Target& target,const unsigned char* desired,size_t desiredSize){
        std::lock_guard<Mutex> held(mutex_);
        TouchLocked();Count(started_);firstUseObserved_=true;
        if(!ownerIdentity_||!writer||!(target.flags&Measured)||!BoundedRange(target.address,target.width,target.allocationBase,target.allocationSize)||
           target.width>maxWriteBytes||desiredSize!=target.width||!desired){PoisonLocked(BadTarget);return {};}
        if(!(target.flags&Image)&&(!(target.flags&OwnedPrivate)||!OwnedLocked(target))){PoisonLocked(AllocationOwnership);return {};}
        size_t index=entryCount_;
        for(size_t i=0;i<entryCount_;++i){const auto& old=entries_[i];
            if(old.writer==writer&&old.target.address==target.address&&old.target.width==target.width&&old.target.allocationBase==target.allocationBase){index=i;break;}}
        if(index==maxEntries||activeCount_==maxActiveWrites){PoisonLocked(Capacity);return {};}
        // Simultaneous overlapping writes are never treated as a stable patch.
        for(size_t i=0;i<maxActiveWrites;++i)if(active_[i].serial){const auto& old=entries_[active_[i].entry];
            if(Overlap(old.target.address,old.target.width,target.address,target.width))PoisonLocked(IncompleteWrite);}
        if(index==entryCount_)++entryCount_;
        auto& entry=entries_[index];entry.writer=writer;entry.target=target;entry.state=Uncertain;
        entry.revision=epoch_;Count(entry.observedWrites);entry.desiredSize=static_cast<uint32_t>(desiredSize);
        entry.desired.fill(0);std::memcpy(entry.desired.data(),desired,desiredSize);
        size_t slot=0;while(slot<maxActiveWrites&&active_[slot].serial)++slot;
        active_[slot]={epoch_,static_cast<uint32_t>(index)};++activeCount_;
        return {Cookie(),epoch_,static_cast<uint32_t>(slot),static_cast<uint32_t>(index)};
    }
    void Finish(const Ticket& ticket,bool restored,bool postcondition){
        std::lock_guard<Mutex> held(mutex_);TouchLocked();
        if(ticket.ownerCookie!=Cookie()||ticket.slot>=maxActiveWrites||ticket.entry>=entryCount_||!ticket.serial||
           active_[ticket.slot].serial!=ticket.serial||active_[ticket.slot].entry!=ticket.entry){PoisonLocked(BadTicket);return;}
        active_[ticket.slot]={};--activeCount_;Count(finished_);
        auto& entry=entries_[ticket.entry];entry.revision=epoch_;
        if(!restored){PoisonLocked(UnrestoredProtection);return;}
        if(!postcondition){PoisonLocked(IncompleteWrite);return;}
        entry.state=Applied;
    }
    void Unknown(){std::lock_guard<Mutex> held(mutex_);TouchLocked();PoisonLocked(ExplicitUnknown);}
    void Allocation(uint64_t base,uint64_t size,bool exactPrivateOwnership){
        std::lock_guard<Mutex> held(mutex_);TouchLocked();firstUseObserved_=true;
        if(!exactPrivateOwnership||!BoundedRange(base,size,base,size)){PoisonLocked(AllocationOwnership);return;}
        size_t slot=maxAllocations;
        for(size_t i=0;i<maxAllocations;++i){
            if(allocations_[i].live&&Overlap(base,size,allocations_[i].base,allocations_[i].size)){PoisonLocked(AllocationOwnership);return;}
            if(!allocations_[i].live&&!allocations_[i].releasing&&slot==maxAllocations)slot=i;
        }
        if(slot==maxAllocations){PoisonLocked(Capacity);return;}
        allocations_[slot]={base,size,epoch_,true,false};
    }
    bool Owned(uint64_t address,uint64_t width,uint64_t& base,uint64_t& size,uint64_t& generation){
        std::lock_guard<Mutex> held(mutex_);
        for(const auto& a:allocations_)if(a.live&&!a.releasing&&BoundedRange(address,width,a.base,a.size)){
            base=a.base;size=a.size;generation=a.generation;return true;}
        return false;
    }
    void ReleaseBegin(uint64_t base){
        std::lock_guard<Mutex> held(mutex_);TouchLocked();
        for(auto& a:allocations_)if(a.live&&a.base==base&&!a.releasing){
            // Releasing an allocation while an observed write is outstanding
            // cannot be certified, regardless of the original API's result.
            for(const auto& w:active_)if(w.serial&&entries_[w.entry].target.allocationBase==base)PoisonLocked(AllocationOwnership);
            a.releasing=true;++releasesActive_;return;}
        PoisonLocked(AllocationOwnership);
    }
    void ReleaseEnd(uint64_t base,bool released){
        std::lock_guard<Mutex> held(mutex_);TouchLocked();
        for(auto& a:allocations_)if(a.live&&a.base==base&&a.releasing){
            a.releasing=false;--releasesActive_;
            if(!released){PoisonLocked(AllocationOwnership);return;}
            a.live=false;
            for(size_t i=0;i<entryCount_;++i){auto& e=entries_[i];if((e.target.flags&OwnedPrivate)&&e.target.allocationBase==base&&e.target.allocationGeneration==a.generation){e.state=Retired;e.revision=epoch_;}}
            return;
        }
        PoisonLocked(AllocationOwnership);
    }
    bool Read(Snapshot& out,Entry* entries,size_t capacity){
        std::lock_guard<Mutex> held(mutex_);out={};out.ownerCookie=Cookie();out.epoch=epoch_;
        out.entryCount=static_cast<uint32_t>(entryCount_);out.started=started_;out.finished=finished_;
        out.active=static_cast<uint32_t>(activeCount_+releasesActive_);out.fault=fault_;
        // Constructed before the first wrapped mutation, including a zero-write
        // state. The signed source/role closure must prove there is no bypass.
        out.firstUseObserved=(firstUseObserved_||started_==0)?1u:0u;
        if(capacity<entryCount_||(!entries&&entryCount_))return false;
        for(size_t i=0;i<entryCount_;++i)entries[i]=entries_[i];
        return true;
    }
    bool Watch(uint64_t ownerCookie,uint64_t expectedEpoch,Revoke revoke,void* context,uint64_t& handle){
        std::lock_guard<Mutex> held(mutex_);handle=0;
        // Epoch validation and subscriber registration are one locked action.
        if(!revoke||!context||ownerCookie!=Cookie()||expectedEpoch!=epoch_||fault_||activeCount_||releasesActive_)return false;
        size_t slot=0;while(slot<maxWatchers&&watchers_[slot].serial)++slot;
        if(slot==maxWatchers)return false;
        handle=UniqueIdentity(nextSubscriptionIdentity);
        if(!handle){PoisonLocked(EpochExhausted);RevokeLocked();return false;}
        watchers_[slot]={handle,revoke,context};return true;
    }
    void Unwatch(uint64_t handle){
        std::lock_guard<Mutex> held(mutex_);
        for(auto& watcher:watchers_)if(handle&&watcher.serial==handle){watcher={};return;}
        // A missing/duplicate release is inert: it must not affect gameplay or
        // resurrect any witness. Every real callback executes under this lock,
        // so returning proves that this subscription has no inflight callback.
    }
private:
    struct Active{uint64_t serial=0;uint32_t entry=maxEntries;};
    struct Watcher{uint64_t serial=0;Revoke revoke=nullptr;void* context=nullptr;};
    struct AllocationState{uint64_t base=0,size=0,generation=0;bool live=false,releasing=false;};
    uint64_t Cookie()const{return ownerIdentity_;}
    static void Count(uint64_t& value){if(value!=std::numeric_limits<uint64_t>::max())++value;}
    void RevokeLocked(){for(const auto& watcher:watchers_)if(watcher.serial){
        try{watcher.revoke(watcher.context);}catch(...){PoisonLocked(ExplicitUnknown);}
    }}
    void TouchLocked(){RevokeLocked();if(epoch_==std::numeric_limits<uint64_t>::max())PoisonLocked(EpochExhausted);else ++epoch_;}
    void PoisonLocked(uint32_t reason){if(!fault_)fault_=reason;}
    bool OwnedLocked(const Target& t)const{
        for(const auto& a:allocations_)if(a.live&&!a.releasing&&a.base==t.allocationBase&&a.size==t.allocationSize&&a.generation==t.allocationGeneration&&BoundedRange(t.address,t.width,a.base,a.size))return true;
        return false;
    }
    Mutex mutex_;
    std::array<Entry,maxEntries> entries_{};std::array<Active,maxActiveWrites> active_{};
    std::array<Watcher,maxWatchers> watchers_{};std::array<AllocationState,maxAllocations> allocations_{};
    size_t entryCount_=0,activeCount_=0,releasesActive_=0;
    uint64_t ownerIdentity_=0,epoch_=1,started_=0,finished_=0;
    uint32_t fault_=None;bool firstUseObserved_=false;
};
} // namespace QqtMemoryPatchObserverV2
