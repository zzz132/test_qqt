#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include "adventure_flame_rearm.h"

// Late flame re-activation damage for the local adventure-practice pseudo peer.
//
// Native behaviour (Client.exe dd27a8b2..., same image as adventure_flame_rearm):
//   explosion handler 0x606F28 -> 0x607899 (movement sender actor) and
//   0x607DDC (scene actor list) -> 0x607A23 (per-victim flame damage).
//   0x607A23 looks up the victim cell flame vector at world+0xF8C (0x607B37),
//   copies it (0x5E5BA0) and sums every flame+0x24 into EDX (0x607B52..0x607B5D).
//   A later explosion therefore re-adds flames that are still in the cell.
//   0x607B5F tests DX and 0x607B6E builds the 0x10F4 damage packet; in adventure
//   rule mode 12 the packet carries the remaining HP computed from this sum.
//
// The pseudo peer extends a fresh default flame's life to 520 + latency/5. That
// extension is allowed to keep an old flame for the next explosion, but a
// player must not take that old contribution again after it has been alive for
// 500 ms or more. Monsters keep the full native sum. A freshly created flame
// (age below 500 ms) still damages players normally. Identification is by the
// real player ids 1..8 and scene membership, never by actor+0x404: that field
// is the transformed-avatar pointer and is null for an ordinary player.
namespace QqtAdventureFlameLate {
constexpr uintptr_t HookVa = 0x607b5f;
constexpr uintptr_t ContinueWithDamageVa = 0x607b6e;
constexpr uintptr_t ContinueWithoutDamageVa = 0x607b64;
// Production defaults are the original native continuations. The offline
// regression redirects these two values to owned stubs so the real thunk and
// its flag/branch behaviour can be executed without mapping the Client image.
extern "C" {
__attribute__((used)) inline uintptr_t qqtFlameLateContinueWithDamage = ContinueWithDamageVa;
__attribute__((used)) inline uintptr_t qqtFlameLateContinueWithoutDamage = ContinueWithoutDamageVa;
}
constexpr uintptr_t FlameVtable = 0x7a3bc8;
constexpr std::ptrdiff_t FlameLife = 0x1c, FlameRaw = 0x24;
constexpr std::ptrdiff_t SceneTick = 0x4b48, WorldOffset = 0x1310;
constexpr unsigned PlayerCutoffMs = 500; // "> 499 ms"
constexpr unsigned MaxCellFlames = 576;  // same bound as damage attribution
constexpr unsigned MaxRecords = 1024;
inline constexpr unsigned char ExpectedHook[5] = {0x66, 0x85, 0xd2, 0x75, 0x0a};

using SceneQuery = bool (*)(void* game);
using PlayerQuery = bool (*)(void* victim, void* game);
using GenerationQuery = uint64_t (*)();
inline SceneQuery sceneQuery = nullptr;
inline PlayerQuery playerQuery = nullptr;
inline GenerationQuery generationQuery = nullptr;
inline bool installed = false;

inline void BindScene(SceneQuery query) { sceneQuery = query; }
inline void BindPlayer(PlayerQuery query) { playerQuery = query; }
inline void BindGeneration(GenerationQuery query) { generationQuery = query; }

template<class T> inline T Read(const void* p, std::ptrdiff_t offset) {
    T value{};
    std::memcpy(&value, static_cast<const unsigned char*>(p) + offset, sizeof(value));
    return value;
}
inline bool Readable(const void* address, std::size_t size) {
    if (!address || !size || reinterpret_cast<std::uintptr_t>(address) + size <
        reinterpret_cast<std::uintptr_t>(address)) return false;
    const auto end = reinterpret_cast<std::uintptr_t>(address) + size;
    for (auto at = reinterpret_cast<std::uintptr_t>(address); at < end;) {
        MEMORY_BASIC_INFORMATION info{};
        if (!VirtualQuery(reinterpret_cast<void*>(at), &info, sizeof(info)) ||
            info.State != MEM_COMMIT || (info.Protect & (PAGE_NOACCESS | PAGE_GUARD)))
            return false;
        const auto next = reinterpret_cast<std::uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (next <= at) return false;
        at = next;
    }
    return true;
}

// A record is created only by the default flame start wrapper while the pseudo
// scene policy selected the extended lifetime. The scene tick is used instead
// of the lifetime value so a later 900/1200 ms special overwrite cannot make
// the age wrong. Generation and scene pointer reject same-address reuse; the
// fixed table evicts the least recently started record instead of growing.
struct Entry {
    void* flame = nullptr;
    void* game = nullptr;
    uint64_t generation = 0;
    uint32_t startTick = 0;
    uint32_t initialLife = 0;
    uint32_t seen = 0;
};
inline Entry records[MaxRecords]{};
inline unsigned recordCount = 0;
inline uint32_t recordSerial = 0;
inline unsigned long long excludedFlames = 0;
inline unsigned long long recordEvictions = 0;
inline unsigned long long staleRecords = 0;

inline uint64_t CurrentGeneration() { return generationQuery ? generationQuery() : 0; }

inline void Reset() {
    for (auto& entry : records) entry = {};
    recordCount = 0;
    recordSerial = 0;
    excludedFlames = 0;
    recordEvictions = 0;
    staleRecords = 0;
}

inline void Record(void* flame, void* game, uint32_t startTick, unsigned initialLife) {
    if (!flame || !game) return;
    const uint64_t generation = CurrentGeneration();
    Entry* slot = nullptr;
    for (unsigned i = 0; i < recordCount; ++i)
        if (records[i].flame == flame) { slot = &records[i]; break; }
    if (!slot) {
        if (recordCount < MaxRecords) slot = &records[recordCount++];
        else { ++recordEvictions; slot = &records[0];
               for (unsigned i = 1; i < MaxRecords; ++i)
                   if (records[i].seen < slot->seen) slot = &records[i]; }
    }
    *slot = {flame, game, generation, startTick, initialLife, ++recordSerial};
}

inline unsigned Count() { return recordCount; }

inline bool PseudoLife(unsigned delayMs, unsigned& life) {
    if (delayMs > 2000) return false;
    life = QqtAdventureFlameRearm::PseudoLifeForDelay(delayMs);
    return true;
}

// 499 ms is still a valid player hit; exactly 500 ms is the first excluded age.
inline bool PlayerExcluded(uint32_t ageMs) { return ageMs >= PlayerCutoffMs; }

inline Entry* Find(void* flame) {
    for (unsigned i = 0; i < recordCount; ++i)
        if (records[i].flame == flame) return &records[i];
    return nullptr;
}

inline void Drop(Entry* entry) {
    if (!entry) return;
    const auto index = static_cast<unsigned>(entry - records);
    if (index >= recordCount) { *entry = {}; return; }
    // Keep the compact prefix used by Find/Record. No caller keeps this or a
    // later record pointer after Drop returns.
    records[index] = records[recordCount - 1];
    records[recordCount - 1] = {};
    --recordCount;
    ++staleRecords;
}

// Returns true only for a live, same-generation default flame whose recorded
// start is at least 500 ms old. Unreadable or replaced objects fail open.
inline bool IsLate(void* game, void* flame, uint32_t now, uint32_t& ageOut) {
    Entry* entry = Find(flame);
    if (!entry) return false;
    if (entry->game != game || entry->generation != CurrentGeneration()) {
        Drop(entry);
        return false;
    }
    if (!Readable(flame, FlameRaw + 4)) { Drop(entry); return false; }
    if (Read<uintptr_t>(flame, 0) != FlameVtable ||
        Read<std::int32_t>(flame, FlameLife) < -1000 ||
        Read<std::int32_t>(flame, FlameLife) > 2000) {
        Drop(entry);
        return false;
    }
    const uint32_t age = now - entry->startTick;
    ageOut = age;
    return PlayerExcluded(age);
}

// Real player ids are 1..8. The scene query supplied by features.cpp uses the
// live room-player table and the local practice actor; the fallback here still
// requires the actor to belong to this world. A transformed player keeps the
// same id and is included; actor+0x404 is deliberately not consulted.
inline bool DefaultPlayer(void* victim, void* game) {
    if (!victim || !game || !Readable(victim, 0x32a) || !Readable(victim, 0x400))
        return false;
    const unsigned short id = Read<unsigned short>(victim, 0x328);
    if (id < 1 || id > 8) return false;
    return Read<void*>(victim, 0x3fc) == static_cast<unsigned char*>(game) + WorldOffset;
}

inline bool IsPlayer(void* victim, void* game) {
    if (playerQuery) return playerQuery(victim, game);
    return DefaultPlayer(victim, game);
}

inline uint32_t GameTick(void* game, bool& ok) {
    ok = Readable(static_cast<unsigned char*>(game) + SceneTick, 4);
    return ok ? Read<uint32_t>(game, SceneTick) : 0;
}

inline bool ValidVector(const void* const* begin, const void* const* end) {
    if (!begin || !end || reinterpret_cast<std::uintptr_t>(begin) & 3 ||
        reinterpret_cast<std::uintptr_t>(end) & 3) return false;
    const auto count = end - begin;
    if (count < 0 || static_cast<unsigned>(count) > MaxCellFlames) return false;
    return count == 0 || Readable(begin, static_cast<std::size_t>(count) * sizeof(void*));
}

// Recompute the native sum while excluding late flames for a player victim.
// The original EDX is kept whenever no flame is excluded or any input cannot be
// proven; that preserves the native fail-open behaviour for unusual objects.
inline uint32_t FilteredDamage(void* game, void* victim, const void* const* begin,
                               const void* const* end, uint32_t original, bool& changed) {
    changed = false;
    if (!game || !victim) return original;
    // Cheap scene/room checks first: ordinary adventure pays no VirtualQuery
    // for this practice-only rule. The native damage path still applies.
    if (!sceneQuery || !sceneQuery(game)) return original;
    bool tickOk = false;
    const uint32_t now = GameTick(game, tickOk);
    if (!tickOk) return original;
    if (!IsPlayer(victim, game)) return original;
    if (!ValidVector(begin, end)) return original;
    uint32_t filtered = 0;
    for (const void* const* at = begin; at != end; ++at) {
        const void* flame = *at;
        if (!Readable(flame, FlameRaw + 4)) { changed = false; return original; }
        const uint32_t raw = Read<uint32_t>(flame, FlameRaw);
        uint32_t age = 0;
        if (IsLate(game, const_cast<void*>(flame), now, age)) {
            ++excludedFlames;
            changed = true;
            continue;
        }
        filtered += raw;
    }
    // When no flame is late the native sum is returned unchanged even if the
    // vector contains duplicates or arithmetic wrapped.
    return changed ? filtered : original;
}

struct Registers { uint32_t edi, esi, ebp, esp, ebx, edx, ecx, eax; };

extern "C" void __cdecl qqtFlameLateDamageFilter(Registers* saved) {
    if (!saved) return;
    const auto* frame = reinterpret_cast<const unsigned char*>(saved->ebp);
    // EBP is the live native frame at the pinned 0x607B5F site, not an external
    // pointer. Check its rule/scene before any practice-only memory probes so
    // ordinary matches do not pay VirtualQuery on every explosion victim.
    if (!frame) return;
    // Same adventure rule header the native 0x607B9C branch checks.
    if (Read<uint32_t>(frame, -0x10) != 12) return;
    void* world = Read<void*>(frame, 8);
    if (!world) return;
    void* game = static_cast<unsigned char*>(world) - WorldOffset;
    if (!sceneQuery || !sceneQuery(game)) return;
    auto begin = Read<const void* const*>(frame, -0x38);
    auto end = Read<const void* const*>(frame, -0x34);
    bool changed = false;
    const uint32_t filtered = FilteredDamage(game, reinterpret_cast<void*>(saved->esi),
        begin, end, saved->edx, changed);
    if (changed) saved->edx = filtered;
}

#if defined(__i386__)
extern "C" __attribute__((naked, used)) void qqtFlameLateDamageHook();
// Keeps the exact original 0x607B5F ABI: no stack arguments, ESI=victim,
// EDX=sum, EBP=damage frame. The helper may only replace the saved EDX; every
// other register and the incoming flags are restored before replaying
// "test dx,dx" and choosing the original continuation.
extern "C" __attribute__((naked, used)) void qqtFlameLateDamageHook() {
    __asm__ volatile(
        "pushfl\n\t"
        "pushal\n\t"
        "movl %esp, %eax\n\t"
        "pushl %eax\n\t"
        "call _qqtFlameLateDamageFilter\n\t"
        "addl $4, %esp\n\t"
        "popal\n\t"
        "popfl\n\t"
        "testw %dx, %dx\n\t"
        "jnz 1f\n\t"
        "pushl _qqtFlameLateContinueWithoutDamage\n\t"
        "ret\n\t"
        "1:\n\t"
        "pushl _qqtFlameLateContinueWithDamage\n\t"
        "ret\n\t");
}
#endif

inline bool Layout(const qqt_practice_latency::Image& image) {
    struct Pin { std::uintptr_t address; const char* bytes; std::size_t size; };
    const Pin pins[] = {
        {0x607b45, "\x8b\x45\xc8\x33\xd2\x3b\x45\xcc\x89\x55\xfc\x74\x12", 13},
        {0x607b52, "\x8b\x08\x83\xc0\x04\x03\x51\x24\x3b\x45\xcc", 11},
        {HookVa, reinterpret_cast<const char*>(ExpectedHook), 5},
        {0x607b64, "\x83\x7d\xf0\x0c", 4},
        {0x607b9a, "\x75\x5f", 2},
        {0x607b9c, "\x8b\x8e\x00\x04\x00\x00\x0f\xb7\xfa\x89\x7d\x08", 12},
    };
    for (const auto& pin : pins) {
        const auto* bytes = image.at(pin.address, pin.size);
        if (!bytes || std::memcmp(bytes, pin.bytes, pin.size)) return false;
    }
    // The filtered EDX is consumed by the 0x10F4 builder and both delivery
    // paths. Keep those exact targets pinned so this is the real damage site.
    return image.branch(0x607c05, 0x5a1de1, 0xe8) &&
        image.branch(0x607c0c, 0x5a2f4c, 0xe8) &&
        image.branch(0x607c25, 0x87960b, 0xe8);
}

inline bool Plan(const qqt_practice_latency::Image& image,
                 qqt_practice_latency::Transaction& transaction) {
#if defined(__i386__)
    if (!Layout(image)) return false;
    unsigned char replacement[5] = {0xe9};
    const auto delta = static_cast<std::uint32_t>(
        reinterpret_cast<std::uintptr_t>(&qqtFlameLateDamageHook) - HookVa - 5);
    std::memcpy(replacement + 1, &delta, sizeof(delta));
    return transaction.bytes(HookVa, ExpectedHook, replacement, sizeof(replacement));
#else
    (void)image; (void)transaction; return false;
#endif
}

inline bool Install(SceneQuery scene = nullptr, PlayerQuery player = nullptr,
                    GenerationQuery generation = nullptr) {
    if (scene) BindScene(scene);
    if (player) BindPlayer(player);
    if (generation) BindGeneration(generation);
    if (installed) return true;
#if defined(__i386__)
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(base) != qqt_practice_latency::imageBase) return false;
    const auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    const auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE ||
        nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    qqt_practice_latency::Transaction transaction(image);
    if (!Plan(image, transaction)) return false;
    installed = transaction.commit();
#endif
    return installed;
}
} // namespace QqtAdventureFlameLate
