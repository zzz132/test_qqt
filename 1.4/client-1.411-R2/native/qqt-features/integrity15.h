#pragma once
#include "memory_own_directory_io.h"
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <bcrypt.h>
#include <cstring>
#include "integrity15_core.h"
#include "memory_scope_core.h"
#include "memory_window_v1.h"
#include "memory_window_v2.h"

// Forward declarations also support including the native window adapter first.
// Its definitions follow the complete Monitor to avoid a recursive-header trap.
namespace QqtMemoryWindowV1 {
inline bool ReadOwnWindow(uintptr_t,void*,size_t,size_t&,void*);
inline std::string CommandMAC(const std::array<unsigned char,32>&,const std::array<unsigned char,16>&,const std::string&);
inline std::string NoticeMAC(const std::array<unsigned char,32>&,const std::array<unsigned char,16>&,const std::string&);
}

namespace QqtMemoryWindowV2 {
inline bool ReadOwnWindow(uintptr_t,void*,size_t,size_t&,void*);
inline std::string CommandMAC(const std::array<unsigned char,32>&,const std::array<unsigned char,16>&,const std::string&);
inline std::string NoticeMAC(const std::array<unsigned char,32>&,const std::array<unsigned char,16>&,const std::string&);
}

namespace QqtIntegrity15 {
struct ModuleView { uintptr_t base=0; bool verified=false; };
using Reader=bool(*)(uintptr_t,unsigned char&,void*);
inline bool ReadByte(uintptr_t address,unsigned char& value,void*) {
    SIZE_T size=0;
    return ReadProcessMemory(GetCurrentProcess(),reinterpret_cast<void*>(address),&value,1,&size)&&size==1;
}
inline Snapshot SamplePoints(const Context& context,const std::array<ModuleView,2>& modules,Reader reader=&ReadByte,void* argument=nullptr) {
    Snapshot sample;sample.before=sample.after=context;
    sample.knownModules=modules[0].verified&&modules[1].verified;
    if(!sample.knownModules||!reader)return sample;
    for(size_t i=0;i<pointSpecs.size();++i){
        const auto& point=pointSpecs[i];const auto base=modules[point.module-1].base;
        const auto end=uint64_t(base)+moduleSpecs[point.module-1].imageSize;
        if(!base||end>(uint64_t(1)<<32))continue;
        if(reader(base+point.rva,sample.bytes[i],argument))sample.readable|=uint16_t(1u<<i);
    }
    return sample;
}
template<class T> inline bool ReadHeader(uintptr_t address,T& out) {
    SIZE_T size=0;
    return ReadProcessMemory(GetCurrentProcess(),reinterpret_cast<void*>(address),&out,sizeof(out),&size)&&size==sizeof(out);
}
inline bool KnownHeaders(uintptr_t base,const ModuleSpec& expected) {
    IMAGE_DOS_HEADER dos{};IMAGE_NT_HEADERS32 pe{};
    if(!base||uint64_t(base)+expected.imageSize>(uint64_t(1)<<32)||!ReadHeader(base,dos)||dos.e_magic!=IMAGE_DOS_SIGNATURE||
        dos.e_lfanew<LONG(sizeof(dos))||uint32_t(dos.e_lfanew)>expected.imageSize-sizeof(pe)||!ReadHeader(base+dos.e_lfanew,pe))return false;
    return pe.Signature==IMAGE_NT_SIGNATURE&&pe.FileHeader.Machine==IMAGE_FILE_MACHINE_I386&&
        pe.OptionalHeader.Magic==IMAGE_NT_OPTIONAL_HDR32_MAGIC&&pe.FileHeader.TimeDateStamp==expected.timestamp&&pe.OptionalHeader.SizeOfImage==expected.imageSize;
}
class FileHash {
public:
    FileHash()=default;FileHash(const FileHash&)=delete;FileHash& operator=(const FileHash&)=delete;
    ~FileHash(){if(file_!=INVALID_HANDLE_VALUE)CloseHandle(file_);if(hash_)BCryptDestroyHash(hash_);if(algorithm_)BCryptCloseAlgorithmProvider(algorithm_,0);}
    std::string Compute(const wchar_t* path){
        if(!path||!QqtOwnDirectoryIO::ContainsFile(path)||BCryptOpenAlgorithmProvider(&algorithm_,BCRYPT_SHA256_ALGORITHM,nullptr,0)<0)return {};
        DWORD size=0,written=0;
        if(BCryptGetProperty(algorithm_,BCRYPT_OBJECT_LENGTH,reinterpret_cast<PUCHAR>(&size),sizeof(size),&written,0)<0||written!=sizeof(size)||!size)return {};
        storage_.resize(size);
        if(BCryptCreateHash(algorithm_,&hash_,storage_.data(),size,nullptr,0,0)<0)return {};
        file_=QqtOwnDirectoryIO::Open(path,GENERIC_READ,FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE,false,true);
        if(file_==INVALID_HANDLE_VALUE)return {};
        std::array<unsigned char,65536> buffer{};
        for(;;){DWORD count=0;if(!ReadFile(file_,buffer.data(),DWORD(buffer.size()),&count,nullptr))return {};
            if(!count)break;if(BCryptHashData(hash_,buffer.data(),count,0)<0)return {};}
        std::array<unsigned char,32> digest{};
        if(BCryptFinishHash(hash_,digest.data(),DWORD(digest.size()),0)<0)return {};
        constexpr char hex[]="0123456789abcdef";std::string text;
        for(auto b:digest){text.push_back(hex[b>>4]);text.push_back(hex[b&15]);}return text;
    }
private:
    HANDLE file_=INVALID_HANDLE_VALUE;BCRYPT_ALG_HANDLE algorithm_=nullptr;BCRYPT_HASH_HANDLE hash_=nullptr;std::vector<unsigned char> storage_;
};
class MAC {
public:
    MAC()=default;MAC(const MAC&)=delete;MAC& operator=(const MAC&)=delete;
    ~MAC(){if(hash_)BCryptDestroyHash(hash_);if(!storage_.empty())SecureZeroMemory(storage_.data(),storage_.size());if(algorithm_)BCryptCloseAlgorithmProvider(algorithm_,0);}
    std::string Compute(const std::array<unsigned char,32>& key,const std::array<unsigned char,16>& identity,const char* domain,size_t domainSize,const std::string& text){
        if(text.empty()||text.size()>500||BCryptOpenAlgorithmProvider(&algorithm_,BCRYPT_SHA256_ALGORITHM,nullptr,BCRYPT_ALG_HANDLE_HMAC_FLAG)<0)return {};
        DWORD size=0,written=0;
        if(BCryptGetProperty(algorithm_,BCRYPT_OBJECT_LENGTH,reinterpret_cast<PUCHAR>(&size),sizeof(size),&written,0)<0||written!=sizeof(size)||!size)return {};
        storage_.resize(size);
        if(BCryptCreateHash(algorithm_,&hash_,storage_.data(),size,const_cast<PUCHAR>(key.data()),DWORD(key.size()),0)<0||
            BCryptHashData(hash_,reinterpret_cast<PUCHAR>(const_cast<char*>(domain)),ULONG(domainSize),0)<0||
            BCryptHashData(hash_,const_cast<PUCHAR>(identity.data()),DWORD(identity.size()),0)<0||
            BCryptHashData(hash_,reinterpret_cast<PUCHAR>(const_cast<char*>(text.data())),ULONG(text.size()),0)<0)return {};
        std::array<unsigned char,32> digest{};if(BCryptFinishHash(hash_,digest.data(),DWORD(digest.size()),0)<0)return {};
        constexpr char hex[]="0123456789abcdef";std::string value;
        for(auto byte:digest){value.push_back(hex[byte>>4]);value.push_back(hex[byte&15]);}return value;
    }
private:
    BCRYPT_ALG_HANDLE algorithm_=nullptr;BCRYPT_HASH_HANDLE hash_=nullptr;std::vector<unsigned char> storage_;
};
inline std::string CommandMAC(const std::array<unsigned char,32>& key,const std::array<unsigned char,16>& identity,const std::string& command){
    constexpr char domain[]="QQTang integrity15 command v1";MAC mac;return mac.Compute(key,identity,domain,sizeof(domain),command);
}
inline std::string NoticeMAC(const std::array<unsigned char,32>& key,const std::array<unsigned char,16>& identity,const std::string& notice){
    constexpr char domain[]="QQTang integrity15 notice v1";MAC mac;return mac.Compute(key,identity,domain,sizeof(domain),notice);
}
inline bool EqualMAC(const std::string& one,const std::string& two){
    if(one.size()!=64||two.size()!=64)return false;
    volatile unsigned char difference=0;
    for(size_t i=0;i<64;++i)difference=static_cast<unsigned char>(difference|static_cast<unsigned char>(one[i]^two[i]));
    return difference==0;
}
inline bool FileFacts(const wchar_t* path,BY_HANDLE_FILE_INFORMATION& facts,int64_t& changed){
    HANDLE file=QqtOwnDirectoryIO::Open(path,FILE_READ_ATTRIBUTES,FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE);
    if(file==INVALID_HANDLE_VALUE)return false;
    FILE_BASIC_INFO basic{};
    const bool read=GetFileInformationByHandle(file,&facts)&&GetFileInformationByHandleEx(file,FileBasicInfo,&basic,sizeof(basic));
    changed=basic.ChangeTime.QuadPart;CloseHandle(file);
    return read&&!(facts.dwFileAttributes&FILE_ATTRIBUTE_DIRECTORY);
}
inline bool SameFileVersion(const BY_HANDLE_FILE_INFORMATION& a,const BY_HANDLE_FILE_INFORMATION& b) {
    return a.dwFileAttributes==b.dwFileAttributes&&a.nNumberOfLinks==b.nNumberOfLinks&&
        CompareFileTime(&a.ftCreationTime,&b.ftCreationTime)==0&&
        a.nFileSizeHigh==b.nFileSizeHigh&&a.nFileSizeLow==b.nFileSizeLow&&
	        a.dwVolumeSerialNumber==b.dwVolumeSerialNumber&&a.nFileIndexHigh==b.nFileIndexHigh&&a.nFileIndexLow==b.nFileIndexLow&&
        CompareFileTime(&a.ftLastWriteTime,&b.ftLastWriteTime)==0;
}
// Reads only PE identity metadata plus the requested single bytes. No code
// scanning, native callback invocation or game-memory write is performed.
class ModuleCache {
public:
    ModuleView Inspect(HMODULE module,const ModuleSpec& expected) {
        const uintptr_t base=reinterpret_cast<uintptr_t>(module);
        if(!KnownHeaders(base,expected))return {};
        std::array<wchar_t,32768> path{};
        const auto length=GetModuleFileNameW(module,path.data(),DWORD(path.size()));
        if(!length||length>=path.size())return {};
        return InspectImage(base,path.data(),expected);
    }
    ModuleView InspectImage(uintptr_t base,const wchar_t* path,const ModuleSpec& expected) {
        if(!KnownHeaders(base,expected)||!path||!*path||!expected.sha256)return {};
        const bool sameRequest=base_==base&&path_==path&&expectedSHA_==expected.sha256&&
            expectedTimestamp_==expected.timestamp&&expectedImageSize_==expected.imageSize;
        if(!sameRequest){
            hasFile_=verified_=false;failure_=Failure::None;
            base_=base;path_=path;expectedSHA_=expected.sha256;
            expectedTimestamp_=expected.timestamp;expectedImageSize_=expected.imageSize;
        }
        const auto now=GetTickCount64();
        // Rollback retires the old failure, including if a subsequent clock
        // returns to its previous range. Pending jobs never enter this helper.
        if(failure_!=Failure::None&&now<failedAt_){failure_=Failure::None;hasFile_=verified_=false;}
        // If metadata itself failed there is no trustworthy complete identity.
        // This separate coarse-key policy can delay same-path recovery <=5 s.
        if(failure_==Failure::Metadata&&Backoff(now))return {};
        BY_HANDLE_FILE_INFORMATION before{},after{};
        int64_t changedBefore=0,changedAfter=0;
        if(!FileFacts(path,before,changedBefore)){FailMetadata();return {};}
        const bool sameFile=hasFile_&&changedBefore==changed_&&SameFileVersion(before,attributes_);
        // A completed hash/crypto failure has an independently stable full
        // identity. Probe metadata on every attempt, but do not rehash it until
        // 5 s, a version/request change, or a clock rollback. No failure grants
        // verified status and no empty digest becomes a permanent cache hit.
        if(failure_==Failure::Hash&&sameFile&&Backoff(now))return {};
        if(!sameFile||failure_!=Failure::None){
            hasFile_=verified_=false;failure_=Failure::None;
            FileHash hash;const auto digest=hash.Compute(path);
            if(!FileFacts(path,after,changedAfter)){FailMetadata();return {};}
            if(changedBefore!=changedAfter||!SameFileVersion(before,after))return {};
            attributes_=after;changed_=changedAfter;hasFile_=true;
            if(!Hex(digest,64)){failure_=Failure::Hash;failedAt_=GetTickCount64();return {};}
            verified_=digest==expected.sha256;
        }
        return {base,verified_};
    }
    bool ObservedVersion(uintptr_t base,std::wstring& path,BY_HANDLE_FILE_INFORMATION& facts,int64_t& changed)const{
        if(!hasFile_||!verified_||base_!=base)return false;
        path=path_;facts=attributes_;changed=changed_;return true;
    }
private:
    enum class Failure { None,Metadata,Hash };
    bool Backoff(uint64_t now)const{return now>=failedAt_&&now-failedAt_<5000;}
    void FailMetadata(){hasFile_=verified_=false;failure_=Failure::Metadata;failedAt_=GetTickCount64();}
    uintptr_t base_=0;std::wstring path_;std::string expectedSHA_;BY_HANDLE_FILE_INFORMATION attributes_{};
    int64_t changed_=0;uint64_t failedAt_=0;uint32_t expectedTimestamp_=0,expectedImageSize_=0;
    bool hasFile_=false,verified_=false;Failure failure_=Failure::None;
};
} // namespace QqtIntegrity15
#include "memory_cold_legacy_modules.h"
namespace QqtIntegrity15 {
struct Exclusive {
    SRWLOCK& lock;explicit Exclusive(SRWLOCK& value):lock(value){AcquireSRWLockExclusive(&lock);}
    ~Exclusive(){ReleaseSRWLockExclusive(&lock);}Exclusive(const Exclusive&)=delete;Exclusive& operator=(const Exclusive&)=delete;
};
using ContextProvider=Context(*)();
using Sender=bool(*)(int,const char*);
using NativeProvider=NativeView(*)();
using ProfileProvider=bool(*)();
// Supplied by the owner adapter. Its retained own-module lease spans BOTH
// provider observations and both fixed-window reads; it never re-enters Monitor.
using FullWindowSampler=QqtMemoryWindowV2::Snapshot(*)(
    QqtMemoryWindowV2::Context(*)(void*),void*,const std::array<ModuleView,2>&);
using ColdFullWindowSampler=QqtMemoryWindowV2::Snapshot(*)(
    QqtMemoryWindowV2::Context(*)(void*),void*,const std::array<ModuleView,2>&,const std::shared_ptr<QqtMemoryCold::Epoch>&,bool);
// Diagnostic counters and local epochs only. No UIN, identity, key, nonce,
// addresses or sampled bytes are returned by SamplingHealth().
enum class SamplingState : uint32_t { Idle=0, Sampled=1, LeaseUnavailable=2,
    ModuleUnavailable=3, ReadUnavailable=4, ProfileUnavailable=5, RuntimeUnavailable=6, Exception=7 };
struct SamplingHealthSnapshot {
    uint64_t attempted=0, completed=0, leaseRejected=0, unavailable=0;
    uint64_t materialGeneration=0, epoch=0, completedMaterialGeneration=0, completedEpoch=0;
    uint64_t lastAttemptTick=0, lastCompletedTick=0, materialClears=0;
    uint32_t channels=0; // 1=legacy I15, 2=window v1, 4=window v2 when integrated.
    SamplingState state=SamplingState::Idle;
    bool active=false;
};
class Monitor {
public:
    bool SetSession(uint32_t uin,const unsigned char* identity,size_t identitySize,const unsigned char* key,size_t keySize){
        Exclusive held(lock_);
        if(!identity||identitySize!=16||!key||keySize!=32||sessionGeneration_==std::numeric_limits<uint64_t>::max()){CloseLocked();return false;}
        std::array<unsigned char,16> copy{};std::memcpy(copy.data(),identity,copy.size());
        if(active_&&identity_==copy){
            if(loginUIN_==uin&&std::memcmp(key_.data(),key,key_.size())==0)return true;
            CloseLocked();return false;
        }
        if(active_&&std::memcmp(key_.data(),key,key_.size())==0){CloseLocked();return false;}
        CloseLocked();
        const bool accepted=core_.SetLogin(uin,copy)&&scope_.SetLogin(uin,copy)&&window_.SetLogin(uin,copy)&&window2_.SetLogin(uin,copy);
        if(!accepted){CloseLocked();return false;}
        std::memcpy(key_.data(),key,key_.size());identity_=copy;loginUIN_=uin;active_=true;
        return true;
    }
    void Close(){Exclusive held(lock_);CloseLocked();}
    // A native first/next-stage callback invalidates leases/pending, NOT keys.
    void InvalidateRound(){Exclusive held(lock_);scope_.Invalidate();core_.Clear();window_.Clear();window2_.Clear();InvalidateSamplingLocked();}
    void ConfigureRuntime(NativeProvider source,Sender send,ProfileProvider profile,FullWindowSampler fullWindow=nullptr,ColdFullWindowSampler coldFullWindow=nullptr,void(*retireCold)()=nullptr){
        Exclusive held(lock_);if(coldRetire_)coldRetire_();
        runtimeSource_=source;runtimeSend_=send;profile_=profile;fullWindow_=fullWindow;coldFullWindow_=coldFullWindow;coldRetire_=retireCold;
        scope_.Invalidate();core_.Clear();window_.Clear();window2_.Clear();InvalidateSamplingLocked();
    }
    bool HasSession(){Exclusive held(lock_);return active_;}
    SamplingHealthSnapshot SamplingHealth(){
        Exclusive held(lock_);auto value=sampling_;value.active=active_;
        value.materialGeneration=sessionGeneration_;return value;
    }
    void WarmModules(){
        Exclusive held(lock_);
        if(coldFullWindow_){
            try{
                auto request=std::make_shared<ColdModuleRequest>();request->epoch=std::make_shared<QqtMemoryCold::Epoch>();
                request->handles={{GetModuleHandleW(nullptr),GetModuleHandleW(L"QQTSection.dll")}};
                (void)QqtMemoryCold::Worker::Instance().Submit([request]{
                    try{(void)ColdModuleWorkerState::Instance().Before(request);}catch(...){}
                    ColdModuleWorkerState::Instance().Release(request);
                });
            }catch(...){}
            return;
        }
        try{const std::array<HMODULE,2> h{{GetModuleHandleW(nullptr),GetModuleHandleW(L"QQTSection.dll")}};(void)InspectModules(h);}
        catch(...){core_.Clear();window_.Clear();window2_.Clear();}
    }
    bool Control(uint32_t source,uint32_t identity,const std::string& text){
        Exclusive held(lock_);
        try{
            if(!active_||source!=0||identity!=0x4000||text.size()>500)return false;
            const bool mw=text.compare(0,8,"QQT_MW1|")==0;
            const bool mw2=text.compare(0,8,"QQT_MW2|")==0;
            if(!mw&&!mw2&&text.compare(0,8,"QQT_I15|")!=0)return false;
            const auto split=text.rfind('|');if(split==std::string::npos)return false;
            const auto content=text.substr(0,split);
            const auto tag=mw2?QqtMemoryWindowV2::NoticeMAC(key_,identity_,content):
                (mw?QqtMemoryWindowV1::NoticeMAC(key_,identity_,content):NoticeMAC(key_,identity_,content));
            if(!EqualMAC(tag,text.substr(split+1)))return false;
            // Scope and revocation are native authenticated control, never Python.
            const auto f=mw2?QqtMemoryWindowV2::Fields(content):QqtMemoryWindowV1::Fields(content);
            if(!mw&&!mw2&&f.size()==4&&f[0]=="QQT_I15"&&f[2]=="REVOKED"){
                uint32_t uin=0;
                if(!Number(f[1],uin)||uin!=loginUIN_||(f[3]!="account_replaced"&&f[3]!="revoked"&&f[3]!="logout"))return false;
                CloseLocked();return true;
            }
            if(runtimeSource_){
                const uint64_t now=ObserveRuntime();
                if(!mw&&!mw2&&f.size()==10&&f[2]=="SCOPE"){
                    const auto previous=scope_.Generation();const bool accepted=scope_.Accept(content,now);
                    if(scope_.Generation()!=previous)InvalidateSamplingLocked();return accepted;
                }
                const auto current=scope_.Current(now);const auto capabilities=scope_.Capabilities(now);
                if(!current.online||current.offlineReplay){core_.Clear();window_.Clear();window2_.Clear();return false;}
                if(mw2){
                    const auto wc=FullWindowContext(current,capabilities);
                    if(!(capabilities&8)||!(wc==window2_.Scope())){window2_.Clear();return false;}
                    return window2_.Control(source,identity,content);
                }
                if(mw){
                    const auto wc=WindowContext(current);
                    if(!(capabilities&4)||!(wc==window_.Scope())){window_.Clear();return false;}
                    return window_.Control(source,identity,content);
                }
                if(!(capabilities&3)||!(current==core_.Scope())){core_.Clear();return false;}
            } else if(mw||mw2) return false;
            return core_.Control(source,identity,content);
        }catch(...){scope_.Invalidate();core_.Clear();window_.Clear();window2_.Clear();InvalidateSamplingLocked();UnavailableSamplingLocked(SamplingState::Exception);return false;}
    }
#if defined(QQT_INTEGRITY15_FIXTURE)
    // Only the inert component fixture may provide a synthetic Context.
    // Production exposes RuntimeTick and obtains a signed fresh lease.
    void Tick(ContextProvider context,Sender send){
        if(!context||!send)return;
        Outgoing out;
        {
            Exclusive held(lock_);
            try{
                if(!active_)return;
                const uint64_t now=Now();if(!Due(now))return;
                const auto before=context();
                if(!before.online||before.offlineReplay){core_.Clear();return;}
                const std::array<HMODULE,2> handles{{GetModuleHandleW(nullptr),GetModuleHandleW(L"QQTSection.dll")}};
                const auto views=InspectModules(handles);
                auto sample=SamplePoints(before,views);sample.after=context();
                StableModules(handles,views,sample.knownModules);
                Prepare(out,core_.Next(sample,now,Nonce(core_.NeedsNonce(before))),before,false,sessionGeneration_);
            }catch(...){core_.Clear();return;}
        }
        // No Monitor lock spans a potentially synchronous native send/ACK.
        if(!out.text.empty()){
            bool valid=false;
            {Exclusive held(lock_);valid=active_&&sessionGeneration_==out.loginGeneration&&context()==out.context;}
            if(valid)(void)send(out.context.room?1:0,out.text.c_str());
        }
    }
#endif
    void RuntimeTick(){
        std::array<Outgoing,4> out{};Sender sender=nullptr;
        {
            Exclusive held(lock_);
            try{
                if(!active_||!runtimeSource_||!runtimeSend_){UnavailableSamplingLocked(SamplingState::RuntimeUnavailable);return;}
                const uint64_t now=ObserveRuntime();
                if(!Due(now))return;
                BeginSamplingLocked(now);
                sender=runtimeSend_;
                if(scope_.NeedsRequest(now)){
                    auto request=scope_.Request(now,Nonce(true));
                    Prepare(out[0],request,scope_.Current(now),false,sessionGeneration_);
                    out[0].scopeRequest=true;out[0].scopeGeneration=scope_.Generation();
                }
                auto before=scope_.Current(now);const auto caps=scope_.Capabilities(now);
                if(!before.online||before.offlineReplay||!caps){core_.Clear();window_.Clear();window2_.Clear();UnavailableSamplingLocked(SamplingState::LeaseUnavailable);}
                else {
                    const std::array<HMODULE,2> handles{{GetModuleHandleW(nullptr),GetModuleHandleW(L"QQTSection.dll")}};
                    if(coldFullWindow_){
                        RunColdSampling(before,caps,handles,now,out);
                    }else{
                    const auto views=InspectModules(handles);
                    // Identity/cache work can cross the lease deadline. Check
                    // again before ANY point read; an after-read guard alone
                    // would prevent reports but still sample an expired scope.
                    const uint64_t sampleAt=ObserveRuntime();
                    const auto fresh=scope_.Current(sampleAt);
                    const auto freshCaps=scope_.Capabilities(sampleAt);
                    if(!(fresh==before)||!fresh.online||fresh.offlineReplay||freshCaps!=caps){
                        core_.Clear();window_.Clear();window2_.Clear();UnavailableSamplingLocked(SamplingState::LeaseUnavailable);
                    }else{
                        if(caps&3){
                            auto sample=RuntimePoints(before,views);const auto afterRead=ObserveRuntime();sample.after=scope_.Current(afterRead);
                            StableModules(handles,views,sample.knownModules);
                            // File/version checks can themselves cross a lease deadline.
                            const auto finishedAt=ObserveRuntime();sample.after=scope_.Current(finishedAt);
                            if(!(sample.after==before)||!sample.after.online||sample.after.offlineReplay||scope_.Capabilities(finishedAt)!=caps)
                                UnavailableSamplingLocked(SamplingState::LeaseUnavailable);
                            else if(!sample.knownModules)UnavailableSamplingLocked(SamplingState::ModuleUnavailable);
                            else if(sample.readable!=0x7fff)UnavailableSamplingLocked(SamplingState::ReadUnavailable);
                            else CompletedSamplingLocked(1,finishedAt);
                            Prepare(out[1],core_.Next(sample,sampleAt,Nonce(core_.NeedsNonce(before))),before,false,sessionGeneration_);
                        } else core_.Clear();
                        if(caps&4){
                            WindowRead state{this,handles,views,profile_&&profile_()};
                            auto sample=QqtMemoryWindowV1::Sample(&WindowInput,&QqtMemoryWindowV1::ReadOwnWindow,&state);
                            const auto wc=WindowContext(before);
                            if(QqtMemoryWindowV1::Canonical(sample)&&sample.status==QqtMemoryWindowV1::Status::Ok)
                                CompletedSamplingLocked(2,Now());
                            else if(!QqtMemoryWindowV1::Live(sample.before)||!QqtMemoryWindowV1::Live(sample.after)||!(sample.before==sample.after))
                                UnavailableSamplingLocked(SamplingState::LeaseUnavailable);
                            else if(sample.status==QqtMemoryWindowV1::Status::ProfileUnverified)
                                UnavailableSamplingLocked(SamplingState::ProfileUnavailable);
                            else if(sample.status==QqtMemoryWindowV1::Status::WindowUnreadable)
                                UnavailableSamplingLocked(SamplingState::ReadUnavailable);
                            else UnavailableSamplingLocked(SamplingState::ModuleUnavailable);
                            Prepare(out[2],window_.Next(sample,sampleAt,Nonce(window_.NeedsNonce(wc))),before,true,sessionGeneration_);
                        } else window_.Clear();
                        if(caps&8){
                            // The callback observes a fresh signed scope after
                            // catalog/file work, and again after the fixed reads.
                            auto sample=fullWindow_?fullWindow_(&FullWindowCurrent,this,views):UnqualifiedFullWindow(views);
                            const uint64_t finishedAt=ObserveRuntime();
                            const auto current=FullWindowContext(scope_.Current(finishedAt),scope_.Capabilities(finishedAt));
                            if(!(sample.after==current)||!QqtMemoryWindowV2::Live(current)){
                                sample.sealed=false;UnavailableSamplingLocked(SamplingState::LeaseUnavailable);
                            }else if(QqtMemoryWindowV2::Canonical(sample)&&sample.status==QqtMemoryWindowV2::Status::Ok)
                                CompletedSamplingLocked(4,finishedAt);
                            else if(!QqtMemoryWindowV2::Live(sample.before)||!QqtMemoryWindowV2::Live(sample.after)||!(sample.before==sample.after))
                                UnavailableSamplingLocked(SamplingState::LeaseUnavailable);
                            else if(sample.status==QqtMemoryWindowV2::Status::ProfileUnverified)
                                UnavailableSamplingLocked(SamplingState::ProfileUnavailable);
                            else if(sample.status==QqtMemoryWindowV2::Status::WindowUnreadable)
                                UnavailableSamplingLocked(SamplingState::ReadUnavailable);
                            else UnavailableSamplingLocked(SamplingState::ModuleUnavailable);
                            Prepare(out[3],window2_.Next(sample,finishedAt,Nonce(window2_.NeedsNonce(sample))),before,true,sessionGeneration_,true);
                        } else window2_.Clear();
                    }
                    } // legacy direct caller, not the production cold adapter
                }
            }catch(...){scope_.Invalidate();core_.Clear();window_.Clear();window2_.Clear();InvalidateSamplingLocked();UnavailableSamplingLocked(SamplingState::Exception);return;}
        }
        for(const auto& message:out){
            if(message.text.empty())continue;
            bool valid=false;int inRoom=0;
            {
                Exclusive held(lock_);
                if(active_&&runtimeSource_&&sessionGeneration_==message.loginGeneration){
                    const uint64_t now=ObserveRuntime();
                    const auto current=scope_.Current(now);
                    if(message.scopeRequest){
                        valid=scope_.Generation()==message.scopeGeneration;
                        // Existing signed room scope selects the native room
                        // sender; initial scope uses the original section path.
                        inRoom=current.room?1:0;
                    }else{
                        const auto caps=scope_.Capabilities(now);
                        valid=current==message.context&&current.online&&!current.offlineReplay&&
                            (message.windowV2?bool(caps&8):(message.window?bool(caps&4):bool(caps&3)));
                        inRoom=current.room?1:0;
                    }
                }
            }
            if(valid&&sender)(void)sender(inRoom,message.text.c_str());
            // The owning server revalidates each request even if a local
            // lifetime changes after this last check. Send is not an ACK.
        }
    }
#if defined(QQT_INTEGRITY15_FIXTURE)
    void TestSources(uint64_t(*clock)(),std::array<ModuleView,2>(*modules)(),Reader points=nullptr,void* argument=nullptr){
        testClock_=clock;testModules_=modules;testPointReader_=points;testPointArgument_=argument;
    }
    bool TestKeyCleared(){Exclusive held(lock_);for(auto b:key_)if(b)return false;return !active_;}
#endif
private:
    struct Outgoing {std::string text;Context context{};uint64_t loginGeneration=0,scopeGeneration=0;bool window=false,scopeRequest=false,windowV2=false;};
    struct WindowRead {Monitor* owner;std::array<HMODULE,2> handles;std::array<ModuleView,2> views;bool approved;};
    void RetireColdLegacy()noexcept{
        coldLegacy_={};
        QqtMemoryCold::WakeWorker();
    }
    static bool MemoryModulesStable(const std::array<HMODULE,2>& handles,const std::array<ModuleView,2>& views){
        if(GetModuleHandleW(nullptr)!=handles[0]||GetModuleHandleW(L"QQTSection.dll")!=handles[1])return false;
        for(size_t i=0;i<handles.size();++i)if(!views[i].verified||views[i].base!=reinterpret_cast<uintptr_t>(handles[i])||
            !KnownHeaders(views[i].base,moduleSpecs[i]))return false;
        return true;
    }
    struct ColdOwnerRead {Monitor* owner;Context context;std::array<HMODULE,2> handles;std::array<ModuleView,2> views;std::shared_ptr<QqtMemoryCold::Epoch> epoch;bool approved;};
    static bool ColdOwnerCurrent(ColdOwnerRead& state){
        const auto now=state.owner->ObserveRuntime();const auto current=state.owner->scope_.Current(now);
        return QqtMemoryCold::Current(state.epoch)&&current.online&&!current.offlineReplay&&current==state.context;
    }
    static bool ColdPointRead(uintptr_t address,unsigned char& value,void* argument){
        auto& state=*static_cast<ColdOwnerRead*>(argument);if(!ColdOwnerCurrent(state))return false;
#if defined(QQT_INTEGRITY15_FIXTURE)
        if(state.owner->testPointReader_)return state.owner->testPointReader_(address,value,state.owner->testPointArgument_);
#endif
        return ReadByte(address,value,nullptr);
    }
    static QqtMemoryWindowV1::Input ColdWindowInput(void* argument){
        auto& state=*static_cast<ColdOwnerRead*>(argument);QqtMemoryWindowV1::Input input;
        const bool live=ColdOwnerCurrent(state);const auto now=state.owner->Now();
        input.context=WindowContext(state.owner->scope_.Current(now));input.base=state.views[0].base;
        input.moduleVerified=live&&MemoryModulesStable(state.handles,state.views);
        input.approvedProfile=state.approved&&state.owner->profile_&&state.owner->profile_();return input;
    }
    static bool ColdWindowRead(uintptr_t address,void* output,size_t size,size_t& count,void* argument){
        auto& state=*static_cast<ColdOwnerRead*>(argument);count=0;
        if(!ColdOwnerCurrent(state))return false;
        return QqtMemoryWindowV1::ReadOwnWindow(address,output,size,count,nullptr);
    }
    bool ColdLegacyStep(const Context& context,uint32_t caps,const std::array<HMODULE,2>& handles,
        Snapshot& legacy,QqtMemoryWindowV1::Snapshot& window,std::array<ModuleView,2>& views,bool& baseMeasured){
        baseMeasured=false;
        if(coldLegacy_.request&&(!(coldLegacy_.context==context)||coldLegacy_.capabilities!=caps||
            coldLegacy_.handles!=handles||coldLegacy_.request->epoch!=coldEpoch_))RetireColdLegacy();
        if(!coldLegacy_.request){
            auto request=std::make_shared<ColdModuleRequest>();request->handles=handles;request->epoch=coldEpoch_;
            auto result=QqtMemoryCold::Submit<ColdModuleMeasurement>([request]{return ColdModuleWorkerState::Instance().Before(request);});
            if(!result)return false;
            coldLegacy_.context=context;coldLegacy_.capabilities=caps;coldLegacy_.handles=handles;
            coldLegacy_.request=std::move(request);coldLegacy_.result=std::move(result);coldLegacy_.phase=1;return false;
        }
        views=coldLegacy_.views;
        baseMeasured=coldLegacy_.phase==2;
        if(!coldLegacy_.result||!coldLegacy_.result->Ready())return false;
        const auto request=coldLegacy_.request;const auto epoch=coldEpoch_;
        if(!coldLegacy_.result->succeeded||!QqtMemoryCold::Current(epoch)){baseMeasured=false;views={};RetireColdLegacy();return false;}
        if(coldLegacy_.phase==1){
            const auto measured=coldLegacy_.result->value;views=measured.views;baseMeasured=true;
            // Current scope is rechecked AFTER all cold work, before even one
            // legacy byte is read. Native providers stay on the owner.
            const auto at=ObserveRuntime();const auto fresh=scope_.Current(at);
            if(coldLegacy_.request!=request||!(fresh==context)||scope_.Capabilities(at)!=caps||!QqtMemoryCold::Current(epoch))return false;
            ColdOwnerRead state{this,context,handles,views,epoch,profile_&&profile_()};
            Snapshot sampled;
            QqtMemoryWindowV1::Snapshot windowSample;
            if(caps&3){sampled=SamplePoints(context,views,&ColdPointRead,&state);sampled.after=scope_.Current(ObserveRuntime());}
            if(caps&4)windowSample=QqtMemoryWindowV1::Sample(&ColdWindowInput,&ColdWindowRead,&state);
            if(coldLegacy_.request!=request||!QqtMemoryCold::Current(epoch))return false;
            auto result=QqtMemoryCold::Submit<ColdModuleMeasurement>([request]{return ColdModuleWorkerState::Instance().After(request);});
            if(!result){RetireColdLegacy();return false;}
            coldLegacy_.views=views;coldLegacy_.legacy=std::move(sampled);coldLegacy_.window=std::move(windowSample);
            coldLegacy_.result=std::move(result);coldLegacy_.phase=2;return false;
        }
        const auto after=coldLegacy_.result->value;legacy=coldLegacy_.legacy;window=coldLegacy_.window;views=coldLegacy_.views;
        const auto at=ObserveRuntime();const auto fresh=scope_.Current(at);
        if(coldLegacy_.request!=request||!(fresh==context)||scope_.Capabilities(at)!=caps||!QqtMemoryCold::Current(epoch))return false;
        legacy.knownModules=legacy.knownModules&&after.stable&&MemoryModulesStable(handles,views);legacy.after=fresh;
        if(caps&4){
            const bool unknown=window.status==QqtMemoryWindowV1::Status::ModuleUnknown;
            const bool stillUnknown=!after.views[0].verified||!after.views[1].verified;
            if((!unknown&&!after.stable)||(unknown&&!stillUnknown)){
                window.sealed=false;window.values={};window.readable=window.mask=0;
            }
            window.after=WindowContext(fresh);
        }
        views=after.views;RetireColdLegacy();return true;
    }
    void RunColdSampling(const Context& before,uint32_t caps,const std::array<HMODULE,2>& handles,uint64_t now,std::array<Outgoing,4>& out){
        if(!coldEpoch_)coldEpoch_=std::make_shared<QqtMemoryCold::Epoch>(&QqtMemoryCold::WakeWorker);
        Snapshot legacy;QqtMemoryWindowV1::Snapshot window;std::array<ModuleView,2> views{};
        bool baseMeasured=false;
        const bool completed=ColdLegacyStep(before,caps,handles,legacy,window,views,baseMeasured);
        const auto epoch=coldEpoch_;
        if(completed){
            const auto finishedAt=ObserveRuntime();const auto fresh=scope_.Current(finishedAt);
            if(!(fresh==before)||scope_.Capabilities(finishedAt)!=caps||!QqtMemoryCold::Current(epoch))return;
            if(caps&3){
                if(!legacy.knownModules)UnavailableSamplingLocked(SamplingState::ModuleUnavailable);
                else if(legacy.readable!=0x7fff)UnavailableSamplingLocked(SamplingState::ReadUnavailable);
                else CompletedSamplingLocked(1,finishedAt);
                Prepare(out[1],core_.Next(legacy,finishedAt,Nonce(core_.NeedsNonce(before))),before,false,sessionGeneration_);
            }
            if(caps&4){
                if(QqtMemoryWindowV1::Canonical(window)&&window.status==QqtMemoryWindowV1::Status::Ok)CompletedSamplingLocked(2,finishedAt);
                else UnavailableSamplingLocked(window.status==QqtMemoryWindowV1::Status::ProfileUnverified?SamplingState::ProfileUnavailable:SamplingState::ModuleUnavailable);
                Prepare(out[2],window_.Next(window,finishedAt,Nonce(window_.NeedsNonce(WindowContext(before)))),before,true,sessionGeneration_);
            }
        }else UnavailableSamplingLocked(SamplingState::ModuleUnavailable);
        if(!(caps&3))core_.Clear();if(!(caps&4))window_.Clear();
        if(caps&8){
            if(!QqtMemoryCold::Current(epoch))return;
            auto sample=coldFullWindow_(&FullWindowCurrent,this,views,epoch,baseMeasured);
            const auto finishedAt=ObserveRuntime();const auto current=FullWindowContext(scope_.Current(finishedAt),scope_.Capabilities(finishedAt));
            // Pending is an internal scheduling state. In particular, it does
            // not call Core.Next, clear producer/nonce, advance seq or ACK.
            if(sample.pending)return;
            if(!(sample.after==current)||!QqtMemoryWindowV2::Live(current)||!QqtMemoryCold::Current(epoch)){
                sample.sealed=false;UnavailableSamplingLocked(SamplingState::LeaseUnavailable);
            }else if(QqtMemoryWindowV2::Canonical(sample)&&sample.status==QqtMemoryWindowV2::Status::Ok)CompletedSamplingLocked(4,finishedAt);
            else UnavailableSamplingLocked(sample.status==QqtMemoryWindowV2::Status::ProfileUnverified?SamplingState::ProfileUnavailable:SamplingState::ModuleUnavailable);
            Prepare(out[3],window2_.Next(sample,finishedAt,Nonce(window2_.NeedsNonce(sample))),before,true,sessionGeneration_,true);
        }else window2_.Clear();
        (void)now;
    }

