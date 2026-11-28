#pragma once
#include <cstdint>

namespace qqt_practice_health {
// Client 5AAC4A/5AA910 consume a signed WORD, even though the C++/vtable
// argument occupies a DWORD. Compare exactly what the original will write.
// Do not decode stats+2FC here: its legacy clamp is an established mechanic.
inline int nativeSetValue(int value) {
    const auto bits = static_cast<std::uint32_t>(value) & 0xffffu;
    return bits < 0x8000u ? static_cast<int>(bits) : static_cast<int>(bits) - 0x10000;
}
inline int nativeSigned32(std::uint32_t bits) {
    return bits < 0x80000000u ? static_cast<int>(bits)
        : static_cast<int>(static_cast<std::int64_t>(bits) - 0x100000000LL);
}
inline bool blocksResult(int current, int value, int maximum) {
    const int clamped = value < maximum ? value : maximum;
    return current > 0 && clamped < current;
}
inline bool blocksSet(int current, int value, int maximum) {
    return blocksResult(current, nativeSetValue(value), maximum);
}
inline bool blocksAdd(int current, int value, int maximum) {
    return value < 0 || blocksResult(current, nativeSigned32(static_cast<std::uint32_t>(current) +
        static_cast<std::uint32_t>(value)), maximum);
}
inline bool blocksSubtract(int current, int value, int maximum) {
    return value > 0 || blocksResult(current, nativeSigned32(static_cast<std::uint32_t>(current) -
        static_cast<std::uint32_t>(value)), maximum);
}
} // namespace qqt_practice_health
