#pragma once
#include "compat.h"
#include "native_size_button.h"
#include <atomic>

struct ScaleWindow {
    HWND hwnd = nullptr;
    WNDPROC previous = nullptr;
    int logicalWidth = 800, logicalHeight = 600;
    int userWidth = 0, userHeight = 0;
    bool windowed = true;
    // Appended fields keep every original offset above unchanged.
    NativeSizeButton sizeButton;
    int exactOuterWidth = 0, exactOuterHeight = 0;
    SIZE moveClient{}; // physical client pixels captured before a caption move
    bool inMoveCommand = false;
    // GFX can queue a sprite before BeginScene. Track the actual client
    // size at the window event instead of asking Win32 about every sprite.
    std::atomic<bool> nativeArtSize{false};
    std::atomic<bool> stretchArtSize{false};
};
bool AttachScaleWindow(ScaleWindow& state, HWND hwnd, int width, int height, bool windowed);
void DetachScaleWindow(ScaleWindow& state);
void MaintainScaleWindow(ScaleWindow& state);
void InstallClientInputMapping();
void ScaleLog(const char* format, ...);
