#pragma once
#include <algorithm>
#include <array>
#include <cstddef>
#include <cstdint>
#include <utility>
#include <vector>

// Standalone ordinary transport codec. No game hooks, session keys, socket
// calls or DLL dependencies. The enclosing transport must authenticate first.
namespace QqtRelayCodec {
using Bytes = std::vector<uint8_t>;
constexpr size_t MaxSize = 1024;
namespace Detail {
inline uint32_t Read(const uint8_t* p, unsigned n) {
    uint32_t value = 0;
    for (unsigned i = 0; i < n; ++i) value = (value << 8) | p[i];
    return value;
}
inline void Put(uint8_t* p, uint32_t value) {
    for (unsigned i = 0; i < 4; ++i) p[i] = static_cast<uint8_t>(value >> (24 - 8 * i));
}
inline uint16_t Checksum(const Bytes& data) {
    uint32_t sum = 0;
    size_t i = 0;
    for (; i + 1 < data.size(); i += 2) sum += data[i] | (uint32_t(data[i + 1]) << 8);
    if (i < data.size()) sum += data[i];
    sum = (sum & 65535) + (sum >> 16);
    sum = (sum & 65535) + (sum >> 16);
    return static_cast<uint16_t>(~sum);
}
inline bool BatchOffset(const Bytes& data, bool checksum, size_t& offset) {
    if (data.size() < 40 || data.size() > MaxSize || Read(data.data(), 2) != data.size() ||
        Read(data.data() + 13, 2) != 2 || !Read(data.data() + 7, 2) || !Read(data.data() + 9, 4)) return false;
    const size_t routes = data[17];
    offset = 18 + routes;
    if (routes < 6 || routes % 6 || routes / 6 > 8 || offset > data.size() - 16 || (data.size() - offset) % 8) return false;
    for (size_t i = 18; i < offset; i += 6)
        if (!Read(data.data() + i, 2) || !Read(data.data() + i + 2, 4)) return false;
    return !checksum || Checksum(data) == 0;
}
inline void Block(const uint8_t* input, uint8_t* output, bool encrypt) {
    // Existing fixed native gameplay QQ-TEA key; never an authentication key.
    constexpr uint32_t k0 = 0x71717420, k1 = 0x69732074, k2 = 0x68652062, k3 = 0x65737421;
    uint32_t left = Read(input, 4), right = Read(input + 4, 4);
    uint32_t sum = encrypt ? 0 : 0xe3779b90;
    for (unsigned round = 0; round < 16; ++round) {
        if (encrypt) {
            sum += 0x9e3779b9;
            left += ((right << 4) + k0) ^ (right + sum) ^ ((right >> 5) + k1);
            right += ((left << 4) + k2) ^ (left + sum) ^ ((left >> 5) + k3);
        } else {
            right -= ((left << 4) + k2) ^ (left + sum) ^ ((left >> 5) + k3);
            left -= ((right << 4) + k0) ^ (right + sum) ^ ((right >> 5) + k1);
            sum -= 0x9e3779b9;
        }
    }
    Put(output, left); Put(output + 4, right);
}
inline bool Formatted(const Bytes& data) {
    if (data.size() < 16 || data.size() % 8 || size_t(3 + (data[0] & 7)) > data.size() - 7) return false;
    return std::all_of(data.end() - 7, data.end(), [](uint8_t byte) { return byte == 0; });
}
inline bool Transform(const uint8_t* input, size_t size, bool encrypt, Bytes& output) {
    if (!input || size < 16 || size > MaxSize || size % 8) return false;
    Bytes source(input, input + size);
    if (encrypt && !Formatted(source)) return false;
    output.resize(size);
    std::array<uint8_t, 8> previousCipher{}, previousIntermediate{}, mixed{}, block{};
    for (size_t at = 0; at < size; at += 8) {
        for (size_t i = 0; i < 8; ++i) mixed[i] = source[at + i] ^ (encrypt ? previousCipher[i] : previousIntermediate[i]);
        Block(mixed.data(), block.data(), encrypt);
        for (size_t i = 0; i < 8; ++i) output[at + i] = block[i] ^ (encrypt ? previousIntermediate[i] : previousCipher[i]);
        previousIntermediate = encrypt ? mixed : block;
        std::copy_n((encrypt ? output : source).data() + at, 8, previousCipher.begin());
    }
    if (!encrypt && !Formatted(output)) { output.clear(); return false; }
    return true;
}
// token 0..127: token+1 literals; token 128..255: (token&127)+3
// overlapping copy bytes, followed by one distance byte in 1..255.
inline Bytes Pack(const Bytes& data) {
    Bytes out; out.reserve(data.size() + 8);
    size_t literal = 0, at = 0;
    auto flush = [&](size_t end) {
        if (end > literal) {
            out.push_back(static_cast<uint8_t>(end - literal - 1));
            out.insert(out.end(), data.begin() + literal, data.begin() + end);
        }
    };
    while (at < data.size()) {
        size_t best = 0, distance = 0;
        for (size_t back = 1; back <= at && back <= 255; ++back) {
            size_t n = 0;
            while (n < 130 && at + n < data.size() && data[at + n] == data[at + n - back]) ++n;
            if (n > best) { best = n; distance = back; }
        }
        if (best >= 3) {
            flush(at); out.push_back(static_cast<uint8_t>(128 | (best - 3))); out.push_back(static_cast<uint8_t>(distance));
            at += best; literal = at;
        } else if (++at - literal == 128) { flush(at); literal = at; }
    }
    flush(at); return out;
}
inline bool Unpack(const uint8_t* data, size_t size, size_t length, Bytes& out) {
    out.clear();
    if (!data || !size || size > MaxSize || length > MaxSize) return false;
    out.reserve(length);
    for (size_t at = 0; at < size;) {
        const uint8_t token = data[at++];
        if (token & 128) {
            const size_t n = (token & 127) + 3;
            if (at == size) { out.clear(); return false; }
            const size_t back = data[at++];
            if (!back || back > out.size() || n > length - out.size()) { out.clear(); return false; }
            for (size_t i = 0; i < n; ++i) out.push_back(out[out.size() - back]);
        } else {
            const size_t n = size_t(token) + 1;
            if (n > size - at || n > length - out.size()) { out.clear(); return false; }
            out.insert(out.end(), data + at, data + at + n); at += n;
        }
    }
    if (out.size() != length) { out.clear(); return false; }
    return true;
}
} // namespace Detail

// False means keep the original. Caller additionally counts its own envelope
// and MAC. Output is cleared on failure. Input/output aliasing is supported.
inline bool EncodeRelayCodec(const uint8_t* input, size_t size, Bytes& output) {
    if (!input || size < 40 || size > MaxSize) { output.clear(); return false; }
    Bytes transformed(input, input + size); output.clear();
    size_t offset = 0;
    if (!Detail::BatchOffset(transformed, true, offset)) return false;
    Bytes formatted;
    if (!Detail::Transform(transformed.data() + offset, size - offset, false, formatted)) return false;
    std::copy(formatted.begin(), formatted.end(), transformed.begin() + offset);
    Bytes packed = Detail::Pack(transformed);
    if (packed.size() >= size) return false;
    output = std::move(packed); return true;
}
inline bool DecodeRelayCodec(const uint8_t* input, size_t size, size_t originalLength, Bytes& output) {
    if (!input || !size || originalLength < 40 || originalLength > MaxSize || size >= originalLength) { output.clear(); return false; }
    Bytes packed(input, input + size); output.clear();
    Bytes restored;
    if (!Detail::Unpack(packed.data(), packed.size(), originalLength, restored)) return false;
    size_t offset = 0;
    if (!Detail::BatchOffset(restored, false, offset)) return false;
    Bytes cipher;
    if (!Detail::Transform(restored.data() + offset, restored.size() - offset, true, cipher)) return false;
    std::copy(cipher.begin(), cipher.end(), restored.begin() + offset);
    if (!Detail::BatchOffset(restored, true, offset)) return false;
    output = std::move(restored); return true;
}
} // namespace QqtRelayCodec
