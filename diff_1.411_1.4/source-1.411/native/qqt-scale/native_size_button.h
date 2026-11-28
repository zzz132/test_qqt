#pragma once
// Four caption buttons drawn by the same Windows theme:
// [minimize] [restore 800x600] [1200x900] [close]. Header-only because the
// release build links window.cpp only.
#include "compat.h"
#include <algorithm>

// Existing ScaleWindow property value. Keep the string and the stored pointer
// unchanged: scale_test.cpp and other tooling look this property up by name.
inline constexpr wchar_t kScaleWindowProperty[] = L"QQTang.ClearScale.Window.v1";

// Sent to the game window when the restore/800x600 sub-button is released.
inline constexpr UINT QQTangNativeSizeMessage = WM_APP + 0x5A31;

struct ScaleWindow;

class NativeSizeButton {
public:
    struct CaptionSlots {
        RECT minimize{};
        RECT maximize{};
        RECT close{};
    };

    NativeSizeButton() = default;
    NativeSizeButton(const NativeSizeButton&) = delete;
    NativeSizeButton& operator=(const NativeSizeButton&) = delete;

    HWND Handle() const { return hwnd_; }
    void Attach(ScaleWindow& state, HWND owner);
    void Sync(ScaleWindow& state, HWND owner, bool windowed);
    void Destroy();
    void Invalidate();
    void Relayout();

    // Pure layout used by the hidden tests. The native minimize slot becomes
    // the restore button; an equal-width minimize slot is added to its left.
    // The strip also covers the existing maximize/close slots so all four
    // controls use one theme renderer rather than mixing theme and DWM glyphs.
    static bool ComputeStrip(const CaptionSlots& slots, const RECT& window, LONG clientTop,
                             RECT& strip, RECT& newMinimize, RECT& restore);

private:
    friend struct NativeSizeButtonPlacementProbe;
    enum Part { kNone = 0, kMinimize = 1, kRestore = 2, kMaximize = 3, kClose = 4 };

    static LRESULT CALLBACK WindowProc(HWND, UINT, WPARAM, LPARAM);
    static bool RegisterClassOnce();
    LRESULT HandleMessage(HWND, UINT, WPARAM, LPARAM);
    bool EnsureCreated(ScaleWindow& state, HWND owner);
    bool Live() const;
    bool Place(HWND owner, RECT& target);
    static bool HitTestSlots(HWND owner, const RECT& window, LONG clientTop, CaptionSlots& slots);
    RECT PartRect(Part part) const;
    Part PartAt(POINT point) const;
    void Paint(HDC dc, const RECT& client);
    void RequestMinimize();
    void RequestRestore();
    void Hide();
    void SetHot(Part part);
    void SetPressed(Part part);

    HWND hwnd_ = nullptr;
    HWND owner_ = nullptr;
    ScaleWindow* state_ = nullptr;
    Part hotPart_ = kNone;
    Part pressedPart_ = kNone;
    bool visible_ = false;
    RECT placed_{};
    RECT ownerWindow_{};
    UINT ownerDpi_ = 0;
    bool ownerGeometry_ = false;
    RECT parts_[4]{};
    bool haveParts_ = false;
};

inline constexpr wchar_t kNativeSizeButtonClass[] = L"QQTang.ClearScale.NativeSizeButton.v1";

namespace native_size_detail {

inline UINT DpiFor(HWND hwnd) {
    using GetDpi = UINT (WINAPI*)(HWND);
    static const GetDpi function = [] {
        HMODULE user32 = GetModuleHandleW(L"user32.dll");
        return user32 ? reinterpret_cast<GetDpi>(GetProcAddress(user32, "GetDpiForWindow")) : nullptr;
    }();
    if (function) {
        const UINT dpi = function(hwnd);
        if (dpi) return dpi;
    }
    HDC dc = GetDC(hwnd);
    if (dc) {
        const int dpi = GetDeviceCaps(dc, LOGPIXELSX);
        ReleaseDC(hwnd, dc);
        if (dpi > 0) return UINT(dpi);
    }
    return 96;
}

inline bool SameRow(LONG first, LONG second) {
    return first > second ? first - second <= 2 : second - first <= 2;
}

struct ThemeApi {
    using OpenTheme = HANDLE (WINAPI*)(HWND, LPCWSTR);
    using CloseTheme = HRESULT (WINAPI*)(HANDLE);
    using DrawBackground = HRESULT (WINAPI*)(HANDLE, HDC, int, int, const RECT*, const RECT*);

