// d3d9_caps_probe.cpp - read-only Direct3D 9 / 9Ex capability probe (x86).
//
// Mirrors d3d8_caps_probe.cpp for the newer runtime: it loads the absolute
// SystemDirectoryW\d3d9.dll, resolves Direct3DCreate9 and (if present)
// Direct3DCreate9Ex dynamically, then reads adapter count, display mode,
// adapter identifier and IDirect3D9::GetDeviceCaps / CheckDeviceType for
// D3DDEVTYPE_HAL, REF, SW and NULLREF.
//
// This translation unit includes <d3d9.h> only; it is a separate executable
// from d3d8_caps_probe.cpp, so the two header sets never share a compilation
// unit.
//
// The probe never creates an IDirect3DDevice9/9Ex, a window, a swapchain or a
// draw call.  A successful GetDeviceCaps means the caps are readable; it does
// NOT prove that CreateDevice or rendering would succeed.  Every HRESULT is
// the value actually returned by the system runtime.
//
// Usage: d3d9_caps_probe.exe <output.json>
// stdout: one line "D3D9_CAPS_JSON {..}" encoded as UTF-8.
// Exit codes: 0 = probe completed and the result was written; 1 = the probe
// could not write its result; 2 = usage error.

#include <windows.h>
#include <d3d9.h>

#include <cstdio>
#include <cstring>
#include <string>
#include <utility>
#include <vector>

