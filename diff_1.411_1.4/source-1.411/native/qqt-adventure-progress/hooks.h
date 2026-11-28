#pragma once
#include "progress.h"
#include "../qqt-features/memory_patch_observer_win32_v2.h"

// Included after the feature module's writeCode helper. This shared adapter
// is used by both native variants; all installation runs on the UI thread.
namespace QqtAdventureProgress {
using PveReader = LONG (__stdcall*)(void*, uint32_t, PveData*);
using PercentageReader = float (__thiscall*)(void*, uint32_t);
static PveReader originalPveReader = nullptr;
static PercentageReader originalPercentageReader = nullptr;
static bool installed = false;

static LONG __stdcall readPve(void* self, uint32_t value, PveData* output) {
    const uint32_t legacyValue = value < legacyMaximum ? value : legacyMaximum;
    const LONG result = originalPveReader(self, legacyValue, output);
    if (result >= 0 && output && value >= points[31]) *output = extendedStats[level(value) - 31];
    return result;
}

static float __fastcall readPercentage(void* self, void*, uint32_t value) {
    return value >= legacyMaximum ? percentage(value) : originalPercentageReader(self, value);
}

static bool readable(const void* address, size_t size) {
    MEMORY_BASIC_INFORMATION memory = {};
    if (!address || !VirtualQuery(address, &memory, sizeof(memory)) ||
        memory.State != MEM_COMMIT || memory.Protect & (PAGE_NOACCESS | PAGE_GUARD)) return false;
    const uintptr_t start = reinterpret_cast<uintptr_t>(address);
    const uintptr_t end = reinterpret_cast<uintptr_t>(memory.BaseAddress) + memory.RegionSize;
    return start <= end && size <= end - start;
}

static bool install() {
    if (installed) return true;
    if (reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)) != 0x400000) return false;
    // The verified Python wrapper resolves this exact interface through the
    // root's stdcall slot 0x14, then calls stdcall slot 0x310 with (this,
    // courage, &24-byte-PVEDATA). Validate the actual call and struct copy.
    const unsigned char wrapper[] = {0x55,0x8b,0xec,0x83,0xec,0x5c};
    const unsigned char getter[] = {0xff,0x92,0x10,0x03,0x00,0x00};
    const unsigned char actorGetter[] = {0xff,0x91,0x10,0x03,0x00,0x00};
    const unsigned char copy[] = {0xb9,0x06,0x00,0x00,0x00,0x8d,0x75,0xe8};
    const unsigned char guid[] = {0x17,0xf7,0x73,0x60,0xb7,0x85,0x9b,0x42,
                                 0x8f,0x5a,0x91,0xa5,0xa5,0x46,0x01,0x8e};
    const unsigned char percentEntry[] = {0xb8,0x98,0xcd,0x65,0x00};
    if (!readable(reinterpret_cast<void*>(0x54cd50), sizeof(wrapper)) ||
        !readable(reinterpret_cast<void*>(0x54cdb4), sizeof(getter)) ||
        !readable(reinterpret_cast<void*>(0x5a85e2), sizeof(actorGetter)) ||
        !readable(reinterpret_cast<void*>(0x54cdce), sizeof(copy)) ||
        !readable(reinterpret_cast<void*>(0x79a908), sizeof(guid)) ||
        !readable(reinterpret_cast<void*>(0x602f9b), sizeof(percentEntry)) ||
        !readable(reinterpret_cast<void*>(0x7faf04), sizeof(void*)) ||
        memcmp(reinterpret_cast<void*>(0x54cd50), wrapper, sizeof(wrapper)) ||
        memcmp(reinterpret_cast<void*>(0x54cdb4), getter, sizeof(getter)) ||
        memcmp(reinterpret_cast<void*>(0x5a85e2), actorGetter, sizeof(actorGetter)) ||
        memcmp(reinterpret_cast<void*>(0x54cdce), copy, sizeof(copy)) ||
        memcmp(reinterpret_cast<void*>(0x79a908), guid, sizeof(guid)) ||
        memcmp(reinterpret_cast<void*>(0x602f9b), percentEntry, sizeof(percentEntry))) return false;

    void* root = *reinterpret_cast<void**>(0x7faf04);
    if (!readable(root, sizeof(void*))) return false;
    auto** rootTable = *reinterpret_cast<void***>(root);
    if (!readable(rootTable, 0x18) || !readable(rootTable[0x14 / 4], 1)) return false;
    using Resolve = LONG (__stdcall*)(void*, const void*, void**);
    void* room = nullptr;
    const LONG resolved = reinterpret_cast<Resolve>(rootTable[0x14 / 4])(
        root, reinterpret_cast<void*>(0x79a908), &room);
    if (resolved < 0 || !readable(room, sizeof(void*))) return false;
    auto** table = *reinterpret_cast<void***>(room);
    if (!readable(table, 0x314) || !readable(table[0x310 / 4], 1)) return false;

    // The first five bytes are exactly one MOV-immediate instruction, so the
    // original percentage routine can be called via a relocated trampoline
    // without copying relative instructions or its SEH prologue helper.
    auto* trampoline = static_cast<unsigned char*>(VirtualAlloc(nullptr, 10,
        MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE));
    if (!trampoline) return false;
    QqtMemoryPatchObservationV2::ObserveAllocation(trampoline, 10);
    unsigned char observedTrampoline[10]{};
    memcpy(observedTrampoline, percentEntry, 5); observedTrampoline[5] = 0xe9;
    const int32_t observedResume = static_cast<int32_t>(0x602fa0 - reinterpret_cast<uintptr_t>(trampoline) - 10);
    memcpy(observedTrampoline + 6, &observedResume, 4);
    QqtMemoryPatchObservationV2::WriteGuard trampolineObservation(24, trampoline, observedTrampoline, sizeof(observedTrampoline));
    memcpy(trampoline, percentEntry, 5);
    trampoline[5] = 0xe9;
    const int32_t resume = static_cast<int32_t>(0x602fa0 - reinterpret_cast<uintptr_t>(trampoline) - 10);
    memcpy(trampoline + 6, &resume, 4);
    FlushInstructionCache(GetCurrentProcess(), trampoline, 10);
    DWORD unused = 0;
    if (!VirtualProtect(trampoline, 10, PAGE_EXECUTE_READ, &unused)) {
        QqtMemoryPatchObservationV2::ObservedVirtualFree(trampoline, 0, MEM_RELEASE);
        return false;
    }
    trampolineObservation.Complete(true);
    originalPveReader = reinterpret_cast<PveReader>(table[0x310 / 4]);
    originalPercentageReader = reinterpret_cast<PercentageReader>(trampoline);
    unsigned char jump[5] = {0xe9};
    const int32_t target = static_cast<int32_t>(reinterpret_cast<uintptr_t>(&readPercentage) - 0x602fa0);
    memcpy(jump + 1, &target, 4);
    auto reader = &readPve;
    if (!writeCode(reinterpret_cast<void*>(0x602f9b), jump, 5)) {
        QqtMemoryPatchObservationV2::ObservedVirtualFree(trampoline, 0, MEM_RELEASE);
        originalPveReader = nullptr;
        originalPercentageReader = nullptr;
        return false;
    }
    if (!writeCode(table + 0x310 / 4, &reader, sizeof(reader))) {
        // The UI thread has not returned to any reader yet. Keep the
        // trampoline allocated if a rare rollback failure leaves the jump.
        if (writeCode(reinterpret_cast<void*>(0x602f9b), percentEntry, 5)) {
            QqtMemoryPatchObservationV2::ObservedVirtualFree(trampoline, 0, MEM_RELEASE);
            originalPveReader = nullptr;
            originalPercentageReader = nullptr;
        }
        return false;
    }
    installed = true;
    return true;
}
}
