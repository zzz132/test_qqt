// Hidden-window checks for the caption min/restore strip. No window is shown,
// activated, focused, or fed global input; only SendMessage is used.
#include "window.h"
#include "scale_math.h"
#include <algorithm>
#include <cstdio>
#include <cstdlib>

static UINT messageSeen;
static LPARAM positionSeen;
static int ownerMouseMessages;
static int minimizeCommands;

static void Check(bool ok, const char* name) {
    if (!ok) {
        fprintf(stderr, "FAIL: %s\n", name);
        std::exit(1);
    }
}

static LRESULT CALLBACK Observe(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    messageSeen = msg;
    (void)wp;
    positionSeen = lp;
    if ((msg >= WM_MOUSEFIRST && msg <= WM_MOUSELAST) || msg == WM_MOUSEHOVER) {
        ++ownerMouseMessages;
        return 42;
    }
    if (msg == WM_CLOSE) return 0;
    return DefWindowProcW(hwnd, msg, wp, lp);
}

static LRESULT CALLBACK Foreign(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    return DefWindowProcW(hwnd, msg, wp, lp);
}

static LRESULT CALLBACK MinimizeProbe(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (msg == WM_SYSCOMMAND && (wp & 0xFFF0) == SC_MINIMIZE) {
        ++minimizeCommands;
        return 0;
    }
    return DefWindowProcW(hwnd, msg, wp, lp);
}

static void FrameDelta(HWND hwnd, LONG& width, LONG& height) {
    RECT window{}, client{};
    Check(GetWindowRect(hwnd, &window) != FALSE, "window rect");
    Check(GetClientRect(hwnd, &client) != FALSE, "client rect");
    width = (window.right - window.left) - client.right;
    height = (window.bottom - window.top) - client.bottom;
    Check(width >= 0 && height >= 0, "measured frame delta");
}

static void SizeHiddenStrip(HWND button) {
    RECT client{};
    GetClientRect(button, &client);
    if (client.right < 20 || client.bottom < 10)
        SetWindowPos(button, nullptr, 0, 0, 188, 30, SWP_NOZORDER | SWP_NOACTIVATE | SWP_NOMOVE);
}

static void ClickStrip(HWND button, int quarters) {
    Check(IsWindow(button) != FALSE, "button alive before click");
    // The owner stays hidden, so Sync never places the strip on screen. Give
    // this hidden popup its four-button size; the on-screen placement and
    // theme drawing remain Root's visible-client checks.
    SizeHiddenStrip(button);
    RECT client{};
    GetClientRect(button, &client);
    const LONG width = client.right - client.left;
    const LONG height = client.bottom - client.top;
    const LONG x = client.left + (quarters * width) / 8;
    const LONG y = client.top + height / 2;
    SendMessageW(button, WM_LBUTTONDOWN, MK_LBUTTON, MAKELPARAM(x, y));
    SendMessageW(button, WM_LBUTTONUP, 0, MAKELPARAM(x, y));
}

static void ClickRestore(HWND button) { ClickStrip(button, 3); }
static void ClickMinimize(HWND button) { ClickStrip(button, 1); }

struct ButtonSearch { HWND owner; int count; };

static BOOL CALLBACK CountOwnedButtonWindow(HWND window, LPARAM data) {
    auto* context = reinterpret_cast<ButtonSearch*>(data);
    wchar_t name[128]{};
    if (GetClassNameW(window, name, 128) == 0) return TRUE;
    if (lstrcmpW(name, kNativeSizeButtonClass) == 0 && GetWindow(window, GW_OWNER) == context->owner)
        ++context->count;
    return TRUE;
}

static int CountOwnedButtons(HWND owner) {
    ButtonSearch context{owner, 0};
    EnumWindows(CountOwnedButtonWindow, reinterpret_cast<LPARAM>(&context));
    return context.count;
}

