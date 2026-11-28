#pragma once

// Client half of the REQUEST_PLAY post-TDR adapter. The payload passed to Seal
// is the original encoder's 14 network-order bytes, never its packed native
// struct. This file does not install a hook or alter any running client.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <bcrypt.h>
#include <array>
#include <cstdint>
#include <cstring>
#include <vector>

namespace QqtAdventureSecurity {
constexpr uint16_t Schema = 0xA178;
constexpr size_t HeaderSize = 39;
constexpr size_t PayloadSize = 14;
constexpr size_t BodySize = HeaderSize + PayloadSize + 16;

struct Context {
    std::array<unsigned char, 16> session{};
    uint32_t uin = 0;
    uint32_t clientTag = 0;
    uint16_t room = 0;
    uint32_t game = 0;
    uint32_t stage = 0;
    uint32_t map = 0;
};

inline void Append16(std::vector<unsigned char>& value, uint16_t number) {
    value.push_back(static_cast<unsigned char>(number >> 8));
    value.push_back(static_cast<unsigned char>(number));
}
inline void Append32(std::vector<unsigned char>& value, uint32_t number) {
    for (int shift = 24; shift >= 0; shift -= 8)
        value.push_back(static_cast<unsigned char>(number >> shift));
}
inline void Append64(std::vector<unsigned char>& value, uint64_t number) {
    for (int shift = 56; shift >= 0; shift -= 8)
        value.push_back(static_cast<unsigned char>(number >> shift));
}
inline bool Valid(const Context& context) {
    unsigned char nonzero = 0;
    for (const auto value : context.session) nonzero |= value;
    return nonzero && context.uin && context.room && context.game && context.stage && context.map;
}
inline std::vector<unsigned char> Header(const Context& context, uint64_t sequence) {
    std::vector<unsigned char> header{1};
    header.insert(header.end(), context.session.begin(), context.session.end());
    Append16(header, context.room);
    Append32(header, context.game);
    Append32(header, context.stage);
    Append32(header, context.map);
    Append64(header, sequence);
    return header;
}
inline std::vector<unsigned char> AAD(const Context& context, const std::vector<unsigned char>& header) {
    constexpr char domain[] = "QQTang secure next-map v1";
    std::vector<unsigned char> aad(domain, domain + sizeof(domain));
    Append16(aad, Schema);
    Append32(aad, context.uin);
    Append32(aad, context.clientTag);
    aad.insert(aad.end(), header.begin(), header.end());
    return aad;
}

class AESGCM {
public:
    AESGCM() = default;
    AESGCM(const AESGCM&) = delete;
    AESGCM& operator=(const AESGCM&) = delete;
    ~AESGCM() {
        if (key_) BCryptDestroyKey(key_);
        if (!storage_.empty()) SecureZeroMemory(storage_.data(), storage_.size());
        if (algorithm_) BCryptCloseAlgorithmProvider(algorithm_, 0);
    }
    bool Init(const std::array<unsigned char, 32>& key) {
        if (BCryptOpenAlgorithmProvider(&algorithm_, BCRYPT_AES_ALGORITHM, nullptr, 0) < 0)
            return false;
        if (BCryptSetProperty(algorithm_, BCRYPT_CHAINING_MODE,
                reinterpret_cast<PUCHAR>(const_cast<wchar_t*>(BCRYPT_CHAIN_MODE_GCM)),
                sizeof(BCRYPT_CHAIN_MODE_GCM), 0) < 0)
            return false;
        DWORD size = 0, written = 0;
        if (BCryptGetProperty(algorithm_, BCRYPT_OBJECT_LENGTH,
                reinterpret_cast<PUCHAR>(&size), sizeof(size), &written, 0) < 0 ||
                written != sizeof(size) || size == 0)
            return false;
        storage_.resize(size);
        return BCryptGenerateSymmetricKey(algorithm_, &key_, storage_.data(), size,
            const_cast<PUCHAR>(key.data()), static_cast<ULONG>(key.size()), 0) >= 0;
    }
    bool Transform(bool encrypt, uint64_t sequence, std::vector<unsigned char>& aad,
            const unsigned char* input, unsigned char* output, unsigned char* tag) {
        std::vector<unsigned char> nonce{'N', 'X', 'M', '1'};
        Append64(nonce, sequence);
        BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO auth;
        BCRYPT_INIT_AUTH_MODE_INFO(auth);
        auth.pbNonce = nonce.data();
        auth.cbNonce = static_cast<ULONG>(nonce.size());
        auth.pbAuthData = aad.data();
        auth.cbAuthData = static_cast<ULONG>(aad.size());
        auth.pbTag = tag;
        auth.cbTag = 16;
        DWORD written = 0;
        const auto status = encrypt ?
            BCryptEncrypt(key_, const_cast<PUCHAR>(input), PayloadSize, &auth,
                nullptr, 0, output, PayloadSize, &written, 0) :
            BCryptDecrypt(key_, const_cast<PUCHAR>(input), PayloadSize, &auth,
                nullptr, 0, output, PayloadSize, &written, 0);
        return status >= 0 && written == PayloadSize;
    }
private:
    BCRYPT_ALG_HANDLE algorithm_ = nullptr;
    BCRYPT_KEY_HANDLE key_ = nullptr;
    std::vector<unsigned char> storage_;
};

inline bool Seal(const Context& context, uint64_t sequence,
        const std::array<unsigned char, 32>& key,
        const std::array<unsigned char, PayloadSize>& plaintext,
        std::vector<unsigned char>& body) {
    body.clear();
    if (!Valid(context) || !sequence || (plaintext[0] == 0 && plaintext[1] == 0)) return false;
    AESGCM box;
    if (!box.Init(key)) return false;
    body = Header(context, sequence);
    auto aad = AAD(context, body);
    body.resize(BodySize);
    if (!box.Transform(true, sequence, aad, plaintext.data(), body.data() + HeaderSize,
            body.data() + HeaderSize + PayloadSize)) {
        SecureZeroMemory(body.data(), body.size());
        body.clear();
        return false;
    }
    return true;
}

inline bool Open(const Context& context, const std::array<unsigned char, 32>& key,
        const std::vector<unsigned char>& body,
        std::array<unsigned char, PayloadSize>& plaintext, uint64_t& sequence) {
    SecureZeroMemory(plaintext.data(), plaintext.size());
    sequence = 0;
    if (!Valid(context) || body.size() != BodySize || body[0] != 1) return false;
    uint64_t candidate = 0;
    for (size_t offset = 31; offset < HeaderSize; ++offset)
        candidate = (candidate << 8) | body[offset];
    if (!candidate) return false;
    auto header = Header(context, candidate);
    unsigned char mismatch = 0;
    for (size_t offset = 0; offset < HeaderSize; ++offset) mismatch |= header[offset] ^ body[offset];
    if (mismatch) return false;
    AESGCM box;
    if (!box.Init(key)) return false;
    auto aad = AAD(context, header);
    std::array<unsigned char, 16> tag{};
    std::memcpy(tag.data(), body.data() + HeaderSize + PayloadSize, tag.size());
    if (!box.Transform(false, candidate, aad, body.data() + HeaderSize, plaintext.data(), tag.data()) ||
            (plaintext[0] == 0 && plaintext[1] == 0)) {
        SecureZeroMemory(plaintext.data(), plaintext.size());
        return false;
    }
    sequence = candidate;
    return true;
}
} // namespace QqtAdventureSecurity
