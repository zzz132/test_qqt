#pragma once
#include "authenticated_request.h"
#include <atomic>
#include "../qqt-features/memory_patch_observer_win32_v2.h"
namespace QqtShopAuth {
// Verified cdecl: all callers remove 0x30 bytes. The thunk 1e4c jumps to ba3f.
// Arguments 6..12 construct the exact 14-byte header before QQTEA encryption.
using Framer=int(__cdecl*)(const void*,void*,uint32_t*,const unsigned char*,uint32_t,uint32_t,uint32_t,uint32_t,uint32_t,uint32_t,uint32_t,uint32_t);
inline std::atomic<Framer> originalFramer{nullptr};
inline std::array<unsigned char,14> InnerHeader(uint32_t command,uint32_t unknown,uint32_t sequence,uint32_t routeHi,uint32_t routeLo,uint32_t marker,uint32_t section){
    std::array<unsigned char,14> h{};BE(h.data(),command,2);BE(h.data()+2,unknown,2);BE(h.data()+4,sequence,4);
    h[8]=static_cast<unsigned char>(routeHi);h[9]=static_cast<unsigned char>(routeLo);BE(h.data()+10,marker,2);BE(h.data()+12,section,2);return h;
}
inline int __cdecl Frame(const void* st,void* output,uint32_t* outputLength,const unsigned char* body,uint32_t length,uint32_t command,uint32_t unknown,uint32_t sequence,uint32_t routeHi,uint32_t routeLo,uint32_t marker,uint32_t section){
    const auto original=originalFramer.load(std::memory_order_acquire);if(!original)return 0;
    if(!Eligible(command))return original(st,output,outputLength,body,length,command,unknown,sequence,routeHi,routeLo,marker,section);
    try {
        if(!body||length>0x7f2)return 0;
        std::vector<unsigned char> signedBody(length+72);std::memcpy(signedBody.data(),body,length);
        const auto inner=InnerHeader(command,unknown,sequence,routeHi,routeLo,marker,section);
        // Authentication kind is the executed wire command at this generic
        // boundary; no native descriptor layout or schema is guessed.
        if(!Adapter::Instance().Rewrite(signedBody.data(),&length,inner.data(),command)){if(outputLength)*outputLength=0;return 0;}
        return original(st,output,outputLength,signedBody.data(),length,command,unknown,sequence,routeHi,routeLo,marker,section);
    }catch(...){if(outputLength)*outputLength=0;return 0;}
}
inline SRWLOCK installLock=SRWLOCK_INIT;
inline QqtMemoryPatchObservationV2::WriteGuard* pendingWrite=nullptr;
inline unsigned char* hookEntry=nullptr;
inline std::array<unsigned char,5> intendedPatch{};
// Native preparation allocates and records intent while normal threads run.
// The external login helper performs the five-byte write with every current
// client thread suspended, then calls Finish after all threads are resumed.
inline bool Prepare(Framer target){
    Lock held(installLock);if(pendingWrite||!target)return false;
    auto* module=reinterpret_cast<unsigned char*>(GetModuleHandleW(L"NetCenter.dll"));if(!module)return false;
    auto* dos=reinterpret_cast<IMAGE_DOS_HEADER*>(module);if(dos->e_magic!=IMAGE_DOS_SIGNATURE||dos->e_lfanew<=0||dos->e_lfanew>4096)return false;
    auto* nt=reinterpret_cast<IMAGE_NT_HEADERS32*>(module+dos->e_lfanew);
    if(nt->Signature!=IMAGE_NT_SIGNATURE||nt->OptionalHeader.Magic!=IMAGE_NT_OPTIONAL_HDR32_MAGIC||nt->OptionalHeader.SizeOfImage<0xbb00)return false;
    auto* entry=module+0x1e4c;int32_t relative=0;std::memcpy(&relative,entry+1,4);
    constexpr unsigned char signature[]={0x55,0x8b,0xec,0x81,0xec,0x10,0x08,0,0,0x83,0x7d,0x14,0,0x56,0x57};
    if(entry[0]!=0xe9||std::memcmp(module+0xba3f,signature,sizeof(signature)))return false;
    const auto destination=entry+5+relative;
    if(destination!=module+0xba3f&&destination!=reinterpret_cast<unsigned char*>(target))return false;
    intendedPatch={0xe9,0,0,0,0};const uint32_t displacement=static_cast<uint32_t>(reinterpret_cast<uintptr_t>(target)-reinterpret_cast<uintptr_t>(entry+5));std::memcpy(intendedPatch.data()+1,&displacement,4);
    hookEntry=entry;originalFramer.store(reinterpret_cast<Framer>(module+0xba3f),std::memory_order_release);
    if(destination==reinterpret_cast<unsigned char*>(target))return true;
    pendingWrite=new QqtMemoryPatchObservationV2::WriteGuard(2,entry,intendedPatch.data(),intendedPatch.size());
    return true;
}
inline bool Finish(bool accepted){
    Lock held(installLock);
    const bool actual=accepted&&hookEntry&&std::memcmp(hookEntry,intendedPatch.data(),intendedPatch.size())==0;
    if(pendingWrite){pendingWrite->Complete(actual);delete pendingWrite;pendingWrite=nullptr;}
    return actual;
}
}
