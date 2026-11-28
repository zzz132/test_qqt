// d3d9ex_device_probe.cpp - bounded hidden-desktop D3D9Ex device experiment.
//
// This probe is the device-creation follow-up to d3d9_caps_probe.cpp: caps
// being readable does not prove a device can be created.  It runs ONLY on a
// desktop created for this task, verifies that itself, then:
//
//   GetThreadDesktop/OpenInputDesktop names -> must be QQT.PeerLab.20261114.*
//   and must differ from the input desktop, otherwise it exits before any
//   window or device exists;
//   absolute SystemDirectoryW\d3d9.dll -> Direct3DCreate9Ex(D3D_SDK_VERSION);
//   one WS_EX_NOACTIVATE|WS_EX_TOOLWINDOW popup window, never ShowWindow(SW_SHOW);
//   CreateDeviceEx(windowed, D3DDEVTYPE_HAL, SOFTWARE_VERTEXPROCESSING |
//   NOWINDOWCHANGES), no fullscreen mode, no device-type sweep;
//   Clear(D3DCLEAR_TARGET, fixed color) + GetRenderTargetData + LockRect
//   readback of real pixels;
//   one bounded TestCooperativeLevel/PresentEx attempt (plus one retry after
//   SW_SHOWNOACTIVATE on this private desktop), reporting the real HRESULT and
//   whether it is S_PRESENT_OCCLUDED;
//   Release every COM object, DestroyWindow, UnregisterClass, FreeLibrary.
//
// No SwitchDesktop, SetThreadDesktop, SetForegroundWindow, SetActiveWindow,
// AttachThreadInput, SendInput, keybd_event, mouse_event or hotkey is used.
// A successful PresentEx is NOT claimed to be a visible frame on the user's
// display: the window lives on this task's hidden desktop only.
//
// Usage: d3d9ex_device_probe.exe <output.json>
// stdout: one line "D3D9EX_DEVICE_JSON {..}" encoded as UTF-8.
// Exit codes: 0 = probe completed and wrote its result; 1 = result write
// failed; 2 = usage error; 3 = desktop identity refusal (nothing created).

#include <windows.h>
#include <d3d9.h>

#include <cstdio>
#include <cstring>
#include <cwchar>
#include <string>
#include <utility>
#include <vector>

