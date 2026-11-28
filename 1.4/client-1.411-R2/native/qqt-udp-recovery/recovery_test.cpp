#include "hooks.h"
#include <cstdio>
#include <string>
#include <vector>
using namespace QqtUDPRecovery;
#define CHECK(c)                                                                                                  \
    do {                                                                                                          \
        if (!(c)) {                                                                                               \
            std::fprintf(stderr, "check failed line %d: %s (WSA=%d)\n", __LINE__, #c, WSAGetLastError());         \
            return 1;                                                                                             \
        }                                                                                                         \
    } while (0)
static std::string Hex(const Packet &p) {
    static const char h[] = "0123456789abcdef";
    std::string s;
    for (auto b : p) {
        s += h[b >> 4];
        s += h[b & 15];
    }
    return s;
}
static std::array<unsigned char, 24> Presence() {
    std::array<unsigned char, 24> p{};
    p[1] = 24;
    p[8] = 1;
    Put(p.data() + 9, 1000001, 4);
    p[14] = 1;
    p[17] = 6;
    p[23] = 1;
    return p;
}
static sockaddr_in Address(unsigned short port) {
    sockaddr_in a{};
    a.sin_family = AF_INET;
    a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    a.sin_port = htons(port);
    return a;
}
static SOCKET Socket(sockaddr_in &a) {
    auto s = ::socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    if (s == INVALID_SOCKET)
        return s;
    if (bind(s, reinterpret_cast<const sockaddr *>(&a), sizeof(a))) {
        closesocket(s);
        return INVALID_SOCKET;
    }
    int n = sizeof(a);
    getsockname(s, reinterpret_cast<sockaddr *>(&a), &n);
    DWORD timeout = 1000;
    setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char *>(&timeout), sizeof(timeout));
    return s;
}
int wmain(int argc, wchar_t **argv) {
    QqtAdventureSecurity::SessionMaterial m{};
    m.magic = 0x31415351;
    m.uin = 1000001;
    m.identity[0] = 1;
    m.identity[1] = 2;
    m.identity[2] = 3;
    for (unsigned i = 0; i < 32; ++i)
        m.key[i] = static_cast<unsigned char>(i + 1);
    std::array<unsigned char, 32> key{};
    std::memcpy(key.data(), m.key, 32);
    Adapter a;
    CHECK(a.SetSession(m));
    auto legacy = Presence();
    auto destination = Address(18000);
    Packet probe{}, response{};
    CHECK(a.Probe(7, legacy.data(), 24, reinterpret_cast<sockaddr *>(&destination), sizeof(destination), 100,
                  probe));
    CHECK(Hex(probe) == "515552310101020300000000000000000000000000000f4241000100000000000000010000000000000001000"
                        "00000000000008337b965725c52818452f1af1a2774059619adf1c0560ab56d705f0f6fb70b0f");
    CHECK(a.SetSession(m));
    CHECK(!a.Probe(7, legacy.data(), 24, reinterpret_cast<sockaddr *>(&destination), sizeof(destination), 101,
                   response));
    Packet challenge = probe;
    challenge[4] = 2;
    challenge[35] = 17;
    CHECK(Sign(challenge, key));
    CHECK(a.Confirm(7, challenge, destination, 200, response));
    CHECK(response[4] == 3 && Verify(response, key));
    auto wrong = challenge;
    wrong[51] ^= 1;
    CHECK(!a.Confirm(7, wrong, destination, 200, response));
    CHECK(!a.Confirm(8, challenge, destination, 200, response));
    auto peer = Address(18001);
    CHECK(!a.Confirm(7, challenge, peer, 200, response));
    CHECK(a.Probe(8, legacy.data(), 24, reinterpret_cast<sockaddr *>(&destination), sizeof(destination), 201,
                  response));
    CHECK(response[34] == 2);
    CHECK(!a.Confirm(8, challenge, destination, 202, response));
    legacy[14] = 2;
    CHECK(!a.Probe(8, legacy.data(), 24, reinterpret_cast<sockaddr *>(&peer), sizeof(peer), 3201, response));
    CHECK(a.Probe(8, legacy.data(), 24, reinterpret_cast<sockaddr *>(&destination), sizeof(destination), 3201,
                  response));
    CHECK(response[34] == 2); // No ACK yet: keep the in-flight challenge valid.
    a.ForgetSocket(8);
    CHECK(a.Probe(8, legacy.data(), 24, reinterpret_cast<sockaddr *>(&destination), sizeof(destination), 3202,
                  response));
    CHECK(response[42] == 3 && response[34] == 3);
    auto wrongSession = m;
    wrongSession.key[0] ^= 1;
    CHECK(!a.SetSession(wrongSession));
    Adapter idle;
    sockaddr_in idleTarget{};
    CHECK(!idle.Poll(7, 3100, response, idleTarget));
    CHECK(idle.SetSession(m));
    CHECK(!idle.Poll(7, 3100, response, idleTarget));
    legacy = Presence();
    CHECK(idle.Probe(7, legacy.data(), 24, reinterpret_cast<sockaddr *>(&destination), sizeof(destination), 100, probe));
    CHECK(!idle.Poll(8, 3100, response, idleTarget));
    CHECK(!idle.Poll(7, 3099, response, idleTarget));
    CHECK(idle.Poll(7, 3100, response, idleTarget));
    CHECK(SameAddress(idleTarget, destination) && response[34] == 1 && response[42] == 1 && Verify(response, key));
    CHECK(!idle.Probe(7, legacy.data(), 24, reinterpret_cast<sockaddr *>(&destination), sizeof(destination), 3101, probe));
    CHECK(idle.SetSession(m)); // TCP continuation retains the timer/epoch.
    CHECK(idle.Poll(7, 6100, response, idleTarget) && response[34] == 1 && response[42] == 1);
    idle.ForgetSocket(7);
    CHECK(!idle.Poll(7, 9100, response, idleTarget));
    CHECK(!idle.Poll(INVALID_SOCKET, 9100, response, idleTarget));
    CHECK(idle.Probe(7, legacy.data(), 24, reinterpret_cast<sockaddr *>(&destination), sizeof(destination), 9100, probe));
    CHECK(probe[34] == 2 && probe[42] == 2);
    auto replacementSession = m;
    replacementSession.identity[0] ^= 1;
    replacementSession.key[0] ^= 1;
    CHECK(idle.SetSession(replacementSession));
    CHECK(!idle.Poll(7, 12100, response, idleTarget));
    WSADATA wsa{};
    CHECK(WSAStartup(MAKEWORD(2, 2), &wsa) == 0);
    using SendFn = int(WSAAPI *)(SOCKET, const char *, int, int, const sockaddr *, int);
    using ReceiveFn = int(WSAAPI *)(SOCKET, char *, int, int, sockaddr *, int *);
    using SelectFn = int(WSAAPI *)(int, fd_set *, fd_set *, fd_set *, const timeval *);
    SendFn send = &Hooks::Send;
    ReceiveFn receive = &Hooks::Receive;
    SelectFn select = &Hooks::Select;
    if (argc == 2) {
        const std::wstring directory = argv[1];
        CHECK(LoadLibraryExW((directory + L"\\vqqsdl.dll").c_str(), nullptr, LOAD_WITH_ALTERED_SEARCH_PATH));
        CHECK(LoadLibraryExW((directory + L"\\TenQQt.dll").c_str(), nullptr, LOAD_WITH_ALTERED_SEARCH_PATH));
        // Client.exe imports bundled MFC directly; loading only the two
        // transport libraries does not reproduce that executable dependency.
        CHECK(LoadLibraryExW((directory + L"\\MFC42.DLL").c_str(), nullptr, LOAD_WITH_ALTERED_SEARCH_PATH));
        CHECK(Hooks::Instance().Install());
        CHECK(Hooks::Instance().Install());
        auto base = reinterpret_cast<unsigned char *>(GetModuleHandleW(L"vqqsdl.dll"));
        // These pinned fixture import RVAs verify the live PE import patch, not just
        // a direct callback. Production discovery uses names/ordinals instead.
        send = *reinterpret_cast<SendFn *>(base + 0x8524c);
        receive = *reinterpret_cast<ReceiveFn *>(base + 0x85284);
        select = *reinterpret_cast<SelectFn *>(base + 0x8525c);
        CHECK(send == &Hooks::Send && receive == &Hooks::Receive && select == &Hooks::Select);
    }
    CHECK(Hooks::Instance().adapter.SetSession(m));
    auto serverAddress = Address(0), clientAddress = Address(0);
    const auto server = Socket(serverAddress), client = Socket(clientAddress);
    CHECK(server != INVALID_SOCKET && client != INVALID_SOCKET);
    legacy = Presence();
    CHECK(send(client, reinterpret_cast<const char *>(legacy.data()), 24, 0,
               reinterpret_cast<const sockaddr *>(&serverAddress), sizeof(serverAddress)) == 24);
    unsigned char buffer[2048]{};
    sockaddr_in observed{};
    int observedLength = sizeof(observed);
    // Native send completion precedes optional QUR work. Arrival order is not
    // the contract: require exactly one unchanged native frame and one valid
    // authenticated probe, both from this self-owned client endpoint.
    bool nativeSeen = false, probeSeen = false;
    for (unsigned i = 0; i < 2; ++i) {
        observedLength = sizeof(observed);
        const int count = recvfrom(server, reinterpret_cast<char *>(buffer), sizeof(buffer), 0,
                                  reinterpret_cast<sockaddr *>(&observed), &observedLength);
        CHECK(observedLength == sizeof(observed) && SameAddress(observed, clientAddress));
        if (count == 83) {
            CHECK(!probeSeen);
            std::memcpy(probe.data(), buffer, 83);
            CHECK(Verify(probe, key) && probe[4] == 1);
            probeSeen = true;
        } else {
            CHECK(count == 24 && !nativeSeen && std::memcmp(buffer, legacy.data(), 24) == 0);
            nativeSeen = true;
        }
    }
    CHECK(nativeSeen && probeSeen);
    fd_set pending{};
    FD_ZERO(&pending);
    FD_SET(server, &pending);
    timeval immediate{};
    CHECK(::select(0, &pending, nullptr, nullptr, &immediate) == 0);
    challenge = probe;
    challenge[4] = 2;
    challenge[35] = 42;
    CHECK(Sign(challenge, key));
    CHECK(::sendto(server, reinterpret_cast<const char *>(challenge.data()), 83, 0,
                   reinterpret_cast<const sockaddr *>(&clientAddress), sizeof(clientAddress)) == 83);
    const char gameplay[] = "native-gameplay-unchanged";
    CHECK(::sendto(server, gameplay, sizeof(gameplay), 0, reinterpret_cast<const sockaddr *>(&clientAddress),
                   sizeof(clientAddress)) == sizeof(gameplay));
    observedLength = sizeof(observed);
    CHECK(receive(client, reinterpret_cast<char *>(buffer), sizeof(buffer), 0,
                  reinterpret_cast<sockaddr *>(&observed), &observedLength) == sizeof(gameplay));
    CHECK(std::memcmp(buffer, gameplay, sizeof(gameplay)) == 0);
    CHECK(SameAddress(observed, serverAddress));
    CHECK(recvfrom(server, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == 83);
    std::memcpy(response.data(), buffer, 83);
    CHECK(response[4] == 3 && Verify(response, key));

    // A stationary secondary may receive only: the native receive poll must
    // maintain/recover its own mapping even when it sends no gameplay at all.
    u_long nonblocking = 1;
    CHECK(ioctlsocket(client, FIONBIO, &nonblocking) == 0);
    Packet ack = response;
    ack[4] = 4;
    CHECK(Sign(ack, key));
    CHECK(::sendto(server, reinterpret_cast<const char *>(ack.data()), 83, 0,
                   reinterpret_cast<const sockaddr *>(&clientAddress), sizeof(clientAddress)) == 83);
    CHECK(receive(client, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == SOCKET_ERROR);
    CHECK(WSAGetLastError() == WSAEWOULDBLOCK);
    Sleep(3100);
    CHECK(receive(client, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == SOCKET_ERROR);
    CHECK(WSAGetLastError() == WSAEWOULDBLOCK);
    CHECK(recvfrom(server, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == 83);
    std::memcpy(probe.data(), buffer, 83);
    CHECK(probe[4] == 1 && probe[34] == 2 && probe[42] == 1 && Verify(probe, key));
    challenge = probe;
    challenge[4] = 2;
    challenge[35] = 43;
    CHECK(Sign(challenge, key));
    CHECK(::sendto(server, reinterpret_cast<const char *>(challenge.data()), 83, 0,
                   reinterpret_cast<const sockaddr *>(&clientAddress), sizeof(clientAddress)) == 83);
    CHECK(receive(client, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == SOCKET_ERROR);
    CHECK(WSAGetLastError() == WSAEWOULDBLOCK);
    CHECK(recvfrom(server, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == 83);
    std::memcpy(response.data(), buffer, 83);
    CHECK(response[4] == 3 && response[34] == 2 && Verify(response, key));
    ack = response;
    ack[4] = 4;
    CHECK(Sign(ack, key));
    CHECK(::sendto(server, reinterpret_cast<const char *>(ack.data()), 83, 0,
                   reinterpret_cast<const sockaddr *>(&clientAddress), sizeof(clientAddress)) == 83);
    CHECK(receive(client, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == SOCKET_ERROR);
    CHECK(WSAGetLastError() == WSAEWOULDBLOCK);

    // Frequent native receive polls and sends share one probe deadline.
    for (unsigned i = 0; i < 100; ++i) {
        CHECK(receive(client, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == SOCKET_ERROR);
        CHECK(WSAGetLastError() == WSAEWOULDBLOCK);
    }
    CHECK(send(client, reinterpret_cast<const char *>(legacy.data()), 24, 0,
               reinterpret_cast<const sockaddr *>(&serverAddress), sizeof(serverAddress)) == 24);
    CHECK(recvfrom(server, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == 24);
    CHECK(std::memcmp(buffer, legacy.data(), 24) == 0);
    CHECK(ioctlsocket(server, FIONBIO, &nonblocking) == 0);
    CHECK(recvfrom(server, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == SOCKET_ERROR);
    CHECK(WSAGetLastError() == WSAEWOULDBLOCK);
    // A readiness-gated path must recover without calling recvfrom first.
    Sleep(3100);
    fd_set ready{};
    FD_ZERO(&ready);
    FD_SET(client, &ready);
    const timeval noWait{};
    CHECK(select(0, &ready, nullptr, nullptr, &noWait) == 0);
    CHECK(ready.fd_count == 0);
    nonblocking = 0;
    CHECK(ioctlsocket(server, FIONBIO, &nonblocking) == 0);
    CHECK(recvfrom(server, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == 83);
    std::memcpy(probe.data(), buffer, 83);
    CHECK(probe[4] == 1 && probe[34] == 3 && probe[42] == 1 && Verify(probe, key));
    challenge = probe;
    challenge[4] = 2;
    challenge[35] = 44;
    CHECK(Sign(challenge, key));
    CHECK(::sendto(server, reinterpret_cast<const char *>(challenge.data()), 83, 0,
                   reinterpret_cast<const sockaddr *>(&clientAddress), sizeof(clientAddress)) == 83);
    FD_ZERO(&ready);
    FD_SET(client, &ready);
    const timeval boundedWait{1, 0};
    CHECK(select(0, &ready, nullptr, nullptr, &boundedWait) == 1);
    CHECK(FD_ISSET(client, &ready));
    CHECK(receive(client, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == SOCKET_ERROR);
    CHECK(WSAGetLastError() == WSAEWOULDBLOCK);
    CHECK(recvfrom(server, reinterpret_cast<char *>(buffer), sizeof(buffer), 0, nullptr, nullptr) == 83);
    std::memcpy(response.data(), buffer, 83);
    CHECK(response[4] == 3 && response[34] == 3 && Verify(response, key));
    CHECK(Hooks::Close(client) == 0);
    CHECK(closesocket(server) == 0);
    WSACleanup();
    std::puts("UDP recovery native: cross-language MAC, replay/session/socket/server guards, periodic probe, real "
              "UDP IAT send/receive, idle secondary recovery and unchanged gameplay passed");
    return 0;
}
