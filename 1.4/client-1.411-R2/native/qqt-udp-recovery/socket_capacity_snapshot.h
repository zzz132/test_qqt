#pragma once
// Optional ordinary diagnostic extension. This is local POD transport data,
// never a game packet, anti-cheat fact, native-application ACK, or queue size.
#include "socket_receive_facts.h"
#include "table_capacity.h"
#include <cstddef>
#include <cstring>
#include <type_traits>

namespace QqtSocketObservation {
constexpr uint32_t kCapacitySchema = 0x32565352; // RSV2; RSV1 remains 4032 bytes.
constexpr uint32_t kCapacityVersion = 2;
struct alignas(8) CapacitySnapshot {
    Snapshot receive;
    QqtTableCapacity::Snapshot recoveryHistory;
    QqtTableCapacity::Snapshot socketGenerations;
};
static_assert(sizeof(CapacitySnapshot) == 4096, "RSV2 fits the existing QOS1 payload");
static_assert(offsetof(CapacitySnapshot, recoveryHistory) == 4032 &&
              offsetof(CapacitySnapshot, socketGenerations) == 4064, "fixed x86/x64 layout");
static_assert(std::is_trivially_copyable<CapacitySnapshot>::value, "POD transport only");

// Immutable after Observer.Open, with process-lifetime context. Each callback
// attempts only its own table lock, does not wait, and never calls the observer.
struct CapacitySource {
    using Read = bool (*)(void*, uint64_t, QqtTableCapacity::Snapshot&) noexcept;
    void* context = nullptr;
    Read recoveryHistory = nullptr, socketGenerations = nullptr;
    bool Enabled() const { return context && recoveryHistory && socketGenerations; }
};

inline CapacitySnapshot ExtendCapacitySnapshot(const Snapshot& receive) {
    CapacitySnapshot result{};
    result.receive = receive;
    result.receive.schema = kCapacitySchema;
    result.receive.version = kCapacityVersion;
    result.receive.bytes = sizeof(result);
    return result;
}

inline const char* ValidateTableCapacity(const QqtTableCapacity::Snapshot& table, uint64_t publishedTick) {
    using namespace QqtTableCapacity;
    constexpr uint16_t allowed = Known | FirstFullSeen | CounterSaturated | Inconsistent | TimeUncertain;
    if (table.flags & ~allowed) return "BadTableCapacityFlags";
    if (!(table.flags & Known)) {
        const QqtTableCapacity::Snapshot empty{};
        if (std::memcmp(&table, &empty, sizeof(table))) return "BadUnknownTableCapacity";
        return nullptr;
    }
    if (!table.capacity || table.occupancy > table.peak || table.peak > table.capacity)
        return "BadTableCapacityBounds";
    if (table.sampledAt > publishedTick) return "BadTableCapacitySampleTick";
    const bool firstFullSeen = (table.flags & FirstFullSeen) != 0;
    if (firstFullSeen != (table.peak == table.capacity) || (table.capacityRefusals && !firstFullSeen))
        return "BadTableCapacityFirstFull";
    if (table.flags & FirstFullSeen) {
        if (table.peak != table.capacity || table.firstFullAt > publishedTick)
            return "BadTableCapacityFirstFull";
    } else if (table.firstFullAt || (table.flags & TimeUncertain)) {
        return "BadTableCapacityFirstFull";
    }
    const bool timeUncertain = (table.flags & FirstFullSeen) && table.sampledAt < table.firstFullAt;
    if (timeUncertain != bool(table.flags & TimeUncertain)) return "BadTableCapacityTimeFlag";
    return nullptr;
}
} // namespace QqtSocketObservation