namespace {

const char kOwnPrefixUtf8[] = "QQT.PeerLab.20261114.";

using Fields = std::vector<std::pair<std::string, std::string>>;

std::string narrow(const wchar_t* text) {
    if (!text) return std::string();
    int size = WideCharToMultiByte(CP_UTF8, 0, text, -1, nullptr, 0, nullptr, nullptr);
    if (size <= 1) return std::string();
    std::string out(static_cast<size_t>(size - 1), '\0');
    WideCharToMultiByte(CP_UTF8, 0, text, -1, out.data(), size, nullptr, nullptr);
    return out;
}

std::string escape_json(const std::string& text) {
    std::string out;
    out.reserve(text.size() + 8);
    for (unsigned char ch : text) {
        switch (ch) {
        case '"': out += "\\\""; break;
        case '\\': out += "\\\\"; break;
        case '\b': out += "\\b"; break;
        case '\f': out += "\\f"; break;
        case '\n': out += "\\n"; break;
        case '\r': out += "\\r"; break;
        case '\t': out += "\\t"; break;
        default:
            if (ch < 0x20) {
                char buffer[8];
                std::snprintf(buffer, sizeof(buffer), "\\u%04x", ch);
                out += buffer;
            } else {
                out += static_cast<char>(ch);
            }
        }
    }
    return out;
}

std::string q(const std::string& text) { return "\"" + escape_json(text) + "\""; }
std::string q(const char* text) { return q(std::string(text ? text : "")); }

std::string num(long long value) {
    char buffer[32];
    std::snprintf(buffer, sizeof(buffer), "%lld", value);
    return buffer;
}

std::string jbool(bool value) { return value ? "true" : "false"; }
std::string nul() { return "null"; }

std::string hx(unsigned long value) {
    char buffer[16];
    std::snprintf(buffer, sizeof(buffer), "0x%08lX", value);
    return q(buffer);
}

std::string obj(const Fields& fields) {
    std::string out = "{";
    for (size_t index = 0; index < fields.size(); ++index) {
        if (index) out += ",";
        out += q(fields[index].first) + ":" + fields[index].second;
    }
    out += "}";
    return out;
}

const char* hr_name(long hr) {
    switch (static_cast<unsigned long>(hr)) {
    case 0x00000000ul: return "S_OK";
    case 0x00000001ul: return "S_FALSE";
    case 0x08760877ul: return "S_PRESENT_MODE_CHANGED";
    case 0x08760878ul: return "S_PRESENT_OCCLUDED";
    case 0x80004001ul: return "E_NOTIMPL";
    case 0x80004002ul: return "E_NOINTERFACE";
    case 0x80004005ul: return "E_FAIL";
    case 0x8007000Eul: return "E_OUTOFMEMORY";
    case 0x80070057ul: return "E_INVALIDARG";
    case 0x8876017Cul: return "D3DERR_OUTOFVIDEOMEMORY";
    case 0x8876017Ful: return "D3DERR_DRIVERINTERNALERROR";
    case 0x88760866ul: return "D3DERR_NOTFOUND";
    case 0x88760868ul: return "D3DERR_DEVICELOST";
    case 0x88760869ul: return "D3DERR_DEVICENOTRESET";
    case 0x8876086Aul: return "D3DERR_NOTAVAILABLE";
    case 0x8876086Bul: return "D3DERR_INVALIDDEVICE";
    case 0x8876086Cul: return "D3DERR_INVALIDCALL";
    case 0x8876086Dul: return "D3DERR_DRIVERINVALIDCALL";
    case 0x88760870ul: return "D3DERR_DEVICEREMOVED";
    case 0x88760874ul: return "D3DERR_WASSTILLDRAWING";
    default: return "unknown";
    }
}

std::string hr_field(long hr) {
    return obj({{"hr", hx(static_cast<unsigned long>(hr))},
                {"name", q(hr_name(hr))},
                {"succeeded", jbool(SUCCEEDED(hr))},
                {"failed", jbool(FAILED(hr))}});
}

std::string format_error(DWORD code) {
    wchar_t* text = nullptr;
    DWORD size = FormatMessageW(
        FORMAT_MESSAGE_ALLOCATE_BUFFER | FORMAT_MESSAGE_FROM_SYSTEM
            | FORMAT_MESSAGE_IGNORE_INSERTS,
        nullptr, code, 0, reinterpret_cast<wchar_t*>(&text), 0, nullptr);
    std::string message;
    if (size && text) {
        message = narrow(text);
        while (!message.empty() && (message.back() == '\r'
                                    || message.back() == '\n'
                                    || message.back() == ' '))
            message.pop_back();
    }
    if (text) LocalFree(text);
    return message;
}

std::string last_error_field(DWORD code) {
    return obj({{"code", num(static_cast<long long>(code))},
                {"message", q(format_error(code))}});
}

std::string utc_now() {
    SYSTEMTIME st;
    GetSystemTime(&st);
    char buffer[32];
    std::snprintf(buffer, sizeof(buffer), "%04u-%02u-%02uT%02u:%02u:%02uZ",
                  st.wYear, st.wMonth, st.wDay, st.wHour, st.wMinute, st.wSecond);
    return buffer;
}

std::string object_name(HANDLE handle) {
    DWORD needed = 0;
    GetUserObjectInformationW(handle, UOI_NAME, nullptr, 0, &needed);
    if (needed < sizeof(wchar_t)) return std::string();
    std::vector<wchar_t> buffer(needed / sizeof(wchar_t) + 1, L'\0');
    if (!GetUserObjectInformationW(handle, UOI_NAME, buffer.data(),
                                   needed + sizeof(wchar_t), &needed))
        return std::string();
    return narrow(buffer.data());
}

bool has_own_prefix(const std::string& name) {
    size_t prefix = std::strlen(kOwnPrefixUtf8);
    return name.size() > prefix
        && _strnicmp(name.c_str(), kOwnPrefixUtf8, prefix) == 0;
}

struct Identity {
    std::string station;
    std::string thread_desktop;
    std::string input_desktop;
    DWORD input_error = 0;
    bool input_distinct = false;
    std::string refusal;
};

Identity read_identity() {
    Identity identity;
    HWINSTA winsta = GetProcessWindowStation();
    if (winsta) identity.station = object_name(winsta);
    HDESK thread_handle = GetThreadDesktop(GetCurrentThreadId());
    if (thread_handle) identity.thread_desktop = object_name(thread_handle);
    HDESK input_handle = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS);
    if (input_handle) {
        identity.input_desktop = object_name(input_handle);
        CloseDesktop(input_handle);
    } else {
        identity.input_error = GetLastError();
    }
    identity.input_distinct = !identity.thread_desktop.empty()
        && !identity.input_desktop.empty()
        && _stricmp(identity.thread_desktop.c_str(),
                    identity.input_desktop.c_str()) != 0;
    if (identity.station.empty()
        || _stricmp(identity.station.c_str(), "WinSta0") != 0)
        identity.refusal = "window_station_is_not_winsta0";
    else if (!has_own_prefix(identity.thread_desktop))
        identity.refusal = "thread_desktop_is_not_this_task_prefix";
    else if (identity.input_desktop.empty())
        identity.refusal = "input_desktop_unknown";
    else if (!identity.input_distinct)
        identity.refusal = "thread_desktop_equals_input_desktop";
    return identity;
}

