#pragma once
#include <algorithm>

// Logical bounds match QQTSpectator: header/exit above, status below.
// The game and its native input transform remain 800x600.
namespace QqtSpectatorViewport {
inline constexpr float Left = 8, Top = 34, Width = 784, Height = 544;
struct Content { int x, y, width, height; };
struct Rect { float left, top, right, bottom; };

inline Content CheckedContent(const int* bounds) {
    if (!bounds || bounds[0] < 0 || bounds[1] < 0 ||
        bounds[2] <= 0 || bounds[3] <= 0 ||
        bounds[2] > 600 || bounds[3] > 520 ||
        bounds[0] > 600 - bounds[2] || bounds[1] > 520 - bounds[3])
        return {0, 0, 600, 520};
    return {bounds[0], bounds[1], bounds[2], bounds[3]};
}

inline Rect Fit(int x, int y, int width, int height, int sourceWidth, int sourceHeight) {
    if (width <= 0 || height <= 0 || sourceWidth <= 0 || sourceHeight <= 0)
        return {0, 0, 0, 0};
    // Fit once in the native logical coordinate system. The outer ScaleArea
    // already preserves 800:600 and centers the whole UI on wide displays.
    const float scale = std::min(Width / sourceWidth, Height / sourceHeight);
    const float w = sourceWidth * scale, h = sourceHeight * scale;
    const float left = Left + (Width - w) * .5f;
    const float top = Top + (Height - h) * .5f;
    return {x + left * width / 800.f, y + top * height / 600.f,
            x + (left + w) * width / 800.f, y + (top + h) * height / 600.f};
}
}
