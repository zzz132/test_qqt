#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_ITEM_KEYS_TEST
#include "item_hotkeys.h"
#include <cstdio>
#include <cstdlib>
#include <vector>
#define CHECK(x) do { if (!(x)) { std::fprintf(stderr, "line %d: %s\n", __LINE__, #x); std::exit(1); } } while (0)

static int protectionCalls = 0, failProtectionCall = 0;
static BOOL WINAPI testProtect(LPVOID p, SIZE_T n, DWORD mode, PDWORD old) {
    if (++protectionCalls == failProtectionCall) return FALSE;
    return VirtualProtect(p, n, mode, old);
}

// Execute the redirected CALL target with the retail x86 thiscall ABI and
// the actual native press/release machine code. No game or input is loaded.
static void execute(void* input, int action, uintptr_t target) {
    unsigned char code[] = {0x6a, static_cast<unsigned char>(action), 0xe8, 0,0,0,0, 0xc3};
    auto* thunk = static_cast<unsigned char*>(VirtualAlloc(nullptr, 4096,
        MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE));
    CHECK(thunk);
    const int32_t delta = static_cast<int32_t>(target - reinterpret_cast<uintptr_t>(thunk) - 7);
    memcpy(code + 3, &delta, 4);
    memcpy(thunk, code, sizeof(code));
    FlushInstructionCache(GetCurrentProcess(), thunk, sizeof(code));
    reinterpret_cast<void (__thiscall*)(void*)>(thunk)(input);
    CHECK(VirtualFree(thunk, 0, MEM_RELEASE));
}

static uintptr_t callTarget(uintptr_t call) {
    int32_t delta = 0;
    memcpy(&delta, reinterpret_cast<const void*>(call + 1), 4);
    return call + 5 + delta;
}

