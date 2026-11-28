// d3d8_translator_probe_phase2.cpp - QA-only MANAGED adaptation probe.
//
// Runs on a private, non-input QQT.PeerLab.20261114.* desktop, verifies that
// itself, loads the QA-built d3d8.dll from its own directory by absolute path,
// then exercises MANAGED texture/VB/IB adaptation with real Lock/Unlock data,
// an indexed textured quad readback, negative cases, and ResetEx retention.
// No game Client/server/helper is started; no Default window or input is used.

#include <windows.h>
#include <d3d8.h>

#include <cstdio>
#include <cstring>
#include <cwchar>
#include <string>
#include <vector>

namespace {

const wchar_t kOwnPrefix[] = L"QQT.PeerLab.20261114.";
const wchar_t kWindowClass[] = L"QQT.PeerLab.D3D8ProbePhase2";

struct TranslatorInfo
{
    DWORD cbSize;
    long factory_hr;
    long create_device_hr;
    BOOL used_create_device_ex;
    BOOL d3d9_loaded;
    BOOL d3d9_system;
    BOOL d3dx9_loaded;
    BOOL d3dx9_system;
    BOOL desktop_gate_verified;
    wchar_t d3d9_path[MAX_PATH];
    wchar_t d3dx9_path[MAX_PATH];
};

using Fields = std::vector<std::pair<std::string, std::string>>;

std::string narrow(const wchar_t* text)
{
    if (text == nullptr) return std::string();
    const int size = WideCharToMultiByte(CP_UTF8, 0, text, -1, nullptr, 0, nullptr, nullptr);
    if (size <= 1) return std::string();
    std::string out(static_cast<size_t>(size - 1), '\0');
    WideCharToMultiByte(CP_UTF8, 0, text, -1, out.data(), size, nullptr, nullptr);
    return out;
}
std::string escape_json(const std::string& text)
{
    std::string out;
    for (unsigned char ch : text)
    {
        switch (ch)
        {
        case '"': out += "\\\""; break;
        case '\\': out += "\\\\"; break;
        case '\n': out += "\\n"; break;
        case '\r': out += "\\r"; break;
        case '\t': out += "\\t"; break;
        default:
            if (ch < 0x20) { char b[8]; std::snprintf(b, sizeof(b), "\\u%04x", ch); out += b; }
            else out += static_cast<char>(ch);
        }
    }
    return out;
}
std::string q(const std::string& text) { return "\"" + escape_json(text) + "\""; }
std::string q(const wchar_t* text) { return q(narrow(text)); }
std::string q(const std::wstring& text) { return q(text.c_str()); }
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
    return q(buffer);
}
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
std::string arr(const std::vector<std::string>& items)
{
    std::string out = "[";
    for (size_t i = 0; i < items.size(); ++i) { if (i) out += ","; out += items[i]; }
    out += "]";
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
    case 0x88760869ul: return "D3DERR_DEVICENOTRESET";
    case 0x80004005ul: return "E_FAIL";
    case 0x80070057ul: return "E_INVALIDARG";
    case 0x8007007Eul: return "HRESULT_FROM_WIN32(ERROR_MOD_NOT_FOUND)";
    default: return "unknown";
    }
}

bool query_object_name(HANDLE handle, std::wstring& out)
{
    DWORD needed = 0;
    if (!GetUserObjectInformationW(handle, UOI_NAME, nullptr, 0, &needed) &&
        GetLastError() != ERROR_INSUFFICIENT_BUFFER)
        return false;
    std::vector<wchar_t> buffer(needed / sizeof(wchar_t) + 2);
    if (!GetUserObjectInformationW(handle, UOI_NAME, buffer.data(),
                                   static_cast<DWORD>(buffer.size() * sizeof(wchar_t)), &needed))
        return false;
    out.assign(buffer.data());
    return true;
}

