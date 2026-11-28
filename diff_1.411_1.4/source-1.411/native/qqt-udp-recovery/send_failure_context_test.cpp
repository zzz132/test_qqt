// Self-owned IPv4 loopback only. Synthetic transport credentials; DIRECT and
// compression disabled. No Install, game DLL, Stage setter, provider or handler.
#define QQT_UDP_RECOVERY_TEST
#include "hooks.h"
#include <array>
#include <cstdio>
#include <stdexcept>
#include <string>
#include <vector>
using QqtUDPRecovery::Hooks;
using Bytes = std::vector<unsigned char>;
static unsigned passed = 0, failed = 0, fixtureFailed = 0, epoch = 0;
static QqtAdventureSecurity::SessionMaterial material{};
static void Require(bool ok, const char* text) { if (!ok) throw std::runtime_error(text); }
static void Assert(bool ok, const std::string& text) {
    std::printf("%s %s\n", ok ? "PASS" : "BUSINESS_FAIL", text.c_str());
    if (ok) ++passed; else ++failed;
}
static void Session() {
    ++epoch;
    Require(SetEnvironmentVariableW(L"QQT_MFC_SEND_OBSERVE", L"1") != FALSE, "MFC observe enabled");
    Require(SetEnvironmentVariableW(L"QQT_RELAY_COMPRESSION", L"0") != FALSE, "compression off");
    Require(SetEnvironmentVariableW(L"QQT_PEER_DIRECT_PROBE", L"0") != FALSE, "DIRECT off");
    Require(SetEnvironmentVariableW(L"QQT_SOCKET_OBSERVE", L"0") != FALSE, "optional observation off");
    Hooks::Instance().TestConfigureMfcSendObservation();
    material = {}; material.magic = 0x31415351; material.uin = 12345;
    material.identity[0] = static_cast<unsigned char>(epoch); material.key[0] = static_cast<unsigned char>(epoch + 64);
    Require(Hooks::Instance().SetSession(material), "synthetic ordinary transport session");
    Require(!Hooks::Instance().compression.Enabled() && !Hooks::Instance().directProbe.Enabled(), "ordinary disabled controls");
}
static Bytes Packet(unsigned type = 1, size_t size = 24) {
    Bytes bytes(size); QqtUDPRecovery::Put(bytes.data(), size, 2);
    QqtUDPRecovery::Put(bytes.data() + 7, 1, 2); QqtUDPRecovery::Put(bytes.data() + 9, 12345, 4);
    QqtUDPRecovery::Put(bytes.data() + 13, type, 2); bytes[17] = 6;
    return bytes;
}
static Bytes RoomPacket() {
    auto bytes = Packet(3, 30); bytes[17] = 12;
    QqtUDPRecovery::Put(bytes.data() + 18, 2, 2); QqtUDPRecovery::Put(bytes.data() + 20, 54321, 4);
    QqtUDPRecovery::Put(bytes.data() + 24, 0x7f000001, 4); QqtUDPRecovery::Put(bytes.data() + 28, 19000, 2);
    uint32_t sum = 0;
    for (size_t n = 0; n < bytes.size(); n += 2) sum += uint32_t(bytes[n]) | uint32_t(bytes[n + 1]) << 8;
    sum = (sum & 65535) + (sum >> 16); sum = (sum & 65535) + (sum >> 16);
    QqtUDPRecovery::Put(bytes.data() + 15, static_cast<uint16_t>(~sum), 2);
    return bytes;
}
static int Send(bool legacy, bool wrapped, bool connected, SOCKET socket, const Bytes& data,
                int flags, const sockaddr_in& to) {
    const char* bytes = reinterpret_cast<const char*>(data.data()); const int size = static_cast<int>(data.size());
    if (connected) {
        auto native = legacy ? QqtUDPRecovery::MfcSocketAPI::Get().send : &::send;
        auto hook = legacy ? &Hooks::MfcSendConnected : &Hooks::SendConnected;
        return (wrapped ? hook : native)(socket, bytes, size, flags);
    }
    auto native = legacy ? QqtUDPRecovery::MfcSocketAPI::Get().sendTo : &::sendto;
    auto hook = legacy ? &Hooks::MfcSend : &Hooks::Send;
    return (wrapped ? hook : native)(socket, bytes, size, flags, reinterpret_cast<const sockaddr*>(&to), sizeof(to));
}
struct Datagram { Bytes bytes; uint16_t sourcePort = 0; };
struct Pair {
    SOCKET relay = INVALID_SOCKET, a = INVALID_SOCKET, b = INVALID_SOCKET;
    sockaddr_in to{}, aAddress{}, bAddress{};
    uint64_t pollTime = GetTickCount64() + 3101;
    QqtUDPRecovery::Packet primeProbe{};
    static SOCKET Bound(sockaddr_in& address) {
        SOCKET socket = ::socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
        Require(socket != INVALID_SOCKET, "own UDP socket");
        address.sin_family = AF_INET; address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        Require(::bind(socket, reinterpret_cast<sockaddr*>(&address), sizeof(address)) == 0, "own loopback bind");
        int size = sizeof(address);
        Require(::getsockname(socket, reinterpret_cast<sockaddr*>(&address), &size) == 0, "own UDP port");
        u_long nonblocking = 1; Require(::ioctlsocket(socket, FIONBIO, &nonblocking) == 0, "nonblocking UDP");
        return socket;
    }
    Pair() { relay = Bound(to); a = Bound(aAddress); b = Bound(bAddress); }
    ~Pair() {
        if (a != INVALID_SOCKET) Hooks::Close(a);
        if (b != INVALID_SOCKET) Hooks::Close(b);
        if (relay != INVALID_SOCKET) ::closesocket(relay);
    }
    void Connect(SOCKET socket) { Require(::connect(socket, reinterpret_cast<sockaddr*>(&to), sizeof(to)) == 0, "own UDP connect"); }
    std::vector<Datagram> Drain() {
        std::vector<Datagram> result;
        for (unsigned n = 0; n < 16; ++n) {
            fd_set readable; FD_ZERO(&readable); FD_SET(relay, &readable); timeval wait{0, 20000};
            int ready = ::select(0, &readable, nullptr, nullptr, &wait);
            Require(ready >= 0, "loopback select"); if (!ready) return result;
            std::array<unsigned char, 65536> bytes{}; sockaddr_in from{}; int fromSize = sizeof(from);
            int count = ::recvfrom(relay, reinterpret_cast<char*>(bytes.data()), static_cast<int>(bytes.size()), 0,
                                   reinterpret_cast<sockaddr*>(&from), &fromSize);
            Require(count >= 0 && from.sin_family == AF_INET && from.sin_addr.s_addr == htonl(INADDR_LOOPBACK), "loopback-only receive");
            result.push_back({Bytes(bytes.data(), bytes.data() + count), from.sin_port});
        }
        throw std::runtime_error("unexpected unbounded relay datagrams");
    }
    bool Poll(SOCKET socket, QqtUDPRecovery::Packet* captured = nullptr) {
        QqtUDPRecovery::Packet probe{}; sockaddr_in destination{};
        const bool result = Hooks::Instance().adapter.Poll(socket, pollTime, probe, destination);
        if (captured) *captured = probe;
        return result;
    }
    void Advance() { pollTime += 3101; }
};
static unsigned Count(const std::vector<Datagram>& packets, uint16_t source, const char* magic) {
    unsigned count = 0;
    for (const auto& packet : packets) if (packet.sourcePort == source && packet.bytes.size() >= 4 &&
        !std::memcmp(packet.bytes.data(), magic, 4)) ++count;
    return count;
}
static unsigned NativeCount(const std::vector<Datagram>& packets, uint16_t source, const Bytes& expected) {
    unsigned count = 0; for (const auto& packet : packets) if (packet.sourcePort == source && packet.bytes == expected) ++count;
    return count;
}
static void Prime(Pair& pair, bool legacy, bool connected) {
    if (connected) pair.Connect(pair.a);
    const auto bytes = Packet();
    Require(Send(legacy, true, connected, pair.a, bytes, 0, pair.to) == 24, "healthy A prime native send");
    const auto packets = pair.Drain();
    Require(packets.size() == 2 && Count(packets, pair.aAddress.sin_port, "QUR1") == 1 &&
            NativeCount(packets, pair.aAddress.sin_port, bytes) == 1, "healthy A receives exact native and QUR, either order");
    for (const auto& packet : packets) if (packet.bytes.size() == pair.primeProbe.size() &&
        !std::memcmp(packet.bytes.data(), "QUR1", 4)) std::memcpy(pair.primeProbe.data(), packet.bytes.data(), packet.bytes.size());
    std::printf("PRIME first=%s source_A=%u source_B=%u\n",
        !std::memcmp(packets[0].bytes.data(), "QUR1", 4) ? "QUR" : "native", ntohs(pair.aAddress.sin_port), ntohs(pair.bAddress.sin_port));
}
static void Failure(bool legacy, bool connected, unsigned kind) {
    Session(); Pair pair; Prime(pair, legacy, connected);
    if (connected) pair.Connect(pair.b);
    auto destination = pair.to; if (kind == 1) destination.sin_port = 0;
    const auto bytes = kind == 2 ? Packet(2, 65508) : Packet();
    const int flags = kind == 0 ? MSG_OOB : 0;
    WSASetLastError(19999);
    const int expected = Send(legacy, false, connected, pair.b, bytes, flags, destination);
    const int expectedError = WSAGetLastError();
    std::printf("RAW live_udp kind=%u legacy=%u connected=%u result=%d error=%d\n", kind, unsigned(legacy), unsigned(connected), expected, expectedError);
    // A real OS failure is a prerequisite; fake callbacks cannot produce red.
    Require(expected == SOCKET_ERROR && expectedError != 0, "raw living UDP must really fail");
    if (kind == 2) Require(expectedError == WSAEMSGSIZE, "raw oversized IPv4 datagram must be WSAEMSGSIZE");
    Require(pair.Drain().empty(), "raw failed datagram must not reach relay");
    WSASetLastError(19999);
    const int observed = Send(legacy, true, connected, pair.b, bytes, flags, destination);
    const int observedError = WSAGetLastError();
    const auto packets = pair.Drain();
    QqtUDPRecovery::Packet retained{};
    const bool a = pair.Poll(pair.a, &retained), b = pair.Poll(pair.b);
    const unsigned fromB = Count(packets, pair.bAddress.sin_port, "QUR1");
    int type = 0, size = sizeof(type);
    const bool alive = ::getsockopt(pair.b, SOL_SOCKET, SO_TYPE, reinterpret_cast<char*>(&type), &size) == 0 && type == SOCK_DGRAM;
    const std::string name = std::string(legacy ? "WSOCK32 " : "WS2 ") + (connected ? "send " : "sendto ") +
        (kind == 0 ? "MSG_OOB" : kind == 1 ? "loopback-port-zero" : "65508-byte-Type2");
    std::printf("OBS %s raw=%d/%d wrapped=%d/%d A_poll=%u B_poll=%u B_QUR=%u relay_packets=%zu B_alive=%u\n",
        name.c_str(), expected, expectedError, observed, observedError, unsigned(a), unsigned(b), fromB, packets.size(), unsigned(alive));
    Assert(observed == expected && observedError == expectedError, name + " preserves actual native return/error");
    Assert(a && !b, name + " failed live B cannot replace healthy A context");
    Assert(fromB == 0 && packets.empty(), name + " failed live B emits no control traffic");
    Assert(alive, name + " failure socket remains a living UDP socket");
    Assert(a && retained == pair.primeProbe, name + " failure leaves healthy A counter/transport/retry flight identical");
}
static void RawPortZero(bool legacy) {
    Session(); Pair pair;
    auto destination = pair.to; destination.sin_port = 0;
    WSASetLastError(19999);
    const int result = Send(legacy, false, false, pair.b, Packet(), 0, destination);
    const int error = WSAGetLastError();
    std::printf("RAW_ONLY port_zero legacy=%u result=%d error=%d excluded_from_failure_assertions=1\n", unsigned(legacy), result, error);
    Require(pair.Drain().empty(), "port zero cannot deliver to our distinct relay port");
}
static QqtUDPRecovery::Packet ReceiveControl(SOCKET socket, const sockaddr_in& expectedSource) {
    fd_set readable; FD_ZERO(&readable); FD_SET(socket, &readable); timeval timeout{1, 0};
    Require(::select(0, &readable, nullptr, nullptr, &timeout) == 1, "own QUR handshake readability");
    QqtUDPRecovery::Packet packet{}; sockaddr_in source{}; int sourceSize = sizeof(source);
    int size = ::recvfrom(socket, reinterpret_cast<char*>(packet.data()), static_cast<int>(packet.size()), 0,
        reinterpret_cast<sockaddr*>(&source), &sourceSize);
    Require(size == static_cast<int>(packet.size()) && QqtUDPRecovery::SameAddress(source, expectedSource), "exact own QUR peer/source");
    return packet;
}
static void Handshake(bool legacy) {
    Session(); Pair pair;
    const auto native = Packet();
    Require(Send(legacy, true, false, pair.a, native, 0, pair.to) == 24, "native registration send");
    const auto packets = pair.Drain();
    unsigned nativeIndex = 99, controlIndex = 99;
    QqtUDPRecovery::Packet probe{};
    for (unsigned n = 0; n < packets.size(); ++n) {
        if (packets[n].bytes == native) nativeIndex = n;
        if (packets[n].bytes.size() == probe.size() && !std::memcmp(packets[n].bytes.data(), "QUR1", 4)) {
            controlIndex = n; std::memcpy(probe.data(), packets[n].bytes.data(), probe.size());
        }
    }
    const std::string label = legacy ? "WSOCK32 QUR handshake" : "WS2 QUR handshake";
    Assert(packets.size() == 2 && nativeIndex < 2 && controlIndex < 2 && nativeIndex != controlIndex,
           label + " native datagram remains complete and distinct from QUR");
    Require(nativeIndex < 2 && controlIndex < 2, "handshake requires actual native+QUR frames");
    std::array<unsigned char, 32> key{}; std::memcpy(key.data(), material.key, key.size());
    Require(QqtUDPRecovery::Verify(probe, key), "signed synthetic actual QUR probe");
    auto challenge = probe; challenge[4] = 2;
    for (unsigned n = 35; n < 51; ++n) challenge[n] = static_cast<unsigned char>(n + 27);
    Require(QqtUDPRecovery::Sign(challenge, key), "ordinary challenge HMAC");
    Require(::sendto(pair.relay, reinterpret_cast<const char*>(challenge.data()), static_cast<int>(challenge.size()), 0,
        reinterpret_cast<const sockaddr*>(&pair.aAddress), sizeof(pair.aAddress)) == static_cast<int>(challenge.size()), "relay challenge");
    const auto received = ReceiveControl(pair.a, pair.to);
    QqtUDPRecovery::Packet confirmation{};
    Require(Hooks::Instance().adapter.Confirm(pair.a, received, pair.to, GetTickCount64(), confirmation), "ordinary adapter confirms actual challenge");
    Require(::sendto(pair.a, reinterpret_cast<const char*>(confirmation.data()), static_cast<int>(confirmation.size()), 0,
        reinterpret_cast<const sockaddr*>(&pair.to), sizeof(pair.to)) == static_cast<int>(confirmation.size()), "native-socket confirmation");
    const auto confirmed = ReceiveControl(pair.relay, pair.aAddress);
    Require(confirmed[4] == 3 && QqtUDPRecovery::Verify(confirmed, key), "relay verifies actual confirmation");
    auto ack = confirmed; ack[4] = 4; Require(QqtUDPRecovery::Sign(ack, key), "ordinary ACK HMAC");
    Require(::sendto(pair.relay, reinterpret_cast<const char*>(ack.data()), static_cast<int>(ack.size()), 0,
        reinterpret_cast<const sockaddr*>(&pair.aAddress), sizeof(pair.aAddress)) == static_cast<int>(ack.size()), "relay ACK");
    const auto delivered = ReceiveControl(pair.a, pair.to);
    const bool accepted = Hooks::Instance().adapter.Acknowledge(pair.a, delivered, pair.to, GetTickCount64());
    std::printf("ORDER native_index=%u QUR_index=%u four_way_ack=%u\n", nativeIndex, controlIndex, unsigned(accepted));
    Assert(accepted, label + " authenticates even when native registration precedes QUR");
}
static void Handoff(bool legacy, bool connected) {
    Session(); Pair pair; Prime(pair, legacy, connected); if (connected) pair.Connect(pair.b);
    const auto bytes = Packet();
    Require(Send(legacy, true, connected, pair.b, bytes, 0, pair.to) == 24, "successful B native handoff");
    auto packets = pair.Drain();
    const std::string name = std::string(legacy ? "WSOCK32 " : "WS2 ") + (connected ? "send" : "sendto");
    Assert(packets.size() == 2 && Count(packets, pair.bAddress.sin_port, "QUR1") == 1 &&
        NativeCount(packets, pair.bAddress.sin_port, bytes) == 1 && !pair.Poll(pair.a) && pair.Poll(pair.b),
        name + " successful new socket hands off with unchanged datagram and one QUR");
    for (unsigned type : {1u, 2u}) {
        const auto old = Packet(type);
        Require(Send(legacy, true, connected, pair.a, old, 0, pair.to) == 24, "old known socket native send");
        packets = pair.Drain(); pair.Advance();
        Assert(packets.size() == 1 && NativeCount(packets, pair.aAddress.sin_port, old) == 1 &&
            !pair.Poll(pair.a) && pair.Poll(pair.b), name + " old known socket cannot steal handoff, native still sent");
    }
}
static void Type3Bootstrap(bool legacy) {
    Session(); Pair pair;
    const auto room = RoomPacket();
    Require(Send(legacy, true, false, pair.a, room, 0, pair.to) == 30, "Type3 native send");
    auto packets = pair.Drain();
    const std::string name = legacy ? "WSOCK32 Type3" : "WS2 Type3";
    Assert(packets.size() == 2 && Count(packets, pair.aAddress.sin_port, "QRV1") == 1 &&
        NativeCount(packets, pair.aAddress.sin_port, room) == 1 && !pair.Poll(pair.a),
        name + " learns relay without making rendezvous socket gameplay owner");
    const auto data = Packet(2);
    Require(Send(legacy, true, false, pair.b, data, 0, pair.to) == 24, "Type2 following Type3 send");
    packets = pair.Drain();
    Assert(packets.size() == 2 && Count(packets, pair.bAddress.sin_port, "QUR1") == 1 &&
        NativeCount(packets, pair.bAddress.sin_port, data) == 1 && pair.Poll(pair.b) && !pair.Poll(pair.a),
        name + " first Type2 bootstraps the actual new gameplay socket");
}
template<class Function> static void Run(const char* label, Function function) {
    try { function(); } catch (const std::exception& error) { ++fixtureFailed; std::printf("FIXTURE_FAIL %s: %s\n", label, error.what()); }
}
int main() {
    WSADATA data{}; Require(WSAStartup(MAKEWORD(2, 2), &data) == 0, "WSAStartup");
    for (bool legacy : {false, true}) {
        for (unsigned kind : {0u, 2u}) Run("live-sendto-failure", [&] { Failure(legacy, false, kind); });
        for (unsigned kind : {0u, 2u}) Run("live-send-failure", [&] { Failure(legacy, true, kind); });
        for (bool connected : {false, true}) Run("normal-handoff", [&] { Handoff(legacy, connected); });
        Run("Type3-bootstrap", [&] { Type3Bootstrap(legacy); });
        Run("real-QUR-handshake", [&] { Handshake(legacy); });
        Run("raw-port-zero-fact", [&] { RawPortZero(legacy); });
    }
    WSACleanup();
    std::printf("RESULT: pass=%u business_fail=%u fixture_fail=%u skip=0\n", passed, failed, fixtureFailed);
    return fixtureFailed ? 2 : failed ? 1 : 0;
}