    OpenTheme open = nullptr;
    CloseTheme close = nullptr;
    DrawBackground draw = nullptr;

    ThemeApi() {
        HMODULE dll = LoadLibraryW(L"uxtheme.dll");
        if (!dll) return;
        open = reinterpret_cast<OpenTheme>(GetProcAddress(dll, "OpenThemeData"));
        close = reinterpret_cast<CloseTheme>(GetProcAddress(dll, "CloseThemeData"));
        draw = reinterpret_cast<DrawBackground>(GetProcAddress(dll, "DrawThemeBackground"));
    }
};

inline const ThemeApi& Theme() {
    static const ThemeApi api;
    return api;
}

// Actual WINDOW theme parts/states from the installed SDK's vsstyle.h.
// Caption button states only have NORMAL/HOT/PUSHED/DISABLED; inactive is a
// caption background state, not a button state.
inline constexpr int kPartCaption = 1;         // WP_CAPTION
inline constexpr int kPartMinButton = 15;      // WP_MINBUTTON
inline constexpr int kPartRestoreButton = 21;  // WP_RESTOREBUTTON
inline constexpr int kPartMaxButton = 17;      // WP_MAXBUTTON
inline constexpr int kPartCloseButton = 18;    // WP_CLOSEBUTTON
inline constexpr int kCaptionActive = 1;       // CS_ACTIVE
inline constexpr int kCaptionInactive = 2;     // CS_INACTIVE
inline constexpr int kMinNormal = 1;           // MINBS_NORMAL
inline constexpr int kMinHot = 2;              // MINBS_HOT
inline constexpr int kMinPushed = 3;           // MINBS_PUSHED
inline constexpr int kRestoreNormal = 1;       // RBS_NORMAL
inline constexpr int kRestoreHot = 2;          // RBS_HOT
inline constexpr int kRestorePushed = 3;       // RBS_PUSHED

} // namespace native_size_detail

inline bool NativeSizeButton::ComputeStrip(const CaptionSlots& slots, const RECT& window,
                                           LONG clientTop, RECT& strip, RECT& newMinimize,
                                           RECT& restore) {
    const RECT& min = slots.minimize;
    const RECT& max = slots.maximize;
    const RECT& close = slots.close;
    if (min.right <= min.left || min.bottom <= min.top ||
        max.right <= max.left || max.bottom <= max.top ||
        close.right <= close.left || close.bottom <= close.top) return false;
    if (!native_size_detail::SameRow(min.top, max.top) ||
        !native_size_detail::SameRow(min.bottom, max.bottom) ||
        !native_size_detail::SameRow(min.top, close.top) ||
        !native_size_detail::SameRow(min.bottom, close.bottom)) return false;
    if (max.left <= min.left || close.left <= max.left) return false;
    if (min.left < window.left || min.top < window.top || max.right > window.right ||
        close.right > window.right) return false;
    if (max.right > close.left + 2) return false;
    // The caption buttons can be taller than rcTitleBar and start above it;
    // only the client boundary matters. Never cover the game client.
    if (min.bottom > clientTop) return false;
    // If the theme reports a small min/max overlap, stop at max.left so this
    // strip can never cover the native maximize/close buttons.
    const LONG restoreRight = std::min(min.right, max.left);
    const LONG width = restoreRight - min.left;
    if (width <= 0) return false;
    newMinimize = {min.left - width, min.top, min.left, min.bottom};
    restore = {min.left, min.top, restoreRight, min.bottom};
    strip = {newMinimize.left, min.top, close.right, min.bottom};
    if (newMinimize.left < window.left) return false;
    return true;
}

