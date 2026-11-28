#include "window.h"
#include "login_notice_state.h"
#include "stretch_art.h"
#include "../qqt-features/memory_patch_observer_win32_v2.h"
#include "../qqt-features/memory_patch_observer_descriptors_v2.h"

extern "C" __declspec(dllexport) const QqtMemoryPatchObserverV2::Api* __cdecl QQT_MemoryPatchObserverV2() noexcept {
    static const auto api=QqtMemoryPatchObservationV2::MakeApi(QqtMemoryPatchObserverV2::ScaleCoverageSHA256,
        QqtMemoryPatchObserverV2::ScaleWriters.data(),QqtMemoryPatchObserverV2::ScaleWriters.size());
    return &api;
}
#include "scale_math.h"
#include <intrin.h>
#include <cstdio>
#include <cstdarg>
#include <cstring>
#include <cstdlib>
#include <algorithm>

static const wchar_t* property = kScaleWindowProperty;
static BOOL (WINAPI* originalScreenToClient)(HWND, LPPOINT) = ::ScreenToClient;
static uintptr_t inputReturn = 0;
static uintptr_t overlayTopLeftReturn = 0, overlayBottomRightReturn = 0;

static void NotifyGameDirectionFocusLoss(HWND nextWindow) {
    DWORD nextProcess = 0;
    if (nextWindow) GetWindowThreadProcessId(nextWindow, &nextProcess);
    if (nextProcess == GetCurrentProcessId()) return;
    HMODULE features = GetModuleHandleW(L"qqtfeatures.pyd");
    using FocusLost = void (__cdecl*)();
    auto lost = features ? reinterpret_cast<FocusLost>(GetProcAddress(features, "QqtGameDirectionFocusLost")) : nullptr;
    if (lost) lost();
}

// The room UI and the game's window procedure run on the same thread.
// Accumulate detents until the room UI can refresh the scrollbar on draw.
struct RoomMapWheel {
    RECT bounds{};
    int position = 0;
    int maximum = 0;
    int pending = 0;
    int remainder = 0;
};
static thread_local RoomMapWheel roomMapWheel;

extern "C" __declspec(dllexport) int __cdecl QqtPollRoomMapWheel(
    int left, int top, int right, int bottom, int position, int maximum) {
    auto& wheel = roomMapWheel;
    const RECT bounds{left, top, right, bottom};
    if (IsRectEmpty(&bounds)) {
        wheel = {};
        return position;
    }
    if (!EqualRect(&bounds, &wheel.bounds) || position != wheel.position ||
        maximum != wheel.maximum) {
        wheel = {bounds, position, maximum, position, 0};
    }
    wheel.position = wheel.pending;
    return wheel.position;
}

static constexpr LONG_PTR windowFrame = WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX | WS_MAXIMIZEBOX | WS_THICKFRAME;

static SIZE FrameSize(HWND hwnd) {
    RECT r{};
    AdjustWindowRectEx(&r, DWORD(GetWindowLongPtrW(hwnd, GWL_STYLE)), GetMenu(hwnd) != nullptr,
                      DWORD(GetWindowLongPtrW(hwnd, GWL_EXSTYLE)));
    return {r.right-r.left, r.bottom-r.top};
}

// Whole 4x3 pixel units keep the client rectangle exact, including fractional
// drag sizes. Account for the caption/frame before imposing the monitor limit.
static int MinimumUnits(const ScaleWindow& state) {
    return std::max((std::max(state.logicalWidth,800)+3)/4,
                    (std::max(state.logicalHeight,600)+2)/3);
}
static bool WorkArea(HWND hwnd, MONITORINFO& monitor, const RECT* proposed=nullptr) {
    HMONITOR selected=proposed?MonitorFromRect(proposed,MONITOR_DEFAULTTONEAREST):
                              MonitorFromWindow(hwnd,MONITOR_DEFAULTTONEAREST);
    monitor.cbSize=sizeof(monitor);
    return GetMonitorInfoW(selected,&monitor)!=FALSE;
}
static int MaximumUnits(HWND hwnd,const ScaleWindow& state,SIZE frame,
                        const RECT* proposed=nullptr,WPARAM edge=0) {
    MONITORINFO monitor{};
    if(!WorkArea(hwnd,monitor,proposed))return 8192/4;
    int width=monitor.rcWork.right-monitor.rcWork.left-frame.cx;
    int height=monitor.rcWork.bottom-monitor.rcWork.top-frame.cy;
    if(proposed && edge) {
        const bool left=edge==WMSZ_LEFT || edge==WMSZ_TOPLEFT || edge==WMSZ_BOTTOMLEFT;
        const bool top=edge==WMSZ_TOP || edge==WMSZ_TOPLEFT || edge==WMSZ_TOPRIGHT;
        width=std::min(width,int(left?proposed->right-monitor.rcWork.left:
                                      monitor.rcWork.right-proposed->left)-int(frame.cx));
        height=std::min(height,int(top?proposed->bottom-monitor.rcWork.top:
                                        monitor.rcWork.bottom-proposed->top)-int(frame.cy));
    }
    // Keep the original minimum when the desktop itself is too small.
    return std::max(MinimumUnits(state),std::min(width/4,height/3));
}
static int FittedUnits(const ScaleWindow& state,int width,int height,int maximum) {
    return std::max(MinimumUnits(state),std::min(std::min(width/4,height/3),maximum));
}

