#pragma once
#include <cstddef>
#include <cstdint>
#include <limits>

// Called only for an authenticated QSV1 view ticket. The owner serializes
// this state with its generation lock; reset it whenever a ticket is replaced.
namespace QqtReplayStatus {
struct State {
    int status = -1, format = -1;
    uint32_t elapsed = 0, total = 0, sequence = 0;
    bool Terminal() const { return status >= 2; }
    void Fail() { if (status != 2) status = 4; }
    static uint32_t BE32(const unsigned char* p) {
        return (uint32_t(p[0]) << 24) | (uint32_t(p[1]) << 16) |
               (uint32_t(p[2]) << 8) | uint32_t(p[3]);
    }
    bool Accept(const unsigned char* data, size_t size, uint32_t acknowledged) {
        if (!data || size != 16 || data[0] != 'T' || data[1] > 4 ||
            data[2] > 2 || data[3] != 0 || Terminal()) return false;
        const uint32_t at = BE32(data + 4), length = BE32(data + 8), last = BE32(data + 12);
        if (!length || length > uint32_t(std::numeric_limits<int>::max()) ||
            at > length || last >= 0x80000000u ||
            (format >= 0 && (format != data[2] || total != length || at < elapsed || last < sequence))) return false;
        // A timer/metadata-only completion is insufficient. The server may
        // finish only after the exact last successfully decoded frame's ACK.
        if (data[1] == 2 && (!last || last != acknowledged || at != length)) return false;
        status = data[1]; format = data[2]; elapsed = at; total = length; sequence = last;
        return true;
    }
};
}