struct DesktopState
{
    std::wstring thread_desktop;
    std::wstring input_desktop;
    std::wstring window_station;
    bool verified = false;
    std::vector<std::string> reasons;

    Fields fields() const
    {
        return {{"thread_desktop", q(thread_desktop)},
                {"input_desktop", q(input_desktop)},
                {"window_station", q(window_station)},
                {"verified", jbool(verified)},
                {"reasons", arr(reasons)}};
    }
};

DesktopState read_desktop()
{
    DesktopState state;
    const HDESK desktop = GetThreadDesktop(GetCurrentThreadId());
    if (desktop == nullptr || !query_object_name(desktop, state.thread_desktop))
        state.reasons.push_back("thread_desktop_unknown");
    const HDESK input = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS);
    if (input == nullptr || !query_object_name(input, state.input_desktop))
        state.reasons.push_back("input_desktop_unknown");
    if (input != nullptr) CloseDesktop(input);
    const HWINSTA station = GetProcessWindowStation();
    if (station == nullptr || !query_object_name(station, state.window_station))
        state.reasons.push_back("station_unknown");
    const size_t prefix = wcslen(kOwnPrefix);
    if (state.thread_desktop.size() <= prefix ||
        _wcsnicmp(state.thread_desktop.c_str(), kOwnPrefix, prefix) != 0)
        state.reasons.push_back("thread_desktop_is_not_own_prefix");
    if (state.thread_desktop == state.input_desktop)
        state.reasons.push_back("thread_desktop_equals_input_desktop");
    if (_wcsicmp(state.window_station.c_str(), L"WinSta0") != 0)
        state.reasons.push_back("window_station_is_not_winsta0");
    state.verified = state.reasons.empty();
    return state;
}

struct SamplePoint
{
    int x;
    int y;
    DWORD expected;
};

struct Sample
{
    int x;
    int y;
    DWORD argb;
    bool matches;
};

std::string samples_json(const std::vector<Sample>& samples)
{
    std::vector<std::string> rows;
    for (const Sample& s : samples)
        rows.push_back(obj({{"x", num(s.x)}, {"y", num(s.y)},
                            {"argb", hx(s.argb)}, {"matches_expected", jbool(s.matches)}}));
    return arr(rows);
}

bool read_points(IDirect3DSurface8* surface, const SamplePoint* points, size_t count,
                 std::vector<Sample>& samples, HRESULT& lock_hr, long long& pitch)
{
    D3DLOCKED_RECT locked = {};
    lock_hr = surface->LockRect(&locked, nullptr, D3DLOCK_READONLY);
    if (FAILED(lock_hr)) return false;
    pitch = locked.Pitch;
    samples.clear();
    for (size_t i = 0; i < count; ++i)
    {
        const BYTE* row = static_cast<const BYTE*>(locked.pBits) +
                          static_cast<size_t>(points[i].y) * locked.Pitch;
        Sample sample;
        sample.x = points[i].x;
        sample.y = points[i].y;
        sample.argb = *reinterpret_cast<const DWORD*>(row + static_cast<size_t>(points[i].x) * 4);
        sample.matches = (sample.argb & 0x00FFFFFFul) == (points[i].expected & 0x00FFFFFFul);
        samples.push_back(sample);
    }
    surface->UnlockRect();
    return true;
}

bool write_json(const wchar_t* path, const std::string& text)
{
    const HANDLE file = CreateFileW(path, GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS,
                                    FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE) return false;
    DWORD written = 0;
    const bool ok = WriteFile(file, text.data(), static_cast<DWORD>(text.size()), &written, nullptr) != 0 &&
                    written == text.size();
    CloseHandle(file);
    return ok;
}

struct VertexT
{
    float x, y, z, rhw;
    DWORD color;
    float u, v;
};

}  // namespace

