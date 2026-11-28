#pragma once

struct ScaleArea { int x, y, width, height; };
// Fit the original scene without changing its aspect ratio. Rendering, saved
// tiles and mouse input share the same centered rectangle; bars are outside it.
inline ScaleArea FitScaleArea(int width, int height, int logicalWidth, int logicalHeight) {
    if (width <= 0 || height <= 0 || logicalWidth <= 0 || logicalHeight <= 0)
        return {0, 0, width, height};
    int w = width, h = height;
    if (static_cast<long long>(width) * logicalHeight > static_cast<long long>(height) * logicalWidth)
        w = static_cast<int>(static_cast<long long>(height) * logicalWidth / logicalHeight);
    else
        h = static_cast<int>(static_cast<long long>(width) * logicalHeight / logicalWidth);
    return {(width-w)/2, (height-h)/2, w, h};
}
#include <cstdint>

// Floor, not truncation toward zero: positions just outside the window must
// remain negative, rather than becoming clickable at logical pixel zero.
inline int ScaleCoordinate(int value, int logical, int actual) {
    if (logical <= 0 || actual <= 0) return value;
    // Match the GPU's pixel-center sampling, including fractional/downscales.
    int64_t n = (int64_t(value) * 2 + 1) * logical;
    int64_t divisor = int64_t(actual) * 2;
    int64_t q = n / divisor;
    if (n < 0 && n % divisor) --q;
    return int(q);
}