inline bool NativeSizeButton::RegisterClassOnce() {
    WNDCLASSEXW existing{};
    existing.cbSize = sizeof(existing);
    if (GetClassInfoExW(GetModuleHandleW(nullptr), kNativeSizeButtonClass, &existing))
        return existing.lpfnWndProc == WindowProc;
    WNDCLASSEXW wc{};
    wc.cbSize = sizeof(wc);
    wc.lpfnWndProc = WindowProc;
    wc.hInstance = GetModuleHandleW(nullptr);
    wc.hCursor = LoadCursorW(nullptr, IDC_ARROW);
    wc.lpszClassName = kNativeSizeButtonClass;
    return RegisterClassExW(&wc) != 0;
}

inline void NativeSizeButton::Attach(ScaleWindow& state, HWND owner) {
    Sync(state, owner, true);
}

inline void NativeSizeButton::Sync(ScaleWindow& state, HWND owner, bool windowed) {
    if (!windowed || !owner || !IsWindow(owner) ||
        GetPropW(owner, kScaleWindowProperty) != reinterpret_cast<HANDLE>(&state)) {
        Destroy();
        return;
    }
    if (!EnsureCreated(state, owner)) return;
    const bool enabled = IsWindowEnabled(owner) != FALSE;
    if ((IsWindowEnabled(hwnd_) != FALSE) != enabled) {
        EnableWindow(hwnd_, enabled);
        Invalidate();
    }
    if (!IsWindowVisible(owner) || IsIconic(owner) ||
        !(GetWindowLongPtrW(owner, GWL_STYLE) & WS_CAPTION)) {
        Hide();
        return;
    }
    RECT ownerWindow{};
    if (!GetWindowRect(owner, &ownerWindow)) {
        Hide();
        return;
    }
    const UINT dpi = native_size_detail::DpiFor(owner);
    if (visible_ && IsWindowVisible(hwnd_) && ownerGeometry_ && ownerDpi_ == dpi &&
        EqualRect(&ownerWindow, &ownerWindow_)) return;
    ownerWindow_ = ownerWindow;
    ownerDpi_ = dpi;
    ownerGeometry_ = true;
    RECT target{};
    if (!Place(owner, target)) {
        Hide();
        return;
    }
    if (visible_ && IsWindowVisible(hwnd_) && EqualRect(&target, &placed_)) return;
    if (!SetWindowPos(hwnd_, nullptr, target.left, target.top, target.right - target.left,
                      target.bottom - target.top, SWP_NOZORDER | SWP_NOACTIVATE | SWP_SHOWWINDOW)) {
        Hide();
        return;
    }
    placed_ = target;
    visible_ = true;
}

inline void NativeSizeButton::Destroy() {
    if (hwnd_ && IsWindow(hwnd_) &&
        GetWindowLongPtrW(hwnd_, GWLP_USERDATA) == reinterpret_cast<LONG_PTR>(this)) {
        DestroyWindow(hwnd_);
    }
    hwnd_ = nullptr;
    owner_ = nullptr;
    state_ = nullptr;
    visible_ = false;
    ownerGeometry_ = false;
    hotPart_ = kNone;
    pressedPart_ = kNone;
    haveParts_ = false;
}

inline void NativeSizeButton::Invalidate() {
    if (hwnd_) InvalidateRect(hwnd_, nullptr, FALSE);
}

inline void NativeSizeButton::Relayout() {
    ownerGeometry_ = false;
    Invalidate();
}

