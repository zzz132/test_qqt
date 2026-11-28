// d3d8_exact_default_refusal.cpp - Phase4 negative case.
//
// Runs on the real input/default desktop on purpose and proves the exact-HD
// private entry refuses: LoadLibrary of the sibling d3d8.dll is allowed, but
// Direct3DCreate8 must return NULL because the private-desktop gate fails.
// No window, no device, no d3d8to9 load.  Never used to claim rendering.

#include <windows.h>
#include <d3d8.h>

#include <cstdio>
#include <string>
#include <vector>

namespace {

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

// JSON string escaping for paths and names that contain backslashes.
std::string json_escape(const std::string& text)
{
    std::string out;
    for (char ch : text)
    {
        if (ch == '\\' || ch == '"') { out += '\\'; out += ch; }
        else if (ch == '\n') out += "\\n";
        else if (static_cast<unsigned char>(ch) < 0x20) out += ' ';
        else out += ch;
    }
    return out;
}

std::string narrow(const wchar_t* text)
{
    if (text == nullptr) return std::string();
    const int size = WideCharToMultiByte(CP_UTF8, 0, text, -1, nullptr, 0, nullptr, nullptr);
    if (size <= 1) return std::string();
    std::string out(static_cast<size_t>(size - 1), '\0');
    WideCharToMultiByte(CP_UTF8, 0, text, -1, out.data(), size, nullptr, nullptr);
    return out;
}

}  // namespace

int wmain(int argc, wchar_t** argv)
{
    if (argc != 2)
    {
        std::fwprintf(stderr, L"usage: d3d8_exact_default_refusal.exe <result.json>\n");
        return 2;
    }
    wchar_t exe_path[MAX_PATH] = {};
    GetModuleFileNameW(nullptr, exe_path, MAX_PATH);
    std::wstring dir(exe_path);
    dir.resize(dir.find_last_of(L"\\/"));
    const std::wstring dll_path = dir + L"\\d3d8.dll";

    std::wstring desktop;
    const HDESK thread = GetThreadDesktop(GetCurrentThreadId());
    if (thread) query_object_name(thread, desktop);
    std::wstring input_name;
    const HDESK input = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS);
    if (input) { query_object_name(input, input_name); CloseDesktop(input); }

    const HMODULE module = LoadLibraryW(dll_path.c_str());
    BOOL translator_loaded = FALSE;
    if (module != nullptr) translator_loaded = GetModuleHandleW(L"qqt-private-d3d8to9.dll") != nullptr;
    using PFN_Create8 = IDirect3D8* (WINAPI*)(UINT);
    const PFN_Create8 create8 = module != nullptr
        ? reinterpret_cast<PFN_Create8>(GetProcAddress(module, "Direct3DCreate8")) : nullptr;
    IDirect3D8* d3d = create8 != nullptr ? create8(D3D_SDK_VERSION) : nullptr;
    const DWORD last_error = GetLastError();
    translator_loaded = GetModuleHandleW(L"qqt-private-d3d8to9.dll") != nullptr;

    const bool is_default = !desktop.empty() && !input_name.empty() &&
        _wcsicmp(desktop.c_str(), input_name.c_str()) == 0;
    const bool refused = d3d == nullptr && !translator_loaded;

    std::string text = "{";
    text += "\"schema\":\"qqt-peer-private-renderer-phase4-exact-default-refusal-v1\",";
    text += "\"thread_desktop\":\"" + json_escape(narrow(desktop.c_str())) + "\",";
    text += "\"input_desktop\":\"" + json_escape(narrow(input_name.c_str())) + "\",";
    text += "\"on_input_desktop\":" + std::string(is_default ? "true" : "false") + ",";
    text += "\"dll_path\":\"" + json_escape(narrow(dll_path.c_str())) + "\",";
    text += std::string("\"library_loaded\":") + (module != nullptr ? "true" : "false") + ",";
    text += std::string("\"create_resolved\":") + (create8 != nullptr ? "true" : "false") + ",";
    text += std::string("\"factory_null\":") + (d3d == nullptr ? "true" : "false") + ",";
    text += std::string("\"translator_loaded\":") + (translator_loaded ? "true" : "false") + ",";
    text += "\"last_error\":" + std::to_string(last_error) + ",";
    text += std::string("\"refused\":") + (refused ? "true" : "false") + ",";
    text += std::string("\"window_created\":false,\"device_created\":false,");
    text += std::string("\"passed\":") + ((refused && is_default) ? "true" : "false");
    text += "}\n";
    const HANDLE file = CreateFileW(argv[1], GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS,
                                    FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file != INVALID_HANDLE_VALUE)
    {
        DWORD written = 0;
        WriteFile(file, text.data(), static_cast<DWORD>(text.size()), &written, nullptr);
        CloseHandle(file);
    }
    if (d3d != nullptr) d3d->Release();
    if (module != nullptr) FreeLibrary(module);
    std::printf("EXACT_DEFAULT_REFUSAL %s", text.c_str());
    return (refused && is_default) ? 0 : 1;
}
