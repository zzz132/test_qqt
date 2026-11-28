// Disposable x86 fixture: real stdcall/thiscall, vtable installation and rollback.
// No game process, client files, network or account data are modified.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cassert>
#include <cstdio>
#include <cstring>
#include <cmath>
#include <cstdint>
#include <initializer_list>

static void* failWrite = nullptr;
static bool writeCode(void* target, const void* data, size_t size) {
    if (target == failWrite) return false;
    DWORD protection = 0;
    if (!VirtualProtect(target, size, PAGE_EXECUTE_READWRITE, &protection)) return false;
    memcpy(target, data, size);
    FlushInstructionCache(GetCurrentProcess(), target, size);
    DWORD ignored = 0;
    return VirtualProtect(target, size, protection, &ignored) != 0;
}
#include "hooks.h"
using namespace QqtAdventureProgress;

static void* roomTable[0x314 / 4] = {};
static void* rootTable[6] = {};
static void** room = roomTable;
static void** root = rootTable;
static unsigned pveCalls = 0, percentageCalls = 0;
static uint32_t lastCourage = 0;
static bool getterFailure = false;
// Reserve the verified client-address range inside this fixture's own BSS.
// Otherwise the Windows loader may place a process heap at one of these VAs.
static volatile unsigned char fixtureReserve[0x480000] = {};
static LONG __stdcall oldPve(void* self, uint32_t courage, PveData* output) {
    assert(self == &room);
    ++pveCalls;
    lastCourage = courage;
    if (getterFailure) return E_FAIL;
    *output = {level(courage), 3333, 6, 0.9f, 4444, 7};
    return S_OK;
}
static LONG __stdcall resolve(void* self, const void* guid, void** output) {
    assert(self == &root && guid == reinterpret_cast<void*>(0x79a908));
    *output = &room;
    return S_OK;
}
// The entry trampoline jumps here after executing its verified MOV. This
// fastcall stand-in has the native thiscall stack shape (ECX + one argument).
static float __fastcall oldPercentage(void* self, void*, uint32_t courage) {
    assert(self == &room && courage < legacyMaximum);
    ++percentageCalls;
    return 12.5f;
}
static void jump(unsigned char* from, const void* target) {
    from[0] = 0xe9;
    const int32_t displacement = static_cast<int32_t>(
        reinterpret_cast<uintptr_t>(target) - reinterpret_cast<uintptr_t>(from) - 5);
    memcpy(from + 1, &displacement, 4);
}
static void prepareFixture() {
    assert(reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)) == 0x400000);
    fixtureReserve[sizeof(fixtureReserve) - 1] = 1;
    for (uintptr_t address : {0x540000U, 0x5a0000U, 0x600000U, 0x790000U, 0x7f0000U}) {
        MEMORY_BASIC_INFORMATION memory = {};
        assert(VirtualQuery(reinterpret_cast<void*>(address), &memory, sizeof(memory)));
        assert(memory.State == MEM_COMMIT && memory.AllocationBase == GetModuleHandleW(nullptr));
        DWORD protection = 0;
        assert(VirtualProtect(reinterpret_cast<void*>(address), 0x10000,
            PAGE_EXECUTE_READWRITE, &protection));
    }
    const unsigned char wrapper[] = {0x55,0x8b,0xec,0x83,0xec,0x5c};
    const unsigned char getter[] = {0xff,0x92,0x10,0x03,0x00,0x00};
    const unsigned char actor[] = {0xff,0x91,0x10,0x03,0x00,0x00};
    const unsigned char copy[] = {0xb9,0x06,0x00,0x00,0x00,0x8d,0x75,0xe8};
    const unsigned char guid[] = {0x17,0xf7,0x73,0x60,0xb7,0x85,0x9b,0x42,
                                  0x8f,0x5a,0x91,0xa5,0xa5,0x46,0x01,0x8e};
    const unsigned char entry[] = {0xb8,0x98,0xcd,0x65,0x00};
    memcpy(reinterpret_cast<void*>(0x54cd50), wrapper, sizeof(wrapper));
    memcpy(reinterpret_cast<void*>(0x54cdb4), getter, sizeof(getter));
    memcpy(reinterpret_cast<void*>(0x5a85e2), actor, sizeof(actor));
    memcpy(reinterpret_cast<void*>(0x54cdce), copy, sizeof(copy));
    memcpy(reinterpret_cast<void*>(0x79a908), guid, sizeof(guid));
    memcpy(reinterpret_cast<void*>(0x602f9b), entry, sizeof(entry));
    jump(reinterpret_cast<unsigned char*>(0x602fa0), reinterpret_cast<void*>(&oldPercentage));
    *reinterpret_cast<void**>(0x7faf04) = &root;
    rootTable[5] = reinterpret_cast<void*>(&resolve);
    roomTable[0x310 / 4] = reinterpret_cast<void*>(&oldPve);
}
int main() {
    static_assert(sizeof(void*) == 4, "must exercise the client's x86 ABI");
    prepareFixture();
    // Signature mismatch and partial installation must not leave a hook.
    *reinterpret_cast<unsigned char*>(0x5a85e2) = 0x90;
    assert(!install() && !installed && *reinterpret_cast<unsigned char*>(0x602f9b) == 0xb8);
    *reinterpret_cast<unsigned char*>(0x5a85e2) = 0xff;
    failWrite = roomTable + 0x310 / 4;
    assert(!install() && !installed && *reinterpret_cast<unsigned char*>(0x602f9b) == 0xb8);
    assert(roomTable[0x310 / 4] == reinterpret_cast<void*>(&oldPve));
    failWrite = nullptr;
    assert(install() && installed && install());
    const auto pve = reinterpret_cast<PveReader>(roomTable[0x310 / 4]);
    const auto percent = reinterpret_cast<PercentageReader>(0x602f9b);
    const uint32_t powers[] = {3500,3500,3500,3500,3500,3500,3500,3500,3500,3500};
    const uint32_t bombs[] = {7,8,8,8,8,8,8,8,8,9};
    const float recovery[] = {.7f,.7f,.7f,.6f,.6f,.6f,.6f,.6f,.6f,.5f};
    const uint32_t hp[] = {4600,4700,4800,4900,5200,5300,5400,5500,5600,6000};
    for (unsigned current = 0; current <= 40; ++current) {
        PveData data = {};
        assert(pve(&room, points[current], &data) == S_OK && data.level == current);
        assert(lastCourage == (current > 30 ? legacyMaximum : points[current]));
        if (current > 30) {
            const unsigned i = current - 31;
            assert(data.bombPower == powers[i] && data.bombCount == bombs[i]);
            assert(data.bombResumeSpeed == recovery[i] && data.hp == hp[i]);
            assert(data.speed == 7U);
        } else assert(data.bombPower == 3333 && data.hp == 4444);
        if (current > 0) assert(level(points[current] - 1) == current - 1);
        if (current >= 30 && current < 40) {
            assert(percent(&room, points[current]) == 0.0f);
            assert(std::fabs(percent(&room, points[current] + levelStep / 2) - 50.0f) < .001f);
        }
    }
    assert(percent(&room, 60000) == 12.5f && percentageCalls == 1);
    assert(percent(&room, maximumProjection) == 100.0f);
    PveData failed = {11,22,33,.4f,55,66};
    getterFailure = true;
    assert(pve(&room, maximumProjection, &failed) == E_FAIL && failed.level == 11 && failed.hp == 55);
    assert(pveCalls == 42);
    std::puts("PASS: x86 courage vtable, percentage trampoline, rollback, original levels and XML attributes 31..40");
}
