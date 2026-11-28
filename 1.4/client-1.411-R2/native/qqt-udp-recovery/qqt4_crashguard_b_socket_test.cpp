// Actual ordinary Winsock receive branch with fixed synthetic loopback data.
// No game process, DLL loading, native address execution or Stage installation.
#include "hooks.h"
#include "qqt4_crashguard_b_fixtures.h"
#include <array>
#include <functional>
#include <iostream>
#include <stdexcept>
#include <string>

using Bytes = std::vector<unsigned char>;
using QqtUDPRecovery::Hooks;
namespace {
unsigned passed = 0, failed = 0;
void Check(bool value, const char* text) {
    if (!value) throw std::runtime_error(text);
}
Bytes Decode(const char* hex) {
    const std::string text(hex);
    Check(text.size() % 2 == 0, "odd fixture hex");
    Bytes data;
    for (size_t at = 0; at < text.size(); at += 2)
        data.push_back(static_cast<unsigned char>(std::stoul(text.substr(at, 2), nullptr, 16)));
    return data;
}
class Pair {
  public:
    SOCKET sender = INVALID_SOCKET, receiver = INVALID_SOCKET;
    sockaddr_in source{}, destination{};
    static SOCKET Make(sockaddr_in& address) {
        address.sin_family = AF_INET;
        address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        SOCKET socket = ::socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
        Check(socket != INVALID_SOCKET, "socket");
        if (::bind(socket, reinterpret_cast<const sockaddr*>(&address), sizeof(address)) != 0) {
            ::closesocket(socket);
            throw std::runtime_error("loopback bind");
        }
        int size = sizeof(address);
        Check(::getsockname(socket, reinterpret_cast<sockaddr*>(&address), &size) == 0, "getsockname");
        u_long nonblocking = 1;
        Check(::ioctlsocket(socket, FIONBIO, &nonblocking) == 0, "nonblocking socket");
        return socket;
    }
    Pair() {
        sender = Make(source);
        try { receiver = Make(destination); }
        catch (...) { ::closesocket(sender); throw; }
    }
    ~Pair() {
        if (receiver != INVALID_SOCKET) Hooks::Close(receiver);
        if (sender != INVALID_SOCKET) ::closesocket(sender);
    }
    void Send(const Bytes& data) {
        Check(::sendto(sender, reinterpret_cast<const char*>(data.data()), static_cast<int>(data.size()), 0,
                       reinterpret_cast<const sockaddr*>(&destination), sizeof(destination)) == static_cast<int>(data.size()),
              "bounded loopback send");
    }
    void Ready() {
        fd_set read{}; FD_ZERO(&read); FD_SET(receiver, &read);
        timeval limit{1, 0};
        Check(::select(0, &read, nullptr, nullptr, &limit) == 1, "loopback readiness");
    }
    int Receive(std::array<char, 512>& buffer, int flags = 0, bool connected = false) {
        return connected ? Hooks::ReceiveConnected(receiver, buffer.data(), static_cast<int>(buffer.size()), flags) :
            Hooks::Receive(receiver, buffer.data(), static_cast<int>(buffer.size()), flags, nullptr, nullptr);
    }
};
bool Exact(const std::array<char, 512>& buffer, int received, const Bytes& wanted) {
    return received == static_cast<int>(wanted.size()) && std::memcmp(buffer.data(), wanted.data(), wanted.size()) == 0;
}
void Run(const char* id, const std::function<void()>& test) {
    try {
        test(); ++passed;
        std::cout << "{\"case_id\":\"" << id << "\",\"passed\":true}\n";
    } catch (const std::exception& error) {
        ++failed;
        std::cout << "{\"case_id\":\"" << id << "\",\"passed\":false,\"error\":\"" << error.what() << "\"}\n";
    }
}
} // namespace