inline bool NativeSizeButton::EnsureCreated(ScaleWindow& state, HWND owner) {
    if (hwnd_ && IsWindow(hwnd_) &&
        GetWindowLongPtrW(hwnd_, GWLP_USERDATA) == reinterpret_cast<LONG_PTR>(this)) {
        if (owner_ == owner) {
            state_ = &state;
            return true;
        }
        Destroy();
    } else if (hwnd_) {
        // The handle was recycled or the popup died with its previous owner.
        hwnd_ = nullptr;
        owner_ = nullptr;
        state_ = nullptr;
        visible_ = false;
    }
    static const bool registered = RegisterClassOnce();
    if (!registered) return false;
    owner_ = owner;
    state_ = &state;
    hwnd_ = CreateWindowExW(WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW, kNativeSizeButtonClass,
                            L"\u6062\u590D\u5230 800\u00D7600", WS_POPUP, 0, 0, 0, 0, owner,
                            nullptr, GetModuleHandleW(nullptr), this);
    if (!hwnd_) {
        owner_ = nullptr;
        state_ = nullptr;
        return false;
    }
    return true;
}

inline bool NativeSizeButton::Live() const {
    return hwnd_ && owner_ && state_ && IsWindow(owner_) &&
           IsWindowEnabled(owner_) &&
           GetPropW(owner_, kScaleWindowProperty) == reinterpret_cast<HANDLE>(state_);
}

// A centered, aspect-constrained OS-maximized window can receive malformed
// TITLEBARINFOEX coordinates from Windows. Query actual default non-client hit
// regions once per geometry change instead of guessing a coordinate origin.
inline bool NativeSizeButton::HitTestSlots(HWND owner, const RECT& window, LONG clientTop,
                                          CaptionSlots& slots) {
    if (GetMenu(owner) || clientTop <= window.top) return false;
    const LONG span = MulDiv(320, LONG(native_size_detail::DpiFor(owner)), 96);
    const LONG start = std::max(window.left, window.right - span);
    const LONG y = window.top + (clientTop - window.top) / 2;
    const LRESULT codes[3] = {HTMINBUTTON, HTMAXBUTTON, HTCLOSE};
    RECT found[3]{};
    bool seen[3]{};
    for (LONG x = start; x < window.right; ++x) {
        const LRESULT hit = DefWindowProcW(owner, WM_NCHITTEST, 0, MAKELPARAM(x, y));
        for (int index = 0; index < 3; ++index) if (hit == codes[index]) {
            if (!seen[index]) found[index].left = x;
            found[index].right = x + 1;
            seen[index] = true;
        }
    }
    for (int index = 0; index < 3; ++index) {
        if (!seen[index]) return false;
        bool vertical = false;
        const LONG x = found[index].left + (found[index].right - found[index].left) / 2;
        for (LONG row = window.top; row < clientTop; ++row) {
            if (DefWindowProcW(owner, WM_NCHITTEST, 0, MAKELPARAM(x, row)) == codes[index]) {
                if (!vertical) found[index].top = row;
                found[index].bottom = row + 1;
                vertical = true;
            }
        }
        if (!vertical) return false;
    }
    slots.minimize = found[0]; slots.maximize = found[1]; slots.close = found[2];
    return true;
}

inline bool NativeSizeButton::Place(HWND owner, RECT& target) {
    RECT window{};
    POINT clientOrigin{0, 0};
    if (!GetWindowRect(owner, &window) || !ClientToScreen(owner, &clientOrigin)) return false;
    CaptionSlots slots{};
    RECT strip{}, newMinimize{}, restore{};
    // Some themes report a plausible but displaced TITLEBARINFOEX rectangle.
    // Prefer the actual default non-client hit regions so the strip covers
    // the controls Windows draws, rather than adding another group beside it.
    if (!HitTestSlots(owner, window, clientOrigin.y, slots) ||
        !ComputeStrip(slots, window, clientOrigin.y, strip, newMinimize, restore)) {
        TITLEBARINFOEX info{};
        info.cbSize = sizeof(info);
        SendMessageW(owner, WM_GETTITLEBARINFOEX, 0, reinterpret_cast<LPARAM>(&info));
        slots.minimize = info.rgrect[2];
        slots.maximize = info.rgrect[3];
        slots.close = info.rgrect[5];
        if (!ComputeStrip(slots, window, clientOrigin.y, strip, newMinimize, restore)) return false;
    }
    parts_[0] = newMinimize; parts_[1] = restore;
    parts_[2] = slots.maximize; parts_[3] = slots.close;
    for (RECT& part : parts_) OffsetRect(&part, -strip.left, -strip.top);
    haveParts_ = true;
    target = strip;
    return true;
}

