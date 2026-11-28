#define WIN32_LEAN_AND_MEAN
#define QQT_PRACTICE_LATENCY_INSTALL_TEST
#include "practice_latency_install.h"
#include <cassert>
#include <cstdio>
#include <vector>

using namespace qqt_practice_latency;
static constexpr Targets targets{0x30000100,0x30000200,0x30000300,0x30000400,0x30000500,
    0x30000600,0x30000700,0x30000800,0x30000900,0x30000a00,0x30000b00,0x30000c00};
struct Fixture {
    Image image{};
    std::vector<unsigned char> before;
    explicit Fixture(const wchar_t* path) {
        HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING, 0, nullptr);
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
        readonly();
    }
    void readonly() const {
        for (size_t at = 0; at < image.size;) {
            MEMORY_BASIC_INFORMATION info{};
            assert(VirtualQuery(image.base + at, &info, sizeof(info)) == sizeof(info));
            assert(info.Protect == PAGE_READONLY);
            const size_t next = static_cast<unsigned char*>(info.BaseAddress) +
                info.RegionSize - image.base;
            assert(next > at);
            at = next;
        }
    }
    void byte(uintptr_t va, unsigned char value) {
        protect(PAGE_READWRITE);
        *image.at(va, 1) = value;
        protect(PAGE_READONLY);
    }
    ~Fixture() { VirtualFree(image.base, 0, MEM_RELEASE); }
};