namespace {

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

std::string arr(const std::vector<std::string>& items) {
    std::string out = "[";
    for (size_t index = 0; index < items.size(); ++index) {
        if (index) out += ",";
        out += items[index];
    }
    out += "]";
    return out;
}

const char* hr_name(long hr) {
    switch (static_cast<unsigned long>(hr)) {
    case 0x00000000ul: return "S_OK";
    case 0x80004001ul: return "E_NOTIMPL";
    case 0x80004002ul: return "E_NOINTERFACE";
    case 0x80004005ul: return "E_FAIL";
    case 0x8007000Eul: return "E_OUTOFMEMORY";
    case 0x80070057ul: return "E_INVALIDARG";
    case 0x80070005ul: return "E_ACCESSDENIED";
    case 0x88760066ul: return "D3DERR_INVALIDCALL";
    case 0x8876017Cul: return "D3DERR_OUTOFVIDEOMEMORY";
    case 0x8876017Ful: return "D3DERR_DRIVERINTERNALERROR";
    case 0x88760866ul: return "D3DERR_NOTFOUND";
    case 0x88760868ul: return "D3DERR_DEVICELOST";
    case 0x88760869ul: return "D3DERR_DEVICENOTRESET";
    case 0x8876086Aul: return "D3DERR_NOTAVAILABLE";
    case 0x8876086Bul: return "D3DERR_INVALIDDEVICE";
    case 0x8876086Cul: return "D3DERR_INVALIDCALL";
    case 0x8876086Dul: return "D3DERR_DRIVERINVALIDCALL";
    case 0x88760870ul: return "D3DERR_UNSUPPORTEDTEXTUREFILTER";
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
        std::string utf8 = narrow(text);
        while (!utf8.empty() && (utf8.back() == '\r' || utf8.back() == '\n'
                                 || utf8.back() == ' '))
            utf8.pop_back();
        message = utf8;
    }
    if (text) LocalFree(text);
    return message;
}

std::string last_error_field(DWORD code) {
    return obj({{"code", num(static_cast<long long>(code))},
                {"message", q(format_error(code))}});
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

// Read-only desktop identity of this process; nothing is switched or focused.
std::string desktop_json() {
    std::string station;
    HWINSTA winsta = GetProcessWindowStation();
    if (winsta) station = object_name(winsta);

    std::string thread_desktop;
    HDESK thread_handle = GetThreadDesktop(GetCurrentThreadId());
    if (thread_handle) thread_desktop = object_name(thread_handle);

    std::string input_desktop;
    DWORD input_error = 0;
    HDESK input_handle = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS);
    if (input_handle) {
        input_desktop = object_name(input_handle);
        CloseDesktop(input_handle);
    } else {
        input_error = GetLastError();
    }
    bool distinct = !thread_desktop.empty() && !input_desktop.empty()
        && _stricmp(thread_desktop.c_str(), input_desktop.c_str()) != 0;
    return obj({
        {"window_station", station.empty() ? nul() : q(station)},
        {"thread_desktop", thread_desktop.empty() ? nul() : q(thread_desktop)},
        {"input_desktop", input_desktop.empty() ? nul() : q(input_desktop)},
        {"input_distinct", jbool(distinct)},
        {"input_error", input_error ? last_error_field(input_error) : nul()},
    });
}

const char* format_name(D3DFORMAT format) {
    switch (static_cast<unsigned long>(format)) {
    case D3DFMT_UNKNOWN: return "D3DFMT_UNKNOWN";
    case D3DFMT_R8G8B8: return "D3DFMT_R8G8B8";
    case D3DFMT_A8R8G8B8: return "D3DFMT_A8R8G8B8";
    case D3DFMT_X8R8G8B8: return "D3DFMT_X8R8G8B8";
    case D3DFMT_R5G6B5: return "D3DFMT_R5G6B5";
    case D3DFMT_X1R5G5B5: return "D3DFMT_X1R5G5B5";
    case D3DFMT_A1R5G5B5: return "D3DFMT_A1R5G5B5";
    case D3DFMT_A4R4G4B4: return "D3DFMT_A4R4G4B4";
    default: return "other";
    }
}

const char* devtype_name(D3DDEVTYPE type) {
    switch (type) {
    case D3DDEVTYPE_HAL: return "HAL";
    case D3DDEVTYPE_REF: return "REF";
    case D3DDEVTYPE_SW: return "SW";
    case D3DDEVTYPE_NULLREF: return "NULLREF";
    default: return "other";
    }
}

std::string caps_json(IDirect3D9* d3d, D3DDEVTYPE type,
                      const D3DDISPLAYMODE& mode, bool have_mode) {
    D3DCAPS9 caps;
    std::memset(&caps, 0, sizeof(caps));
    HRESULT hr = d3d->GetDeviceCaps(D3DADAPTER_DEFAULT, type, &caps);
    Fields fields = {
        {"device_type", q(devtype_name(type))},
        {"device_type_value", num(static_cast<long long>(type))},
        {"result", hr_field(static_cast<long>(hr))},
        {"caps_written", jbool(SUCCEEDED(hr))},
    };
    if (SUCCEEDED(hr)) {
        fields.push_back({"adapter_ordinal", num(caps.AdapterOrdinal)});
        fields.push_back({"caps", hx(caps.Caps)});
        fields.push_back({"caps2", hx(caps.Caps2)});
        fields.push_back({"caps3", hx(caps.Caps3)});
        fields.push_back({"dev_caps", hx(caps.DevCaps)});
        fields.push_back({"primitive_misc_caps", hx(caps.PrimitiveMiscCaps)});
        fields.push_back({"raster_caps", hx(caps.RasterCaps)});
        fields.push_back({"texture_caps", hx(caps.TextureCaps)});
        fields.push_back({"max_texture_width", num(caps.MaxTextureWidth)});
        fields.push_back({"max_texture_height", num(caps.MaxTextureHeight)});
        fields.push_back({"max_texture_blend_stages",
                          num(caps.MaxTextureBlendStages)});
        fields.push_back({"max_simultaneous_textures",
                          num(caps.MaxSimultaneousTextures)});
        fields.push_back({"vertex_shader_version", hx(caps.VertexShaderVersion)});
        fields.push_back({"pixel_shader_version", hx(caps.PixelShaderVersion)});
        fields.push_back({"max_streams", num(caps.MaxStreams)});
    }
    if (have_mode) {
        HRESULT check = d3d->CheckDeviceType(
            D3DADAPTER_DEFAULT, type, mode.Format, mode.Format, TRUE);
        fields.push_back({"check_device_type_windowed",
                          hr_field(static_cast<long>(check))});
    }
    return obj(fields);
}

// Shared read-only query set for IDirect3D9 and IDirect3D9Ex.
Fields factory_fields(IDirect3D9* d3d, bool allow_nullref) {
    Fields fields;
    UINT adapters = d3d->GetAdapterCount();
    fields.push_back({"adapter_count", num(adapters)});

    D3DDISPLAYMODE mode;
    std::memset(&mode, 0, sizeof(mode));
    HRESULT mode_hr = d3d->GetAdapterDisplayMode(D3DADAPTER_DEFAULT, &mode);
    bool have_mode = SUCCEEDED(mode_hr);
    fields.push_back({"display_mode", obj({
        {"result", hr_field(static_cast<long>(mode_hr))},
        {"width", have_mode ? num(mode.Width) : nul()},
        {"height", have_mode ? num(mode.Height) : nul()},
        {"refresh_hz", have_mode ? num(mode.RefreshRate) : nul()},
        {"format", have_mode ? num(static_cast<long long>(mode.Format)) : nul()},
        {"format_name", have_mode ? q(format_name(mode.Format)) : nul()},
    })});

    std::string identifier = nul();
    if (adapters > 0) {
        D3DADAPTER_IDENTIFIER9 ident;
        std::memset(&ident, 0, sizeof(ident));
        HRESULT ident_hr = d3d->GetAdapterIdentifier(
            D3DADAPTER_DEFAULT, 0, &ident);
        Fields ident_fields = {
            {"result", hr_field(static_cast<long>(ident_hr))},
        };
        if (SUCCEEDED(ident_hr)) {
            ident.Driver[MAX_DEVICE_IDENTIFIER_STRING - 1] = '\0';
            ident.Description[MAX_DEVICE_IDENTIFIER_STRING - 1] = '\0';
            unsigned long long version =
                static_cast<unsigned long long>(ident.DriverVersion.QuadPart);
            char version_text[64];
            std::snprintf(version_text, sizeof(version_text),
                          "%u.%u.%u.%u",
                          static_cast<unsigned>((version >> 48) & 0xFFFF),
                          static_cast<unsigned>((version >> 32) & 0xFFFF),
                          static_cast<unsigned>((version >> 16) & 0xFFFF),
                          static_cast<unsigned>(version & 0xFFFF));
            ident_fields.push_back({"driver", q(ident.Driver)});
            ident_fields.push_back({"description", q(ident.Description)});
            ident_fields.push_back({"driver_version", q(version_text)});
            ident_fields.push_back({"vendor_id", num(ident.VendorId)});
            ident_fields.push_back({"device_id", num(ident.DeviceId)});
        }
        identifier = obj(ident_fields);
        fields.push_back({"adapter_identifier", identifier});
        fields.push_back({"adapter_mode_count", num(
            d3d->GetAdapterModeCount(D3DADAPTER_DEFAULT, mode.Format))});

        std::vector<std::string> rows;
        rows.push_back(caps_json(d3d, D3DDEVTYPE_HAL, mode, have_mode));
        rows.push_back(caps_json(d3d, D3DDEVTYPE_REF, mode, have_mode));
        rows.push_back(caps_json(d3d, D3DDEVTYPE_SW, mode, have_mode));
        if (allow_nullref)
            rows.push_back(caps_json(d3d, D3DDEVTYPE_NULLREF, mode, have_mode));
        fields.push_back({"caps", arr(rows)});
    } else {
        fields.push_back({"adapter_identifier", nul()});
        fields.push_back({"adapter_mode_count", nul()});
        fields.push_back({"caps", arr({})});
    }
    return fields;
}

}  // namespace

