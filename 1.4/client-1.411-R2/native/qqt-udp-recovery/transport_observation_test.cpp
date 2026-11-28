// Regression for ordinary adapter composition, synthetic handles and own CNG.
// Compile against the exact isolated source snapshot; do not load a game DLL,
// install hooks, call a native stage provider, open sockets, or read accounts.
#include "transport_observation.h"
#include <cstdio>
#include <functional>
#include <stdexcept>
#include <string>

namespace R = QqtUDPRecovery;
namespace C = QqtRelayCompression;
using Bytes = C::Bytes;
static void Need(bool ok, const char* message) {
    if (!ok) throw std::runtime_error(std::string("PRECONDITION_FAIL: ") + message);
}
static void Business(bool ok, const char* message) {
    if (!ok) throw std::runtime_error(std::string("BUSINESS_FAIL: ") + message);
}
static sockaddr_in Relay() {
    sockaddr_in a{}; a.sin_family = AF_INET;
    a.sin_addr.s_addr = htonl(INADDR_LOOPBACK); a.sin_port = htons(18000);
    return a;
}
static Bytes Presence(uint32_t uin, uint16_t player) {
    Bytes b(24);
    R::Put(b.data(), b.size(), 2); R::Put(b.data()+3, 1, 4);
    R::Put(b.data()+7, player, 2); R::Put(b.data()+9, uin, 4);
    R::Put(b.data()+13, 1, 2); b[17] = 6;
    b[18] = 127; b[21] = 1; R::Put(b.data()+22, 19000, 2);
    R::Put(b.data()+15, QqtRelayCodec::Detail::Checksum(b), 2);
    Need(QqtRelayCodec::Detail::Checksum(b) == 0, "presence checksum");
    return b;
}
static Bytes CodecDatagram(uint32_t uin, uint16_t player) {
    // A synthetic 184-byte codec-valid Type2 datagram. The zero plaintext
    // is deliberately NOT claimed to be a valid gameplay batch or NPC event.
    Bytes formatted(160, 0), cipher;
    Need(QqtRelayCodec::Detail::Transform(formatted.data(), formatted.size(), true, cipher),
         "synthetic QQ-TEA formatting");
    Bytes b(24);
    R::Put(b.data()+3, 1, 4); R::Put(b.data()+7, player, 2);
    R::Put(b.data()+9, uin, 4); R::Put(b.data()+13, 2, 2); b[17] = 6;
    R::Put(b.data()+18, player+1, 2); R::Put(b.data()+20, uin+1, 4);
    b.insert(b.end(), cipher.begin(), cipher.end()); R::Put(b.data(), b.size(), 2);
    R::Put(b.data()+15, QqtRelayCodec::Detail::Checksum(b), 2);
    Need(b.size() == 184 && QqtRelayCodec::Detail::Checksum(b) == 0, "codec frame checksum");
    return b;
}
static Bytes SealData(const C::Control& hello, const C::Key& login, const Bytes& raw) {
    Bytes encoded;
    Need(QqtRelayCodec::EncodeRelayCodec(raw.data(), raw.size(), encoded), "encode codec");
    Need(encoded.size()+C::Overhead < raw.size(), "fixture is compressible");
    C::Key derived{};
    Need(C::DeriveDataKey(hello, login, derived), "derive synthetic data key");
    Bytes out(encoded.size()+C::Overhead);
    std::memcpy(out.data(), "QRZ1", 4); R::Put(out.data()+4, raw.size(), 2);
    for (size_t i=6; i<18; ++i) out[i] = static_cast<unsigned char>(i+10);
    constexpr char domain[] = "QQTang relay codec data v1";
    Bytes aad(reinterpret_cast<const unsigned char*>(domain),
              reinterpret_cast<const unsigned char*>(domain)+sizeof(domain));
    aad.insert(aad.end(), out.begin(), out.begin()+6);
    BCRYPT_ALG_HANDLE alg = nullptr; BCRYPT_KEY_HANDLE key = nullptr;
    bool ok = BCryptOpenAlgorithmProvider(&alg, BCRYPT_AES_ALGORITHM, nullptr, 0) >= 0;
    if (ok) ok = BCryptSetProperty(alg, BCRYPT_CHAINING_MODE,
        reinterpret_cast<PUCHAR>(const_cast<wchar_t*>(BCRYPT_CHAIN_MODE_GCM)),
        sizeof(BCRYPT_CHAIN_MODE_GCM), 0) >= 0;
    if (ok) ok = BCryptGenerateSymmetricKey(alg, &key, nullptr, 0, derived.data(),
        static_cast<ULONG>(derived.size()), 0) >= 0;
    if (ok) {
        BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO auth;
        BCRYPT_INIT_AUTH_MODE_INFO(auth);
        auth.pbNonce = out.data()+6; auth.cbNonce = 12;
        auth.pbAuthData = aad.data(); auth.cbAuthData = static_cast<ULONG>(aad.size());
        auth.pbTag = out.data()+out.size()-16; auth.cbTag = 16;
        ULONG written = 0;
        ok = BCryptEncrypt(key, encoded.data(), static_cast<ULONG>(encoded.size()), &auth,
            nullptr, 0, out.data()+18, static_cast<ULONG>(encoded.size()), &written, 0) >= 0 &&
            written == encoded.size();
    }
    if (key) BCryptDestroyKey(key);
    if (alg) BCryptCloseAlgorithmProvider(alg, 0);
    SecureZeroMemory(derived.data(), derived.size());
    Need(ok, "seal synthetic QRZ1");
    return out;
}
struct Fixture {
    static constexpr SOCKET retired = 71, gameplay = 72, fresh = 73;
    static constexpr uint32_t stage = 77;
    QqtAdventureSecurity::SessionMaterial material{};
    C::Key key{};
    sockaddr_in relay = Relay();
    R::Adapter recovery;
    C::Adapter codec;
    Bytes presence, raw, compressed;
    C::Control hello{};
    uint64_t now = 100;

