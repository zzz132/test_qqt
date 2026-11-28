#define QQT_UDP_RECOVERY_TEST
#include "hooks.h"
#include <cassert>
#include <cstdio>
using QqtUDPRecovery::Hooks;
struct Fixture {
    unsigned char *image =
        static_cast<unsigned char *>(VirtualAlloc(nullptr, 0x4000, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
    ULONG_PTR *slots = reinterpret_cast<ULONG_PTR *>(image + 0x2000);
    Fixture() {
        assert(image);
        auto dos = reinterpret_cast<IMAGE_DOS_HEADER *>(image);
        dos->e_magic = IMAGE_DOS_SIGNATURE;
        dos->e_lfanew = 0x100;
        auto nt = reinterpret_cast<IMAGE_NT_HEADERS32 *>(image + 0x100);
        nt->Signature = IMAGE_NT_SIGNATURE;
        nt->OptionalHeader.Magic = IMAGE_NT_OPTIONAL_HDR32_MAGIC;
        nt->OptionalHeader.SizeOfImage = 0x4000;
        nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT] = {0x1000, 40};
        auto desc = reinterpret_cast<IMAGE_IMPORT_DESCRIPTOR *>(image + 0x1000);
        desc->Name = 0x1100;
        desc->OriginalFirstThunk = 0x1200;
        desc->FirstThunk = 0x2000;
        std::memcpy(image + 0x1100, "WS2_32.dll", 11);
        auto names = reinterpret_cast<ULONG_PTR *>(image + 0x1200);
        names[0] = IMAGE_ORDINAL_FLAG32 | 20;
        names[1] = IMAGE_ORDINAL_FLAG32 | 17;
        names[2] = IMAGE_ORDINAL_FLAG32 | 3;
        names[3] = IMAGE_ORDINAL_FLAG32 | 18;
        Reset();
    }
    void Reset() {
        slots[0] = reinterpret_cast<ULONG_PTR>(&::sendto);
        slots[1] = reinterpret_cast<ULONG_PTR>(&::recvfrom);
        slots[2] = reinterpret_cast<ULONG_PTR>(&::closesocket);
        slots[3] = reinterpret_cast<ULONG_PTR>(&::select);
    }
    bool Original() const {
        return slots[0] == reinterpret_cast<ULONG_PTR>(&::sendto) &&
               slots[1] == reinterpret_cast<ULONG_PTR>(&::recvfrom) &&
               slots[2] == reinterpret_cast<ULONG_PTR>(&::closesocket) &&
               slots[3] == reinterpret_cast<ULONG_PTR>(&::select);
    }
    HMODULE Module() const { return reinterpret_cast<HMODULE>(image); }
    ~Fixture() { VirtualFree(image, 0, MEM_RELEASE); }
};
int main() {
    Fixture a, b;
    assert(!Hooks::TestInstall(a.Module(), nullptr) && a.Original());
    b.slots[1] = 0x12345678; // legitimate unknown third-party hook remains intact
    assert(!Hooks::TestInstall(a.Module(), b.Module()));
    assert(a.Original() && b.slots[1] == 0x12345678);
    b.Reset();
    for (int fail = 0; fail < 8; ++fail) {
        assert(!Hooks::TestInstall(a.Module(), b.Module(), fail));
        assert(a.Original() && b.Original());
    }
    // A malformed second PE is rejected before changing the first module.
    *reinterpret_cast<WORD *>(b.image) = 0;
    assert(!Hooks::TestInstall(a.Module(), b.Module()) && a.Original());
    *reinterpret_cast<WORD *>(b.image) = IMAGE_DOS_SIGNATURE;
    DWORD old = 0;
    assert(VirtualProtect(a.image + 0x2000, 0x1000, PAGE_READONLY, &old));
    assert(Hooks::TestInstall(a.Module(), b.Module()));
    MEMORY_BASIC_INFORMATION info{};
    assert(VirtualQuery(a.slots, &info, sizeof(info)) == sizeof(info) && info.Protect == PAGE_READONLY);
    assert(a.slots[0] == reinterpret_cast<ULONG_PTR>(&Hooks::Send));
    assert(b.slots[2] == reinterpret_cast<ULONG_PTR>(&Hooks::Close));
    assert(b.slots[3] == reinterpret_cast<ULONG_PTR>(&Hooks::Select));
    assert(Hooks::TestInstall(a.Module(), b.Module()));
    std::puts("UDP IAT install: two-module preflight, foreign hooks unchanged, "
              "eight partial-write rollback points, read-only protection and "
              "repeat install passed");
}
