#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <cwchar>

// Only four native item-action call sites are intercepted. Raw keyboard state,
// numeric item actions, chat, movement and clipboard handling remain native.
#include "memory_patch_observer_win32_v2.h"

namespace QqtItemKeys {
#ifdef QQT_ITEM_KEYS_TEST
inline constexpr uintptr_t imageBase = 0x14000000;
#else
inline constexpr uintptr_t imageBase = 0x400000;
#endif
inline constexpr uintptr_t Address(uintptr_t retail) { return retail - 0x400000 + imageBase; }
struct Site {
    uintptr_t scan;
    uintptr_t call;
    unsigned char action;
    unsigned char field;
    unsigned char key;
    unsigned char bit;
};
inline constexpr Site sites[] = {
    {Address(0x5a4e50), Address(0x5a4e67), 15, 0x5d, 0x2c, 1}, // Z
    {Address(0x5a4e77), Address(0x5a4e8e), 16, 0x5e, 0x2d, 2}, // X
    {Address(0x5a4e9e), Address(0x5a4eb5), 17, 0x5f, 0x2e, 4}, // C
    {Address(0x5a4ceb), Address(0x5a4d02), 6, 0x54, 0x1d, 8}, // Ctrl smart use
};
inline constexpr uintptr_t pressAddress = Address(0x5a5285);
inline constexpr uintptr_t releaseAddress = Address(0x5a52a1);
inline constexpr unsigned char pressCode[] = {
    0x8b,0x44,0x24,0x04,0x03,0xc1,0x32,0xc9,0x38,0x48,0x2d,0x74,0x09,
    0xc6,0x40,0x0c,0x01,0x88,0x48,0x2d,0xeb,0x03,0x88,0x48,0x0c,0xc2,0x04,0x00};
inline constexpr unsigned char releaseCode[] = {
    0x8b,0x44,0x24,0x04,0x03,0xc1,0xc6,0x40,0x2d,0x01,0x80,0x60,0x0c,0x00,0xc2,0x04,0x00};
inline bool installed = false;
inline volatile LONG disabled = 0;
inline wchar_t configPath[MAX_PATH] = {};
using Action = void (__thiscall*)(void*, int);
using Protect = BOOL (WINAPI*)(LPVOID, SIZE_T, DWORD, PDWORD);

inline int Mask() { return static_cast<int>(InterlockedCompareExchange(&disabled, 0, 0)); }

inline void __fastcall Press(void* input, void*, int action) {
    const auto* data = static_cast<const unsigned char*>(input);
    for (const auto& site : sites) {
        // A custom smart-use binding must keep working even when Ctrl is off.
        if (action == site.action && (Mask() & site.bit) &&
            (data[site.field] == site.key || (site.bit == 8 && data[site.field] == 0x9d))) {
            reinterpret_cast<Action>(releaseAddress)(input, action);
            return;
        }
    }
    reinterpret_cast<Action>(pressAddress)(input, action);
}

inline bool Verify(unsigned char* image) {
    if (reinterpret_cast<uintptr_t>(image) != imageBase) return false;
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(image);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE || dos->e_lfanew < 0 || dos->e_lfanew > 0x1000) return false;
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(image + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->FileHeader.Machine != IMAGE_FILE_MACHINE_I386 ||
        nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC ||
        nt->OptionalHeader.SizeOfImage < 0x1a5300) return false;
    if (memcmp(reinterpret_cast<const void*>(pressAddress), pressCode, sizeof(pressCode)) ||
        memcmp(reinterpret_cast<const void*>(releaseAddress), releaseCode, sizeof(releaseCode))) return false;
    for (const auto& site : sites) {
        const unsigned char scan[] = {0x0f, 0xb6, 0x46, site.field};
        const unsigned char prefix[] = {0x6a, site.action, 0x8b, 0xce, 0xe8};
        if (memcmp(reinterpret_cast<const void*>(site.scan), scan, sizeof(scan)) ||
            memcmp(reinterpret_cast<const void*>(site.call - 4), prefix, sizeof(prefix))) return false;
        int32_t delta = 0;
        memcpy(&delta, reinterpret_cast<const void*>(site.call + 1), sizeof(delta));
        if (site.call + 5 + delta != pressAddress) return false;
    }
    return true;
}

inline bool InstallAt(unsigned char* image, Protect protect = &VirtualProtect) {
    if (installed) return true;
    if (!Verify(image)) return false;
    // All four sites share one page. Acquire protection before writing any;
    // retain original bytes until the original protection is restored.
    auto* begin = reinterpret_cast<unsigned char*>(Address(0x5a4d02));
    constexpr SIZE_T length = 0x5a4eb5 + 5 - 0x5a4d02;
    unsigned char original[4][5];
    for (size_t i = 0; i < 4; ++i)
        memcpy(original[i], reinterpret_cast<const void*>(sites[i].call), 5);
    QqtMemoryPatchObservationV2::WriteGuard observations[4];
    for (size_t i = 0; i < 4; ++i) {
        unsigned char intended[5]; memcpy(intended, original[i], sizeof(intended));
        const int32_t delta = static_cast<int32_t>(reinterpret_cast<uintptr_t>(&Press) - sites[i].call - 5);
        memcpy(intended + 1, &delta, sizeof(delta));
        observations[i].Begin(16, reinterpret_cast<void*>(sites[i].call), intended, sizeof(intended));
    }
    DWORD old = 0;
    if (!protect(begin, length, PAGE_EXECUTE_READWRITE, &old)) return false;
    for (const auto& site : sites) {
        const int32_t delta = static_cast<int32_t>(reinterpret_cast<uintptr_t>(&Press) - site.call - 5);
        memcpy(reinterpret_cast<void*>(site.call + 1), &delta, sizeof(delta));
    }
    FlushInstructionCache(GetCurrentProcess(), begin, length);
    DWORD unused = 0;
    if (!protect(begin, length, old, &unused)) {
        for (size_t i = 0; i < 4; ++i)
            memcpy(reinterpret_cast<void*>(sites[i].call), original[i], 5);
        FlushInstructionCache(GetCurrentProcess(), begin, length);
        protect(begin, length, old, &unused);
        return false;
    }
    for (auto& observation : observations) observation.Complete(true);
    installed = true;
    return true;
}

inline void LoadPreference() {
    const unsigned value = GetPrivateProfileIntW(L"input", L"disabled_item_keys", 0, configPath);
    InterlockedExchange(&disabled, value <= 15 ? static_cast<LONG>(value) : 0);
}

inline bool Install() {
    if (installed) return true;
    wchar_t path[MAX_PATH] = {};
    const DWORD length = GetModuleFileNameW(nullptr, path, MAX_PATH);
    wchar_t* slash = length && length < MAX_PATH ? wcsrchr(path, L'\\') : nullptr;
    if (!slash || size_t(slash - path) + 18 >= MAX_PATH) return false;
    wcscpy_s(slash + 1, MAX_PATH - (slash + 1 - path), L"qqt-features.ini");
    if (!InstallAt(reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr)))) return false;
    wcscpy_s(configPath, MAX_PATH, path);
    LoadPreference();
    return true;
}

inline bool SetMask(int mask) {
    if (mask < 0 || mask > 15 || !Install() || !configPath[0]) return false;
    wchar_t text[4] = {};
    swprintf_s(text, 4, L"%d", mask);
    if (!WritePrivateProfileStringW(L"input", L"disabled_item_keys", text, configPath)) return false;
    InterlockedExchange(&disabled, mask);
    return true;
}
} // namespace QqtItemKeys