    bool Observe(SOCKET socket, const Bytes& b, uint32_t game = stage) {
        // Use the same ordinary composition as the production send path.
        R::Packet p{};
        return R::ObserveRecoveryAndCompression(recovery, codec, socket, b.data(), static_cast<int>(b.size()),
            reinterpret_cast<const sockaddr*>(&relay), sizeof(relay), now++, p, game);
    }
    void CompleteRecovery(SOCKET socket, const Bytes& b, uint32_t game = stage) {
        R::Packet probe{}, confirm{};
        Need(R::ObserveRecoveryAndCompression(recovery, codec, socket, b.data(), static_cast<int>(b.size()),
            reinterpret_cast<const sockaddr*>(&relay), sizeof(relay), now++, probe, game),
            "new recovery probe");
        auto challenge = probe; challenge[4] = 2; challenge[35] = 0x51; challenge[50] = 0x41;
        Need(R::Sign(challenge, key), "sign synthetic QUR challenge");
        Need(recovery.Confirm(socket, challenge, relay, now++, confirm), "QUR confirm");
        confirm[4] = 4;
        Need(R::Sign(confirm, key) && recovery.Acknowledge(socket, confirm, relay, now++), "QUR ACK");
    }
    C::ReceiveResult Receive(SOCKET socket, const Bytes& b, Bytes& decoded, uint32_t game = stage) {
        C::Actions responses;
        return codec.Receive(socket, b.data(), b.size(), relay, now++, game, decoded, responses);
    }
    bool Delivered() {
        Bytes decoded;
        return Receive(gameplay, compressed, decoded) == C::ReceiveResult::Data && decoded == raw;
    }
    Fixture() {
        material.magic = 0x31415351; material.uin = 1000001; material.identity[0] = 1;
        for (unsigned i=0; i<32; ++i) key[i] = material.key[i] = static_cast<unsigned char>(i+1);
        Need(recovery.SetSession(material), "set recovery synthetic session");
        Need(codec.SetSession(material, true, now), "set codec synthetic session");
        presence = Presence(material.uin, 1); raw = CodecDatagram(material.uin, 1);
        CompleteRecovery(retired, presence);
        CompleteRecovery(gameplay, raw);
        C::Actions actions;
        codec.Poll(gameplay, now++, stage, actions);
        Need(actions.size() == 1, "gameplay HELLO");
        Need(C::OpenControl(actions[0].data.data(), actions[0].data.size(), key, hello) &&
            hello.kind == C::Hello, "decode gameplay HELLO");
        auto ack = hello; ack.kind = C::Ack;
        for (unsigned i=0; i<16; ++i) ack.nonce[i] = static_cast<unsigned char>(0xa0+i);
        Bytes ackBytes, decoded; C::Actions responses;
        Need(C::SealControl(ack, key, ackBytes), "sign synthetic QRC ACK");
        Need(codec.Receive(gameplay, ackBytes.data(), ackBytes.size(), relay, now++, stage,
             decoded, responses) == C::ReceiveResult::Control && responses.size() == 1, "QRC confirm generated");
        C::Control confirm;
        Need(C::OpenControl(responses[0].data.data(), responses[0].data.size(), key, confirm) &&
             confirm.kind == C::Confirm && confirm.counter == hello.counter &&
             confirm.nonce == ack.nonce, "QRC confirm shape");
        // The fixture produces the server's QRZ bytes using the emitted HELLO.
        // It does not invoke the Go server or claim an actual server registration.
        compressed = SealData(hello, key, raw);
        Need(Delivered(), "precondition: current gameplay decoder delivers");
    }
};
int main() {
    WSADATA wsa{};
    if (WSAStartup(MAKEWORD(2,2), &wsa) != 0) return 2;
    unsigned pass = 0, fail = 0;
    auto run = [&](const char* name, const std::function<void()>& task) {
        try { task(); ++pass; std::printf("PASS %s\n", name); }
        catch (const std::exception& e) { ++fail; std::printf("FAIL %s: %s\n", name, e.what()); }
    };
    run("same-content-and-native-retransmission-preserved", [] {
        Fixture f;
        Business(f.Delivered() && f.Delivered(), "duplicate compressed bytes changed or dropped");
        Need(!f.Observe(Fixture::gameplay, f.raw), "same socket QUR is throttled");
        Business(f.Delivered(), "throttled QUR is not transport rejection");
    });
    run("idle-current-receiver-preserved", [] {
        Fixture f; Business(f.Delivered(), "receive-only current socket stopped decoding");
    });
    run("old-socket-poll-alone-cannot-reset-current-decoder", [] {
        Fixture f; C::Actions actions;
        f.codec.Poll(Fixture::retired, f.now++, Fixture::stage, actions);
        Need(actions.empty(), "retired poll produced a HELLO");
        Business(f.Delivered(), "retired poll reset current decoder");
    });
    run("old-live-Type1-cannot-destroy-current-gameplay-decoder", [] {
        Fixture f;
        Need(!f.Observe(Fixture::retired, f.presence), "recovery must reject old Type1 takeover");
        Business(f.Delivered(), "old Type1 kept QUR on G but QRZ1 to G was dropped");
    });
    run("old-live-Type2-cannot-destroy-current-gameplay-decoder", [] {
        Fixture f;
        Need(!f.Observe(Fixture::retired, f.raw), "recovery must reject old Type2 takeover");
        Business(f.Delivered(), "old Type2 kept QUR on G but QRZ1 to G was dropped");
    });
    run("raw-ordinary-bytes-remain-pass-after-old-observation", [] {
        Fixture f; Need(!f.Observe(Fixture::retired, f.presence), "old QUR takeover");
        Bytes decoded;
        Business(f.Receive(Fixture::gameplay, f.raw, decoded) == C::ReceiveResult::Pass,
            "raw bytes unexpectedly gated by codec selection");
    });
    run("unrelated-receive-cannot-acquire-current-role", [] {
        Fixture f; Bytes decoded;
        Business(f.Receive(Fixture::fresh, f.compressed, decoded) == C::ReceiveResult::Drop,
            "unrelated socket decoded current capability");
        Business(f.Delivered(), "unrelated receive destroyed current context");
    });
    run("foreign-account-observation-ignored", [] {
        Fixture f; const auto foreign = Presence(f.material.uin+99, 1);
        Need(!f.Observe(Fixture::retired, foreign), "foreign account QUR emitted");
        Business(f.Delivered(), "foreign account observation reset codec");
    });
    run("closed-current-handle-invalidates-context", [] {
        Fixture f; f.codec.ForgetSocket(Fixture::gameplay); f.recovery.ForgetSocket(Fixture::gameplay);
        Bytes decoded;
        Business(f.Receive(Fixture::gameplay, f.compressed, decoded) == C::ReceiveResult::Drop,
            "closed handle still decodes");
    });
    run("new-selected-socket-and-stage-still-retire-old-context", [] {
        Fixture f; Need(f.Observe(Fixture::fresh, f.presence), "new handle not selectable");
        Bytes decoded;
        Business(f.Receive(Fixture::gameplay, f.compressed, decoded) == C::ReceiveResult::Drop,
            "retired gameplay handle still decodes after true new selection");
        Fixture stageFixture;
        Business(stageFixture.Receive(Fixture::gameplay, stageFixture.compressed, decoded,
            Fixture::stage+1) == C::ReceiveResult::Drop, "old-stage key survives a stage change");
    });
    run("known-live-handle-reuse-observation-and-close-counterexample", [] {
        Fixture f; R::Packet p{}; sockaddr_in to{};
        // A global stage change alone is NOT sufficient new-socket evidence.
        Need(!f.recovery.Probe(Fixture::retired, f.presence.data(), static_cast<int>(f.presence.size()),
            reinterpret_cast<const sockaddr*>(&f.relay), sizeof(f.relay), f.now++, p, Fixture::stage+1),
            "baseline known live handle must remain rejected without new-incarnation proof");
        Need(!f.recovery.Poll(Fixture::retired, f.now++, p, to, Fixture::stage+1), "old poll acquired role");
        f.recovery.ForgetSocket(Fixture::retired);
        Need(f.recovery.Probe(Fixture::retired, f.presence.data(), static_cast<int>(f.presence.size()),
            reinterpret_cast<const sockaddr*>(&f.relay), sizeof(f.relay), f.now++, p, Fixture::stage+1),
            "successful-close counterexample failed to allow a handle's new incarnation");
    });

    run("unconfigured-recovery-preserves-independent-compression", [] {
        Fixture f; R::Adapter unconfigured; R::Packet probe{};
        Need(!R::ObserveRecoveryAndCompression(unconfigured, f.codec, Fixture::gameplay,
            f.raw.data(), static_cast<int>(f.raw.size()), reinterpret_cast<const sockaddr*>(&f.relay),
            sizeof(f.relay), f.now++, probe, Fixture::stage), "unconfigured recovery emitted control");
        Business(f.Delivered(), "unconfigured QUR incorrectly disabled current codec");
    });
    run("known-rendezvous-only-socket-cannot-destroy-current-decoder", [] {
        Fixture f; R::Adapter recovery; R::Packet probe{};
        Need(recovery.SetSession(f.material), "rendezvous synthetic session");
        Bytes room(30, 0); R::Put(room.data(), room.size(), 2); R::Put(room.data()+3, 1, 4);
        R::Put(room.data()+7, 1, 2); R::Put(room.data()+9, f.material.uin, 4);
        R::Put(room.data()+13, 3, 2); room[17] = 12;
        R::Put(room.data()+18, 2, 2); R::Put(room.data()+20, f.material.uin+1, 4);
        room[24] = 127; room[27] = 1; R::Put(room.data()+28, 19000, 2);
        R::Put(room.data()+15, QqtRelayCodec::Detail::Checksum(room), 2);
        Need(QqtRelayCodec::Detail::Checksum(room)==0, "rendezvous checksum");
        Need(!recovery.Probe(Fixture::retired, room.data(), static_cast<int>(room.size()),
            reinterpret_cast<const sockaddr*>(&f.relay), sizeof(f.relay), f.now++, probe,
            Fixture::stage), "rendezvous must not emit QUR");
        Need(recovery.Probe(Fixture::gameplay, f.raw.data(), static_cast<int>(f.raw.size()),
            reinterpret_cast<const sockaddr*>(&f.relay), sizeof(f.relay), f.now++, probe,
            Fixture::stage), "gameplay must select its own QUR socket");
        Need(!R::ObserveRecoveryAndCompression(recovery, f.codec, Fixture::retired,
            f.presence.data(), static_cast<int>(f.presence.size()),
            reinterpret_cast<const sockaddr*>(&f.relay), sizeof(f.relay), f.now++, probe,
            Fixture::stage), "retired room socket took QUR role");
        Business(f.Delivered(), "Type3-known old socket destroyed current codec");
    });
    run("nonrelay-Type2-keeps-confirmed-relay-decoder", [] {
        Fixture f; auto peer=f.relay; peer.sin_port=htons(18001); R::Packet probe{};
        Need(!R::ObserveRecoveryAndCompression(f.recovery, f.codec, Fixture::gameplay,
            f.raw.data(), static_cast<int>(f.raw.size()),
            reinterpret_cast<const sockaddr*>(&peer), sizeof(peer), f.now++, probe,
            Fixture::stage), "off-relay Type2 must not produce a QUR probe");
        sockaddr_in recoveryTo{};
        Need(f.recovery.Poll(Fixture::gameplay, 4000, probe, recoveryTo, Fixture::stage) &&
            R::SameAddress(recoveryTo,f.relay), "QUR must retain the original relay");
        Business(f.Delivered(), "off-relay Type2 retired the confirmed QRZ decoder");
    });
    run("nonrelay-Type2-keeps-codec-nonce-and-counter", [] {
        Fixture f; auto peer=f.relay; peer.sin_port=htons(18001); R::Packet probe{};
        Need(!R::ObserveRecoveryAndCompression(f.recovery, f.codec, Fixture::gameplay,
            f.raw.data(), static_cast<int>(f.raw.size()),
            reinterpret_cast<const sockaddr*>(&peer), sizeof(peer), f.now++, probe,
            Fixture::stage), "off-relay Type2 must not produce a QUR probe");
        C::Actions early; f.codec.Poll(Fixture::gameplay, 4000, Fixture::stage, early);
        Business(early.empty(), "off-relay Type2 reset the acknowledged refresh interval");
        C::Actions refreshed; f.codec.Poll(Fixture::gameplay, 12000, Fixture::stage, refreshed);
        Business(refreshed.size()==1, "off-relay Type2 retired the active relay codec");
        C::Control next{};
        Need(C::OpenControl(refreshed[0].data.data(),refreshed[0].data.size(),f.key,next),
            "refresh authentication");
        Business(R::SameAddress(refreshed[0].address,f.relay) && next.kind==C::Hello &&
            next.nonce==f.hello.nonce && next.counter==f.hello.counter+1,
            "off-relay Type2 changed the relay pin, nonce or counter progression");
        Business(f.Delivered(), "original nonce QRZ no longer decodes after normal refresh");
    });
    run("same-session-relay-pin-remains-enforced", [] {
        Fixture f; auto other=f.relay; other.sin_port=htons(18001); R::Packet probe{};
        Need(R::ObserveRecoveryAndCompression(f.recovery, f.codec, Fixture::retired,
            f.presence.data(), static_cast<int>(f.presence.size()),
            reinterpret_cast<const sockaddr*>(&other), sizeof(other), f.now++, probe,
            Fixture::stage), "QUR relay change was newly vetoed");
        Bytes decoded;
        Business(f.Receive(Fixture::gameplay, f.compressed, decoded)==C::ReceiveResult::Drop,
            "relay change kept an old compression capability alive");
    });
    WSACleanup();
    std::printf("SUMMARY passed=%u failed=%u\n", pass, fail);
    return fail ? 1 : 0;
}
