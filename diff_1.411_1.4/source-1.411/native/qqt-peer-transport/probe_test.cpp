#include "../qqt-udp-recovery/hooks.h"
#include <cassert>
#include <iostream>
#include <string>

using namespace QqtPeerTransport;
static Bytes Hex(const std::string& text) {
    assert(text.size()%2 == 0);
    Bytes output;
    for (size_t i = 0; i < text.size(); i += 2) output.push_back(static_cast<unsigned char>(std::stoul(text.substr(i, 2), nullptr, 16)));
    return output;
}
static Bytes Input() { std::string text; assert(std::getline(std::cin, text)); return Hex(text); }
static sockaddr_in Address(unsigned short port) {
    sockaddr_in out{}; out.sin_family = AF_INET; out.sin_port = htons(port); out.sin_addr.s_addr = htonl(0x7f000001); return out;
}
static std::array<unsigned char, 24> Presence() {
    std::array<unsigned char, 24> native{};
    QqtUDPRecovery::Put(native.data(), native.size(), 2);
    QqtUDPRecovery::Put(native.data()+7, 1, 2);
    QqtUDPRecovery::Put(native.data()+9, 1000001, 4);
    QqtUDPRecovery::Put(native.data()+13, 1, 2);
    return native;
}
static SOCKET Socket() {
    const SOCKET socket = ::socket(AF_INET, SOCK_DGRAM, 0);
    assert(socket != INVALID_SOCKET);
    auto address = Address(0);
    assert(::bind(socket, reinterpret_cast<sockaddr*>(&address), sizeof(address)) == 0);
    const DWORD timeout = 1000;
    assert(setsockopt(socket, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char*>(&timeout), sizeof(timeout)) == 0);
    return socket;
}
static sockaddr_in Bound(SOCKET socket) {
    sockaddr_in address{}; int size = sizeof(address);
    assert(getsockname(socket, reinterpret_cast<sockaddr*>(&address), &size) == 0);
    return address;
}

