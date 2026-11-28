// Real-config and real-pacing checks for the login FPS cap.
//
// This executable does not call install(): that path patches a live Client.exe
// at fixed RVAs. It exercises the same configuredFramesPerSecond() reader and
// the same waitFrame() QPC waitable-timer loop used by the game.
#define WIN32_LEAN_AND_MEAN
#include "practice_frame_timing.h"
#include <cstdio>
#include <cstdlib>

namespace timing = qqt_practice_frame_timing;

static void check(bool ok, const char* message) {
    if (!ok) {
        std::fprintf(stderr, "FAIL: %s\n", message);
        std::exit(1);
    }
}

static void writeValue(const wchar_t* path, const wchar_t* value) {
    WritePrivateProfileStringW(L"options", L"showroomtrick", L"1", path);
    check(WritePrivateProfileStringW(L"options", L"limitfps", value, path) != FALSE,
          "write temporary limitfps");
    WritePrivateProfileStringW(nullptr, nullptr, nullptr, path);
}

static unsigned readCase(const wchar_t* path, const wchar_t* value, unsigned expected,
                         const char* label) {
    writeValue(path, value);
    const unsigned actual = timing::configuredFramesPerSecond(path);
    std::printf("config %-12s -> %u (expected %u)\n", label, actual, expected);
    check(actual == expected, label);
    return actual;
}

struct Pacing {
    double hz = 0;
    double minUs = 0, maxUs = 0;
    unsigned frames = 0;
    bool highResolutionTimer = false;
};

static Pacing measure(unsigned fps, int64_t frequency) {
    timing::state.enabled = true;
    timing::state.periodRequested = timeBeginPeriod(1) == TIMERR_NOERROR;
    timing::state.originMs = timing::state.frameMs = 0;
    timing::state.origin = 0;
    timing::state.frequency = frequency;
    timing::state.deadline = 0;
    timing::state.fps = fps;
    timing::state.remainder = 0;
    timing::state.original = nullptr;
    timing::state.timer = CreateWaitableTimerExW(nullptr, nullptr, 0x00000002u,
                                                 TIMER_MODIFY_STATE | SYNCHRONIZE);
    LARGE_INTEGER start{}, previous{};
    check(QueryPerformanceCounter(&start) != FALSE, "start QPC");
    previous = start;
    bool havePrevious = false;
    double minUs = 1e30, maxUs = 0;
    unsigned intervals = 0;
    const double seconds = 0.8;
    for (;;) {
        LARGE_INTEGER before{};
        check(QueryPerformanceCounter(&before) != FALSE, "frame QPC");
        timing::waitFrame(before.QuadPart);
        LARGE_INTEGER after{};
        check(QueryPerformanceCounter(&after) != FALSE, "after QPC");
        if (havePrevious) {
            const double us = double(after.QuadPart - previous.QuadPart) * 1000000.0 /
                              double(frequency);
            if (us < minUs) minUs = us;
            if (us > maxUs) maxUs = us;
            ++intervals;
        }
        previous = after;
        havePrevious = true;
        if (double(after.QuadPart - start.QuadPart) / double(frequency) >= seconds) break;
    }
    Pacing result;
    result.frames = intervals + 1;
    result.minUs = intervals ? minUs : 0;
    result.maxUs = intervals ? maxUs : 0;
    result.highResolutionTimer = timing::state.timer != nullptr;
    const double elapsed = double(previous.QuadPart - start.QuadPart) / double(frequency);
    result.hz = elapsed > 0 ? intervals / elapsed : 0;
    timing::releaseTimer();
    std::printf("pacing %3u fps -> %.2f Hz frames=%u interval_us=%.0f..%.0f highres=%d\n",
                fps, result.hz, result.frames, result.minUs, result.maxUs,
                result.highResolutionTimer ? 1 : 0);
    return result;
}