inline void NativeSizeButton::Hide() {
    if (hwnd_ && GetCapture() == hwnd_) ReleaseCapture();
    if (hwnd_ && visible_)
        SetWindowPos(hwnd_, nullptr, 0, 0, 0, 0,
                     SWP_NOZORDER | SWP_NOACTIVATE | SWP_NOMOVE | SWP_NOSIZE | SWP_HIDEWINDOW);
    visible_ = false;
    ownerGeometry_ = false;
    hotPart_ = kNone;
    pressedPart_ = kNone;
}

inline void NativeSizeButton::RequestMinimize() {
    if (Live()) SendMessageW(owner_, WM_SYSCOMMAND, SC_MINIMIZE, 0);
}

inline void NativeSizeButton::RequestRestore() {
    if (Live()) SendMessageW(owner_, QQTangNativeSizeMessage, 0, 0);
}

inline void NativeSizeButton::SetHot(Part part) {
    if (hotPart_ == part) return;
    hotPart_ = part;
    Invalidate();
}

inline void NativeSizeButton::SetPressed(Part part) {
    if (pressedPart_ == part) return;
    pressedPart_ = part;
    Invalidate();
}

inline NativeSizeButton::Part NativeSizeButton::PartAt(POINT point) const {
    RECT client{};
    if (!GetClientRect(hwnd_, &client) || !PtInRect(&client, point)) return kNone;
    for (int index = 1; index <= 4; ++index) {
        const RECT part = PartRect(Part(index));
        if (PtInRect(&part, point)) return Part(index);
    }
    return kNone;
}

inline RECT NativeSizeButton::PartRect(Part part) const {
    const int index = int(part) - 1;
    if (index < 0 || index >= 4) return RECT{};
    if (haveParts_) return parts_[index];
    // Hidden-window fixtures have no on-screen geometry; equal cells retain
    // the same four actions without showing the control.
    RECT client{}; GetClientRect(hwnd_, &client);
    return RECT{client.right * index / 4, client.top, client.right * (index + 1) / 4, client.bottom};
}

inline void NativeSizeButton::Paint(HDC dc, const RECT& client) {
    const LONG width = client.right - client.left;
    const LONG height = client.bottom - client.top;
    if (width <= 0 || height <= 0) return;
    const bool active = owner_ && IsWindow(owner_) && GetForegroundWindow() == owner_;
    const bool enabled = owner_ && IsWindowEnabled(owner_);
    HBRUSH background = GetSysColorBrush(active ? COLOR_ACTIVECAPTION : COLOR_INACTIVECAPTION);
    FillRect(dc, &client, background);
    const auto& theme = native_size_detail::Theme();
    HANDLE handle = theme.open && theme.draw && theme.close ? theme.open(hwnd_, L"WINDOW") : nullptr;
    if (handle) theme.draw(handle, dc, native_size_detail::kPartCaption,
                          active ? native_size_detail::kCaptionActive : native_size_detail::kCaptionInactive,
                          &client, nullptr);
    const int themeParts[4] = {native_size_detail::kPartMinButton, native_size_detail::kPartRestoreButton,
                              native_size_detail::kPartMaxButton, native_size_detail::kPartCloseButton};
    const UINT frameParts[4] = {DFCS_CAPTIONMIN, DFCS_CAPTIONRESTORE, DFCS_CAPTIONMAX, DFCS_CAPTIONCLOSE};
    for (int index = 0; index < 4; ++index) {
        const Part part = Part(index + 1);
        RECT rect = PartRect(part);
        const int state = !enabled ? 4 : pressedPart_ == part ? 3 : hotPart_ == part ? 2 : 1;
        if (handle && SUCCEEDED(theme.draw(handle, dc, themeParts[index], state, &rect, nullptr))) continue;
        UINT flags = frameParts[index];
        if (!enabled) flags |= DFCS_INACTIVE;
        else if (pressedPart_ == part) flags |= DFCS_PUSHED;
        else if (hotPart_ == part) flags |= DFCS_HOT;
        DrawFrameControl(dc, &rect, DFC_CAPTION, flags);
    }
    if (handle) theme.close(handle);
}