static bool MapClientPoint(HWND hwnd, POINT& point) {
    auto* state = static_cast<ScaleWindow*>(GetPropW(hwnd, property));
    RECT rect{};
    if (!state || !state->windowed || !GetClientRect(hwnd, &rect) ||
        rect.right <= 0 || rect.bottom <= 0) return false;
    auto area = FitScaleArea(rect.right, rect.bottom, state->logicalWidth, state->logicalHeight);
    point.x = ScaleCoordinate(point.x-area.x, state->logicalWidth, area.width);
    point.y = ScaleCoordinate(point.y-area.y, state->logicalHeight, area.height);
    return true;
}

void ScaleLog(const char* format, ...) {
    char message[512];
    va_list args;
    va_start(args, format);
    vsnprintf_s(message, sizeof(message), _TRUNCATE, format, args);
    va_end(args);
    // Size changes/errors only: never log coordinates, accounts, or every frame.
    FILE* f = nullptr;
    if (fopen_s(&f, "qqt-scale.log", "a") == 0 && f) {
        fprintf(f, "[%llu] %s\n", GetTickCount64(), message);
        fclose(f);
    }
}

static BOOL WINAPI MappedScreenToClient(HWND hwnd, LPPOINT point) {
#ifdef __GNUC__
    const uintptr_t caller = uintptr_t(__builtin_return_address(0));
#else
    const uintptr_t caller = uintptr_t(_ReturnAddress());
#endif
    const bool inputCall = caller == inputReturn || caller == overlayTopLeftReturn || caller == overlayBottomRightReturn;
    BOOL ok = originalScreenToClient(hwnd, point);
    static unsigned diagnostics = 0;
    if (diagnostics < 4) {
        ++diagnostics;
        ScaleLog("input probe caller=%p expected=%p hwnd=%p state=%p ok=%d", reinterpret_cast<void*>(caller), reinterpret_cast<void*>(inputReturn), hwnd, GetPropW(hwnd, property), ok);
    }
    if (!ok || !inputCall) return ok;
    MapClientPoint(hwnd, *point);
    return ok;
}

void InstallClientInputMapping() {
    auto* image = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(image);
    auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(image + dos->e_lfanew);
    if (nt->OptionalHeader.SizeOfImage < 0x4624EC) return; // Not this Client.exe.
    const unsigned char expected[] = {0xff, 0x15, 0xe8, 0x24, 0x86, 0x00};
    if (memcmp(image + 0x361BD, expected, sizeof(expected)) != 0) {
        ScaleLog("input signature mismatch; refusing input hook");
        return;
    }
    // Client 0x488040 compares its logical mouse position with both corners of
    // a native child-window rectangle. They must use the same coordinate space
    // as the polling point. The window-drag caller remains deliberately physical.
    if (memcmp(image + 0x8808F, expected, sizeof(expected)) != 0 ||
        memcmp(image + 0x8809D, expected, sizeof(expected)) != 0) {
        ScaleLog("overlay rectangle signature mismatch; refusing input hook");
        return;
    }
    auto** slot = reinterpret_cast<void**>(image + 0x4624E8);
    if (*slot == reinterpret_cast<void*>(MappedScreenToClient)) return;
    // Do not replace another tool's hook or transform unrelated callers.
    if (*slot != reinterpret_cast<void*>(::ScreenToClient)) {
        ScaleLog("input IAT already modified; refusing replacement");
        return;
    }
    void* const observedReplacement=reinterpret_cast<void*>(MappedScreenToClient);
    QqtMemoryPatchObservationV2::WriteGuard observedWrite(20,slot,&observedReplacement,sizeof(observedReplacement));
    DWORD protection;
    if (!VirtualProtect(slot, sizeof(void*), PAGE_READWRITE, &protection)) return;
    inputReturn = uintptr_t(image + 0x361C3);
    overlayTopLeftReturn = uintptr_t(image + 0x88095);
    overlayBottomRightReturn = uintptr_t(image + 0x880A3);
    *slot = reinterpret_cast<void*>(MappedScreenToClient);
    DWORD ignored;
    const BOOL observedProtectionRestored=VirtualProtect(slot, sizeof(void*), protection, &ignored);
    observedWrite.Complete(observedProtectionRestored!=FALSE);
    ScaleLog("logical mouse+overlay mapping installed; drag coordinates stay physical");
}