int main() {
    SetProcessDPIAware();
    WNDCLASSW wc{};
    wc.lpfnWndProc = Observe;
    wc.hInstance = GetModuleHandleW(nullptr);
    wc.lpszClassName = L"QQTang.NativeSizeButton.Test";
    wc.hCursor = LoadCursorW(nullptr, IDC_ARROW);
    Check(RegisterClassW(&wc) != 0, "register test class");

    HWND owner1 = CreateWindowW(wc.lpszClassName, L"size button owner 1", WS_OVERLAPPEDWINDOW,
                                -400, -300, 800, 600, nullptr, nullptr, wc.hInstance, nullptr);
    Check(owner1 != nullptr, "hidden owner 1");
    ScaleWindow state1;
    Check(AttachScaleWindow(state1, owner1, 800, 600, true), "attach owner 1");

    HWND button1 = state1.sizeButton.Handle();
    Check(button1 != nullptr && IsWindow(button1) != FALSE, "caption strip created");
    Check(GetWindow(button1, GW_OWNER) == owner1, "strip is owned by the game window");
    const LONG_PTR buttonStyle = GetWindowLongPtrW(button1, GWL_STYLE);
    Check((buttonStyle & WS_POPUP) != 0 && (buttonStyle & WS_CHILD) == 0 &&
          (buttonStyle & WS_CAPTION) == 0, "strip is a borderless popup, not a child or caption");
    const LONG_PTR buttonExStyle = GetWindowLongPtrW(button1, GWL_EXSTYLE);
    Check((buttonExStyle & WS_EX_NOACTIVATE) != 0, "strip never activates");
    Check((buttonExStyle & WS_EX_TOOLWINDOW) != 0, "strip stays out of the taskbar and Alt+Tab");
    Check(SendMessageW(button1, WM_MOUSEACTIVATE, reinterpret_cast<WPARAM>(owner1),
                       MAKELPARAM(HTCLIENT, WM_LBUTTONDOWN)) == MA_NOACTIVATE,
          "strip mouse activation is suppressed");
    Check(IsWindowVisible(button1) == FALSE, "hidden owner keeps the strip hidden");
    Check(CountOwnedButtons(owner1) == 1, "exactly one strip per game window");

    Check(AttachScaleWindow(state1, owner1, 800, 600, true), "reattach same window is idempotent");
    Check(state1.sizeButton.Handle() == button1, "idempotent attach keeps the same strip");
    Check(CountOwnedButtons(owner1) == 1, "idempotent attach does not duplicate the strip");

    // Activation and theme notifications must invalidate the strip even when
    // the owner rectangle is unchanged. The hidden test can only prove the
    // control survives these messages; the appearance is a visible check.
    SendMessageW(owner1, WM_NCACTIVATE, FALSE, 0);
    SendMessageW(owner1, WM_ACTIVATE, MAKEWPARAM(WA_INACTIVE, 0), 0);
    SendMessageW(owner1, WM_THEMECHANGED, 0, 0);
    Check(IsWindow(button1) != FALSE, "activation/theme notifications keep the strip alive");

    // Start larger than the 1:1 target so the restore click must shrink.
    LONG frameWidth = 0, frameHeight = 0;
    FrameDelta(owner1, frameWidth, frameHeight);
    SetWindowPos(owner1, nullptr, -400, -300, 1000 + frameWidth, 750 + frameHeight,
                 SWP_NOZORDER | SWP_NOACTIVATE);
    RECT large{};
    GetClientRect(owner1, &large);
    Check(large.right == 1000 && large.bottom == 750, "prepared 1000x750 client");

    ownerMouseMessages = 0;
    ClickRestore(button1);
    RECT native{};
    GetClientRect(owner1, &native);
    Check(native.right == 800 && native.bottom == 600, "restore click sets exactly 800x600 client pixels");
    Check(IsZoomed(owner1) == FALSE, "restore click leaves a normal (not maximized) window");
    Check(ownerMouseMessages == 0, "caption strip sends no mouse message to the game client");
    RECT nativeOuter{};
    GetWindowRect(owner1, &nativeOuter);
    Check(state1.userWidth == nativeOuter.right - nativeOuter.left &&
          state1.userHeight == nativeOuter.bottom - nativeOuter.top,
          "restore click stores the NORMAL outer size");
    MONITORINFO monitor{};
    monitor.cbSize = sizeof(monitor);
    Check(GetMonitorInfoW(MonitorFromWindow(owner1, MONITOR_DEFAULTTONEAREST), &monitor) != FALSE,
          "monitor info");
    const LONG expectedX = monitor.rcWork.left +
        (monitor.rcWork.right - monitor.rcWork.left > nativeOuter.right - nativeOuter.left
             ? (monitor.rcWork.right - monitor.rcWork.left - (nativeOuter.right - nativeOuter.left)) / 2
             : 0);
    const LONG expectedY = monitor.rcWork.top +
        (monitor.rcWork.bottom - monitor.rcWork.top > nativeOuter.bottom - nativeOuter.top
             ? (monitor.rcWork.bottom - monitor.rcWork.top - (nativeOuter.bottom - nativeOuter.top)) / 2
             : 0);
    Check(nativeOuter.left == expectedX && nativeOuter.top == expectedY,
          "restored window is centered in the monitor work area");

    messageSeen = 0;
    SendMessageW(owner1, WM_MOUSEMOVE, 0, MAKELPARAM(400, 300));
    Check(messageSeen == WM_MOUSEMOVE && short(LOWORD(positionSeen)) == 400 &&
          short(HIWORD(positionSeen)) == 300, "mouse mapping is 1:1 at 800x600");

    const RECT firstRestore = nativeOuter;
    ownerMouseMessages = 0;
    ClickRestore(button1);
    GetClientRect(owner1, &native);
    GetWindowRect(owner1, &nativeOuter);
    Check(native.right == 800 && native.bottom == 600, "repeated restore keeps the exact client size");
    Check(EqualRect(&firstRestore, &nativeOuter), "repeated restore is position-idempotent");
    Check(ownerMouseMessages == 0, "repeated restore still sends no mouse message");

    // Legacy 800x600 OUTER requests must not shrink the restored client.
    SetWindowPos(owner1, nullptr, nativeOuter.left + 17, nativeOuter.top + 13, 800, 600,
                 SWP_NOZORDER | SWP_NOACTIVATE);
    RECT afterLegacy{};
    GetClientRect(owner1, &afterLegacy);
    Check(afterLegacy.right == 800 && afterLegacy.bottom == 600,
          "legacy 800x600 outer request cannot shrink the restored client");

    // Manual 4:3 dragging must remain available after the restore click.
    RECT proposal{100, 100, 100 + 1200 + frameWidth, 100 + 900 + frameHeight};
    SendMessageW(owner1, WM_SIZING, WMSZ_BOTTOMRIGHT, reinterpret_cast<LPARAM>(&proposal));
    Check(proposal.right - proposal.left == 1200 + frameWidth &&
          proposal.bottom - proposal.top == 900 + frameHeight, "drag sizing still works after restore");
    SetWindowPos(owner1, nullptr, proposal.left, proposal.top, proposal.right - proposal.left,
                 proposal.bottom - proposal.top, SWP_NOZORDER | SWP_NOACTIVATE);
    RECT dragged{};
    GetClientRect(owner1, &dragged);
    Check(dragged.right == 1200 && dragged.bottom == 900, "drag-selected 4:3 size remains usable");
    ClickRestore(button1);
    GetClientRect(owner1, &native);
    Check(native.right == 800 && native.bottom == 600, "restore still works after a drag");

    // Native maximize semantics: SC_MAXIMIZE must produce an exact 1200x900
    // client, not an OS-maximized window.
    SendMessageW(owner1, WM_SYSCOMMAND, SC_MAXIMIZE, 0);
    RECT maximizeClient{};
    GetClientRect(owner1, &maximizeClient);
    Check(maximizeClient.right == 1200 && maximizeClient.bottom == 900,
          "SC_MAXIMIZE sets exactly 1200x900 client pixels");
    Check(IsZoomed(owner1) == FALSE, "SC_MAXIMIZE does not enter the OS maximized state");
    RECT maximizeOuter{};
    GetWindowRect(owner1, &maximizeOuter);
    Check(state1.userWidth == maximizeOuter.right - maximizeOuter.left &&
          state1.userHeight == maximizeOuter.bottom - maximizeOuter.top,
          "SC_MAXIMIZE stores the 1200x900 NORMAL outer size");
    messageSeen = 0;
    SendMessageW(owner1, WM_MOUSEMOVE, 0, MAKELPARAM(600, 450));
    Check(messageSeen == WM_MOUSEMOVE && short(LOWORD(positionSeen)) == 400 &&
          short(HIWORD(positionSeen)) == 300,
          "logical 800x600 mouse mapping remains after SC_MAXIMIZE 1200x900");

    // Dragging is not locked to 1200: it may grow to the monitor limit.
    const int availableWidthUnits = (monitor.rcWork.right - monitor.rcWork.left - frameWidth) / 4;
    const int availableHeightUnits = (monitor.rcWork.bottom - monitor.rcWork.top - frameHeight) / 3;
    const int maximumUnits = std::min(availableWidthUnits, availableHeightUnits);
    if (maximumUnits > 300) {
        const int units = std::min(330, maximumUnits);
        RECT beyond{monitor.rcWork.left, monitor.rcWork.top,
                    monitor.rcWork.left + units * 4 + frameWidth,
                    monitor.rcWork.top + units * 3 + frameHeight};
        SendMessageW(owner1, WM_SIZING, WMSZ_BOTTOMRIGHT, reinterpret_cast<LPARAM>(&beyond));
        Check(beyond.right - beyond.left - frameWidth > 1200,
              "drag can exceed the 1200 maximize target");
        SetWindowPos(owner1, nullptr, beyond.left, beyond.top, beyond.right - beyond.left,
                     beyond.bottom - beyond.top, SWP_NOZORDER | SWP_NOACTIVATE);
        RECT beyondClient{};
        GetClientRect(owner1, &beyondClient);
        Check(beyondClient.right > 1200 && beyondClient.right * 3 == beyondClient.bottom * 4,
              "dragged size beyond 1200 is preserved at exact 4:3");
    }
    ClickRestore(button1);
    GetClientRect(owner1, &native);
    Check(native.right == 800 && native.bottom == 600, "restore still works after dragging beyond 1200");

    // Hidden OS-maximize restore fallback (visible SetWindowPlacement restore
    // is covered by Root's private-desktop check, not by this hidden test).
    MINMAXINFO limits{};
    SendMessageW(owner1, WM_GETMINMAXINFO, 0, reinterpret_cast<LPARAM>(&limits));
    LONG_PTR normalStyle = GetWindowLongPtrW(owner1, GWL_STYLE);
    SetWindowLongPtrW(owner1, GWL_STYLE, normalStyle | WS_MAXIMIZE);
    SetWindowPos(owner1, nullptr, monitor.rcMonitor.left + limits.ptMaxPosition.x,
                 monitor.rcMonitor.top + limits.ptMaxPosition.y, limits.ptMaxSize.x, limits.ptMaxSize.y,
                 SWP_NOZORDER | SWP_NOACTIVATE | SWP_FRAMECHANGED);
    RECT maximized{};
    GetClientRect(owner1, &maximized);
    Check(IsZoomed(owner1) != FALSE && maximized.right >= 800 && maximized.bottom >= 600,
          "prepared maximized window");
    ownerMouseMessages = 0;
    ClickRestore(button1);
    RECT fromMaximize{};
    GetClientRect(owner1, &fromMaximize);
    Check(IsZoomed(owner1) == FALSE, "restore from maximized clears the zoomed state");
    Check(fromMaximize.right == 800 && fromMaximize.bottom == 600,
          "restore from maximized reaches exactly 800x600 client pixels");
    Check(ownerMouseMessages == 0, "restore from maximized sends no mouse message");
    SetWindowLongPtrW(owner1, GWL_STYLE, normalStyle);

    // Second window proves per-ScaleWindow ownership and independent clicks.
    HWND owner2 = CreateWindowW(wc.lpszClassName, L"size button owner 2", WS_OVERLAPPEDWINDOW,
                                -500, -400, 800, 600, nullptr, nullptr, wc.hInstance, nullptr);
    Check(owner2 != nullptr, "hidden owner 2");
    ScaleWindow state2;
    Check(AttachScaleWindow(state2, owner2, 800, 600, true), "attach owner 2");
    HWND button2 = state2.sizeButton.Handle();
    Check(button2 != nullptr && IsWindow(button2) != FALSE && button2 != button1,
          "second window receives its own strip");
    Check(GetWindow(button2, GW_OWNER) == owner2 && CountOwnedButtons(owner2) == 1,
          "second strip belongs only to the second window");

    // Left half selects minimize and sends SC_MINIMIZE without showing or
    // activating the hidden owner. A probe consumes the command so the test
    // window never becomes visible; Root's visible check covers real minimization.
    RECT beforeMinimize{};
    GetClientRect(owner2, &beforeMinimize);
    const LONG_PTR owner2Wrapper = GetWindowLongPtrW(owner2, GWLP_WNDPROC);
    SetWindowLongPtrW(owner2, GWLP_WNDPROC, reinterpret_cast<LONG_PTR>(MinimizeProbe));
    minimizeCommands = 0;
    ClickMinimize(button2);
    Check(minimizeCommands == 1, "left half sends SC_MINIMIZE");
    Check(IsIconic(owner2) == FALSE && IsWindowVisible(owner2) == FALSE,
          "minimize probe keeps the hidden owner hidden and unminimized");
    RECT afterMinimize{};
    GetClientRect(owner2, &afterMinimize);
    Check(EqualRect(&beforeMinimize, &afterMinimize), "minimize hit does not resize the client");
    SetWindowLongPtrW(owner2, GWLP_WNDPROC, owner2Wrapper);

    ownerMouseMessages = 0;
    ClickRestore(button2);
    RECT second{};
    GetClientRect(owner2, &second);
    Check(second.right == 800 && second.bottom == 600, "second strip restore works");
    Check(ownerMouseMessages == 0, "second strip sends no mouse message");
    GetClientRect(owner1, &native);
    Check(native.right == 800 && native.bottom == 600, "second strip does not resize the first window");

    ScaleWindow foreign;
    Check(!AttachScaleWindow(foreign, owner1, 800, 600, true), "a foreign state cannot attach");
    Check(foreign.sizeButton.Handle() == nullptr, "foreign attach creates no strip");
    Check(IsWindow(state1.sizeButton.Handle()) != FALSE, "foreign attach leaves the owner strip intact");
    ScaleWindow invalid;
    Check(!AttachScaleWindow(invalid, nullptr, 800, 600, true), "null window is rejected");

    // Maintain never replaces a foreign window procedure.
    const LONG_PTR wrapper = GetWindowLongPtrW(owner2, GWLP_WNDPROC);
    SetWindowLongPtrW(owner2, GWLP_WNDPROC, reinterpret_cast<LONG_PTR>(Foreign));
    MaintainScaleWindow(state2);
    Check(GetWindowLongPtrW(owner2, GWLP_WNDPROC) == reinterpret_cast<LONG_PTR>(Foreign),
          "maintain leaves a foreign window procedure alone");
    SetWindowLongPtrW(owner2, GWLP_WNDPROC, wrapper);

    // Fullscreen bypass destroys the strip and ignores the restore message.
    GetClientRect(owner2, &second);
    Check(AttachScaleWindow(state2, owner2, 800, 600, false), "fullscreen bypass attach");
    Check(IsWindow(button2) == FALSE && state2.sizeButton.Handle() == nullptr,
          "fullscreen destroys the caption strip");
    SendMessageW(owner2, QQTangNativeSizeMessage, 0, 0);
    RECT bypassed{};
    GetClientRect(owner2, &bypassed);
    Check(EqualRect(&second, &bypassed), "fullscreen ignores the restore message");
    Check(AttachScaleWindow(state2, owner2, 800, 600, true), "return to windowed mode");
    Check(state2.sizeButton.Handle() != nullptr && IsWindow(state2.sizeButton.Handle()) != FALSE,
          "windowed mode recreates the strip");

    // Detach destroys only its own strip and restores the original proc.
    DetachScaleWindow(state2);
    Check(IsWindow(state2.sizeButton.Handle()) == FALSE, "detach destroys the strip");
    Check(GetPropW(owner2, kScaleWindowProperty) == nullptr, "detach removes the window property");
    messageSeen = 0;
    SendMessageW(owner2, WM_MOUSEMOVE, 0, MAKELPARAM(900, 700));
    Check(messageSeen == WM_MOUSEMOVE && short(LOWORD(positionSeen)) == 900 &&
          short(HIWORD(positionSeen)) == 700, "detach leaves unmapped mouse messages");
    DetachScaleWindow(state2);

    // Destroying the owner must not leave a dangling strip or state pointer.
    Check(AttachScaleWindow(state2, owner2, 800, 600, true), "reattach before owner destruction");
    HWND doomed = state2.sizeButton.Handle();
    Check(doomed != nullptr && IsWindow(doomed) != FALSE, "strip exists before owner destruction");
    DestroyWindow(owner2);
    Check(IsWindow(doomed) == FALSE, "owner destruction destroys the owned strip");
    Check(state2.sizeButton.Handle() == nullptr && state2.hwnd == nullptr,
          "owner destruction clears the ScaleWindow state");
    DetachScaleWindow(state2);

    DetachScaleWindow(state1);
    Check(IsWindow(button1) == FALSE, "detach destroys the first strip");
    Check(GetPropW(owner1, kScaleWindowProperty) == nullptr, "first property removed");
    DestroyWindow(owner1);

    // Four adjacent slots from Root's real 96-DPI caption bounds:
    // min 769..816, max 816..862, close 862..909. The new minimize occupies
    // 722..769 and the restore occupies the original min slot 769..816.
    NativeSizeButton::CaptionSlots slots96{};
    slots96.minimize = {769, 101, 816, 131};
    slots96.maximize = {816, 101, 862, 131};
    slots96.close = {862, 101, 909, 131};
    const RECT window96{100, 100, 916, 739};
    RECT strip96{}, newMin96{}, restore96{};
    Check(NativeSizeButton::ComputeStrip(slots96, window96, 131, strip96, newMin96, restore96),
          "96 DPI four-slot layout");
    Check(strip96.left == 722 && strip96.top == 101 && strip96.right == 909 &&
          strip96.bottom == 131, "96 DPI strip covers all four caption cells");
    Check(newMin96.left == 722 && newMin96.right == 769 &&
          restore96.left == 769 && restore96.right == 816,
          "96 DPI minimize/restore halves match the native slot width");
    Check(newMin96.right == restore96.left && restore96.right == slots96.maximize.left &&
          slots96.maximize.right == slots96.close.left,
          "96 DPI four slots are adjacent in order");
    Check(restore96.right <= slots96.maximize.left && strip96.right == slots96.close.right &&
          strip96.bottom <= 131, "96 DPI cells retain native max/close positions and stay above the client");

    NativeSizeButton::CaptionSlots slots144{};
    slots144.minimize = {1153, 151, 1224, 196};
    slots144.maximize = {1224, 151, 1293, 196};
    slots144.close = {1293, 151, 1363, 196};
    const RECT window144{150, 150, 1374, 1108};
    RECT strip144{}, newMin144{}, restore144{};
    Check(NativeSizeButton::ComputeStrip(slots144, window144, 196, strip144, newMin144, restore144),
          "144 DPI four-slot layout");
    Check(strip144.left == 1082 && strip144.right == 1363 &&
          newMin144.right == 1153 && restore144.right == 1224,
          "144 DPI strip scales with the physical slots");
    Check(newMin144.right - newMin144.left == 71 && restore144.right - restore144.left == 71,
          "144 DPI halves stay equal and adjacent");

    NativeSizeButton::CaptionSlots invalidRow = slots96;
    invalidRow.maximize.top += 10;
    RECT out{};
    Check(!NativeSizeButton::ComputeStrip(invalidRow, window96, 131, out, out, out),
          "misaligned caption slots are rejected");
    NativeSizeButton::CaptionSlots invalidClient = slots96;
    Check(!NativeSizeButton::ComputeStrip(invalidClient, window96, 130, out, out, out),
          "layout covering the client is rejected");
    NativeSizeButton::CaptionSlots invalidRoom = slots96;
    const RECT narrowWindow{780, 100, 916, 739};
    Check(!NativeSizeButton::ComputeStrip(invalidRoom, narrowWindow, 131, out, out, out),
          "layout without room left of the native min slot is rejected");
    NativeSizeButton::CaptionSlots overlapping = slots96;
    overlapping.minimize.right = 830;
    RECT overlapStrip{}, overlapNew{}, overlapRestore{};
    Check(NativeSizeButton::ComputeStrip(overlapping, window96, 131, overlapStrip, overlapNew, overlapRestore),
          "small reported min/max overlap still lays out");
    Check(overlapRestore.right == slots96.maximize.left && overlapStrip.right == slots96.close.right,
          "overlap does not merge the restore and maximize cells");
    NativeSizeButton::CaptionSlots invalidOrder = slots96;
    invalidOrder.close.left = 800;
    Check(!NativeSizeButton::ComputeStrip(invalidOrder, window96, 131, out, out, out),
          "max/close order validation rejects a fake slot arrangement");

    printf("PASS: caption min/restore strip (hidden windows): four adjacent slots, exact "
           "800x600 restore, SC_MAXIMIZE exactly 1200x900 with logical 800x600 mapping and "
           "monitor-bounded drag beyond 1200, legacy/idle/minimize-hit/ownership/detach/destroy, "
           "fullscreen bypass, foreign state/proc, activation/theme messages, 96/144 DPI layout\n");
    return 0;
}
