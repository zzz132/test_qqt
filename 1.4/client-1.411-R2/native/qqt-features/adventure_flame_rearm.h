#pragma once
#include <windows.h>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include "../qqt-features-adapted/practice_latency_install.h"

// The default explosion flame carries its raw damage in flame+0x24 and stays
// in the cell container (world+0xf8c = game+0x229c) until its life timer expires. A later
// explosion's damage sweep (0x607a23 -> 0x607b37) re-sums that whole cell
// vector, so a flame that is still present lets the earlier explosion
// participate in damage again.
//
// Only the default explosion start is redirected: the constructor's vtable
// start slot 0x7A3BCC originally points at 0x5F6EC1. The wrapper calls that
// exact original first (same thiscall ABI, ECX=flame, no stack arguments,
// bool in AL), then changes a freshly written default 500 ms to 502 ms.
// A registered query may select a delay-dependent window only for the local adventure
// practice pseudo-client scene. The binding owns latency, scene generation,
// replay/watch/rebuild checks; no features.cpp globals are read here.
// A separate historical-checkpoint query preserves the old host520/other500
// policy only while Root is reconstructing/replaying an authenticated old
// journal prefix. It defaults off and is not selected from room/version alone.
// The global immediate is untouched; special flames that overwrite their own
// lifetime (900/1200) are untouched, and the phase/life reset method is not
// modified.
namespace QqtAdventureFlameRearm {
constexpr uintptr_t StartVa = 0x5f6ec1;
constexpr uintptr_t StartLifeVa = 0x5f6ee8; // MOV DWORD PTR [ESI+1C],1F4
constexpr uintptr_t SlotVa = 0x7a3bcc;      // vtable start slot
constexpr uintptr_t GameVa = 0x80724c;      // current game pointer
constexpr std::ptrdiff_t FlameLife = 0x1c, RuleMode = 8, RuleField = 0x4ea4,
    LocalActor = 0x4b34, HostActor = 0x4b40;
constexpr unsigned DefaultLifeMs = 500, RearmLifeMs = 502, PseudoLifeMs = 520;
inline constexpr unsigned char ExpectedStart[7] = {0xc7, 0x46, 0x1c, 0xf4, 0x01, 0x00, 0x00};
inline constexpr std::uint32_t ExpectedSlot = 0x5f6ec1;
inline bool installed = false;
using PseudoSceneQuery = bool (*)(void* game);
using PseudoWindowQuery = unsigned (*)(void* game);
using PseudoStartObserver = void (*)(void* flame, void* game, unsigned life);
enum class Policy : unsigned char { Ordinary, Pseudo, LegacyHost, LegacyOther };
inline PseudoSceneQuery pseudoSceneQuery = nullptr;
inline PseudoSceneQuery legacySceneQuery = nullptr;
inline PseudoWindowQuery pseudoWindowQuery = nullptr;
inline PseudoStartObserver pseudoStartObserver = nullptr;
inline void BindPseudoScene(PseudoSceneQuery query) { pseudoSceneQuery = query; }
inline void BindLegacyScene(PseudoSceneQuery query) { legacySceneQuery = query; }
inline void BindPseudoWindow(PseudoWindowQuery query) { pseudoWindowQuery = query; }
inline void BindPseudoStart(PseudoStartObserver observer) { pseudoStartObserver = observer; }
inline unsigned PseudoLifeForDelay(unsigned delayMs) {
    return PseudoLifeMs + (delayMs >= 50 ? delayMs / 5 : 0);
}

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

// Only a real adventure scene is eligible to ask for the practice override.
// Host/peer identity no longer selects the ordinary lifetime: both use 502.
inline bool AdventureScene(void* game) {
    // 0x4EA4 + sizeof(void*) also covers 0x4B34/0x4B40; never read a field
    // outside the exact range that was proved readable.
    if (!Readable(game, RuleField + std::ptrdiff_t(sizeof(void*)))) return false;
    const void* rule = Read<void*>(game, RuleField);
    if (!rule || !Readable(rule, 12) || Read<std::uint32_t>(rule, RuleMode) != 12) return false;
    return true;
}
// Compatibility only: normal live host/peer output does not use this rule.
inline bool LegacyAdventureHost(void* game) {
    if (!AdventureScene(game)) return false;
    void* local = Read<void*>(game, LocalActor);
    return local && local == Read<void*>(game, HostActor);
}

// Separated from the wrapper so the condition is testable without running
// original start(). Only a just-started default (exactly 500) is changed.
// chosenLife/chosenPolicy are optional outputs for the pseudo start observer;
// direct diagnostic calls keep the original two-argument form.
inline bool RearmAt(void* flame, void* game, unsigned* chosenLife = nullptr,
                    Policy* chosenPolicy = nullptr) {
    if (!flame || !Readable(flame, FlameLife + 4)) return false;
    if (Read<std::uint32_t>(flame, FlameLife) != DefaultLifeMs) return false;
    const bool legacy = legacySceneQuery && Readable(game, RuleField + std::ptrdiff_t(sizeof(void*))) &&
        legacySceneQuery(game);
    unsigned life = RearmLifeMs;
    Policy policy = Policy::Ordinary;
    if (legacy) {
        if (LegacyAdventureHost(game)) { life = PseudoLifeMs; policy = Policy::LegacyHost; }
        else { life = DefaultLifeMs; policy = Policy::LegacyOther; }
    } else if (AdventureScene(game) && pseudoSceneQuery && pseudoSceneQuery(game)) {
        life = pseudoWindowQuery ? pseudoWindowQuery(game) : PseudoLifeMs;
        policy = Policy::Pseudo;
    }
    std::memcpy(static_cast<unsigned char*>(flame) + FlameLife, &life, sizeof(life));
    if (chosenLife) *chosenLife = life;
    if (chosenPolicy) *chosenPolicy = policy;
    return true;
}
inline bool Rearm(void* flame) {
    void* game = Readable(reinterpret_cast<void*>(GameVa), 4)
        ? Read<void*>(reinterpret_cast<void*>(GameVa), 0) : nullptr;
    unsigned life = 0;
    Policy policy = Policy::Ordinary;
    const bool changed = RearmAt(flame, game, &life, &policy);
    // Record only a start that actually selected the live pseudo window. The
    // observer is bound by features.cpp and owns the bounded record table.
    if (changed && policy == Policy::Pseudo && pseudoStartObserver)
        pseudoStartObserver(flame, game, life);
    return changed;
}

#if defined(__i386__)
extern "C" __attribute__((used)) bool __fastcall
QqtAdventureFlameRearmStart(void* flame, void*);
// The native vtable slot is thiscall (ECX=receiver, no stack arguments).
// The fastcall spelling with an unused EDX argument keeps exactly that machine
// ABI: ECX still carries the flame and nothing is pushed on the stack.
extern "C" __attribute__((used)) bool __fastcall
QqtAdventureFlameRearmStart(void* flame, void*) {
    using Start = bool (__thiscall*)(void*);
    const bool started = reinterpret_cast<Start>(StartVa)(flame);
    if (started) (void)Rearm(flame);
    return started;
}
#endif

inline bool Layout(const qqt_practice_latency::Image& image) {
    const auto* start = image.at(StartLifeVa, sizeof(ExpectedStart));
    const auto* slot = image.at(SlotVa, sizeof(ExpectedSlot));
    std::uint32_t slotValue = 0;
    if (slot) std::memcpy(&slotValue, slot, sizeof(slotValue));
    return start && !std::memcmp(start, ExpectedStart, sizeof(ExpectedStart)) &&
        slotValue == ExpectedSlot && DefaultLifeMs == 500 && RearmLifeMs == 502 && PseudoLifeMs == 520;
}

inline bool Plan(const qqt_practice_latency::Image& image,
                 qqt_practice_latency::Transaction& transaction) {
#if defined(__i386__)
    return Layout(image) && transaction.pointer(SlotVa, ExpectedSlot,
        reinterpret_cast<std::uintptr_t>(&QqtAdventureFlameRearmStart));
#else
    (void)image; (void)transaction; return false;
#endif
}

inline bool Install(PseudoSceneQuery query = nullptr) {
    if (query) BindPseudoScene(query);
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
} // namespace QqtAdventureFlameRearm
