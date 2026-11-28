#pragma once
#include <array>
#include <cstdint>
namespace qqt_practice_peer {
// Pointer-free requests, with independent latency windows for each grid cell.
// A rejected press never enters the queue or blocks a different cell.
struct DelayedSpace {
    struct Request {
        uint32_t due = 0;
        std::array<unsigned char, 15> packet{};
        // Diagnostic wall time only: excluded from the deterministic hash.
        uint32_t observedWall = 0;
    };
    static constexpr unsigned kCapacity = 64;
    bool held = false;
    unsigned count = 0;
    std::array<Request, kCapacity> requests{};
    void reset() { *this = {}; }
    bool pendingAt(unsigned row, unsigned col) const {
        for (unsigned i = 0; i < count; ++i)
            if (requests[i].packet[10] == row && requests[i].packet[11] == col) return true;
        return false;
    }
    bool takeDue(uint32_t now, std::array<unsigned char, 15>& output, uint32_t* observedWall = nullptr) {
        for (unsigned i = 0; i < count; ++i) {
            if (static_cast<int32_t>(now - requests[i].due) < 0) continue;
            output = requests[i].packet;
            if (observedWall) *observedWall = requests[i].observedWall;
            for (unsigned at = i + 1; at < count; ++at) requests[at - 1] = requests[at];
            requests[--count] = {};
            return true;
        }
        return false;
    }
    bool newPress(bool down) {
        const bool rising = down && !held;
        held = down;
        return rising;
    }
    bool submit(uint32_t now, uint32_t latency, bool allowed,
                const std::array<unsigned char, 15>& request, uint32_t observedWall = 0) {
        if (!allowed || !latency || latency > 2000 || count == kCapacity ||
            pendingAt(request[10], request[11])) return false;
        requests[count++] = {now + latency, request, observedWall};
        return true;
    }
};
}
