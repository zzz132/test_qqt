#include "relay_codec.h"
#include <cassert>
#include <chrono>
#include <cstdlib>
#include <iomanip>
#include <iostream>
#include <sstream>
#include <string>
#ifdef _WIN32
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#endif

using namespace QqtRelayCodec;
static Bytes Hex(const std::string& value) {
    if (value == "-") return {};
    if (value.empty() || value.size() % 2 || value.size() > 2048) throw "invalid hex size";
    Bytes out;
    for (size_t i = 0; i < value.size(); i += 2) {
        unsigned byte = 0;
        for (size_t n = 0; n < 2; ++n) {
            const char c = value[i + n];
            unsigned digit;
            if (c >= '0' && c <= '9') digit = unsigned(c - '0');
            else if (c >= 'a' && c <= 'f') digit = unsigned(c - 'a') + 10;
            else throw "invalid hex digit";
            byte = byte * 16 + digit;
        }
        out.push_back(static_cast<uint8_t>(byte));
    }
    return out;
}
static std::string Hex(const Bytes& data) {
    if (data.empty()) return "-";
    constexpr char digits[] = "0123456789abcdef";
    std::string out;
    for (auto byte : data) { out += digits[byte >> 4]; out += digits[byte & 15]; }
    return out;
}
static void Bounds() {
    Bytes out{1,2,3};
    assert(!EncodeRelayCodec(nullptr, 40, out) && out.empty());
    assert(!DecodeRelayCodec(nullptr, 1, 40, out) && out.empty());
    const Bytes cases[] = {{128}, {128,0}, {128,1}, {0}, {127,1}, {0,1,255,1}};
    for (const auto& bad : cases) {
        out = {1,2,3};
        assert(!Detail::Unpack(bad.data(), bad.size(), 40, out) && out.empty());
    }
    const Bytes valid{0,7,128,1};
    assert(Detail::Unpack(valid.data(), valid.size(), 4, out) && out == Bytes({7,7,7,7}));
    assert(!Detail::Unpack(valid.data(), valid.size(), 3, out) && out.empty());
    auto tail = valid; tail.push_back(0); tail.push_back(8);
    assert(!Detail::Unpack(tail.data(), tail.size(), 4, out) && out.empty());
    assert(!DecodeRelayCodec(valid.data(), valid.size(), 1025, out) && out.empty());
}
static void RejectMutations(const Bytes& native, const Bytes& packed) {
    for (size_t offset : {size_t(0), size_t(7), size_t(9), size_t(13), size_t(15), size_t(17), size_t(18), size_t(20), native.size()-1}) {
        Bytes bad = native, output{1}; bad[offset] ^= 128;
        assert(!EncodeRelayCodec(bad.data(), bad.size(), output) && output.empty());
    }
    Bytes formatted;
    assert(Detail::Unpack(packed.data(), packed.size(), native.size(), formatted));
    for (size_t offset : {size_t(0), size_t(7), size_t(9), size_t(13), size_t(15), size_t(17), size_t(18), size_t(20), native.size()-1}) {
        Bytes bad = formatted, output{1}; bad[offset] ^= 128; bad = Detail::Pack(bad);
        assert(!DecodeRelayCodec(bad.data(), bad.size(), native.size(), output) && output.empty());
    }
}
#ifdef _WIN32
static uint64_t CPUTime() {
    FILETIME creation{}, exit{}, kernel{}, user{};
    if (!GetProcessTimes(GetCurrentProcess(), &creation, &exit, &kernel, &user)) throw "CPU clock unavailable";
    return (uint64_t(kernel.dwHighDateTime) << 32 | kernel.dwLowDateTime) +
           (uint64_t(user.dwHighDateTime) << 32 | user.dwLowDateTime);
}
static int Benchmark(const char* iterationsText) {
    char* end = nullptr;
    const unsigned long iterations = std::strtoul(iterationsText, &end, 10);
    if (!end || *end || !iterations || iterations > 1000000) throw "invalid iterations";
    std::string nativeHex, packedHex, extra;
    if (!(std::cin >> nativeHex >> packedHex) || (std::cin >> extra)) throw "one benchmark fixture required";
    const Bytes native = Hex(nativeHex), expected = Hex(packedHex);
    if (native.empty() || expected.empty()) throw "benchmark needs compressible input";
    const uint64_t cpuBefore = CPUTime();
    const auto wallBefore = std::chrono::steady_clock::now();
    for (unsigned long i = 0; i < iterations; ++i) {
        Bytes packed, restored;
        if (!EncodeRelayCodec(native.data(), native.size(), packed) || packed != expected ||
            !DecodeRelayCodec(packed.data(), packed.size(), native.size(), restored) || restored != native) throw "benchmark mismatch";
    }
    const uint64_t cpuAfter = CPUTime();
    const double wall = std::chrono::duration<double>(std::chrono::steady_clock::now()-wallBefore).count();
    std::cout << std::setprecision(12) << "{\"iterations\":" << iterations << ",\"original_bytes\":" << native.size()
              << ",\"packed_bytes\":" << expected.size() << ",\"cpu_seconds\":" << double(cpuAfter-cpuBefore)/10000000.0
              << ",\"wall_seconds\":" << wall << "}\n";
    return 0;
}
#endif
int main(int argc, char** argv) {
    try {
#ifdef _WIN32
        if (argc == 3 && std::string(argv[1]) == "--benchmark") return Benchmark(argv[2]);
#else
        (void)argv;
#endif
        if (argc != 1) throw "unexpected arguments";
        Bounds();
        std::string line;
        size_t count = 0;
        while (std::getline(std::cin, line)) {
            if (line.size() > 4200) throw "line too long";
            std::istringstream fields(line);
            std::string nativeHex, packedHex, extra;
            if (!(fields >> nativeHex >> packedHex) || (fields >> extra)) throw "invalid fixture";
            const Bytes native = Hex(nativeHex), goPacked = Hex(packedHex);
            if (native.empty()) throw "empty native fixture";
            Bytes cppPacked, decoded;
            const bool encoded = EncodeRelayCodec(native.data(), native.size(), cppPacked);
            if (encoded != !goPacked.empty() || cppPacked != goPacked) throw "Go/C++ encoder mismatch";
            if (encoded) {
                if (!count) RejectMutations(native, goPacked);
                if (!DecodeRelayCodec(goPacked.data(), goPacked.size(), native.size(), decoded) || decoded != native) throw "Go to C++ mismatch";
                Bytes alias = native;
                if (!EncodeRelayCodec(alias.data(), alias.size(), alias) || alias != cppPacked) throw "encode alias mismatch";
                if (!DecodeRelayCodec(alias.data(), alias.size(), native.size(), alias) || alias != native) throw "decode alias mismatch";
                for (size_t n = 0; n < goPacked.size(); ++n) {
                    Bytes rejected{9};
                    if (DecodeRelayCodec(goPacked.data(), n, native.size(), rejected) || !rejected.empty()) throw "truncated accepted";
                }
                auto withTail = goPacked; withTail.push_back(0); withTail.push_back(1);
                if (DecodeRelayCodec(withTail.data(), withTail.size(), native.size(), decoded)) throw "tail accepted";
            }
            std::cout << Hex(cppPacked) << '\n';
            ++count;
        }
        if (!count) throw "empty fixtures";
        std::cerr << "PASS standalone codec fixtures=" << count << '\n';
        return 0;
    } catch (const char* error) { std::cerr << "FAIL " << error << '\n'; return 1; }
}
