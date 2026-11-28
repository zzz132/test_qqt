#define WIN32_LEAN_AND_MEAN
#include "display_refresh_rate.h"
#include <algorithm>
#include <array>
#include <cstdio>
#include <cstdlib>

namespace display = qqt_display_refresh;
static unsigned checks = 0;
static void check(bool condition, const char* label) {
    ++checks;
    if (!condition) { std::fprintf(stderr, "FAIL: %s\n", label); std::exit(1); }
}
int main() {
    for (display::Rate invalid : {display::Rate{0,1}, {1,1}, {60,0}, {19,1}, {2001,1}, {UINT32_MAX,UINT32_MAX}}) {
        check(!display::valid(invalid), "invalid or unspecified display rate rejected");
        const auto fallback = display::reduced(invalid);
        check(fallback.numerator == 60 && fallback.denominator == 1, "safe 60 Hz fallback");
    }
    const auto fraction = display::reduced({120000,2002});
    check(fraction.numerator == 60000 && fraction.denominator == 1001, "fractional display rate retained exactly");
    for (display::Rate rate : {display::Rate{60,1}, {64,1}, {128,1}, {144,1}, {165,1}, {240,1}, {256,1}, {360,1}, {60000,1001}, {240000,1001}}) {
        rate = display::reduced(rate);
        check(display::valid(rate), "valid common display cadence");
        for (uint64_t frequency : {1000000ull,10000000ull,3579545ull,123456789ull}) {
            const auto period = display::period(frequency, rate);
            uint64_t ticks = 0, remainder = 0;
            for (uint32_t frame = 0; frame < rate.numerator; ++frame) {
                ticks += period.ticks;
                remainder += period.remainder;
                if (remainder >= rate.numerator) { ++ticks; remainder -= rate.numerator; }
            }
            check(ticks == frequency * rate.denominator && remainder == 0,
                  "rational cadence accumulates exact time without truncation drift");
        }
    }
    check(display::period(UINT64_MAX, {60000,1001}).ticks > 0, "large frequency avoids multiplication overflow");
    LARGE_INTEGER frequency{}, before{}, after{};
    check(QueryPerformanceFrequency(&frequency) && frequency.QuadPart > 0, "real QPC available");
    const HMONITOR monitor = display::currentMonitor(GetCurrentThreadId());
    unsigned source = 0;
    display::Rate rate;
    std::array<uint64_t,32> costs{};
    for (auto& us : costs) {
        QueryPerformanceCounter(&before);
        rate = display::query(monitor, &source);
        QueryPerformanceCounter(&after);
        us = uint64_t(after.QuadPart-before.QuadPart)*1000000u/uint64_t(frequency.QuadPart);
        check(display::valid(rate), "actual monitor query gives a safe cadence");
    }
    std::sort(costs.begin(), costs.end());
    check(source == 1 || source == 2, "actual display API succeeds; fallback alone is not detection evidence");
    std::printf("{\"passed\":true,\"checks\":%u,\"actual_numerator\":%u,\"actual_denominator\":%u,"
                "\"query_source\":%u,\"query_median_us\":%llu,\"query_max_us\":%llu,\"game_started\":false}\n",
        checks, rate.numerator, rate.denominator, source,
        static_cast<unsigned long long>(costs[16]), static_cast<unsigned long long>(costs[31]));
}
