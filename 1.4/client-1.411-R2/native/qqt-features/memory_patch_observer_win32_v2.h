#pragma once
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <array>
#include <cstring>
#include <new>
#include "memory_patch_observer_v2.h"

// Passive facade around existing self-owned patch writers. It never changes
// their branches, target bytes, protection API calls, or return values.
// No process enumeration, remote handle, new hook, or allocation of game code.
namespace QqtMemoryPatchObservationV2 {
namespace ObserverCore=QqtMemoryPatchObserverV2;
struct PreserveLastError {
    DWORD value=GetLastError();
    ~PreserveLastError(){SetLastError(value);}
};
struct NativeMutex {
    SRWLOCK value=SRWLOCK_INIT;
    void lock()noexcept{AcquireSRWLockExclusive(&value);}
    void unlock()noexcept{ReleaseSRWLockExclusive(&value);}
};
using NativeObserver=ObserverCore::Observer<NativeMutex>;
inline NativeObserver& LocalObserver()noexcept{
    // One explicitly PARTIAL journal per actual DLL (ODR-shared among its TUs).
    // It has no CRT destructor under the loader lock. Normal unload is prevented
    // only for the short sampler lease, which Unwatches before FreeLibrary.
    alignas(NativeObserver) static unsigned char storage[sizeof(NativeObserver)];
    static NativeObserver* instance=::new(static_cast<void*>(storage))NativeObserver();
    return *instance;
}
inline bool ReadOwn(const void* address,void* output,size_t size)noexcept{
    SIZE_T read=0;return address&&output&&size&&ReadProcessMemory(GetCurrentProcess(),address,output,size,&read)&&read==size;
}
inline bool ExecutableProtection(DWORD protection)noexcept{
    protection&=0xffu;return protection==PAGE_EXECUTE||protection==PAGE_EXECUTE_READ||
        protection==PAGE_EXECUTE_READWRITE||protection==PAGE_EXECUTE_WRITECOPY;
}
inline bool InspectRegions(uintptr_t address,size_t size,MEMORY_BASIC_INFORMATION& first,bool& nonExecutable)noexcept{
    first={};nonExecutable=true;
    if(!size||uint64_t(address)+size>(uint64_t(1)<<32))return false;
    uintptr_t at=address;const uint64_t end=uint64_t(address)+size;
    while(uint64_t(at)<end){MEMORY_BASIC_INFORMATION region{};
        if(VirtualQuery(reinterpret_cast<const void*>(at),&region,sizeof(region))!=sizeof(region)||
           region.State!=MEM_COMMIT||(region.Protect&(PAGE_GUARD|PAGE_NOACCESS))||!region.RegionSize)return false;
        if(at==address)first=region;
        if(region.AllocationBase!=first.AllocationBase||region.Type!=first.Type)return false;
        nonExecutable=nonExecutable&&!ExecutableProtection(region.Protect);
        const uint64_t next=uint64_t(reinterpret_cast<uintptr_t>(region.BaseAddress))+region.RegionSize;
        if(next<=at||next>(uint64_t(1)<<32))return false;
        at=static_cast<uintptr_t>(next<end?next:end);
    }
    return true;
}
inline bool ImageFacts(HMODULE module,uint32_t& timestamp,uint32_t& size)noexcept{
    IMAGE_DOS_HEADER dos{};IMAGE_NT_HEADERS32 nt{};const auto base=reinterpret_cast<uintptr_t>(module);
    if(!module||!ReadOwn(module,&dos,sizeof(dos))||dos.e_magic!=IMAGE_DOS_SIGNATURE||
       dos.e_lfanew<LONG(sizeof(dos))||dos.e_lfanew>16*1024*1024||
       !ReadOwn(reinterpret_cast<const void*>(base+uint32_t(dos.e_lfanew)),&nt,sizeof(nt))||
       nt.Signature!=IMAGE_NT_SIGNATURE||nt.FileHeader.Machine!=IMAGE_FILE_MACHINE_I386||
       nt.OptionalHeader.Magic!=IMAGE_NT_OPTIONAL_HDR32_MAGIC||!nt.OptionalHeader.SizeOfImage||
       uint64_t(base)+nt.OptionalHeader.SizeOfImage>(uint64_t(1)<<32))return false;
    timestamp=nt.FileHeader.TimeDateStamp;size=nt.OptionalHeader.SizeOfImage;return true;
}
inline bool DescribeTarget(void* address,size_t width,ObserverCore::Target& target,HMODULE& retained)noexcept{
    target={};retained=nullptr;MEMORY_BASIC_INFORMATION first{};bool nonExecutable=false;
    const auto at=reinterpret_cast<uintptr_t>(address);
    if(!InspectRegions(at,width,first,nonExecutable))return false;
    target.address=at;target.width=width;target.flags=ObserverCore::Measured|(nonExecutable?ObserverCore::NonExecutable:0u);
    if(first.Type==MEM_IMAGE){
        if(!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS,reinterpret_cast<LPCWSTR>(address),&retained)||
           reinterpret_cast<void*>(retained)!=first.AllocationBase||!ImageFacts(retained,target.imageTimestamp,target.imageSize))return false;
        target.allocationBase=reinterpret_cast<uintptr_t>(retained);target.allocationSize=target.imageSize;target.flags|=ObserverCore::Image;
    }else if(first.Type==MEM_PRIVATE){
        uint64_t base=0,size=0,generation=0;
        if(!LocalObserver().Owned(at,width,base,size,generation)||base!=reinterpret_cast<uintptr_t>(first.AllocationBase))return false;
        target.allocationBase=base;target.allocationSize=size;target.allocationGeneration=generation;target.flags|=ObserverCore::OwnedPrivate;
    }else return false;
    return ObserverCore::BoundedRange(target.address,target.width,target.allocationBase,target.allocationSize);
}

