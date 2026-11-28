// d3d8_exact_outer_probe.cpp - Phase4 QA-only pixel-contract probe for the
// exact-HD private scaler entry.
//
// Runs on a private, non-input QQT.PeerLab.20261114.* desktop, verifies that
// itself, loads d3d8.dll from its own directory by absolute path, creates a
// NOACTIVATE|TOOLWINDOW popup, one HAL device, draws four solid logical
// quadrants with untransformed vertices, then reads the frame back through the
// exact source's defined logical path (Device::GetRenderTarget proxy ->
// DirtyCache::Capture -> CopyRects -> LockRect).
//
// No game Client/server/helper, no Default window, no visible show.

#include <windows.h>
#include <d3d8.h>

#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

namespace {

const wchar_t kOwnPrefix[] = L"QQT.PeerLab.20261114.";
const wchar_t kWindowClass[] = L"QQT.PeerLab.ExactOuterProbe";

struct Sample
{
    int x, y;
    DWORD argb;
    bool matches;
};

struct ColorHits
{
    int counts[4];
    int firstX[4];
    int firstY[4];
    int lastX[4];
    int lastY[4];
};

const DWORD kColors[4] = {0xFF2020E0ul, 0xFF20E020ul, 0xFFE02020ul, 0xFFE0E0E0ul};

std::string narrow(const wchar_t* text)
{
    if (text == nullptr) return std::string();
    const int size = WideCharToMultiByte(CP_UTF8, 0, text, -1, nullptr, 0, nullptr, nullptr);
    if (size <= 1) return std::string();
    std::string out(static_cast<size_t>(size - 1), '\0');
    WideCharToMultiByte(CP_UTF8, 0, text, -1, out.data(), size, nullptr, nullptr);
    return out;
}
std::string q(const std::wstring& text)
{
    std::string out = "\"";
    for (char ch : narrow(text.c_str()))
    {
        if (ch == '"' || ch == '\\') { out += '\\'; out += ch; }
        else out += ch;
    }
    out += "\"";
    return out;
}
std::string q(const std::string& text)
{
    std::string out = "\"";
    for (char ch : text)
    {
        if (ch == '"' || ch == '\\') { out += '\\'; out += ch; }
        else out += ch;
    }
    out += "\"";
    return out;
}
std::string jbool(bool value) { return value ? "true" : "false"; }
std::string num(long long value)
{
    char buffer[32];
    std::snprintf(buffer, sizeof(buffer), "%lld", value);
    return buffer;
}
std::string hx(unsigned long value)
{
    char buffer[16];
    std::snprintf(buffer, sizeof(buffer), "0x%08lX", value);
    return q(std::string(buffer));
}
std::string px(DWORD argb)
{
    char buffer[16];
    std::snprintf(buffer, sizeof(buffer), "0x%08lX", static_cast<unsigned long>(argb));
    return q(std::string(buffer));
}
using Fields = std::vector<std::pair<std::string, std::string>>;
std::string obj(const Fields& fields)
{
    std::string out = "{";
    for (size_t i = 0; i < fields.size(); ++i)
    {
        if (i) out += ",";
        out += q(fields[i].first) + ":" + fields[i].second;
    }
    out += "}";
    return out;
}
const char* hr_name(long hr)
{
    switch (static_cast<unsigned long>(hr))
    {
    case 0x00000000ul: return "S_OK";
    case 0x00000001ul: return "S_FALSE";
    case 0x08760878ul: return "S_PRESENT_OCCLUDED";
    case 0x8876086Aul: return "D3DERR_NOTAVAILABLE";
    case 0x8876086Cul: return "D3DERR_INVALIDCALL";
    case 0x88760868ul: return "D3DERR_DEVICELOST";
    case 0x88760869ul: return "D3DERR_NOTRESET";
    case 0x80004005ul: return "E_FAIL";
    default: return "unknown";
    }
}

bool query_object_name(HANDLE handle, std::wstring& out)
{
    DWORD needed = 0;
    // A zero-length probe reports ERROR_INSUFFICIENT_BUFFER and the byte size.
    if (!GetUserObjectInformationW(handle, UOI_NAME, nullptr, 0, &needed) &&
        GetLastError() != ERROR_INSUFFICIENT_BUFFER)
        return false;
    std::vector<wchar_t> buffer(needed / sizeof(wchar_t) + 2, L'\0');
    if (!GetUserObjectInformationW(handle, UOI_NAME, buffer.data(),
                                   static_cast<DWORD>(buffer.size() * sizeof(wchar_t)), &needed))
        return false;
    out.assign(buffer.data());
    return !out.empty();
}

struct DesktopState
{
    std::wstring thread_desktop;
    std::wstring input_desktop;
    std::wstring station;
    bool verified = false;
    std::vector<std::string> reasons;

