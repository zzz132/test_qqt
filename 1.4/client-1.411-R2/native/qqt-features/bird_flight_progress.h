#pragma once
#include <algorithm>
#include <array>
#include <cstdint>

// The retail dispatcher stores integer progress, but adds elapsed*5*0.04f
// before _ftol on EVERY frame. 3/4 ms frames therefore advance zero pixels.
// Its existing scene clock and launch timestamp retain the lost fraction.
namespace qqt_bird_flight {
constexpr uintptr_t kConversionCall = 0x5e25d9;
constexpr uintptr_t kConversion = 0x6200ce;
constexpr uintptr_t kDropCall = 0x5e26bd;
constexpr uintptr_t kDropFactory = 0x5cb79a;
constexpr uintptr_t kDropRemove = 0x5e270d;
constexpr uintptr_t kDispatcherVTable = 0x7a361c;
constexpr unsigned kMillisecondsPerPixel = 5; // intended 200 world pixels/s

inline int progress(uint32_t now, uint32_t launched, int elapsed,
                    int current, int nativeResult) {
    if (elapsed <= 0 || elapsed > 150 || current < 0 || current > 32767)
        return nativeResult;
    const uint32_t age = now - launched; // includes a real DWORD rollover
    if (age > 0x7fffffffu) return nativeResult; // inconsistent restored clock
    const uint32_t desired = age / kMillisecondsPerPixel;
    if (desired < static_cast<unsigned>(current)) return nativeResult;
    // The workbook hook can split one frame into several <=100 ms calls,
    // all observing the final scene clock. Bound each call's progress so it
    // cannot skip native 40-pixel drop columns while catching up that frame.
    const unsigned limit = static_cast<unsigned>(current) +
        (static_cast<unsigned>(elapsed) + kMillisecondsPerPixel - 1) /
            kMillisecondsPerPixel;
    return static_cast<int>(std::min(desired, std::min(limit, 32767u)));
}

// Replaces only the first _ftol call in 5E259D, not the later Y conversion.
// Run the real CRT conversion first (including its x87 pop), save flags and
// every register, let stdcall callback edit saved EAX, then restore and RET.
// pushad layout: EDI, ESI, EBP, ESP, EBX, EDX, ECX, EAX, followed by EFLAGS.
inline std::array<unsigned char, 18> conversionStub(uint32_t address,
                                                  uint32_t callback) {
    std::array<unsigned char, 18> code{{
        0xe8,0,0,0,0, 0x9c,0x60,0x54,0xb8,0,0,0,0,
        0xff,0xd0,0x61,0x9d,0xc3}};
    const uint32_t displacement = static_cast<uint32_t>(kConversion) - address - 5;
    for (unsigned i=0; i<4; ++i) {
        code[1+i] = static_cast<unsigned char>(displacement >> (8*i));
        code[9+i] = static_cast<unsigned char>(callback >> (8*i));
    }
    return code;
}

// At the factory call, [EBP+8] points to the matched six-byte target.
// If blocked, discard the return address and the factory's two stack
// arguments, then use the native list removal path and keep iterating.
inline std::array<unsigned char, 34> dropStub(uint32_t address, uint32_t callback) {
    std::array<unsigned char, 34> code{{
        0x9c,0x60,0xff,0x75,0x08,0xb8,0,0,0,0,0xff,0xd0,
        0x84,0xc0,0x74,0x07,0x61,0x9d,0xe9,0,0,0,0,
        0x61,0x9d,0x8d,0x64,0x24,0x0c,0xe9,0,0,0,0}};
    const uint32_t factory = static_cast<uint32_t>(kDropFactory) - address - 23;
    const uint32_t remove = static_cast<uint32_t>(kDropRemove) - address - 34;
    for (unsigned i=0; i<4; ++i) {
        code[6+i] = static_cast<unsigned char>(callback >> (8*i));
        code[19+i] = static_cast<unsigned char>(factory >> (8*i));
        code[30+i] = static_cast<unsigned char>(remove >> (8*i));
    }
    return code;
}
} // namespace qqt_bird_flight
