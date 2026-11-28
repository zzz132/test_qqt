// d3d8_translator_probe.cpp - bounded D3D8->D3D9Ex translator probe.
//
// This is QA exploration only.  It runs on a private, non-input WinSta0
// desktop and refuses before loading anything unless GetThreadDesktop and
// OpenInputDesktop show a QQT.PeerLab.20261114.* desktop that differs from
// the input desktop.  It then loads a QA-built d3d8.dll (patched d3d8to9)
// from its own directory by absolute path and exercises the D3D8 API:
// GetDeviceCaps, CreateDevice, Clear, CopyRects/readback, Present, Reset,
// plus MANAGED texture/VB/IB creation attempts and one fixed-function draw.
//
// It does not include d3d9.h in this translation unit: the D3D8 header is
// separate and frozen (hash recorded by the driver).  No Client, server,
// helper or game process is started.  No SwitchDesktop, SetThreadDesktop,
// SetForegroundWindow, SetActiveWindow, AttachThreadInput or input/hotkey
// call is made.
//
// Usage: d3d8_translator_probe.exe <result.json> <expected-desktop-name>
// Exit codes: 0 result written, 1 result write failed, 2 usage,
//             3 desktop identity refusal (nothing loaded or created).

#include <windows.h>
#include <d3d8.h>

#include <cstdio>
#include <cstring>
#include <cwchar>
#include <string>
#include <vector>

