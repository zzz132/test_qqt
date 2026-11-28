#pragma once
#include "../qqt-udp-recovery/adapter.h"
#include <vector>

namespace QqtPeerTransport {
constexpr size_t HeaderSize = 60, MACSize = 32, MaxSize = 1200, OfferSize = 100;
enum Kind : unsigned char { Hello = 1, Offer, Probe, ProbeAck, Proof, Ready, Audit, AuditAck,
    Data, RelayData, Prepare, Commit, Recovery, Failure };
constexpr unsigned char ProbeOnly = 1;
using Bytes = std::vector<unsigned char>;
using Key = std::array<unsigned char, 32>;
using Identity = std::array<unsigned char, 16>;

inline uint64_t Read(const unsigned char* p, unsigned count) {
    uint64_t result = 0;
    for (unsigned i = 0; i < count; ++i) result = (result << 8) | p[i];
    return result;
}
inline bool Equal(const unsigned char* a, const unsigned char* b, size_t count) {
    unsigned char different = 0;
    for (size_t i = 0; i < count; ++i) different |= a[i] ^ b[i];
    return different == 0;
}
template<size_t N> inline bool Nonzero(const std::array<unsigned char, N>& value) {
    unsigned char combined = 0;
    for (auto byte : value) combined |= byte;
    return combined != 0;
}

inline bool HMAC(const Key& key, const unsigned char* domain, size_t domainSize,
                 const unsigned char* body, size_t bodySize, Key& output) {
    BCRYPT_ALG_HANDLE alg = nullptr;
    BCRYPT_HASH_HANDLE hash = nullptr;
    const bool ok = BCryptOpenAlgorithmProvider(&alg, BCRYPT_SHA256_ALGORITHM, nullptr, BCRYPT_ALG_HANDLE_HMAC_FLAG) >= 0 &&
        BCryptCreateHash(alg, &hash, nullptr, 0, const_cast<PUCHAR>(key.data()), static_cast<ULONG>(key.size()), 0) >= 0 &&
        BCryptHashData(hash, const_cast<PUCHAR>(domain), static_cast<ULONG>(domainSize), 0) >= 0 &&
        (!bodySize || BCryptHashData(hash, const_cast<PUCHAR>(body), static_cast<ULONG>(bodySize), 0) >= 0) &&
        BCryptFinishHash(hash, output.data(), static_cast<ULONG>(output.size()), 0) >= 0;
    if (hash) BCryptDestroyHash(hash);
    if (alg) BCryptCloseAlgorithmProvider(alg, 0);
    if (!ok) SecureZeroMemory(output.data(), output.size());
    return ok;
}
inline bool TransportMAC(const Key& key, const unsigned char* body, size_t count, Key& output) {
    constexpr char domain[] = "QQTang direct transport v1";
    return HMAC(key, reinterpret_cast<const unsigned char*>(domain), sizeof(domain), body, count, output);
}

struct Frame {
    unsigned char kind = 0;
    Identity identity{};
    uint32_t uin = 0, peer = 0;
    uint16_t player = 0, room = 0;
    uint32_t game = 0;
    uint64_t generation = 0, counter = 0;
    Bytes payload;
};
inline Bytes Header(const Frame& frame, size_t payloadSize) {
    Bytes out(HeaderSize);
    std::memcpy(out.data(), "QDP1", 4);
    out[4] = 1; out[5] = frame.kind;
    std::memcpy(out.data()+8, frame.identity.data(), 16);
    QqtUDPRecovery::Put(out.data()+24, frame.uin, 4);
    QqtUDPRecovery::Put(out.data()+28, frame.peer, 4);
    QqtUDPRecovery::Put(out.data()+32, frame.player, 2);
    QqtUDPRecovery::Put(out.data()+34, frame.room, 2);
    QqtUDPRecovery::Put(out.data()+36, frame.game, 4);
    QqtUDPRecovery::Put(out.data()+40, frame.generation, 8);
    QqtUDPRecovery::Put(out.data()+48, frame.counter, 8);
    QqtUDPRecovery::Put(out.data()+56, payloadSize, 2);
    return out;
}
inline bool Open(const unsigned char* input, size_t count, const Key& key, Frame& out) {
    if (!input || count < HeaderSize+MACSize || count > MaxSize || std::memcmp(input, "QDP1", 4) || input[4] != 1 ||
        input[6] || input[7] || input[58] || input[59] || Read(input+56, 2) != count-HeaderSize-MACSize) return false;
    Key mac{};
    if (!TransportMAC(key, input, count-MACSize, mac) || !Equal(mac.data(), input+count-MACSize, MACSize)) return false;
    Frame frame;
    frame.kind = input[5];
    std::memcpy(frame.identity.data(), input+8, 16);
    frame.uin = static_cast<uint32_t>(Read(input+24, 4)); frame.peer = static_cast<uint32_t>(Read(input+28, 4));
    frame.player = static_cast<uint16_t>(Read(input+32, 2)); frame.room = static_cast<uint16_t>(Read(input+34, 2));
    frame.game = static_cast<uint32_t>(Read(input+36, 4)); frame.generation = Read(input+40, 8); frame.counter = Read(input+48, 8);
    if (frame.kind < Hello || frame.kind > Failure || !Nonzero(frame.identity) || !frame.uin || !frame.player || !frame.counter ||
        (frame.kind != Hello && (!frame.room || !frame.game || !frame.generation))) return false;
    frame.payload.assign(input+HeaderSize, input+count-MACSize);
    out = std::move(frame);
    return true;
}
inline bool Seal(const Frame& frame, const Key& key, Bytes& out) {
    if (frame.payload.size() > MaxSize-HeaderSize-MACSize) return false;
    Bytes candidate = Header(frame, frame.payload.size());
    candidate.insert(candidate.end(), frame.payload.begin(), frame.payload.end());
    Key mac{};
    if (!TransportMAC(key, candidate.data(), candidate.size(), mac)) return false;
    candidate.insert(candidate.end(), mac.begin(), mac.end());
    Frame check;
    if (!Open(candidate.data(), candidate.size(), key, check)) return false;
    out = std::move(candidate);
    return true;
}

struct PeerOffer {
    Identity identity{}, localNonce{}, remoteNonce{};
    Key key{};
    uint16_t player = 0;
    sockaddr_in endpoint{};
    uint64_t expires = 0;
    unsigned char mode = 0;
};

inline bool DecryptOffer(const unsigned char* input, size_t count, const Key& loginKey, Frame& frame, PeerOffer& offer) {
    if (!Open(input, count, loginKey, frame) || frame.kind != Offer || frame.payload.size() != 12+OfferSize+16) return false;
    constexpr char domain[] = "QQTang private direct offer v1";
    Key derived{};
    if (!HMAC(loginKey, reinterpret_cast<const unsigned char*>(domain), sizeof(domain), nullptr, 0, derived)) return false;
    BCRYPT_ALG_HANDLE alg = nullptr;
    BCRYPT_KEY_HANDLE key = nullptr;
    Bytes aad(reinterpret_cast<const unsigned char*>(domain), reinterpret_cast<const unsigned char*>(domain)+sizeof(domain));
    aad.insert(aad.end(), input, input+HeaderSize);
    std::array<unsigned char, OfferSize> plaintext{};
    std::array<unsigned char, 16> tag{};
    std::memcpy(tag.data(), frame.payload.data()+12+OfferSize, tag.size());
    bool ok = BCryptOpenAlgorithmProvider(&alg, BCRYPT_AES_ALGORITHM, nullptr, 0) >= 0 &&
        BCryptSetProperty(alg, BCRYPT_CHAINING_MODE, reinterpret_cast<PUCHAR>(const_cast<wchar_t*>(BCRYPT_CHAIN_MODE_GCM)), sizeof(BCRYPT_CHAIN_MODE_GCM), 0) >= 0 &&
        BCryptGenerateSymmetricKey(alg, &key, nullptr, 0, derived.data(), static_cast<ULONG>(derived.size()), 0) >= 0;
    if (ok) {
        BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO auth;
        BCRYPT_INIT_AUTH_MODE_INFO(auth);
        auth.pbNonce = frame.payload.data(); auth.cbNonce = 12;
        auth.pbAuthData = aad.data(); auth.cbAuthData = static_cast<ULONG>(aad.size());
        auth.pbTag = tag.data(); auth.cbTag = 16;
        ULONG written = 0;
        ok = BCryptDecrypt(key, frame.payload.data()+12, OfferSize, &auth, nullptr, 0, plaintext.data(), OfferSize, &written, 0) >= 0 && written == OfferSize;
    }
    if (key) BCryptDestroyKey(key);
    if (alg) BCryptCloseAlgorithmProvider(alg, 0);
    SecureZeroMemory(derived.data(), derived.size());
    if (ok) {
        std::memcpy(offer.identity.data(), plaintext.data(), 16);
        offer.player = static_cast<uint16_t>(Read(plaintext.data()+16, 2));
        offer.endpoint.sin_family = AF_INET;
        std::memcpy(&offer.endpoint.sin_addr, plaintext.data()+18, 4);
        offer.endpoint.sin_port = htons(static_cast<uint16_t>(Read(plaintext.data()+22, 2)));
        offer.expires = Read(plaintext.data()+24, 8);
        std::memcpy(offer.key.data(), plaintext.data()+32, 32);
        std::memcpy(offer.localNonce.data(), plaintext.data()+64, 16);
        std::memcpy(offer.remoteNonce.data(), plaintext.data()+80, 16);
        offer.mode = plaintext[96];
        ok = Nonzero(offer.identity) && offer.player && offer.endpoint.sin_addr.s_addr && offer.endpoint.sin_port && offer.expires &&
            Nonzero(offer.key) && Nonzero(offer.localNonce) && Nonzero(offer.remoteNonce) && offer.mode == ProbeOnly && !plaintext[97] && !plaintext[98] && !plaintext[99];
    }
    SecureZeroMemory(plaintext.data(), plaintext.size());
    if (!ok) SecureZeroMemory(&offer, sizeof(offer));
    return ok;
}
}
