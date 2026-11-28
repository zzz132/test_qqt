#include <cassert>
#include <condition_variable>
#include <iostream>
#include <thread>
#include "memory_window_v2.h"
#include "memory_cold_epoch.h"
using namespace QqtMemoryWindowV2;
namespace Original {
using namespace QqtMemoryWindowV2;
#include "reference_sample_original.inc"
}
static unsigned checks=0;
static std::atomic<unsigned> wakeCalls{0};
static void Wake(){++wakeCalls;}
static void Check(bool value){++checks;if(!value){std::cerr<<"failed check "<<checks<<'\n';std::abort();}}
struct Fixture {
    Input before,after;unsigned providerCalls=0,reads=0;int unread=-1,changed=-1;
    std::shared_ptr<std::atomic<bool>> module=std::make_shared<std::atomic<bool>>(true),patch=std::make_shared<std::atomic<bool>>(true);
};
static std::string TestDigest(const std::string&,void*){return std::string(64,'b');}
static bool TestVerify(const std::string&,const std::array<unsigned char,64>&,void*){return true;}
static Fixture Base(){
    Fixture f;Catalog catalog;
    catalog.manifest=manifestSHA256;catalog.profile=profileSHA256;catalog.source=sourceCommit;
    catalog.patchMatrix=legalWriteMatrixSHA256;catalog.patchCatalog=std::string(64,'a');
    catalog.components={{1,1423136074u,14041088u,"dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"},
        {2,1380785114u,528384u,"bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272"},
        {3,1,4096,std::string(64,'c')}};
    auto& b=f.before;b.context={1,2,3,4,5,true,false,true};
    auto& m=b.measurement;m.modules={{{0x400000,7,true},{0x2000000,7,true}}};m.components=catalog.components;
    m.patchCatalogSHA256=catalog.patchCatalog;m.patchGeneration=8;m.monotonicNow=1000;
    m.moduleLifetimeAlive=f.module;m.patchLifetimeAlive=f.patch;
    m.componentInventoryComplete=m.moduleLifetimesProved=m.patchRegistryStable=true;
    b.qualification=QualificationToken::Verify(catalog,{},m,&TestDigest,&TestVerify,nullptr);f.after=b;return f;
}
static Input Provide(void* context){auto& f=*static_cast<Fixture*>(context);return f.providerCalls++?f.after:f.before;}
static bool Read(uintptr_t address,void* output,size_t size,size_t& count,void* context){
    auto& f=*static_cast<Fixture*>(context);const unsigned call=f.reads++;const auto& w=windows[call%windowCount];
    Check(address==f.before.measurement.modules[w.module-1].base+w.rva&&size==w.width);
    count=size;if(int(call%windowCount)==f.unread){count=size-1;return false;}
    std::memcpy(output,expected.data()+w.offset,size);
    if(call>=windowCount&&int(call%windowCount)==f.changed)static_cast<unsigned char*>(output)[0]^=1;
    return true;
}
static bool Equal(const Snapshot& a,const Snapshot& b){return a.before==b.before&&a.after==b.after&&a.status==b.status&&a.sealed==b.sealed&&
    a.readable==b.readable&&a.mask==b.mask&&a.values==b.values&&a.qualificationSHA256==b.qualificationSHA256&&!a.pending&&!b.pending;}
