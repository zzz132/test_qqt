#pragma once
#include <cstdint>

namespace qqt_overflow_supply {
// One combined budget for ordinary recycling and initial overflow. Recycled
// items take priority; BOSS transformations have a separate one-item slot.
// Keep itemdelivery.OverflowPerPass identical; do not advance the scene RNG.
inline unsigned perPass(uint32_t seed, uint32_t sceneMS) {
    uint32_t x = seed ^ sceneMS ^ 0x6f766572U;
    x ^= x >> 16;
    x *= 0x7feb352dU;
    x ^= x >> 15;
    x *= 0x846ca68bU;
    x ^= x >> 16;
    return 1U + (x & 1U);
}
}
