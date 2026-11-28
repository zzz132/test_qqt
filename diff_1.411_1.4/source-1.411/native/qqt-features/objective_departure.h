#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>

// NOTIFY_LEAVE_ROOM produces one native 0x10EC on every remaining client,
// before the separate arbitrator-change notification. Do not make the drop
// depend on the old/new host, or send a second pickup/deposit notification.
#include "memory_patch_observer_win32_v2.h"

namespace QqtObjectiveDeparture {
template<class T> static T& Field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
static bool installed = false;
using Leave = void (__thiscall*)(void*, void*);

static bool Drop(void* rule, void* player, int kind) {
    if (!rule || !player || Field<int>(rule, 8) != kind) return false;
    void* game = Field<void*>(rule, 4);
    if (!game || Field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4) != game ||
        Field<void*>(game, 0x4ea4) != rule) return false;
    void* world = static_cast<unsigned char*>(game) + 0x1310;
    void* stats = Field<void*>(player, 0x400);
    if (!stats || Field<void*>(player, 0x3fc) != world) return false;
    using Lookup = void* (__thiscall*)(void*, std::uint16_t);
    if (reinterpret_cast<Lookup>(0x5a287f)(world, Field<std::uint16_t>(player, 0x328)) != player)
        return false;
    using Carry = unsigned char (__thiscall*)(void*);
    const unsigned char carry = reinterpret_cast<Carry>(0x5aa586)(stats);
    if (kind == 3 ? (carry < 1 || carry > 8) : (carry < 12 || carry > 16)) return false;

    // Current feet position, not the respawn cell at player+0x470. Match the
    // existing death/drop object's row/column convention (40 pixels per cell).
    const float x = Field<float>(player, 0x338), y = Field<float>(player, 0x33c);
    const int rows = Field<int>(world, 0x3b7c), columns = Field<int>(world, 0x3b78);
    if (rows < 1 || rows > 13 || columns < 1 || columns > 15 ||
        !(x >= 0 && x < columns * 40 && y >= 0 && y < rows * 40)) return false;
    const short row = static_cast<short>(y / 40), column = static_cast<short>(x / 40);
    using Factory = void* (__cdecl*)();
    using Create = void* (__thiscall*)(void*, unsigned char);
    void* factory = reinterpret_cast<Factory>(0x5cb087)();
    if (!factory) return false;
    void* object = reinterpret_cast<Create>(0x5cc675)(factory, carry);
    if (!object) return false; // Leave the original recovery path available.
    using Position = void (__thiscall*)(void*, short, short);
    using Add = void (__thiscall*)(void*, void*);
    using SetCarry = void (__thiscall*)(void*, unsigned char);
    reinterpret_cast<Position>(0x5f760a)(object, row, column);
    reinterpret_cast<Add>(0x5e3894)(static_cast<unsigned char*>(world) + 0x1308, object);
    // Clear only after the native ground object is registered. The original
    // leave callback still cleans up the avatar, but cannot return this item
    // to a base/dispatch queue, nor duplicate it on a repeated notification.
    reinterpret_cast<SetCarry>(0x5aa4ec)(stats, 0xff);
    return true;
}
static void __fastcall BunLeave(void* rule, void*, void* player) {
    Drop(rule, player, 3);
    reinterpret_cast<Leave>(0x60bc28)(rule, player);
}
static void __fastcall HeroLeave(void* rule, void*, void* player) {
    Drop(rule, player, 6);
    reinterpret_cast<Leave>(0x60abbe)(rule, player);
}
static bool Write(std::uintptr_t address, std::uintptr_t value) {
    void* slot = reinterpret_cast<void*>(address);
    QqtMemoryPatchObservationV2::WriteGuard observation(13, slot, &value, sizeof(value));
    DWORD old = 0;
    if (!VirtualProtect(slot, sizeof(value), PAGE_EXECUTE_READWRITE, &old)) return false;
    std::memcpy(slot, &value, sizeof(value));
    FlushInstructionCache(GetCurrentProcess(), slot, sizeof(value));
    DWORD unused = 0;
    const BOOL observationRestored = VirtualProtect(slot, sizeof(value), old, &unused);
    observation.Complete(observationRestored != FALSE);
    return true;
}
static bool Install() {
    if (installed) return true;
    // Rule vtable +0x20 is exclusively player departure. Death, manual drops,
    // deposits, round-end scoring and other rule vtables remain native.
    const std::uintptr_t bun = 0x7a44b0 + 0x20, hero = 0x7a43cc + 0x20;
    if (*reinterpret_cast<std::uintptr_t*>(bun) != 0x60bc28 ||
        *reinterpret_cast<std::uintptr_t*>(hero) != 0x60abbe) return false;
    const unsigned char getter[] = {0x8a,0x81,0xb0,0x02,0,0,0xc3};
    const unsigned char setter[] = {0x8a,0x44,0x24,0x04,0x3c,0xff,0x88,0x81,0xb0,0x02,0,0};
    const unsigned char create[] = {0xb8,0x9a,0xa4,0x65,0,0xe8,0x85,0x3e,0x05,0};
    const unsigned char position[] = {0x66,0x8b,0x44,0x24,0x04,0x66,0x85,0xc0,0x7c,0x48};
    const unsigned char add[] = {0xb8,0xa4,0xb2,0x65,0,0xe8,0x66,0xcc,0x03,0};
    if (std::memcmp(reinterpret_cast<void*>(0x5aa586), getter, sizeof(getter)) ||
        std::memcmp(reinterpret_cast<void*>(0x5aa4ec), setter, sizeof(setter)) ||
        std::memcmp(reinterpret_cast<void*>(0x5cc675), create, sizeof(create)) ||
        std::memcmp(reinterpret_cast<void*>(0x5f760a), position, sizeof(position)) ||
        std::memcmp(reinterpret_cast<void*>(0x5e3894), add, sizeof(add))) return false;
    if (!Write(bun, reinterpret_cast<std::uintptr_t>(&BunLeave))) return false;
    if (!Write(hero, reinterpret_cast<std::uintptr_t>(&HeroLeave))) {
        Write(bun, 0x60bc28);
        return false;
    }
    installed = true;
    return true;
}
} // namespace QqtObjectiveDeparture
