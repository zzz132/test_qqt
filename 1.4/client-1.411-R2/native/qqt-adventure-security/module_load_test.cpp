// Isolated host only. It maps Client.exe as inert data, never starts it, and
// uses a separately compiled QQT_ADVENTURE_SECURITY_TEST extension. The host
// validates identical original Client RVAs at an inert allocation, avoiding
// any overlap with the QA executable or its heap. Production still requires
// the real Client's fixed 0x400000 image base.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cstdio>
#include <vector>
#include <cstring>
#include "adapter.h"

static unsigned char* MapInertClient(const wchar_t* path) {
    HANDLE file = CreateFileW(path,GENERIC_READ,FILE_SHARE_READ,nullptr,OPEN_EXISTING,0,nullptr);
    if (file == INVALID_HANDLE_VALUE) { std::printf("Open inert image failed: %lu\n",GetLastError()); return nullptr; }
    const DWORD size = GetFileSize(file,nullptr);
    std::vector<unsigned char> raw(size);
    DWORD read = 0;
    const bool ok = size > 4096 && ReadFile(file,raw.data(),size,&read,nullptr) && read == size;
    CloseHandle(file);
    if (!ok) { std::puts("Read inert image failed."); return nullptr; }
    auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(raw.data());
    if (dos->e_magic != IMAGE_DOS_SIGNATURE || dos->e_lfanew <= 0 || static_cast<size_t>(dos->e_lfanew) + sizeof(IMAGE_NT_HEADERS32) > raw.size()) return nullptr;
    auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(raw.data() + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->OptionalHeader.ImageBase != 0x400000 || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC) return nullptr;
    auto* mapped = static_cast<unsigned char*>(VirtualAlloc(nullptr,nt->OptionalHeader.SizeOfImage,MEM_RESERVE|MEM_COMMIT,PAGE_READWRITE));
    if (!mapped) return nullptr;
    std::memcpy(mapped,raw.data(),nt->OptionalHeader.SizeOfHeaders);
    auto* section = IMAGE_FIRST_SECTION(nt);
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i) {
        if (!section[i].SizeOfRawData) continue;
        if (static_cast<size_t>(section[i].PointerToRawData) + section[i].SizeOfRawData > raw.size() ||
            static_cast<size_t>(section[i].VirtualAddress) + section[i].SizeOfRawData > nt->OptionalHeader.SizeOfImage) { std::printf("Inert section %u exceeded raw/image bounds.\n",i); return nullptr; }
        std::memcpy(mapped + section[i].VirtualAddress,raw.data() + section[i].PointerToRawData,section[i].SizeOfRawData);
    }
    return mapped;
}

int wmain(int argc, wchar_t** argv) {
    if (argc != 2) return 1;
    if (GetModuleHandleW(L"QQTSection.dll") || GetModuleHandleW(L"NetCenter.dll")) return 2;
    auto* client = MapInertClient(argv[1]);
    if (!client) return 3;
    HMODULE features = LoadLibraryW(L"qqtfeatures-fixture.pyd");
    if (!features) { std::printf("Fixture extension load failed: %lu\n",GetLastError()); return 4; }
    const auto fixture = reinterpret_cast<DWORD (__stdcall*)(void*)>(GetProcAddress(features,"QqtSetAdventureFixtureClientForTest@4"));
    const auto install = reinterpret_cast<DWORD (__stdcall*)(void*)>(GetProcAddress(features,"QqtInstallAdventureSession@4"));
    if (!fixture || !install || fixture(client) != 1) return 5;
    QqtAdventureSecurity::SessionMaterial material{};
    material.magic = 0x31415351; material.uin = 1000001;
    for (unsigned i = 0; i < 32; ++i) material.key[i] = static_cast<unsigned char>(i+1);
    for (unsigned i = 0; i < 16; ++i) material.identity[i] = static_cast<unsigned char>(i+1);
    const auto original = material;
    const auto originalDraw = client[0x25220];
    client[0x25220] ^= 1;
    if (install(&material) != 0 || GetModuleHandleW(L"QQTSection.dll") || GetModuleHandleW(L"NetCenter.dll")) return 10;
    client[0x25220] = originalDraw;
    material = original;
    if (install(&material) != 1) { std::puts("Real session export rejected module preparation/signatures."); return 6; }
    const unsigned char zero[sizeof(material)]{};
    if (std::memcmp(&material,zero,sizeof(material))) return 7;
    auto* section = reinterpret_cast<unsigned char*>(GetModuleHandleW(L"QQTSection.dll"));
    auto* net = reinterpret_cast<unsigned char*>(GetModuleHandleW(L"NetCenter.dll"));
    if (!section || !net || client[0x1a2447] != 0xe9 || section[0x15a0] != 0xe9 || net[0x1949c] != 0xe9) return 8;
    material = original;
    if (install(&material) != 1 || std::memcmp(&material,zero,sizeof(material))) return 9;
    std::puts("Isolated native host passed: absent modules preloaded from its own absolute directory, original Client image guards, all three installed jumps, real stdcall session export, idempotent activation and cleared input. Original Client code was never executed.");
    return 0;
}
