#pragma once
#include <windows.h>
#include <array>
#include <cstdint>
#include <cstring>
#include <string_view>

namespace QqtBlastWave {
inline constexpr std::string_view Prefix = "QQT_BLAST_WAVE|1|";
struct Owner { std::uint16_t player = 0; std::uint8_t color = 0; };
struct Stage {
    std::uint32_t id = 0;
    std::array<Owner, 8> owners{};
};
inline SRWLOCK lock = SRWLOCK_INIT;
inline std::array<Stage, 16> stages{};
inline size_t nextStage = 0;

inline bool number(std::string_view text, std::uint32_t max, std::uint32_t& value) {
    if (text.empty() || text.size() > 10) return false;
    value = 0;
    for (unsigned char ch : text) {
        if (ch < '0' || ch > '9' || value > (UINT32_MAX - (ch - '0')) / 10)
            return false;
        value = value * 10 + ch - '0';
    }
    return value && value <= max;
}

inline void Receive(std::string_view text) {
    if (text.substr(0, Prefix.size()) != Prefix || text.size() > 120) return;
    text.remove_prefix(Prefix.size());
    const auto bar = text.find('|');
    Stage stage;
    if (!number(text.substr(0, bar), UINT32_MAX, stage.id)) return;
    if (bar != text.npos) text.remove_prefix(bar + 1);
    std::size_t count = 0;
    while (bar != text.npos) {
        const auto end = text.find('|');
        const auto pair = text.substr(0, end);
        const auto split = pair.find(':');
        std::uint32_t player, color;
        if (count == stage.owners.size() || split == pair.npos ||
            !number(pair.substr(0, split), UINT16_MAX, player) ||
            !number(pair.substr(split + 1), 2, color)) return;
        for (const auto& owner : stage.owners) if (owner.player == player) return;
        stage.owners[count++] = {std::uint16_t(player), std::uint8_t(color)};
        if (end == text.npos) break;
        text.remove_prefix(end + 1);
    }
    AcquireSRWLockExclusive(&lock);
    for (auto& old : stages) {
        if (old.id == stage.id) { old = stage; ReleaseSRWLockExclusive(&lock); return; }
    }
    stages[nextStage++ % stages.size()] = stage;
    ReleaseSRWLockExclusive(&lock);
}

inline unsigned Color(std::uint32_t id, std::uint16_t owner) {
    if (!id || !owner) return 0;
    unsigned color = 0;
    AcquireSRWLockShared(&lock);
    for (const auto& stage : stages) {
        if (stage.id != id) continue;
        for (const auto& candidate : stage.owners)
            if (candidate.player == owner) color = candidate.color;
        break;
    }
    ReleaseSRWLockShared(&lock);
    return color;
}

inline unsigned Sprite(unsigned original, unsigned color, unsigned bombStyle) {
    if (original < 1 || original > 10 || color < 1 || color > 2 ||
        bombStyle == 9 || bombStyle == 13 || bombStyle == 14) return 0;
    return 100 + (color - 1) * 10 + original;
}

#if defined(__i386__)
// The retail shop and waiting room each keep their own bomb pool. Its
// constructor and fuse check both run on the render thread. This table covers
// all 120 room cells and 40 shop cells, including an interrupted scene.
struct PlacedBomb {
    const void* bomb = nullptr;
    unsigned palette = 0;
};
inline thread_local std::array<PlacedBomb, 160> placedBombs{};
inline thread_local unsigned nextBomb = 0;
inline thread_local unsigned roomPalettes = 0;
inline thread_local unsigned placementPalette = 0;
inline thread_local unsigned shopPalette = 0;
inline thread_local unsigned flamePalette = 0;


inline void TrackBomb(const void* bomb, unsigned palette) {
    if (!bomb) return;
    for (auto& entry : placedBombs) {
        if (entry.bomb == bomb) {
            entry.palette = palette;
            return;
        }
    }
    placedBombs[nextBomb++ % placedBombs.size()] = {bomb, palette};
}

extern "C" __attribute__((used)) inline void __cdecl qqtBlastWaveRoomPlacement(unsigned seat) {
    placementPalette = seat < 8 ? (roomPalettes >> (seat * 2)) & 3U : 0;
}

extern "C" __attribute__((naked)) inline void qqtBlastWaveRoomLocal() {
    __asm__ volatile(
        "pushl %ecx\n"
        "movl -4(%ebp), %eax\n"
        "movzbl 0x2e8(%eax), %eax\n"
        "pushl %eax\n"
        "call _qqtBlastWaveRoomPlacement\n"
        "addl $4, %esp\n"
        "popl %ecx\n"
        "pushl $0x409282\n"
        "retl\n");
}

extern "C" __attribute__((naked)) inline void qqtBlastWaveRoomPeer() {
    __asm__ volatile(
        "pushl %ecx\n"
        "movzbl 8(%ebp), %eax\n"
        "pushl %eax\n"
        "call _qqtBlastWaveRoomPlacement\n"
        "addl $4, %esp\n"
        "popl %ecx\n"
        "pushl $0x409282\n"
        "retl\n");
}

using NativeBomb = void* (__thiscall*)(void*, int, int, unsigned, int, int);
template<bool Shop>
inline void* __fastcall CreatePreviewBomb(void* storage, void*, int x, int y,
                                          unsigned sprite, int extraX, int extraY) {
    auto* bomb = reinterpret_cast<NativeBomb>(0x40dd00)(storage, x, y, sprite, extraX, extraY);
    const auto color = Shop ? shopPalette : placementPalette;
    TrackBomb(bomb, color);
    return bomb;
}

inline int __fastcall PreviewFuseExpired(void* bomb, void*) {
    using Expired = int (__thiscall*)(void*);
    const auto expired = reinterpret_cast<Expired>(0x40727a)(bomb);
    flamePalette = 0;
    if (!expired) return expired;
    for (auto& entry : placedBombs) {
        if (entry.bomb != bomb) continue;
        flamePalette = entry.palette;
        entry = {};
        break;
    }
    return expired;
}

inline void* __fastcall CreatePreviewFlame(void* storage, void*, int x, int y, unsigned id) {
    using Constructor = void* (__thiscall*)(void*, int, int, unsigned);
    const auto sprite = Sprite(id, flamePalette, 0);
    return reinterpret_cast<Constructor>(0x40ac7c)(storage, x, y, sprite ? sprite : id);
}

inline bool InstallPreviewHooks() {
    static bool installed = false;
    if (installed) return true;
    // Limit changes to the retail rel32 call sites. Verify the full patch
    // before writing and make all pages writable before modifying any bytes.
    struct Patch {
        std::uintptr_t site, stock, hook;
        DWORD protection = 0;
    };
    Patch patches[] = {
        {0x45812d, 0x409282, reinterpret_cast<std::uintptr_t>(qqtBlastWaveRoomLocal)},
        {0x458b47, 0x409282, reinterpret_cast<std::uintptr_t>(qqtBlastWaveRoomPeer)},
        {0x45a22d, 0x40dd00, reinterpret_cast<std::uintptr_t>(CreatePreviewBomb<false>)},
        {0x47dc7d, 0x40dd00, reinterpret_cast<std::uintptr_t>(CreatePreviewBomb<true>)},
        {0x45a368, 0x40727a, reinterpret_cast<std::uintptr_t>(PreviewFuseExpired)},
        {0x47ddb8, 0x40727a, reinterpret_cast<std::uintptr_t>(PreviewFuseExpired)},
        {0x45b952, 0x40ac7c, reinterpret_cast<std::uintptr_t>(CreatePreviewFlame)},
        {0x47e812, 0x40ac7c, reinterpret_cast<std::uintptr_t>(CreatePreviewFlame)},
    };
    for (auto& patch : patches) {
        const auto* bytes = reinterpret_cast<const unsigned char*>(patch.site);
        std::uint32_t offset;
        std::memcpy(&offset, bytes + 1, sizeof(offset));
        if (bytes[0] != 0xe8 || patch.site + 5 + offset != patch.stock) return false;
    }
    for (auto& patch : patches) {
        if (!VirtualProtect(reinterpret_cast<void*>(patch.site), 5, PAGE_EXECUTE_READWRITE, &patch.protection)) break;
    }
    installed = patches[std::size(patches) - 1].protection != 0;
    if (installed) {
        for (auto& patch : patches) {
            auto* bytes = reinterpret_cast<unsigned char*>(patch.site);
            const auto offset = static_cast<std::uint32_t>(patch.hook - patch.site - 5);
            std::memcpy(bytes + 1, &offset, sizeof(offset));
            FlushInstructionCache(GetCurrentProcess(), bytes, 5);
        }
    }
    // Pages can repeat. Restore protection in reverse acquisition order.
    for (std::size_t i = std::size(patches); i != 0; --i) {
        auto& patch = patches[i - 1];
        DWORD unused;
        if (patch.protection) VirtualProtect(reinterpret_cast<void*>(patch.site), 5, patch.protection, &unused);
    }
    return installed;
}

inline void Recolor(void* flame, unsigned sprite) {
    if (!sprite) return;
    using Manager = void* (__cdecl*)();
    using Load = void* (__thiscall*)(void*, std::uint32_t);
    using Release = void (__thiscall*)(void*, void*);
    using Position = void (__thiscall*)(void*, int, int);
    auto* manager = reinterpret_cast<Manager>(0x5cb087)();
    auto* image = reinterpret_cast<Load>(0x5cb22d)(manager, 0x06000001U | (sprite << 8));
    if (!image) return;
    auto* imageField = static_cast<unsigned char*>(flame) + 8;
    void* previous;
    std::memcpy(&previous, imageField, sizeof(previous));
    if (previous) {
        int x, y;
        std::memcpy(&x, static_cast<const unsigned char*>(previous) + 0x14, sizeof(x));
        std::memcpy(&y, static_cast<const unsigned char*>(previous) + 0x18, sizeof(y));
        reinterpret_cast<Position>(0x5c477e)(image, x, y);
    }
    std::memcpy(imageField, &image, sizeof(image));
    reinterpret_cast<Release>(0x5cb28c)(manager, previous);
}
#endif
}
