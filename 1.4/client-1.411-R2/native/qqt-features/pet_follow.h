#pragma once
#include <windows.h>
#include <cstddef>
#include <cstdint>
#include <cstring>

#include "memory_patch_observer_win32_v2.h"

namespace QqtPetFollow {
// Logical game pixels, before any 800x600 -> window-size transform. These
// operands belong only to CPet's constructor, idle target and follow-state
// decision. All pet models and all eight owners use the same native code.
// Square-distance comparisons scale by 1.5^2; changing them by 1.5 alone
// would shorten the requested increase.
struct Patch {
    uint32_t rva;
    unsigned char bytes[7];
    uint8_t length, operand, width;
    uint32_t replacement;
};
inline constexpr Patch patches[] = {
    {0x50bc4, {0xc7,0x42,0x28,0x32,0,0,0}, 7,3,4,75},
    {0x515c3, {0x83,0xea,0x14}, 3,2,1,30},
    {0x515e4, {0x83,0xc1,0x14}, 3,2,1,30},
    {0x515fb, {0x83,0xc1,0x14}, 3,2,1,30},
    {0x51610, {0x83,0xc1,0x14}, 3,2,1,30},
    {0x51b11, {0x81,0x7d,0x08,0x10,0x0e,0,0}, 7,3,4,8100},
    {0x51b1a, {0x81,0x7d,0x08,0x10,0x27,0,0}, 7,3,4,22500},
    {0x51b4f, {0x81,0x7d,0x08,0x10,0x27,0,0}, 7,3,4,22500},
    {0x51b9f, {0x81,0x7d,0x08,0x40,0x06,0,0}, 7,3,4,3600},
    {0x51bda, {0x81,0x7d,0x08,0x90,0x01,0,0}, 7,3,4,900},
};

inline bool Apply(unsigned char* image, size_t imageSize) {
    if (!image) return false;
    bool allOriginal=true, allUpdated=true;
    for (const auto& patch : patches) {
        if (patch.rva+patch.length>imageSize) return false;
        const auto* code=image+patch.rva;
        unsigned char updated[7];
        std::memcpy(updated,patch.bytes,sizeof(updated));
        std::memcpy(updated+patch.operand,&patch.replacement,patch.width);
        allOriginal=allOriginal && !std::memcmp(code,patch.bytes,patch.length);
        allUpdated=allUpdated && !std::memcmp(code,updated,patch.length);
    }
    if (allUpdated) return true;
    if (!allOriginal) return false;
    const auto begin=patches[0].rva;
    const auto& last=patches[sizeof(patches)/sizeof(patches[0])-1];
    const size_t length=last.rva+last.length-begin;
    QqtMemoryPatchObservationV2::WriteGuard observations[sizeof(patches) / sizeof(patches[0])];
    for (size_t i = 0; i < sizeof(patches) / sizeof(patches[0]); ++i) {
        const auto& patch = patches[i];
        observations[i].Begin(14, image + patch.rva + patch.operand, &patch.replacement, patch.width);
    }
    DWORD old=0;
    // Protect the complete checked span before the first write, so a failed
    // protection request cannot leave a partially changed follow algorithm.
    if (!VirtualProtect(image+begin,length,PAGE_EXECUTE_READWRITE,&old)) return false;
    for (const auto& patch : patches)
        std::memcpy(image+patch.rva+patch.operand,&patch.replacement,patch.width);
    FlushInstructionCache(GetCurrentProcess(),image+begin,length);
    DWORD unused=0;
    const BOOL observationRestored = VirtualProtect(image+begin,length,old,&unused);
    for (auto& observation : observations) observation.Complete(observationRestored != FALSE);
    return true;
}

inline bool Install() {
    auto* image=reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(image)!=0x400000) return false;
    const auto* dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(image);
    if (dos->e_magic!=IMAGE_DOS_SIGNATURE || dos->e_lfanew<0 || dos->e_lfanew>0x1000) return false;
    const auto* nt=reinterpret_cast<const IMAGE_NT_HEADERS32*>(image+dos->e_lfanew);
    if (nt->Signature!=IMAGE_NT_SIGNATURE || nt->FileHeader.Machine!=IMAGE_FILE_MACHINE_I386 ||
        nt->OptionalHeader.Magic!=IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    return Apply(image,nt->OptionalHeader.SizeOfImage);
}
}
