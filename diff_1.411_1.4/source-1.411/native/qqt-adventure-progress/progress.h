#pragma once
#include "progress_data.h"

// Must match game.AdventureClientPoints. These are presentation DWORDs;
// authoritative courage remains uint64 on the server and in the private
// progress notice. Original 0..29 values keep their exact representation.
namespace QqtAdventureProgress {
static_assert(maximumProjection < 0x7fffffffU, "native signed courage limit");
static_assert(sizeof(points) / sizeof(points[0]) == maximumLevel + 1, "level count");

inline unsigned level(uint32_t value) {
    for (unsigned next = 1; next <= maximumLevel; ++next)
        if (value < points[next]) return next - 1;
    return maximumLevel;
}

inline float percentage(uint32_t value) {
    if (value >= maximumProjection) return 100.0f;
    const unsigned current = level(value);
    return static_cast<float>(value - points[current]) * 100.0f /
           static_cast<float>(points[current + 1] - points[current]);
}

}