    Fields fields() const
    {
        return {{"thread_desktop", q(thread_desktop)},
                {"input_desktop", q(input_desktop)},
                {"window_station", q(station)},
                {"verified", jbool(verified)}};
    }
};

DesktopState read_desktop()
{
    DesktopState state;
    const HDESK thread = GetThreadDesktop(GetCurrentThreadId());
    if (!thread || !query_object_name(thread, state.thread_desktop))
        state.reasons.push_back("thread desktop name unavailable");
    const HDESK input = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS);
    if (!input) state.reasons.push_back("OpenInputDesktop failed");
    else
    {
        if (!query_object_name(input, state.input_desktop))
            state.reasons.push_back("input desktop name unavailable");
        CloseDesktop(input);
    }
    const HWINSTA station = GetProcessWindowStation();
    if (!station || !query_object_name(station, state.station))
        state.reasons.push_back("window station name unavailable");
    const size_t prefix = wcslen(kOwnPrefix);
    if (state.thread_desktop.size() <= prefix ||
        _wcsnicmp(state.thread_desktop.c_str(), kOwnPrefix, prefix) != 0)
        state.reasons.push_back("thread desktop is not QQT.PeerLab.20261114.*");
    if (state.input_desktop.empty()) state.reasons.push_back("input desktop name empty");
    if (_wcsicmp(state.thread_desktop.c_str(), state.input_desktop.c_str()) == 0)
        state.reasons.push_back("thread desktop equals the input desktop");
    if (_wcsicmp(state.station.c_str(), L"WinSta0") != 0)
        state.reasons.push_back("window station is not WinSta0");
    state.verified = state.reasons.empty();
    return state;
}

bool write_json(const wchar_t* path, const std::string& text)
{
    const HANDLE file = CreateFileW(path, GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS,
                                    FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE) return false;
    DWORD written = 0;
    const bool ok = WriteFile(file, text.data(), static_cast<DWORD>(text.size()), &written,
                              nullptr) != 0 && written == text.size();
    CloseHandle(file);
    return ok;
}

bool read_points(IDirect3DSurface8* surface, const std::vector<Sample>& points,
                 std::vector<Sample>& out, HRESULT& lock_hr, long long& pitch)
{
    if (surface == nullptr) return false;
    D3DLOCKED_RECT locked = {};
    lock_hr = surface->LockRect(&locked, nullptr, D3DLOCK_READONLY);
    if (FAILED(lock_hr) || locked.pBits == nullptr) return false;
    pitch = locked.Pitch;
    out.clear();
    for (const Sample& point : points)
    {
        Sample sample = point;
        const BYTE* row = static_cast<const BYTE*>(locked.pBits) + point.y * locked.Pitch;
        sample.argb = *reinterpret_cast<const DWORD*>(row + point.x * 4);
        sample.matches = (sample.argb & 0x00FFFFFFul) == (point.argb & 0x00FFFFFFul);
        out.push_back(sample);
    }
    surface->UnlockRect();
    return true;
}

ColorHits scan_surface(IDirect3DSurface8* surface, DWORD width, DWORD height)
{
    ColorHits hits = {};
    for (int i = 0; i < 4; ++i)
    {
        hits.firstX[i] = -1; hits.firstY[i] = -1;
        hits.lastX[i] = -1; hits.lastY[i] = -1;
    }
    if (surface == nullptr) return hits;
    D3DLOCKED_RECT locked = {};
    if (FAILED(surface->LockRect(&locked, nullptr, D3DLOCK_READONLY))) return hits;
    for (DWORD y = 0; y < height; ++y)
    {
        const DWORD* row = reinterpret_cast<const DWORD*>(static_cast<const BYTE*>(
            locked.pBits) + static_cast<size_t>(y) * locked.Pitch);
        for (DWORD x = 0; x < width; ++x)
        {
            for (int index = 0; index < 4; ++index)
            {
                if ((row[x] & 0x00FFFFFFul) == (kColors[index] & 0x00FFFFFFul))
                {
                    ++hits.counts[index];
                    if (hits.firstX[index] < 0) { hits.firstX[index] = int(x); hits.firstY[index] = int(y); }
                    hits.lastX[index] = int(x); hits.lastY[index] = int(y);
                }
            }
        }
    }
    surface->UnlockRect();
    return hits;
}

std::string samples_json(const std::vector<Sample>& samples)
{
    std::string out = "[";
    for (size_t i = 0; i < samples.size(); ++i)
    {
        if (i) out += ",";
        out += obj({{"x", num(samples[i].x)}, {"y", num(samples[i].y)},
                    {"argb", px(samples[i].argb)},
                    {"matches", jbool(samples[i].matches)}});
    }
    out += "]";
    return out;
}

// Transformed, pre-lit vertex: logical pixel coordinates with the .5 offset,
// the same shape the game's own untransformed 2D draws submit.
struct VertexT { float x, y, z, rhw; DWORD color; };

