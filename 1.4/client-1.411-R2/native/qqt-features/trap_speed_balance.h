#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <vector>

// C28: the inverse-attribute paths iterate the *current* target list. A late
// target record need not have received the earlier SpeedDel application.
// Keep the debt per trap and player, so expiry cannot manufacture a speed buff.
// These hooks run on the same native scene thread as the original trap code.
#include "memory_patch_observer_win32_v2.h"

namespace QqtTrapSpeedBalance {
struct Debt {
    void* trap;
    void* player;
    void* stats;
    std::int64_t amount;
};
static std::vector<Debt> debts;
static bool installed = false;

using Attribute = void (__thiscall*)(void*, const void*, const void*, void*);
static void Original(void* trap, const void* name, const void* value, void* player) {
    reinterpret_cast<Attribute>(0x5fa37a)(trap, name, value, player);
}
static bool IsSpeed(const void* name) {
    // Use the client's own VC6 std::string comparator, not our C++ string ABI.
    using Equal = bool (__cdecl*)(const char*, const void*);
    return name && (*reinterpret_cast<Equal*>(0x862050))("SpeedDel", name);
}
static void* Stats(void* player) {
    return *reinterpret_cast<void**>(static_cast<unsigned char*>(player) + 0x400);
}
static void Forget(void* trap) {
    for (auto it = debts.begin(); it != debts.end();) {
        if (it->trap == trap) it = debts.erase(it);
        else ++it;
    }
}
static void __fastcall Initialize(void* trap, void*) {
    // Native objects can reuse an address in the next round. Never carry their
    // old debt into a freshly initialized effect.
    Forget(trap);
    reinterpret_cast<void (__thiscall*)(void*)>(0x5f96cd)(trap);
}
static void* __fastcall Destroy(void* trap, void*, unsigned char flags) {
    Forget(trap);
    return reinterpret_cast<void* (__thiscall*)(void*, unsigned char)>(0x5f945b)(trap, flags);
}
static void __fastcall Apply(void* trap, void*, const void* name,
                              const void* value, void* player) {
    if (installed && player && value && IsSpeed(name)) {
        const int delta = *static_cast<const int*>(value);
        if (delta < 0) {
            void* stats = Stats(player);
            auto it = debts.begin();
            for (; it != debts.end(); ++it)
                if (it->trap == trap && it->player == player && it->stats == stats) break;
            if (it == debts.end()) debts.push_back({trap, player, stats, -std::int64_t(delta)});
            else it->amount -= std::int64_t(delta);
        }
    }
    Original(trap, name, value, player);
}
static void __fastcall Undo(void* trap, void*, const void* name,
                             const void* value, void* player) {
    if (installed && player && value && IsSpeed(name)) {
        const int requested = *static_cast<const int*>(value);
        if (requested > 0) {
            void* stats = Stats(player);
            for (auto it = debts.begin(); it != debts.end(); ++it) {
                if (it->trap != trap || it->player != player || it->stats != stats) continue;
                const int restored = it->amount < requested ? static_cast<int>(it->amount) : requested;
                it->amount -= restored;
                if (!it->amount) debts.erase(it);
                if (restored) Original(trap, name, &restored, player);
                return;
            }
            return; // No matching application, or this target was already restored.
        }
    }
    Original(trap, name, value, player);
}

struct Patch {
    std::uintptr_t address;
    unsigned char before[5];
    unsigned char after[5];
    unsigned length;
};
static bool Write(const Patch& patch, bool restore) {
    void* address = reinterpret_cast<void*>(patch.address);
    QqtMemoryPatchObservationV2::WriteGuard observation(15, address, restore ? patch.before : patch.after, patch.length);
    DWORD old = 0;
    if (!VirtualProtect(address, patch.length, PAGE_EXECUTE_READWRITE, &old)) return false;
    std::memcpy(address, restore ? patch.before : patch.after, patch.length);
    FlushInstructionCache(GetCurrentProcess(), address, patch.length);
    DWORD unused = 0;
    const BOOL observationRestored = VirtualProtect(address, patch.length, old, &unused);
    observation.Complete(observationRestored != FALSE);
    return true;
}
static bool Install() {
    if (installed) return true;
    // Exact native call sites: apply, early target removal, final expiry, init,
    // and scalar deleting destructor (release the bookkeeping at scene teardown).
    // This leaves the main branch's 0x10F7 reconciliation hooks untouched.
    const std::uintptr_t sites[] = {0x5fa35d, 0x5f994c, 0x5fad03, 0x7a3e1c, 0x7a3e0c};
    const std::uintptr_t hooks[] = {reinterpret_cast<std::uintptr_t>(&Apply),
        reinterpret_cast<std::uintptr_t>(&Undo), reinterpret_cast<std::uintptr_t>(&Undo),
        reinterpret_cast<std::uintptr_t>(&Initialize), reinterpret_cast<std::uintptr_t>(&Destroy)};
    Patch patches[5] = {};
    for (unsigned i = 0; i != 5; ++i) {
        auto& p = patches[i];
        p.address = sites[i];
        p.length = i >= 3 ? 4 : 5;
        std::uint32_t original = i >= 3 ? (i == 3 ? 0x5f96cd : 0x5f945b) : 0x5fa37a - std::uint32_t(sites[i] + 5);
        std::uint32_t target = i >= 3 ? std::uint32_t(hooks[i]) : std::uint32_t(hooks[i] - sites[i] - 5);
        const unsigned skip = i >= 3 ? 0 : 1;
        if (skip) p.before[0] = p.after[0] = 0xe8;
        std::memcpy(p.before + skip, &original, 4);
        std::memcpy(p.after + skip, &target, 4);
        if (std::memcmp(reinterpret_cast<void*>(p.address), p.before, p.length)) return false;
    }
    for (unsigned i = 0; i != 5; ++i) {
        if (Write(patches[i], false)) continue;
        while (i) Write(patches[--i], true);
        return false;
    }
    installed = true;
    return true;
}
} // namespace QqtTrapSpeedBalance
