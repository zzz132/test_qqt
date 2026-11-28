#pragma once
#include <windows.h>
#include <algorithm>
#include <array>
#include <cstdint>
#include <cstring>

// Only the four native death producers' existing rule-12 (adventure) branches
// enter these call sites. Hit drops, NPC skills and world dispatch keep their
// own selectors. The original selector still filters occupied/blocked cells,
// uses the match PRNG and enforces the requested item count.
namespace QqtAdventureDropRange {
struct Rect { int left, top, width, height; };
using Select = void* (__thiscall*)(void*, void*, int, Rect);
using Lookup = void* (__thiscall*)(void*, std::uint16_t);
using Bounds = const Rect* (__thiscall*)(void*);
inline Select originalSelect = reinterpret_cast<Select>(0x5b8574);
inline Lookup originalLookup = reinterpret_cast<Lookup>(0x5a287f);

template<class T> inline T Read(const void* p, unsigned offset) {
    T value{};
    std::memcpy(&value, static_cast<const unsigned char*>(p) + offset, sizeof(value));
    return value;
}

inline Rect Expanded(void* world, const void* death, unsigned position, Rect old) {
    if (!world || !death || (position != 6 && position != 8) || old.width != 5 || old.height != 5) return old;
    // FA7 starts with its victim. In FA9 the first ID is the killer and the
    // destination/victim is at +6: an NPC killer must not expand player loot.
    const auto id = Read<std::uint16_t>(death, position == 8 ? 6 : 0);
    // Room players are 1..8. Adventure NPCs use the native object namespace,
    // including 30000; 0xffff is an empty/invalid sentinel, never an NPC.
    if (id < 30000 || id == 0xffff) return old;
    void* game = Read<void*>(world, 0x37f8);
    void* rule = game ? Read<void*>(game, 0x4ea4) : nullptr;
    if (!rule || Read<int>(rule, 8) != 12 || Read<void*>(rule, 4) != game) return old;
    const int columns = Read<int>(world, 0x3b78), rows = Read<int>(world, 0x3b7c);
    const int x = Read<std::int16_t>(death, position), y = Read<std::int16_t>(death, position + 2);
    if (columns < 1 || rows < 1 || columns > 32767 || rows > 32767 ||
        x < 0 || y < 0 || x / 40 >= columns || y / 40 >= rows) return old;
    void* actor = originalLookup(world, id);
    if (!actor || Read<void*>(actor, 0x3fc) != world || Read<std::uint16_t>(actor, 0x328) != id) return old;
    const auto* table = Read<std::uintptr_t*>(actor, 0);
    if (!table || !table[0xb8 / sizeof(std::uintptr_t)]) return old;
    const Rect* bounds = reinterpret_cast<Bounds>(table[0xb8 / sizeof(std::uintptr_t)])(actor);
    if (!bounds || bounds->left < 0 || bounds->top < 0 || bounds->width < 1 || bounds->height < 1 ||
        bounds->left >= columns || bounds->top >= rows ||
        bounds->width > columns - bounds->left || bounds->height > rows - bounds->top) return old;
    const int right = bounds->left + bounds->width, bottom = bounds->top + bounds->height;
    const int column = x / 40, row = y / 40;
    if (column < bounds->left || column >= right || row < bounds->top || row >= bottom) return old;
    Rect next{std::max(bounds->left, column - 3), std::max(bounds->top, row - 3), 7, 7};
    next.width = std::min(next.width, right - next.left);
    next.height = std::min(next.height, bottom - next.top);
    return next;
}

inline void* __fastcall SelectDeath(void* world, const void* death, void* result, int count, Rect rect) {
    return originalSelect(world, result, count, count > 0 ? Expanded(world, death, 6, rect) : rect);
}
inline void* __fastcall SelectKilled(void* world, const void* death, void* result, int count, Rect rect) {
    return originalSelect(world, result, count, count > 0 ? Expanded(world, death, 8, rect) : rect);
}

struct Site {
    std::uintptr_t call, guard, geometry;
    std::int32_t bodyOffset;
    bool killed;
    std::array<unsigned char, 10> guardBytes;
    std::array<unsigned char, 26> geometryBytes;
};
inline constexpr std::array<Site, 4> sites{{
    {0x5b5533, 0x5b54c3, 0x5b54fc, -0x1c8, false,
     {0x83,0x78,0x08,0x0c,0x0f,0x85,0x81,0,0,0},
     {0x49,0x49,0x48,0x48,0x3b,0x45,0xe4,0x7e,0x03,0x89,0x45,0xe4,0x3b,0x4d,0xe8,0x7e,0x03,0x89,0x4d,0xe8,0x6a,0x05,0x8d,0x75,0xe4,0x58}},
    {0x602753, 0x6026e2, 0x60271b, -0x37c, false,
     {0x83,0x7f,0x08,0x0c,0x0f,0x85,0x82,0,0,0},
     {0x49,0x49,0x48,0x48,0x3b,0x45,0xe0,0x7e,0x03,0x89,0x45,0xe0,0x3b,0x4d,0xe4,0x7e,0x03,0x89,0x4d,0xe4,0x6a,0x05,0x8d,0x75,0xe0,0x58}},
    {0x60625c, 0x6061eb, 0x606224, -0x1d0, true,
     {0x83,0x78,0x08,0x0c,0x0f,0x85,0x82,0,0,0},
     {0x49,0x49,0x48,0x48,0x3b,0x45,0xe0,0x7e,0x03,0x89,0x45,0xe0,0x3b,0x4d,0xe4,0x7e,0x03,0x89,0x4d,0xe4,0x6a,0x05,0x8d,0x75,0xe0,0x58}},
    {0x60e08c, 0x60e014, 0x60e054, -0x1f0, false,
     {0x83,0x78,0x08,0x0c,0x0f,0x85,0x89,0,0,0},
     {0x49,0x49,0x48,0x48,0x3b,0x45,0xbc,0x7e,0x03,0x89,0x45,0xbc,0x3b,0x4d,0xc0,0x7e,0x03,0x89,0x4d,0xc0,0x6a,0x05,0x8d,0x75,0xbc,0x58}}
}};

inline std::array<unsigned char, 11> Thunk(std::uintptr_t at, std::int32_t bodyOffset, std::uintptr_t target) {
    // Preserve the native caller's EBP and argument stack. LEA supplies the
    // existing death body in EDX; the fastcall bridge consumes the same 24
    // stack bytes and returns the same output pointer as native thiscall.
    std::array<unsigned char, 11> code{0x8d,0x95,0,0,0,0,0xe9,0,0,0,0};
    std::memcpy(code.data() + 2, &bodyOffset, 4);
    const auto relative = static_cast<std::uint32_t>(target - at - code.size());
    std::memcpy(code.data() + 7, &relative, 4);
    return code;
}

inline bool Write(void* target, const void* bytes, size_t size) {
    DWORD old = 0;
    if (!VirtualProtect(target, size, PAGE_EXECUTE_READWRITE, &old)) return false;
    std::memcpy(target, bytes, size);
    FlushInstructionCache(GetCurrentProcess(), target, size);
    DWORD unused = 0;
    VirtualProtect(target, size, old, &unused);
    return true;
}
using Writer = bool (*)(void*, const void*, size_t);
struct Installation { bool installed = false; void* page = nullptr; };

inline bool InstallSites(Installation& state, const std::array<Site, 4>& points, Writer write = Write) {
    if (state.installed) return true;
    std::array<std::array<unsigned char, 5>, 4> before{};
    for (size_t i = 0; i < points.size(); ++i) {
        const auto& s = points[i];
        std::memcpy(before[i].data(), reinterpret_cast<void*>(s.call), 5);
        std::int32_t relative = 0;
        std::memcpy(&relative, before[i].data() + 1, 4);
        if (before[i][0] != 0xe8 || s.call + 5 + relative != 0x5b8574 ||
            std::memcmp(reinterpret_cast<void*>(s.guard), s.guardBytes.data(), s.guardBytes.size()) ||
            std::memcmp(reinterpret_cast<void*>(s.geometry), s.geometryBytes.data(), s.geometryBytes.size())) return false;
    }
    auto* page = static_cast<unsigned char*>(VirtualAlloc(nullptr, 4096, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE));
    if (!page) return false;
    for (size_t i = 0; i < points.size(); ++i) {
        const auto target = reinterpret_cast<std::uintptr_t>(points[i].killed ? &SelectKilled : &SelectDeath);
        const auto code = Thunk(reinterpret_cast<std::uintptr_t>(page + i * 32), points[i].bodyOffset, target);
        std::memcpy(page + i * 32, code.data(), code.size());
    }
    DWORD old = 0;
    if (!VirtualProtect(page, 4096, PAGE_EXECUTE_READ, &old)) {
        VirtualFree(page, 0, MEM_RELEASE);
        return false;
    }
    FlushInstructionCache(GetCurrentProcess(), page, 4096);
    for (size_t i = 0; i < points.size(); ++i) {
        auto patch = before[i];
        const auto relative = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(page + i * 32) - points[i].call - 5);
        std::memcpy(patch.data() + 1, &relative, 4);
        if (write(reinterpret_cast<void*>(points[i].call), patch.data(), patch.size())) continue;
        bool restored = true;
        for (size_t done = i; done > 0; --done)
            restored = write(reinterpret_cast<void*>(points[done - 1].call), before[done - 1].data(), 5) && restored;
        if (restored) VirtualFree(page, 0, MEM_RELEASE);
        else state.page = page; // A still-referenced trampoline must remain executable.
        return false;
    }
    state.page = page;
    state.installed = true;
    return true;
}

inline Installation installation;
inline bool Install() { return InstallSites(installation, sites); }
} // namespace QqtAdventureDropRange