int wmain(int argc, wchar_t** argv) {
    if (argc < 2) {
        std::fputs("usage: d3d9_caps_probe.exe <output.json>\n", stderr);
        return 2;
    }
    Fields root;
    root.push_back({"schema", q("qqt-d3d9-caps-probe-v1")});
    root.push_back({"pid", num(GetCurrentProcessId())});
    root.push_back({"pointer_bits", num(static_cast<long long>(sizeof(void*) * 8))});
    root.push_back({"abi", obj({
        {"sizeof_d3dcaps9", num(static_cast<long long>(sizeof(D3DCAPS9)))},
        {"sizeof_displaymode", num(static_cast<long long>(sizeof(D3DDISPLAYMODE)))},
        {"sizeof_adapter_identifier9",
         num(static_cast<long long>(sizeof(D3DADAPTER_IDENTIFIER9)))},
        {"sizeof_present_parameters",
         num(static_cast<long long>(sizeof(D3DPRESENT_PARAMETERS)))},
    })});
    root.push_back({"desktop", desktop_json()});

    wchar_t system_dir[MAX_PATH] = {0};
    UINT system_len = GetSystemDirectoryW(system_dir, MAX_PATH);
    std::string system_dir_text = narrow(system_dir);
    root.push_back({"system_directory", system_len ? q(system_dir_text) : nul()});
    std::wstring dll_path;
    if (system_len && system_len + 10 < MAX_PATH) {
        dll_path.assign(system_dir);
        dll_path += L"\\d3d9.dll";
    }
    root.push_back({"dll_path", dll_path.empty() ? nul() : q(narrow(dll_path.c_str()))});

    HMODULE module = nullptr;
    DWORD load_error = 0;
    if (!dll_path.empty()) {
        module = LoadLibraryW(dll_path.c_str());
        if (!module) load_error = GetLastError();
    }
    root.push_back({"load_library", module
        ? obj({{"ok", jbool(true)}, {"error", nul()}})
        : obj({{"ok", jbool(false)},
               {"error", last_error_field(load_error)}})});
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

    using Create9Fn = IDirect3D9* (WINAPI*)(UINT);
    using Create9ExFn = HRESULT (WINAPI*)(UINT, IDirect3D9Ex**);
    Create9Fn create9 = module
        ? reinterpret_cast<Create9Fn>(
              reinterpret_cast<void*>(GetProcAddress(module, "Direct3DCreate9")))
        : nullptr;
    Create9ExFn create9ex = module
        ? reinterpret_cast<Create9ExFn>(
              reinterpret_cast<void*>(GetProcAddress(module, "Direct3DCreate9Ex")))
        : nullptr;
    root.push_back({"exports", obj({
        {"Direct3DCreate9", jbool(create9 != nullptr)},
        {"Direct3DCreate9Ex", jbool(create9ex != nullptr)},
    })});
    root.push_back({"sdk_version", num(D3D_SDK_VERSION)});

    // 1. Plain IDirect3D9 (no NULLREF: it belongs to 9Ex).
    IDirect3D9* d3d = create9 ? create9(D3D_SDK_VERSION) : nullptr;
    Fields factory = {
        {"created", jbool(d3d != nullptr)},
        {"error", d3d ? nul() : obj({{"code", num(0)},
            {"message", q("Direct3DCreate9 returned null")}})},
    };
    if (d3d) {
        Fields queried = factory_fields(d3d, false);
        factory.insert(factory.end(), queried.begin(), queried.end());
    }
    root.push_back({"idirect3d9", obj(factory)});

    // 2. IDirect3D9Ex when the system exports it; NULLREF caps are Ex-only.
    Fields factory_ex = {{"export_present", jbool(create9ex != nullptr)}};
    if (create9ex) {
        IDirect3D9Ex* ex = nullptr;
        HRESULT ex_hr = create9ex(D3D_SDK_VERSION, &ex);
        factory_ex.push_back({"create_result", hr_field(static_cast<long>(ex_hr))});
        factory_ex.push_back({"created", jbool(ex != nullptr)});
        if (ex) {
            IDirect3D9* base = static_cast<IDirect3D9*>(ex);
            Fields queried = factory_fields(base, true);
            factory_ex.insert(factory_ex.end(), queried.begin(), queried.end());
            LUID luid;
            std::memset(&luid, 0, sizeof(luid));
            HRESULT luid_hr = ex->GetAdapterLUID(D3DADAPTER_DEFAULT, &luid);
            factory_ex.push_back({"adapter_luid", obj({
                {"result", hr_field(static_cast<long>(luid_hr))},
                {"low_part", num(static_cast<long long>(luid.LowPart))},
                {"high_part", num(static_cast<long long>(luid.HighPart))},
            })});
            ex->Release();
            ex = nullptr;
        }
    }
    root.push_back({"idirect3d9ex", obj(factory_ex)});

    if (d3d) {
        d3d->Release();
        d3d = nullptr;
    }
    root.push_back({"safety", obj({
        {"created_device", jbool(false)},
        {"created_window", jbool(false)},
        {"created_swapchain", jbool(false)},
        {"draw_calls", num(0)},
        {"switch_desktop_calls", num(0)},
        {"set_thread_desktop_calls", num(0)},
        {"set_foreground_calls", num(0)},
        {"input_synthesis_calls", num(0)},
        {"notes", q("GetDeviceCaps success only means the caps are readable; "
                    "CreateDevice, Present and rendering are not tested")},
    })});

    std::string json = obj(root);
    HANDLE file = CreateFileW(argv[1], GENERIC_WRITE, FILE_SHARE_READ, nullptr,
                              CREATE_ALWAYS, FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE) {
        std::fprintf(stderr, "CreateFileW failed: %lu\n",
                     static_cast<unsigned long>(GetLastError()));
        if (module) FreeLibrary(module);
        return 1;
    }
    std::string terminated = json + "\n";
    DWORD written = 0;
    BOOL ok = WriteFile(file, terminated.data(),
                        static_cast<DWORD>(terminated.size()), &written, nullptr);
    CloseHandle(file);
    if (!ok || written != terminated.size()) {
        std::fprintf(stderr, "WriteFile failed: %lu\n",
                     static_cast<unsigned long>(GetLastError()));
        if (module) FreeLibrary(module);
        return 1;
    }
    std::string line = "D3D9_CAPS_JSON " + json + "\n";
    HANDLE out = GetStdHandle(STD_OUTPUT_HANDLE);
    if (out && out != INVALID_HANDLE_VALUE) {
        DWORD ignored = 0;
        WriteFile(out, line.data(), static_cast<DWORD>(line.size()), &ignored,
                  nullptr);
    }
    if (module) FreeLibrary(module);
    return 0;
}
