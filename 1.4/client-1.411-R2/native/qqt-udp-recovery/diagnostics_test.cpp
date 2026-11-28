// Run the real loopback exchange with counters enabled, then verify that the
// malformed-input diagnostic path neither emits nor modifies a QUR packet.
#ifndef QQT_UDP_RECOVERY_DIAGNOSTICS
#error Build this test with QQT_UDP_RECOVERY_DIAGNOSTICS enabled
#endif
#define main RunLoopbackExchange
#include "qqt2_type3_loopback_test.cpp"
#undef main

int main() {
    CHECK(RunLoopbackExchange() == 0);
    const auto& counters = diagnosticCounters;
    CHECK(counters.magic == 0x31444751 && counters.size == 88);
    CHECK(counters.roomSeen == 1 && counters.learnedServer == 1);
    CHECK(counters.emittedProbe == 1 && counters.badIdentity == 0);
    CHECK(counters.badRoomShape == 0 && counters.badRoomChecksum == 0);
    CHECK(counters.badLength == 0 && counters.badType == 0);
    const LONG before = counters.probes;
    const LONG rejected = counters.badArguments;
    Packet out{};
    out.fill(0xa5);
    const Packet original = out;
    Adapter adapter;
    CHECK(!adapter.Probe(INVALID_SOCKET, nullptr, 0, nullptr, 0, 1, out));
    CHECK(out == original && counters.emittedProbe == 1);
    CHECK(counters.probes == before + 1 && counters.badArguments == rejected + 1);
    CHECK(counters.lastLength == 0 && counters.lastAddressLength == 0);
    std::puts("PASS: opt-in bounded counters preserve real UDP exchange and rejected output bytes");
    return 0;
}