namespace {

const wchar_t kOwnPrefix[] = L"QQT.PeerLab.20261114.";
const wchar_t kWindowClass[] = L"QQT.PeerLab.D3D8Probe";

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
    out.reserve(text.size() + 8);
    for (unsigned char ch : text)
    {
        switch (ch)
        {
        case '"': out += "\\\""; break;
        case '\\': out += "\\\\"; break;
        case '\b': out += "\\b"; break;
        case '\f': out += "\\f"; break;
        case '\n': out += "\\n"; break;
        case '\r': out += "\\r"; break;
        case '\t': out += "\\t"; break;
        default:
            if (ch < 0x20)
            {
                char buffer[8];
                std::snprintf(buffer, sizeof(buffer), "\\u%04x", ch);
                out += buffer;
            }
            else
            {
                out += static_cast<char>(ch);
            }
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
    for (size_t index = 0; index < fields.size(); ++index)
    {
        if (index) out += ",";
        out += q(fields[index].first) + ":" + fields[index].second;
    }
    out += "}";
    return out;
}
std::string arr(const std::vector<std::string>& items)
{
    std::string out = "[";
    for (size_t index = 0; index < items.size(); ++index)
    {
        if (index) out += ",";
        out += items[index];
    }
    out += "]";
    return out;
}

const char* hr_name(long hr)
{
    switch (static_cast<unsigned long>(hr))
    {
    case 0x00000000ul: return "S_OK";
    case 0x00000001ul: return "S_FALSE";
    case 0x08760877ul: return "S_PRESENT_MODE_CHANGED";
    case 0x08760878ul: return "S_PRESENT_OCCLUDED";
    case 0x88760005ul: return "D3DERR_INVALIDDEVICE";
    case 0x8876000Aul: return "D3DERR_OUTOFVIDEOMEMORY";
    case 0x8876017Cul: return "D3DERR_OUTOFVIDEOMEMORY";
    case 0x8876021Cul: return "D3DERR_DEVICELOST";
    case 0x88760868ul: return "D3DERR_DEVICELOST";
    case 0x88760869ul: return "D3DERR_DEVICENOTRESET";
    case 0x8876086Aul: return "D3DERR_NOTAVAILABLE";
    case 0x8876086Cul: return "D3DERR_INVALIDCALL";
    case 0x88760870ul: return "D3DERR_NOTFOUND";
    case 0x80004001ul: return "E_NOTIMPL";
    case 0x80004002ul: return "E_NOINTERFACE";
    case 0x80004005ul: return "E_FAIL";
    case 0x8007000Eul: return "E_OUTOFMEMORY";
    case 0x80070057ul: return "E_INVALIDARG";
    case 0x8007007Eul: return "HRESULT_FROM_WIN32(ERROR_MOD_NOT_FOUND)";
    default: return "unknown";
    }
}

bool starts_with_prefix(const std::wstring& value, const std::wstring& prefix)
{
    if (value.size() <= prefix.size()) return false;
    return _wcsnicmp(value.c_str(), prefix.c_str(), prefix.size()) == 0 &&
        value.c_str()[prefix.size()] != L'\0';
}

bool query_object_name(HANDLE handle, std::wstring& out, DWORD& error)
{
    DWORD needed = 0;
    if (!GetUserObjectInformationW(handle, UOI_NAME, nullptr, 0, &needed))
    {
        error = GetLastError();
        if (error != ERROR_INSUFFICIENT_BUFFER) return false;
    }
    const DWORD size = needed + sizeof(wchar_t);
    std::vector<wchar_t> buffer(size / sizeof(wchar_t) + 1);
    if (!GetUserObjectInformationW(handle, UOI_NAME, buffer.data(), size, &needed))
    {
        error = GetLastError();
        return false;
    }
    out.assign(buffer.data());
    return true;
}

struct DesktopState
{
    std::wstring thread_desktop;
    std::wstring input_desktop;
    std::wstring window_station;
    DWORD thread_error = 0;
    DWORD input_error = 0;
    DWORD station_error = 0;
    bool verified = false;
    std::vector<std::string> reasons;

    Fields fields() const
    {
        return {
            {"thread_desktop", q(thread_desktop.c_str())},
            {"input_desktop", q(input_desktop.c_str())},
            {"window_station", q(window_station.c_str())},
            {"thread_error", num(thread_error)},
            {"input_error", num(input_error)},
            {"station_error", num(station_error)},
            {"owned_prefix_ok", jbool(starts_with_prefix(thread_desktop, kOwnPrefix))},
            {"input_distinct", jbool(!input_desktop.empty() && thread_desktop != input_desktop)},
            {"verified", jbool(verified)},
            {"reasons", arr(reasons)}};
    }
};

DesktopState read_desktop()
{
    DesktopState state;
    const HDESK desktop = GetThreadDesktop(GetCurrentThreadId());
    DWORD error = 0;
    if (desktop != nullptr)
    {
        query_object_name(desktop, state.thread_desktop, error);
    }
    state.thread_error = error;

    const HDESK input = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS);
    if (input != nullptr)
    {
        error = 0;
        query_object_name(input, state.input_desktop, error);
        state.input_error = error;
        CloseDesktop(input);
    }
    else
    {
        state.input_error = GetLastError();
    }

    const HWINSTA station = GetProcessWindowStation();
    error = 0;
    if (station != nullptr)
    {
        query_object_name(station, state.window_station, error);
    }
    state.station_error = error;

    if (state.thread_desktop.empty())
        state.reasons.push_back("thread_desktop_unknown");
    if (state.input_desktop.empty())
        state.reasons.push_back("input_desktop_unknown");
    if (!starts_with_prefix(state.thread_desktop, kOwnPrefix))
        state.reasons.push_back("thread_desktop_is_not_this_own_prefix");
    if (state.thread_desktop == state.input_desktop)
        state.reasons.push_back("thread_desktop_equals_input_desktop");
    if (_wcsicmp(state.window_station.c_str(), L"WinSta0") != 0)
        state.reasons.push_back("window_station_is_not_winsta0");
    state.verified = state.reasons.empty();
    return state;
}

std::wstring current_directory()
{
    wchar_t path[MAX_PATH] = {};
    const DWORD length = GetModuleFileNameW(nullptr, path, MAX_PATH);
    if (length == 0 || length >= MAX_PATH) return std::wstring();
    std::wstring full(path);
    const std::wstring::size_type slash = full.find_last_of(L"\\/");
    return slash == std::wstring::npos ? std::wstring() : full.substr(0, slash);
}

std::wstring startup_desktop()
{
    STARTUPINFOW info = {};
    info.cb = sizeof(info);
    GetStartupInfoW(&info);
    return info.lpDesktop != nullptr ? std::wstring(info.lpDesktop) : std::wstring();
}

struct PixelSample
{
    int x = 0;
    int y = 0;
    DWORD argb = 0;
    bool matches = false;
};

bool read_surface_pixels(IDirect3DSurface8* surface, int width, int height,
                         DWORD expected_rgb, std::vector<PixelSample>& samples,
                         HRESULT& lock_hr, long long& pitch, std::string& error)
{
    D3DLOCKED_RECT locked = {};
    lock_hr = surface->LockRect(&locked, nullptr, D3DLOCK_READONLY);
    if (FAILED(lock_hr))
    {
        error = "LockRect failed";
        return false;
    }
    pitch = locked.Pitch;
    const int xs[] = {0, 0, width / 2, width - 1, width / 2};
    const int ys[] = {0, 0, height / 2, height - 1, 1};
    samples.clear();
    for (int index = 0; index < 5; ++index)
    {
        const int x = xs[index] >= 0 && xs[index] < width ? xs[index] : 0;
        const int y = ys[index] >= 0 && ys[index] < height ? ys[index] : 0;
        const BYTE* row = static_cast<const BYTE*>(locked.pBits) + static_cast<size_t>(y) * locked.Pitch;
        PixelSample sample;
        sample.x = x;
        sample.y = y;
        sample.argb = *reinterpret_cast<const DWORD*>(row + static_cast<size_t>(x) * 4);
        sample.matches = (sample.argb & 0x00FFFFFFul) == (expected_rgb & 0x00FFFFFFul);
        samples.push_back(sample);
    }
    surface->UnlockRect();
    return true;
}

std::string samples_json(const std::vector<PixelSample>& samples)
{
    std::vector<std::string> rows;
    for (const PixelSample& sample : samples)
    {
        rows.push_back(obj({{"x", num(sample.x)}, {"y", num(sample.y)},
                            {"argb", hx(sample.argb)},
                            {"matches_expected", jbool(sample.matches)}}));
    }
    return arr(rows);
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

struct Vertex
{
    float x, y, z, rhw;
    DWORD color;
};

}  // namespace

int wmain(int argc, wchar_t** argv)
{
    if (argc != 3)
    {
        std::fwprintf(stderr, L"usage: d3d8_translator_probe.exe <result.json> <expected-desktop>\n");
        return 2;
    }
    const std::wstring result_path = argv[1];
    const std::wstring expected = argv[2];

    const DesktopState before = read_desktop();
    const std::wstring lp_desktop = startup_desktop();
    BOOL in_job = FALSE;
    IsProcessInJob(GetCurrentProcess(), nullptr, &in_job);
    const std::wstring dir = current_directory();
    const std::wstring dll_path = dir + L"\\d3d8.dll";

    Fields root;
    root.push_back({"schema", q("qqt-peer-private-renderer-d3d8-probe-v1")});
    root.push_back({"pid", num(GetCurrentProcessId())});
    root.push_back({"exe", q(dir + L"\\d3d8_translator_probe.exe")});
    root.push_back({"d3d8_dll", q(dll_path.c_str())});
    root.push_back({"expected_name", q(expected.c_str())});
    root.push_back({"desktop_before", obj(before.fields())});
    root.push_back({"startup", obj({{"lp_desktop", q(lp_desktop.c_str())},
                                    {"in_job_object", jbool(in_job != FALSE)}})});

    if (!before.verified || before.thread_desktop != expected)
    {
        root.push_back({"refused", jbool(true)});
        root.push_back({"refusal_reasons", arr(before.reasons)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("D3D8_TRANSLATOR_PROBE %s\n", text.c_str());
        return 3;
    }

    HMODULE module = LoadLibraryW(dll_path.c_str());
    Fields loaded;
    loaded.push_back({"load_hr", hx(static_cast<unsigned long>(module != nullptr ? 0 : HRESULT_FROM_WIN32(GetLastError()))) });
    if (module == nullptr)
    {
        root.push_back({"loaded_module", obj(loaded)});
        root.push_back({"completed", jbool(false)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("D3D8_TRANSLATOR_PROBE %s\n", text.c_str());
        return 0;
    }
    wchar_t actual_module[MAX_PATH] = {};
    const DWORD actual_length = GetModuleFileNameW(module, actual_module, MAX_PATH);
    loaded.push_back({"path", q(actual_module)});
    loaded.push_back({"expected_qa_path", jbool(actual_length > 0 && dll_path == actual_module)});
    root.push_back({"loaded_module", obj(loaded)});

    using PFN_Direct3DCreate8 = IDirect3D8* (WINAPI*)(UINT);
    using PFN_QQTGetTranslatorInfo = BOOL (WINAPI*)(TranslatorInfo*);
    const PFN_Direct3DCreate8 create8 =
        reinterpret_cast<PFN_Direct3DCreate8>(GetProcAddress(module, "Direct3DCreate8"));
    const PFN_QQTGetTranslatorInfo get_info =
        reinterpret_cast<PFN_QQTGetTranslatorInfo>(GetProcAddress(module, "QQTGetTranslatorInfo"));

    TranslatorInfo info = {};
    info.cbSize = sizeof(info);
    bool have_info = get_info != nullptr && get_info(&info) != FALSE;
    const auto info_fields = [&]() {
        if (get_info != nullptr) {
            info = {};
            info.cbSize = sizeof(info);
            have_info = get_info(&info) != FALSE;
        }
        return Fields{
            {"available", jbool(have_info)},
            {"factory_hr", hx(static_cast<unsigned long>(info.factory_hr))},
            {"factory_hr_name", q(hr_name(info.factory_hr))},
            {"create_device_hr", hx(static_cast<unsigned long>(info.create_device_hr))},
            {"create_device_hr_name", q(hr_name(info.create_device_hr))},
            {"used_create_device_ex", jbool(info.used_create_device_ex != FALSE)},
            {"d3d9_loaded", jbool(info.d3d9_loaded != FALSE)},
            {"d3d9_system", jbool(info.d3d9_system != FALSE)},
            {"d3dx9_loaded", jbool(info.d3dx9_loaded != FALSE)},
            {"d3dx9_system", jbool(info.d3dx9_system != FALSE)},
            {"d3d9_path", q(info.d3d9_path)},
            {"d3dx9_path", q(info.d3dx9_path)}};
    };
    root.push_back({"translator_before", obj(info_fields())});

    IDirect3D8* d3d = nullptr;
    HRESULT factory_hr = E_FAIL;
    if (create8 != nullptr)
    {
        d3d = create8(D3D_SDK_VERSION);
        if (d3d == nullptr) factory_hr = static_cast<HRESULT>(info.factory_hr);
        else factory_hr = S_OK;
    }
    root.push_back({"factory", obj({{"create8_resolved", jbool(create8 != nullptr)},
                                    {"hr", hx(static_cast<unsigned long>(factory_hr))},
                                    {"name", q(hr_name(factory_hr))}})});
    if (d3d == nullptr)
    {
        root.push_back({"completed", jbool(false)});
        root.push_back({"translator_after", obj(info_fields())});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("D3D8_TRANSLATOR_PROBE %s\n", text.c_str());
        FreeLibrary(module);
        return 0;
    }

    D3DCAPS8 caps8 = {};
    const HRESULT caps_hr = d3d->GetDeviceCaps(0, D3DDEVTYPE_HAL, &caps8);
    root.push_back({"caps", obj({{"hr", hx(static_cast<unsigned long>(caps_hr))},
                                 {"name", q(hr_name(caps_hr))},
                                 {"device_type", num(caps8.DeviceType)},
                                 {"caps", hx(caps8.Caps)},
                                 {"max_texture_width", num(caps8.MaxTextureWidth)},
                                 {"max_texture_height", num(caps8.MaxTextureHeight)},
                                 {"vertex_shader_version", hx(caps8.VertexShaderVersion)},
                                 {"pixel_shader_version", hx(caps8.PixelShaderVersion)},
                                 {"max_simultaneous_textures", num(caps8.MaxSimultaneousTextures)}})});

    WNDCLASSEXW window_class = {};
    window_class.cbSize = sizeof(window_class);
    window_class.style = CS_CLASSDC;
    window_class.lpfnWndProc = DefWindowProcW;
    window_class.hInstance = GetModuleHandleW(nullptr);
    window_class.lpszClassName = kWindowClass;
    const ATOM atom = RegisterClassExW(&window_class);
    HWND hwnd = nullptr;
    DWORD ex_style = 0;
    bool visible_after_create = true;
    if (atom != 0)
    {
        hwnd = CreateWindowExW(WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW, kWindowClass, L"",
                               WS_POPUP, 0, 0, 320, 240, nullptr, nullptr,
                               window_class.hInstance, nullptr);
        if (hwnd != nullptr)
        {
            ex_style = static_cast<DWORD>(GetWindowLongPtrW(hwnd, GWL_EXSTYLE));
            visible_after_create = IsWindowVisible(hwnd) != FALSE;
        }
    }
    root.push_back({"window", obj({{"class_registered", jbool(atom != 0)},
                                   {"created", jbool(hwnd != nullptr)},
                                   {"ex_style", hx(ex_style)},
                                   {"visible_after_create", jbool(visible_after_create)},
                                   {"show_window_called", jbool(false)}})});

    D3DPRESENT_PARAMETERS present = {};
    present.BackBufferWidth = 320;
    present.BackBufferHeight = 240;
    present.BackBufferFormat = D3DFMT_X8R8G8B8;
    present.BackBufferCount = 1;
    present.MultiSampleType = D3DMULTISAMPLE_NONE;
    present.SwapEffect = D3DSWAPEFFECT_DISCARD;
    present.hDeviceWindow = hwnd;
    present.Windowed = TRUE;
    present.EnableAutoDepthStencil = FALSE;
    present.Flags = 0;
    present.FullScreen_RefreshRateInHz = 0;
    present.FullScreen_PresentationInterval = D3DPRESENT_INTERVAL_IMMEDIATE;

    IDirect3DDevice8* device = nullptr;
    const DWORD behavior_flags = D3DCREATE_SOFTWARE_VERTEXPROCESSING;
    HRESULT device_hr = E_FAIL;
    if (hwnd != nullptr)
    {
        device_hr = d3d->CreateDevice(0, D3DDEVTYPE_HAL, hwnd, behavior_flags, &present, &device);
    }
    root.push_back({"device", obj({{"hr", hx(static_cast<unsigned long>(device_hr))},
                                   {"name", q(hr_name(device_hr))},
                                   {"created", jbool(device != nullptr)},
                                   {"requested_behavior_flags", hx(behavior_flags)},
                                   {"present_size", num(sizeof(D3DPRESENT_PARAMETERS))}})});
    root.push_back({"translator_after_create", obj(info_fields())});

    if (device == nullptr)
    {
        if (hwnd != nullptr) DestroyWindow(hwnd);
        if (atom != 0) UnregisterClassW(kWindowClass, window_class.hInstance);
        d3d->Release();
        FreeLibrary(module);
        root.push_back({"completed", jbool(false)});
        const std::string text = obj(root) + "\n";
        write_json(result_path.c_str(), text);
        std::printf("D3D8_TRANSLATOR_PROBE %s\n", text.c_str());
        return 0;
    }

    D3DDEVICE_CREATION_PARAMETERS creation = {};
    const HRESULT creation_hr = device->GetCreationParameters(&creation);
    root.push_back({"creation_parameters", obj({{"hr", hx(static_cast<unsigned long>(creation_hr))},
                                                {"adapter", num(creation.AdapterOrdinal)},
                                                {"device_type", num(creation.DeviceType)},
                                                {"behavior_flags", hx(creation.BehaviorFlags)},
                                                {"focus_window_matches", jbool(creation.hFocusWindow == hwnd)}})});

    IDirect3DSurface8* back_buffer = nullptr;
    const HRESULT back_hr = device->GetBackBuffer(0, D3DBACKBUFFER_TYPE_MONO, &back_buffer);
    const DWORD clear_color = D3DCOLOR_XRGB(0xA1, 0xB2, 0xC3);
    const HRESULT clear_hr = device->Clear(0, nullptr, D3DCLEAR_TARGET, clear_color, 1.0f, 0);
    root.push_back({"clear", obj({{"get_backbuffer_hr", hx(static_cast<unsigned long>(back_hr))},
                                  {"name", q(hr_name(back_hr))},
                                  {"clear_hr", hx(static_cast<unsigned long>(clear_hr))},
                                  {"clear_name", q(hr_name(clear_hr))},
                                  {"color", hx(clear_color)}})});

    IDirect3DSurface8* image = nullptr;
    const HRESULT image_hr = device->CreateImageSurface(320, 240, D3DFMT_X8R8G8B8, &image);
    root.push_back({"image_surface", obj({{"hr", hx(static_cast<unsigned long>(image_hr))},
                                          {"name", q(hr_name(image_hr))},
                                          {"created", jbool(image != nullptr)}})});

    if (image != nullptr && back_buffer != nullptr)
    {
        HRESULT copy_zero_hr = E_FAIL;
        if (SUCCEEDED(clear_hr))
        {
            copy_zero_hr = device->CopyRects(back_buffer, nullptr, 0, image, nullptr);
        }
        std::vector<PixelSample> samples_zero;
        HRESULT lock_zero_hr = E_FAIL;
        long long pitch_zero = 0;
        std::string error_zero;
        const bool zero_read = read_surface_pixels(image, 320, 240, clear_color,
                                                   samples_zero, lock_zero_hr, pitch_zero, error_zero);
        root.push_back({"copyrects_zero", obj({{"copy_hr", hx(static_cast<unsigned long>(copy_zero_hr))},
                                               {"copy_name", q(hr_name(copy_zero_hr))},
                                               {"lock_hr", hx(static_cast<unsigned long>(lock_zero_hr))},
                                               {"pitch", num(pitch_zero)},
                                               {"read", jbool(zero_read)},
                                               {"samples", samples_json(samples_zero)}})});

        const RECT full = {0, 0, 320, 240};
        HRESULT copy_one_hr = E_FAIL;
        if (SUCCEEDED(clear_hr))
        {
            copy_one_hr = device->CopyRects(back_buffer, &full, 1, image, nullptr);
        }
        std::vector<PixelSample> samples_one;
        HRESULT lock_one_hr = E_FAIL;
        long long pitch_one = 0;
        std::string error_one;
        const bool one_read = read_surface_pixels(image, 320, 240, clear_color,
                                                  samples_one, lock_one_hr, pitch_one, error_one);
        bool one_match = one_read && !samples_one.empty();
        for (const PixelSample& sample : samples_one) one_match = one_match && sample.matches;
        root.push_back({"copyrects_one", obj({{"copy_hr", hx(static_cast<unsigned long>(copy_one_hr))},
                                              {"copy_name", q(hr_name(copy_one_hr))},
                                              {"lock_hr", hx(static_cast<unsigned long>(lock_one_hr))},
                                              {"pitch", num(pitch_one)},
                                              {"read", jbool(one_read)},
                                              {"all_match", jbool(one_match)},
                                              {"samples", samples_json(samples_one)}})});
    }

    IDirect3DTexture8* managed_texture = nullptr;
    const HRESULT texture_hr = device->CreateTexture(64, 64, 1, 0, D3DFMT_A8R8G8B8,
                                                     D3DPOOL_MANAGED, &managed_texture);
    Fields texture_fields = {{"create_hr", hx(static_cast<unsigned long>(texture_hr))},
                             {"create_name", q(hr_name(texture_hr))},
                             {"created", jbool(managed_texture != nullptr)}};
    if (managed_texture != nullptr)
    {
        D3DLOCKED_RECT locked = {};
        const HRESULT lock_hr = managed_texture->LockRect(0, &locked, nullptr, 0);
        bool wrote = false;
        bool read_back = false;
        if (SUCCEEDED(lock_hr))
        {
            for (int y = 0; y < 4; ++y)
            {
                DWORD* row = reinterpret_cast<DWORD*>(static_cast<BYTE*>(locked.pBits) + y * locked.Pitch);
                for (int x = 0; x < 4; ++x) row[x] = 0xFFFF0000ul;
            }
            managed_texture->UnlockRect(0);
            wrote = true;
            D3DLOCKED_RECT again = {};
            if (SUCCEEDED(managed_texture->LockRect(0, &again, nullptr, D3DLOCK_READONLY)))
            {
                DWORD value = 0;
                std::memcpy(&value, again.pBits, sizeof(value));
                read_back = (value & 0x00FFFFFFul) == 0x00FF0000ul;
                managed_texture->UnlockRect(0);
            }
        }
        texture_fields.push_back({"lock_hr", hx(static_cast<unsigned long>(lock_hr))});
        texture_fields.push_back({"wrote", jbool(wrote)});
        texture_fields.push_back({"read_back_red", jbool(read_back)});
        managed_texture->Release();
    }
    root.push_back({"managed_texture", obj(texture_fields)});

    IDirect3DVertexBuffer8* managed_vb = nullptr;
    const HRESULT vb_hr = device->CreateVertexBuffer(sizeof(Vertex) * 4, 0,
                                                     D3DFVF_XYZRHW | D3DFVF_DIFFUSE,
                                                     D3DPOOL_MANAGED, &managed_vb);
    root.push_back({"managed_vertex_buffer", obj({{"create_hr", hx(static_cast<unsigned long>(vb_hr))},
                                                  {"create_name", q(hr_name(vb_hr))},
                                                  {"created", jbool(managed_vb != nullptr)}})});
    if (managed_vb != nullptr) managed_vb->Release();

    IDirect3DIndexBuffer8* managed_ib = nullptr;
    const HRESULT ib_hr = device->CreateIndexBuffer(6 * sizeof(WORD), 0, D3DFMT_INDEX16,
                                                     D3DPOOL_MANAGED, &managed_ib);
    root.push_back({"managed_index_buffer", obj({{"create_hr", hx(static_cast<unsigned long>(ib_hr))},
                                                 {"create_name", q(hr_name(ib_hr))},
                                                 {"created", jbool(managed_ib != nullptr)}})});
    if (managed_ib != nullptr) managed_ib->Release();

    const DWORD draw_color = D3DCOLOR_XRGB(0x20, 0xE0, 0x40);
    const HRESULT draw_clear_hr = device->Clear(0, nullptr, D3DCLEAR_TARGET, D3DCOLOR_XRGB(0, 0, 0), 1.0f, 0);
    const HRESULT begin_hr = device->BeginScene();
    const HRESULT fvf_hr = device->SetVertexShader(D3DFVF_XYZRHW | D3DFVF_DIFFUSE);
    const HRESULT lighting_hr = device->SetRenderState(D3DRS_LIGHTING, FALSE);
    const HRESULT cull_hr = device->SetRenderState(D3DRS_CULLMODE, D3DCULL_NONE);
    D3DVIEWPORT8 viewport = {};
    viewport.X = 0;
    viewport.Y = 0;
    viewport.Width = 320;
    viewport.Height = 240;
    viewport.MinZ = 0.0f;
    viewport.MaxZ = 1.0f;
    const HRESULT viewport_hr = device->SetViewport(&viewport);
    const Vertex vertices[4] = {
        {0.0f, 0.0f, 0.0f, 1.0f, draw_color},
        {320.0f, 0.0f, 0.0f, 1.0f, draw_color},
        {0.0f, 240.0f, 0.0f, 1.0f, draw_color},
        {320.0f, 240.0f, 0.0f, 1.0f, draw_color}};
    const HRESULT draw_hr = device->DrawPrimitiveUP(D3DPT_TRIANGLESTRIP, 2, vertices, sizeof(Vertex));
    const HRESULT end_hr = device->EndScene();
    bool draw_match = false;
    HRESULT draw_copy_hr = E_FAIL;
    HRESULT draw_lock_hr = E_FAIL;
    long long draw_pitch = 0;
    std::vector<PixelSample> draw_samples;
    if (image != nullptr && back_buffer != nullptr && SUCCEEDED(draw_hr) && SUCCEEDED(end_hr))
    {
        const RECT full = {0, 0, 320, 240};
        draw_copy_hr = device->CopyRects(back_buffer, &full, 1, image, nullptr);
        std::string draw_error;
        if (read_surface_pixels(image, 320, 240, draw_color, draw_samples, draw_lock_hr, draw_pitch, draw_error))
        {
            draw_match = !draw_samples.empty();
            for (const PixelSample& sample : draw_samples) draw_match = draw_match && sample.matches;
        }
    }
    root.push_back({"fixed_function_draw", obj({{"clear_hr", hx(static_cast<unsigned long>(draw_clear_hr))},
                                                {"begin_hr", hx(static_cast<unsigned long>(begin_hr))},
                                                {"set_fvf_hr", hx(static_cast<unsigned long>(fvf_hr))},
                                                {"set_lighting_hr", hx(static_cast<unsigned long>(lighting_hr))},
                                                {"set_cull_none_hr", hx(static_cast<unsigned long>(cull_hr))},
                                                {"set_viewport_hr", hx(static_cast<unsigned long>(viewport_hr))},
                                                {"draw_hr", hx(static_cast<unsigned long>(draw_hr))},
                                                {"draw_name", q(hr_name(draw_hr))},
                                                {"end_hr", hx(static_cast<unsigned long>(end_hr))},
                                                {"copy_hr", hx(static_cast<unsigned long>(draw_copy_hr))},
                                                {"lock_hr", hx(static_cast<unsigned long>(draw_lock_hr))},
                                                {"all_match", jbool(draw_match)},
                                                {"samples", samples_json(draw_samples)}})});

    const HRESULT present_hr = device->Present(nullptr, nullptr, nullptr, nullptr);
    root.push_back({"present", obj({{"hr", hx(static_cast<unsigned long>(present_hr))},
                                    {"name", q(hr_name(present_hr))}})});

    const HRESULT coop_hr = device->TestCooperativeLevel();
    root.push_back({"test_cooperative_level", obj({{"hr", hx(static_cast<unsigned long>(coop_hr))},
                                                   {"name", q(hr_name(coop_hr))}})});

    // D3D9 Reset invalidates default-pool resources: release the back buffer
    // first and re-acquire it afterwards instead of reusing a stale pointer.
    if (back_buffer != nullptr)
    {
        back_buffer->Release();
        back_buffer = nullptr;
    }
    const HRESULT reset_hr = device->Reset(&present);
    Fields reset_fields = {{"hr", hx(static_cast<unsigned long>(reset_hr))},
                           {"name", q(hr_name(reset_hr))}};
    if (SUCCEEDED(reset_hr))
    {
        IDirect3DSurface8* reset_back_buffer = nullptr;
        const HRESULT post_back_hr = device->GetBackBuffer(0, D3DBACKBUFFER_TYPE_MONO, &reset_back_buffer);
        const HRESULT post_clear = device->Clear(0, nullptr, D3DCLEAR_TARGET,
                                                 D3DCOLOR_XRGB(0x11, 0x22, 0x33), 1.0f, 0);
        std::vector<PixelSample> post_samples;
        HRESULT post_lock = E_FAIL;
        long long post_pitch = 0;
        std::string post_error;
        bool post_match = false;
        if (image != nullptr && reset_back_buffer != nullptr && SUCCEEDED(post_clear))
        {
            const RECT full = {0, 0, 320, 240};
            const HRESULT post_copy = device->CopyRects(reset_back_buffer, &full, 1, image, nullptr);
            reset_fields.push_back({"post_backbuffer_hr", hx(static_cast<unsigned long>(post_back_hr))});
            reset_fields.push_back({"post_clear_hr", hx(static_cast<unsigned long>(post_clear))});
            reset_fields.push_back({"post_copy_hr", hx(static_cast<unsigned long>(post_copy))});
            if (read_surface_pixels(image, 320, 240, D3DCOLOR_XRGB(0x11, 0x22, 0x33),
                                    post_samples, post_lock, post_pitch, post_error))
            {
                post_match = !post_samples.empty();
                for (const PixelSample& sample : post_samples) post_match = post_match && sample.matches;
            }
            reset_fields.push_back({"post_readback_all_match", jbool(post_match)});
            reset_fields.push_back({"post_samples", samples_json(post_samples)});
        }
        if (reset_back_buffer != nullptr) reset_back_buffer->Release();
    }
    root.push_back({"reset", obj(reset_fields)});

    root.push_back({"translator_after", obj(info_fields())});

    if (image != nullptr) image->Release();
    if (back_buffer != nullptr) back_buffer->Release();
    device->Release();
    d3d->Release();
    const bool window_destroyed = hwnd == nullptr || DestroyWindow(hwnd) != FALSE;
    const bool class_unregistered = atom == 0 || UnregisterClassW(kWindowClass, window_class.hInstance) != FALSE;
    const bool library_freed = FreeLibrary(module) != FALSE;
    root.push_back({"cleanup", obj({{"image_released", jbool(true)},
                                    {"backbuffer_released", jbool(true)},
                                    {"device_released", jbool(true)},
                                    {"factory_released", jbool(true)},
                                    {"destroy_window", jbool(window_destroyed)},
                                    {"unregister_class", jbool(class_unregistered)},
                                    {"free_library", jbool(library_freed)}})});
    const DesktopState after = read_desktop();
    root.push_back({"desktop_after", obj(after.fields())});
    root.push_back({"completed", jbool(true)});

    const std::string text = obj(root) + "\n";
    if (!write_json(result_path.c_str(), text))
    {
        return 1;
    }
    std::printf("D3D8_TRANSLATOR_PROBE %s\n", text.c_str());
    return 0;
}
