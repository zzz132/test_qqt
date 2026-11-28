#pragma once
#include <cstdint>
#include <cstring>

namespace QqtSeatSpawn {
struct Cell { uint16_t row, col; };
struct Plan {
    Cell cells[8]{};
    Cell camps[2][8]{};
    unsigned count = 0;
    unsigned counts[2]{};
};
inline thread_local const Plan* active = nullptr;
using Init = unsigned char (__thiscall*)(void*, void*, void*);
using Sample = void (__thiscall*)(void*, unsigned, void*);
using Collect = void (__thiscall*)(void*, void*);

inline unsigned char Initialize(uintptr_t entry, void* scene, void* begin, void* map) {
    auto init = reinterpret_cast<Init>(entry);
    auto* record = static_cast<const uint8_t*>(begin);
    if (!record || std::memcmp(record + 0x59a, "QQTSPWN1", 8) != 0) {
        return init(scene, begin, map);
    }

    auto* bytes = static_cast<const uint8_t*>(map);
    uint32_t lengths[2];
    std::memcpy(&lengths[0], bytes + 0x363c, 4);
    std::memcpy(&lengths[1], bytes + 0x3660, 4);
    Plan plan;
    plan.count = record[0x12];
    if (plan.count < 2 || plan.count > 8) return 0;
    unsigned used = 0;
    for (unsigned i = 0; i < plan.count; ++i) {
        const unsigned point = record[0x5a2 + i] - 1u;
        if (point >= 16 || point % 8 >= lengths[point / 8] || (used & (1u << point))) return 0;
        used |= 1u << point;
        const unsigned camp = point / 8;
        Cell cell;
        std::memcpy(&cell, bytes + (camp ? 0x3664 : 0x3640) + (point % 8) * sizeof(Cell), sizeof(Cell));
        plan.cells[i] = cell;
        plan.camps[camp][plan.counts[camp]++] = cell;
    }
    if (entry == 0x5b68d3 && plan.counts[0] != plan.counts[1]) return 0;
    active = &plan;
    const unsigned char result = init(scene, begin, map);
    active = nullptr;
    return result;
}

inline unsigned char __fastcall InitializeFree(void* scene, void*, void* begin, void* map) {
    return Initialize(0x5b653f, scene, begin, map);
}

inline void __fastcall CollectFree(void* map, void*, void* vector) {
    reinterpret_cast<Collect>(0x5c18e2)(map, vector);
    if (!active) return;
    auto* cells = static_cast<Cell**>(vector)[1];
    auto* end = static_cast<Cell**>(vector)[2];
    Cell ordered[16];
    std::memcpy(ordered, active->cells, active->count * sizeof(Cell));
    auto count = active->count;
    for (auto* it = cells; it != end; ++it) {
        unsigned i = 0;
        while (i < active->count && (ordered[i].row != it->row || ordered[i].col != it->col)) ++i;
        if (i == active->count) ordered[count++] = *it;
    }
    std::memcpy(cells, ordered, count * sizeof(Cell));
}

template<unsigned Camp>
inline void __fastcall SampleTeam(void* map, void*, unsigned count, void* vector) {
    reinterpret_cast<Sample>(Camp ? 0x5c1a8c : 0x5c19ee)(map, count, vector);
    if (active) {
        std::memcpy(static_cast<Cell**>(vector)[1], active->camps[Camp], count * sizeof(Cell));
    }
}

inline void Install(bool (*redirect)(uintptr_t, uintptr_t, void*, unsigned char)) {
    for (uintptr_t call : {0x5f49fau, 0x60966du, 0x60bd09u}) {
        redirect(call, 0x5b653f, reinterpret_cast<void*>(&InitializeFree), 0xe8);
    }
    redirect(0x5b658d, 0x5c18e2, reinterpret_cast<void*>(&CollectFree), 0xe8);
    redirect(0x5b6969, 0x5c19ee, reinterpret_cast<void*>(&SampleTeam<0>), 0xe8);
    redirect(0x5b697e, 0x5c1a8c, reinterpret_cast<void*>(&SampleTeam<1>), 0xe8);
}
} // namespace QqtSeatSpawn