int main() {
    constexpr size_t imageSize = 0x1a6000;
    // Relocate only the isolated fixture so it cannot overwrite a process heap.
    auto* image = static_cast<unsigned char*>(VirtualAlloc(reinterpret_cast<void*>(QqtItemKeys::imageBase),
        imageSize, MEM_RESERVE | MEM_COMMIT, PAGE_EXECUTE_READWRITE));
    CHECK(image == reinterpret_cast<void*>(QqtItemKeys::imageBase));
    auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(image);
    dos->e_magic = IMAGE_DOS_SIGNATURE; dos->e_lfanew = 0x100;
    auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(image + 0x100);
    nt->Signature = IMAGE_NT_SIGNATURE;
    nt->FileHeader.Machine = IMAGE_FILE_MACHINE_I386;
    nt->OptionalHeader.Magic = IMAGE_NT_OPTIONAL_HDR32_MAGIC;
    nt->OptionalHeader.SizeOfImage = static_cast<DWORD>(imageSize);
    memcpy(reinterpret_cast<void*>(QqtItemKeys::pressAddress), QqtItemKeys::pressCode, sizeof(QqtItemKeys::pressCode));
    memcpy(reinterpret_cast<void*>(QqtItemKeys::releaseAddress), QqtItemKeys::releaseCode, sizeof(QqtItemKeys::releaseCode));
    for (const auto& site : QqtItemKeys::sites) {
        const unsigned char scan[] = {0x0f, 0xb6, 0x46, site.field};
        const unsigned char prefix[] = {0x6a, site.action, 0x8b, 0xce, 0xe8};
        memcpy(reinterpret_cast<void*>(site.scan), scan, sizeof(scan));
        memcpy(reinterpret_cast<void*>(site.call - 4), prefix, sizeof(prefix));
        const int32_t delta = static_cast<int32_t>(QqtItemKeys::pressAddress - site.call - 5);
        memcpy(reinterpret_cast<void*>(site.call + 1), &delta, 4);
    }
    std::vector<unsigned char> baseline(image, image + imageSize);
    CHECK(QqtItemKeys::Mask() == 0);
    CHECK(!QqtItemKeys::Verify(image + 1));
    for (const auto& site : QqtItemKeys::sites) {
        auto* byte = reinterpret_cast<unsigned char*>(site.call + 1);
        *byte ^= 1;
        std::vector<unsigned char> corrupt(image, image + imageSize);
        CHECK(!QqtItemKeys::InstallAt(image));
        CHECK(!memcmp(image, corrupt.data(), imageSize));
        *byte ^= 1;
    }
    protectionCalls = 0; failProtectionCall = 1;
    CHECK(!QqtItemKeys::InstallAt(image, testProtect));
    CHECK(!memcmp(image, baseline.data(), imageSize));
    protectionCalls = 0; failProtectionCall = 2;
    CHECK(!QqtItemKeys::InstallAt(image, testProtect));
    CHECK(protectionCalls == 3 && !memcmp(image, baseline.data(), imageSize));
    CHECK(QqtItemKeys::InstallAt(image));
    CHECK(QqtItemKeys::InstallAt(image)); // idempotent, already redirected
    for (size_t i = 0; i < imageSize; ++i) {
        bool displacement = false;
        for (const auto& site : QqtItemKeys::sites)
            if (i + QqtItemKeys::imageBase > site.call && i + QqtItemKeys::imageBase <= site.call + 4) displacement = true;
        CHECK(displacement || image[i] == baseline[i]);
    }
    for (int mask = 0; mask < 16; ++mask) {
        InterlockedExchange(&QqtItemKeys::disabled, mask);
        for (const auto& site : QqtItemKeys::sites) {
            unsigned char input[0x230] = {};
            input[site.field] = site.key;
            input[0x7c + site.key] = 0x80;
            input[site.action + 0x2d] = 1;
            unsigned char before[sizeof(input)]; memcpy(before, input, sizeof(input));
            execute(input, site.action, callTarget(site.call));
            CHECK(input[site.action + 0x0c] == ((mask & site.bit) ? 0 : 1));
            CHECK(input[site.action + 0x2d] == ((mask & site.bit) ? 1 : 0));
            for (size_t i = 0; i < sizeof(input); ++i)
                CHECK(i == site.action + 0x0cu || i == site.action + 0x2du || input[i] == before[i]);
            execute(input, site.action, callTarget(site.call));
            CHECK(input[site.action + 0x0c] == 0); // native one-press edge semantics
            // A custom non-alias key keeps its native item action.
            input[site.field] = 0x20; input[site.action + 0x2d] = 1;
            execute(input, site.action, callTarget(site.call));
            CHECK(input[site.action + 0x0c] == 1);
        }
        for (int action = 8; action <= 14; ++action) {
            unsigned char input[0x230] = {};
            input[action + 0x2d] = 1;
            execute(input, action, QqtItemKeys::pressAddress);
            CHECK(input[action + 0x0c] == 1); // numeric 1..7 still work
        }
    }
    unsigned char held[0x230] = {};
    held[0x54] = 0x9d; held[6 + 0x2d] = 1;
    InterlockedExchange(&QqtItemKeys::disabled, 8);
    execute(held, 6, callTarget(QqtItemKeys::Address(0x5a4d02)));
    CHECK(held[6 + 0x0c] == 0);

    wchar_t path[MAX_PATH] = {}, fileName[64] = {};
    CHECK(GetModuleFileNameW(nullptr, path, MAX_PATH));
    wchar_t* slash = wcsrchr(path, L'\\'); CHECK(slash);
    swprintf_s(fileName, 64, L"itemkeys-test-%lu.ini", GetCurrentProcessId());
    wcscpy_s(slash + 1, MAX_PATH - (slash + 1 - path), fileName);
    CHECK(GetFileAttributesW(path) == INVALID_FILE_ATTRIBUTES);
    wcscpy_s(QqtItemKeys::configPath, MAX_PATH, path);
    CHECK(WritePrivateProfileStringW(L"appearance", L"hide", L"1", path));
    QqtItemKeys::LoadPreference(); CHECK(QqtItemKeys::Mask() == 0);
    CHECK(QqtItemKeys::SetMask(10));
    InterlockedExchange(&QqtItemKeys::disabled, 0);
    QqtItemKeys::LoadPreference(); CHECK(QqtItemKeys::Mask() == 10);
    CHECK(GetPrivateProfileIntW(L"appearance", L"hide", 0, path) == 1);
    CHECK(!QqtItemKeys::SetMask(16) && !QqtItemKeys::SetMask(-1));
    CHECK(QqtItemKeys::Mask() == 10);
    QqtItemKeys::configPath[0] = 0;
    CHECK(!QqtItemKeys::SetMask(0) && QqtItemKeys::Mask() == 10);
    CHECK(DeleteFileW(path));
    CHECK(VirtualFree(image, 0, MEM_RELEASE));
    std::puts("PASS: 16 independent masks, retail x86 ABI/edge flags, numeric keys, custom bindings, Ctrl, unchanged raw input, preflight, atomic protection rollback, idempotence and persisted preferences");
}
