#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <vector>

#include "memory_patch_observer_win32_v2.h"

namespace QqtAdventureMaps {
// Client 5.2 otherwise skips the battlefield constructor for every map >=1700.
// Keep its original 1600 lower bound and enable only our isolated forest IDs.
inline constexpr uintptr_t gateRVA = 0x1b62d0;
inline constexpr unsigned char signature[]{0x81,0xf9,0xa4,0x06,0x00,0x00,0x73,0x5a};
inline void Word(std::vector<unsigned char>& out, uint32_t value) {
    for (unsigned i=0;i<4;++i) out.push_back(static_cast<unsigned char>(value>>(i*8)));
}
inline void Branch(std::vector<unsigned char>& out, uintptr_t base, uintptr_t target, unsigned char condition=0) {
    if (condition) { out.push_back(0x0f); out.push_back(condition); }
    else out.push_back(0xe9);
    Word(out, static_cast<uint32_t>(target-(base+out.size()+4)));
}
inline std::vector<unsigned char> Gate(uintptr_t base, uintptr_t accepted, uintptr_t skipped) {
    std::vector<unsigned char> out{0x81,0xf9,0xa4,0x06,0,0}; // cmp ecx,1700
    Branch(out,base,accepted,0x82); // jb, preserve original unsigned comparison
    out.insert(out.end(),{0x81,0xf9,0x08,0x07,0,0}); // cmp ecx,1800
    Branch(out,base,skipped,0x82);
    out.insert(out.end(),{0x81,0xf9,0x0c,0x07,0,0}); // cmp ecx,1804
    Branch(out,base,accepted,0x86); // jbe
    out.insert(out.end(),{0x81,0xf9,0x6c,0x07,0,0}); // cmp ecx,1900: event-only boss stage
    Branch(out,base,accepted,0x84); // je
    Branch(out,base,skipped);
    return out;
}
inline bool Install() {
    static bool installed=false;
    if (installed) return true;
    auto* client=reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(client)!=0x400000) return false;
    auto* gate=client+gateRVA;
    if (std::memcmp(gate,signature,sizeof(signature))) return false;
    auto* page=static_cast<unsigned char*>(VirtualAlloc(nullptr,4096,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    if (!page) return false;
    QqtMemoryPatchObservationV2::ObserveAllocation(page, 4096);
    const auto code=Gate(reinterpret_cast<uintptr_t>(page),reinterpret_cast<uintptr_t>(gate+8),reinterpret_cast<uintptr_t>(client+0x1b6332));
    QqtMemoryPatchObservationV2::WriteGuard pageObservation(6, page, code.data(), code.size());
    std::memcpy(page,code.data(),code.size());
    DWORD old=0;
    if (!VirtualProtect(page,4096,PAGE_EXECUTE_READ,&old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(page,0,MEM_RELEASE); return false; }
    FlushInstructionCache(GetCurrentProcess(),page,code.size());
    pageObservation.Complete(true);
    std::vector<unsigned char> patch;
    Branch(patch,reinterpret_cast<uintptr_t>(gate),reinterpret_cast<uintptr_t>(page));
    patch.resize(sizeof(signature),0x90);
    QqtMemoryPatchObservationV2::WriteGuard observation(6, gate, patch.data(), patch.size());
    if (!VirtualProtect(gate,patch.size(),PAGE_EXECUTE_READWRITE,&old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(page,0,MEM_RELEASE); return false; }
    std::memcpy(gate,patch.data(),patch.size());
    FlushInstructionCache(GetCurrentProcess(),gate,patch.size());
    DWORD unused=0; const BOOL observationRestored = VirtualProtect(gate,patch.size(),old,&unused);
    observation.Complete(observationRestored != FALSE);
    installed=true;
    return true;
}
}
