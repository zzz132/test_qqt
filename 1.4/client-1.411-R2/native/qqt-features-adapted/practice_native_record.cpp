#include "practice_native_record.h"

#include <windows.h>

// The only translation unit that knows the audited addresses and the __thiscall
// ABI. Everything else (gates, scope guard, readback) is header logic that the
// test can drive with an injected call.
namespace QqtPracticeNativeRecord {
namespace {

// 0x5a4069 and 0x5a35fb are __thiscall: `this` in ecx, arguments on the stack.
// Keep the x86 ABI on both LLVM-MinGW and MSVC. The test harness may map
// __thiscall to __cdecl before including this translation unit.
using EntryThunk = void (__thiscall*)(void*, int);
using SaveThunk = void (__thiscall*)(void*);

void RealInvoke(void* layer, int begin, void*) {
    reinterpret_cast<EntryThunk>(0x5a4069)(layer, begin);
}

void RealSave(void* layer, void*) {
    reinterpret_cast<SaveThunk>(0x5a35fb)(layer);
}

struct ImageRange {
    const unsigned char* data = nullptr;
    size_t size = 0;
    uint32_t base = 0;
};

ImageRange CurrentImage() {
    ImageRange range;
    HMODULE module = GetModuleHandleW(nullptr);
    if (!module) return range;
    auto* base = reinterpret_cast<const unsigned char*>(module);
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return range;
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE) return range;
    range.data = base;
    range.size = nt->OptionalHeader.SizeOfImage;
    range.base = nt->OptionalHeader.ImageBase;
    return range;
}
}  // namespace

// clientLayer is the global the retail thunks load before calling 0x5a4069.
void* Layer() { return reinterpret_cast<void*>(0x806a78); }

Result Begin(void* layer, const Gate& gate, Snapshot& after) {
    return Request(layer, gate, 1, &RealInvoke, after);
}

Result Stop(void* layer, const Gate& gate, Snapshot& after) {
    return Request(layer, gate, 0, &RealInvoke, after);
}

Result Save(void* layer, const Gate& gate, Snapshot& after) {
    return SaveNow(layer, gate, &RealSave, after);
}

bool VerifyLoadedImage(unsigned& entryCallers, unsigned& saveCallers) {
    entryCallers = saveCallers = 0;
    if (reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)) != 0x400000) return false;
    // Check bounded audited windows, never scan unreadable PE gaps or data for
    // accidental E8 bytes. Only these four native call sites are relevant.
    auto readable = [](uintptr_t address, size_t length) {
        const uintptr_t end = address + length;
        if (end < address) return false;
        while (address < end) {
            MEMORY_BASIC_INFORMATION region{};
            if (!VirtualQuery(reinterpret_cast<void*>(address), &region, sizeof(region)) ||
                region.State != MEM_COMMIT || (region.Protect & (PAGE_NOACCESS | PAGE_GUARD))) return false;
            const uintptr_t next = reinterpret_cast<uintptr_t>(region.BaseAddress) + region.RegionSize;
            if (next <= address) return false;
            address = next;
        }
        return true;
    };
    if (!readable(0x5a4069, EntryBytes)) return false;
    const ImageRange image = CurrentImage();
    if (!image.data) return false;
    if (!MatchesEntryWindow(image.data, image.size, image.base, 0x5a4069)) return false;
    const uintptr_t sites[] = {0x534092, 0x5340c2, 0x5a4092, 0x876a41};
    for (size_t i = 0; i < 4; ++i) {
        const uintptr_t site = sites[i];
        if (!readable(site, 5)) return false;
        const auto* bytes = reinterpret_cast<const unsigned char*>(site);
        int32_t relative = 0;
        std::memcpy(&relative, bytes + 1, sizeof(relative));
        const uint32_t destination = static_cast<uint32_t>(site + 5) + static_cast<uint32_t>(relative);
        if (bytes[0] != 0xe8 || destination != (i < 2 ? 0x5a4069u : 0x5a35fbu)) return false;
        if (i < 2) ++entryCallers; else ++saveCallers;
    }
    return entryCallers == 2 && saveCallers == 2;
}
}  // namespace QqtPracticeNativeRecord
