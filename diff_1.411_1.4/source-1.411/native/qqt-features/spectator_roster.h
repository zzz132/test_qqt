#pragma once
// Optional JPEG APP15 data uses the existing authorized viewport channel.
// Old servers and clients still decode the unchanged 600x520 JPEG.
#include <cstdint>
#include <cstring>
#include <string>
#include <vector>

namespace QqtScreenRoster {
inline constexpr char Signature[] = "QQTROSTER1\n";
inline constexpr size_t MaxSize = 512;
inline constexpr size_t Reserve = MaxSize + sizeof(Signature) - 1 + 4;

inline bool Number(const std::string& text, uint64_t maximum, uint64_t& value) {
    if (text.empty() || text.size() > 10) return false;
    value = 0;
    for (char c : text) {
        if (c < '0' || c > '9') return false;
        value = value * 10 + unsigned(c - '0');
        if (value > maximum) return false;
    }
    return value != 0;
}
inline int Hex(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    return -1;
}
inline bool Valid(const std::string& roster) {
    if (roster.size() > MaxSize) return false;
    if (roster.empty()) return true;
    bool seats[8]{};
    uint64_t accounts[8]{};
    size_t count = 0, start = 0;
    while (start < roster.size()) {
        if (count == 8) return false;
        const size_t next = roster.find(';', start);
        const std::string row = roster.substr(start, next == std::string::npos ? next : next - start);
        const size_t comma = row.find(',');
        const size_t name = comma == std::string::npos ? comma : row.find(',', comma + 1);
        if (comma == std::string::npos || name == std::string::npos || row.find(',', name + 1) != std::string::npos) return false;
        uint64_t seat = 0, account = 0;
        if (!Number(row.substr(0, comma), 8, seat) || seats[seat - 1] ||
            !Number(row.substr(comma + 1, name - comma - 1), UINT32_MAX, account)) return false;
        for (size_t i = 0; i < count; ++i) if (accounts[i] == account) return false;
        const size_t size = row.size() - name - 1;
        if (!size || size > 40 || size % 2) return false;
        for (size_t i = name + 1; i < row.size(); i += 2) {
            const int high = Hex(row[i]), low = Hex(row[i + 1]);
            if (high < 0 || low < 0 || high * 16 + low < 32 || high * 16 + low == 127) return false;
        }
        seats[seat - 1] = true;
        accounts[count++] = account;
        if (next == std::string::npos) return true;
        start = next + 1;
        if (start == roster.size()) return false;
    }
    return true;
}
inline bool Attach(std::vector<unsigned char>& jpeg, const std::string& roster) {
    if (!Valid(roster) || jpeg.size() < 2 || jpeg[0] != 0xff || jpeg[1] != 0xd8 ||
        jpeg.size() + sizeof(Signature) - 1 + roster.size() + 4 > 60000) return false;
    const size_t length = sizeof(Signature) - 1 + roster.size() + 2;
    std::vector<unsigned char> marker{0xff, 0xef, static_cast<unsigned char>(length >> 8), static_cast<unsigned char>(length)};
    marker.insert(marker.end(), Signature, Signature + sizeof(Signature) - 1);
    marker.insert(marker.end(), roster.begin(), roster.end());
    jpeg.insert(jpeg.begin() + 2, marker.begin(), marker.end());
    return true;
}
inline std::string Read(const unsigned char* jpeg, size_t size) {
    if (!jpeg || size < 2 || size > 60000 || jpeg[0] != 0xff || jpeg[1] != 0xd8) return {};
    std::string roster;
    bool found = false;
    size_t at = 2;
    while (at < size) {
        if (jpeg[at++] != 0xff) return {};
        while (at < size && jpeg[at] == 0xff) ++at;
        if (at == size) return {};
        const unsigned marker = jpeg[at++];
        if (marker == 0xda || marker == 0xd9) return roster;
        if (marker == 0x01 || (marker >= 0xd0 && marker <= 0xd7)) continue;
        if (marker == 0x00 || marker == 0xd8 || at + 2 > size) return {};
        const size_t length = size_t(jpeg[at]) * 256 + jpeg[at + 1];
        if (length < 2 || length > size - at) return {};
        if (marker == 0xef && length >= sizeof(Signature) + 1 &&
            std::memcmp(jpeg + at + 2, Signature, sizeof(Signature) - 1) == 0) {
            if (found) return {};
            found = true;
            const size_t payloadSize = length - sizeof(Signature) - 1;
            if (payloadSize > MaxSize) return {};
            roster.assign(reinterpret_cast<const char*>(jpeg + at + sizeof(Signature) + 1), payloadSize);
            if (!Valid(roster)) return {};
        }
        at += length;
    }
    return {};
}
}
