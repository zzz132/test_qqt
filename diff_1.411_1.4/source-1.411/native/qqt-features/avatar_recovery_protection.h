#pragma once

#include <windows.h>
#include <cstdint>
#include <cstring>

#include "memory_patch_observer_win32_v2.h"

namespace QqtAvatarRecoveryProtection {
template<class T> inline T& Field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}

using SetAvatar = void (__thiscall*)(void*, void*);
using Protect = void (__thiscall*)(void*, int);

inline void __fastcall Recover(void* actor, void*, void* avatar) {
    const auto id = Field<std::uint16_t>(actor, 0x328);
    const bool recoveringPlayer = !avatar && id >= 1 && id <= 8 && Field<void*>(actor, 0x404);
    reinterpret_cast<SetAvatar>(0x5adf5a)(actor, avatar);
    if (!recoveringPlayer || Field<void*>(actor, 0x404)) return;

    // Once the avatar is cleared, the native harm gate reads the normal body's
    // timer. The stock recovery may skip setting it for a real player.
    auto* body = static_cast<unsigned char*>(actor) + 0x318;
    constexpr int protectionMS = 3000;
    if (!Field<unsigned char>(body, 0x18) || Field<int>(body, 0x1c) < protectionMS)
        reinterpret_cast<Protect>(0x5b5202)(body, protectionMS);
}

inline bool Install() {
    // Only the 0x10E0 recovery notification calls through this site. Pickup
    // and hit-driven reversion (including laser contact) keep their own calls.
    constexpr std::uintptr_t site = 0x6029d6;
    auto* target = reinterpret_cast<void*>(site);
    constexpr unsigned char original[] = {0xe8, 0x7f, 0xb5, 0xfa, 0xff};
    unsigned char patch[sizeof(original)] = {0xe8};
    const auto relative = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(&Recover) - site - 5);
    std::memcpy(patch + 1, &relative, sizeof(relative));
    if (!std::memcmp(target, patch, sizeof(patch))) return true;
    if (std::memcmp(target, original, sizeof(original))) return false;

    QqtMemoryPatchObservationV2::WriteGuard observation(5, target, patch, sizeof(patch));
    DWORD old = 0;
    if (!VirtualProtect(target, sizeof(patch), PAGE_EXECUTE_READWRITE, &old)) return false;
    std::memcpy(target, patch, sizeof(patch));
    FlushInstructionCache(GetCurrentProcess(), target, sizeof(patch));
    DWORD unused = 0;
    const bool restored = VirtualProtect(target, sizeof(patch), old, &unused) != FALSE;
    observation.Complete(restored);
    return restored;
}
}
