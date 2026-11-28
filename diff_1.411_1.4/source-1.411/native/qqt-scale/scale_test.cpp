#include "scaler.cpp"
#include "scale_math.h"
#include <cstdio>
#include <cstdlib>

static void Require(bool ok, const char* what) {
    if (!ok) { fprintf(stderr, "FAIL: %s\n", what); std::exit(1); }
}
static void HR(HRESULT hr, const char* what) {
    if (FAILED(hr)) { fprintf(stderr, "FAIL: %s hr=%08lx\n", what, hr); std::exit(1); }
}
static DWORD Pattern(int x, int y) {
    return 0xff000000 | (((x * 37 + 17) & 255) << 16) | (((y * 53 + 31) & 255) << 8) | (((x / 5 + y / 7) & 1) ? 255 : 0);
}
static UINT observedMessage;
static WPARAM observedFlags;
static LPARAM observedPoint;
static LRESULT CALLBACK InputObserver(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    observedMessage = msg; observedFlags = wp; observedPoint = lp;
    if (msg >= WM_MOUSEFIRST && msg <= WM_MOUSELAST) return 42;
    return DefWindowProcW(hwnd, msg, wp, lp);
}
int main() {
    for (int actual : {400, 800, 973, 1200, 1600}) {
        Require(ScaleCoordinate(-1, 800, actual) < 0, "outside mouse stays outside");
        Require(ScaleCoordinate(actual, 800, actual) >= 800, "right edge stays outside");
        Require(ScaleCoordinate(actual / 2, 800, actual) >= 399, "mouse center");
        for (int x = 0; x < actual; ++x)
            Require(ScaleCoordinate(x, 800, actual) == int((int64_t(x)*2+1)*800/(int64_t(actual)*2)), "mouse matches GPU pixel centers");
    }
    Require(ScaleCoordinate(12, 800, 0) == 12, "zero-size guard");
    SetProcessDPIAware();
    HINSTANCE instance = GetModuleHandleW(nullptr);
    WNDCLASSW wc{}; wc.lpfnWndProc = InputObserver; wc.hInstance = instance; wc.lpszClassName = L"QQTang.Scale.SelfTest";
    Require(RegisterClassW(&wc) != 0, "register test class");
    HWND hwnd = CreateWindowW(wc.lpszClassName, L"QQTang scale GPU self-test", WS_POPUP | WS_THICKFRAME, 0, 0, 800, 600, nullptr, nullptr, instance, nullptr);
    Require(hwnd != nullptr, "create hidden test window");
    auto* factory = QqtDirect3DCreate8(D3D_SDK_VERSION);
    Require(factory != nullptr, "load system D3D8 through proxy");
    D3DDISPLAYMODE mode{}; HR(factory->GetAdapterDisplayMode(0, &mode), "display mode");
    D3DPRESENT_PARAMETERS pp{};
    pp.BackBufferWidth = 800; pp.BackBufferHeight = 600; pp.BackBufferFormat = mode.Format;
    pp.BackBufferCount = 1; pp.SwapEffect = D3DSWAPEFFECT_COPY; pp.Windowed = TRUE;
    pp.hDeviceWindow = hwnd; pp.Flags = D3DPRESENTFLAG_LOCKABLE_BACKBUFFER;
    IDirect3DDevice8* device = nullptr;
    HR(factory->CreateDevice(0, D3DDEVTYPE_HAL, hwnd, D3DCREATE_SOFTWARE_VERTEXPROCESSING, &pp, &device), "create GPU device");
    auto* wrapped = static_cast<Device*>(device);
    for (int iteration = 0; iteration < 2; ++iteration) {
        for (auto size : {POINT{800,600}, POINT{973,730}, POINT{1024,768}, POINT{1200,900}, POINT{1590,1061}, POINT{1600,1200}, POINT{1920,1080}, POINT{1000,1000}}) {
            IDirect3DSurface8* back = nullptr;
            HR(device->GetBackBuffer(0, D3DBACKBUFFER_TYPE_MONO, &back), "native backbuffer");
            D3DLOCKED_RECT bits{};
            HR(back->LockRect(&bits, nullptr, 0), "lock native image");
            for (int y=0; y<600; ++y) for (int x=0; x<800; ++x)
                reinterpret_cast<DWORD*>(static_cast<char*>(bits.pBits) + y*bits.Pitch)[x] = Pattern(x,y);
            HR(back->UnlockRect(), "unlock native image"); Drop(back);
            HR(device->SetRenderState(D3DRS_ALPHABLENDENABLE, TRUE), "sentinel blend");
            HR(device->SetTextureStageState(0, D3DTSS_MAGFILTER, D3DTEXF_LINEAR), "sentinel filter");
            D3DVIEWPORT8 view{3, 4, 600, 400, 0.2f, 0.8f};
            HR(device->SetViewport(&view), "sentinel viewport");
            HR(wrapped->ScaleFrame(size.x, size.y), "GPU point scaling");
            DWORD blend=0, filter=0; D3DVIEWPORT8 restored{};
            HR(device->GetRenderState(D3DRS_ALPHABLENDENABLE, &blend), "read blend");
            HR(device->GetTextureStageState(0, D3DTSS_MAGFILTER, &filter), "read filter");
            HR(device->GetViewport(&restored), "read viewport");
            Require(blend == TRUE && filter == D3DTEXF_LINEAR && memcmp(&view, &restored, sizeof(view)) == 0, "restore game state");
            HR(wrapped->TestTarget()->LockRect(&bits, nullptr, D3DLOCK_READONLY), "read scaled GPU pixels");
            int mismatches=0;
            auto area=FitScaleArea(size.x,size.y,800,600);
            Require(area.width<=size.x&&area.height<=size.y&&std::abs(area.width*600-area.height*800)<800,"fallback preserves 4:3 with black bars");
            for (int y=0; y<size.y; ++y) for (int x=0; x<size.x; ++x) {
                int sx = ScaleCoordinate(x-area.x,800,area.width);
                int sy = ScaleCoordinate(y-area.y,600,area.height);
                DWORD got = reinterpret_cast<DWORD*>(static_cast<char*>(bits.pBits) + y*bits.Pitch)[x] & 0xffffff;
                DWORD expected = sx>=0 && sx<800 && sy>=0 && sy<600 ? Pattern(sx,sy)&0xffffff : 0;
                if (got != expected) {
                    if (mismatches < 5) printf("mismatch (%d,%d)->(%d,%d) got=%06lx expected=%06lx nearX=%06lx nearY=%06lx\n", x,y,sx,sy,got,Pattern(sx,sy)&0xffffff,Pattern(sx-1,sy)&0xffffff,Pattern(sx,sy-1)&0xffffff);
                    ++mismatches;
                }
            }
            HR(wrapped->TestTarget()->UnlockRect(), "unlock scaled image");
            printf("GPU %ldx%ld pass=%d pixel_mismatches=%d\n", size.x, size.y, iteration, mismatches);
            Require(mismatches == 0, "exact nearest-neighbor pixels, no bilinear blur");
            SetWindowPos(hwnd, nullptr, 0, 0, size.x, size.y, SWP_NOMOVE | SWP_NOZORDER | SWP_NOACTIVATE);
            RECT actualClient{}; GetClientRect(hwnd, &actualClient);
            Require(actualClient.right >= 800 && actualClient.bottom >= 600, "minimum client dimensions");
            size = {actualClient.right, actualClient.bottom};
            area=FitScaleArea(size.x,size.y,800,600);
            for (UINT message : {WM_MOUSEMOVE, WM_LBUTTONDOWN, WM_LBUTTONUP, WM_RBUTTONDBLCLK, WM_MBUTTONDOWN, WM_XBUTTONUP}) {
                // Exercise the real subclass, not just a standalone math helper.
                for (POINT point : {POINT{size.x/2,size.y/2}, POINT{size.x-12,size.y-12}, POINT{-1,-1}}) {
                    Require(SendMessageW(hwnd, message, MK_SHIFT, MAKELPARAM(point.x,point.y)) == 42, "forward native handler return");
                    Require(observedMessage == message && observedFlags == MK_SHIFT, "retain mouse event and flags");
                    Require(short(LOWORD(observedPoint)) == ScaleCoordinate(point.x-area.x,800,area.width) &&
                            short(HIWORD(observedPoint)) == ScaleCoordinate(point.y-area.y,600,area.height), "message coordinates cover entire scaled client exactly once");
                }
            }
            POINT wheel{size.x-12,size.y-12};
            ClientToScreen(hwnd,&wheel);
            SendMessageW(hwnd,WM_MOUSEWHEEL,MAKEWPARAM(MK_CONTROL,120),MAKELPARAM(wheel.x,wheel.y));
            POINT wheelLogical{short(LOWORD(observedPoint)),short(HIWORD(observedPoint))};
            ScreenToClient(hwnd,&wheelLogical);
            Require(wheelLogical.x == ScaleCoordinate(size.x-12-area.x,800,area.width) && wheelLogical.y == ScaleCoordinate(size.y-12-area.y,600,area.height), "wheel screen origin preserved");
            Require(observedFlags == MAKEWPARAM(MK_CONTROL,120), "wheel delta retained");
            RECT r{}; GetWindowRect(hwnd, &r);
            Require(SendMessageW(hwnd, WM_NCHITTEST, 0, MAKELPARAM(r.left+1,r.top+size.y/2)) == HTLEFT, "left edge remains active");
            Require(SendMessageW(hwnd, WM_NCHITTEST, 0, MAKELPARAM(r.right-2,r.bottom-2)) == HTBOTTOMRIGHT, "corner remains active");
            Require(SendMessageW(hwnd, WM_NCHITTEST, 0, MAKELPARAM(r.left+50,r.top+80)) == HTCLIENT, "interior remains clickable");
            Require(SendMessageW(hwnd, WM_NCHITTEST, 0, MAKELPARAM(r.left-1,r.top+20)) == HTNOWHERE, "outside is not a resize edge");
            Require(SendMessageW(hwnd, WM_NCHITTEST, 0, MAKELPARAM(r.right-2,r.top+size.y/2)) == HTRIGHT, "right edge");
            Require(SendMessageW(hwnd, WM_NCHITTEST, 0, MAKELPARAM(r.left+size.x/2,r.top+1)) == HTTOP, "top edge");
            Require(SendMessageW(hwnd, WM_NCHITTEST, 0, MAKELPARAM(r.left+size.x/2,r.bottom-2)) == HTBOTTOM, "bottom edge");
            RECT nccalc = r;
            Require(SendMessageW(hwnd, WM_NCCALCSIZE, 0, LPARAM(&nccalc)) == 0 && nccalc.top>r.top && nccalc.left>r.left, "native title bar is outside client area");
            SetWindowLongPtrW(hwnd, GWL_STYLE, WS_POPUP);
            Require((GetWindowLongPtrW(hwnd, GWL_STYLE) & WS_THICKFRAME) != 0, "style change cannot remove edges");
            auto* state = static_cast<ScaleWindow*>(GetPropW(hwnd, L"QQTang.ClearScale.Window.v1"));
            Require(state != nullptr, "per-window state");
            SetWindowLongPtrW(hwnd, GWLP_WNDPROC, LONG_PTR(state->previous));
            MaintainScaleWindow(*state);
            Require(SendMessageW(hwnd, WM_NCHITTEST, 0, MAKELPARAM(r.left+1,r.top+size.y/2)) == HTLEFT, "native procedure reinstalls cannot remove edges");
        }
        HR(device->Reset(&pp), "reset releases scale resources");
    }
    Require(device->Release() == 0, "release wrapper device");
    Require(factory->Release() == 0, "release wrapper factory");
    DestroyWindow(hwnd);
    puts("PASS: GPU pixels, mouse-message mapping, state restoration, resize edges, reset and release");
    return 0;
}
