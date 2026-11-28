#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <initializer_list>
#include <cmath>

#include "memory_patch_observer_win32_v2.h"

namespace QqtForestGrassVisibility {
template<class T> static T& Field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
static bool installed = false;

static void* ForestActors() {
    void* layer = reinterpret_cast<void*>(0x806a78);
    if (!installed || Field<int>(layer, 0x12) != 112) return nullptr;
    void* game = Field<void*>(layer, 0x7d4);
    return game ? static_cast<unsigned char*>(game) + 0x1310 : nullptr;
}

static bool Grass(void* actors, short row, short column) {
    if (!actors || row < 0 || column < 0 ||
        row >= Field<int>(actors, 0x3b7c) || column >= Field<int>(actors, 0x3b78)) return false;
    using Lookup = void* (__thiscall*)(void*, short, short);
    // 6003 is the destructible, canHide grass in field12_8.map. Read the live
    // grids, so leaving a cell or destroying its grass restores visibility.
    // Include both canopy and obstacle layers; do not hard-code map coordinates.
    for (unsigned offset : {0xe2cu, 0xe78u}) {
        void* grid = static_cast<unsigned char*>(actors) + offset;
        void* element = reinterpret_cast<Lookup>(0x5d865c)(grid, row, column);
        if (element) {
            if (Field<int>(element, 4) == 6003) return true;
            continue;
        }
        // The ID grid is also native live occupancy (005D839C inserts both;
        // removal clears both). Cover a missing render-object lookup without
        // using the original, immutable .map file after grass is destroyed.
        auto** cells = Field<int**>(grid, 0x2c);
        if (cells && cells[row] && cells[row][column] == 6003) return true;
    }
    return false;
}

static bool HiddenAvatar(void* avatar) {
    void* actors = ForestActors();
    if (!actors || !avatar || Field<void*>(avatar, 0xe4) != actors) return false;
    const float x = Field<float>(avatar, 0x20), y = Field<float>(avatar, 0x24);
    const int width = Field<int>(actors, 0x3b78), height = Field<int>(actors, 0x3b7c);
    if (!(x >= 0 && x < width * 40 && y >= 0 && y < height * 40)) return false;
    return Grass(actors, static_cast<short>(static_cast<int>(y) / 40),
                 static_cast<short>(static_cast<int>(x) / 40));
}

static void DrawHiddenOverlays(void* avatar, bool grassHidden, int dyingLimit) {
    if (!avatar) return;
    // The draw slot receives actor+0x318. NOTIFY_USE_EMOTION (005FD472)
    // selects actor+0x420, hence +0x108 here.
    void* emotion = Field<void*>(avatar, 0x108);
    void* arrow = nullptr;
    if (grassHidden) {
        // The forest bypass skips the native shelter arrow as well. Restrict
        // this supplement to the local actor, even in scenes where the native
        // shelter predicate also accepts other actors.
        void* actors = Field<void*>(avatar, 0xe4);
        void* local = Field<void*>(actors, 0x3824);
        if (local && static_cast<unsigned char*>(local) + 0x318 == avatar)
            // actor+0x40c owns the native playerArrow.eff for the local actor.
            arrow = Field<void*>(avatar, 0xf4);
    }
    void* controller = Field<void*>(avatar, 0x54);
    if ((!emotion && !arrow) || !controller) return;
    const int state = reinterpret_cast<int (__thiscall*)(void*)>(0x5c0bda)(controller);
    // Preserve the original renderer's terminal/state gates (including the
    // alternate avatar's native dying timeout).
    if (state == 12 || state == 8 ||
        (state == 7 && Field<int>(controller, 8) >= dyingLimit)) return;
    if (!grassHidden) {
        void* actors = Field<void*>(avatar, 0xe4);
        if (!actors) return;
        const float x = Field<float>(avatar, 0x20), y = Field<float>(avatar, 0x24);
        if (!std::isfinite(x) || !std::isfinite(y) || x < 0 || y < 0 ||
            x >= Field<int>(actors, 0x3b78) * 40 ||
            y >= Field<int>(actors, 0x3b7c) * 40) return;
        using Lookup = void* (__thiscall*)(void*, short, short);
        // This is the same live canopy test used by 005AC552/005BA03A.
        // With no canopy the original path already drew +0x420; do not draw
        // it twice. No map ID or immutable map coordinates are involved.
        if (!reinterpret_cast<Lookup>(0x5d865c)(
                static_cast<unsigned char*>(actors) + 0xe2c,
                static_cast<short>(static_cast<int>(y) / 40),
                static_cast<short>(static_cast<int>(x) / 40))) return;
    }
    for (void* overlay : {arrow, emotion}) {
        if (!overlay) continue;
        auto** methods = Field<void**>(overlay, 0);
        reinterpret_cast<void (__thiscall*)(void*)>(methods[3])(overlay);
    }
}

static void __fastcall DrawAvatar(void* avatar, void*) {
    const bool hidden = HiddenAvatar(avatar);
    if (!hidden)
        reinterpret_cast<void (__thiscall*)(void*)>(0x5ac4c8)(avatar);
    DrawHiddenOverlays(avatar, hidden, 5000);
}
static void __fastcall DrawAlternateAvatar(void* avatar, void*) {
    const bool hidden = HiddenAvatar(avatar);
    if (!hidden)
        reinterpret_cast<void (__thiscall*)(void*)>(0x5b9fa1)(avatar);
    DrawHiddenOverlays(avatar, hidden, 3600000);
}
static void __fastcall DrawBubble(void* bubble, void*) {
    void* actors = ForestActors();
    void* bombs = bubble ? Field<void*>(bubble, 0x34) : nullptr;
    if (actors && bombs && Field<void*>(bombs, 0x44) == actors &&
        Grass(actors, Field<short>(bubble, 0x28), Field<short>(bubble, 0x2a))) return;
    reinterpret_cast<void (__thiscall*)(void*)>(0x5df543)(bubble);
}

static bool Write(std::uintptr_t address, std::uintptr_t value) {
    DWORD old = 0;
    void* slot = reinterpret_cast<void*>(address);
    const auto word = static_cast<std::uint32_t>(value);
    QqtMemoryPatchObservationV2::WriteGuard observation(10, slot, &word, 4);
    if (!VirtualProtect(slot, 4, PAGE_EXECUTE_READWRITE, &old)) return false;
    std::memcpy(slot, &word, 4);
    FlushInstructionCache(GetCurrentProcess(), slot, 4);
    DWORD unused = 0;
    const BOOL observationRestored = VirtualProtect(slot, 4, old, &unused);
    observation.Complete(observationRestored != FALSE);
    return true;
}
static bool Install() {
    if (installed) return true;
    // All native avatar render slots using these two implementations, and the
    // shared bubble renderer. Their signatures are void __thiscall(void*).
    const std::uintptr_t slots[] = {0x7a1bc0, 0x7a1d20, 0x7a1f48, 0x7a1e54, 0x7a35d8};
    const std::uintptr_t originals[] = {0x5ac4c8, 0x5ac4c8, 0x5ac4c8, 0x5b9fa1, 0x5df543};
    const std::uintptr_t hooks[] = {reinterpret_cast<std::uintptr_t>(&DrawAvatar),
        reinterpret_cast<std::uintptr_t>(&DrawAvatar), reinterpret_cast<std::uintptr_t>(&DrawAvatar),
        reinterpret_cast<std::uintptr_t>(&DrawAlternateAvatar), reinterpret_cast<std::uintptr_t>(&DrawBubble)};
    for (unsigned i = 0; i != 5; ++i)
        if (*reinterpret_cast<std::uint32_t*>(slots[i]) != originals[i]) return false;
    for (unsigned i = 0; i != 5; ++i) {
        if (Write(slots[i], hooks[i])) continue;
        while (i) { --i; Write(slots[i], originals[i]); }
        return false;
    }
    installed = true;
    return true;
}
} // namespace QqtForestGrassVisibility
