#pragma once
#include "memory_window_v1.h"
#include "integrity15.h"

// Not a production hook. The existing Monitor owner supplies its persistent
// ModuleCache result and authenticated live-scope generation before and after.
// No new disk hash loop, external process handle, or arbitrary scan is added.
namespace QqtMemoryWindowV1 {
static_assert(sizeof(void*)==4,"This native adapter requires the original Windows x86 ABI");
inline Input FromVerifiedCache(const Context& c,const QqtIntegrity15::ModuleView& view,bool approvedProfile) {
    Input input;input.context=c;input.base=view.base;input.moduleVerified=view.verified;
    input.approvedProfile=approvedProfile;return input;
}
inline bool OwnImageReadable(uintptr_t address,size_t size) {
    if(!size || address<preferredBase || uint64_t(address)+size>uint64_t(preferredBase)+imageSize)return false;
    MEMORY_BASIC_INFORMATION p{};
    if(VirtualQuery(reinterpret_cast<const void*>(address),&p,sizeof(p))!=sizeof(p) || p.State!=MEM_COMMIT ||
        p.Type!=MEM_IMAGE || reinterpret_cast<uintptr_t>(p.AllocationBase)!=preferredBase ||
        (p.Protect&(PAGE_GUARD|PAGE_NOACCESS)) || uint64_t(address)+size>uint64_t(reinterpret_cast<uintptr_t>(p.BaseAddress))+p.RegionSize)return false;
    const DWORD protection=p.Protect&0xff;
    return protection==PAGE_READONLY || protection==PAGE_READWRITE || protection==PAGE_WRITECOPY ||
        protection==PAGE_EXECUTE_READ || protection==PAGE_EXECUTE_READWRITE || protection==PAGE_EXECUTE_WRITECOPY;
}
inline bool ReadOwnWindow(uintptr_t address,void* output,size_t size,size_t& count,void*) {
    count=0;bool fixed=false;
    for(const auto& window:windows)if(address==preferredBase+window.rva && size==window.width)fixed=true;
    if(!fixed || !output || !OwnImageReadable(address,size))return false;
    SIZE_T received=0;
    const bool read=ReadProcessMemory(GetCurrentProcess(),reinterpret_cast<const void*>(address),output,size,&received)!=FALSE;
    count=static_cast<size_t>(received);
    return read && received==size && OwnImageReadable(address,size);
}
inline std::string CommandMAC(const std::array<unsigned char,32>& key,const std::array<unsigned char,16>& identity,const std::string& command) {
    constexpr char domain[]="QQTang memorywindow command v1";QqtIntegrity15::MAC mac;
    return mac.Compute(key,identity,domain,sizeof(domain),command); // Exclude fixed /qqt prefix, as in old transport.
}
inline std::string NoticeMAC(const std::array<unsigned char,32>& key,const std::array<unsigned char,16>& identity,const std::string& notice) {
    constexpr char domain[]="QQTang memorywindow notice v1";QqtIntegrity15::MAC mac;
    return mac.Compute(key,identity,domain,sizeof(domain),notice);
}
} // namespace QqtMemoryWindowV1