// Caption size target: exact physical client pixels, with the outer frame
// measured from the current window so per-monitor DPI and invisible resize
// borders are not mistaken for client pixels. The game's logical scene stays
// s.logicalWidth x s.logicalHeight; only the physical client changes. The
// temporary exact-size flags let WM_WINDOWPOSCHANGING pass this one request
// through without rounding while preserving the normal 4:3 drag path.
static void ApplyClientSize(ScaleWindow& s, int width, int height) {
    HWND hwnd = s.hwnd;
    if (!hwnd || !IsWindow(hwnd) || !s.windowed || IsIconic(hwnd) ||
        width <= 0 || height <= 0) return;
    bool restyled = false;
    if (IsZoomed(hwnd)) {
        // Restore the saved normal placement without activating the window.
        // SW_SHOWNOACTIVATE keeps the current foreground window unchanged;
        // SetWindowPlacement applies rcNormalPosition and clears the zoomed
        // state. Verify it, then fall back to a non-activating style clear.
        if (IsWindowVisible(hwnd)) {
            WINDOWPLACEMENT placement{};
            placement.length = sizeof(placement);
            if (GetWindowPlacement(hwnd, &placement)) {
                placement.showCmd = SW_SHOWNOACTIVATE;
                placement.flags = 0;
                SetWindowPlacement(hwnd, &placement);
                ScaleLog("native size button: non-activating restore zoomed=%d",
                         IsZoomed(hwnd) != FALSE);
            }
        }
        if (IsZoomed(hwnd)) {
            const LONG_PTR style = GetWindowLongPtrW(hwnd, GWL_STYLE);
            SetWindowLongPtrW(hwnd, GWL_STYLE, style & ~LONG_PTR(WS_MAXIMIZE));
            restyled = true;
        }
    }
    MONITORINFO monitor{};
    RECT work{};
    if (WorkArea(hwnd, monitor)) work = monitor.rcWork;
    else work = {0, 0, GetSystemMetrics(SM_CXSCREEN), GetSystemMetrics(SM_CYSCREEN)};
    RECT actual{};
    for (int attempt = 0; attempt < 3; ++attempt) {
        RECT window{}, client{};
        if (!GetWindowRect(hwnd, &window) || !GetClientRect(hwnd, &client)) return;
        LONG extraWidth = (window.right - window.left) - client.right;
        LONG extraHeight = (window.bottom - window.top) - client.bottom;
        if (extraWidth < 0) extraWidth = 0;
        if (extraHeight < 0) extraHeight = 0;
        const LONG outerWidth = width + extraWidth;
        const LONG outerHeight = height + extraHeight;
        const LONG x = work.left + std::max(LONG(0), (work.right - work.left - outerWidth) / 2);
        const LONG y = work.top + std::max(LONG(0), (work.bottom - work.top - outerHeight) / 2);
        s.userWidth = int(outerWidth);
        s.userHeight = int(outerHeight);
        s.exactOuterWidth = int(outerWidth);
        s.exactOuterHeight = int(outerHeight);
        const UINT flags = SWP_NOZORDER | SWP_NOACTIVATE |
                           (restyled && attempt == 0 ? SWP_FRAMECHANGED : 0);
        const BOOL moved = SetWindowPos(hwnd, nullptr, x, y, outerWidth, outerHeight, flags);
        s.exactOuterWidth = 0;
        s.exactOuterHeight = 0;
        if (!moved) return;
        GetClientRect(hwnd, &actual);
        if (actual.right == width && actual.bottom == height) {
            ScaleLog("caption size: client=%dx%d outer=%ldx%ld", width, height,
                     outerWidth, outerHeight);
            s.sizeButton.Sync(s, hwnd, true);
            return;
        }
    }
    ScaleLog("caption size: could not reach client %dx%d; actual=%ldx%ld",
             width, height, actual.right, actual.bottom);
    s.sizeButton.Sync(s, hwnd, true);
}

