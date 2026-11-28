#include "hooks.h"
#include <cstdio>
#include <fstream>
#include <string>

static std::string Hex(const unsigned char* value, size_t size) {
    std::string result;
    constexpr char digits[] = "0123456789abcdef";
    for (size_t index = 0; index < size; ++index) {
        result.push_back(digits[value[index] >> 4]);
        result.push_back(digits[value[index] & 15]);
    }
    return result;
}

int main(int argc, char** argv) {
    using namespace QqtAdventureSecurity;
    SessionMaterial material{};
    material.magic = 0x31415351;
    material.uin = 1000001;
    for (size_t i = 0; i < 32; ++i) material.key[i] = static_cast<unsigned char>(i);
    for (size_t i = 0; i < 16; ++i) material.identity[i] = static_cast<unsigned char>(i + 1);
    constexpr unsigned char original[]{0x00,0x0f,0x42,0x41,0x11,0x22,0x33,0x44,0x00,0x12,0x78,0x11,0,0,
        0x00,0x16,0x00,0x00,0x30,0x39,0x00,0x00,0x06,0x6a,0x00,0x00,0x06,0x42};
    unsigned char payload[0x800]{};
    auto reset = [&]() { std::memcpy(payload, original, sizeof(original)); return static_cast<uint32_t>(sizeof(original)); };
    Adapter adapter;
    uint32_t length = reset();
    if (!adapter.Rewrite(payload, &length, 7) || length != sizeof(original) || std::memcmp(payload, original, length)) return 1;
    if (!adapter.SetSession(material)) return 2;
    adapter.BeginFirst(11,1600);
    adapter.Begin(19,1601);
    if (!adapter.Rewrite(payload, &length, 7) || length != 83 || payload[10] != 0x78 || payload[11] != 0xa1 || payload[9] != 73) return 3;
    constexpr char expected[] = "010102030405060708090a0b0c0d0e0f1000070000000b00000013000006410000000000000001e7aee36077ac192699695bf20aa2ab822d3e6d49fe2d4ddbddff0c5119ba";
    if (Hex(payload + 14, length - 14) != expected) return 4;
    const auto fixture = Hex(payload, length);
    // Repeating the local bridge must keep the current stage and counter.
    if (!adapter.SetSession(material)) return 5;
    length = reset();
    if (!adapter.Rewrite(payload, &length, 7) || payload[52] != 2) return 6;
    adapter.BeginFirst(25,1700);
    length = reset();
    if (!adapter.Rewrite(payload, &length, 8) || payload[52] != 3) return 7;
    adapter.End();
    length = reset();
    if (adapter.Rewrite(payload, &length, 8) || length != 0) return 8;
    auto inconsistent = material;
    inconsistent.identity[15] ^= 1;
    if (adapter.SetSession(inconsistent)) return 15;
    inconsistent.identity[15] ^= 1;
    inconsistent.key[0] ^= 1;
    if (adapter.SetSession(inconsistent)) return 9;
    inconsistent.identity[15] ^= 1;
    if (!adapter.SetSession(inconsistent)) return 10;
    adapter.BeginFirst(26,1701);
    length = reset();
    if (!adapter.Rewrite(payload, &length, 8) || payload[52] != 1) return 11;
    // A malformed matching schema is dropped; unrelated schemas pass through.
    length = reset(); payload[8] = 1;
    if (adapter.Rewrite(payload, &length, 8) || length != 0) return 12;
    length = reset(); payload[10] = 0xbd; payload[11] = 0x0f;
    if (!adapter.Rewrite(payload, &length, 8) || length != sizeof(original)) return 13;
    if (argc == 2) {
        const auto first = FirstStub(0x100000,0x300000,0x400000);
        const auto next = NextStub(0x110000,0x310000,0x410000);
        const auto send = SendStub(0x120000,0x320000,0x420000,0x430000);
        std::ofstream file(argv[1], std::ios::binary);
        file << "{\"request_play_hex\":\"" << fixture << "\",\"first_stub\":\"" << Hex(first.data(),first.size())
            << "\",\"next_stub\":\"" << Hex(next.data(),next.size()) << "\",\"send_stub\":\"" << Hex(send.data(),send.size()) << "\"}";
        if (!file) return 14;
    }
    SecureZeroMemory(&material,sizeof(material));
    SecureZeroMemory(&inconsistent,sizeof(inconsistent));
    std::puts("Native post-TDR adapter passed: Go fixture, persistent login counter, stage/match changes, idempotent bridge, rotation, and fail-closed rejection.");
    return 0;
}
