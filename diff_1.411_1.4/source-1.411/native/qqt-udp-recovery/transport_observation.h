#pragma once
#include "adapter.h"
#include "../qqt-peer-transport/relay_compression.h"

namespace QqtUDPRecovery {
// Ordinary adapter composition only. The caller serializes this operation with
// transport lifetime changes; native socket calls are never made here.
inline bool ObserveRecoveryAndCompression(Adapter& recovery, QqtRelayCompression::Adapter& compression,
        SOCKET socket, const unsigned char* data, int length, const sockaddr* to, int tolen,
        ULONGLONG now, Packet& probe, uint32_t stage) {
    bool retiredObservation = false;
    const bool ready = recovery.Probe(socket, data, length, to, tolen, now, probe, stage,
                                      &retiredObservation);
    // A superseded or capacity-refused socket cannot retire the current decoder.
    // False from Probe alone is not a veto: current throttled sockets and an
    // independently configured codec with no active QUR keep their behavior.
    if (!retiredObservation)
        compression.ObserveNative(socket, data, length, to, tolen, stage);
    return ready;
}
} // namespace QqtUDPRecovery
