#pragma once
#include <windows.h>
#include <cstdint>
#include <cwchar>

// Read-only display information. No display-mode changes, VSync changes,
// engine calls, input, or extra game thread are involved.
namespace qqt_display_refresh {
struct Rate { uint32_t numerator = 60, denominator = 1; };
inline bool valid(Rate rate) {
    return rate.numerator && rate.denominator &&
        uint64_t(rate.numerator) >= uint64_t(rate.denominator) * 20 &&
        uint64_t(rate.numerator) <= uint64_t(rate.denominator) * 2000;
}
inline Rate reduced(Rate rate) {
    if (!valid(rate)) return {};
    uint32_t a = rate.numerator, b = rate.denominator;
    while (b) { const uint32_t remainder = a % b; a = b; b = remainder; }
    return {rate.numerator / a, rate.denominator / a};
}
struct WindowChoice { HWND window = nullptr; uint64_t area = 0; };
inline BOOL CALLBACK chooseWindow(HWND window, LPARAM parameter) {
    if (!IsWindowVisible(window) || GetWindow(window, GW_OWNER)) return TRUE;
    RECT bounds{};
    if (!GetClientRect(window, &bounds) || bounds.right <= 0 || bounds.bottom <= 0) return TRUE;
    auto& choice = *reinterpret_cast<WindowChoice*>(parameter);
    const uint64_t area = uint64_t(bounds.right) * uint64_t(bounds.bottom);
    if (area > choice.area) { choice.window = window; choice.area = area; }
    return TRUE;
}
inline HMONITOR currentMonitor(DWORD thread) {
    WindowChoice choice;
    if (thread) EnumThreadWindows(thread, &chooseWindow, reinterpret_cast<LPARAM>(&choice));
    if (choice.window) return MonitorFromWindow(choice.window, MONITOR_DEFAULTTONEAREST);
    const POINT origin{};
    return MonitorFromPoint(origin, MONITOR_DEFAULTTOPRIMARY);
}
inline Rate query(HMONITOR monitor, unsigned* method = nullptr) {
    if (method) *method = 0;
    MONITORINFOEXW info{};
    info.cbSize = sizeof(info);
    if (!monitor || !GetMonitorInfoW(monitor, reinterpret_cast<MONITORINFO*>(&info))) return {};
    // Active paths only. Fixed bounds avoid allocating in the frame loop;
    // topology changes/oversized tables use the documented DEVMODE fallback.
    DISPLAYCONFIG_PATH_INFO paths[32]{};
    DISPLAYCONFIG_MODE_INFO modes[64]{};
    UINT32 pathCount = 32, modeCount = 64;
    if (QueryDisplayConfig(QDC_ONLY_ACTIVE_PATHS, &pathCount, paths,
                           &modeCount, modes, nullptr) == ERROR_SUCCESS && pathCount <= 32) {
        for (UINT32 i = 0; i < pathCount; ++i) {
            DISPLAYCONFIG_SOURCE_DEVICE_NAME source{};
            source.header.type = DISPLAYCONFIG_DEVICE_INFO_GET_SOURCE_NAME;
            source.header.size = sizeof(source);
            source.header.adapterId = paths[i].sourceInfo.adapterId;
            source.header.id = paths[i].sourceInfo.id;
            if (DisplayConfigGetDeviceInfo(&source.header) != ERROR_SUCCESS ||
                std::wcscmp(source.viewGdiDeviceName, info.szDevice)) continue;
            const Rate rate{paths[i].targetInfo.refreshRate.Numerator,
                            paths[i].targetInfo.refreshRate.Denominator};
            if (valid(rate)) { if (method) *method = 1; return reduced(rate); }
        }
    }
    DEVMODEW mode{};
    mode.dmSize = sizeof(mode);
    if (EnumDisplaySettingsW(info.szDevice, ENUM_CURRENT_SETTINGS, &mode)) {
        const Rate rate{mode.dmDisplayFrequency, 1};
        if (valid(rate)) { if (method) *method = 2; return rate; }
    }
    return {}; // Failed/unspecified (0/1 Hz) safely remains 60 Hz.
}
struct Period { uint64_t ticks = 0, remainder = 0; };
inline Period period(uint64_t frequency, Rate rate) {
    rate = reduced(rate);
    // Splitting the multiplication keeps fractional rates such as 60000/1001
    // exact without overflowing frequency * denominator.
    const uint64_t partial = (frequency % rate.numerator) * rate.denominator;
    const uint64_t ticks = (frequency / rate.numerator) * rate.denominator + partial / rate.numerator;
    return {ticks ? ticks : 1, partial % rate.numerator};
}
} // namespace qqt_display_refresh