// Quadrant fill drawn in logical coordinates with untransformed vertices, so
// the device viewport transform (logical 800x600 -> physical 1200x900) applies.
const VertexT kQuadrants[6 * 4] = {
    // top-left: 0..400 x 0..300
    {-0.5, -0.5, 0, 1, kColors[0]}, {399.5, -0.5, 0, 1, kColors[0]}, {-0.5, 299.5, 0, 1, kColors[0]},
    {399.5, -0.5, 0, 1, kColors[0]}, {399.5, 299.5, 0, 1, kColors[0]}, {-0.5, 299.5, 0, 1, kColors[0]},
    // top-right
    {399.5, -0.5, 0, 1, kColors[1]}, {799.5, -0.5, 0, 1, kColors[1]}, {399.5, 299.5, 0, 1, kColors[1]},
    {799.5, -0.5, 0, 1, kColors[1]}, {799.5, 299.5, 0, 1, kColors[1]}, {399.5, 299.5, 0, 1, kColors[1]},
    // bottom-left
    {-0.5, 299.5, 0, 1, kColors[2]}, {399.5, 299.5, 0, 1, kColors[2]}, {-0.5, 599.5, 0, 1, kColors[2]},
    {399.5, 299.5, 0, 1, kColors[2]}, {399.5, 599.5, 0, 1, kColors[2]}, {-0.5, 599.5, 0, 1, kColors[2]},
    // bottom-right
    {399.5, 299.5, 0, 1, kColors[3]}, {799.5, 299.5, 0, 1, kColors[3]}, {399.5, 599.5, 0, 1, kColors[3]},
    {799.5, 299.5, 0, 1, kColors[3]}, {799.5, 599.5, 0, 1, kColors[3]}, {399.5, 599.5, 0, 1, kColors[3]},
};

}  // namespace