std::string identity_json(const Identity& identity) {
    return obj({
        {"window_station", identity.station.empty() ? nul() : q(identity.station)},
        {"thread_desktop",
         identity.thread_desktop.empty() ? nul() : q(identity.thread_desktop)},
        {"input_desktop",
         identity.input_desktop.empty() ? nul() : q(identity.input_desktop)},
        {"input_distinct", jbool(identity.input_distinct)},
        {"input_error",
         identity.input_error ? last_error_field(identity.input_error) : nul()},
        {"owned_prefix_ok", jbool(has_own_prefix(identity.thread_desktop))},
    });
}

std::string pixel_json(unsigned long value) {
    char buffer[16];
    std::snprintf(buffer, sizeof(buffer), "0x%08lX", value);
    return q(buffer);
}

}  // namespace

int wmain(int argc, wchar_t** argv) {
    Fields root;
    root.push_back({"schema", q("qqt-d3d9ex-device-probe-v1")});
    root.push_back({"pid", num(GetCurrentProcessId())});
    root.push_back({"pointer_bits", num(static_cast<long long>(sizeof(void*) * 8))});
    root.push_back({"started_utc", q(utc_now())});
    root.push_back({"abi", obj({
        {"sizeof_present_parameters",
         num(static_cast<long long>(sizeof(D3DPRESENT_PARAMETERS)))},
        {"sizeof_displaymode", num(static_cast<long long>(sizeof(D3DDISPLAYMODE)))},
        {"sizeof_creation_parameters",
         num(static_cast<long long>(sizeof(D3DDEVICE_CREATION_PARAMETERS)))},
    })});

    auto write_result = [&](int code) -> int {
        std::string json = obj(root);
        if (argc < 2) {
            std::fputs("usage: d3d9ex_device_probe.exe <output.json>\n", stderr);
            return 2;
        }
        HANDLE file = CreateFileW(argv[1], GENERIC_WRITE, FILE_SHARE_READ,
                                  nullptr, CREATE_ALWAYS, FILE_ATTRIBUTE_NORMAL,
                                  nullptr);
        if (file == INVALID_HANDLE_VALUE) {
            std::fprintf(stderr, "CreateFileW failed: %lu\n",
                         static_cast<unsigned long>(GetLastError()));
            return 1;
        }
        std::string terminated = json + "\n";
        DWORD written = 0;
        BOOL ok = WriteFile(file, terminated.data(),
                            static_cast<DWORD>(terminated.size()), &written,
                            nullptr);
        CloseHandle(file);
        if (!ok || written != terminated.size()) {
            std::fprintf(stderr, "WriteFile failed: %lu\n",
                         static_cast<unsigned long>(GetLastError()));
            return 1;
        }
        std::string line = "D3D9EX_DEVICE_JSON " + json + "\n";
        HANDLE out = GetStdHandle(STD_OUTPUT_HANDLE);
        if (out && out != INVALID_HANDLE_VALUE) {
            DWORD ignored = 0;
            WriteFile(out, line.data(), static_cast<DWORD>(line.size()),
                      &ignored, nullptr);
        }
        return code;
    };

    if (argc < 2) return write_result(2);

    // 0. Ownership evidence from inside the child process, then the hard
    //    desktop gate.  Nothing is created if this fails.
    STARTUPINFOW startup;
    std::memset(&startup, 0, sizeof(startup));
    startup.cb = sizeof(startup);
    GetStartupInfoW(&startup);
    BOOL in_job = FALSE;
    IsProcessInJob(GetCurrentProcess(), nullptr, &in_job);
    root.push_back({"child_runtime", obj({
        {"startup_lp_desktop",
         startup.lpDesktop && *startup.lpDesktop
             ? q(narrow(startup.lpDesktop)) : nul()},
        {"in_job_object", jbool(in_job != FALSE)},
    })});

    Identity desktop_before = read_identity();
    root.push_back({"desktop_before", identity_json(desktop_before)});
    if (!desktop_before.refusal.empty()) {
        root.push_back({"refusal", q(desktop_before.refusal)});
        root.push_back({"window_created", jbool(false)});
        root.push_back({"device_created", jbool(false)});
        return write_result(3);
    }

    // 1. Absolute system d3d9.dll only; a relative load could pick up a wrapper.
    wchar_t system_dir[MAX_PATH] = {0};
    UINT system_len = GetSystemDirectoryW(system_dir, MAX_PATH);
    std::string system_dir_text = narrow(system_dir);
    root.push_back({"system_directory",
                    system_len ? q(system_dir_text) : nul()});
    std::wstring dll_path;
    if (system_len && system_len + 10 < MAX_PATH) {
        dll_path.assign(system_dir);
        dll_path += L"\\d3d9.dll";
    }
    root.push_back({"dll_path",
                    dll_path.empty() ? nul() : q(narrow(dll_path.c_str()))});
    HMODULE module = dll_path.empty() ? nullptr : LoadLibraryW(dll_path.c_str());
    DWORD load_error = module ? 0 : GetLastError();
    root.push_back({"load_library", module
        ? obj({{"ok", jbool(true)}, {"error", nul()}})
        : obj({{"ok", jbool(false)}, {"error", last_error_field(load_error)}})});
    std::string loaded_path;
    bool loaded_is_system = false;
    if (module) {
        wchar_t buffer[4 * MAX_PATH] = {0};
        DWORD copied = GetModuleFileNameW(module, buffer,
                                          static_cast<DWORD>(std::size(buffer)));
        if (copied) loaded_path = narrow(buffer);
        if (!loaded_path.empty() && !system_dir_text.empty())
            loaded_is_system = _strnicmp(loaded_path.c_str(),
                                         system_dir_text.c_str(),
                                         system_dir_text.size()) == 0;
    }
    root.push_back({"loaded_module", obj({
        {"path", loaded_path.empty() ? nul() : q(loaded_path)},
        {"is_system_directory", jbool(loaded_is_system)},
        {"base", module ? hx(static_cast<unsigned long>(
                              reinterpret_cast<ULONG_PTR>(module))) : nul()},
    })});

    using Create9ExFn = HRESULT (WINAPI*)(UINT, IDirect3D9Ex**);
    Create9ExFn create9ex = module
        ? reinterpret_cast<Create9ExFn>(
              reinterpret_cast<void*>(GetProcAddress(module, "Direct3DCreate9Ex")))
        : nullptr;
    root.push_back({"exports", obj({{"Direct3DCreate9Ex", jbool(create9ex != nullptr)}})});
    if (!create9ex) {
        root.push_back({"error", q("Direct3DCreate9Ex export missing")});
        if (module) FreeLibrary(module);
        root.push_back({"device_created", jbool(false)});
        return write_result(0);
    }

    IDirect3D9Ex* d3d = nullptr;
    HRESULT factory_hr = create9ex(D3D_SDK_VERSION, &d3d);
    root.push_back({"factory", obj({
        {"create_result", hr_field(static_cast<long>(factory_hr))},
        {"created", jbool(d3d != nullptr)},
        {"sdk_version", num(D3D_SDK_VERSION)},
    })});
    if (!d3d) {
        if (module) FreeLibrary(module);
        root.push_back({"device_created", jbool(false)});
        return write_result(0);
    }

    // 2. Fresh per-process class (no hotkeys, no shared state) and a popup
    //    window that is never shown with SW_SHOW.
    std::wstring class_text = L"QQT.PeerLab.D3D9ExProbe.";
    wchar_t pid_text[16];
    std::swprintf(pid_text, std::size(pid_text), L"%lu",
                  static_cast<unsigned long>(GetCurrentProcessId()));
    class_text += pid_text;

    WNDCLASSEXW window_class;
    std::memset(&window_class, 0, sizeof(window_class));
    window_class.cbSize = sizeof(window_class);
    window_class.style = 0;
    window_class.lpfnWndProc = DefWindowProcW;
    window_class.hInstance = GetModuleHandleW(nullptr);
    window_class.lpszClassName = class_text.c_str();
    ATOM atom = RegisterClassExW(&window_class);
    DWORD class_error = atom ? 0 : GetLastError();
    root.push_back({"window_class", obj({
        {"name", q(narrow(class_text.c_str()))},
        {"registered", jbool(atom != 0)},
        {"error", class_error ? last_error_field(class_error) : nul()},
        {"hotkeys_registered", jbool(false)},
    })});
    if (!atom) {
        d3d->Release();
        if (module) FreeLibrary(module);
        root.push_back({"device_created", jbool(false)});
        return write_result(0);
    }

    const DWORD ex_style = WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW;
    const DWORD window_style = WS_POPUP;
    HWND hwnd = CreateWindowExW(ex_style, class_text.c_str(),
                                L"QQT D3D9Ex device probe", window_style,
                                0, 0, 320, 240, nullptr, nullptr,
                                GetModuleHandleW(nullptr), nullptr);
    DWORD create_error = hwnd ? 0 : GetLastError();
    root.push_back({"window", obj({
        {"created", jbool(hwnd != nullptr)},
        {"hwnd", hwnd ? hx(static_cast<unsigned long>(
                            reinterpret_cast<ULONG_PTR>(hwnd))) : nul()},
        {"ex_style", hx(ex_style)},
        {"style", hx(window_style)},
        {"visible_after_create", jbool(hwnd && IsWindowVisible(hwnd))},
        {"show_window_called", jbool(false)},
        {"error", create_error ? last_error_field(create_error) : nul()},
    })});
    if (!hwnd) {
        UnregisterClassW(class_text.c_str(), GetModuleHandleW(nullptr));
        d3d->Release();
        if (module) FreeLibrary(module);
        root.push_back({"device_created", jbool(false)});
        return write_result(0);
    }

    // Re-verify the desktop immediately before the device call.
    Identity desktop_at_device = read_identity();
    root.push_back({"desktop_at_device", identity_json(desktop_at_device)});
    if (!desktop_at_device.refusal.empty()) {
        DestroyWindow(hwnd);
        UnregisterClassW(class_text.c_str(), GetModuleHandleW(nullptr));
        d3d->Release();
        if (module) FreeLibrary(module);
        root.push_back({"refusal", q("desktop_changed_before_device")});
        root.push_back({"device_created", jbool(false)});
        return write_result(3);
    }

    D3DDISPLAYMODE mode;
    std::memset(&mode, 0, sizeof(mode));
    HRESULT mode_hr = d3d->GetAdapterDisplayMode(D3DADAPTER_DEFAULT, &mode);
    root.push_back({"display_mode", obj({
        {"result", hr_field(static_cast<long>(mode_hr))},
        {"width", SUCCEEDED(mode_hr) ? num(mode.Width) : nul()},
        {"height", SUCCEEDED(mode_hr) ? num(mode.Height) : nul()},
        {"refresh_hz", SUCCEEDED(mode_hr) ? num(mode.RefreshRate) : nul()},
        {"format", SUCCEEDED(mode_hr)
             ? num(static_cast<long long>(mode.Format)) : nul()},
    })});

    D3DPRESENT_PARAMETERS pp;
    std::memset(&pp, 0, sizeof(pp));
    pp.BackBufferWidth = 320;
    pp.BackBufferHeight = 240;
    pp.BackBufferFormat = D3DFMT_X8R8G8B8;
    pp.BackBufferCount = 1;
    pp.MultiSampleType = D3DMULTISAMPLE_NONE;
    pp.MultiSampleQuality = 0;
    pp.SwapEffect = D3DSWAPEFFECT_DISCARD;
    pp.hDeviceWindow = hwnd;
    pp.Windowed = TRUE;
    pp.EnableAutoDepthStencil = FALSE;
    pp.AutoDepthStencilFormat = D3DFMT_UNKNOWN;
    pp.Flags = 0;
    pp.FullScreen_RefreshRateInHz = 0;
    pp.PresentationInterval = D3DPRESENT_INTERVAL_IMMEDIATE;
    const DWORD behavior_flags = D3DCREATE_SOFTWARE_VERTEXPROCESSING
        | D3DCREATE_NOWINDOWCHANGES;
    root.push_back({"present_parameters", obj({
        {"back_buffer_width", num(pp.BackBufferWidth)},
        {"back_buffer_height", num(pp.BackBufferHeight)},
        {"back_buffer_format", num(static_cast<long long>(pp.BackBufferFormat))},
        {"back_buffer_count", num(pp.BackBufferCount)},
        {"swap_effect", num(static_cast<long long>(pp.SwapEffect))},
        {"windowed", jbool(pp.Windowed != FALSE)},
        {"h_device_window", hx(static_cast<unsigned long>(
                                reinterpret_cast<ULONG_PTR>(pp.hDeviceWindow)))},
        {"presentation_interval", num(static_cast<long long>(
            pp.PresentationInterval))},
        {"fullscreen_display_mode", nul()},
    })});
    root.push_back({"behavior_flags", obj({
        {"value", hx(behavior_flags)},
        {"device_type", q("HAL")},
        {"software_vertexprocessing",
         jbool((behavior_flags & D3DCREATE_SOFTWARE_VERTEXPROCESSING) != 0)},
        {"nowindowchanges",
         jbool((behavior_flags & D3DCREATE_NOWINDOWCHANGES) != 0)},
    })});

    LARGE_INTEGER frequency, start_counter, end_counter;
    QueryPerformanceFrequency(&frequency);
    QueryPerformanceCounter(&start_counter);
    IDirect3DDevice9Ex* device = nullptr;
    HRESULT device_hr = d3d->CreateDeviceEx(
        D3DADAPTER_DEFAULT, D3DDEVTYPE_HAL, hwnd, behavior_flags, &pp,
        nullptr, &device);
    QueryPerformanceCounter(&end_counter);
    long long device_ms = frequency.QuadPart
        ? static_cast<long long>((end_counter.QuadPart - start_counter.QuadPart)
                                 * 1000 / frequency.QuadPart)
        : -1;
    root.push_back({"device", obj({
        {"create_result", hr_field(static_cast<long>(device_hr))},
        {"created", jbool(device != nullptr)},
        {"create_ms", num(device_ms)},
    })});

    std::string cleanup_state = "device_not_created";
    bool device_created = false;
    bool color_verified = false;
    bool present_attempted = false;
    if (device) {
        device_created = true;
        cleanup_state = "device_alive";

        D3DDEVICE_CREATION_PARAMETERS creation;
        std::memset(&creation, 0, sizeof(creation));
        HRESULT creation_hr = device->GetCreationParameters(&creation);
        root.push_back({"device_creation_parameters", obj({
            {"result", hr_field(static_cast<long>(creation_hr))},
            {"adapter_ordinal", SUCCEEDED(creation_hr)
                 ? num(creation.AdapterOrdinal) : nul()},
            {"device_type", SUCCEEDED(creation_hr)
                 ? num(static_cast<long long>(creation.DeviceType)) : nul()},
            {"h_focus_window", SUCCEEDED(creation_hr)
                 ? hx(static_cast<unsigned long>(
                      reinterpret_cast<ULONG_PTR>(creation.hFocusWindow))) : nul()},
            {"behavior_flags", SUCCEEDED(creation_hr)
                 ? hx(creation.BehaviorFlags) : nul()},
        })});

        // 3. Clear a fixed color on the real back buffer, copy to a SYSTEMMEM
        //    surface, lock it and read the actual pixels back.
        const D3DCOLOR clear_color = D3DCOLOR_XRGB(0xA1, 0xB2, 0xC3);
        const unsigned long expected_rgb = 0x00A1B2C3ul;
        IDirect3DSurface9* back = nullptr;
        HRESULT back_hr = device->GetBackBuffer(
            0, 0, D3DBACKBUFFER_TYPE_MONO, &back);
        HRESULT clear_hr = E_FAIL;
        IDirect3DSurface9* readback = nullptr;
        HRESULT readback_surface_hr = E_FAIL;
        HRESULT get_data_hr = E_FAIL;
        HRESULT lock_hr = E_FAIL;
        std::vector<std::string> pixels;
        bool all_match = false;
        int sample_count = 0;
        int match_count = 0;
        if (SUCCEEDED(back_hr) && back) {
            clear_hr = device->Clear(0, nullptr, D3DCLEAR_TARGET, clear_color,
                                     1.0f, 0);
            readback_surface_hr = device->CreateOffscreenPlainSurface(
                320, 240, D3DFMT_X8R8G8B8, D3DPOOL_SYSTEMMEM, &readback,
                nullptr);
            if (SUCCEEDED(clear_hr) && SUCCEEDED(readback_surface_hr)
                && readback) {
                get_data_hr = device->GetRenderTargetData(back, readback);
                D3DLOCKED_RECT locked;
                std::memset(&locked, 0, sizeof(locked));
                if (SUCCEEDED(get_data_hr))
                    lock_hr = readback->LockRect(&locked, nullptr,
                                                 D3DLOCK_READONLY);
                if (SUCCEEDED(lock_hr)) {
                    const unsigned x[] = {0u, 160u, 319u, 17u, 300u};
                    const unsigned y[] = {0u, 120u, 239u, 200u, 33u};
                    for (int index = 0; index < 5; ++index) {
                        const auto* row =
                            static_cast<const unsigned char*>(locked.pBits)
                            + static_cast<size_t>(y[index]) * locked.Pitch;
                        unsigned long value = 0;
                        std::memcpy(&value, row + x[index] * 4, 4);
                        ++sample_count;
                        if ((value & 0x00FFFFFFul) == expected_rgb) ++match_count;
                        pixels.push_back(obj({
                            {"x", num(x[index])},
                            {"y", num(y[index])},
                            {"argb", pixel_json(value)},
                            {"rgb_masked", pixel_json(value & 0x00FFFFFFul)},
                            {"matches_expected",
                             jbool((value & 0x00FFFFFFul) == expected_rgb)},
                        }));
                    }
                    all_match = (match_count == sample_count);
                    readback->UnlockRect();
                }
            }
        }
        color_verified = all_match;
        std::string pixel_array = "[";
        for (size_t index = 0; index < pixels.size(); ++index) {
            if (index) pixel_array += ",";
            pixel_array += pixels[index];
        }
        pixel_array += "]";
        root.push_back({"clear_and_readback", obj({
            {"get_back_buffer", hr_field(static_cast<long>(back_hr))},
            {"clear_result", hr_field(static_cast<long>(clear_hr))},
            {"clear_argb", hx(static_cast<unsigned long>(clear_color))},
            {"offscreen_surface", hr_field(static_cast<long>(readback_surface_hr))},
            {"get_render_target_data", hr_field(static_cast<long>(get_data_hr))},
            {"lock_rect", hr_field(static_cast<long>(lock_hr))},
            {"pixels", pixel_array},
            {"sample_count", num(sample_count)},
            {"match_count", num(match_count)},
            {"expected_rgb", pixel_json(expected_rgb)},
            {"all_pixels_match", jbool(all_match)},
        })});

        // 4. One bounded present/cooperative-level attempt, then at most one
        //    retry after SW_SHOWNOACTIVATE on this private desktop.
        HRESULT coop_hr = device->TestCooperativeLevel();
        root.push_back({"test_cooperative_level_before_present",
                        hr_field(static_cast<long>(coop_hr))});

        HRESULT state_hr = device->CheckDeviceState(hwnd);
        HRESULT present_hr = device->PresentEx(nullptr, nullptr, nullptr, 0, 0);
        present_attempted = true;
        bool occluded = (static_cast<unsigned long>(present_hr) == 0x08760878ul);
        root.push_back({"present", obj({
            {"check_device_state", hr_field(static_cast<long>(state_hr))},
            {"present_ex", hr_field(static_cast<long>(present_hr))},
            {"occluded", jbool(occluded)},
            {"window_visible", jbool(IsWindowVisible(hwnd))},
            {"show_window_called", jbool(false)},
            {"retry", nul()},
        })});

        if (!SUCCEEDED(present_hr) || occluded) {
            // The window is on this task's own desktop, so a non-activating
            // show cannot reach the user's desktop.  Recorded as-is.
            ShowWindow(hwnd, SW_SHOWNOACTIVATE);
            Sleep(50);
            HRESULT coop_after = device->TestCooperativeLevel();
            HRESULT state_after = device->CheckDeviceState(hwnd);
            HRESULT present_after = device->PresentEx(nullptr, nullptr, nullptr,
                                                      0, 0);
            bool occluded_after =
                (static_cast<unsigned long>(present_after) == 0x08760878ul);
            root.push_back({"present_retry", obj({
                {"show_window", q("SW_SHOWNOACTIVATE")},
                {"window_visible", jbool(IsWindowVisible(hwnd))},
                {"test_cooperative_level",
                 hr_field(static_cast<long>(coop_after))},
                {"check_device_state", hr_field(static_cast<long>(state_after))},
                {"present_ex", hr_field(static_cast<long>(present_after))},
                {"occluded", jbool(occluded_after)},
            })});
        }

        // 5. Release in reverse order of creation.
        if (readback) { readback->Release(); readback = nullptr; }
        if (back) { back->Release(); back = nullptr; }
        device->Release();
        device = nullptr;
        cleanup_state = "com_released";
    }

    DestroyWindow(hwnd);
    hwnd = nullptr;
    BOOL unregistered = UnregisterClassW(class_text.c_str(),
                                         GetModuleHandleW(nullptr));
    d3d->Release();
    d3d = nullptr;
    BOOL freed = module ? FreeLibrary(module) : FALSE;
    module = nullptr;

    Identity desktop_after = read_identity();
    root.push_back({"cleanup", obj({
        {"destroy_window_called", jbool(true)},
        {"unregister_class", jbool(unregistered != FALSE)},
        {"factory_released", jbool(true)},
        {"free_library", jbool(freed != FALSE)},
        {"state", q(cleanup_state)},
    })});
    root.push_back({"desktop_after", identity_json(desktop_after)});
    root.push_back({"safety", obj({
        {"window_created", jbool(true)},
        {"window_shown_with_sw_show", jbool(false)},
        {"toggle_desktop", jbool(false)},
        {"set_thread_desktop", jbool(false)},
        {"set_foreground_window", jbool(false)},
        {"set_active_window", jbool(false)},
        {"attach_thread_input", jbool(false)},
        {"input_synthesis", jbool(false)},
        {"hotkeys_registered", jbool(false)},
        {"device_types_tried", q("HAL")},
        {"present_attempted", jbool(present_attempted)},
    })});
    root.push_back({"device_created", jbool(device_created)});
    root.push_back({"color_verified", jbool(color_verified)});
    root.push_back({"finished_utc", q(utc_now())});
    return write_result(0);
}
