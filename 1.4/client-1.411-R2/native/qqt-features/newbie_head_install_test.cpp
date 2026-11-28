// Test-only link: MinGW -Wl,--image-base,0x30000000,--disable-dynamicbase;
// keep this disposable process image away from the reviewed native VAs.
#include "newbie_head_name_probe.h"
#include <cassert>
#include <cstdio>

int main() {
    namespace P = QqtNewbieHeadNameProbe;
    // Disposable test process only. Allocate the two production VAs ourselves;
    // VirtualAlloc refuses an occupied range, never overwrites another module.
    void* sites = VirtualAlloc(reinterpret_cast<void*>(0x5d0000), 0x10000,
                               MEM_RESERVE | MEM_COMMIT, PAGE_EXECUTE_READWRITE);
    if (sites != reinterpret_cast<void*>(0x5d0000)) {
        std::puts("FAIL: dedicated test address range unavailable");
        return 2;
    }
    auto* green = reinterpret_cast<unsigned char*>(0x5d30e2);
    auto* yellow = reinterpret_cast<unsigned char*>(0x5d30f8);
    const unsigned char greenPush[5] = {0x68, 0, 0xff, 0, 0xff};
    const unsigned char yellowPush[5] = {0x68, 0, 0xff, 0xff, 0xff};
    std::memcpy(green, greenPush, 5);
    std::memcpy(yellow, yellowPush, 5);
    assert(!P::colorPatchInstalled && !P::ColorPatchIsInstalled());
    assert(P::InstallColorPatch()); // exercises the actual top-level installer
    assert(P::colorPatchInstalled && P::ColorPatchIsInstalled());
    assert(P::InstallColorPatch()); // idempotence checks both live jumps
    yellow[0] = 0xcc;
    assert(!P::ColorPatchIsInstalled());
    assert(!P::InstallColorPatch()); // a true bool cannot hide modified bytes
    assert(P::RestoreCodeBytes(green, greenPush));
    assert(P::RestoreCodeBytes(yellow, yellowPush));
    assert(VirtualFree(P::colorPage, 0, MEM_RELEASE));
    P::colorPage = P::colorGreenStub = P::colorYellowStub = nullptr;
    P::colorPatchInstalled = false;
    assert(VirtualFree(sites, 0, MEM_RELEASE));
    std::puts("PASS actual top-level colour installer, verified live jumps and corruption refusal");
    return 0;
}