int wmain(int argc, wchar_t** argv)
{
    if (argc != 3)
    {
        std::fwprintf(stderr, L"usage: d3d8_exact_outer_probe.exe <result.json> <expected-desktop>\n");
        return 2;
    }
    const std::wstring result_path = argv[1];
    const std::wstring expected = argv[2];
    const DesktopState before = read_desktop();

    STARTUPINFOW startup_info = {};
    startup_info.cb = sizeof(startup_info);
    GetStartupInfoW(&startup_info);
    BOOL in_job = FALSE;
    IsProcessInJob(GetCurrentProcess(), nullptr, &in_job);

    wchar_t exe_path[MAX_PATH] = {};
    GetModuleFileNameW(nullptr, exe_path, MAX_PATH);
    std::wstring dir(exe_path);
    dir.resize(dir.find_last_of(L"\\/"));
    const std::wstring dll_path = dir + L"\\d3d8.dll";

    Fields root;
    root.push_back({"schema", q("qqt-peer-private-renderer-phase4-exact-outer-probe-v1")});
    root.push_back({"pid", num(GetCurrentProcessId())});
    root.push_back({"d3d8_dll", q(dll_path)});
    root.push_back({"expected_name", q(expected)});
    root.push_back({"desktop_before", obj(before.fields())});
    root.push_back({"startup", obj({{"lp_desktop", q(std::wstring(startup_info.lpDesktop ?
        startup_info.lpDesktop : L""))}, {"in_job_object", jbool(in_job != FALSE)}})});
    if (!before.verified || before.thread_desktop != expected)
    {
        root.push_back({"refused", jbool(true)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("EXACT_OUTER_PROBE %s\n", text.c_str());
        return 3;
    }

    const HMODULE module = LoadLibraryW(dll_path.c_str());
    if (module == nullptr)
    {
        root.push_back({"load_error", hx(static_cast<unsigned long>(GetLastError()))});
        root.push_back({"completed", jbool(false)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("EXACT_OUTER_PROBE %s\n", text.c_str());
        return 0;
    }
    wchar_t loaded_path[MAX_PATH] = {};
    GetModuleFileNameW(module, loaded_path, MAX_PATH);
    root.push_back({"loaded_module", obj({{"path", q(std::wstring(loaded_path))},
                                          {"expected_qa_path", jbool(dll_path == loaded_path)}})});

    using PFN_Create8 = IDirect3D8* (WINAPI*)(UINT);
    const PFN_Create8 create8 = reinterpret_cast<PFN_Create8>(
        GetProcAddress(module, "Direct3DCreate8"));
    IDirect3D8* d3d = create8 != nullptr ? create8(D3D_SDK_VERSION) : nullptr;
    root.push_back({"factory", obj({{"resolved", jbool(create8 != nullptr)},
                                    {"created", jbool(d3d != nullptr)}})});
    {
        const std::wstring expected_translator = dir + L"\\qqt-private-d3d8to9.dll";
        const HMODULE translator = GetModuleHandleW(L"qqt-private-d3d8to9.dll");
        wchar_t translator_path[MAX_PATH] = {};
        if (translator != nullptr) GetModuleFileNameW(translator, translator_path, MAX_PATH);
        root.push_back({"translator_module", obj(
            {{"loaded", jbool(translator != nullptr)},
             {"path", q(std::wstring(translator_path))},
             {"expected_sibling", q(expected_translator)},
             {"path_matches", jbool(translator != nullptr &&
                                    expected_translator == translator_path)}})});
    }
    if (d3d == nullptr)
    {
        root.push_back({"completed", jbool(false)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("EXACT_OUTER_PROBE %s\n", text.c_str());
        FreeLibrary(module);
        return 0;
    }

    WNDCLASSEXW wc = {};
    wc.cbSize = sizeof(wc);
    wc.style = CS_CLASSDC;
    wc.lpfnWndProc = DefWindowProcW;
    wc.hInstance = GetModuleHandleW(nullptr);
    wc.lpszClassName = kWindowClass;
    const ATOM atom = RegisterClassExW(&wc);
    HWND hwnd = atom != 0 ? CreateWindowExW(WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW,
        kWindowClass, L"", WS_POPUP, 0, 0, 800, 600, nullptr, nullptr, wc.hInstance, nullptr) : nullptr;
    root.push_back({"window", obj({{"created", jbool(hwnd != nullptr)},
                                   {"ex_style", hx(hwnd != nullptr ? static_cast<unsigned long>(
                                       GetWindowLongPtrW(hwnd, GWL_EXSTYLE)) : 0)},
                                   {"visible_after_create", jbool(hwnd != nullptr &&
                                       IsWindowVisible(hwnd) != FALSE)}})});

    D3DPRESENT_PARAMETERS present = {};
    present.BackBufferWidth = 800;
    present.BackBufferHeight = 600;
    present.BackBufferFormat = D3DFMT_X8R8G8B8;
    present.BackBufferCount = 1;
    present.MultiSampleType = D3DMULTISAMPLE_NONE;
    present.SwapEffect = D3DSWAPEFFECT_DISCARD;
    present.hDeviceWindow = hwnd;
    present.Windowed = TRUE;
    present.FullScreen_PresentationInterval = D3DPRESENT_INTERVAL_IMMEDIATE;
    present.Flags = D3DPRESENTFLAG_LOCKABLE_BACKBUFFER;

    IDirect3DDevice8* device = nullptr;
    HRESULT device_hr = E_FAIL;
    if (hwnd != nullptr)
        device_hr = d3d->CreateDevice(0, D3DDEVTYPE_HAL, hwnd,
                                      D3DCREATE_SOFTWARE_VERTEXPROCESSING, &present, &device);
    root.push_back({"device", obj({{"hr", hx(static_cast<unsigned long>(device_hr))},
                                   {"name", q(std::string(hr_name(device_hr)))},
                                   {"created", jbool(device != nullptr)}})});
    if (device == nullptr)
    {
        if (hwnd != nullptr) DestroyWindow(hwnd);
        if (atom != 0) UnregisterClassW(kWindowClass, wc.hInstance);
        d3d->Release();
        FreeLibrary(module);
        root.push_back({"completed", jbool(false)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("EXACT_OUTER_PROBE %s\n", text.c_str());
        return 0;
    }

    RECT client = {};
    GetClientRect(hwnd, &client);
    D3DVIEWPORT8 viewport = {};
    device->GetViewport(&viewport);
    IDirect3DSurface8* proxy = nullptr;
    device->GetRenderTarget(&proxy);
    D3DSURFACE_DESC proxy_desc = {};
    if (proxy != nullptr) proxy->GetDesc(&proxy_desc);
    root.push_back({"raster", obj({{"client_width", num(client.right - client.left)},
                                   {"client_height", num(client.bottom - client.top)},
                                   {"viewport_x", num(viewport.X)}, {"viewport_y", num(viewport.Y)},
                                   {"viewport_width", num(viewport.Width)},
                                   {"viewport_height", num(viewport.Height)},
                                   {"render_target_width", num(proxy_desc.Width)},
                                   {"render_target_height", num(proxy_desc.Height)},
                                   {"render_target_format", num(proxy_desc.Format)}})});
    if (proxy != nullptr) { proxy->Release(); proxy = nullptr; }

    // Decisive control: clear the present frame to one known colour and read it
    // back through the same logical proxy before any geometry is submitted.
    // If this does not return the clear colour, the capture/mapping path -- not
    // the vertex geometry -- is what lost the pixels.
    {
        Fields red = {{"path", q("logical_proxy_after_red_clear")}};
        const HRESULT red_clear_hr = device->Clear(0, nullptr, D3DCLEAR_TARGET,
                                                   D3DCOLOR_XRGB(255, 0, 0), 1.0f, 0);
        IDirect3DSurface8* image3 = nullptr;
        IDirect3DSurface8* proxy3 = nullptr;
        device->CreateImageSurface(800, 600, D3DFMT_X8R8G8B8, &image3);
        device->GetRenderTarget(&proxy3);
        HRESULT copy3 = E_FAIL;
        HRESULT lock3 = E_FAIL;
        long long pitch3 = 0;
        std::vector<Sample> red_samples;
        const std::vector<Sample> red_points = {{200, 150, 0xFFFF0000ul, false},
                                               {600, 150, 0xFFFF0000ul, false},
                                               {200, 450, 0xFFFF0000ul, false},
                                               {600, 450, 0xFFFF0000ul, false}};
        if (image3 != nullptr && proxy3 != nullptr)
        {
            copy3 = device->CopyRects(proxy3, nullptr, 0, image3, nullptr);
            if (SUCCEEDED(copy3)) read_points(image3, red_points, red_samples, lock3, pitch3);
        }
        bool red_all = red_samples.size() == 4;
        for (const Sample& sample : red_samples) red_all = red_all && sample.matches;
        red.push_back({"clear_hr", hx(static_cast<unsigned long>(red_clear_hr))});
        red.push_back({"copy_hr", hx(static_cast<unsigned long>(copy3))});
        red.push_back({"all_match", jbool(red_all)});
        red.push_back({"samples", samples_json(red_samples)});
        root.push_back({"readback_after_red_clear", obj(red)});
        if (image3 != nullptr) image3->Release();
        if (proxy3 != nullptr) proxy3->Release();
    }

    // Logical 0..800 x 0..600 with the device's own viewport transform; four
    // flat colours so the exact source's 1.5x raster and downscale contract
    // can be sampled away from quadrant seams.
    const HRESULT begin_hr = device->BeginScene();
    const HRESULT fvf_hr = device->SetVertexShader(D3DFVF_XYZRHW | D3DFVF_DIFFUSE);
    const HRESULT lighting_hr = device->SetRenderState(D3DRS_LIGHTING, FALSE);
    const HRESULT zenable_hr = device->SetRenderState(D3DRS_ZENABLE, FALSE);
    const HRESULT cull_hr = device->SetRenderState(D3DRS_CULLMODE, D3DCULL_NONE);
    const HRESULT colorop_hr = device->SetTextureStageState(0, D3DTSS_COLOROP, D3DTOP_SELECTARG1);
    const HRESULT colorarg_hr = device->SetTextureStageState(0, D3DTSS_COLORARG1, D3DTA_DIFFUSE);
    const HRESULT alphaop_hr = device->SetTextureStageState(0, D3DTSS_ALPHAOP, D3DTOP_SELECTARG1);
    const HRESULT alphaarg_hr = device->SetTextureStageState(0, D3DTSS_ALPHAARG1, D3DTA_DIFFUSE);
    const HRESULT texture_hr = device->SetTexture(0, nullptr);
    D3DMATRIX identity = {};
    identity._11 = identity._22 = identity._33 = identity._44 = 1.0f;
    const HRESULT world_hr = device->SetTransform(D3DTS_WORLD, &identity);
    const HRESULT view_hr = device->SetTransform(D3DTS_VIEW, &identity);
    D3DMATRIX ortho = {};
    ortho._11 = 2.0f / 800.0f; ortho._22 = -2.0f / 600.0f; ortho._33 = 1.0f; ortho._44 = 1.0f;
    ortho._41 = -1.0f; ortho._42 = 1.0f;
    const HRESULT proj_hr = device->SetTransform(D3DTS_PROJECTION, &ortho);
    const HRESULT clear_hr = device->Clear(0, nullptr, D3DCLEAR_TARGET,
                                           D3DCOLOR_XRGB(0, 0, 0), 1.0f, 0);
    const HRESULT draw_hr = device->DrawPrimitiveUP(D3DPT_TRIANGLELIST, 8, kQuadrants,
                                                    sizeof(VertexT));
    const HRESULT end_hr = device->EndScene();
    root.push_back({"draw", obj({{"begin_hr", hx(static_cast<unsigned long>(begin_hr))},
                                 {"set_fvf_hr", hx(static_cast<unsigned long>(fvf_hr))},
                                 {"lighting_hr", hx(static_cast<unsigned long>(lighting_hr))},
                                 {"zenable_hr", hx(static_cast<unsigned long>(zenable_hr))},
                                 {"cull_hr", hx(static_cast<unsigned long>(cull_hr))},
                                 {"colorop_hr", hx(static_cast<unsigned long>(colorop_hr))},
                                 {"colorarg_hr", hx(static_cast<unsigned long>(colorarg_hr))},
                                 {"alphaop_hr", hx(static_cast<unsigned long>(alphaop_hr))},
                                 {"alphaarg_hr", hx(static_cast<unsigned long>(alphaarg_hr))},
                                 {"texture_hr", hx(static_cast<unsigned long>(texture_hr))},
                                 {"world_hr", hx(static_cast<unsigned long>(world_hr))},
                                 {"view_hr", hx(static_cast<unsigned long>(view_hr))},
                                 {"proj_hr", hx(static_cast<unsigned long>(proj_hr))},
                                 {"clear_hr", hx(static_cast<unsigned long>(clear_hr))},
                                 {"draw_hr", hx(static_cast<unsigned long>(draw_hr))},
                                 {"end_hr", hx(static_cast<unsigned long>(end_hr))}})});
    // Readback A: the exact source's logical proxy surface. CopyRects from
    // that proxy is what DirtyCache::Capture defines: current physical frame ->
    // logicalResolve_ (linear) -> logical backbuffer. Pixels are sampled at
    // logical coordinates, 50px away from the 400/300 seams.
    const DWORD logical_points[4] = {kColors[0], kColors[1], kColors[2], kColors[3]};
    std::vector<Sample> logical_expected = {
        {200, 150, logical_points[0], false}, {600, 150, logical_points[1], false},
        {200, 450, logical_points[2], false}, {600, 450, logical_points[3], false}};

    // Second pass: identical quadrants expressed in physical (output) pixel
    // coordinates. If this fills the fixed logical sample points, the physical
    // target really is at output resolution and only the untransformed-vertex
    // viewport scale is missing from the first pass.
    {
        VertexT physical[6 * 4];
        for (size_t i = 0; i < sizeof(kQuadrants) / sizeof(kQuadrants[0]); ++i)
        {
            physical[i] = kQuadrants[i];
            physical[i].x = (kQuadrants[i].x + 0.5f) * 1.5f - 0.5f;
            physical[i].y = (kQuadrants[i].y + 0.5f) * 1.5f - 0.5f;
        }
        const HRESULT clear2_hr = device->Clear(0, nullptr, D3DCLEAR_TARGET,
                                                D3DCOLOR_XRGB(0, 0, 0), 1.0f, 0);
        const HRESULT draw2_hr = device->BeginScene();
        const HRESULT prim2_hr = device->DrawPrimitiveUP(D3DPT_TRIANGLELIST, 8, physical,
                                                         sizeof(VertexT));
        const HRESULT end2_hr = device->EndScene();
        Fields phys = {{"path", q("logical_proxy_physical_space_quadrants")},
                       {"clear_hr", hx(static_cast<unsigned long>(clear2_hr))},
                       {"begin_hr", hx(static_cast<unsigned long>(draw2_hr))},
                       {"draw_hr", hx(static_cast<unsigned long>(prim2_hr))},
                       {"end_hr", hx(static_cast<unsigned long>(end2_hr))}};
        IDirect3DSurface8* image4 = nullptr;
        IDirect3DSurface8* proxy4 = nullptr;
        device->CreateImageSurface(800, 600, D3DFMT_X8R8G8B8, &image4);
        device->GetRenderTarget(&proxy4);
        HRESULT copy4 = E_FAIL;
        HRESULT lock4 = E_FAIL;
        long long pitch4 = 0;
        std::vector<Sample> samples4;
        if (image4 != nullptr && proxy4 != nullptr)
        {
            copy4 = device->CopyRects(proxy4, nullptr, 0, image4, nullptr);
            if (SUCCEEDED(copy4)) read_points(image4, logical_expected, samples4, lock4, pitch4);
        }
        bool all4 = samples4.size() == 4;
        for (const Sample& sample : samples4) all4 = all4 && sample.matches;
        phys.push_back({"copy_hr", hx(static_cast<unsigned long>(copy4))});
        phys.push_back({"lock_hr", hx(static_cast<unsigned long>(lock4))});
        phys.push_back({"all_match", jbool(all4)});
        phys.push_back({"samples", samples_json(samples4)});
        root.push_back({"readback_physical_pass", obj(phys)});
        if (image4 != nullptr) image4->Release();
        if (proxy4 != nullptr) proxy4->Release();
    }

    // Third pass: the game's real path -- transformed vertices (D3DFVF_XYZ)
    // with the ortho matrix over the logical 0..800 x 0..600 scene, letting the
    // exact source's physical viewport rasterize at output size. This is the
    // definition the source itself uses (NativeFrame::Physical(viewport)).
    {
        struct VertexX { float x, y, z; DWORD color; };
        VertexX transformed[6 * 4];
        for (size_t i = 0; i < sizeof(kQuadrants) / sizeof(kQuadrants[0]); ++i)
        {
            transformed[i].x = kQuadrants[i].x + 0.5f;
            transformed[i].y = kQuadrants[i].y + 0.5f;
            transformed[i].z = 0.0f;
            transformed[i].color = kQuadrants[i].color;
        }
        const HRESULT clear3_hr = device->Clear(0, nullptr, D3DCLEAR_TARGET,
                                                D3DCOLOR_XRGB(0, 0, 0), 1.0f, 0);
        const HRESULT begin3_hr = device->BeginScene();
        const HRESULT fvf3_hr = device->SetVertexShader(D3DFVF_XYZ | D3DFVF_DIFFUSE);
        const HRESULT draw3_hr = device->DrawPrimitiveUP(D3DPT_TRIANGLELIST, 8, transformed,
                                                         sizeof(VertexX));
        const HRESULT end3_hr = device->EndScene();
        Fields tx = {{"path", q("logical_proxy_transformed_logical_quadrants")},
                     {"clear_hr", hx(static_cast<unsigned long>(clear3_hr))},
                     {"begin_hr", hx(static_cast<unsigned long>(begin3_hr))},
                     {"set_fvf_hr", hx(static_cast<unsigned long>(fvf3_hr))},
                     {"draw_hr", hx(static_cast<unsigned long>(draw3_hr))},
                     {"end_hr", hx(static_cast<unsigned long>(end3_hr))}};
        IDirect3DSurface8* image5 = nullptr;
        IDirect3DSurface8* proxy5 = nullptr;
        device->CreateImageSurface(800, 600, D3DFMT_X8R8G8B8, &image5);
        device->GetRenderTarget(&proxy5);
        HRESULT copy5 = E_FAIL;
        HRESULT lock5 = E_FAIL;
        long long pitch5 = 0;
        std::vector<Sample> samples5;
        ColorHits hits5 = {};
        if (image5 != nullptr && proxy5 != nullptr)
        {
            copy5 = device->CopyRects(proxy5, nullptr, 0, image5, nullptr);
            if (SUCCEEDED(copy5))
            {
                read_points(image5, logical_expected, samples5, lock5, pitch5);
                hits5 = scan_surface(image5, 800, 600);
            }
        }
        bool all5 = samples5.size() == 4;
        for (const Sample& sample : samples5) all5 = all5 && sample.matches;
        tx.push_back({"copy_hr", hx(static_cast<unsigned long>(copy5))});
        tx.push_back({"lock_hr", hx(static_cast<unsigned long>(lock5))});
        tx.push_back({"all_match", jbool(all5)});
        tx.push_back({"samples", samples_json(samples5)});
        tx.push_back({"color_counts", "[" + num(hits5.counts[0]) + "," + num(hits5.counts[1]) +
                                      "," + num(hits5.counts[2]) + "," + num(hits5.counts[3]) + "]"});
        root.push_back({"readback_transformed_pass", obj(tx)});
        if (image5 != nullptr) image5->Release();
        if (proxy5 != nullptr) proxy5->Release();
    }

    // Pre-Present readback: separates "draw never reached the native target"
    // from "Present destroyed the retained additional swapchain content".
    {
        Fields pre = {{"path", q("logical_proxy_copyrects_pre_present")}};
        IDirect3DSurface8* proxy2 = nullptr;
        IDirect3DSurface8* image2 = nullptr;
        device->GetRenderTarget(&proxy2);
        device->CreateImageSurface(800, 600, D3DFMT_X8R8G8B8, &image2);
        HRESULT copy2 = E_FAIL;
        HRESULT lock2 = E_FAIL;
        long long pitch2 = 0;
        std::vector<Sample> samples2;
        D3DSURFACE_DESC pd2 = {};
        if (proxy2 != nullptr) proxy2->GetDesc(&pd2);
        if (proxy2 != nullptr && image2 != nullptr)
        {
            copy2 = device->CopyRects(proxy2, nullptr, 0, image2, nullptr);
            if (SUCCEEDED(copy2)) read_points(image2, logical_expected, samples2, lock2, pitch2);
        }
        bool all2 = samples2.size() == 4;
        for (const Sample& sample : samples2) all2 = all2 && sample.matches;
        pre.push_back({"render_target_width", num(pd2.Width)});
        pre.push_back({"render_target_height", num(pd2.Height)});
        pre.push_back({"copy_hr", hx(static_cast<unsigned long>(copy2))});
        pre.push_back({"lock_hr", hx(static_cast<unsigned long>(lock2))});
        pre.push_back({"all_match", jbool(all2)});
        pre.push_back({"samples", samples_json(samples2)});
        root.push_back({"readback_pre_present", obj(pre)});
        if (image2 != nullptr) image2->Release();
        if (proxy2 != nullptr) proxy2->Release();
    }

    const HRESULT present_hr = device->Present(nullptr, nullptr, nullptr, nullptr);
    root.push_back({"present", obj({{"hr", hx(static_cast<unsigned long>(present_hr))},
                                    {"name", q(std::string(hr_name(present_hr)))}})});

    Fields readback_fields = {};
    std::string readback_name;
    bool readback_all = false;
    std::vector<Sample> readback_samples;
    {
        IDirect3DSurface8* image = nullptr;
        const HRESULT image_hr = device->CreateImageSurface(800, 600, D3DFMT_X8R8G8B8, &image);
        device->GetRenderTarget(&proxy);
        HRESULT copy_hr = E_FAIL;
        HRESULT lock_hr = E_FAIL;
        long long pitch = 0;
        bool locked = false;
        std::vector<int> counts;
        std::vector<int> firsts;
        if (image != nullptr && proxy != nullptr)
        {
            copy_hr = device->CopyRects(proxy, nullptr, 0, image, nullptr);
            if (SUCCEEDED(copy_hr))
                locked = read_points(image, logical_expected, readback_samples, lock_hr, pitch);
            if (SUCCEEDED(copy_hr))
            {
                const ColorHits hits = scan_surface(image, 800, 600);
                counts.assign(hits.counts, hits.counts + 4);
                firsts = {hits.firstX[0], hits.firstY[0], hits.firstX[1], hits.firstY[1],
                          hits.firstX[2], hits.firstY[2], hits.firstX[3], hits.firstY[3],
                          hits.lastX[0], hits.lastY[0], hits.lastX[1], hits.lastY[1],
                          hits.lastX[2], hits.lastY[2], hits.lastX[3], hits.lastY[3]};
            }
        }
        readback_all = locked && readback_samples.size() == 4;
        for (const Sample& sample : readback_samples) readback_all = readback_all && sample.matches;
        readback_name = "logical_proxy_copyrects";
        std::string counts_json = "[";
        for (size_t i = 0; i < counts.size(); ++i) { if (i) counts_json += ","; counts_json += num(counts[i]); }
        counts_json += "]";
        std::string firsts_json = "[";
        for (size_t i = 0; i < firsts.size(); ++i) { if (i) firsts_json += ","; firsts_json += num(firsts[i]); }
        firsts_json += "]";
        readback_fields = {{"path", q(readback_name)},
                           {"image_hr", hx(static_cast<unsigned long>(image_hr))},
                           {"copy_hr", hx(static_cast<unsigned long>(copy_hr))},
                           {"copy_name", q(std::string(hr_name(copy_hr)))},
                           {"lock_hr", hx(static_cast<unsigned long>(lock_hr))},
                           {"locked", jbool(locked)},
                           {"pitch", num(pitch)},
                           {"all_match", jbool(readback_all)},
                           {"samples", samples_json(readback_samples)},
                           {"color_counts", counts_json},
                           {"first_positions", firsts_json},
                           {"bbox_order", q("firstX,firstY,...,lastX,lastY per colour")}};
        if (image != nullptr) image->Release();
        if (proxy != nullptr) { proxy->Release(); proxy = nullptr; }
    }
    root.push_back({"readback_logical", obj(readback_fields)});

    // Readback B: same logical surface via the plain backbuffer accessor, to
    // separate a proxy/mapping difference from a truly black frame.
    Fields back_fields = {};
    {
        IDirect3DSurface8* back = nullptr;
        const HRESULT back_hr = device->GetBackBuffer(0, D3DBACKBUFFER_TYPE_MONO, &back);
        IDirect3DSurface8* image = nullptr;
        HRESULT copy_hr = E_FAIL;
        HRESULT lock_hr = E_FAIL;
        long long pitch = 0;
        std::vector<Sample> samples;
        bool all = false;
        bool locked = false;
        D3DSURFACE_DESC desc = {};
        if (back != nullptr) back->GetDesc(&desc);
        if (back != nullptr)
            device->CreateImageSurface(desc.Width ? desc.Width : 800,
                                       desc.Height ? desc.Height : 600,
                                       D3DFMT_X8R8G8B8, &image);
        if (back != nullptr && image != nullptr)
        {
            copy_hr = device->CopyRects(back, nullptr, 0, image, nullptr);
            if (SUCCEEDED(copy_hr))
                locked = read_points(image, logical_expected, samples, lock_hr, pitch);
        }
        all = locked && samples.size() == 4;
        for (const Sample& sample : samples) all = all && sample.matches;
        back_fields = {{"path", q("get_backbuffer_copyrects")},
                       {"backbuffer_hr", hx(static_cast<unsigned long>(back_hr))},
                       {"width", num(desc.Width)}, {"height", num(desc.Height)},
                       {"copy_hr", hx(static_cast<unsigned long>(copy_hr))},
                       {"lock_hr", hx(static_cast<unsigned long>(lock_hr))},
                       {"all_match", jbool(all)},
                       {"samples", samples_json(samples)}};
        if (image != nullptr) image->Release();
        if (back != nullptr) back->Release();
    }
    root.push_back({"readback_backbuffer", obj(back_fields)});

    Fields cleanup = {};
    {
        BOOL destroyed = FALSE;
        if (hwnd != nullptr) destroyed = DestroyWindow(hwnd) != FALSE;
        const BOOL unregistered = atom != 0 ? UnregisterClassW(kWindowClass, wc.hInstance) != FALSE : FALSE;
        device->Release();
        d3d->Release();
        const BOOL freed = FreeLibrary(module) != FALSE;
        cleanup = {{"destroy_window", jbool(destroyed)},
                   {"unregister_class", jbool(unregistered)},
                   {"free_library", jbool(freed)}};
    }
    root.push_back({"cleanup", obj(cleanup)});
    const DesktopState after = read_desktop();
    root.push_back({"desktop_after", obj(after.fields())});
    root.push_back({"completed", jbool(true)});
    const std::string text = obj(root) + "\n";
    write_json(result_path.c_str(), text);
    std::printf("EXACT_OUTER_PROBE %s\n", text.c_str());
    return 0;
}