static SIZE NormalClientSize(HWND hwnd) {
    RECT client{};
    if (IsIconic(hwnd) || IsZoomed(hwnd) || !GetClientRect(hwnd, &client)) return {};
    return {client.right, client.bottom};
}

// Measure the current nonclient frame. A title drag can cross a DPI boundary.
static bool MoveOuterSize(HWND hwnd, SIZE wanted, SIZE actual, SIZE& outer) {
    RECT rect{};
    if (wanted.cx <= 0 || wanted.cy <= 0 || actual.cx <= 0 || actual.cy <= 0 ||
        !GetWindowRect(hwnd, &rect)) return false;
    outer = {rect.right - rect.left - actual.cx + wanted.cx,
             rect.bottom - rect.top - actual.cy + wanted.cy};
    return outer.cx >= wanted.cx && outer.cy >= wanted.cy;
}

static void FinishCaptionMove(HWND hwnd, ScaleWindow* state) {
    // The previous procedure may have destroyed or detached this window.
    if (GetPropW(hwnd, property) != state || !state->windowed) return;
    const SIZE wanted = state->moveClient;
    if (!state->inMoveCommand) state->moveClient = {};
    SIZE actual = NormalClientSize(hwnd), outer{};
    if ((actual.cx == wanted.cx && actual.cy == wanted.cy) ||
        !MoveOuterSize(hwnd, wanted, actual, outer)) return;
    state->exactOuterWidth = outer.cx;
    state->exactOuterHeight = outer.cy;
    SetWindowPos(hwnd, nullptr, 0, 0, outer.cx, outer.cy,
                 SWP_NOMOVE | SWP_NOZORDER | SWP_NOACTIVATE);
    if (GetPropW(hwnd, property) == state)
        state->exactOuterWidth = state->exactOuterHeight = 0;
}

