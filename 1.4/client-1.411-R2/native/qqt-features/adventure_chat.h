#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <string>

#include "memory_patch_observer_win32_v2.h"

namespace QqtAdventureChat {
// Room notifications have no points field. The server prefixes Content with
// one reserved display token; move it into the native nickname badge slot.
// Client 0x48A890 forwards battle chat directly to GameUI, bypassing Python.
inline bool Token(const std::string& s, size_t start, size_t end, uint32_t& value) {
    if (end <= start || end - start > 10) return false;
    uint64_t n = 0;
    for (size_t i = start; i < end; ++i) {
        if (s[i] < '0' || s[i] > '9') return false;
        n = n * 10 + unsigned(s[i] - '0');
    }
    if (n > 0xffffffffu) return false;
    value = static_cast<uint32_t>(n);
    return true;
}
inline bool Courage(uint32_t n) { return n >= 1700000000 && n <= 1700000040; }
inline std::string Rewrite(const std::string& s) {
    if (s.compare(0, 6, "/<kin=") != 0) return s;
    const size_t name = s.find("/<name="), nameEnd = s.find('>', name);
    if (name == std::string::npos || nameEnd == std::string::npos) return s;
    const size_t badge = s.rfind("/<level=", name), badgeEnd = s.find('>', badge);
    uint32_t previous = 0;
    if (badge == std::string::npos || badgeEnd >= name ||
        !Token(s, badge + 8, badgeEnd, previous) || Courage(previous) ||
        (previous >= 1700000101 && previous <= 1700000105)) return s;
    const size_t says = s.find("\xcb\xb5:", nameEnd + 1);
    size_t body = says == std::string::npos ? s.find("/<level=", nameEnd + 1) : says + 3;
    while (body != std::string::npos) {
        if (s.compare(body, 8, "/<level=") != 0) return s;
        const size_t end = s.find('>', body);
        uint32_t point = 0;
        if (end == std::string::npos) return s;
        if (Token(s, body + 8, end, point) && Courage(point)) {
            size_t text = end + 1;
            if (text < s.size() && s[text] == ' ') ++text;
            return s.substr(0, badge) + s.substr(body, end + 1 - body) +
                s.substr(badgeEnd + 1, body - badgeEnd - 1) + s.substr(text);
        }
        if (says != std::string::npos) return s;
        body = s.find("/<level=", end + 1);
    }
    return s;
}

using Dispatch = void (__cdecl*)(int, int, const char*, unsigned);
inline Dispatch original = nullptr;
inline void __cdecl Present(int flag, int player, const char* message, unsigned color) {
    // Native messages are bounded to 1024 bytes. Leave unknown/long records
    // untouched; no fixed-size copy and no mutation of native caller storage.
    size_t size = 0;
    if (message) while (size < 2048 && message[size]) ++size;
    if (!message || size == 2048) { original(flag, player, message, color); return; }
    const auto rewritten = Rewrite(std::string(message, size));
    original(flag, player, rewritten.c_str(), color);
}
inline void* Detour(unsigned char* entry, const unsigned char* signature, size_t length, void* replacement) {
    if (length < 5 || length > 16 || std::memcmp(entry, signature, length)) return nullptr;
    auto* gateway = static_cast<unsigned char*>(VirtualAlloc(nullptr, 32, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE));
    if (!gateway) return nullptr;
    QqtMemoryPatchObservationV2::ObserveAllocation(gateway, 32);
    unsigned char observedGateway[21]{};
    std::memcpy(observedGateway, signature, length); observedGateway[length] = 0xe9;
    const auto observedBack = static_cast<int32_t>(reinterpret_cast<uintptr_t>(entry + length) - reinterpret_cast<uintptr_t>(gateway + length + 5));
    std::memcpy(observedGateway + length + 1, &observedBack, 4);
    QqtMemoryPatchObservationV2::WriteGuard gatewayObservation(3, gateway, observedGateway, length + 5);
    std::memcpy(gateway, signature, length);
    gateway[length] = 0xe9;
    const auto back = static_cast<int32_t>(reinterpret_cast<uintptr_t>(entry + length) - reinterpret_cast<uintptr_t>(gateway + length + 5));
    std::memcpy(gateway + length + 1, &back, 4);
    DWORD old = 0;
    if (!VirtualProtect(gateway, 32, PAGE_EXECUTE_READ, &old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(gateway, 0, MEM_RELEASE); return nullptr; }
    FlushInstructionCache(GetCurrentProcess(), gateway, length + 5);
    gatewayObservation.Complete(true);
    unsigned char observedJump[16];
    std::memset(observedJump, 0x90, sizeof(observedJump)); observedJump[0] = 0xe9;
    const auto observedForward = static_cast<int32_t>(reinterpret_cast<uintptr_t>(replacement) - reinterpret_cast<uintptr_t>(entry + 5));
    std::memcpy(observedJump + 1, &observedForward, 4);
    QqtMemoryPatchObservationV2::WriteGuard observation(3, entry, observedJump, length);
    if (!VirtualProtect(entry, length, PAGE_EXECUTE_READWRITE, &old)) { QqtMemoryPatchObservationV2::ObservedVirtualFree(gateway, 0, MEM_RELEASE); return nullptr; }
    unsigned char jump[16];
    std::memset(jump, 0x90, sizeof(jump)); jump[0] = 0xe9;
    const auto forward = static_cast<int32_t>(reinterpret_cast<uintptr_t>(replacement) - reinterpret_cast<uintptr_t>(entry + 5));
    std::memcpy(jump + 1, &forward, 4);
    std::memcpy(entry, jump, length);
    FlushInstructionCache(GetCurrentProcess(), entry, length);
    DWORD unused = 0;
    const BOOL observationRestored = VirtualProtect(entry, length, old, &unused);
    observation.Complete(observationRestored != FALSE);
    return gateway;
}
struct RichToken { int kind, value, reserved, width, height, length; char text[64]; };
using ParseToken = void (__cdecl*)(RichToken*);
inline ParseToken originalParser = nullptr;
inline void __cdecl Parse(RichToken* token) {
    originalParser(token);
    if (token->kind != 12 || !Courage(static_cast<uint32_t>(token->value))) return;
    const int level = token->value - 1700000000;
    // Native parser assigns every level glyph 20x12. Draw adds x+2 and y-5;
    // the 25px badges otherwise overlap the next word and the adjacent row.
    token->width = level > 30 ? 27 : (level ? 22 : 0);
    token->height = level > 30 ? 25 : (level ? 20 : 12);
}
inline bool InstallMetrics() {
    if (originalParser) return true;
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(L"gameUI.dll"));
    if (!base) return false;
    constexpr unsigned char signature[] = {0x53,0x55,0x56,0x8b,0x74,0x24,0x10};
    constexpr unsigned char metrics[] = {0x6a,0x0c,0xc7,0x46,0x0c,0x14,0,0,0,0x59};
    if (std::memcmp(base + 0x234a4, metrics, sizeof(metrics))) return false;
    originalParser = reinterpret_cast<ParseToken>(Detour(base + 0x231aa, signature, sizeof(signature), reinterpret_cast<void*>(&Parse)));
    return originalParser != nullptr;
}
inline bool Install() {
    if (!original) {
        auto* entry = reinterpret_cast<unsigned char*>(0x48a890);
        constexpr unsigned char signature[] = {0x55,0x8b,0xec,0x81,0xec,0xcc,0,0,0};
        constexpr unsigned char route[] = {0x68,0xf8,0xac,0x79,0,0x8b,0x0d,0x10,0xa4,0x7f,0};
        if (std::memcmp(reinterpret_cast<void*>(0x48aa91), route, sizeof(route))) return false;
        original = reinterpret_cast<Dispatch>(Detour(entry, signature, sizeof(signature), reinterpret_cast<void*>(&Present)));
        if (!original) return false;
    }
    return InstallMetrics();
}
}