    static QqtMemoryWindowV1::Context WindowContext(const Context& c){
        QqtMemoryWindowV1::Context w;w.uin=c.uin;w.room=c.room;w.game=c.game;w.stage=c.stage;
        w.generation=c.generation;w.online=c.online;w.offlineReplay=c.offlineReplay;w.leaseValid=c.online&&!c.offlineReplay;return w;
    }
    static QqtMemoryWindowV2::Context FullWindowContext(const Context& c,uint32_t capabilities){
        QqtMemoryWindowV2::Context w;w.uin=c.uin;w.room=c.room;w.game=c.game;w.stage=c.stage;
        w.generation=c.generation;w.online=c.online;w.offlineReplay=c.offlineReplay;
        w.leaseValid=c.online&&!c.offlineReplay&&(capabilities&8);return w;
    }
    static QqtMemoryWindowV2::Context FullWindowCurrent(void* argument){
        auto& owner=*static_cast<Monitor*>(argument);const auto now=owner.ObserveRuntime();
        return FullWindowContext(owner.scope_.Current(now),owner.scope_.Capabilities(now));
    }
    struct UnqualifiedFullRead {Monitor* owner;std::array<ModuleView,2> views;};
    static QqtMemoryWindowV2::Input UnqualifiedFullInput(void* argument){
        auto& state=*static_cast<UnqualifiedFullRead*>(argument);QqtMemoryWindowV2::Input input;
        for(size_t i=0;i<2;++i)input.measurement.modules[i]={state.views[i].base,0,state.views[i].verified};
        input.context=FullWindowCurrent(state.owner);input.measurement.monotonicNow=state.owner->Now();
        return input; // No runtime provider is never qualification.
    }
    QqtMemoryWindowV2::Snapshot UnqualifiedFullWindow(const std::array<ModuleView,2>& views){
        UnqualifiedFullRead state{this,views};
        return QqtMemoryWindowV2::Sample(&UnqualifiedFullInput,nullptr,&state);
    }
    static QqtMemoryWindowV1::Input WindowInput(void* argument){
        auto& state=*static_cast<WindowRead*>(argument);auto& owner=*state.owner;
        bool stable=state.views[0].verified&&state.views[1].verified;
        owner.StableModules(state.handles,state.views,stable);
        const auto now=owner.ObserveRuntime();
        const auto c=owner.scope_.Current(now);
        QqtMemoryWindowV1::Input input;input.context=WindowContext(c);input.base=state.views[0].base;
        input.moduleVerified=stable;input.approvedProfile=state.approved&&owner.profile_&&owner.profile_();return input;
    }
    Snapshot RuntimePoints(const Context& before,const std::array<ModuleView,2>& views){
#if defined(QQT_INTEGRITY15_FIXTURE)
        if(testPointReader_)return SamplePoints(before,views,testPointReader_,testPointArgument_);
#endif
        return SamplePoints(before,views);
    }
    uint64_t ObserveRuntime(){
        // Read first, then timestamp: source/RPM work may cross lease expiry.
        // Do not rely on C++ function-argument evaluation order for this.
        const auto view=runtimeSource_();const auto now=Now();const auto previous=scope_.Generation();
        scope_.Observe(view,now);if(scope_.Generation()!=previous)InvalidateSamplingLocked();return now;
    }
    void Prepare(Outgoing& out,const std::string& command,const Context& context,bool window,uint64_t generation,bool windowV2=false){
        if(command.empty()||command.size()+65>500)return;
        const auto tag=windowV2?QqtMemoryWindowV2::CommandMAC(key_,identity_,command.substr(5)):
            (window?QqtMemoryWindowV1::CommandMAC(key_,identity_,command.substr(5)):CommandMAC(key_,identity_,command.substr(5)));
        if(!Hex(tag,64))return;
        out.text=command+' '+tag;out.context=context;out.window=window;out.windowV2=windowV2;out.loginGeneration=generation;
    }
    std::string Nonce(bool required){
        if(!required)return {};
        std::array<unsigned char,16> random{};
        if(BCryptGenRandom(nullptr,random.data(),DWORD(random.size()),BCRYPT_USE_SYSTEM_PREFERRED_RNG)<0)return {};
        constexpr char hex[]="0123456789abcdef";std::string text;
        for(auto b:random){text.push_back(hex[b>>4]);text.push_back(hex[b&15]);}return text;
    }
    bool Due(uint64_t now){
        if(clockSeen_&&now<lastNow_){scope_.Invalidate();core_.Clear();window_.Clear();window2_.Clear();InvalidateSamplingLocked();nextSample_=0;}
        clockSeen_=true;lastNow_=now;
        if(now<nextSample_)return false;
        if(now>std::numeric_limits<uint64_t>::max()-250){scope_.Invalidate();core_.Clear();window_.Clear();window2_.Clear();InvalidateSamplingLocked();return false;}
        nextSample_=now+250;return true;
    }
    static void IncrementHealth(uint64_t& value){if(value!=std::numeric_limits<uint64_t>::max())++value;}
    void InvalidateSamplingLocked(){
        if(coldEpoch_)coldEpoch_->Cancel();coldEpoch_.reset();RetireColdLegacy();if(coldRetire_)coldRetire_();
        IncrementHealth(sampling_.epoch);sampling_.completedEpoch=0;sampling_.channels=0;sampling_.state=SamplingState::Idle;
    }
    void BeginSamplingLocked(uint64_t now){
        IncrementHealth(sampling_.attempted);sampling_.channels=0;sampling_.state=SamplingState::Idle;
        if(now>=sampling_.lastAttemptTick)sampling_.lastAttemptTick=now;
    }
    void UnavailableSamplingLocked(SamplingState state){
        IncrementHealth(sampling_.unavailable);
        if(state==SamplingState::LeaseUnavailable)IncrementHealth(sampling_.leaseRejected);
        sampling_.state=state;
    }
    void CompletedSamplingLocked(uint32_t channel,uint64_t now){
        if(!sampling_.channels)IncrementHealth(sampling_.completed);
        sampling_.channels|=channel;sampling_.state=SamplingState::Sampled;
        sampling_.completedMaterialGeneration=sessionGeneration_;sampling_.completedEpoch=sampling_.epoch;
        if(now>=sampling_.lastCompletedTick)sampling_.lastCompletedTick=now;
    }
    void CloseLocked(){
        if(active_)IncrementHealth(sampling_.materialClears);
        InvalidateSamplingLocked();
        core_.Close();scope_.Close();window_.Close();window2_.Close();active_=false;SecureZeroMemory(key_.data(),key_.size());identity_={};loginUIN_=0;
        nextSample_=0;clockSeen_=false;
        if(sessionGeneration_!=std::numeric_limits<uint64_t>::max())++sessionGeneration_;
    }
    void StableModules(const std::array<HMODULE,2>& handles,const std::array<ModuleView,2>& views,bool& stable){
        if(GetModuleHandleW(nullptr)!=handles[0]||GetModuleHandleW(L"QQTSection.dll")!=handles[1])stable=false;
        const auto after=InspectModules(handles);
        for(size_t i=0;i<views.size();++i)stable=stable&&after[i].verified&&after[i].base==views[i].base;
    }
    std::array<ModuleView,2> InspectModules(const std::array<HMODULE,2>& handles){
#if defined(QQT_INTEGRITY15_FIXTURE)
        if(testModules_)return testModules_();
#endif
        if(reinterpret_cast<uintptr_t>(handles[0])!=moduleSpecs[0].preferredBase)return {};
        std::array<ModuleView,2> views{};
        for(size_t i=0;i<views.size();++i)views[i]=caches_[i].Inspect(handles[i],moduleSpecs[i]);
        return views;
    }
    uint64_t Now(){
#if defined(QQT_INTEGRITY15_FIXTURE)
        if(testClock_)return testClock_();
#endif
        return GetTickCount64();
    }
    SRWLOCK lock_=SRWLOCK_INIT;Core core_;ScopeCore scope_;QqtMemoryWindowV1::Core window_;QqtMemoryWindowV2::Core window2_;SamplingHealthSnapshot sampling_{};
    std::array<ModuleCache,2> caches_{};
    ColdFullWindowSampler coldFullWindow_=nullptr;void(*coldRetire_)()=nullptr;std::shared_ptr<QqtMemoryCold::Epoch> coldEpoch_;
    struct ColdLegacyState {
        Context context{};uint32_t capabilities=0;unsigned phase=0;
        std::array<HMODULE,2> handles{};std::array<ModuleView,2> views{};
        Snapshot legacy;QqtMemoryWindowV1::Snapshot window;
        std::shared_ptr<ColdModuleRequest> request;
        std::shared_ptr<QqtMemoryCold::Result<ColdModuleMeasurement>> result;
    } coldLegacy_;
    uint64_t nextSample_=0,lastNow_=0,sessionGeneration_=0;
    bool active_=false,clockSeen_=false;std::array<unsigned char,32> key_{};std::array<unsigned char,16> identity_{};uint32_t loginUIN_=0;
    NativeProvider runtimeSource_=nullptr;Sender runtimeSend_=nullptr;ProfileProvider profile_=nullptr;FullWindowSampler fullWindow_=nullptr;
#if defined(QQT_INTEGRITY15_FIXTURE)
    uint64_t(*testClock_)()=nullptr;std::array<ModuleView,2>(*testModules_)()=nullptr;
    Reader testPointReader_=nullptr;void* testPointArgument_=nullptr;
#endif
};
inline Monitor& Instance(){static Monitor monitor;return monitor;}
} // namespace QqtIntegrity15

#include "memory_window_v1_native.h"
#include "memory_window_v2_native.h"