inline LRESULT CALLBACK NativeSizeButton::WindowProc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (msg == WM_NCCREATE) {
        auto* create = reinterpret_cast<CREATESTRUCTW*>(lp);
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(create->lpCreateParams));
        return TRUE;
    }
    auto* self = reinterpret_cast<NativeSizeButton*>(GetWindowLongPtrW(hwnd, GWLP_USERDATA));
    if (!self || self->hwnd_ != hwnd) return DefWindowProcW(hwnd, msg, wp, lp);
    return self->HandleMessage(hwnd, msg, wp, lp);
}

inline LRESULT NativeSizeButton::HandleMessage(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    switch (msg) {
    case WM_MOUSEACTIVATE:
        return MA_NOACTIVATE;
    case WM_NCHITTEST:
        return HTCLIENT;
    case WM_SETCURSOR:
        if (LOWORD(lp) == HTCLIENT) {
            SetCursor(LoadCursorW(nullptr, IDC_ARROW));
            return TRUE;
        }
        break;
    case WM_ERASEBKGND:
        return 1;
    case WM_PRINTCLIENT: {
        RECT client{}; GetClientRect(hwnd, &client);
        if (wp) Paint(reinterpret_cast<HDC>(wp), client);
        return 0;
    }
    case WM_PAINT: {
        PAINTSTRUCT paint{};
        HDC dc = BeginPaint(hwnd, &paint);
        if (dc) {
            RECT client{};
            GetClientRect(hwnd, &client);
            Paint(dc, client);
            EndPaint(hwnd, &paint);
        }
        return 0;
    }
    case WM_MOUSEMOVE: {
        if (!Live()) break;
        SetHot(PartAt({short(LOWORD(lp)), short(HIWORD(lp))}));
        if (hotPart_ != kNone) {
            TRACKMOUSEEVENT track{sizeof(track), TME_LEAVE, hwnd, 0};
            TrackMouseEvent(&track);
        }
        break;
    }
    case WM_MOUSELEAVE:
        SetHot(kNone);
        break;
    case WM_LBUTTONDOWN: {
        if (!Live()) break;
        const Part part = PartAt({short(LOWORD(lp)), short(HIWORD(lp))});
        if (part == kNone) break;
        SetHot(part);
        SetPressed(part);
        SetCapture(hwnd);
        return 0;
    }
    case WM_LBUTTONUP: {
        if (pressedPart_ == kNone) break;
        const Part part = PartAt({short(LOWORD(lp)), short(HIWORD(lp))});
        const Part pressed = pressedPart_;
        SetPressed(kNone);
        if (GetCapture() == hwnd) ReleaseCapture();
        if (part == pressed) {
            if (part == kMinimize) RequestMinimize();
            else if (part == kRestore) RequestRestore();
            else if (Live()) SendMessageW(owner_, WM_SYSCOMMAND,
                                          part == kMaximize ? SC_MAXIMIZE : SC_CLOSE, 0);
        }
        return 0;
    }
    case WM_CAPTURECHANGED:
    case WM_CANCELMODE:
        SetPressed(kNone);
        break;
    case WM_DPICHANGED:
        Relayout();
        InvalidateRect(hwnd, nullptr, FALSE);
        break;
    case WM_THEMECHANGED:
        // No theme handle is cached; repaint with the new theme.
        InvalidateRect(hwnd, nullptr, FALSE);
        break;
    case WM_NCDESTROY:
        if (GetCapture() == hwnd) ReleaseCapture();
        hwnd_ = nullptr;
        owner_ = nullptr;
        state_ = nullptr;
        visible_ = false;
        ownerGeometry_ = false;
        hotPart_ = kNone;
        pressedPart_ = kNone;
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, 0);
        return 0;
    default:
        break;
    }
    return DefWindowProcW(hwnd, msg, wp, lp);
}