static LRESULT CALLBACK ScaleWndProc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    auto* s = static_cast<ScaleWindow*>(GetPropW(hwnd, property));
    if (!s) return DefWindowProcW(hwnd, msg, wp, lp);
    const WNDPROC previous = s->previous;
    if(msg==WM_CAPTURECHANGED || msg==WM_CANCELMODE)LoginNotice::state.Input(msg,wp,0,0);
    if(LoginNotice::state.EntryVisible() && (msg==WM_MOUSEWHEEL || msg==WM_MOUSEMOVE || msg==WM_LBUTTONDOWN || msg==WM_LBUTTONUP || msg==WM_LBUTTONDBLCLK)) {
        POINT point{short(LOWORD(lp)),short(HIWORD(lp))};
        if(msg!=WM_MOUSEWHEEL || originalScreenToClient(hwnd,&point)) {
            MapClientPoint(hwnd,point);
            if(LoginNotice::state.Input(msg,wp,point.x,point.y)) {
                if((LoginNotice::state.dragging || LoginNotice::state.buttonPressed) && msg==WM_LBUTTONDOWN)SetCapture(hwnd);
                if(msg==WM_LBUTTONUP && GetCapture()==hwnd)ReleaseCapture();
                return 0;
            }
        }
    }
    if ((msg == WM_ACTIVATEAPP && !wp) || (msg == WM_SIZE && wp == SIZE_MINIMIZED))
        NotifyGameDirectionFocusLoss(nullptr);
    else if (msg == WM_ACTIVATE && LOWORD(wp) == WA_INACTIVE)
        NotifyGameDirectionFocusLoss(reinterpret_cast<HWND>(lp));
    else if (msg == WM_KILLFOCUS)
        NotifyGameDirectionFocusLoss(reinterpret_cast<HWND>(wp));
    if (msg == WM_MOUSEWHEEL && !IsRectEmpty(&roomMapWheel.bounds)) {
        POINT point{short(LOWORD(lp)), short(HIWORD(lp))};
        if (originalScreenToClient(hwnd, &point)) {
            MapClientPoint(hwnd, point);
            if (PtInRect(&roomMapWheel.bounds, point)) {
                const int delta = roomMapWheel.remainder + short(HIWORD(wp));
                roomMapWheel.remainder = delta % WHEEL_DELTA;
                roomMapWheel.pending = std::clamp(
                    roomMapWheel.pending - delta / WHEEL_DELTA, 0, roomMapWheel.maximum);
                return 0;
            }
        }
        roomMapWheel.remainder = 0;
    }
    if (msg == QQTangNativeSizeMessage) {
        s->moveClient = {};
        if (s->windowed) ApplyClientSize(*s, s->logicalWidth, s->logicalHeight);
        return 0;
    }
    if (msg == WM_GETTITLEBARINFOEX) {
        // The caption strip queries the real native minimize/maximize/close
        // slots through this message; let the default procedure fill them.
        return DefWindowProcW(hwnd, msg, wp, lp);
    }
    if (s->windowed) {
        const bool startsMove = (msg == WM_NCLBUTTONDOWN && wp == HTCAPTION) ||
                                (msg == WM_SYSCOMMAND && (wp & 0xFFF0) == SC_MOVE);
        if (startsMove && !s->inMoveCommand) {
            s->moveClient = NormalClientSize(hwnd);
            s->inMoveCommand = true;
            const LRESULT result = DefWindowProcW(hwnd, msg, wp, lp);
            if (GetPropW(hwnd, property) == s) {
                s->inMoveCommand = false;
                FinishCaptionMove(hwnd, s);
            }
            return result;
        }
        switch (msg) {
        // Window-message input is separate from Client's polling input. The
        // previous procedure must see logical positions, just like the poller.
        // Do not transform WM_NCHITTEST / sizing: those use physical screen space.
        case WM_MOUSEMOVE:
        case WM_LBUTTONDOWN: case WM_LBUTTONUP: case WM_LBUTTONDBLCLK:
        case WM_RBUTTONDOWN: case WM_RBUTTONUP: case WM_RBUTTONDBLCLK:
        case WM_MBUTTONDOWN: case WM_MBUTTONUP: case WM_MBUTTONDBLCLK:
        case WM_XBUTTONDOWN: case WM_XBUTTONUP: case WM_XBUTTONDBLCLK:
        case WM_MOUSEHOVER: {
            POINT point{short(LOWORD(lp)), short(HIWORD(lp))};
            if (MapClientPoint(hwnd, point)) lp = MAKELPARAM(point.x, point.y);
            break;
        }
        case WM_MOUSEWHEEL:
        case WM_MOUSEHWHEEL: {
            // Wheel lParam is SCREEN-relative, unlike button/move lParam.
            POINT point{short(LOWORD(lp)), short(HIWORD(lp))};
            if (originalScreenToClient(hwnd, &point) && MapClientPoint(hwnd, point) &&
                ClientToScreen(hwnd, &point)) lp = MAKELPARAM(point.x, point.y);
            break;
        }
        case WM_NCCALCSIZE:
        case WM_NCPAINT:
            return DefWindowProcW(hwnd, msg, wp, lp);
        case WM_NCACTIVATE:
            // Repaint the two caption buttons for the new active/inactive
            // appearance while preserving the default non-client handling.
            s->sizeButton.Invalidate();
            return DefWindowProcW(hwnd, msg, wp, lp);
        case WM_STYLECHANGING:
            if (wp == WPARAM(GWL_STYLE)) {
                auto* style = reinterpret_cast<STYLESTRUCT*>(lp);
                style->styleNew = (style->styleNew | windowFrame) & ~WS_POPUP;
            }
            break;
        case WM_NCHITTEST: {
            return DefWindowProcW(hwnd, msg, wp, lp);
        }
        case WM_SETCURSOR: {
            LPCWSTR shape = nullptr;
            switch (LOWORD(lp)) {
            case HTLEFT: case HTRIGHT: shape = IDC_SIZEWE; break;
            case HTTOP: case HTBOTTOM: shape = IDC_SIZENS; break;
            case HTTOPLEFT: case HTBOTTOMRIGHT: shape = IDC_SIZENWSE; break;
            case HTTOPRIGHT: case HTBOTTOMLEFT: shape = IDC_SIZENESW; break;
            }
            if (shape) { SetCursor(LoadCursorW(nullptr, shape)); return TRUE; }
            break;
        }
        case WM_NCLBUTTONDOWN:
        case WM_NCLBUTTONDBLCLK:
        case WM_NCLBUTTONUP:
        case WM_NCMOUSEMOVE:
            return DefWindowProcW(hwnd, msg, wp, lp);
        case WM_SYSCOMMAND:
            // The native maximize button must stop at an exact 1200x900
            // client instead of entering the OS maximized state. Manual
            // dragging keeps the monitor-based maximum.
            if ((wp & 0xFFF0) == SC_MAXIMIZE) {
                s->moveClient = {};
                ApplyClientSize(*s, 1200, 900);
                return 0;
            }
            return DefWindowProcW(hwnd, msg, wp, lp);
        case WM_CLOSE: {
            // Explicit window close: finish the active local video before the
            // client ends. Never wait on COM/media work from DllMain.
            HMODULE features=GetModuleHandleW(L"qqtfeatures.pyd");
            using Finish=int(__cdecl*)(unsigned);
            auto finish=features?reinterpret_cast<Finish>(GetProcAddress(features,"QqtPracticeMp4FlushForExit")):nullptr;
            if(finish)(void)finish(3000);
            // Client.exe handles WM_CLOSE by hiding the window. Preserve its
            // cleanup, then end the message loop for the native caption button.
            LRESULT result = CallWindowProcW(previous, hwnd, msg, wp, lp);
            PostQuitMessage(0);
            return result;
        }
        case WM_GETMINMAXINFO: {
            DefWindowProcW(hwnd, msg, wp, lp);
            auto* limits = reinterpret_cast<MINMAXINFO*>(lp);
            auto frame = FrameSize(hwnd);
            int minimum=MinimumUnits(*s),maximum=MaximumUnits(hwnd,*s,frame);
            limits->ptMinTrackSize = {minimum*4 + frame.cx,minimum*3 + frame.cy};
            limits->ptMaxTrackSize = {maximum*4 + frame.cx,maximum*3 + frame.cy};
            MONITORINFO monitor{};
            if(WorkArea(hwnd,monitor)) {
                limits->ptMaxSize=limits->ptMaxTrackSize;
                limits->ptMaxPosition={monitor.rcWork.left-monitor.rcMonitor.left+
                    std::max(LONG(0),(monitor.rcWork.right-monitor.rcWork.left-limits->ptMaxSize.x)/2),
                    monitor.rcWork.top-monitor.rcMonitor.top+
                    std::max(LONG(0),(monitor.rcWork.bottom-monitor.rcWork.top-limits->ptMaxSize.y)/2)};
            }
            return 0;
        }
        case WM_ENTERSIZEMOVE:
            if (!s->inMoveCommand) s->moveClient = NormalClientSize(hwnd);
            break;
        case WM_MOVING: {
            const LRESULT result = CallWindowProcW(previous, hwnd, msg, wp, lp);
            if (GetPropW(hwnd, property) != s || !lp) return result;
            SIZE outer{};
            if (!MoveOuterSize(hwnd, s->moveClient, NormalClientSize(hwnd), outer)) return result;
            auto* rect = reinterpret_cast<RECT*>(lp);
            rect->right = rect->left + outer.cx;
            rect->bottom = rect->top + outer.cy;
            return TRUE;
        }
        case WM_EXITSIZEMOVE: {
            const LRESULT result = CallWindowProcW(previous, hwnd, msg, wp, lp);
            // Some system moves commit a new size without WM_WINDOWPOSCHANGING.
            FinishCaptionMove(hwnd, s);
            return result;
        }
        case WM_SIZING: {
            s->moveClient = {};
            auto* r = reinterpret_cast<RECT*>(lp);
            auto frame = FrameSize(hwnd);
            int w = r->right - r->left - frame.cx, h = r->bottom - r->top - frame.cy;
            int maximum=MaximumUnits(hwnd,*s,frame,r,wp);
            int units=FittedUnits(*s,w,h,maximum);
            if(wp==WMSZ_LEFT || wp==WMSZ_RIGHT)
                units=std::max(MinimumUnits(*s),std::min(w/4,maximum));
            else if(wp==WMSZ_TOP || wp==WMSZ_BOTTOM)
                units=std::max(MinimumUnits(*s),std::min(h/3,maximum));
            else {
                // A corner drag can move predominantly along either axis.
                // Follow that axis instead of requiring a diagonal movement.
                RECT current{};
                if(GetClientRect(hwnd,&current)) {
                    int requested=std::abs(w-int(current.right))*3>=std::abs(h-int(current.bottom))*4?w/4:h/3;
                    units=std::max(MinimumUnits(*s),std::min(requested,maximum));
                }
            }
            w=units*4+frame.cx; h=units*3+frame.cy;
            if (wp == WMSZ_LEFT || wp == WMSZ_TOPLEFT || wp == WMSZ_BOTTOMLEFT) r->left = r->right - w;
            else r->right = r->left + w;
            if (wp == WMSZ_TOP || wp == WMSZ_TOPLEFT || wp == WMSZ_TOPRIGHT) r->top = r->bottom - h;
            else r->bottom = r->top + h;
            s->userWidth = w; s->userHeight = h;
            return TRUE;
        }
        case WM_WINDOWPOSCHANGING: {
            auto* pos = reinterpret_cast<WINDOWPOS*>(lp);
            if (!(pos->flags & SWP_NOSIZE) && s->exactOuterWidth > 0 &&
                pos->cx == s->exactOuterWidth && pos->cy == s->exactOuterHeight) {
                // The caption control already measured this frame: pass the
                // one exact 1:1 request through instead of re-rounding it.
                s->exactOuterWidth = s->exactOuterHeight = 0;
                s->userWidth = pos->cx;
                s->userHeight = pos->cy;
                break;
            }
            if (!(pos->flags & SWP_NOSIZE) &&
                pos->cx == s->logicalWidth && pos->cy == s->logicalHeight) {
                // Legacy UI/scene refreshes request the logical 800x600 outer
                // window even after the player maximizes it. userWidth/Height
                // are the NORMAL size, so restoring them here shrinks a zoomed
                // window. Ignore this legacy geometry request while zoomed;
                // native restore/minimize commands still take their usual path.
                if (IsZoomed(hwnd)) {
                    pos->flags |= SWP_NOMOVE | SWP_NOSIZE;
                } else if (s->userWidth) {
                    pos->cx = s->userWidth; pos->cy = s->userHeight;
                }
            }
            if (!(pos->flags & SWP_NOSIZE) && !IsIconic(hwnd) && pos->cx > 0 && pos->cy > 0) {
                auto frame = FrameSize(hwnd);
                RECT proposed{};GetWindowRect(hwnd,&proposed);
                if(!(pos->flags&SWP_NOMOVE)) { proposed.left=pos->x;proposed.top=pos->y; }
                proposed.right=proposed.left+pos->cx;proposed.bottom=proposed.top+pos->cy;
                int units=FittedUnits(*s,pos->cx-frame.cx,pos->cy-frame.cy,
                                     MaximumUnits(hwnd,*s,frame,&proposed));
                pos->cx=units*4+frame.cx;pos->cy=units*3+frame.cy;
                if(!IsZoomed(hwnd)) { s->userWidth=pos->cx;s->userHeight=pos->cy; }
            }
            break;
        }
        case WM_SHOWWINDOW:
        case WM_WINDOWPOSCHANGED:
            s->sizeButton.Sync(*s, hwnd, true);
            break;
        case WM_SIZE:
            s->stretchArtSize.store(s->windowed && wp!=SIZE_MINIMIZED &&
                QqtStretch::WindowStretchScale(LOWORD(lp),HIWORD(lp),s->logicalWidth,s->logicalHeight)>1,
                std::memory_order_relaxed);
            s->nativeArtSize.store(wp!=SIZE_MINIMIZED && LOWORD(lp)==800 && HIWORD(lp)==600,
                                   std::memory_order_relaxed);
            s->sizeButton.Sync(*s, hwnd, true);
            break;
        case WM_ACTIVATE:
            // The owner rectangle does not change on activation, so the
            // Sync cache cannot be the only refresh path for active/inactive
            // caption drawing.
            s->sizeButton.Invalidate();
            s->sizeButton.Sync(*s, hwnd, true);
            break;
        case WM_THEMECHANGED:
            s->sizeButton.Relayout();
            s->sizeButton.Sync(*s, hwnd, true);
            break;
        case WM_DPICHANGED:
            // With PMv2 awareness keep the chosen physical client size; the
            // swapchain and mouse both use that same GetClientRect pixel space.
            s->sizeButton.Relayout();
            s->sizeButton.Sync(*s, hwnd, true);
            return 0;
        }
    }
    if (msg == WM_NCDESTROY) {
        s->moveClient = {};
        s->inMoveCommand = false;
        s->sizeButton.Destroy();
        RemovePropW(hwnd, property);
        s->hwnd = nullptr;
    }
    return CallWindowProcW(previous, hwnd, msg, wp, lp);
}

