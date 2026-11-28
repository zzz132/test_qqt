#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <vector>

#include "memory_patch_observer_win32_v2.h"

namespace QqtHeroBarrelChain {
template<class T> static T& Field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
static bool installed = false;
struct MovingBarrel {
    void* game;
    std::uint32_t epoch;
    void* element;
    short fromRow, fromColumn, toRow, toColumn;
};
static std::vector<MovingBarrel> moving;

static void* HeroGame() {
    void* layer = reinterpret_cast<void*>(0x806a78);
    const int map = Field<int>(layer, 0x12);
    return map >= 1201 && map <= 1218 ? Field<void*>(layer, 0x7d4) : nullptr;
}
static bool InMotion(const MovingBarrel& barrel, void* game) {
    if (!game || barrel.game != game || barrel.epoch != Field<std::uint32_t>(game, 0x10)) return false;
    using Lookup = void* (__thiscall*)(void*, short, short);
    void* grid = static_cast<unsigned char*>(game) + 0x2188;
    // Look up the current owner before dereferencing a remembered address.
    // Destruction, replacement, another move, or scene teardown retires it.
    void* element = reinterpret_cast<Lookup>(0x5d865c)(grid, barrel.toRow, barrel.toColumn);
    return element == barrel.element && Field<int>(element, 4) == 12004 &&
        Field<int>(element, 0xc) == 3 && Field<void*>(element, 0x18) != nullptr;
}
static void Retire(void* game) {
    for (auto it = moving.begin(); it != moving.end();) {
        if (!InMotion(*it, game)) it = moving.erase(it);
        else ++it;
    }
}

// The retail bomb tree stores a VC6 vector of adjacent bomb pointers at each
// node +0x14. Placement fills it, but 0x0FB3 moving-map-element packets do not
// invalidate it. Explosion expansion at 005D4937 trusts these cached edges.
static bool Rebuild(void* manager) {
    const unsigned count = Field<unsigned>(manager, 0x20);
    void* head = Field<void*>(manager, 0x18);
    if (!head || count > 4096) return false;
    std::vector<void*> nodes;
    nodes.reserve(count);
    void* node = Field<void*>(head, 0);
    while (node != head && nodes.size() < count) {
        if (!node || !Field<void*>(node, 0x10)) return false;
        const auto begin = Field<std::uintptr_t>(node, 0x18);
        const auto end = Field<std::uintptr_t>(node, 0x1c);
        const auto capacity = Field<std::uintptr_t>(node, 0x20);
        if (begin > end || end > capacity || ((begin | end | capacity) & 3) ||
            (!begin && capacity)) return false;
        nodes.push_back(node);
        reinterpret_cast<void (__thiscall*)(void**)>(0x5d605c)(&node);
    }
    if (node != head || nodes.size() != count) return false;
    // Preflight every vector before clearing any. Pointer elements need no
    // destructor; retain the client's allocations and use its own append code.
    for (void* entry : nodes) Field<void*>(entry, 0x1c) = Field<void*>(entry, 0x18);
    reinterpret_cast<void (__thiscall*)(void*)>(0x5d3fee)(manager);
    return true;
}

static void __fastcall Move(void* grid, void*, void* element, short row,
                            short column, int duration, int flags) {
    void* game = installed ? HeroGame() : nullptr;
    void* actors = game ? static_cast<unsigned char*>(game) + 0x1310 : nullptr;
    const bool barrel = actors && grid && element && Field<int>(element, 4) == 12004 &&
        Field<void*>(grid, 0x34) == actors && grid == static_cast<unsigned char*>(actors) + 0xe78;
    void* desert = installed ? Field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4) : nullptr;
    const bool desertBox = desert && Field<unsigned>(desert, 0x18) == 311 &&
        grid == static_cast<unsigned char*>(desert) + 0x2188 && element && Field<int>(element, 4) == 1006;
    // Save these before 005D8900 clears the source and overwrites the element's
    // coordinates. Its destination becomes occupied before the animation ends.
    const short fromRow = barrel ? Field<short>(element, 8) : 0;
    const short fromColumn = barrel ? Field<short>(element, 10) : 0;
    using NativeMove = void (__thiscall*)(void*, void*, short, short, int, int);
    reinterpret_cast<NativeMove>(0x5d88d4)(grid, element, row, column, duration, flags);
    // The ordinary confirmation moves a 311 barrel on every peer. Refresh
    // the cached chain on those same peers before resolving the next blast.
    if (desertBox && Field<short>(element, 8) == row && Field<short>(element, 10) == column) {
        auto* world = static_cast<unsigned char*>(desert) + 0x1310;
        using Lookup = void* (__thiscall*)(void*, uint16_t);
        void* boss = reinterpret_cast<Lookup>(0x5a287f)(world, 30001);
        if (boss && Field<uint8_t>(boss, 0x394) == 203) Rebuild(world + 0xf40);
    }
    // Element 12004 is the pushable hero barrel. Do not alter movement, timing,
    // ordinary-map boxes, or the native special-bomb reach rules.
    if (!barrel || Field<short>(element, 8) != row ||
        Field<short>(element, 10) != column) return;
    Retire(game);
    if (fromRow != row || fromColumn != column) {
        for (auto it = moving.begin(); it != moving.end();) {
            if (it->element == element) it = moving.erase(it);
            else ++it;
        }
        MovingBarrel move{game, Field<std::uint32_t>(game, 0x10), element,
                         fromRow, fromColumn, row, column};
        if (InMotion(move, game)) moving.push_back(move);
    }
    void* bombs = static_cast<unsigned char*>(actors) + 0xf40;
    if (Field<void*>(bombs, 0x44) == actors) Rebuild(bombs);
}