int main() {
    WSADATA wsa{}; assert(WSAStartup(MAKEWORD(2, 2), &wsa) == 0);
    const auto keyWire = Input(), offerWire = Input(), plaintext = Input(), ackWire = Input(), readyWire = Input(), thirdWire = Input(), thirdAck = Input(), thirdReady = Input(), natWire = Input();
    assert(keyWire.size() == 32 && plaintext.size() == OfferSize);
    Key loginKey{}; std::copy(keyWire.begin(), keyWire.end(), loginKey.begin());
    Frame opened{}; PeerOffer offer{};
    assert(DecryptOffer(offerWire.data(), offerWire.size(), loginKey, opened, offer));
    assert(opened.uin == 1000001 && opened.peer == 1000002 && opened.game == 1001 && opened.generation == 1234);
    assert(offer.mode == ProbeOnly && offer.player == 2 && ntohs(offer.endpoint.sin_port) == 2222 && offer.key[0] == 31 && offer.key[1] == 32);
    for (size_t offset : {size_t(5), size_t(8), size_t(24), size_t(28), size_t(36), size_t(40), size_t(48), size_t(60), offerWire.size()-1}) {
        auto tamper = offerWire; tamper[offset] ^= 1;
        Frame bad{}; PeerOffer rejected{};
        assert(!DecryptOffer(tamper.data(), tamper.size(), loginKey, bad, rejected));
    }
    QqtAdventureSecurity::SessionMaterial material{};
    material.magic = 0x31415351; material.uin = 1000001;
    std::memcpy(material.key, loginKey.data(), loginKey.size());
    std::memcpy(material.identity, opened.identity.data(), opened.identity.size());
    Adapter adapter;
    assert(adapter.SetSession(material, true));
    const auto server = Address(18000), peer = Address(2222), third = Address(3333);
    const auto native = Presence();
    adapter.ObserveNative(5, native.data(), static_cast<int>(native.size()), reinterpret_cast<const sockaddr*>(&server), sizeof(server), 1001);
    Actions actions;
    adapter.Poll(5, 5000, 1999999990, 1001, actions);
    assert(actions.size() == 1 && Open(actions[0].data.data(), actions[0].data.size(), loginKey, opened) && opened.kind == Hello);
    actions.clear();
    assert(adapter.Receive(5, offerWire.data(), offerWire.size(), server, 5001, 1999999990, 1001, actions));
    assert(adapter.State(1000002) == RouteState::PROBING);
    adapter.Poll(5, 5002, 1999999990, 1001, actions);
    assert(actions.size() == 1 && QqtUDPRecovery::SameAddress(actions[0].address, peer));
    assert(Open(actions[0].data.data(), actions[0].data.size(), offer.key, opened) && opened.kind == Probe && opened.payload.size() == 16);
    actions.clear();
    assert(!adapter.Receive(5, ackWire.data(), ackWire.size(), Address(2233), 5003, 1999999990, 1001, actions));
    assert(!adapter.Receive(5, readyWire.data(), readyWire.size(), server, 5003, 1999999990, 1001, actions));
    assert(adapter.Receive(5, ackWire.data(), ackWire.size(), peer, 5004, 1999999990, 1001, actions));
    adapter.Poll(5, 5005, 1999999990, 1001, actions);
    assert(actions.size() == 1 && Open(actions[0].data.data(), actions[0].data.size(), loginKey, opened) && opened.kind == Proof && opened.payload == ackWire);
    actions.clear();
    assert(adapter.Receive(5, readyWire.data(), readyWire.size(), server, 5006, 1999999990, 1001, actions));
    assert(adapter.State(1000002) == RouteState::READY);
    assert(adapter.Receive(5, thirdWire.data(), thirdWire.size(), server, 5007, 1999999990, 1001, actions));
    assert(adapter.Receive(5, thirdAck.data(), thirdAck.size(), third, 5008, 1999999990, 1001, actions));
    adapter.Poll(5, 5009, 1999999990, 1001, actions);
    actions.clear();
    assert(adapter.Receive(5, thirdReady.data(), thirdReady.size(), server, 5010, 1999999990, 1001, actions));
    assert(adapter.State(1000003) == RouteState::READY);
    assert(adapter.Receive(5, natWire.data(), natWire.size(), server, 5011, 1999999990, 1001, actions));
    assert(adapter.State(1000002) == RouteState::PROBING && adapter.State(1000003) == RouteState::READY);
    assert(!adapter.Receive(5, ackWire.data(), ackWire.size(), peer, 5012, 1999999990, 1001, actions));
    adapter.ForgetSocket(6);
    assert(adapter.State(1000003) == RouteState::READY);
    adapter.ForgetSocket(5);
    assert(adapter.State(1000003) == RouteState::RELAY);
    assert(adapter.SetSession(material, true));
    adapter.ObserveNative(7, native.data(), static_cast<int>(native.size()), reinterpret_cast<const sockaddr*>(&server), sizeof(server), 1002);
    assert(!adapter.Receive(7, thirdWire.data(), thirdWire.size(), server, 5013, 1999999990, 1002, actions));

    // Real Winsock send/recv wrappers in an isolated loopback fixture: recovery
    // and probe extension traffic never changes the native datagram or source.
    const SOCKET relay = Socket(), client = Socket();
    auto relayAddress = Bound(relay), clientAddress = Bound(client);
    auto& hooks = QqtUDPRecovery::Hooks::Instance();
    assert(hooks.adapter.SetSession(material) && hooks.directProbe.SetSession(material, true));
    assert(QqtAdventureSecurity::NativeHooks::Instance().adapter.SetSession(material));
    QqtAdventureSecurity::NativeHooks::Instance().adapter.BeginFirst(1001, 1);
    assert(QqtUDPRecovery::Hooks::Send(client, reinterpret_cast<const char*>(native.data()), static_cast<int>(native.size()), 0,
        reinterpret_cast<const sockaddr*>(&relayAddress), sizeof(relayAddress)) == static_cast<int>(native.size()));
    bool sawNative = false, sawProbe = false, sawRecovery = false;
    for (unsigned index = 0; index < 3; ++index) {
        std::array<unsigned char, 1200> data{};
        const int n = recvfrom(relay, reinterpret_cast<char*>(data.data()), static_cast<int>(data.size()), 0, nullptr, nullptr);
        assert(n > 0);
        if (n == 24) { assert(std::memcmp(data.data(), native.data(), 24) == 0); sawNative = true; }
        else if (std::memcmp(data.data(), "QDP1", 4) == 0) sawProbe = true;
        else if (std::memcmp(data.data(), "QUR1", 4) == 0) sawRecovery = true;
        else assert(false);
    }
    assert(sawNative && sawProbe && sawRecovery);
    assert(sendto(relay, reinterpret_cast<const char*>(offerWire.data()), static_cast<int>(offerWire.size()), 0,
        reinterpret_cast<const sockaddr*>(&clientAddress), sizeof(clientAddress)) == static_cast<int>(offerWire.size()));
    assert(sendto(relay, reinterpret_cast<const char*>(native.data()), static_cast<int>(native.size()), 0,
        reinterpret_cast<const sockaddr*>(&clientAddress), sizeof(clientAddress)) == static_cast<int>(native.size()));
    std::array<char, 1200> received{}; sockaddr_in source{}; int fromSize = sizeof(source);
    const int n = QqtUDPRecovery::Hooks::Receive(client, received.data(), static_cast<int>(received.size()), 0, reinterpret_cast<sockaddr*>(&source), &fromSize);
    assert(n == 24 && std::memcmp(received.data(), native.data(), 24) == 0 && QqtUDPRecovery::SameAddress(source, relayAddress));
    assert(QqtUDPRecovery::Hooks::Close(client) == 0 && closesocket(relay) == 0);
    SecureZeroMemory(&material, sizeof(material));
    WSACleanup();
    std::cout << "x86 Go/CNG HMAC+private AES-GCM, two-peer independence, stale port/stage/socket rejection, native bytes/source and real Winsock wrappers passed; gameplay bypass remains disabled\n";
}