int wmain(int argc, wchar_t** argv)
{
    if (argc != 3)
    {
        std::fwprintf(stderr, L"usage: d3d8_translator_probe_phase2.exe <result.json> <expected-desktop>\n");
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
    root.push_back({"schema", q("qqt-peer-private-renderer-phase2-probe-v1")});
    root.push_back({"pid", num(GetCurrentProcessId())});
    root.push_back({"d3d8_dll", q(dll_path)});
    root.push_back({"expected_name", q(expected)});
    root.push_back({"desktop_before", obj(before.fields())});
    root.push_back({"startup", obj({{"lp_desktop", q(startup_info.lpDesktop != nullptr ? std::wstring(startup_info.lpDesktop) : std::wstring())},
                                    {"in_job_object", jbool(in_job != FALSE)}})});
    if (!before.verified || before.thread_desktop != expected)
    {
        root.push_back({"refused", jbool(true)});
        root.push_back({"refusal_reasons", arr(before.reasons)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("PHASE2_PROBE %s\n", text.c_str());
        return 3;
    }

    const HMODULE module = LoadLibraryW(dll_path.c_str());
    if (module == nullptr)
    {
        root.push_back({"load_hr", hx(static_cast<unsigned long>(HRESULT_FROM_WIN32(GetLastError())))});
        root.push_back({"completed", jbool(false)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("PHASE2_PROBE %s\n", text.c_str());
        return 0;
    }
    wchar_t loaded_path[MAX_PATH] = {};
    GetModuleFileNameW(module, loaded_path, MAX_PATH);
    root.push_back({"loaded_module", obj({{"path", q(loaded_path)},
                                          {"expected_qa_path", jbool(dll_path == loaded_path)}})});

    using PFN_Direct3DCreate8 = IDirect3D8* (WINAPI*)(UINT);
    using PFN_QQTGetTranslatorInfo = BOOL (WINAPI*)(TranslatorInfo*);
    const PFN_Direct3DCreate8 create8 =
        reinterpret_cast<PFN_Direct3DCreate8>(GetProcAddress(module, "Direct3DCreate8"));
    const PFN_QQTGetTranslatorInfo get_info =
        reinterpret_cast<PFN_QQTGetTranslatorInfo>(GetProcAddress(module, "QQTGetTranslatorInfo"));

    TranslatorInfo info = {};
    info.cbSize = sizeof(info);
    const bool info_ok = get_info != nullptr && get_info(&info) != FALSE;
    const auto info_fields = [&]() {
        if (get_info != nullptr) { info = {}; info.cbSize = sizeof(info); get_info(&info); }
        return Fields{{"available", jbool(info_ok)},
                      {"factory_hr", hx(static_cast<unsigned long>(info.factory_hr))},
                      {"factory_hr_name", q(hr_name(info.factory_hr))},
                      {"create_device_hr", hx(static_cast<unsigned long>(info.create_device_hr))},
                      {"create_device_hr_name", q(hr_name(info.create_device_hr))},
                      {"used_create_device_ex", jbool(info.used_create_device_ex != FALSE)},
                      {"d3d9_loaded", jbool(info.d3d9_loaded != FALSE)},
                      {"d3d9_system", jbool(info.d3d9_system != FALSE)},
                      {"d3dx9_loaded", jbool(info.d3dx9_loaded != FALSE)},
                      {"d3dx9_system", jbool(info.d3dx9_system != FALSE)},
                      {"desktop_gate_verified", jbool(info.desktop_gate_verified != FALSE)},
                      {"d3d9_path", q(info.d3d9_path)},
                      {"d3dx9_path", q(info.d3dx9_path)}};
    };
    root.push_back({"translator_before", obj(info_fields())});

    IDirect3D8* d3d = create8 != nullptr ? create8(D3D_SDK_VERSION) : nullptr;
    root.push_back({"factory", obj({{"resolved", jbool(create8 != nullptr)},
                                    {"created", jbool(d3d != nullptr)},
                                    {"hr", hx(static_cast<unsigned long>(d3d != nullptr ? S_OK : E_FAIL))}})});
    if (d3d == nullptr)
    {
        root.push_back({"translator_after", obj(info_fields())});
        root.push_back({"completed", jbool(false)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("PHASE2_PROBE %s\n", text.c_str());
        FreeLibrary(module);
        return 0;
    }

    D3DCAPS8 caps = {};
    const HRESULT caps_hr = d3d->GetDeviceCaps(0, D3DDEVTYPE_HAL, &caps);
    root.push_back({"caps", obj({{"hr", hx(static_cast<unsigned long>(caps_hr))},
                                 {"name", q(hr_name(caps_hr))},
                                 {"max_texture_width", num(caps.MaxTextureWidth)},
                                 {"max_texture_height", num(caps.MaxTextureHeight)}})});

    WNDCLASSEXW wc = {};
    wc.cbSize = sizeof(wc);
    wc.style = CS_CLASSDC;
    wc.lpfnWndProc = DefWindowProcW;
    wc.hInstance = GetModuleHandleW(nullptr);
    wc.lpszClassName = kWindowClass;
    const ATOM atom = RegisterClassExW(&wc);
    HWND hwnd = atom != 0 ? CreateWindowExW(WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW,
        kWindowClass, L"", WS_POPUP, 0, 0, 320, 240, nullptr, nullptr, wc.hInstance, nullptr) : nullptr;
    root.push_back({"window", obj({{"created", jbool(hwnd != nullptr)},
                                   {"ex_style", hx(hwnd != nullptr ? static_cast<unsigned long>(GetWindowLongPtrW(hwnd, GWL_EXSTYLE)) : 0)},
                                   {"visible_after_create", jbool(hwnd != nullptr && IsWindowVisible(hwnd) != FALSE)}})});

    D3DPRESENT_PARAMETERS present = {};
    present.BackBufferWidth = 320;
    present.BackBufferHeight = 240;
    present.BackBufferFormat = D3DFMT_X8R8G8B8;
    present.BackBufferCount = 1;
    present.MultiSampleType = D3DMULTISAMPLE_NONE;
    present.SwapEffect = D3DSWAPEFFECT_DISCARD;
    present.hDeviceWindow = hwnd;
    present.Windowed = TRUE;
    present.FullScreen_PresentationInterval = D3DPRESENT_INTERVAL_IMMEDIATE;

    IDirect3DDevice8* device = nullptr;
    HRESULT device_hr = E_FAIL;
    if (hwnd != nullptr)
        device_hr = d3d->CreateDevice(0, D3DDEVTYPE_HAL, hwnd,
                                      D3DCREATE_SOFTWARE_VERTEXPROCESSING, &present, &device);
    D3DDEVICE_CREATION_PARAMETERS creation = {};
    if (device != nullptr) device->GetCreationParameters(&creation);
    root.push_back({"device", obj({{"hr", hx(static_cast<unsigned long>(device_hr))},
                                   {"name", q(hr_name(device_hr))},
                                   {"created", jbool(device != nullptr)},
                                   {"actual_behavior_flags", hx(creation.BehaviorFlags)},
                                   {"device_type", num(creation.DeviceType)}})});
    root.push_back({"translator_after_create", obj(info_fields())});
    if (device == nullptr)
    {
        if (hwnd != nullptr) DestroyWindow(hwnd);
        if (atom != 0) UnregisterClassW(kWindowClass, wc.hInstance);
        d3d->Release();
        FreeLibrary(module);
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("PHASE2_PROBE %s\n", text.c_str());
        return 0;
    }

    IDirect3DSurface8* back_buffer = nullptr;
    device->GetBackBuffer(0, D3DBACKBUFFER_TYPE_MONO, &back_buffer);
    IDirect3DSurface8* image = nullptr;
    device->CreateImageSurface(320, 240, D3DFMT_X8R8G8B8, &image);

    IDirect3DTexture8* managed_texture = nullptr;
    const HRESULT texture_hr = device->CreateTexture(4, 4, 1, 0, D3DFMT_A8R8G8B8,
                                                     D3DPOOL_MANAGED, &managed_texture);
    Fields texture_fields = {{"create_hr", hx(static_cast<unsigned long>(texture_hr))},
                             {"create_name", q(hr_name(texture_hr))},
                             {"requested_pool", num(D3DPOOL_MANAGED)},
                             {"requested_usage", hx(0)}};
    if (managed_texture != nullptr)
    {
        D3DLOCKED_RECT locked = {};
        const HRESULT lock_hr = managed_texture->LockRect(0, &locked, nullptr, 0);
        const DWORD colors[4] = {0xFFFF0000ul, 0xFF00FF00ul, 0xFF0000FFul, 0xFFFFFFFFul};
        bool wrote = false;
        if (SUCCEEDED(lock_hr))
        {
            for (int y = 0; y < 4; ++y)
            {
                DWORD* row = reinterpret_cast<DWORD*>(static_cast<BYTE*>(locked.pBits) + y * locked.Pitch);
                for (int x = 0; x < 4; ++x)
                    row[x] = colors[(x >= 2 ? 1 : 0) + (y >= 2 ? 2 : 0)];
            }
            wrote = SUCCEEDED(managed_texture->UnlockRect(0));
        }
        D3DSURFACE_DESC desc = {};
        const HRESULT desc_hr = managed_texture->GetLevelDesc(0, &desc);
        texture_fields.push_back({"lock_hr", hx(static_cast<unsigned long>(lock_hr))});
        texture_fields.push_back({"wrote", jbool(wrote)});
        texture_fields.push_back({"get_level_desc_hr", hx(static_cast<unsigned long>(desc_hr))});
        texture_fields.push_back({"reported_pool", num(desc.Pool)});
        texture_fields.push_back({"reported_usage", hx(desc.Usage)});
    }
    root.push_back({"managed_texture", obj(texture_fields)});

    IDirect3DVertexBuffer8* managed_vb = nullptr;
    const DWORD managed_fvf = D3DFVF_XYZRHW | D3DFVF_DIFFUSE | D3DFVF_TEX1;
    const HRESULT vb_hr = device->CreateVertexBuffer(sizeof(VertexT) * 4, D3DUSAGE_WRITEONLY,
                                                     managed_fvf, D3DPOOL_MANAGED, &managed_vb);
    Fields vb_fields = {{"create_hr", hx(static_cast<unsigned long>(vb_hr))},
                        {"create_name", q(hr_name(vb_hr))},
                        {"requested_pool", num(D3DPOOL_MANAGED)},
                        {"requested_usage", hx(D3DUSAGE_WRITEONLY)}};
    if (managed_vb != nullptr)
    {
        VertexT* vertices = nullptr;
        const HRESULT lock_hr = managed_vb->Lock(0, 0, reinterpret_cast<BYTE**>(&vertices), 0);
        bool wrote = false;
        if (SUCCEEDED(lock_hr) && vertices != nullptr)
        {
            const VertexT quad[4] = {
                {0.0f, 0.0f, 0.0f, 1.0f, 0xFFFFFFFFul, 0.0f, 0.0f},
                {320.0f, 0.0f, 0.0f, 1.0f, 0xFFFFFFFFul, 1.0f, 0.0f},
                {0.0f, 240.0f, 0.0f, 1.0f, 0xFFFFFFFFul, 0.0f, 1.0f},
                {320.0f, 240.0f, 0.0f, 1.0f, 0xFFFFFFFFul, 1.0f, 1.0f}};
            std::memcpy(vertices, quad, sizeof(quad));
            wrote = SUCCEEDED(managed_vb->Unlock());
        }
        D3DVERTEXBUFFER_DESC desc = {};
        const HRESULT desc_hr = managed_vb->GetDesc(&desc);
        vb_fields.push_back({"lock_hr", hx(static_cast<unsigned long>(lock_hr))});
        vb_fields.push_back({"wrote", jbool(wrote)});
        vb_fields.push_back({"get_desc_hr", hx(static_cast<unsigned long>(desc_hr))});
        vb_fields.push_back({"reported_pool", num(desc.Pool)});
        vb_fields.push_back({"reported_usage", hx(desc.Usage)});
    }
    root.push_back({"managed_vertex_buffer", obj(vb_fields)});

    IDirect3DIndexBuffer8* managed_ib = nullptr;
    const HRESULT ib_hr = device->CreateIndexBuffer(6 * sizeof(WORD), 0, D3DFMT_INDEX16,
                                                     D3DPOOL_MANAGED, &managed_ib);
    Fields ib_fields = {{"create_hr", hx(static_cast<unsigned long>(ib_hr))},
                        {"create_name", q(hr_name(ib_hr))},
                        {"requested_pool", num(D3DPOOL_MANAGED)},
                        {"requested_usage", hx(0)}};
    if (managed_ib != nullptr)
    {
        WORD* indices = nullptr;
        const HRESULT lock_hr = managed_ib->Lock(0, 0, reinterpret_cast<BYTE**>(&indices), 0);
        bool wrote = false;
        if (SUCCEEDED(lock_hr) && indices != nullptr)
        {
            const WORD order[6] = {0, 1, 2, 2, 1, 3};
            std::memcpy(indices, order, sizeof(order));
            wrote = SUCCEEDED(managed_ib->Unlock());
        }
        D3DINDEXBUFFER_DESC desc = {};
        const HRESULT desc_hr = managed_ib->GetDesc(&desc);
        ib_fields.push_back({"lock_hr", hx(static_cast<unsigned long>(lock_hr))});
        ib_fields.push_back({"wrote", jbool(wrote)});
        ib_fields.push_back({"get_desc_hr", hx(static_cast<unsigned long>(desc_hr))});
        ib_fields.push_back({"reported_pool", num(desc.Pool)});
        ib_fields.push_back({"reported_usage", hx(desc.Usage)});
    }
    root.push_back({"managed_index_buffer", obj(ib_fields)});

    IDirect3DTexture8* neg_texture = nullptr;
    const HRESULT neg_texture_hr = device->CreateTexture(4, 4, 1, D3DUSAGE_DYNAMIC,
                                                         D3DFMT_A8R8G8B8, D3DPOOL_MANAGED, &neg_texture);
    IDirect3DVertexBuffer8* neg_vb = nullptr;
    const HRESULT neg_vb_hr = device->CreateVertexBuffer(16, D3DUSAGE_DYNAMIC, 0,
                                                         D3DPOOL_MANAGED, &neg_vb);
    IDirect3DIndexBuffer8* neg_ib = nullptr;
    const HRESULT neg_ib_hr = device->CreateIndexBuffer(12, D3DUSAGE_DYNAMIC, D3DFMT_INDEX16,
                                                        D3DPOOL_MANAGED, &neg_ib);
    IDirect3DTexture8* bad_texture = nullptr;
    const HRESULT bad_texture_hr = device->CreateTexture(4, 4, 1, 0, D3DFMT_A8R8G8B8,
                                                         static_cast<D3DPOOL>(99), &bad_texture);
    IDirect3DVertexBuffer8* bad_vb = nullptr;
    const HRESULT bad_vb_hr = device->CreateVertexBuffer(16, 0, 0,
                                                         static_cast<D3DPOOL>(99), &bad_vb);
    IDirect3DIndexBuffer8* bad_ib = nullptr;
    const HRESULT bad_ib_hr = device->CreateIndexBuffer(12, 0, D3DFMT_INDEX16,
                                                        static_cast<D3DPOOL>(99), &bad_ib);
    if (neg_texture != nullptr) neg_texture->Release();
    if (neg_vb != nullptr) neg_vb->Release();
    if (neg_ib != nullptr) neg_ib->Release();
    if (bad_texture != nullptr) bad_texture->Release();
    if (bad_vb != nullptr) bad_vb->Release();
    if (bad_ib != nullptr) bad_ib->Release();
    root.push_back({"negative_cases", obj({
        {"managed_dynamic_texture", hx(static_cast<unsigned long>(neg_texture_hr))},
        {"managed_dynamic_vb", hx(static_cast<unsigned long>(neg_vb_hr))},
        {"managed_dynamic_ib", hx(static_cast<unsigned long>(neg_ib_hr))},
        {"invalid_pool_texture", hx(static_cast<unsigned long>(bad_texture_hr))},
        {"invalid_pool_vb", hx(static_cast<unsigned long>(bad_vb_hr))},
        {"invalid_pool_ib", hx(static_cast<unsigned long>(bad_ib_hr))}})});

    const SamplePoint quad_points[4] = {
        {80, 60, 0xFFFF0000ul}, {240, 60, 0xFF00FF00ul},
        {80, 180, 0xFF0000FFul}, {240, 180, 0xFFFFFFFFul}};
    bool indexed_match = false;
    auto draw_indexed = [&](IDirect3DSurface8* target) -> Fields {
        const HRESULT clear_hr = device->Clear(0, nullptr, D3DCLEAR_TARGET, D3DCOLOR_XRGB(0, 0, 0), 1.0f, 0);
        const HRESULT begin_hr = device->BeginScene();
        const HRESULT fvf_hr = device->SetVertexShader(managed_fvf);
        const HRESULT lighting_hr = device->SetRenderState(D3DRS_LIGHTING, FALSE);
        const HRESULT cull_hr = device->SetRenderState(D3DRS_CULLMODE, D3DCULL_NONE);
        D3DVIEWPORT8 viewport = {};
        viewport.Width = 320;
        viewport.Height = 240;
        viewport.MaxZ = 1.0f;
        const HRESULT viewport_hr = device->SetViewport(&viewport);
        const HRESULT colorop_hr = device->SetTextureStageState(0, D3DTSS_COLOROP, D3DTOP_SELECTARG1);
        const HRESULT colorarg_hr = device->SetTextureStageState(0, D3DTSS_COLORARG1, D3DTA_TEXTURE);
        const HRESULT mag_hr = device->SetTextureStageState(0, D3DTSS_MAGFILTER, D3DTEXF_POINT);
        const HRESULT min_hr = device->SetTextureStageState(0, D3DTSS_MINFILTER, D3DTEXF_POINT);
        const HRESULT set_texture_hr = device->SetTexture(0, managed_texture);
        const HRESULT stream_hr = device->SetStreamSource(0, managed_vb, sizeof(VertexT));
        const HRESULT indices_hr = device->SetIndices(managed_ib, 0);
        const HRESULT draw_hr = device->DrawIndexedPrimitive(D3DPT_TRIANGLELIST, 0, 4, 0, 2);
        const HRESULT end_hr = device->EndScene();
        HRESULT copy_hr = E_FAIL;
        HRESULT lock_hr = E_FAIL;
        long long pitch = 0;
        std::vector<Sample> samples;
        bool match = false;
        if (target != nullptr && image != nullptr && SUCCEEDED(draw_hr) && SUCCEEDED(end_hr))
        {
            const RECT full = {0, 0, 320, 240};
            copy_hr = device->CopyRects(target, &full, 1, image, nullptr);
            if (read_points(image, quad_points, 4, samples, lock_hr, pitch))
            {
                match = samples.size() == 4;
                for (const Sample& sample : samples) match = match && sample.matches;
            }
        }
        indexed_match = match;
        return Fields{{"clear_hr", hx(static_cast<unsigned long>(clear_hr))},
                      {"begin_hr", hx(static_cast<unsigned long>(begin_hr))},
                      {"set_fvf_hr", hx(static_cast<unsigned long>(fvf_hr))},
                      {"set_lighting_hr", hx(static_cast<unsigned long>(lighting_hr))},
                      {"set_cull_none_hr", hx(static_cast<unsigned long>(cull_hr))},
                      {"set_viewport_hr", hx(static_cast<unsigned long>(viewport_hr))},
                      {"colorop_hr", hx(static_cast<unsigned long>(colorop_hr))},
                      {"colorarg_hr", hx(static_cast<unsigned long>(colorarg_hr))},
                      {"magfilter_hr", hx(static_cast<unsigned long>(mag_hr))},
                      {"minfilter_hr", hx(static_cast<unsigned long>(min_hr))},
                      {"set_texture_hr", hx(static_cast<unsigned long>(set_texture_hr))},
                      {"set_stream_hr", hx(static_cast<unsigned long>(stream_hr))},
                      {"set_indices_hr", hx(static_cast<unsigned long>(indices_hr))},
                      {"draw_hr", hx(static_cast<unsigned long>(draw_hr))},
                      {"draw_name", q(hr_name(draw_hr))},
                      {"end_hr", hx(static_cast<unsigned long>(end_hr))},
                      {"copy_hr", hx(static_cast<unsigned long>(copy_hr))},
                      {"lock_hr", hx(static_cast<unsigned long>(lock_hr))},
                      {"all_match", jbool(match)},
                      {"samples", samples_json(samples)}};
    };
    root.push_back({"indexed_textured_quad", obj(draw_indexed(back_buffer))});

    const HRESULT present_hr = device->Present(nullptr, nullptr, nullptr, nullptr);
    root.push_back({"present", obj({{"hr", hx(static_cast<unsigned long>(present_hr))},
                                    {"name", q(hr_name(present_hr))}})});

    if (back_buffer != nullptr) { back_buffer->Release(); back_buffer = nullptr; }
    const HRESULT reset_hr = device->Reset(&present);
    Fields reset_fields = {{"hr", hx(static_cast<unsigned long>(reset_hr))},
                           {"name", q(hr_name(reset_hr))}};
    if (SUCCEEDED(reset_hr))
    {
        IDirect3DSurface8* reset_back = nullptr;
        const HRESULT back_hr = device->GetBackBuffer(0, D3DBACKBUFFER_TYPE_MONO, &reset_back);
        reset_fields.push_back({"post_backbuffer_hr", hx(static_cast<unsigned long>(back_hr))});
        const Fields redraw = draw_indexed(reset_back);
        reset_fields.push_back({"post_redraw", obj(redraw)});
        reset_fields.push_back({"post_redraw_all_match", jbool(indexed_match)});
        if (reset_back != nullptr) reset_back->Release();
    }
    root.push_back({"reset", obj(reset_fields)});

    root.push_back({"translator_after", obj(info_fields())});

    if (managed_texture != nullptr) managed_texture->Release();
    if (managed_vb != nullptr) managed_vb->Release();
    if (managed_ib != nullptr) managed_ib->Release();
    if (image != nullptr) image->Release();
    if (back_buffer != nullptr) back_buffer->Release();
    device->Release();
    d3d->Release();
    const bool destroyed = hwnd == nullptr || DestroyWindow(hwnd) != FALSE;
    const bool unregistered = atom == 0 || UnregisterClassW(kWindowClass, wc.hInstance) != FALSE;
    const bool freed = FreeLibrary(module) != FALSE;
    root.push_back({"cleanup", obj({{"destroy_window", jbool(destroyed)},
                                    {"unregister_class", jbool(unregistered)},
                                    {"free_library", jbool(freed)}})});
    const DesktopState after = read_desktop();
    root.push_back({"desktop_after", obj(after.fields())});
    root.push_back({"completed", jbool(true)});

    const std::string text = obj(root) + "\n";
    if (!write_json(result_path.c_str(), text)) return 1;
    std::printf("PHASE2_PROBE %s\n", text.c_str());
    return 0;
}
