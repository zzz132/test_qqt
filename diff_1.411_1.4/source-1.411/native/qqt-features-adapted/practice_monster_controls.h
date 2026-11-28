#pragma once
#ifndef QQT_POSITION_WRITER_WITNESS
#define QQT_POSITION_WRITER_WITNESS 0
#endif
// Local adventure practice controls. Same dd27a8b2... retail Client.exe only.
// NPC skill vtable+0xE4 = 5BBB23(this, int skill, ret4): all three dispatch
// branches converge here before an action is started. Existing skills finish.
// Actor SetPosition = 5AD322(this, float x, float y, ret8). Its first five
// complete instructions bytes are 55 8B EC 51 51, with no relative operand.
// Ordinary chase (5B1FAE/5B20F8), path movement (5B406E), host movement
// (5CF994) and receive interpolation (5D0AA0...) all call this exact entry.
// Only same-scene registered NPCs may be blocked. Explicit PYD position
// restore calls bypass the movement gate, retaining F9/position restore.
// Actor ticks, timers, health/death handling and AI decisions are never skipped.
#include <windows.h>
#include <cstdint>
#include <cstring>
#include "practice_latency_install.h"
#if QQT_POSITION_WRITER_WITNESS
#include "native_position_observer.h"
#endif

namespace qqt_practice_monster {
constexpr uintptr_t kSetPosition = 0x5ad322;
constexpr uintptr_t kSkillSlot = 0x7a1f54 + 0xe4;
constexpr uintptr_t kSkillDispatch = 0x5bbb23;
constexpr unsigned char kSetPositionSignature[] = {
    0x55,0x8b,0xec,0x51,0x51,0x53,0x56,0x8b,0xf1,0x33,0xdb,0x3b,0xf3,0x57,
    0x8b,0x86,0x38,0x03,0x00,0x00,0x8b,0x8e,0xfc,0x03,0x00,0x00,
    0x89,0x86,0xa8,0x03,0x00,0x00};
constexpr unsigned char kSkillSignature[] = {0x55,0x8b,0xec,0x83,0xec,0x38,
    0x53,0x56,0x57,0x8b,0xd9,0xff,0x75,0x08,0xff,0xb3,0x7c,0x03,0x00,0x00};
using SetPosition = void (__thiscall*)(void*, float, float);
using Skill = void (__thiscall*)(void*, int);
struct Hooks {
    bool (*actor)(void*) = nullptr;
    const bool* frozen = nullptr;
    const bool* noSkills = nullptr;
};
struct State {
    Hooks hooks{};
    bool installed = false;
    SetPosition setPosition = nullptr;
    Skill skill = reinterpret_cast<Skill>(kSkillDispatch);
    unsigned blockedMoves = 0;
    unsigned blockedSkills = 0;
};
inline State state;

// Return addresses from every decoded direct CALL 5AD322 in this exact EXE.
// No vtable points at 5AD322. The complete read-only caller enumeration is
// repeated by the ABI fixture, so added/unexpected callers fail the test.
inline bool enginePositionCaller(uintptr_t caller) {
    constexpr uintptr_t calls[] = {
        0x5b1fb3,0x5b20fd,0x5b4073,0x5b666d,0x5b6b9a,0x5b6c01,0x5b6f3b,
        0x5c636d,0x5c6405,0x5c65fc,0x5c723a,0x5cf999,0x5d0aa5,0x5d0f1a,
        0x5d1011,0x5d102d,0x5d10ea,0x5d1109,0x5d116a,0x5d11a1,0x5d152c,
        0x5d1676,0x5d17c9,0x5d1919,0x5d19fa,0x5d1a5b,0x5d1af5,0x5f82fa,
        0x5fcccf,0x5fd0a3,0x5fe34e,0x5fedda,0x5ff049,0x5ffae3,0x601215,
        0x601d5e,0x6029d2,0x6037fa,0x604882,0x604985,0x606ebe,0x613ee9,
        0x613f85,0x614017,0x61404e,0x614c90,0x6188b6,0x61899c};
    for (uintptr_t address : calls) if (address == caller) return true;
    return false;
}
// Receiver namespaces used by the two custom prince handlers. Return their
// family only for a NEW cast/placement offer or its warning. Cancellation,
// hit/HP/state sync, Ready, loot and already-cast net waves must still run.
inline unsigned customSkillFamily(uint16_t kind) {
    if ((kind >= 0x4a12 && kind <= 0x4a17) ||
        (kind > 0x4c10 && kind < 0x4c16)) return 1;
    if ((kind >= 0x4b50 && kind < 0x4b56) ||
        (kind >= 0x4b60 && kind <= 0x4b62) ||
        (kind > 0x4c16 && kind < 0x4c1c)) return 2;
    return 0;
}
inline bool blocked(void* actor, const bool* option) {
    return state.installed && option && *option && state.hooks.actor && state.hooks.actor(actor);
}
inline void applyPosition(void* actor, float x, float y, uintptr_t caller) {
    // Diagnostics only: the optional observer sees the original request before
    // the freeze gate. It cannot change the gate, the setter target or arguments.
#if QQT_POSITION_WRITER_WITNESS
    if (QqtNativePositionObserver::positionObserver)
        QqtNativePositionObserver::positionObserver(actor, x, y, caller);
#endif
    if (enginePositionCaller(caller) && blocked(actor, state.hooks.frozen)) {
        ++state.blockedMoves;
        return;
    }
    if (state.setPosition) state.setPosition(actor, x, y);
}
inline void __fastcall setPosition(void* actor, void*, float x, float y) {
#ifdef _MSC_VER
    const uintptr_t caller = reinterpret_cast<uintptr_t>(_ReturnAddress());
#else
    const uintptr_t caller = reinterpret_cast<uintptr_t>(__builtin_return_address(0));
#endif
    applyPosition(actor, x, y, caller);
}
inline void __fastcall dispatchSkill(void* actor, void*, int skill) {
    if (blocked(actor, state.hooks.noSkills)) {
        ++state.blockedSkills;
        return;
    }
    if (state.skill) state.skill(actor, skill);
}

inline bool preflight(const qqt_practice_latency::Image& image) {
    const auto* position = image.at(kSetPosition, sizeof(kSetPositionSignature));
    const auto* skill = image.at(kSkillDispatch, sizeof(kSkillSignature));
    const auto* slot = image.at(kSkillSlot, 4);
    uint32_t target = 0;
    if (slot) std::memcpy(&target, slot, 4);
    return position && skill && slot &&
        !std::memcmp(position, kSetPositionSignature, sizeof(kSetPositionSignature)) &&
        !std::memcmp(skill, kSkillSignature, sizeof(kSkillSignature)) && target == kSkillDispatch;
}
inline bool plan(const qqt_practice_latency::Image& image,
                 uintptr_t positionHook, uintptr_t skillHook,
                 qqt_practice_latency::Transaction& tx) {
    if (!preflight(image)) return false;
    unsigned char branch[5] = {0xe9};
    const uint32_t relative = static_cast<uint32_t>(positionHook - reinterpret_cast<uintptr_t>(image.at(kSetPosition, 5)) - 5);
    std::memcpy(branch + 1, &relative, 4);
    return tx.bytes(kSetPosition, kSetPositionSignature, branch, 5) &&
        tx.pointer(kSkillSlot, kSkillDispatch, skillHook);
}
inline bool install(const qqt_practice_latency::Image& image, Hooks hooks) {
    if (state.installed) return true;
    if (!hooks.actor || !hooks.frozen || !hooks.noSkills || !preflight(image)) return false;
    auto* bridge = static_cast<unsigned char*>(VirtualAlloc(nullptr, 16,
        MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE));
    if (!bridge) return false;
    QqtMemoryPatchObservationV2::ObserveAllocation(bridge, 16);
    unsigned char code[10]{};
    std::memcpy(code, kSetPositionSignature, 5);
    code[5] = 0xe9;
    const uint32_t back = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(image.at(kSetPosition, 5) + 5) -
        reinterpret_cast<uintptr_t>(bridge + 10));
    std::memcpy(code + 6, &back, 4);
    QqtMemoryPatchObservationV2::WriteGuard observation(1, bridge, code, sizeof(code));
    std::memcpy(bridge, code, sizeof(code));
    DWORD previous = 0;
    if (!VirtualProtect(bridge, 16, PAGE_EXECUTE_READ, &previous)) {
        QqtMemoryPatchObservationV2::ObservedVirtualFree(bridge, 0, MEM_RELEASE);
        return false;
    }
    FlushInstructionCache(GetCurrentProcess(), bridge, 16);
    observation.Complete(true);
    qqt_practice_latency::Transaction tx(image);
    if (!plan(image, reinterpret_cast<uintptr_t>(&setPosition),
              reinterpret_cast<uintptr_t>(&dispatchSkill), tx)) {
        QqtMemoryPatchObservationV2::ObservedVirtualFree(bridge, 0, MEM_RELEASE);
        return false;
    }
    state.hooks = hooks;
    state.setPosition = reinterpret_cast<SetPosition>(bridge);
    if (!tx.commit()) {
        state = State{};
        QqtMemoryPatchObservationV2::ObservedVirtualFree(bridge, 0, MEM_RELEASE);
        return false;
    }
    state.installed = true;
    return true;
}
} // namespace qqt_practice_monster
