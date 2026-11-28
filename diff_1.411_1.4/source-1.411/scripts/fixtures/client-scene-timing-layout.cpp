// Offline constants only: compile against the exact x86 native include root,
// then read qqtOfflineLayout from the PE; never load or execute this helper.
#define NOMINMAX
#define WIN32_LEAN_AND_MEAN
#include <cstddef>
#include <cstdint>
#include <type_traits>
#include "practice_frame_timing.h"
#include "../qqt-features/match_start.h"

using Frame = qqt_practice_frame_timing::State;
using Match = QqtMatchStart::State;
static_assert(sizeof(void*) == 4, "Requires production x86 target");
static_assert(std::is_standard_layout<Frame>::value, "Frame offsetof contract");
static_assert(std::is_standard_layout<Match>::value, "Match offsetof contract");
static_assert(sizeof(Frame) == 112 && alignof(Frame) == 8 &&
    offsetof(Frame, enabled) == 0 && offsetof(Frame, uiThread) == 4 &&
    offsetof(Frame, frameMs) == 12 && offsetof(Frame, frequency) == 24 &&
    offsetof(Frame, fps) == 40, "Reader frame layout changed");
static_assert(sizeof(Match) == 24 && sizeof(std::string) == 12 &&
    offsetof(Match, game) == 12 && offsetof(Match, map) == 16 &&
    offsetof(Match, phase) == 20, "Reader match scalar suffix changed");

extern "C" __declspec(dllexport) const uint32_t qqtOfflineLayout[] = {
    0x314c4651, 1, sizeof(void*), sizeof(Frame), alignof(Frame),
    offsetof(Frame, enabled), offsetof(Frame, periodRequested),
    offsetof(Frame, uiThread), offsetof(Frame, originMs), offsetof(Frame, frameMs),
    offsetof(Frame, origin), offsetof(Frame, frequency), offsetof(Frame, deadline),
    offsetof(Frame, fps), offsetof(Frame, remainder), offsetof(Frame, original),
    offsetof(Frame, timer), offsetof(Frame, lastElapsed), offsetof(Frame, trace),
    offsetof(Frame, statsStart), offsetof(Frame, previousFrame),
    offsetof(Frame, minInterval), offsetof(Frame, maxInterval), offsetof(Frame, frames),
    sizeof(Match), alignof(Match), sizeof(std::string), offsetof(Match, nonce),
    offsetof(Match, game), offsetof(Match, map), offsetof(Match, phase),
    qqt_practice_frame_timing::kTickSlot, qqt_practice_frame_timing::kFrameCall,
    qqt_practice_frame_timing::kFrameEnd,
};
