#pragma once
#include <windows.h>
#include "native_size_clarity_policy.h"

// PM-aware window AND caller establish that GetClientRect is the physical
// pixel space used by the current native swapchain. On older/unknown APIs or
// DPI virtualized callers, retain the existing filter rather than guessing.
// Re-evaluate each Present: a resize between Prepare and Present must not use
// an old 800x600 target as evidence for a now-enlarged output window.
inline FrameClarityOutput NativeSizeClarityWindow(HWND window, bool windowed,
        int logicalWidth, int logicalHeight, ScaleArea area) {
    FrameClarityOutput output{};
    if (!windowed || !window || logicalWidth != 800 || logicalHeight != 600 ||
        area.x || area.y || area.width != 800 || area.height != 600) return output;
    using ThreadContext = HANDLE (WINAPI*)();
    using WindowContext = HANDLE (WINAPI*)(HWND);
    using Awareness = int (WINAPI*)(HANDLE);
    struct DpiApi {
        ThreadContext thread = nullptr;
        WindowContext window = nullptr;
        Awareness awareness = nullptr;
        DpiApi() {
            HMODULE user = GetModuleHandleW(L"user32.dll");
            if (!user) return;
            thread = reinterpret_cast<ThreadContext>(GetProcAddress(user, "GetThreadDpiAwarenessContext"));
            window = reinterpret_cast<WindowContext>(GetProcAddress(user, "GetWindowDpiAwarenessContext"));
            awareness = reinterpret_cast<Awareness>(GetProcAddress(user, "GetAwarenessFromDpiAwarenessContext"));
        }
    };
    static const DpiApi dpi;
    if (!dpi.thread || !dpi.window || !dpi.awareness ||
        dpi.awareness(dpi.thread()) != 2 || dpi.awareness(dpi.window(window)) != 2 ||
        IsIconic(window)) return output;
    RECT client{};
    if (!GetClientRect(window, &client) || client.left || client.top ||
        client.right != 800 || client.bottom != 600) return output;
    output = {client.right, client.bottom, logicalWidth, logicalHeight, true, true, true};
    return output;
}
