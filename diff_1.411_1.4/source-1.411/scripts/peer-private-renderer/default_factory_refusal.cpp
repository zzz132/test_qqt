// default_factory_refusal.cpp - QA-only Direct3DCreate8 gate refusal test.
//
// Runs on the real input/Default desktop with no window and no device. It
// loads the QA d3d8.dll by absolute path, confirms the library's own desktop
// gate reports unverified, calls Direct3DCreate8 once, and requires a null
// factory plus D3DERR_NOTAVAILABLE. It never creates a window/device and never
// calls SwitchDesktop/SetThreadDesktop/focus/input APIs.
//
// Usage: default_factory_refusal.exe <d3d8.dll> <result.json>

#include <windows.h>
#include <d3d8.h>
#include <cstdio>
#include <cwchar>
#include <string>
#include <vector>

namespace {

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
    const std::string raw = narrow(text.c_str());
    std::string out = "\"";
    for (unsigned char ch : raw)
    {
        if (ch == '"') out += "\\\"";
        else if (ch == '\\') out += "\\\\";
        else if (ch == '\n') out += "\\n";
        else if (ch == '\r') out += "\\r";
        else if (ch == '\t') out += "\\t";
        else out += static_cast<char>(ch);
    }
    out += "\"";
    return out;
}

std::string hx(unsigned long value)
{
    char buffer[16];
    std::snprintf(buffer, sizeof(buffer), "0x%08lX", value);
    return "\"" + std::string(buffer) + "\"";
}
std::string jbool(bool value) { return value ? "true" : "false"; }

BOOL CALLBACK count_own_windows(HWND hwnd, LPARAM param)
{
    DWORD pid = 0;
    GetWindowThreadProcessId(hwnd, &pid);
    if (pid == GetCurrentProcessId())
    {
        ++*reinterpret_cast<int*>(param);
    }
    return TRUE;
}

bool same_path(std::wstring left, std::wstring right)
{
    for (wchar_t& ch : left) if (ch == L'/') ch = static_cast<wchar_t>(92);
    for (wchar_t& ch : right) if (ch == L'/') ch = static_cast<wchar_t>(92);
    return _wcsicmp(left.c_str(), right.c_str()) == 0;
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

}  // namespace

int wmain(int argc, wchar_t** argv)
{
    if (argc != 3) return 2;
    const std::wstring dll_path = argv[1];
    const std::wstring result_path = argv[2];
    const bool d3d9_before = GetModuleHandleW(L"d3d9.dll") != nullptr;

    const HMODULE module = LoadLibraryW(dll_path.c_str());
    wchar_t loaded[MAX_PATH] = {};
    if (module != nullptr) GetModuleFileNameW(module, loaded, MAX_PATH);

    using PFN_Create8 = IDirect3D8* (WINAPI*)(UINT);
    using PFN_Info = BOOL (WINAPI*)(TranslatorInfo*);
    const PFN_Create8 create8 = module != nullptr
        ? reinterpret_cast<PFN_Create8>(GetProcAddress(module, "Direct3DCreate8")) : nullptr;
    const PFN_Info info_fn = module != nullptr
        ? reinterpret_cast<PFN_Info>(GetProcAddress(module, "QQTGetTranslatorInfo")) : nullptr;

    TranslatorInfo info = {};
    info.cbSize = sizeof(info);
    const bool gate_before = info_fn != nullptr && info_fn(&info) != FALSE
        ? info.desktop_gate_verified != FALSE : false;
    const long factory_state_before = info.factory_hr;

    IDirect3D8* factory = create8 != nullptr ? create8(D3D_SDK_VERSION) : nullptr;
    const bool factory_null = factory == nullptr;

    TranslatorInfo after = {};
    after.cbSize = sizeof(after);
    if (info_fn != nullptr) info_fn(&after);
    const long factory_hr = after.factory_hr;
    const bool d3d9_after = GetModuleHandleW(L"d3d9.dll") != nullptr;
    int own_windows = 0;
    EnumWindows(count_own_windows, reinterpret_cast<LPARAM>(&own_windows));

    const bool ok = module != nullptr && same_path(loaded, dll_path) && info_fn != nullptr &&
        create8 != nullptr && gate_before == false && factory_null &&
        factory_hr == static_cast<long>(0x8876086Aul) && !after.d3d9_loaded &&
        !d3d9_after && own_windows == 0;
    std::string json = "{";
    json += "\"schema\":\"qqt-peer-private-renderer-default-refusal-v1\",";
    json += "\"pid\":" + std::to_string(GetCurrentProcessId()) + ",";
    json += "\"d3d8_dll\":" + q(dll_path) + ",";
    json += "\"loaded_path\":" + q(loaded) + ",";
    json += "\"loaded_expected\":" + jbool(same_path(loaded, dll_path)) + ",";
    json += "\"info_available\":" + jbool(info_fn != nullptr) + ",";
    json += "\"create8_resolved\":" + jbool(create8 != nullptr) + ",";
    json += "\"desktop_gate_verified\":" + jbool(gate_before) + ",";
    json += "\"factory_null\":" + jbool(factory_null) + ",";
    json += "\"factory_hr\":" + hx(static_cast<unsigned long>(factory_hr)) + ",";
    json += "\"factory_hr_before\":" + hx(static_cast<unsigned long>(factory_state_before)) + ",";
    json += "\"d3d9_loaded\":" + jbool(after.d3d9_loaded != FALSE) + ",";
    json += "\"d3d9_module_before\":" + jbool(d3d9_before) + ",";
    json += "\"d3d9_module_after\":" + jbool(d3d9_after) + ",";
    json += "\"own_windows\":" + std::to_string(own_windows) + ",";
    json += "\"ok\":" + jbool(ok) + "}\n";
    write_json(result_path.c_str(), json);
    std::printf("%s", json.c_str());
    if (factory != nullptr) factory->Release();
    if (module != nullptr) FreeLibrary(module);
    return ok ? 0 : 1;
}
