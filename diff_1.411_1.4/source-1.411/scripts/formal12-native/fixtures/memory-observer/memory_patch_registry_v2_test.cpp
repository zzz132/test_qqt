#include "memory_patch_registry_v2.h"
#include "memory_window_v2.h"
#include <array>
#include <atomic>
#include <cstdlib>
#include <iostream>
#include <new>
#include <string>
#include <thread>

namespace R=QqtMemoryPatchRegistryV2;
static unsigned checks=0;
static void Check(bool ok,const char* name){
    ++checks;if(!ok){std::cerr<<"FAIL "<<name<<"\n";std::exit(1);}
}
static R::Digest Digest(char c){R::Digest out{};const auto value=std::string(64,c);Check(R::ReadDigest(value.c_str(),out),"fixture digest");return out;}
static R::CatalogDefinition Catalog(){
    R::CatalogDefinition d;d.catalogSHA256=Digest('a');d.ownerGeneration=19;
    d.componentCount=2;d.components[0]={3,Digest('b'),Digest('c')};d.components[1]={4,Digest('d'),Digest('e')};
    d.writerCount=5;
    d.writers[0]={3,1,1,R::TargetKind::ImageRange,0x1000,16};
    d.writers[1]={3,2,1,R::TargetKind::NonExecutableImage,0,0};
    d.writers[2]={3,3,0,R::TargetKind::OwnedPrivateAllocation,0,0};
    d.writers[3]={4,4,2,R::TargetKind::ImageRange,0x1200,8};
    d.writers[4]={3,5,2,R::TargetKind::NonExecutableImage,0,0};
    return d;
}
static void Setup(R::Registry& r,bool second=true,const R::CatalogDefinition* declared=nullptr){
    const auto d=declared?*declared:Catalog();Check(r.Configure(d),"configure");
    Check(r.RegisterComponent({3,33,d.components[0].imageSHA256,d.components[0].writerCoverageSHA256,true}),"register sampler");
    if(second)Check(r.RegisterComponent({4,44,d.components[1].imageSHA256,d.components[1].writerCoverageSHA256,true}),"register second writer domain");
    Check(r.BindModule({1,0x00400000,0x00d64000,11,true}),"bind exact client");
    Check(r.BindModule({2,0x20000000,0x00081000,22,true}),"bind exact section");
}
static R::WriteRequest Request(){
    return {3,1,1,33,11,0x00400000,0x00401000,4,0x00400000,0x00d64000,false,false};
}
static R::WriteOutcome Applied(){return {R::Result::Applied,true,true};}
static void PoisonedBy(R::WriteRequest request,R::Failure expected,const char* label){
    R::Registry r;Setup(r);const auto old=r.Capture();const auto ticket=r.Begin(request);
    Check(!R::SnapshotAlive(old),"invalid request revokes before caller writes");
    Check(!r.Finish(ticket,Applied()),"invalid request cannot become qualified after successful original write");
    Check(r.Inspect().failure==expected,label);Check(!r.Capture().stable,"invalid request stays unavailable");
}
int main(){
    // The newly copied exclusion table must match the previously sealed v2
    // contract, including point 11's opcode and all three complete TAB gates.
    Check(R::protectedWindows.size()==QqtMemoryWindowV2::windows.size(),"17 exact protected windows");
    unsigned bytes=0;
    for(size_t i=0;i<R::protectedWindows.size();++i){const auto& a=R::protectedWindows[i];const auto& b=QqtMemoryWindowV2::windows[i];
        Check(a.module==b.module&&a.rva==b.rva&&a.width==b.width,"oracle exclusion tuple");bytes+=a.width;}
    Check(bytes==58,"all 58 immutable bytes protected");
    {
        R::Registry r;Check(!r.Capture().stable,"default unknown catalog");
        const auto t=r.Begin(Request());Check(!t.tracked,"unconfigured writer is not learned");
        Check(r.Inspect().poisoned&&!r.Configure(Catalog()),"late catalog cannot erase early write");
    }
    {
        R::Registry r;Setup(r,false);Check(!r.Capture().stable,"missing cross-DLL component stays unknown");
        const auto d=Catalog();Check(r.RegisterComponent({4,44,d.components[1].imageSHA256,d.components[1].writerCoverageSHA256,true}),"late registration only before that component writes");
        Check(r.Capture().stable,"complete exact declarations qualify inert fixture only");
    }
    {
        R::Registry r;Setup(r);const auto before=r.Capture();Check(r.Validate(before),"stable initial snapshot");
        const auto held=before.lifetimeAlive.lock();Check(held&&held->load(),"held old witness initially live");
        const auto t=r.Begin(Request());Check(t.tracked,"known write tracked");
        Check(!R::SnapshotAlive(before)&&!held->load(),"Begin revokes copied and retained old witness immediately");
        Check(!r.Capture().stable&&!r.Validate(before),"in-progress write is not sampled");
        Check(r.Finish(t,Applied()),"verified applied write completes");
        const auto after=r.Capture();Check(after.epoch>before.epoch&&r.Validate(after),"new epoch is stable after finish");
        Check(!R::SnapshotAlive(before)&&after.lifetimeAlive.lock()!=held,"finish never revives old witness");
        Check(!r.Finish(t,Applied())&&!r.Validate(after),"duplicate finish rejected and revokes current snapshot");
    }
    for(const auto outcome:{R::WriteOutcome{R::Result::Unchanged,true,true},R::WriteOutcome{R::Result::RolledBack,true,true}}){
        R::Registry r;Setup(r);const auto old=r.Capture();auto t=r.Begin(Request());
        Check(r.Finish(t,outcome)&&r.Capture().stable,"verified no-write or rollback can yield fresh stable epoch");
        Check(!R::SnapshotAlive(old),"rollback also cannot revive old token");
    }
    for(const auto outcome:{R::WriteOutcome{R::Result::Applied,false,true},R::WriteOutcome{R::Result::RolledBack,false,true},
            R::WriteOutcome{R::Result::RolledBack,true,false},R::WriteOutcome{R::Result::Unchanged,true,false},R::WriteOutcome{R::Result::Uncertain,true,true}}){
        R::Registry r;Setup(r);auto t=r.Begin(Request());Check(!r.Finish(t,outcome),"ambiguous or protection-failed write rejected");
        Check(!r.Capture().stable,"post-failure cannot issue token");
        t=r.Begin(Request());(void)r.Finish(t,Applied());Check(!r.Capture().stable,"later successful write cannot hide earlier failure");
    }
    {
        auto request=Request();request.writer=999;PoisonedBy(request,R::Failure::UnknownWriter,"unknown writer");
        request=Request();request.component=9;PoisonedBy(request,R::Failure::UnknownComponent,"unknown component");
        request=Request();request.componentGeneration=34;PoisonedBy(request,R::Failure::GenerationMismatch,"component generation changed");
        request=Request();request.moduleGeneration=12;PoisonedBy(request,R::Failure::GenerationMismatch,"module generation changed");
        request=Request();request.moduleBase+=0x10000;PoisonedBy(request,R::Failure::GenerationMismatch,"module base changed");
        request=Request();request.allocationBase+=0x100;PoisonedBy(request,R::Failure::RangeUnproved,"dynamic alias not module allocation");
        request=Request();request.width=0;PoisonedBy(request,R::Failure::RangeUnproved,"empty range");
        request=Request();request.address=0xfffffff0ULL;request.width=32;request.allocationBase=0xfffffff0ULL;request.allocationSize=32;
        PoisonedBy(request,R::Failure::RangeUnproved,"x86 overflow");
        request=Request();request.address+=15;request.width=2;PoisonedBy(request,R::Failure::RangeUnproved,"spans approved range boundary");
    }
    {
        R::Registry r;Setup(r);auto request=Request();request.writer=2;request.address=0x00400000+0x3a0000;request.regionNonExecutable=true;
        auto t=r.Begin(request);Check(r.Finish(t,Applied())&&r.Capture().stable,"proven nonexec own-image dynamic slot");
        request.regionNonExecutable=false;PoisonedBy(request,R::Failure::RangeUnproved,"dynamic target cannot infer nonexec");
    }
    {
        auto d=Catalog();d.writerCount=8;
        d.writers[5]={3,1,1,R::TargetKind::ImageRange,0x8000,8};
        d.writers[6]={3,1,2,R::TargetKind::ImageRange,0x1200,8};
        d.writers[7]={3,1,1,R::TargetKind::NonExecutableImage,0,0};
        R::Registry r;Setup(r,true,&d);auto request=Request();request.address=0x00408000;
        Check(r.Finish(r.Begin(request),Applied()),"one helper supports second exact range");
        request.module=2;request.moduleBase=request.allocationBase=0x20000000;request.moduleGeneration=22;
        request.allocationSize=0x81000;request.address=0x20001200;
        Check(r.Finish(r.Begin(request),Applied()),"one helper supports another reviewed module");
        request=Request();request.address=0x00400000+R::protectedWindows[0].rva;request.width=1;request.regionNonExecutable=true;
        Check(!r.Finish(r.Begin(request),Applied())&&r.Inspect().failure==R::Failure::ProtectedWindowOverlap,"union policy never bypasses protected instruction");
    }
    {
        auto d=Catalog();d.writerCount=6;d.writers[5]={3,6,9,R::TargetKind::ImageRange,0x100,4};
        R::Registry r;Setup(r,true,&d);Check(!r.Capture().stable,"declared writer target missing module binding remains unknown");
        Check(r.BindModule({9,0x28000000,0x10000,99,true})&&r.Capture().stable,"all declared target modules required");
    }
    for(const auto& w:R::protectedWindows){
        auto request=Request();request.writer=w.module==1?2:5;request.module=w.module;
        request.moduleBase=w.module==1?0x00400000:0x20000000;request.moduleGeneration=w.module==1?11:22;
        request.address=request.moduleBase+w.rva;request.width=w.width;request.allocationBase=request.moduleBase;
        request.allocationSize=R::sampledImageSizes[w.module-1];request.regionNonExecutable=true;
        PoisonedBy(request,R::Failure::ProtectedWindowOverlap,"every protected instruction rejects even forged nonexec flag");
    }
    {
        R::Registry r;Setup(r);auto request=Request();request.writer=3;request.module=0;request.moduleGeneration=0;request.moduleBase=0;
        request.address=0x30000000;request.width=10;request.allocationBase=0x30000000;request.allocationSize=0x1000;request.privateAllocationOwned=true;
        auto t=r.Begin(request);Check(r.Finish(t,Applied())&&r.Capture().stable,"declared private trampoline allocation");
        request.privateAllocationOwned=false;PoisonedBy(request,R::Failure::RangeUnproved,"unproved allocation lifetime");
        request.privateAllocationOwned=true;request.address=0x00401000;request.allocationBase=0x00400000;request.allocationSize=0x00d64000;
        PoisonedBy(request,R::Failure::RangeUnproved,"private claim cannot alias sampled module");
    }
    {
        R::Registry r;Setup(r);const auto old=r.Capture();r.RevokeComponent(4,44);
        Check(!R::SnapshotAlive(old)&&!r.Capture().stable,"component unload revokes snapshots");
        const auto d=Catalog();Check(!r.RegisterComponent({4,45,d.components[1].imageSHA256,d.components[1].writerCoverageSHA256,true}),"new generation cannot reset old registry failure");
    }
    {
        R::Registry r;Setup(r);const auto old=r.Capture();Check(!r.BindModule({2,0x21000000,0x81000,23,true}),"different module lifetime rejected");
        Check(!R::SnapshotAlive(old),"rebind invalidates token");
    }
    {
        R::Snapshot old;std::shared_ptr<std::atomic<bool>> retained;
        {R::Registry r;Setup(r);old=r.Capture();retained=old.lifetimeAlive.lock();}
        Check(retained&&!retained->load()&&!R::SnapshotAlive(old),"broker destructor revokes even retained strong witness");
    }
    {
        R::Registry a,b;Setup(a);Setup(b);const auto sa=a.Capture();const auto sb=b.Capture();
        Check(sa.epoch==sb.epoch&&!b.Validate(sa)&&!a.Validate(sb),"same epoch digest owner cannot alias distinct broker snapshot");
        const auto ta=a.Begin(Request());const auto tb=b.Begin(Request());
        Check(ta.serial==tb.serial&&ta.slot==tb.slot,"cross-broker ticket counter collision setup");
        Check(!b.Finish(ta,Applied())&&b.Inspect().activeWrites==1&&!b.Capture().stable,"foreign ticket cannot close outstanding write");
        Check(a.Finish(ta,Applied()),"correct original broker still accepts ticket");
        (void)b.Finish(tb,Applied());
    }
    {
        alignas(R::Registry) std::array<unsigned char,sizeof(R::Registry)> storage{};
        auto* first=new(storage.data()) R::Registry;Setup(*first);auto old=first->Begin(Request());first->~Registry();
        auto* next=new(storage.data()) R::Registry;Setup(*next);auto current=next->Begin(Request());
        Check(old.serial==current.serial&&!next->Finish(old,Applied()),"same-address broker reconstruction rejects stale ticket");
        Check(next->Inspect().activeWrites==1,"stale finish leaves actual write active");
        (void)next->Finish(current,Applied());next->~Registry();
    }
    {
        R::Registry r;Setup(r);std::array<R::Ticket,R::maxActiveWrites> tickets;
        for(auto& t:tickets)t=r.Begin(Request());
        Check(r.Inspect().activeWrites==R::maxActiveWrites,"bounded concurrent write slots");
        Check(!r.Begin(Request()).tracked&&!r.Capture().stable,"slot exhaustion visibly unavailable");
        for(const auto& t:tickets)(void)r.Finish(t,Applied());
        Check(!r.Capture().stable,"overflow cannot be forgotten after drain");
    }
    {
        R::Registry r;Setup(r);const auto old=r.Capture();std::atomic<int> phase{0};std::atomic<bool> finished{false};
        std::thread writer([&]{const auto ticket=r.Begin(Request());phase.store(1,std::memory_order_release);
            while(phase.load(std::memory_order_acquire)!=2)std::this_thread::yield();
            finished.store(r.Finish(ticket,Applied()),std::memory_order_release);});
        while(phase.load(std::memory_order_acquire)!=1)std::this_thread::yield();
        Check(!R::SnapshotAlive(old)&&!r.Capture().stable,"independent reader sees write-in-progress without writer lock held");
        phase.store(2,std::memory_order_release);writer.join();
        Check(finished.load(std::memory_order_acquire)&&r.Capture().stable,"independent writer completes and new reader qualifies");
    }
    {
        R::Registry r;Setup(r);auto a=r.Begin(Request()),b=r.Begin(Request());
        Check(r.Finish(a,Applied())&&!r.Capture().stable,"one writer finish cannot hide second writer");
        Check(r.Finish(b,Applied())&&r.Capture().stable,"all concurrent writers complete");
    }
    {
        auto d=Catalog();d.writers[0].rva=R::protectedWindows[0].rva;d.writers[0].width=R::protectedWindows[0].width;
        R::Registry overlap;Check(!overlap.Configure(d),"catalog cannot authorize protected instruction rewrite");
        d=Catalog();d.writers[1]=d.writers[0];R::Registry duplicate;
        Check(!duplicate.Configure(d),"duplicate writer policy clauses rejected");
        d=Catalog();R::Registry early;Check(early.Configure(d),"early fixture configure");
        Check(!early.RegisterComponent({3,33,d.components[0].imageSHA256,d.components[0].writerCoverageSHA256,false}),"late instrumentation is not a safe baseline");
    }
    uint64_t max=std::numeric_limits<uint64_t>::max();Check(!R::AdvanceEpoch(max)&&max==std::numeric_limits<uint64_t>::max(),"epoch never wraps or reuses zero");
    std::cout<<"{\"checks\":"<<checks<<",\"failures\":0,\"owned_state_only\":true,\"Win32_or_game_executed\":false}\n";
}
