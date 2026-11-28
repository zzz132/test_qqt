// Ordinary Winsock loopback and adapter state only. No game DLLs, process
// memory, native addresses, IAT installation or protected gameplay provider.
#define QQT_UDP_RECOVERY_TEST
#include "hooks.h"
#include <functional>
#include <iostream>
#include <stdexcept>
#include <string>

using QqtUDPRecovery::Hooks;
using Bytes = std::vector<unsigned char>;
static std::array<unsigned char,32> probeKey{};
static void Check(bool ok, const char* why) { if (!ok) throw std::runtime_error(why); }
struct Pair {
    SOCKET server = INVALID_SOCKET, client = INVALID_SOCKET;
    sockaddr_in relay{}, local{};
    static SOCKET Bound(sockaddr_in& address) {
        address.sin_family = AF_INET; address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        const SOCKET result = ::socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
        Check(result != INVALID_SOCKET, "socket");
        Check(::bind(result, reinterpret_cast<sockaddr*>(&address), sizeof(address)) == 0, "bind");
        int size = sizeof(address);
        Check(::getsockname(result, reinterpret_cast<sockaddr*>(&address), &size) == 0, "getsockname");
        u_long nonblocking = 1;
        Check(::ioctlsocket(result, FIONBIO, &nonblocking) == 0, "nonblocking");
        return result;
    }
    Pair() { server = Bound(relay); client = Bound(local); }
    ~Pair() { if (client != INVALID_SOCKET) Hooks::MfcClose(client); if (server != INVALID_SOCKET) ::closesocket(server); }
    void Ready(SOCKET socket) {
        fd_set set{}; FD_ZERO(&set); FD_SET(socket, &set); timeval timeout{1, 0};
        Check(::select(0, &set, nullptr, nullptr, &timeout) == 1, "readiness");
    }
    Bytes Read(sockaddr_in* source = nullptr) {
        Ready(server); char buffer[1024]{};
        sockaddr_in from{}; int size = sizeof(from);
        const int n = ::recvfrom(server, buffer, sizeof(buffer), 0, reinterpret_cast<sockaddr*>(&from), &size);
        Check(n >= 0, "receive loopback");
        if (source) { Check(size == sizeof(from), "source address length"); *source = from; }
        return Bytes(buffer, buffer+n);
    }
    void Empty() {
        char byte{};
        Check(::recvfrom(server, &byte, 1, 0, nullptr, nullptr) == SOCKET_ERROR &&
              WSAGetLastError() == WSAEWOULDBLOCK, "unexpected extra control/datagram");
    }
    void ToClient(const Bytes& bytes) {
        Check(::sendto(server, reinterpret_cast<const char*>(bytes.data()), static_cast<int>(bytes.size()), 0,
              reinterpret_cast<const sockaddr*>(&local), sizeof(local)) == static_cast<int>(bytes.size()), "send to client");
    }
};
static Bytes Presence() {
    Bytes value(24); QqtUDPRecovery::Put(value.data(), value.size(), 2);
    QqtUDPRecovery::Put(value.data()+7, 2, 2); QqtUDPRecovery::Put(value.data()+9, 12345, 4);
    QqtUDPRecovery::Put(value.data()+13, 1, 2); return value;
}
static void Mode(const wchar_t* value) {
    static unsigned epoch = 0; ++epoch;
    Check(SetEnvironmentVariableW(L"QQT_MFC_SEND_OBSERVE", value) != FALSE, "test child environment");
    Check(SetEnvironmentVariableW(L"QQT_RECEIVE_PREFLIGHT", L"0") != FALSE, "B preflight flag");
    Check(SetEnvironmentVariableW(L"QQT_RELAY_COMPRESSION", L"0") != FALSE, "fixture stage has no native provider");
    Check(SetEnvironmentVariableW(L"QQT_PEER_DIRECT_PROBE", L"0") != FALSE, "DIRECT off");
    Hooks::Instance().TestConfigureMfcSendObservation();
    QqtAdventureSecurity::SessionMaterial material{};
    material.magic = 0x31415351; material.uin = 12345;
    material.identity[0] = static_cast<unsigned char>(epoch);
    material.key[0] = static_cast<unsigned char>(epoch+32);
    std::memcpy(probeKey.data(), material.key, probeKey.size());
    Check(Hooks::Instance().SetSession(material), "ordinary transport session");
}
static int Send(Pair& pair, const Bytes& bytes, bool old = false) {
    const auto function = old ? &Hooks::Send : &Hooks::MfcSend;
    return function(pair.client, reinterpret_cast<const char*>(bytes.data()), static_cast<int>(bytes.size()), 0,
                    reinterpret_cast<const sockaddr*>(&pair.relay), sizeof(pair.relay));
}
static void WithProbe(Pair& pair, const Bytes& native) {
    unsigned nativeCount = 0, probeCount = 0;
    for (unsigned frame = 0; frame < 2; ++frame) {
        sockaddr_in from{}; const auto bytes = pair.Read(&from);
        Check(QqtUDPRendezvous::SameAddress(from, pair.local), "native/control source address changed");
        if (bytes == native) ++nativeCount;
        else {
            Check(bytes.size() == QqtUDPRecovery::Size && !std::memcmp(bytes.data(), "QUR1", 4) && bytes[4] == 1,
                  "expected authenticated recovery probe");
            QqtUDPRecovery::Packet probe{}; std::memcpy(probe.data(), bytes.data(), probe.size());
            Check(QqtUDPRecovery::Verify(probe, probeKey), "recovery probe authentication changed"); ++probeCount;
        }
    }
    Check(nativeCount == 1 && probeCount == 1, "expected exactly one unchanged native frame and one probe");
    pair.Empty();
}
static int WSAAPI RefuseClose(SOCKET) { WSASetLastError(WSAEINPROGRESS); return SOCKET_ERROR; }
int main() {
    WSADATA wsa{}; Check(::WSAStartup(MAKEWORD(2, 2), &wsa) == 0, "WSAStartup");
    unsigned passed = 0, failed = 0;
    const auto run = [&](const char* name, const std::function<void()>& test) {
        try { test(); ++passed; std::cout << "PASS " << name << '\n'; }
        catch (const std::exception& e) { ++failed; std::cout << "FAIL " << name << ": " << e.what() << '\n'; }
    };
    run("default-one-and-unknown-preserve-MFC-observation", [] {
        for (auto value : {static_cast<const wchar_t*>(nullptr), L"1", L"00", L"false", L"", L"disabled"}) {
            Mode(value); Pair pair; const auto native = Presence();
            Check(Send(pair, native) == static_cast<int>(native.size()), "MFC sendto"); WithProbe(pair, native);
        }
    });
    run("C-sendto-native-bytes-without-new-observation", [] {
        Mode(L"0"); Pair pair; const auto native = Presence();
        Check(Send(pair, native) == static_cast<int>(native.size()), "C sendto");
        Check(pair.Read() == native, "C altered native datagram"); pair.Empty();
        QqtUDPRecovery::Packet probe{}; sockaddr_in target{};
        Check(!Hooks::Instance().adapter.Poll(pair.client, GetTickCount64()+4000, probe, target), "C adopted socket");
    });
    run("C-connected-UDP-native-bytes", [] {
        Mode(L"0"); Pair pair; const auto native = Presence();
        Check(::connect(pair.client, reinterpret_cast<const sockaddr*>(&pair.relay), sizeof(pair.relay)) == 0, "connect UDP");
        Check(Hooks::MfcSendConnected(pair.client, reinterpret_cast<const char*>(native.data()), static_cast<int>(native.size()), 0) == static_cast<int>(native.size()), "C UDP send");
        Check(pair.Read() == native, "connected bytes changed"); pair.Empty();
    });
    run("C-old-import-observation-still-active", [] {
        Mode(L"0"); Pair pair; const auto native = Presence();
        Check(Send(pair, native, true) == static_cast<int>(native.size()), "old import sendto"); WithProbe(pair, native);
    });
    run("C-MFC-control-consumption-and-ordinary-peek", [] {
        Mode(L"0"); Pair pair; const Bytes native{'o','r','d','i','n','a','r','y'};
        pair.ToClient(Bytes{'Q','U','R','1'}); pair.ToClient(native); pair.Ready(pair.client);
        char buffer[256]{};
        Check(Hooks::MfcReceive(pair.client, buffer, sizeof(buffer), 0, nullptr, nullptr) == static_cast<int>(native.size()) &&
              !std::memcmp(buffer, native.data(), native.size()), "private control leaked or native bytes changed");
        pair.ToClient(native); pair.Ready(pair.client);
        for (int flag : {MSG_PEEK, 0})
            Check(Hooks::MfcReceive(pair.client, buffer, sizeof(buffer), flag, nullptr, nullptr) == static_cast<int>(native.size()) &&
                  !std::memcmp(buffer, native.data(), native.size()), "ordinary peek consumed/changed bytes");
    });
    run("C-successful-MFC-close-clears-old-import-context", [] {
        Mode(L"0"); Pair pair; const auto native = Presence();
        Check(Send(pair, native, true) == static_cast<int>(native.size()), "old send"); WithProbe(pair, native);
        QqtUDPRecovery::Packet probe{}; sockaddr_in target{};
        Check(Hooks::Instance().adapter.Poll(pair.client, GetTickCount64()+4000, probe, target), "missing old context");
        const SOCKET closed = pair.client; Check(Hooks::MfcClose(closed) == 0, "MFC close"); pair.client = INVALID_SOCKET;
        Check(!Hooks::Instance().adapter.Poll(closed, GetTickCount64()+8000, probe, target), "closed context retained");
    });
    run("C-failed-close-keeps-valid-old-context", [] {
        Mode(L"0"); Pair pair; const auto native = Presence();
        Check(Send(pair, native, true) == static_cast<int>(native.size()), "old send"); WithProbe(pair, native);
        Check(Hooks::CloseUsing(pair.client, &RefuseClose) == SOCKET_ERROR && WSAGetLastError() == WSAEINPROGRESS, "failed close result changed");
        QqtUDPRecovery::Packet probe{}; sockaddr_in target{};
        Check(Hooks::Instance().adapter.Poll(pair.client, GetTickCount64()+4000, probe, target), "failed close cleared state");
    });
    run("C-invalid-socket-result-and-error-preserved", [] {
        Mode(L"0"); char byte = 'x'; sockaddr_in destination{}; destination.sin_family = AF_INET;
        const auto& api = QqtUDPRecovery::MfcSocketAPI::Get();
        const int expected = api.sendTo(INVALID_SOCKET, &byte, 1, 0, reinterpret_cast<sockaddr*>(&destination), sizeof(destination));
        const int error = WSAGetLastError();
        Check(Hooks::MfcSend(INVALID_SOCKET, &byte, 1, 0, reinterpret_cast<sockaddr*>(&destination), sizeof(destination)) == expected && WSAGetLastError() == error, "sendto error changed");
        const int connected = api.send(INVALID_SOCKET, &byte, 1, 0); const int connectedError = WSAGetLastError();
        Check(Hooks::MfcSendConnected(INVALID_SOCKET, &byte, 1, 0) == connected && WSAGetLastError() == connectedError, "send error changed");
    });
    Mode(nullptr); Check(::WSACleanup() == 0, "WSACleanup");
    std::cout << "SUMMARY passed=" << passed << " failed=" << failed << " skip=0\n";
    return failed ? 1 : 0;
}
