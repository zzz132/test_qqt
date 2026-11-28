#pragma once
#include <cstdint>

// Exact dd27 Client: competitive mine11 uses the base player at 7A1BCC;
// adventure uses 7A1E60, whose 5B9F1C tick calls the base 5ABE96 first.
// Both +30 slots are thiscall(actor, elapsed), ret 4, with scene at +3FC.
// Keep the native entry for each class: calling the adventure extension on
// the smaller competitive actor would read fields outside its contract.
namespace qqt_local_operation_actors {
struct Entry { uintptr_t table, tick; };
constexpr Entry kCompetitive{0x7a1bcc, 0x5abe96};
constexpr Entry kAdventure{0x7a1e60, 0x5b9f1c};
constexpr Entry kPlayers[]{kAdventure, kCompetitive};
constexpr uintptr_t kCompetitiveBoss = 0x7a1d2c;
inline uintptr_t tickFor(uintptr_t table) {
    for (const auto& entry : kPlayers) if (entry.table == table) return entry.tick;
    return 0;
}
inline bool player(uintptr_t table) { return tickFor(table) != 0; }
}
