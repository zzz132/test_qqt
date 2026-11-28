#pragma once
// Narrow optional IAT inspection. It only describes a local module slot;
// callers use their own independent transaction, after the ordinary hooks.
#include <winsock2.h>
#include <windows.h>
#include <cstring>

namespace QqtUDPRecovery {
template<class Pending>
bool AppendWS2AsyncSelectImport(HMODULE module, Pending& pending, ULONG_PTR replacement) {
    if (!module || sizeof(ULONG_PTR) != 4 || !replacement) return false;
    auto* base = reinterpret_cast<unsigned char*>(module);
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE || dos->e_lfanew <= 0 || dos->e_lfanew > 4096) return false;
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->FileHeader.Machine != IMAGE_FILE_MACHINE_I386 ||
        nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    const auto size = nt->OptionalHeader.SizeOfImage;
    const auto dir = nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT];
    if (!dir.VirtualAddress || dir.VirtualAddress >= size || dir.Size > size - dir.VirtualAddress) return false;
    const auto stringAt = [&](DWORD rva) -> const char* {
        if (rva >= size) return nullptr;
        const auto* start = reinterpret_cast<const char*>(base + rva);
        return std::memchr(start, 0, size - rva) ? start : nullptr;
    };
    const auto* descriptors = reinterpret_cast<const IMAGE_IMPORT_DESCRIPTOR*>(base + dir.VirtualAddress);
    ULONG_PTR* selected = nullptr;
    ULONG_PTR original = 0;
    bool terminated = false;
    for (size_t n = 0; n < dir.Size / sizeof(*descriptors); ++n) {
        const auto& d = descriptors[n];
        if (!d.Name) { terminated = true; break; }
        const char* library = stringAt(d.Name);
        if (!library) return false;
        if (_stricmp(library, "WS2_32.dll")) continue;
        if (!d.OriginalFirstThunk || d.OriginalFirstThunk >= size || !d.FirstThunk || d.FirstThunk >= size ||
            d.OriginalFirstThunk % alignof(ULONG_PTR) || d.FirstThunk % alignof(ULONG_PTR)) return false;
        auto* names = reinterpret_cast<const IMAGE_THUNK_DATA*>(base + d.OriginalFirstThunk);
        auto* slots = reinterpret_cast<IMAGE_THUNK_DATA*>(base + d.FirstThunk);
        const DWORD high = d.FirstThunk > d.OriginalFirstThunk ? d.FirstThunk : d.OriginalFirstThunk;
        const size_t limit = (size - high) / sizeof(*names);
        bool thunkTerminated = false;
        for (size_t i = 0; i < limit; ++i) {
            const auto name = names[i].u1.AddressOfData;
            if (!name) { thunkTerminated = true; break; }
            const bool ordinal = IMAGE_SNAP_BY_ORDINAL(name) != 0;
            const char* function = nullptr;
            if (!ordinal) {
                if (name >= size || size - name < 3) return false;
                function = stringAt(static_cast<DWORD>(name) + 2);
                if (!function) return false;
            }
            if (!((ordinal && IMAGE_ORDINAL(name) == 101) ||
                  (!ordinal && !std::strcmp(function, "WSAAsyncSelect")))) continue;
            if (selected) return false; // Never partially instrument ambiguous duplicates.
            original = slots[i].u1.Function;
            if (original != reinterpret_cast<ULONG_PTR>(&::WSAAsyncSelect) && original != replacement) return false;
            selected = &slots[i].u1.Function;
        }
        if (!thunkTerminated) return false;
    }
    if (!terminated || !selected) return false;
    pending.push_back({selected, original, replacement});
    return true;
}
} // namespace QqtUDPRecovery
