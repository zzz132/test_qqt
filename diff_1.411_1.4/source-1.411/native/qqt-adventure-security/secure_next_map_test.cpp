#include "secure_next_map.h"
#include <cstdio>
#include <string>

static std::string Hex(const std::vector<unsigned char>& value) {
    std::string result;
    constexpr char digits[] = "0123456789abcdef";
    for (const auto byte : value) {
        result.push_back(digits[byte >> 4]);
        result.push_back(digits[byte & 15]);
    }
    return result;
}

int main() {
    using namespace QqtAdventureSecurity;
    Context context;
    context.uin = 1000001;
    context.clientTag = 0x11223344;
    context.room = 7;
    context.game = 11;
    context.stage = 19;
    context.map = 1601;
    std::array<unsigned char, 32> key{};
    for (size_t index = 0; index < context.session.size(); ++index) context.session[index] = static_cast<unsigned char>(index + 1);
    for (size_t index = 0; index < key.size(); ++index) key[index] = static_cast<unsigned char>(index);
    constexpr std::array<unsigned char, PayloadSize> original{
        0x00, 0x16, 0x00, 0x00, 0x30, 0x39, 0x00, 0x00, 0x06, 0x6a, 0x00, 0x00, 0x06, 0x42};
    std::vector<unsigned char> body;
    if (!Seal(context, 1, key, original, body)) return 1;
    // This vector is also asserted by the Go server test.
    constexpr char expected[] = "010102030405060708090a0b0c0d0e0f1000070000000b00000013000006410000000000000001e7aee36077ac192699695bf20aa2ab822d3e6d49fe2d4ddbddff0c5119ba";
    if (Hex(body) != expected) { std::printf("cross-language mismatch: %s\n", Hex(body).c_str()); return 2; }
    std::array<unsigned char, PayloadSize> restored{};
    uint64_t sequence = 0;
    if (!Open(context, key, body, restored, sequence) || restored != original || sequence != 1) return 3;
    for (size_t index = 0; index < body.size(); ++index) {
        auto bad = body;
        bad[index] ^= 1;
        if (Open(context, key, bad, restored, sequence) || sequence != 0) return 4;
    }
    auto other = context;
    ++other.clientTag;
    if (Open(other, key, body, restored, sequence)) return 5;
    if (Seal(context, 0, key, original, body)) return 6;
    std::printf("AES-256-GCM native/Go vector matched; all 69-byte mutations and context/zero-counter rejection passed.\n");
    return 0;
}
