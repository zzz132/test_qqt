// Isolated file-identity regression: maps the supplied MFC as inert PE data.
// Never calls its entrypoint, a delay thunk, Hooks::Install or a game function.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <winsock2.h>
#include <windows.h>
#include <bcrypt.h>
#include <cstring>
#include <cstdio>
#include <vector>
#include "mfc_socket_imports.h"

int wmain(int argc, wchar_t** argv) {
    if (argc != 3 || (std::wcscmp(argv[2], L"accept") && std::wcscmp(argv[2], L"reject"))) return 2;
    if (GetModuleHandleW(L"MFC42.DLL") || GetModuleHandleW(L"vqqsdl.dll") || GetModuleHandleW(L"TenQQt.dll")) return 3;
    const auto image = LoadLibraryExW(argv[1], nullptr, DONT_RESOLVE_DLL_REFERENCES);
    if (!image) { std::fprintf(stderr, "inert mapping failed: %lu\n", GetLastError()); return 4; }
    const bool accepted = QqtUDPRecovery::PinnedBundledMfc(image, image);
    const bool foreignSibling = QqtUDPRecovery::PinnedBundledMfc(image, GetModuleHandleW(L"KERNEL32.dll"));
    struct Entry { ULONG_PTR* address; ULONG_PTR original, replacement; };
    std::vector<Entry> mandatory, optional;
    const std::array<ULONG_PTR,6> replacements{0x12340001,0x12340002,0x12340003,0x12340004,0x12340005,0x12340006};
    const bool table = QqtUDPRecovery::AppendMfcSocketImports(image, image, mandatory, replacements);
    const bool async = QqtUDPRecovery::AppendMfcAsyncSelectImport(image, image, optional, 0x12340007);
    const bool noGameModules = !GetModuleHandleW(L"vqqsdl.dll") && !GetModuleHandleW(L"TenQQt.dll");
    FreeLibrary(image);
    const bool expected = !std::wcscmp(argv[2], L"accept");
    if (accepted != expected || foreignSibling || !noGameModules || table != expected || async != expected ||
        mandatory.size() != (expected ? 6u : 0u) || optional.size() != (expected ? 1u : 0u)) {
        std::fprintf(stderr, "MFC identity accepted=%d expected=%d foreign=%d no_game_modules=%d mandatory=%zu optional=%zu\n",
                     accepted, expected, foreignSibling, noGameModules, mandatory.size(), optional.size());
        return 1;
    }
    std::printf("PASS inert MFC identity: accepted=%d mandatory=%zu optional=%zu; foreign sibling rejected; no writes or game DLL initialized\n",
                accepted, mandatory.size(), optional.size());
    return 0;
}