static void testFile(const wchar_t* path) {
    Fixture fixture(path);
    SendSites expected;
    assert(sendSites(fixture.image, expected));
    size_t changes = 0, pages = 0;
    {
        Transaction tx(fixture.image); SendSites sends;
        assert(plan(fixture.image, targets, tx, sends));
        assert(sends.layout == expected.layout);
        changes = tx.size();
        assert(changes == (expected.layout == BubbleLayout::Native ? 90u : 94u));
        fixture.unchanged();
    }
    // Every individual write failure must restore all earlier writes and
    // page protections, including the very last query hook in the group.
    for (int fail = 0; fail < static_cast<int>(changes); ++fail) {
        Transaction tx(fixture.image); SendSites sends;
        assert(plan(fixture.image, targets, tx, sends));
        assert(!tx.commit(fail));
        pages = tx.protectedPagesForTest();
        fixture.unchanged();
    }
    // Exercise every real page-acquisition boundary, with no byte writes.
    assert(pages > 0 && pages <= 128);
    for (int page = 0; page < static_cast<int>(pages); ++page) {
        Transaction tx(fixture.image); SendSites sends;
        assert(plan(fixture.image, targets, tx, sends));
        assert(!tx.commit(-1, page));
        fixture.unchanged();
    }
    // A foreign hook late in the plan never causes an earlier partial patch.
    fixture.byte(0x60f6eb, 0xcc);
    {
        Transaction tx(fixture.image); SendSites sends;
        assert(!plan(fixture.image, targets, tx, sends));
        assert(!tx.commit());
    }
    fixture.byte(0x60f6eb, fixture.before[0x60f6eb-imageBase]);
    fixture.unchanged();
    // Mid-plan interference is detected again at commit, without overwriting it.
    {
        Transaction tx(fixture.image); SendSites sends;
        assert(plan(fixture.image, targets, tx, sends));
        fixture.byte(0x5b09b4, 0xcc);
        assert(!tx.commit());
        assert(*fixture.image.at(0x5b09b4, 1) == 0xcc);
    }
    fixture.byte(0x5b09b4, fixture.before[0x5b09b4-imageBase]);
    fixture.unchanged();
    if (expected.layout != BubbleLayout::Native) {
        const auto original = *fixture.image.at(0x622910, 1);
        fixture.byte(0x622910, original ^ 0x80);
        Transaction tx(fixture.image); SendSites sends;
        assert(!plan(fixture.image, targets, tx, sends));
        fixture.byte(0x622910, original);
        fixture.unchanged();
        // A mismatched keyboard entry must not silently disable the timer or
        // jump into an old, empty cave while enabling the rest of the group.
        const auto keyboard = *fixture.image.at(0x610d89, 1);
        fixture.byte(0x610d89, keyboard ^ 0x80);
        Transaction mismatched(fixture.image); SendSites invalid;
        assert(!plan(fixture.image, targets, mismatched, invalid));
        fixture.byte(0x610d89, keyboard);
        fixture.unchanged();
        // Partial old/new scene guards and corruption outside the entry sites
        // must remain rejected. Exercise the actual CNG hash and transaction,
        // including each of the three new placement helpers and FA4 count gate.
        const uintptr_t caveChecks[] = {0x622b76, 0x622c00, 0x622c30, 0x622c60, 0x6230ff};
        for (uintptr_t va : caveChecks) {
            const auto saved = *fixture.image.at(va, 1);
            fixture.byte(va, saved ^ 0x80);
            Transaction corrupt(fixture.image); SendSites unknown;
            assert(!plan(fixture.image, targets, corrupt, unknown));
            assert(!corrupt.commit());
            assert(*fixture.image.at(va, 1) == (saved ^ 0x80));
            fixture.byte(va, saved);
            fixture.unchanged();
        }
    }
    {
        Transaction tx(fixture.image); SendSites sends;
        assert(plan(fixture.image, targets, tx, sends));
        assert(tx.commit());
        fixture.readonly();
        assert(fixture.image.branch(sends.ordinary, targets.ordinary, sends.ordinaryOpcode));
        assert(fixture.image.branch(sends.alternate, targets.alternate, sends.alternateOpcode));
        uint32_t target = 0;
        std::memcpy(&target, fixture.image.at(0x7a41f8, 4), 4);
        assert(target == targets.explosion);
        if (sends.layout != BubbleLayout::Native) {
            assert(fixture.image.branch(0x608519, targets.retiredPlacementExists, 0xe8));
            assert(fixture.image.branch(0x6229fb, targets.ordinaryFallback, 0xe8));
            assert(*fixture.image.at(0x622a0a, 1) == 0x89);
            assert(fixture.image.branch(0x5cdd87, 0x622a25, 0xe8));
            assert(fixture.image.branch(0x606f28, 0x622afb, 0xe9));
        }
        if (sends.layout == BubbleLayout::Current32Slot || sends.layout == BubbleLayout::Keyboard32Slot ||
            sends.layout == BubbleLayout::SceneGuardKeyboard32Slot)
            assert(fixture.image.branch(0x5b0a7e, 0x622d00, 0xe8));
        // Trap merge/local-only, self-harm and real multiplayer turn/tick sites.
        const uintptr_t preserved[] = {0x5f974d,0x601cf7,0x601d33,0x602043,0x5fed61,
            0x606e6a,0x6001a8,0x5d0a54,0x5abfb7};
        for (uintptr_t va : preserved)
            assert(!std::memcmp(fixture.image.at(va, 12), fixture.before.data()+va-imageBase, 12));
        assert(!std::memcmp(fixture.image.at(0x610d89, 9), fixture.before.data()+0x610d89-imageBase, 9));
        assert(!std::memcmp(fixture.image.at(0x622e00, 0x300), fixture.before.data()+0x622e00-imageBase, 0x300));
    }
    std::printf("layout=%d: %zu hooks, %zu write rollbacks, %zu protection failures, "
        "foreign/raced/cave rejection, read-only restoration, preserved gameplay hooks PASS\n",
        static_cast<int>(expected.layout), changes, changes, pages);
}

int wmain(int argc, wchar_t** argv) {
    static_assert(sizeof(void*) == 4, "x86 client ABI only");
    if (argc < 2) return 2;
    for (int i = 1; i < argc; ++i) testFile(argv[i]);
}