bool AttachScaleWindow(ScaleWindow& s, HWND hwnd, int width, int height, bool windowed) {
    if (!hwnd || !IsWindow(hwnd)) return false;
    if (s.hwnd && s.hwnd != hwnd) DetachScaleWindow(s);
    s.logicalWidth = width > 0 ? width : 800;
    s.logicalHeight = height > 0 ? height : 600;
    s.windowed = windowed;
    RECT artClient{};
    if(windowed && GetClientRect(hwnd,&artClient))
        s.stretchArtSize.store(QqtStretch::WindowStretchScale(artClient.right,artClient.bottom,
            s.logicalWidth,s.logicalHeight)>1,std::memory_order_relaxed);
    else s.stretchArtSize.store(false,std::memory_order_relaxed);
    s.nativeArtSize.store(windowed ? (GetClientRect(hwnd,&artClient) &&
                          artClient.right==800 && artClient.bottom==600) :
                          (s.logicalWidth==800 && s.logicalHeight==600),std::memory_order_relaxed);
    if (s.hwnd == hwnd) {
        if (GetPropW(hwnd, property) != &s) return false;
        if (windowed) s.sizeButton.Sync(s, hwnd, true);
        else s.sizeButton.Destroy();
        return true;
    }
    if (GetPropW(hwnd, property)) return false;
    s.hwnd = hwnd;
    if (!SetPropW(hwnd, property, &s)) { s.hwnd = nullptr; return false; }
    SetLastError(0);
    s.previous = reinterpret_cast<WNDPROC>(SetWindowLongPtrW(hwnd, GWLP_WNDPROC, LONG_PTR(ScaleWndProc)));
    if (!s.previous) { RemovePropW(hwnd, property); s.hwnd = nullptr; return false; }
    if (windowed) {
        SetWindowLongPtrW(hwnd, GWL_STYLE, (GetWindowLongPtrW(hwnd, GWL_STYLE) | windowFrame) & ~WS_POPUP);
        auto frame = FrameSize(hwnd);
        int units=FittedUnits(s,std::max(s.logicalWidth,1200),std::max(s.logicalHeight,900),
                              MaximumUnits(hwnd,s,frame));
        s.userWidth=units*4+frame.cx;s.userHeight=units*3+frame.cy;
        MONITORINFO monitor{sizeof(MONITORINFO), {}, {}, 0};
        RECT current{};GetWindowRect(hwnd,&current);
        int x=current.left,y=current.top;
        if(GetMonitorInfoW(MonitorFromWindow(hwnd,MONITOR_DEFAULTTONEAREST),&monitor)) {
            x=monitor.rcWork.left+std::max(0,(int(monitor.rcWork.right-monitor.rcWork.left)-s.userWidth)/2);
            y=monitor.rcWork.top+std::max(0,(int(monitor.rcWork.bottom-monitor.rcWork.top)-s.userHeight)/2);
        }
        SetWindowPos(hwnd, nullptr, x, y, s.userWidth, s.userHeight,
                     SWP_NOZORDER | SWP_NOACTIVATE | SWP_FRAMECHANGED);
        s.sizeButton.Attach(s, hwnd);
    } else {
        s.sizeButton.Destroy();
    }
    ScaleLog("window/input v6 attached logical=%dx%d; client aspect 4:3; default up to 1200x900; minimum client 800x600; native caption min/800x600 strip beside native max/close", s.logicalWidth, s.logicalHeight);
    return true;
}

