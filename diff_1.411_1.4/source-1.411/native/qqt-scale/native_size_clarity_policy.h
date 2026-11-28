#pragma once
#include "scale_math.h"

// Explicit presentation evidence. Unknown/legacy callers retain the existing
// filter. Client dimensions are physical pixels, never a saved size preference
// or a DPI-scaled logical window size.
struct FrameClarityOutput {
    int clientWidth = 0, clientHeight = 0;
    int logicalWidth = 0, logicalHeight = 0;
    bool windowed = false;
    bool wholeClient = false;
    bool physicalPixels = false;
};
inline bool NativeSizeClarityBypass(const FrameClarityOutput& output,
                                  unsigned sourceWidth, unsigned sourceHeight,
                                  ScaleArea area) {
    return output.windowed && output.wholeClient && output.physicalPixels &&
        output.clientWidth == 800 && output.clientHeight == 600 &&
        output.logicalWidth == 800 && output.logicalHeight == 600 &&
        sourceWidth == 800 && sourceHeight == 600 &&
        area.x == 0 && area.y == 0 && area.width == 800 && area.height == 600;
}
