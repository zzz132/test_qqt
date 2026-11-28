#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <cstdio>

#include "memory_patch_observer_win32_v2.h"

namespace QqtFelineAnimation {
template<class T> static T& Field(void* p, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+offset);
}
using Tick = void (__thiscall*)(void*, int);
static Tick originalTick = nullptr;

// CPet::Tick passes 1.5 * real elapsed milliseconds to its animation object.
// Store durations in that clock's units. Only the four new species, at lv4+,
// use these timings; the common initial model100 and all legacy pets retain theirs.
// Retail SetType stores the packed model at +0x10, NOT type/level at +8/+12.
// Native CPet movement uses action 4; action 2 is not its walk animation.
inline int Duration(unsigned packedModel, unsigned action) {
    unsigned model=(packedModel>>8)&0xffff;
    if ((packedModel&0xff0000ffu)!=0x24000001u || (action!=1 && action!=4)) return 0;
    if (model>=40000 && model<43000) {
        static unsigned timings[1000][2] = {};
        const unsigned index=(model-40000)/3;
        if (!timings[index][0]) {
            char section[32]; std::snprintf(section,sizeof(section),"Pet%u",33000+index);
            unsigned idle=GetPrivateProfileIntA(section,"IdleMS",125,".\\config\\PetCfg.ini");
            unsigned walk=GetPrivateProfileIntA(section,"WalkMS",100,".\\config\\PetCfg.ini");
            timings[index][0]=(idle>=30&&idle<=1000)?idle:125;
            timings[index][1]=(walk>=30&&walk<=1000)?walk:100;
        }
        return int((timings[index][action==1?0:1]*3+1)/2);
    }
    if (model<131 || model>138) return 0;
    return action==1 ? 188 : 150; // 125ms idle / 100ms walk, six frames per direction.
}

static void Configure(void* pet) {
    if (!pet) return;
    const auto model=Field<std::uint32_t>(pet,0x10);
    if (!Duration(model,1)) return;
    auto* sprite=Field<void*>(pet,0x20);
    if (!sprite) return;
    for (unsigned action=1; action<=4; action+=3) {
        auto* animation=Field<void*>(sprite,0x40+4*action);
        if (animation) Field<int>(animation,0x18)=Duration(model,action);
    }
}

static void __fastcall Update(void* pet, void*, int elapsed) {
    Configure(pet);
    originalTick(pet,elapsed);
    // State changes can lazily create the walk animation during the native tick.
    Configure(pet);
}

static bool Install() {
    if (originalTick) return true;
    if (reinterpret_cast<std::uintptr_t>(GetModuleHandleW(nullptr))!=0x400000) return false;
    constexpr std::uintptr_t site=0x451120;
    const unsigned char entry[]={0x55,0x8b,0xec,0x83,0xec,0x70};
    const unsigned char clock[]={0xdb,0x45,0x08,0xdc,0x0d,0x80,0x91,0x79,0x00};
    const unsigned char durationGetter[]={0x8b,0x45,0xfc,0x8b,0x40,0x18};
    if (std::memcmp(reinterpret_cast<void*>(site),entry,sizeof(entry)) ||
        std::memcmp(reinterpret_cast<void*>(0x451309),clock,sizeof(clock)) ||
        std::memcmp(reinterpret_cast<void*>(0x42732c),durationGetter,sizeof(durationGetter)) ||
        *reinterpret_cast<const double*>(0x799180)!=1.5) return false;
    // Six whole position-independent prologue bytes; resume immediately after them.
    auto* trampoline=static_cast<unsigned char*>(VirtualAlloc(nullptr,11,MEM_COMMIT|MEM_RESERVE,PAGE_EXECUTE_READWRITE));
    if (!trampoline) return false;
    QqtMemoryPatchObservationV2::ObserveAllocation(trampoline, 11);
    unsigned char observedTrampoline[11]{};
    std::memcpy(observedTrampoline, entry, 6); observedTrampoline[6] = 0xe9;
    const auto observedBack = static_cast<std::uint32_t>(site + 6 - reinterpret_cast<std::uintptr_t>(trampoline) - 11);
    std::memcpy(observedTrampoline + 7, &observedBack, 4);
    QqtMemoryPatchObservationV2::WriteGuard trampolineObservation(9, trampoline, observedTrampoline, sizeof(observedTrampoline));
    std::memcpy(trampoline,entry,6); trampoline[6]=0xe9;
    auto relative=static_cast<std::uint32_t>(site+6-reinterpret_cast<std::uintptr_t>(trampoline)-11);
    std::memcpy(trampoline+7,&relative,4);
    DWORD old=0;
    if (!VirtualProtect(trampoline,11,PAGE_EXECUTE_READ,&old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(trampoline,0,MEM_RELEASE); return false; }
    FlushInstructionCache(GetCurrentProcess(),trampoline,11);
    trampolineObservation.Complete(true);
    unsigned char observedPatch[6] = {0xe9, 0, 0, 0, 0, 0x90};
    const auto observedForward = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(&Update) - site - 5);
    std::memcpy(observedPatch + 1, &observedForward, 4);
    QqtMemoryPatchObservationV2::WriteGuard observation(9, reinterpret_cast<void*>(site), observedPatch, sizeof(observedPatch));
    if (!VirtualProtect(reinterpret_cast<void*>(site),6,PAGE_EXECUTE_READWRITE,&old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(trampoline,0,MEM_RELEASE); return false; }
    unsigned char patch[6]={0xe9,0,0,0,0,0x90};
    relative=static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(&Update)-site-5);
    std::memcpy(patch+1,&relative,4);
    originalTick=reinterpret_cast<Tick>(trampoline);
    std::memcpy(reinterpret_cast<void*>(site),patch,6);
    FlushInstructionCache(GetCurrentProcess(),reinterpret_cast<void*>(site),6);
    DWORD unused=0; const BOOL observationRestored = VirtualProtect(reinterpret_cast<void*>(site),6,old,&unused);
    observation.Complete(observationRestored != FALSE);
    return true;
}
}