void DetachScaleWindow(ScaleWindow& s) {
    roomMapWheel = {};
    s.moveClient = {};
    s.inMoveCommand = false;
    s.sizeButton.Destroy();
    if (s.hwnd && IsWindow(s.hwnd)) {
        if (GetWindowLongPtrW(s.hwnd, GWLP_WNDPROC) == LONG_PTR(ScaleWndProc))
            SetWindowLongPtrW(s.hwnd, GWLP_WNDPROC, LONG_PTR(s.previous));
        RemovePropW(s.hwnd, property);
    }
    s.hwnd = nullptr;
}

void MaintainScaleWindow(ScaleWindow& s) {
    if (!s.hwnd || !IsWindow(s.hwnd)) return;
    // Some scene transitions reinstall the game's original procedure. Restore
    // our wrapper only for that known predecessor, never over a foreign hook.
    if (GetWindowLongPtrW(s.hwnd, GWLP_WNDPROC) == LONG_PTR(s.previous)) {
        SetWindowLongPtrW(s.hwnd, GWLP_WNDPROC, LONG_PTR(ScaleWndProc));
        ScaleLog("restored window handler after native window-procedure reset");
    }
    if (!s.windowed) { s.sizeButton.Destroy(); return; }
    LONG_PTR style = GetWindowLongPtrW(s.hwnd, GWL_STYLE);
    if ((style & windowFrame) != windowFrame || (style & WS_POPUP)) {
        SetWindowLongPtrW(s.hwnd, GWL_STYLE, (style | windowFrame) & ~WS_POPUP);
        SetWindowPos(s.hwnd, nullptr, 0, 0, 0, 0, SWP_NOMOVE|SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE|SWP_FRAMECHANGED);
    }
    s.sizeButton.Sync(s, s.hwnd, true);
}
