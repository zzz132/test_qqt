// Root-only actual cross-DLL broker fixture. No original game image is loaded.
// Deliberately enters at ProcessPatchLease with two explicitly synthetic
// protected-module measurements and three actual owned PE measurements.
#if !defined(_WIN32) || (!defined(_M_IX86) && !defined(__i386__))
#error This fixture requires actual Windows x86.
#endif
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <bcrypt.h>
#include <array>
#include <atomic>
#include <cstdint>
#include <cstdio>
#include <memory>
#include <string>
#include <vector>
#include "memory_patch_registry_runtime_v2.h"

namespace {
namespace V2=QqtMemoryWindowV2;
namespace Native=QqtMemoryPatchObservationV2;
namespace Observer=QqtMemoryPatchObserverV2;
namespace Registry=QqtMemoryPatchRegistryV2;
unsigned checks=0,failures=0;
void Check(bool value,const char* label){
    ++checks;if(!value){++failures;std::fprintf(stderr,"FAIL %s\n",label);}
}
int Result(){
    std::printf("{\"checks\":%u,\"failures\":%u,\"actual_cross_DLL_ABI_and_runtime_with_synthetic_protected_module_measurement\":true,\"game_executed\":false,\"signed_catalog_or_full_process_inventory_proved\":false}\n",checks,failures);
    return failures?23:0;
}
FARPROC Entry(HMODULE module,const char* name){
    auto address=GetProcAddress(module,name);
    if(!address){const std::string decorated=std::string("_")+name;address=GetProcAddress(module,decorated.c_str());}
    return address;
}
struct SyntheticRanges {
    void* client=nullptr;void* section=nullptr;
    bool Reserve(){
        // Never commit, read or execute these protected-range stand-ins. Their
        // public expected PE metadata below is a fixture label, not measured
        // file identity. Only the real observer DLLs have writer policies.
        client=VirtualAlloc(reinterpret_cast<void*>(uintptr_t(0x00400000)),0x00d64000,MEM_RESERVE,PAGE_NOACCESS);
        if(client!=reinterpret_cast<void*>(uintptr_t(0x00400000)))return false;
        section=VirtualAlloc(nullptr,0x00081000,MEM_RESERVE,PAGE_NOACCESS);
        return section!=nullptr;
    }
    ~SyntheticRanges(){
        if(section)VirtualFree(section,0,MEM_RELEASE);
        if(client)VirtualFree(client,0,MEM_RELEASE);
    }
};
struct FixtureImage {
    HMODULE module=nullptr;
    int(__cdecl* allocate)()=nullptr;
    int(__cdecl* begin)(unsigned)=nullptr;
    int(__cdecl* finish)()=nullptr;
    int(__cdecl* readByte)()=nullptr;
    int(__cdecl* unknown)(unsigned)=nullptr;
    int(__cdecl* release)()=nullptr;
    const Observer::Api*(__cdecl* getApi)()=nullptr;
    bool Bind(const wchar_t* path){
        module=LoadLibraryW(path);if(!module)return false;
        allocate=reinterpret_cast<decltype(allocate)>(Entry(module,"S03FixtureAllocate"));
        begin=reinterpret_cast<decltype(begin)>(Entry(module,"S03FixtureBegin"));
        finish=reinterpret_cast<decltype(finish)>(Entry(module,"S03FixtureFinish"));
        readByte=reinterpret_cast<decltype(readByte)>(Entry(module,"S03FixtureReadByte"));
        unknown=reinterpret_cast<decltype(unknown)>(Entry(module,"S03FixtureWriteUnknown"));
        release=reinterpret_cast<decltype(release)>(Entry(module,"S03FixtureRelease"));
        getApi=reinterpret_cast<decltype(getApi)>(Entry(module,"QQT_MemoryPatchObserverV2"));
        return allocate&&begin&&finish&&readByte&&unknown&&release&&getApi;
    }
    // All ProcessPatchLease objects are declared after these handles and hence
    // are destroyed first on every return. No callback can outlive its DLL.
    ~FixtureImage(){if(module){if(finish)(void)finish();if(release)(void)release();FreeLibrary(module);}}
};
std::string OwnImageHash(HMODULE module){
    std::array<wchar_t,32768> path{};
    const DWORD count=GetModuleFileNameW(module,path.data(),DWORD(path.size()));
    if(!count||count>=path.size())return {};
    HANDLE file=CreateFileW(path.data(),GENERIC_READ,FILE_SHARE_READ,nullptr,OPEN_EXISTING,FILE_FLAG_OPEN_REPARSE_POINT,nullptr);
    if(file==INVALID_HANDLE_VALUE)return {};
    BY_HANDLE_FILE_INFORMATION facts{};
    if(!GetFileInformationByHandle(file,&facts)||facts.nNumberOfLinks!=1||facts.nFileSizeHigh||
       !facts.nFileSizeLow||facts.nFileSizeLow>32u*1024u*1024u||
       (facts.dwFileAttributes&(FILE_ATTRIBUTE_DIRECTORY|FILE_ATTRIBUTE_REPARSE_POINT))){CloseHandle(file);return {};}
    BCRYPT_ALG_HANDLE algorithm=nullptr;BCRYPT_HASH_HANDLE hash=nullptr;
    DWORD objectSize=0,returned=0;std::vector<unsigned char> object;
    std::array<unsigned char,32768> block{};std::array<unsigned char,32> digest{};
    bool ok=BCryptOpenAlgorithmProvider(&algorithm,BCRYPT_SHA256_ALGORITHM,nullptr,0)>=0&&
        BCryptGetProperty(algorithm,BCRYPT_OBJECT_LENGTH,reinterpret_cast<PUCHAR>(&objectSize),sizeof(objectSize),&returned,0)>=0&&
        returned==sizeof(objectSize)&&objectSize>0;
    if(ok){object.resize(objectSize);ok=BCryptCreateHash(algorithm,&hash,object.data(),objectSize,nullptr,0,0)>=0;}
    uint64_t total=0;
    while(ok){
        DWORD read=0;
        if(!ReadFile(file,block.data(),DWORD(block.size()),&read,nullptr)){ok=false;break;}
        if(!read)break;
        total+=read;
        if(total>facts.nFileSizeLow||BCryptHashData(hash,block.data(),read,0)<0){ok=false;break;}
    }
    ok=ok&&total==facts.nFileSizeLow&&BCryptFinishHash(hash,digest.data(),DWORD(digest.size()),0)>=0;
    if(hash)BCryptDestroyHash(hash);
    if(algorithm)BCryptCloseAlgorithmProvider(algorithm,0);
    CloseHandle(file);if(!ok)return {};
    constexpr char hex[]="0123456789abcdef";std::string text;text.reserve(64);
    for(auto byte:digest){text+=hex[byte>>4];text+=hex[byte&15];}
    return text;
}
bool Measure(uint32_t id,HMODULE module,V2::Catalog& catalog,std::vector<V2::RetainedPatchModule>& modules){
    uint32_t timestamp=0,size=0;
    if(!Native::ImageFacts(module,timestamp,size))return false;
    const std::string hash=OwnImageHash(module);
    if(!V2::LowerHex(hash,64)||hash==V2::zeroDigest)return false;
    catalog.components.push_back({id,timestamp,size,hash});
    modules.push_back({id,timestamp,size,module,hash});return true;
}
bool Live(const std::unique_ptr<V2::ProcessPatchLease>& lease){return lease&&lease->Alive();}
std::weak_ptr<std::atomic<bool>> Witness(const std::unique_ptr<V2::ProcessPatchLease>& lease){
    V2::QualificationMeasurement measurement;if(lease)lease->Apply(measurement);return measurement.patchLifetimeAlive;
}
bool Signal(const std::weak_ptr<std::atomic<bool>>& weak){const auto value=weak.lock();return value&&value->load(std::memory_order_acquire);}
void Revoke(void* context)noexcept{static_cast<std::atomic<bool>*>(context)->store(false,std::memory_order_release);}
}

