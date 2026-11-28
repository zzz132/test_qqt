#pragma once
#include <windows.h>
#include <cwchar>

namespace qqt_display_build {
// 堂屿旧梦v1.411; escapes keep the title identical under MSVC and LLVM-MinGW.
inline constexpr wchar_t kWindowTitle[] = L"\u5802\u5c7f\u65e7\u68a6v1.411";

inline BOOL CALLBACK updateWindow(HWND window, LPARAM) {
    DWORD pid = 0;
    GetWindowThreadProcessId(window, &pid);
    if (pid != GetCurrentProcessId()) return TRUE;
    wchar_t className[64] = {};
    if (!GetClassNameW(window, className, 64) || wcscmp(className, L"QQTangWinClass")) return TRUE;
    wchar_t title[512] = {};
    GetWindowTextW(window, title, 512);
    if (wcscmp(title, kWindowTitle)) SetWindowTextW(window, kWindowTitle);
    return TRUE;
}
inline void apply() { EnumWindows(updateWindow, 0); }
}