int main() {
    WSADATA startup{};
    if (WSAStartup(MAKEWORD(2, 2), &startup) != 0) return 2;
    const auto good = Decode(Qqt4CrashguardBFixtures::Cases[4].hex);
    const auto bad = Decode(Qqt4CrashguardBFixtures::Cases[0].hex);
    for (const auto& fixture : Qqt4CrashguardBFixtures::Cases) {
        Run(fixture.id, [&] {
            Pair pair;
            const auto data = Decode(fixture.hex);
            pair.Send(data); pair.Send(good); pair.Ready();
            std::array<char, 512> buffer{};
            const int received = pair.Receive(buffer);
            Check(Exact(buffer, received, fixture.reject ? good : data), "successful delivery contains rejected input or changed legal bytes");
            if (!fixture.reject) Check(Exact(buffer, pair.Receive(buffer), good), "following legal frame missing");
            Check(pair.Receive(buffer) == SOCKET_ERROR && WSAGetLastError() == WSAEWOULDBLOCK, "queue not drained");
        });
    }
    Run("B-SOCKET-011-rejected-peek-and-next-read", [&] {
        Pair pair; pair.Send(bad); pair.Send(good); pair.Ready();
        std::array<char, 512> buffer{}; buffer.fill(static_cast<char>(0x55));
        const auto before = buffer;
        for (unsigned i = 0; i < 2; ++i) {
            Check(pair.Receive(buffer, MSG_PEEK) == SOCKET_ERROR && WSAGetLastError() == WSAEWOULDBLOCK, "rejected peek reports successful delivery");
            Check(buffer == before, "staging-buffer rejection committed bytes");
        }
        Check(Exact(buffer, pair.Receive(buffer), good), "peek consumed or blocked subsequent normal read");
    });
    Run("B-SOCKET-012-eight-attempt-bound-and-recovery", [&] {
        Pair pair;
        for (unsigned i = 0; i < 9; ++i) pair.Send(bad);
        pair.Send(good); pair.Ready();
        std::array<char, 512> buffer{};
        Check(pair.Receive(buffer) == SOCKET_ERROR && WSAGetLastError() == WSAEWOULDBLOCK, "rejection bypasses shared eight-attempt bound");
        Check(Exact(buffer, pair.Receive(buffer), good), "bounded loop failed to resume legal data");
    });
    Run("B-SOCKET-013-connected-udp-receive", [&] {
        Pair pair;
        Check(::connect(pair.receiver, reinterpret_cast<const sockaddr*>(&pair.source), sizeof(pair.source)) == 0, "connect loopback UDP");
        pair.Send(bad); pair.Send(good); pair.Ready();
        std::array<char, 512> buffer{};
        Check(Exact(buffer, pair.Receive(buffer, 0, true), good), "connected recv bypassed ordinary preflight");
    });
    Run("B-SOCKET-014-legal-ack-peek-and-retry", [&] {
        const auto ack = Decode(Qqt4CrashguardBFixtures::Cases[6].hex);
        Pair pair; pair.Send(ack); pair.Send(ack); pair.Ready();
        std::array<char, 512> buffer{};
        for (unsigned i = 0; i < 2; ++i)
            Check(Exact(buffer, pair.Receive(buffer, MSG_PEEK), ack), "legal ACK peek changed");
        for (unsigned i = 0; i < 2; ++i)
            Check(Exact(buffer, pair.Receive(buffer), ack), "legal identical retry lost");
    });
    Run("B-SOCKET-015-legal-small-buffer-contract", [&] {
        Pair pair; pair.Send(good); pair.Send(good); pair.Ready();
        std::array<char, 8> buffer{};
        sockaddr_in from{}; int size = sizeof(from);
        Check(Hooks::Receive(pair.receiver, buffer.data(), static_cast<int>(buffer.size()), 0,
              reinterpret_cast<sockaddr*>(&from), &size) == SOCKET_ERROR && WSAGetLastError() == WSAEMSGSIZE,
              "small legal buffer lost Winsock truncation error");
        Check(std::memcmp(buffer.data(), good.data(), buffer.size()) == 0, "small legal prefix changed");
        Check(QqtUDPRecovery::SameAddress(from, pair.source), "source address changed");
        std::array<char, 512> next{};
        Check(Exact(next, pair.Receive(next), good), "truncation damaged next frame");
    });
    Check(WSACleanup() == 0, "WSACleanup");
    std::cout << "{\"summary\":true,\"scope\":\"actual ordinary Winsock loopback Receive; no QQTPPP or game process\",\"passed\":"
              << passed << ",\"failed\":" << failed << ",\"skip\":0}\n";
    return failed ? 1 : 0;
}
