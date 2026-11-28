#pragma once
// Ordinary fixed-table telemetry only. No OS, socket, packet, allocation or
// synchronization dependency. The owning table serializes every call.
#include <cstddef>
#include <cstdint>
#include <limits>
#include <type_traits>

namespace QqtTableCapacity {
enum : uint16_t {
    Known = 1,
    FirstFullSeen = 2,
    CounterSaturated = 4,
    Inconsistent = 8,
    TimeUncertain = 16,
};
struct alignas(8) Snapshot {
    uint64_t sampledAt, firstFullAt;
    uint32_t releasedSlots, capacityRefusals;
    uint16_t occupancy, peak, capacity, flags;
};
static_assert(sizeof(Snapshot) == 32 && alignof(Snapshot) == 8, "fixed telemetry ABI");
static_assert(offsetof(Snapshot, releasedSlots) == 16 && offsetof(Snapshot, occupancy) == 24,
              "same offsets on 32- and 64-bit builds");
static_assert(std::is_trivially_copyable<Snapshot>::value, "POD telemetry only");
static_assert(std::is_trivial<Snapshot>::value && std::is_standard_layout<Snapshot>::value, "plain fixed data");

class Counter {
  public:
    explicit Counter(uint16_t capacity) { value_.capacity = capacity; }
    // Only call after an actual empty logical slot becomes occupied. A same-
    // numeric-handle generation replacement is Released(1), then Added(now).
    void Added(uint64_t observedAt) {
        if (!value_.capacity || value_.occupancy >= value_.capacity) {
            value_.flags |= Inconsistent;
            return;
        }
        ++value_.occupancy;
        if (value_.occupancy > value_.peak) value_.peak = value_.occupancy;
        if (value_.occupancy == value_.capacity && !(value_.flags & FirstFullSeen)) {
            value_.firstFullAt = observedAt;
            value_.flags |= FirstFullSeen;
        }
    }
    // Count actual logical-slot deletions, including successful table clears.
    // Neither lifetime totals nor the first-full event reset on session changes.
    void Released(uint16_t count) {
        if (!count) return;
        AddSaturating(value_.releasedSlots, count);
        if (count > value_.occupancy) {
            value_.flags |= Inconsistent;
            value_.occupancy = 0;
        } else value_.occupancy = static_cast<uint16_t>(value_.occupancy - count);
    }
    // Exclusively an actual no-empty-slot refusal; not a stale token, invalid
    // handle, serial exhaustion, protocol rejection or throttled probe.
    void CapacityRefused() { AddSaturating(value_.capacityRefusals, 1); }
    void Copy(uint64_t sampledAt, uint16_t actualOccupancy, Snapshot& out) {
        if (actualOccupancy != value_.occupancy || actualOccupancy > value_.capacity)
            value_.flags |= Inconsistent;
        out = value_;
        out.sampledAt = sampledAt;
        out.flags |= Known;
        // Caller ticks are sampled outside the table lock. A delayed caller
        // can supply an earlier tick than a concurrently recorded full event.
        // Do not replace either tick with publication time or call this fresh.
        if ((out.flags & FirstFullSeen) && sampledAt < out.firstFullAt)
            out.flags |= TimeUncertain;
    }
  private:
#ifdef QQT_TABLE_CAPACITY_TEST
    friend struct TestAccess;
#endif
    void AddSaturating(uint32_t& destination, uint32_t count) {
        constexpr uint32_t limit = (std::numeric_limits<uint32_t>::max)();
        if (count >= limit - destination) {
            destination = limit;
            value_.flags |= CounterSaturated;
        } else destination += count;
    }
    Snapshot value_{};
};
} // namespace QqtTableCapacity
