#include "adapter.h"
#include <cstdio>
using namespace QqtUDPRecovery;
#define CHECK(c) do { if (!(c)) { std::fprintf(stderr, "failed line %d: %s\n", __LINE__, #c); return 1; } } while (0)

int main() {
    QqtAdventureSecurity::SessionMaterial session{};
    session.magic = 0x31415351;
    session.uin = 1000001;
    session.identity[0] = 1;
    std::array<unsigned char, 32> key{};
    for (unsigned i = 0; i < 32; ++i)
        key[i] = session.key[i] = static_cast<unsigned char>(i + 1);
    Adapter adapter;
    CHECK(adapter.SetSession(session));
    std::array<unsigned char, 24> legacy{};
    legacy[1] = 24;
    legacy[8] = 1;
    Put(legacy.data() + 9, session.uin, 4);
    legacy[14] = 1;
    legacy[17] = 6;
    sockaddr_in server{};
    server.sin_family = AF_INET;
    server.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    server.sin_port = htons(18000);
    Packet first{}, retry{}, response{};
    CHECK(adapter.Probe(7, legacy.data(), 24, reinterpret_cast<sockaddr *>(&server), sizeof(server), 100, first));
    Packet delayed = first;
    delayed[4] = 2;
    delayed[35] = 42;
    CHECK(Sign(delayed, key));
    sockaddr_in destination{};
    CHECK(adapter.Poll(7, 3100, retry, destination));
    // The challenge is delayed beyond a retry interval but inside its lifetime.
    CHECK(adapter.Confirm(7, delayed, server, 4100, response));
    CHECK(Verify(response, key) && response[4] == 3);
    CHECK(retry == first);
    Packet ack = response;
    ack[4] = 4;
    CHECK(Sign(ack, key));
    auto forged = ack;
    forged[51] ^= 1;
    CHECK(!adapter.Acknowledge(7, forged, server, 4200));
    forged = ack;
    forged[35] ^= 1;
    CHECK(Sign(forged, key));
    CHECK(!adapter.Acknowledge(7, forged, server, 4200));
    CHECK(!adapter.Acknowledge(8, ack, server, 4200));
    auto wrongServer = server;
    wrongServer.sin_port = htons(18001);
    CHECK(!adapter.Acknowledge(7, ack, wrongServer, 4200));
    CHECK(adapter.Acknowledge(7, ack, server, 4500));
    CHECK(!adapter.Acknowledge(7, ack, server, 4501));
    CHECK(adapter.Poll(7, 6100, retry, destination));
    CHECK(retry[34] == 2 && retry[42] == 1 && Verify(retry, key));
    CHECK(!adapter.Confirm(7, delayed, server, 6150, response));
    Packet pending = retry;
    pending[4] = 2;
    pending[35] = 43;
    CHECK(Sign(pending, key));
    CHECK(adapter.Poll(7, 9100, first, destination));
    CHECK(first == retry);
    CHECK(!adapter.Confirm(7, pending, server, 14100, response));
    CHECK(adapter.Poll(7, 14100, first, destination));
    CHECK(first[34] == 3); // Retries never extend the eight-second lifetime.
    legacy[8] = 2;
    CHECK(adapter.Probe(7, legacy.data(), 24, reinterpret_cast<sockaddr *>(&server), sizeof(server), 14101, first));
    CHECK(first[34] == 4 && first[26] == 2 && first[42] == 1);
    CHECK(adapter.Probe(7, legacy.data(), 24, reinterpret_cast<sockaddr *>(&wrongServer), sizeof(server), 14102, first));
    CHECK(first[34] == 5 && first[42] == 1); // Relay change bypasses the old timer.
    adapter.ForgetSocket(7);
    CHECK(!adapter.Poll(7, 18000, retry, destination));
    CHECK(adapter.Probe(7, legacy.data(), 24, reinterpret_cast<sockaddr *>(&wrongServer), sizeof(server), 18000, first));
    CHECK(first[34] == 6 && first[42] == 2);
    CHECK(!adapter.Acknowledge(7, ack, wrongServer, 18001));
    std::puts("UDP recovery: delayed/lost replies, ACK authentication, bounded retry, relay/player change and socket restart passed");
}