int wmain(int argc,wchar_t** argv){
    if(argc!=3){std::fprintf(stderr,"Supply the two exact Root-built owned fixture DLL paths.\n");return 2;}
    SyntheticRanges synthetic;
    const bool reserved=synthetic.Reserve();
    Check(reserved,"required own non-executable protected ranges reserved at exact fixture addresses");
    if(!reserved){std::fprintf(stderr,"PREREQUISITE_FAILED protected-range reservation; error=%lu\n",GetLastError());return Result();}
    FixtureImage a,b;
    const bool boundA=a.Bind(argv[1]),boundB=b.Bind(argv[2]);
    Check(boundA&&boundB&&a.module!=b.module,"two distinct owned DLLs with all actual exports");
    if(!boundA||!boundB||a.module==b.module)return Result();
    Check(a.allocate()!=0&&b.allocate()!=0,"both own non-executable data allocations observed");
    if(a.readByte()<0||b.readByte()<0)return Result();
    V2::Catalog catalog;
    catalog.manifest=V2::manifestSHA256;catalog.profile=V2::profileSHA256;
    catalog.source=V2::sourceCommit;catalog.patchMatrix=V2::legalWriteMatrixSHA256;
    catalog.patchCatalog=std::string(64,'a');
    std::vector<V2::RetainedPatchModule> modules;
    // The only measurement substitutes. These fixed public metadata values
    // label NOACCESS reservations, not loaded Client/Section images or actual
    // file hashes. The outer production module/catalog verifier is not called.
    const std::string syntheticClient="dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68";
    const std::string syntheticSection="bf63b0c613b7da85bbbebddcf80fd7b34f3eb8d72aa74b3f57f028af3d970272";
    catalog.components.push_back({1,1423136074u,0x00d64000,syntheticClient});
    catalog.components.push_back({2,1380785114u,0x00081000,syntheticSection});
    modules.push_back({1,1423136074u,0x00d64000,reinterpret_cast<HMODULE>(synthetic.client),syntheticClient});
    modules.push_back({2,1380785114u,0x00081000,reinterpret_cast<HMODULE>(synthetic.section),syntheticSection});
    const bool measured=Measure(3,GetModuleHandleW(nullptr),catalog,modules)&&
        Measure(4,a.module,catalog,modules)&&Measure(5,b.module,catalog,modules);
    Check(measured,"IDs3to5 actual own PE facts and BCrypt file hashes");if(!measured)return Result();
    V2::PatchRoles roles;
    roles.components={{1,0,std::string(64,'3')},{2,0,std::string(64,'4')},{3,0,std::string(64,'5')},
        {4,2,std::string(64,'1')},{5,2,std::string(64,'2')}};
    Registry::WriterPolicy policyA;policyA.component=4;policyA.writer=701;policyA.kind=Registry::TargetKind::OwnedPrivateAllocation;
    Registry::WriterPolicy policyB;policyB.component=5;policyB.writer=702;policyB.kind=Registry::TargetKind::OwnedPrivateAllocation;
    roles.writers={policyA,policyB};
    const auto roleBytes=V2::CanonicalPatchRoles(roles,catalog);
    catalog.patchCatalog=V2::PatchRoleSHA256(roleBytes);
    V2::PatchRoles parsed;
    Check(!roleBytes.empty()&&V2::ParsePatchRoles(roleBytes,catalog,parsed),"canonical synthetic roles round trip");
    uint64_t serial=1;
    auto acquire=[&](){return V2::ProcessPatchLease::Acquire(catalog,roles,modules,serial++);};
    auto first=acquire();const auto firstWitness=Witness(first);
    Check(Live(first)&&Signal(firstWitness),"two observers aggregated and watched before any store");
    Check(a.begin(17)!=0,"real first DLL Begin");
    Check(a.readByte()==0,"Begin precedes the real data store");
    Check(!Live(first)&&!Signal(firstWitness),"first DLL synchronously revokes aggregate witness");
    Check(!acquire(),"inflight native writer cannot issue aggregate witness");
    Check(a.finish()!=0&&a.readByte()==17,"first real protection/store/restore completes");
    Check(!Live(first)&&!Signal(firstWitness),"finished write never resurrects prior witness");
    auto second=acquire();const auto secondWitness=Witness(second);
    Check(Live(second)&&Signal(secondWitness),"new lease independently replays actual first data bytes");
    Check(b.begin(34)!=0&&b.readByte()==0,"second DLL Begin precedes its store");
    Check(!Live(second)&&!Signal(secondWitness),"second DLL also revokes the same aggregate");
    Check(b.finish()!=0&&b.readByte()==34,"second real data store completes");
    auto third=acquire();auto fourth=acquire();
    Check(Live(third)&&Live(fourth),"two independent live aggregate subscriptions");
    Check(a.begin(51)!=0,"known writer repeat begins");
    Check(!Live(third)&&!Live(fourth),"one Begin revokes both independent aggregates");
    Check(a.finish()!=0&&a.readByte()==51,"known writer repeat completes");
    auto badRoles=roles;badRoles.components[3].reviewSHA256=std::string(64,'f');
    Check(!V2::ProcessPatchLease::Acquire(catalog,badRoles,modules,serial++),"export coverage mismatch rejected");
    badRoles=roles;badRoles.writers[0].writer=799;
    Check(!V2::ProcessPatchLease::Acquire(catalog,badRoles,modules,serial++),"exact API writer set mismatch rejected");
    badRoles=roles;badRoles.components[0].reviewSHA256=V2::zeroDigest;
    Check(!V2::ProcessPatchLease::Acquire(catalog,badRoles,modules,serial++),"unreviewed passive role rejected");
    auto badModules=modules;badModules[3].fileSHA256=std::string(64,'f');
    Check(!V2::ProcessPatchLease::Acquire(catalog,roles,badModules,serial++),"component hash mismatch rejected");
    badModules=modules;badModules.pop_back();
    Check(!V2::ProcessPatchLease::Acquire(catalog,roles,badModules,serial++),"missing required component rejected");
    first.reset();second.reset();third.reset();fourth.reset();
    Check(firstWitness.expired()&&secondWitness.expired(),"aggregate destruction releases retired witnesses");
    // The full local subscription capacity is available only if every aggregate
    // destructor actually called cross-DLL Unwatch, including failed builds.
    const Observer::Api* api=a.getApi();Observer::Snapshot snapshot{};
    std::vector<Observer::Entry> entries(Observer::maxEntries);
    Check(api&&api->snapshot(&snapshot,entries.data(),uint32_t(entries.size()))!=0,"actual API snapshot before subscription cleanup proof");
    if(!api)return Result();
    const Observer::Api* apiB=b.getApi();Observer::Snapshot snapshotB{};
    Check(apiB&&apiB->snapshot(&snapshotB,entries.data(),uint32_t(entries.size()))!=0,"second actual API snapshot before partial Watch failure");
    if(!apiB)return Result();
    std::array<std::atomic<bool>,Observer::maxWatchers> heldSignals{};
    std::array<uint64_t,Observer::maxWatchers> heldHandles{};
    bool filledB=true;
    for(size_t i=0;i<heldHandles.size();++i){
        heldSignals[i].store(true);
        filledB=apiB->watch(snapshotB.ownerCookie,snapshotB.epoch,&Revoke,&heldSignals[i],&heldHandles[i])!=0&&filledB;
    }
    Check(filledB,"second DLL watcher capacity filled by own temporary subscriptions");
    Check(!acquire(),"second DLL Watch failure rejects partially subscribed aggregate");
    for(const auto handle:heldHandles)apiB->unwatch(handle);
    std::array<std::atomic<bool>,Observer::maxWatchers> signals{};
    std::array<uint64_t,Observer::maxWatchers> handles{};
    bool subscribed=true;
    for(size_t i=0;i<handles.size();++i){signals[i].store(true);subscribed=api->watch(snapshot.ownerCookie,snapshot.epoch,&Revoke,&signals[i],&handles[i])!=0&&subscribed;}
    Check(subscribed,"all bounded watcher slots available after aggregate destruction");
    std::atomic<bool> extra{true};uint64_t extraHandle=0;
    Check(api->watch(snapshot.ownerCookie,snapshot.epoch,&Revoke,&extra,&extraHandle)==0&&!extraHandle,"one beyond capacity refused without replacement");
    for(const auto handle:handles)api->unwatch(handle);
    if(extraHandle)api->unwatch(extraHandle);
    auto beforeFree=acquire();const auto beforeFreeWitness=Witness(beforeFree);
    Check(Live(beforeFree),"aggregate valid immediately before native free");
    Check(a.release()!=0&&b.release()!=0,"actual owned native releases succeed");
    Check(!Live(beforeFree)&&!Signal(beforeFreeWitness),"ReleaseBegin revokes before owned storage retirement");
    beforeFree.reset();
    auto retired=acquire();Check(Live(retired),"known canonical retired writers accepted without reading freed addresses");
    retired.reset();
    Check(a.allocate()!=0,"new owned allocation generation");
    Check(a.unknown(68)!=0&&a.readByte()==68,"undeclared writer changes only own fixture data");
    Check(!acquire(),"undeclared live writer cannot qualify");
    Check(a.release()!=0,"undeclared writer allocation is actually freed");
    Check(!acquire(),"free does not erase undeclared retired writer history");
    return Result();
}