static unsigned short __fastcall FlameReach(void* manager, void*, void* bubble, unsigned char direction) {
    using Reach = unsigned short (__thiscall*)(void*, void*, unsigned char);
    unsigned short reach = reinterpret_cast<Reach>(0x5d476f)(manager, bubble, direction);
    void* game = installed ? HeroGame() : nullptr;
    if (!game || !bubble || direction > 3 || moving.empty() ||
        manager != static_cast<unsigned char*>(game) + 0x2250) return reach;
    const int row = Field<short>(bubble, 0x28), column = Field<short>(bubble, 0x2a);
    for (const auto& barrel : moving) {
        if (!InMotion(barrel, game)) continue;
        int distance = 0;
        if (direction == 0 && barrel.fromRow == row) distance = barrel.fromColumn - column;
        if (direction == 1 && barrel.fromColumn == column) distance = row - barrel.fromRow;
        if (direction == 2 && barrel.fromRow == row) distance = column - barrel.fromColumn;
        if (direction == 3 && barrel.fromColumn == column) distance = barrel.fromRow - row;
        if (distance > 0 && distance <= reach) reach = static_cast<unsigned short>(distance - 1);
    }
    return reach;
}

static void __fastcall ExpandChain(void* manager, void*, void* bubbles, void* elements,
                                   void* items, void* other) {
    void* game = installed ? HeroGame() : nullptr;
    if (game && !moving.empty() && manager == static_cast<unsigned char*>(game) + 0x2250) {
        // Rebuild also on the first frame AFTER the last reservation retires.
        // Otherwise the cache could keep a released source cell blocked forever.
        Retire(game);
        Rebuild(manager);
    }
    using Expand = void (__thiscall*)(void*, void*, void*, void*, void*);
    reinterpret_cast<Expand>(0x5d4937)(manager, bubbles, elements, items, other);
}

struct Patch {
    std::uintptr_t address;
    unsigned char before[5];
    unsigned char after[5];
};
static bool Write(const Patch& patch, bool restore) {
    void* address = reinterpret_cast<void*>(patch.address);
    QqtMemoryPatchObservationV2::WriteGuard observation(11, address, restore ? patch.before : patch.after, 5);
    DWORD old = 0;
    if (!VirtualProtect(address, 5, PAGE_EXECUTE_READWRITE, &old)) return false;
    std::memcpy(address, restore ? patch.before : patch.after, 5);
    FlushInstructionCache(GetCurrentProcess(), address, 5);
    DWORD unused = 0;
    const BOOL observationRestored = VirtualProtect(address, 5, old, &unused);
    observation.Complete(observationRestored != FALSE);
    return true;
}
static bool Install() {
    if (installed) return true;
    // The 0x0FB3 receiver calls 005D88D4 with five stack arguments (ret 0x14).
    // The five range callsites cover adjacency and all four actual flame rays.
    // ExpandChain forwards all FOUR native output vectors (ret 0x10).
    const std::uintptr_t sites[] = {0x6042bb, 0x5d3f49, 0x5d444e, 0x5d44ac,
                                    0x5d450e, 0x5d456f, 0x60e82f};
    Patch patches[7] = {};
    for (unsigned i = 0; i != 7; ++i) {
        auto& patch = patches[i];
        patch.address = sites[i];
        patch.before[0] = patch.after[0] = 0xe8;
        const std::uint32_t original = (i == 0 ? 0x5d88d4u : i == 6 ? 0x5d4937u : 0x5d476fu) -
                                       static_cast<std::uint32_t>(sites[i] + 5);
        const std::uintptr_t hook = i == 0 ? reinterpret_cast<std::uintptr_t>(&Move) :
            i == 6 ? reinterpret_cast<std::uintptr_t>(&ExpandChain) : reinterpret_cast<std::uintptr_t>(&FlameReach);
        const auto replacement = static_cast<std::uint32_t>(hook - sites[i] - 5);
        std::memcpy(patch.before + 1, &original, 4);
        std::memcpy(patch.after + 1, &replacement, 4);
        if (std::memcmp(reinterpret_cast<void*>(sites[i]), patch.before, 5)) return false;
    }
    for (unsigned i = 0; i != 7; ++i) {
        if (Write(patches[i], false)) continue;
        while (i) Write(patches[--i], true);
        return false;
    }
    installed = true;
    return true;
}
} // namespace QqtHeroBarrelChain
