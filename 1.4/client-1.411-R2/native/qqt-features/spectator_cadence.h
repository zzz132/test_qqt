#pragma once
#include <cstdint>

namespace QqtScreenCadence {
inline constexpr unsigned FramesPerSecond = 10;
inline bool FrameFresh(uint64_t now, uint64_t captured) {
    return captured && now >= captured && now-captured < 250;
}
// Absolute microsecond deadlines include encode/network time. Late frames are
// dropped, never queued or replayed in a burst after a slow connection.
struct Clock {
    uint64_t next = 0, remainder = 0;
    bool Ready(uint64_t now) {
        if (next && now < next) return false;
        if (!next || now > next + 1000000 / FramesPerSecond) next = now;
        do {
            next += 1000000 / FramesPerSecond;
            remainder += 1000000 % FramesPerSecond;
            if (remainder >= FramesPerSecond) { ++next; remainder -= FramesPerSecond; }
        } while (next <= now);
        return true;
    }
    uint32_t WaitMilliseconds(uint64_t now) const {
        return next > now ? uint32_t((next - now + 999) / 1000) : 0;
    }
    uint64_t WaitMicroseconds(uint64_t now) const { return next > now ? next - now : 0; }
};
}