static void Differential(){
    // Reference is the unedited original Sample body (name only changed),
    // extracted from d9... composition's e141... window header.
    for(unsigned variant=0;variant<26;++variant)for(int bad=-1;bad<17;++bad){
        auto f=Base();
        switch(variant){
        case 1:f.before.context.leaseValid=false;break;
        case 2:f.after.context.stage++;break;
        case 3:f.before.measurement.modules[1].verified=false;break;
        case 4:f.before.qualification={};break;
        case 5:f.after.measurement.modules[1].generation++;break;
        case 6:f.after.measurement.patchGeneration++;break;
        case 7:f.after.measurement.patchRegistryStable=false;break;
        case 8:f.after.measurement.components[2].timestamp++;break;
        case 9:f.after.measurement.patchCatalogSHA256[0]='d';break;
        case 10:f.after.measurement.componentInventoryComplete=false;break;
        case 11:f.after.qualification={};break;
        case 12:f.after.measurement.moduleLifetimesProved=false;break;
        case 13:f.after.measurement.monotonicNow=31000;break;
        case 14:f.after.measurement.monotonicNow=31001;break;
        case 15:f.after.measurement.monotonicNow=999;break;
        case 16:f.after.measurement.monotonicNow=UINT64_MAX;break;
        case 17:f.module->store(false);break;
        case 18:f.patch->store(false);break;
        case 19:f.after.context.online=false;break;
        case 20:f.before.measurement.modules[0].base=0x500000;break;
        case 21:f.after.measurement.monotonicNow=0;break;
        case 22:f.after.measurement.monotonicNow=1000;break;
        case 23:f.before.context.generation=0;break;
        case 24:f.after.context.offlineReplay=true;break;
        case 25:f.after.context.room++;break;
        }
        f.unread=(variant&1)?bad:-1;f.changed=(variant&1)?-1:bad;
        auto old=f,immediate=f,staged=f;
        const auto reference=Original::OriginalSample(&Provide,&Read,&old);
        const auto current=Sample(&Provide,&Read,&immediate);
        const auto prepared=BeginSample(staged.before,&Read,&staged);
        const auto deferred=Live(staged.before.context)?FinishSample(prepared,staged.after):prepared.sample;
        Check(Equal(reference,current));Check(Equal(reference,deferred));
        Check(old.reads==immediate.reads&&old.reads==staged.reads);Check(old.providerCalls==immediate.providerCalls);
    }
    Snapshot pending;pending.pending=true;pending.sealed=true;pending.before=pending.after=Base().before.context;
    Check(!Canonical(pending));
}
static void Revocation(){
    auto epoch=std::make_shared<QqtMemoryCold::Epoch>();
    std::array<std::shared_ptr<std::atomic<bool>>,65> witnesses;
    for(unsigned i=0;i<64;++i){witnesses[i]=std::make_shared<std::atomic<bool>>(true);Check(epoch->Attach(witnesses[i]));}
    witnesses[64]=std::make_shared<std::atomic<bool>>(true);Check(!epoch->Attach(witnesses[64]));Check(!witnesses[64]->load());
    epoch->Cancel();Check(!epoch->Live());for(unsigned i=0;i<64;++i)Check(!witnesses[i]->load());
    auto late=std::make_shared<std::atomic<bool>>(true);Check(!epoch->Attach(late));Check(!late->load());
    std::mutex mutex;std::condition_variable cv;bool entered=false,release=false;
    auto blocked=std::make_shared<QqtMemoryCold::Epoch>();auto alive=std::make_shared<std::atomic<bool>>(true);
    std::thread worker([&]{
        {std::lock_guard<std::mutex> held(mutex);entered=true;}cv.notify_all();
        {std::unique_lock<std::mutex> held(mutex);cv.wait(held,[&]{return release;});}
        Check(!blocked->Attach(alive));
    });
    {std::unique_lock<std::mutex> held(mutex);cv.wait(held,[&]{return entered;});}
    blocked->Cancel();Check(!blocked->Live()); // returns before IO release
    {std::lock_guard<std::mutex> held(mutex);Check(!release);release=true;}cv.notify_all();worker.join();Check(!alive->load());
    for(unsigned n=0;n<200;++n){auto e=std::make_shared<QqtMemoryCold::Epoch>();auto w=std::make_shared<std::atomic<bool>>(true);
        std::thread a([&]{e->Attach(w);});std::thread b([&]{e->Cancel();});a.join();b.join();Check(!e->Live()&&!w->load());}
    struct Request{std::shared_ptr<QqtMemoryCold::Epoch> epoch;};
    std::weak_ptr<Request> none;Check(QqtMemoryCold::Retired(none));
    for(unsigned n=0;n<200;++n){
        auto request=std::make_shared<Request>();request->epoch=std::make_shared<QqtMemoryCold::Epoch>(&Wake);
        std::weak_ptr<Request> weak=request;Check(!QqtMemoryCold::Retired(weak));
        request->epoch->Cancel();Check(QqtMemoryCold::Retired(weak));Check(wakeCalls.load()==n+1);
        request.reset();Check(QqtMemoryCold::Retired(weak));
    }
}
int main(){Differential();Revocation();std::cout<<"checks="<<checks<<" failures=0\n";}
