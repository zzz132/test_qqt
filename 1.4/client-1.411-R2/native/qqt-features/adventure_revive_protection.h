#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include "../qqt-features-adapted/practice_latency_install.h"

// Two retail Relive callers: the property transition (5FA68F) and the
// NOTIFY_PLAYER_RELIVE receiver (603813). Both load actor+36C into ECX,
// call void __thiscall state::Relive(), and discard EAX. The original changes
// state+4 from death (7A2198) to the relive state (7A21D0), with owner at +0C.
// This is independent of the 20047 potion and avatar recovery's 3000 ms.
namespace QqtAdventureReviveProtection {
constexpr std::uintptr_t ReliveVa = 0x5c0b08, ProtectVa = 0x5b5202;
constexpr std::uintptr_t GameVa = 0x80724c;
constexpr std::uint32_t DeathState = 0x7a2198, ReliveState = 0x7a21d0;
constexpr int DurationMs = 1000;
inline bool installed = false;
using Transition = void (__thiscall*)(void*);
using Protect = bool (__thiscall*)(void*, int);
using ScenePolicy = bool (*)(void*);
inline ScenePolicy scenePolicy = nullptr;

template<class T> inline T Read(const void* object, unsigned offset) {
    T value{};
    std::memcpy(&value, static_cast<const unsigned char*>(object) + offset, sizeof(value));
    return value;
}
inline bool Readable(const void* p, std::size_t size) {
    if (!p || !size) return false;
    const auto first = reinterpret_cast<std::uintptr_t>(p);
    const auto end = first + size;
    if (end < first) return false;
    for (auto at = first; at < end;) {
        MEMORY_BASIC_INFORMATION info{};
        if (!VirtualQuery(reinterpret_cast<void*>(at), &info, sizeof(info)) ||
            info.State != MEM_COMMIT || (info.Protect & (PAGE_NOACCESS | PAGE_GUARD))) return false;
        const auto next = reinterpret_cast<std::uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (next <= at) return false;
        at = next;
    }
    return true;
}
inline bool StateIs(void* state, std::uint32_t table) {
    if (!Readable(state, 0x10)) return false;
    const auto* active = Read<void*>(state, 4);
    return Readable(active, 4) && Read<std::uint32_t>(active, 0) == table;
}
inline bool OwnsPlayer(void* game, void* state, void* actor) {
    if (!Readable(game, 0x4ea8) || Read<int>(game, 8) != 1 ||
        !Readable(state, 0x10) || !Readable(actor, 0x408)) return false;
    const auto* rule = Read<void*>(game, 0x4ea4);
    if (!Readable(rule, 12) || Read<std::uint32_t>(rule, 8) != 12) return false;
    const auto id = Read<std::uint16_t>(actor, 0x328);
    if (id < 1 || id > 8 || Read<void*>(state, 0x0c) != actor ||
        Read<void*>(actor, 0x36c) != state) return false;
    // Retail 5AD25F..5AD26B follows actor+3FC -> scene+37F8 -> game.
    const auto* scene = Read<void*>(actor, 0x3fc);
    return Readable(scene, 0x37fc) && Read<void*>(scene, 0x37f8) == game;
}
inline void ReliveAt(void* state, void* game, Transition original,
                     Protect protect = reinterpret_cast<Protect>(ProtectVa)) {
    void* actor = Readable(state, 0x10) ? Read<void*>(state, 0x0c) : nullptr;
    const bool wasDead = StateIs(state, DeathState) && OwnsPlayer(game, state, actor) &&
        (!scenePolicy || scenePolicy(game));
    original(state);
    if (!wasDead || !OwnsPlayer(game, state, actor) || StateIs(state, DeathState)) return;
    // Relive's entry callback may immediately advance to another live state.
    // Do not require the intermediate singleton to remain the active state.
    if (!Readable(Read<void*>(state, 4), 4)) return;
    auto* body = static_cast<unsigned char*>(actor) + 0x318;
    // The native setter owns both the real harm flag and effect/flash2.eff.
    // Its tick consumes elapsed milliseconds; no render-frame counter is used.
    // Preserve an independently active, longer shield on the same player.
    if (!Read<unsigned char>(body, 0x18) || Read<int>(body, 0x1c) < DurationMs)
        (void)protect(body, DurationMs);
}
inline void __fastcall Relive(void* state, void*) {
    void* game = Readable(reinterpret_cast<void*>(GameVa), 4)
        ? Read<void*>(reinterpret_cast<void*>(GameVa), 0) : nullptr;
    ReliveAt(state, game, reinterpret_cast<Transition>(ReliveVa));
}
inline bool Layout(const qqt_practice_latency::Image& image) {
    constexpr unsigned char relive[] = {0x56,0x8b,0xf1,0x57,0x8b,0x4e,0x04,0x8b,0x01,0xff,0x50,0x34};
    constexpr unsigned char protect[] = {0x8b,0x44,0x24,0x04,0x56,0x8b,0xf1,0x89,0x46,0x1c,
                                        0x8b,0x46,0x04,0xc6,0x46,0x18,0x01};
    const auto* a = image.at(ReliveVa, sizeof(relive));
    const auto* b = image.at(ProtectVa, sizeof(protect));
    return a && b && !std::memcmp(a, relive, sizeof(relive)) && !std::memcmp(b, protect, sizeof(protect));
}
inline bool Plan(const qqt_practice_latency::Image& image, qqt_practice_latency::Transaction& transaction) {
    return Layout(image) &&
        transaction.branch(0x5fa68f, ReliveVa, reinterpret_cast<std::uintptr_t>(&Relive)) &&
        transaction.branch(0x603813, ReliveVa, reinterpret_cast<std::uintptr_t>(&Relive));
}
inline bool Install(ScenePolicy policy = nullptr) {
    if (policy) scenePolicy = policy;
    if (installed) return true;
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<std::uintptr_t>(base) != qqt_practice_latency::imageBase) return false;
    const auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    const auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    qqt_practice_latency::Transaction transaction(image);
    installed = Plan(image, transaction) && transaction.commit();
    return installed;
}
} // namespace QqtAdventureReviveProtection
