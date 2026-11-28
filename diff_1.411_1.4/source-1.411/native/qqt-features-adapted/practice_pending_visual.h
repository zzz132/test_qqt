#pragma once
#include <cstdint>
#include <cstring>
#include <windows.h>

// Display-only preview for a locally delayed bubble.
//
// This is NOT a Bubble object: it never enters a bubble manager, the deal
// grid, the capacity check or the explosion/fuse path, and it owns no cell.
// It is the standalone drawable that the retail bubble initializer
// (0x5DF496) builds for Bubble+0x14:
//
//   0x5CB087        __cdecl  -> shared animation/resource manager (0x85DB30)
//   0x5CB22D        thiscall(manager, styleCode) -> visual, then calls the
//                   visual's vtable+4 (0x5C46DB), which allocates its child
//                   animation (0x40CA95 = 0x42A340, count 4)
//   0x5C47DC        thiscall(visual, offX, offY) -> draw offsets
//   0x5C477E        thiscall(visual, worldX, worldY) -> world position; the
//                   camera transform is applied internally
//   0x5C48D9        thiscall(visual) -> the same draw used by 0x5DF543
//   0x5CB28C        stdcall(visual) -> release; the retail dtor uses it too
//
// The style word is packed exactly like the retail bubble init at 0x5DF4A2:
// ((style & 0xffff) << 8) | 0x03000001. The default 0xF20C7FFF style yields
// 0x037FFF01, i.e. the retail default (bomb1) bubble presentation.
namespace qqt_practice_pending_visual {
static constexpr uintptr_t kManager = 0x5cb087;
static constexpr uintptr_t kCreate = 0x5cb22d;
static constexpr uintptr_t kSetOffsets = 0x5c47dc;
static constexpr uintptr_t kSetWorld = 0x5c477e;
static constexpr uintptr_t kDraw = 0x5c48d9;
static constexpr uintptr_t kRelease = 0x5cb28c;
static constexpr uintptr_t kCanopyLookup = 0x5d865c;
static constexpr unsigned kVisualVtable = 0x7a22e0;
static constexpr unsigned kDefaultStyle = 0xf20c7fff;

using ManagerFn = void* (__cdecl*)();
using CreateFn = void* (__thiscall*)(void*, unsigned);
using OffsetsFn = void (__thiscall*)(void*, int, int);
using WorldFn = void (__thiscall*)(void*, int, int);
using DrawFn = void (__thiscall*)(void*);
using UpdateFn = void (__thiscall*)(void*, int);
using ReleaseFn = void (__stdcall*)(void*);
using LookupFn = void* (__thiscall*)(void*, short, short);

static constexpr unsigned PackStyle(unsigned style) {
    return ((style & 0xffffu) << 8) | 0x03000001u;
}

// Read the same appearance used when the delayed FA3 is finally delivered.
// Retail 0x6085A4 calls 0x5AD08F: actor+0x400 -> stats+0x270. The installed
// Client's 0x608573 trampoline (0x1136600) instead uses style 0x15 for roles
// 0x21/0x22. No Bubble is constructed and no equipment metadata is changed.
static unsigned PlayerStyle(const void* player) {
    if (!player) return kDefaultStyle;
    const auto* actor = static_cast<const unsigned char*>(player);
    if (actor[0x394] == 0x21 || actor[0x394] == 0x22) return 0x15;
    const void* stats = nullptr;
    std::memcpy(&stats, actor + 0x400, sizeof(stats));
    if (!stats) return kDefaultStyle;
    unsigned style = kDefaultStyle;
    std::memcpy(&style, static_cast<const unsigned char*>(stats) + 0x270, sizeof(style));
    return style;
}

// The retail default (bomb1) appearance must pack to the same word the retail
// bubble initializer produces; a compile-time guard against a silent change.
static_assert(PackStyle(kDefaultStyle) == 0x037fff01u,
    "default bubble style packing changed");

// Fully constructed standalone visual (world coordinates). Returns nullptr if
// the manager or the exact retail visual class is unavailable.
static void* Create(unsigned style = kDefaultStyle) {
    void* manager = reinterpret_cast<ManagerFn>(kManager)();
    if (!manager) return nullptr;
    void* visual = reinterpret_cast<CreateFn>(kCreate)(manager, PackStyle(style));
    if (!visual) return nullptr;
    if (*reinterpret_cast<unsigned*>(visual) != kVisualVtable) {
        // The factory's own failure path (0x5CB26F) deletes through
        // vtable[0](1). Mirror that paired cleanup instead of leaking an
        // unexpected class; the release helper below refuses unknown vtables.
        reinterpret_cast<ReleaseFn>(kRelease)(visual);
        return nullptr;
    }
    // Keep the style-specific origin from retail 0x5DF6FB as well as its art.
    reinterpret_cast<OffsetsFn>(kSetOffsets)(visual,
        style == 0x0b ? 45 : 0, style == 0x0b ? 70 : 15);
    return visual;
}

static void SetWorld(void* visual, int x, int y) {
    if (visual) reinterpret_cast<WorldFn>(kSetWorld)(visual, x, y);
}

// Retail 0x5DF661 advances the same visual once per scene tick. Keeping the
// retail update leaves the child animation at a valid frame; the preview never
// depends on a game tick that stops while paused.
static void Update(void* visual, int elapsedMs) {
    if (visual) reinterpret_cast<UpdateFn>(0x5c4893)(visual, elapsedMs);
}

static void Draw(void* visual) {
    if (visual) reinterpret_cast<DrawFn>(kDraw)(visual);
}

// Release through the retail helper. Refuse an object we cannot identify, so a
// stale/corrupt pointer can never reach an arbitrary virtual call.
static bool Release(void* visual) {
    if (!visual || *reinterpret_cast<unsigned*>(visual) != kVisualVtable) return false;
    reinterpret_cast<ReleaseFn>(kRelease)(visual);
    return true;
}

// The retail bubble draw hides a bubble under the destructible canopy layer.
// Reuse that live lookup (0x5DF55C) instead of hard-coded map data.
static void* Canopy(void* actors, int row, int column) {
    if (!actors || row < 0 || column < 0) return nullptr;
    return reinterpret_cast<LookupFn>(kCanopyLookup)(
        static_cast<unsigned char*>(actors) + 0xe2c,
        static_cast<short>(row), static_cast<short>(column));
}
}
