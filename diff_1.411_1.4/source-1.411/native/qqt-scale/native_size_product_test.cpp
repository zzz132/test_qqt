// Load the actual delivered DLL through its public export. All windows belong
// to this process and stay hidden. No foreground, keyboard or global input.
#include "compat.h"
#include <cstdio>
#include <cstdlib>

static bool closeSeen = false;
static unsigned checks = 0;
static void Check(bool ok, const char* why) {
    ++checks;
    if (!ok) { std::fprintf(stderr, "FAIL: %s\n", why); std::exit(1); }
}
static LRESULT CALLBACK Observe(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (msg == WM_CLOSE) { closeSeen = true; return 0; }
    return DefWindowProcW(hwnd, msg, wp, lp);
}
struct Search { HWND owner; HWND button; unsigned count; };
static BOOL CALLBACK FindButton(HWND hwnd, LPARAM data) {
    auto& search = *reinterpret_cast<Search*>(data);
    wchar_t name[128]{};
    GetClassNameW(hwnd, name, 128);
    if (!lstrcmpW(name, L"QQTang.ClearScale.NativeSizeButton.v1") &&
        GetWindow(hwnd, GW_OWNER) == search.owner) {
        search.button = hwnd; ++search.count;
    }
    return TRUE;
}
static void Size(HWND hwnd, int width, int height) {
    RECT client{}; Check(GetClientRect(hwnd, &client) != FALSE, "read actual client");
    Check(client.right == width && client.bottom == height, "exact physical client pixels");
    Check(!IsWindowVisible(hwnd), "test owner stays hidden");
}
static void Click(HWND button, int part) {
    // Hidden owners intentionally do not place the strip on screen. Give the
    // hidden popup its normal four-part rectangle, without showing it.
    Check(SetWindowPos(button, nullptr, 0, 0, 188, 30,
          SWP_NOMOVE | SWP_NOZORDER | SWP_NOACTIVATE) != FALSE, "size hidden caption strip");
    const LPARAM point = MAKELPARAM((2 * part + 1) * 188 / 8, 15);
    SendMessageW(button, WM_LBUTTONDOWN, MK_LBUTTON, point);
    SendMessageW(button, WM_LBUTTONUP, 0, point);
}
int main(int argc, char** argv) {
    Check(argc == 2, "supply the candidate d3d8.dll path");
    Check(SetProcessDPIAware() != FALSE, "test uses physical pixel coordinates");
    HMODULE dll = LoadLibraryA(argv[1]); Check(dll != nullptr, "load actual product DLL");
    using Create = IDirect3D8* (WINAPI*)(UINT);
    auto create = reinterpret_cast<Create>(GetProcAddress(dll, "Direct3DCreate8"));
    Check(create != nullptr, "public Direct3DCreate8 export");
    WNDCLASSW wc{}; wc.lpfnWndProc = Observe; wc.hInstance = GetModuleHandleW(nullptr);
    wc.lpszClassName = L"QQTang.NativeSize.Product.Test";
    Check(RegisterClassW(&wc) != 0, "register owned test window");
    HWND owner = CreateWindowW(wc.lpszClassName, L"hidden product size check",
        WS_OVERLAPPEDWINDOW, 0, 0, 800, 600, nullptr, nullptr, wc.hInstance, nullptr);
    Check(owner != nullptr && !IsWindowVisible(owner), "create hidden owner");
    IDirect3D8* api = create(D3D_SDK_VERSION); Check(api != nullptr, "real proxy factory");
    D3DDISPLAYMODE mode{};
    Check(SUCCEEDED(api->GetAdapterDisplayMode(0, &mode)), "read actual display format");
    D3DPRESENT_PARAMETERS pp{}; pp.BackBufferWidth = 800; pp.BackBufferHeight = 600;
    pp.BackBufferFormat = mode.Format; pp.BackBufferCount = 1;
    pp.SwapEffect = D3DSWAPEFFECT_COPY; pp.Windowed = TRUE; pp.hDeviceWindow = owner;
    IDirect3DDevice8* device = nullptr;
    Check(SUCCEEDED(api->CreateDevice(0, D3DDEVTYPE_HAL, owner,
        D3DCREATE_SOFTWARE_VERTEXPROCESSING, &pp, &device)), "real product GPU device");
    Search search{owner, nullptr, 0}; EnumWindows(FindButton, reinterpret_cast<LPARAM>(&search));
    Check(search.count == 1 && search.button, "delivered DLL creates exactly one size control");
    Check(!IsWindowVisible(search.button), "hidden owner keeps size control hidden");
    Check((GetWindowLongPtrW(search.button, GWL_EXSTYLE) & WS_EX_NOACTIVATE) != 0,
        "control cannot activate the game");
    Size(owner, 1200, 900);
    Click(search.button, 1); Size(owner, 800, 600);
    Click(search.button, 2); Size(owner, 1200, 900);
    Check(!IsZoomed(owner), "1200x900 preset permits further manual resizing");
    Click(search.button, 1); Size(owner, 800, 600);
    Check(SUCCEEDED(device->Clear(0, nullptr, D3DCLEAR_TARGET, 0xff123456, 1, 0)), "GPU clear");
    Check(SUCCEEDED(device->Present(nullptr, nullptr, nullptr, nullptr)), "GPU present");
    Click(search.button, 3); Check(closeSeen, "close forwards original window cleanup");
    device->Release(); api->Release(); DestroyWindow(owner);
    Check(!IsWindow(search.button), "owner destruction removes size control");
    FreeLibrary(dll);
    std::printf("PASS: %u actual product DLL / GPU / hidden size-control checks\n", checks);
    return 0;
}
