#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>

#include "memory_patch_observer_win32_v2.h"

namespace QqtAdventureInvincibility {
template<class T> static T& Field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
static bool installed = false;
using Parse = bool (__thiscall*)(void*, void*, void*);

static bool __fastcall ParseTrigger(void* factory, void*, void* element, void* trigger) {
    const bool parsed = reinterpret_cast<Parse>(0x5eb147)(factory, element, trigger);
    if (!parsed || !trigger) return parsed;
    void* prop = Field<void*>(trigger, 4);
    // 20047 is the adventure-only invincibility potion, not a shared player
    // invincibility timer (spawn/revive protection must keep its own duration).
    if (prop && Field<std::uint32_t>(prop, 4) == 20047) {
        auto& duration = Field<std::uint32_t>(trigger, 8);
        duration /= 2;
    }
    // AffectTime was freshly read from XML on every successful parse. Cached
    // templates and their runtime copies therefore receive one reduction,
    // even after reloading, repeated use or switching maps. Native expiry and
    // RestorePlayerAttr still remove the effect in the ordinary way.
    return parsed;
}

static bool Install() {
    if (installed) return true;
    // One call in the TriggerState parser, after construction has assigned
    // trigger+4 -> prop and prop+4 -> item ID. The runtime tick compares its
    // elapsed milliseconds with trigger+8, also copied by 0x5f9ba1.
    constexpr std::uintptr_t site = 0x5eb126;
    const unsigned char call[] = {0xe8,0x1c,0,0,0};
    const unsigned char read[] = {0x68,0x48,0x66,0x7f,0,0xe8,0xd1,0xf6,0xfa,0xff};
    const unsigned char store[] = {0x8b,0x75,0x0c,0x8b,0xcf,0x89,0x46,0x08};
    if (std::memcmp(reinterpret_cast<void*>(site), call, sizeof(call)) ||
        std::memcmp(reinterpret_cast<void*>(0x5eb160), read, sizeof(read)) ||
        std::memcmp(reinterpret_cast<void*>(0x5eb17f), store, sizeof(store))) return false;
    unsigned char patch[5] = {0xe8};
    const auto relative = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(&ParseTrigger) - site - 5);
    std::memcpy(patch + 1, &relative, 4);
    QqtMemoryPatchObservationV2::WriteGuard observation(5, reinterpret_cast<void*>(site), patch, sizeof(patch));
    DWORD old = 0;
    if (!VirtualProtect(reinterpret_cast<void*>(site), sizeof(patch), PAGE_EXECUTE_READWRITE, &old)) return false;
    std::memcpy(reinterpret_cast<void*>(site), patch, sizeof(patch));
    FlushInstructionCache(GetCurrentProcess(), reinterpret_cast<void*>(site), sizeof(patch));
    DWORD unused = 0;
    const BOOL observationRestored = VirtualProtect(reinterpret_cast<void*>(site), sizeof(patch), old, &unused);
    observation.Complete(observationRestored != FALSE);
    installed = true;
    return true;
}
} // namespace QqtAdventureInvincibility