// Call ONLY immediately after a successful, existing VirtualAlloc in the
// reviewed writer. MEM_PRIVATE by itself is not ownership evidence.
inline void ObserveAllocation(void* base,size_t requestedSize)noexcept{
    PreserveLastError error;MEMORY_BASIC_INFORMATION first{};bool nonExecutable=false;
    const bool proved=base&&InspectRegions(reinterpret_cast<uintptr_t>(base),requestedSize,first,nonExecutable)&&
        first.Type==MEM_PRIVATE&&first.AllocationBase==base;
    LocalObserver().Allocation(reinterpret_cast<uintptr_t>(base),requestedSize,proved);
}
inline void ObserveReleaseBegin(void* base)noexcept{PreserveLastError error;LocalObserver().ReleaseBegin(reinterpret_cast<uintptr_t>(base));}
inline void ObserveReleaseEnd(void* base,BOOL released)noexcept{PreserveLastError error;LocalObserver().ReleaseEnd(reinterpret_cast<uintptr_t>(base),released!=FALSE);}
inline BOOL ObservedVirtualFree(void* base,SIZE_T size,DWORD type)noexcept{
    const DWORD before=GetLastError();
    if(size==0&&type==MEM_RELEASE)ObserveReleaseBegin(base);else LocalObserver().Unknown();
    SetLastError(before);
    const BOOL result=::VirtualFree(base,size,type);const DWORD after=GetLastError();
    if(size==0&&type==MEM_RELEASE)ObserveReleaseEnd(base,result);
    SetLastError(after);return result;
}

class WriteGuard {
public:
    WriteGuard()noexcept=default;
    WriteGuard(uint32_t writer,void* address,const void* intendedBytes,size_t width)noexcept{Begin(writer,address,intendedBytes,width);}
    WriteGuard(const WriteGuard&)=delete;WriteGuard& operator=(const WriteGuard&)=delete;
    ~WriteGuard(){
        PreserveLastError error;
        if(begun_&&!finished_)LocalObserver().Finish(ticket_,false,false);
        if(retained_)FreeLibrary(retained_);
    }
    void Begin(uint32_t writer,void* address,const void* intendedBytes,size_t width)noexcept{
        PreserveLastError error;
        if(begun_){LocalObserver().Unknown();return;}
        begun_=true;address_=address;width_=width;
        ObserverCore::Target target{};
        const bool described=width&&width<=intent_.size()&&DescribeTarget(address,width,target,retained_);
        const bool copied=described&&ReadOwn(intendedBytes,intent_.data(),width);
        if(!copied){LocalObserver().Unknown();finished_=true;return;}
        ticket_=LocalObserver().Begin(writer,target,intent_.data(),width);
    }
    // Existing private trampoline initialization may finish by sealing its new
    // page RX; existing image patches restore their original protection. Pass
    // the actual original API result in either case, never an assumed true.
    void Complete(bool protectionRestored)noexcept{
        PreserveLastError error;
        if(!begun_||finished_){LocalObserver().Unknown();return;}
        std::array<unsigned char,ObserverCore::maxWriteBytes> after{};
        const bool unchangedIntent=width_&&width_<=after.size()&&ReadOwn(address_,after.data(),width_)&&
            std::memcmp(after.data(),intent_.data(),width_)==0;
        LocalObserver().Finish(ticket_,protectionRestored,unchangedIntent);finished_=true;
    }
private:
    ObserverCore::Ticket ticket_{};HMODULE retained_=nullptr;void* address_=nullptr;size_t width_=0;
    std::array<unsigned char,ObserverCore::maxWriteBytes> intent_{};bool begun_=false,finished_=false;
};

inline int ReadSnapshot(ObserverCore::Snapshot* out,ObserverCore::Entry* entries,uint32_t capacity)noexcept{
    PreserveLastError error;if(!out||capacity>ObserverCore::maxEntries)return 0;
    return LocalObserver().Read(*out,entries,capacity)?1:0;
}
inline int Watch(uint64_t cookie,uint64_t epoch,ObserverCore::Revoke revoke,void* context,uint64_t* handle)noexcept{
    PreserveLastError error;if(!handle)return 0;return LocalObserver().Watch(cookie,epoch,revoke,context,*handle)?1:0;
}
inline void Unwatch(uint64_t handle)noexcept{PreserveLastError error;LocalObserver().Unwatch(handle);}
inline ObserverCore::Api MakeApi(const char* coverage,const uint32_t* writers,size_t writerCount)noexcept{
    ObserverCore::Api api;size_t i=0;if(coverage)for(;i<64&&coverage[i];++i)api.writerCoverageSHA256[i]=coverage[i];
    if(i!=64||coverage[64])api.writerCoverageSHA256[0]='\0';
    if(!writers||!writerCount||writerCount>api.writerIDs.size())api.writerCoverageSHA256[0]='\0';
    else{api.writerCount=static_cast<uint32_t>(writerCount);for(size_t j=0;j<writerCount;++j)api.writerIDs[j]=writers[j];}
    api.snapshot=&ReadSnapshot;api.watch=&Watch;api.unwatch=&Unwatch;return api;
}
} // namespace QqtMemoryPatchObservationV2
