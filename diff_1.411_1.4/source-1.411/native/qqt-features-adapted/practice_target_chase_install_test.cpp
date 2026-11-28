// Read-only verification of the two new real-chase patch sites against the
// reviewed client image. The file is copied into memory, never executed and
// never written back; the fixture only proves that the planned writes match
// this exact binary and commit atomically.
#define WIN32_LEAN_AND_MEAN
#define QQT_PRACTICE_LATENCY_INSTALL_TEST
#include "practice_latency_install.h"
#include <cassert>
#include <cstdio>
#include <cstring>
#include <vector>

using namespace qqt_practice_latency;
static constexpr uintptr_t kGoalStub = 0x30000d00;
static constexpr uintptr_t kValidStub = 0x30000e00;

static constexpr Targets kTargets{0x30000100, 0x30000200, 0x30000300, 0x30000400,
    0x30000500, 0x30000600, 0x30000700, 0x30000800, 0x30000900, 0x30000a00,
    0x30000b00, 0x30000c00};

struct Fixture {
    Image image{};
    std::vector<unsigned char> before;
    explicit Fixture(const wchar_t* path) {
        HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, nullptr,
                                  OPEN_EXISTING, 0, nullptr);
        assert(file != INVALID_HANDLE_VALUE);
        const DWORD size = GetFileSize(file, nullptr);
        assert(size > 0x470000 && size < 0x2000000);
        image = {static_cast<unsigned char*>(VirtualAlloc(nullptr, size,
            MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE)), size};
        assert(image.base);
        DWORD read = 0;
        assert(ReadFile(file, image.base, size, &read, nullptr) && read == size);
        CloseHandle(file);
        before.assign(image.base, image.base + size);
        protect(PAGE_READONLY);
    }
    void protect(DWORD protection) {
        DWORD unused = 0;
        assert(VirtualProtect(image.base, image.size, protection, &unused));
    }
    void reset() {
        protect(PAGE_READWRITE);
        std::memcpy(image.base, before.data(), image.size);
        protect(PAGE_READONLY);
    }
    void unchanged() const {
        assert(!std::memcmp(image.base, before.data(), image.size));
    }
    ~Fixture() { VirtualFree(image.base, 0, MEM_RELEASE); }
};

static void planChaseSites(Transaction& tx) {
    assert(tx.branch(0x5bb4b3, 0x5f0c8a, kGoalStub));
    assert(tx.branch(0x5bb365, 0x5bb7f6, kValidStub));
}

static uint32_t callTarget(const Image& image, uintptr_t site) {
    const auto* code = image.at(site, 5);
    assert(code && code[0] == 0xe8);
    int32_t delta = 0;
    std::memcpy(&delta, code + 1, 4);
    return static_cast<uint32_t>(site + 5 + static_cast<uint32_t>(delta));
}

int wmain(int argc, wchar_t** argv) {
    if (argc != 2) { std::puts("usage: practice_target_chase_install_test <reviewed Client.exe>"); return 2; }
    Fixture fixture(argv[1]);
    // 1. Both reviewed sites are the expected 5-byte E8 calls to the native
    //    prepare and goal-validity functions.
    assert(fixture.image.branch(0x5bb4b3, 0x5f0c8a, 0xe8));
    assert(fixture.image.branch(0x5bb365, 0x5bb7f6, 0xe8));
    // ... and the 0x7A1FC8 slot still holds the native SetTargetCell.
    uint32_t setTarget = 0;
    std::memcpy(&setTarget, fixture.image.at(0x7a1fc8, 4), 4);
    assert(setTarget == 0x5b1650);

    // 2. Planning our two sites on top of the reviewed latency plan succeeds
    //    and leaves the image untouched.
    size_t changes = 0;
    {
        Transaction tx(fixture.image);
        SendSites sends;
        assert(plan(fixture.image, kTargets, tx, sends));
        const size_t base = tx.size();
        planChaseSites(tx);
        assert(tx.size() == base + 2);
        changes = tx.size();
    }
    fixture.unchanged();

    // 3. Committing writes exactly the planned deltas; both chase sites now
    //    point at the replacement stubs.
    {
        Transaction tx(fixture.image);
        SendSites sends;
        assert(plan(fixture.image, kTargets, tx, sends));
        planChaseSites(tx);
        assert(tx.commit());
    }
    assert(callTarget(fixture.image, 0x5bb4b3) == kGoalStub);
    assert(callTarget(fixture.image, 0x5bb365) == kValidStub);
    fixture.reset();
    fixture.unchanged();

    // 4. A wrong expected target is rejected before any write.
    {
        Transaction tx(fixture.image);
        assert(!tx.branch(0x5bb4b3, 0x5f0c8b, kGoalStub));
        assert(!tx.commit());
    }
    fixture.unchanged();
    {
        Transaction tx(fixture.image);
        assert(!tx.branch(0x5bb365, 0x5bb7f7, kValidStub));
        assert(!tx.commit());
    }
    fixture.unchanged();

    // 5. Every partial-write failure restores all earlier writes, including
    //    the two chase sites at the end of the plan.
    for (size_t fail = 0; fail < changes; ++fail) {
        Transaction tx(fixture.image);
        SendSites sends;
        assert(plan(fixture.image, kTargets, tx, sends));
        planChaseSites(tx);
        assert(!tx.commit(static_cast<int>(fail)));
        fixture.unchanged();
    }

    // 6. A second install over the committed image is refused: the reviewed
    //    plan itself re-verifies the original bytes, so the whole transaction
    //    (including the two chase sites) can never be applied twice.
    {
        Transaction tx(fixture.image);
        SendSites sends;
        assert(plan(fixture.image, kTargets, tx, sends));
        planChaseSites(tx);
        assert(tx.commit());
        Transaction again(fixture.image);
        SendSites sends2;
        assert(!plan(fixture.image, kTargets, again, sends2));
        Transaction chaseAgain(fixture.image);
        assert(!chaseAgain.branch(0x5bb4b3, 0x5f0c8a, kGoalStub));
        assert(!chaseAgain.branch(0x5bb365, 0x5bb7f6, kValidStub));
    }
    fixture.reset();
    fixture.unchanged();

    std::printf("PASS chase patch sites: 0x5BB4B3->0x5F0C8A and 0x5BB365->0x5BB7F6 "
                "verified on the reviewed image, %u planned writes commit "
                "atomically, wrong targets rejected, all partial failures "
                "restored, double install refused\n",
                static_cast<unsigned>(changes));
    return 0;
}
