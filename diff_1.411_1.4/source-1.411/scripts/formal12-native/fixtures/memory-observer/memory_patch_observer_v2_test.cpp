#include "memory_patch_observer_v2.h"
#include <array>
#include <atomic>
#include <cstdio>
#include <memory>
#include <mutex>
#include <new>
#include <thread>
#include <type_traits>
#include <vector>

namespace O=QqtMemoryPatchObserverV2;
using Journal=O::Observer<>;
static unsigned checks=0,failures=0;
static const std::array<unsigned char,4> desired{{1,2,3,4}};
static void Check(bool value,const char* name){
    ++checks;if(!value){++failures;std::fprintf(stderr,"FAIL %s\n",name);}
}
static O::Target Target(uint64_t offset=0){
    O::Target t;t.address=0x00401000+offset;t.width=4;t.allocationBase=0x00400000;t.allocationSize=0x100000;
    t.imageTimestamp=11;t.imageSize=0x100000;t.flags=O::Measured|O::Image;return t;
}
template<class T> static O::Snapshot Read(T& journal,std::vector<O::Entry>* returned=nullptr){
    std::vector<O::Entry> temporary;
    if(!returned){temporary.resize(O::maxEntries);returned=&temporary;}
    else returned->resize(O::maxEntries);
    O::Snapshot snapshot;Check(journal.Read(snapshot,returned->data(),returned->size()),"read complete bounded journal");return snapshot;
}
struct Witness{
    std::atomic<bool> alive{true};std::atomic<unsigned> calls{0};
    static void Revoke(void* p){auto& w=*static_cast<Witness*>(p);w.alive.store(false,std::memory_order_release);w.calls.fetch_add(1);}
};
static void ThrowingRevoke(void* p){Witness::Revoke(p);throw 7;}
static uint64_t Subscribe(Journal& j,Witness& w){
    const auto s=Read(j);uint64_t handle=0;Check(j.Watch(s.ownerCookie,s.epoch,&Witness::Revoke,&w,handle)&&handle,"register exact stable snapshot watch");return handle;
}
static O::Ticket Write(Journal& j,uint32_t writer=1,uint64_t offset=0){return j.Begin(writer,Target(offset),desired.data(),desired.size());}
struct AuditMutex{
    std::mutex value;
    inline static std::atomic<unsigned> attempts{0};
    void lock(){attempts.fetch_add(1,std::memory_order_release);value.lock();}
    void unlock(){value.unlock();}
};
struct DelayedWitness{
    std::atomic<bool> entered{false},release{false};std::atomic<unsigned> calls{0};
    static void Revoke(void* context){
        auto& x=*static_cast<DelayedWitness*>(context);x.calls.fetch_add(1);x.entered.store(true,std::memory_order_release);
        // Deliberately adversarial TEST callback, only atomic operations. The
        // production callback must just revoke and must never wait or do IO.
        while(!x.release.load(std::memory_order_acquire))std::this_thread::yield();
    }
};
int main(){
    {
        auto j=std::make_unique<Journal>();const auto s=Read(*j);
        Check(s.version==O::abiVersion&&s.bytes==sizeof(O::Snapshot)&&s.entryBytes==sizeof(O::Entry),"bounded ABI shape");
        Check(s.ownerCookie&&s.epoch&&s.entryCount==0&&s.active==0&&s.fault==O::None,"zero-write journal is local state only");
        Witness old;const auto handle=Subscribe(*j,old);auto t=Write(*j);
        Check(!old.alive.load()&&old.calls.load()>0,"Begin synchronously revokes before caller executes any original write");
        auto during=Read(*j);Check(during.active==1&&during.epoch>s.epoch,"active write is visible");
        uint64_t blocked=99;Witness invalid;
        Check(!j->Watch(during.ownerCookie,during.epoch,&Witness::Revoke,&invalid,blocked)&&blocked==0,"in-progress state cannot subscribe as stable");
        j->Finish(t,true,true);std::vector<O::Entry> entries;const auto done=Read(*j,&entries);
        Check(done.active==0&&done.started==1&&done.finished==1&&done.fault==O::None,"verified write completes once");
        Check(entries[0].state==O::Applied&&entries[0].desiredSize==4&&entries[0].desired[3]==4,"only complete intended bytes recorded");
        Check(!old.alive.load(),"Finish never resurrects revoked witness");
        uint64_t rejected=99;Check(!j->Watch(s.ownerCookie,s.epoch,&Witness::Revoke,&invalid,rejected)&&rejected==0,"old epoch cannot register after gap");
        Witness fresh;const auto freshHandle=Subscribe(*j,fresh);Check(fresh.alive.load(),"new independent witness starts live");
        const auto second=Write(*j);Check(!fresh.alive.load()&&!old.alive.load(),"next Begin revokes both subscribed generations");
        j->Finish(second,true,true);j->Unwatch(handle);j->Unwatch(freshHandle);
    }
    {
        auto j=std::make_unique<Journal>();Witness throws,other;auto s=Read(*j);uint64_t h1=0,h2=0;
        Check(j->Watch(s.ownerCookie,s.epoch,&ThrowingRevoke,&throws,h1),"adversarial throwing callback registered");
        Check(j->Watch(s.ownerCookie,s.epoch,&Witness::Revoke,&other,h2),"independent callback registered");
        const auto t=Write(*j);Check(!throws.alive.load()&&!other.alive.load(),"throw does not prevent remaining revocations");
        j->Finish(t,true,true);s=Read(*j);Check(s.fault==O::ExplicitUnknown,"callback exception makes qualification unavailable");
        Witness later;uint64_t h3=0;Check(!j->Watch(s.ownerCookie,s.epoch,&Witness::Revoke,&later,h3),"exception cannot be forgotten by successful write");
        j->Unwatch(h1);j->Unwatch(h2);
    }
    {
        auto j=std::make_unique<Journal>();
        for(unsigned i=0;i<100000;++i){const auto t=Write(*j);j->Finish(t,true,true);}
        std::vector<O::Entry> entries;const auto s=Read(*j,&entries);
        Check(s.entryCount==1&&entries[0].observedWrites==100000,"100000 same-writer range writes use one latest-state entry");
        Check(s.started==100000&&s.finished==100000&&s.active==0&&s.fault==O::None,"repeated complete writes do not exhaust lifetime");
    }
    {
        auto j=std::make_unique<Journal>();std::array<O::Ticket,128> tickets;
        for(size_t i=0;i<tickets.size();++i)tickets[i]=Write(*j,17,i*8);
        auto s=Read(*j);Check(s.active==128&&s.fault==O::None,"actual 128-change batch remains active and bounded");
        for(size_t i=0;i+1<tickets.size();++i)j->Finish(tickets[i],true,true);
        s=Read(*j);Witness w;uint64_t h=0;Check(s.active==1&&!j->Watch(s.ownerCookie,s.epoch,&Witness::Revoke,&w,h),"partly completed batch cannot issue witness");
        j->Finish(tickets.back(),true,true);s=Read(*j);Check(s.active==0&&s.fault==O::None&&s.entryCount==128,"whole batch completes without collapsing ranges");
    }
    {
        auto j=std::make_unique<Journal>();std::vector<O::Ticket> active;
        for(size_t i=0;i<O::maxActiveWrites;++i)active.push_back(Write(*j,1,i*8));
        (void)Write(*j,1,O::maxActiveWrites*8);auto s=Read(*j);Check(s.fault==O::Capacity,"active-slot overflow never silently drops observations");
        for(const auto& t:active)j->Finish(t,true,true);
        s=Read(*j);Check(s.fault==O::Capacity&&s.active==0,"draining active set does not clear capacity failure");
    }
    {
        auto j=std::make_unique<Journal>();
        for(size_t i=0;i<O::maxEntries;++i){const auto t=Write(*j,1,i*8);j->Finish(t,true,true);}
        auto s=Read(*j);Check(s.entryCount==O::maxEntries&&s.fault==O::None,"full distinct range journal fits exactly");
        (void)Write(*j,1,O::maxEntries*8);s=Read(*j);Check(s.entryCount==O::maxEntries&&s.fault==O::Capacity,"entry overflow is sticky unavailable");
    }
    {
        auto j=std::make_unique<Journal>();const auto a=Write(*j);const auto b=Write(*j,2,1);
        Check(Read(*j).fault==O::IncompleteWrite,"simultaneous overlapping writers cannot certify stable bytes");
        j->Finish(a,true,true);j->Finish(b,true,true);Check(Read(*j).fault==O::IncompleteWrite,"successful finish cannot erase overlap uncertainty");
    }
    for(unsigned choice=0;choice<5;++choice){
        auto j=std::make_unique<Journal>();Witness w;const auto h=Subscribe(*j,w);
        if(choice==0){j->Unknown();Check(Read(*j).fault==O::ExplicitUnknown,"explicit unknown writer path");}
        else if(choice==1){const auto t=Write(*j);j->Finish(t,false,true);Check(Read(*j).fault==O::UnrestoredProtection,"failed restoration stays unqualified");}
        else if(choice==2){const auto t=Write(*j);j->Finish(t,true,false);Check(Read(*j).fault==O::IncompleteWrite,"postcondition mismatch stays unqualified");}
        else if(choice==3){(void)j->Begin(0,Target(),desired.data(),desired.size());Check(Read(*j).fault==O::BadTarget,"zero writer unknown");}
        else{auto target=Target();target.width=O::maxWriteBytes+1;(void)j->Begin(1,target,desired.data(),desired.size());Check(Read(*j).fault==O::BadTarget,"bad width or desired length rejected");}
        Check(!w.alive.load(),"unknown or failed write revokes subscribed token");
        const auto t=Write(*j,1,32);j->Finish(t,true,true);const auto s=Read(*j);Witness fresh;uint64_t h2=0;
        Check(s.fault!=O::None&&!j->Watch(s.ownerCookie,s.epoch,&Witness::Revoke,&fresh,h2),"later success cannot clear sticky failure");j->Unwatch(h);
    }
    {
        auto j=std::make_unique<Journal>();Witness w;const auto h=Subscribe(*j,w);
        j->Allocation(0x30000000,64,true);Check(!w.alive.load(),"allocation event also invalidates old qualification");
        uint64_t base=0,size=0,generation=0;Check(j->Owned(0x30000004,4,base,size,generation)&&base==0x30000000&&size==64&&generation,"explicit own-allocation witness");
        O::Target target;target.address=0x30000004;target.width=4;target.allocationBase=base;target.allocationSize=size;
        target.allocationGeneration=generation;target.flags=O::Measured|O::OwnedPrivate;
        auto t=j->Begin(24,target,desired.data(),desired.size());j->Finish(t,true,true);
        std::vector<O::Entry> entries;auto s=Read(*j,&entries);Check(s.fault==O::None&&entries[0].state==O::Applied,"owned trampoline byte observation");
        Witness releasing;const auto h2=Subscribe(*j,releasing);j->ReleaseBegin(base);
        Check(!releasing.alive.load()&&!j->Owned(target.address,4,base,size,generation)&&Read(*j).active==1,"free begin revokes before original VirtualFree and suspends ownership");
        j->ReleaseEnd(0x30000000,true);s=Read(*j,&entries);
        Check(s.active==0&&s.fault==O::None&&entries[0].state==O::Retired,"successful original free retires prior allocation generation");
        j->Allocation(0x30000000,64,true);uint64_t nextBase=0,nextSize=0,nextGeneration=0;
        Check(j->Owned(target.address,4,nextBase,nextSize,nextGeneration)&&nextGeneration!=target.allocationGeneration,"same-address allocation gets new generation");
        target.allocationGeneration=nextGeneration;t=j->Begin(24,target,desired.data(),desired.size());j->Finish(t,true,true);
        s=Read(*j,&entries);Check(s.entryCount==1&&entries[0].state==O::Applied&&entries[0].target.allocationGeneration==nextGeneration,"latest same-range generation replaces retired state without learning a baseline");
        j->Unwatch(h);j->Unwatch(h2);
    }
    {
        auto j=std::make_unique<Journal>();j->Allocation(0x30000000,64,true);uint64_t b=0,n=0,g=0;
        Check(j->Owned(0x30000000,4,b,n,g),"private stale-generation fixture");
        O::Target t;t.address=b;t.width=4;t.allocationBase=b;t.allocationSize=n;t.allocationGeneration=g;t.flags=O::Measured|O::OwnedPrivate;
        j->ReleaseBegin(b);j->ReleaseEnd(b,true);j->Allocation(b,64,true);
        (void)j->Begin(24,t,desired.data(),desired.size());Check(Read(*j).fault==O::AllocationOwnership,"retired generation cannot write a reused allocation");
    }
    {
        auto j=std::make_unique<Journal>();j->Allocation(0x30000000,64,true);Witness w;auto h=Subscribe(*j,w);
        j->ReleaseBegin(0x30000000);j->ReleaseEnd(0x30000000,false);
        Check(!w.alive.load()&&Read(*j).fault==O::AllocationOwnership,"failed original free cannot restore qualification");j->Unwatch(h);
    }
    {
        auto j=std::make_unique<Journal>();j->Allocation(0x30000000,64,true);uint64_t b=0,n=0,g=0;(void)j->Owned(0x30000000,4,b,n,g);
        O::Target t;t.address=b;t.width=4;t.allocationBase=b;t.allocationSize=n;t.allocationGeneration=g;t.flags=O::Measured|O::OwnedPrivate;
        const auto ticket=j->Begin(24,t,desired.data(),desired.size());j->ReleaseBegin(b);
        Check(Read(*j).fault==O::AllocationOwnership,"free concurrent with outstanding observed write is unavailable");j->ReleaseEnd(b,true);j->Finish(ticket,true,true);
    }
    {
        auto j=std::make_unique<Journal>();j->Allocation(0x30000000,64,false);Check(Read(*j).fault==O::AllocationOwnership,"private type alone cannot prove ownership");
        auto another=std::make_unique<Journal>();another->Allocation(0x30000000,64,true);another->Allocation(0x30000010,64,true);
        Check(Read(*another).fault==O::AllocationOwnership,"overlapping allocation declarations rejected");
    }
    {
        auto j=std::make_unique<Journal>();std::array<Witness,O::maxWatchers> witnesses;std::array<uint64_t,O::maxWatchers> handles{};
        const auto s=Read(*j);
        for(size_t i=0;i<witnesses.size();++i)Check(j->Watch(s.ownerCookie,s.epoch,&Witness::Revoke,&witnesses[i],handles[i]),"bounded watcher slot");
        Witness extra;uint64_t no=7;Check(!j->Watch(s.ownerCookie,s.epoch,&Witness::Revoke,&extra,no)&&no==0,"watcher capacity rejects new subscription without deleting old");
        const auto ticket=Write(*j);bool all=true;for(auto& w:witnesses)all=all&&!w.alive.load();Check(all,"all existing watchers revoked despite full subscription set");j->Finish(ticket,true,true);
        for(const auto h:handles)j->Unwatch(h);
    }
    {
        auto j=std::make_unique<O::Observer<AuditMutex>>();auto context=std::make_unique<DelayedWitness>();const auto s=Read(*j);uint64_t handle=0;
        Check(j->Watch(s.ownerCookie,s.epoch,&DelayedWitness::Revoke,context.get(),handle),"delayed callback setup");
        O::Ticket ticket;std::thread writer([&]{ticket=j->Begin(1,Target(),desired.data(),desired.size());});
        while(!context->entered.load(std::memory_order_acquire))std::this_thread::yield();
        const unsigned previous=AuditMutex::attempts.load(std::memory_order_acquire);std::atomic<bool> returned{false};
        std::thread unsubscribe([&]{j->Unwatch(handle);returned.store(true,std::memory_order_release);});
        while(AuditMutex::attempts.load(std::memory_order_acquire)==previous)std::this_thread::yield();
        Check(!returned.load(std::memory_order_acquire),"Unwatch cannot return while callback context is in flight");
        context->release.store(true,std::memory_order_release);writer.join();unsubscribe.join();
        Check(returned.load()&&context->calls.load()==1,"Unwatch completes after the sole inflight callback");
        context.reset();j->Finish(ticket,true,true); // valid only if Unwatch guarantees no future callback.
        const auto another=j->Begin(1,Target(8),desired.data(),desired.size());j->Finish(another,true,true);
        Check(Read(*j).fault==O::None,"context may be destroyed after Unwatch before subsequent writes");
    }
    {
        Witness w;auto j=std::make_unique<Journal>();(void)Subscribe(*j,w);j.reset();
        Check(!w.alive.load(),"observer destruction revokes subscribers with retained contexts");
    }
    {
        // The raw old implementation used this-address as its only cookie and
        // reused subscription serials. This tests defensive object-lifetime
        // isolation; retained native-module lifetime is a separate requirement.
        using Storage=std::aligned_storage_t<sizeof(Journal),alignof(Journal)>;
        auto storage=std::make_unique<Storage>();auto* first=::new(static_cast<void*>(storage.get()))Journal();
        const auto oldSnapshot=Read(*first);Witness old;uint64_t oldHandle=0;
        Check(first->Watch(oldSnapshot.ownerCookie,oldSnapshot.epoch,&Witness::Revoke,&old,oldHandle),"old object watcher fixture");
        const auto oldTicket=Write(*first);std::destroy_at(first);
        auto* next=::new(static_cast<void*>(storage.get()))Journal();const auto nextSnapshot=Read(*next);
        Check(oldSnapshot.ownerCookie!=nextSnapshot.ownerCookie,"same-address object lifetime must have a distinct cookie");
        Witness current;uint64_t handle=0;Check(next->Watch(nextSnapshot.ownerCookie,nextSnapshot.epoch,&Witness::Revoke,&current,handle),"new object watcher fixture");
        next->Unwatch(oldHandle);const auto currentTicket=Write(*next);
        Check(!current.alive.load(),"old Unwatch handle cannot remove a new object's subscription");
        next->Finish(oldTicket,true,true);const auto poisoned=Read(*next);
        Check(poisoned.fault==O::BadTicket&&poisoned.active==1,"old Ticket cannot finish new object's current write");
        next->Finish(currentTicket,true,true);next->Unwatch(handle);std::destroy_at(next);
    }
    std::printf("{\"checks\":%u,\"failures\":%u,\"same_range_writes\":100000,\"own_state_and_threads_only\":true,\"actual_Win32_or_game\":false}\n",checks,failures);
    return failures?23:0;
}