int main() {
    wchar_t path[MAX_PATH]{};
    wchar_t tempPath[MAX_PATH]{};
    check(GetTempPathW(MAX_PATH, tempPath) != 0, "temp path");
    check(GetTempFileNameW(tempPath, L"fps", 0, path) != 0, "temp ini");
    DeleteFileW(path);

    readCase(path, L"64", 64, "64");
    readCase(path, L"128", 128, "128");
    readCase(path, L"256", 256, "256");
    readCase(path, L"512", 128, "512 retired");
    readCase(path, L"45", timing::kDefaultFramesPerSecond, "45 retired");
    readCase(path, L"60", timing::kDefaultFramesPerSecond, "60 retired");
    readCase(path, L"144", timing::kDefaultFramesPerSecond, "144 retired");
    readCase(path, L"300", timing::kDefaultFramesPerSecond, "300 retired");
    readCase(path, L"100", timing::kDefaultFramesPerSecond, "invalid");
    readCase(path, L"0", timing::kDefaultFramesPerSecond, "zero");
    readCase(path, L"abc", timing::kDefaultFramesPerSecond, "non-numeric");
    // The independent pump is one explicit switch. Retired smooth/unlimited
    // modes and an arbitrary Hz cannot select it.
    check(timing::migrateOperationMode(1, 1024) == 1 && timing::migrateOperationMode(0, 1024) == 0 &&
          timing::migrateOperationMode(2, 0) == 0 && timing::migrateOperationMode(-1, 1024) == 0,
          "only the explicit on value enables the independent pump");
    check(timing::migrateOperationPolicy(1) == 0 && timing::migrateOperationPolicy(0) == 0,
          "old render-priority policy cannot be selected");
    check(timing::operationApiAllows(0) && timing::operationApiAllows(1) &&
          !timing::operationApiAllows(2) && !timing::operationApiAllows(1024),
          "native bridge accepts the switch only, never a retired mode or raw Hz");
    check(timing::highResolutionClockEnabled(1) && timing::highResolutionClockEnabled(2) &&
          timing::highResolutionClockEnabled(0), "shared clock stays enabled even for historical explicit zero");
    WritePrivateProfileStringW(L"Timing", L"localOperationHz", L"1024", path);
    WritePrivateProfileStringW(L"Timing", L"localOperationMode", L"2", path);
    WritePrivateProfileStringW(L"Timing", L"localOperationPolicy", L"1", path);
    WritePrivateProfileStringW(nullptr, nullptr, nullptr, path);
    check(timing::configuredOperationMode(path) == 0 && timing::configuredOperationPolicy(path) == 0,
          "legacy-only operation settings stay off until local1024Enabled is 1");
    WritePrivateProfileStringW(L"Timing", L"local1024Enabled", L"1", path);
    WritePrivateProfileStringW(nullptr, nullptr, nullptr, path);
    check(timing::configuredOperationMode(path) == 1,
          "the explicit key alone enables the independent pump");
    WritePrivateProfileStringW(L"Timing", L"local1024Enabled", L"0", path);
    WritePrivateProfileStringW(nullptr, nullptr, nullptr, path);
    check(timing::configuredOperationMode(path) == 0, "an explicit zero turns it back off");
    WritePrivateProfileStringW(L"options", L"limitfps", nullptr, path);
    WritePrivateProfileStringW(nullptr, nullptr, nullptr, path);
    const unsigned missing = timing::configuredFramesPerSecond(path);
    std::printf("config missing      -> %u (expected %u)\n", missing, timing::kDefaultFramesPerSecond);
    check(missing == timing::kDefaultFramesPerSecond, "missing limitfps retains this composition's reviewed fallback");
    DeleteFileW(path);

    check(timing::effectiveFrameCap(256, timing::FrameScope::Competitive) == 128 && timing::effectiveFrameCap(64, timing::FrameScope::Competitive) == 64 && timing::effectiveFrameCap(256, timing::FrameScope::Adventure) == 256, "competitive cap overrides and adventure restores preference");
    check(timing::effectiveFrameCap(256, timing::FrameScope::Interface) == 128 &&
          timing::effectiveFrameCap(64, timing::FrameScope::Interface) == 64 &&
          timing::effectiveFrameCap(128, timing::FrameScope::Interface) == 128,
          "all interfaces cap at 128 and preserve lower preference");
    LARGE_INTEGER frequency{};
    check(QueryPerformanceFrequency(&frequency) != FALSE && frequency.QuadPart > 0,
          "QPC frequency");
    const Pacing p64 = measure(64, frequency.QuadPart);
    const Pacing p128 = measure(128, frequency.QuadPart);
    const Pacing p256 = measure(256, frequency.QuadPart);
    const Pacing p512 = measure(timing::migrateFramesPerSecond(512), frequency.QuadPart);
    check(p64.hz > 57.6 && p64.hz < 70.4, "64 cap within ten percent");
    check(p128.hz > 115.2 && p128.hz < 140.8, "128 cap within ten percent");
    check(p256.hz > 230.4 && p256.hz < 281.6, "256 cap within ten percent");
    check(p512.hz > 115.2 && p512.hz < 140.8, "retired 512 uses 128 cadence");
    check(p64.hz < p128.hz * 0.75, "64 is clearly below 128");
    check(p128.hz < p256.hz * 0.75, "128 is clearly below 256");
    check(p512.hz < p256.hz * 0.75, "retired 512 is below 256");
    check(p256.frames > p128.frames && p128.frames > p64.frames,
          "frame counts increase with the selected cap");
    // 256 is a fixed target. This process never asks the display helper for a
    // refresh rate; the host display refresh therefore cannot alter the cap.
    puts("PASS: stored 64/128/256 choices, retired 512 fallback, adventure-only input pump, real-clock default");
    return 0;
}
