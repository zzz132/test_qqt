#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST 1
#include "adventure_flame_late_damage.h"
#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <string>
#include <vector>

using namespace QqtAdventureFlameLate;
static_assert(sizeof(void*) == 4, "run the actual x86 thiscall/stack ABI");
static unsigned assertions = 0, cases = 0;
static void Need(bool value, const char* message) {
    ++assertions;
    if (!value) { std::fprintf(stderr, "FAIL %s\n", message); std::exit(2); }
}
static void Done(const char* name) { ++cases; std::printf("PASS %s\n", name); }

static constexpr uint32_t BaseTick = 10000;
struct Game {
    std::uint32_t mode = 12;
    void* local = nullptr;
    void* rule = nullptr;
    unsigned char bytes[0x4f00]{};
};
struct Actor {
    unsigned char bytes[0x500]{};
};
struct Flame {
    unsigned char bytes[0x40]{};
    explicit Flame(std::uint32_t raw = 0, std::int32_t life = 620) {
        const std::uintptr_t table = FlameVtable;
        std::memcpy(bytes + 0, &table, 4);
        std::memcpy(bytes + FlameLife, &life, 4);
        std::memcpy(bytes + FlameRaw, &raw, 4);
    }
};
static void SetTick(Game& game, std::uint32_t tick) {
    std::memcpy(game.bytes + SceneTick, &tick, 4);
}
static void SetActor(Actor& actor, std::uint16_t id, void* world,
                     std::uint32_t avatar = 0, void* scene = nullptr) {
    std::memcpy(actor.bytes + 0x328, &id, 2);
    std::memcpy(actor.bytes + 0x3fc, &world, 4);
    std::memcpy(actor.bytes + 0x404, &avatar, 4);
    if (scene) std::memcpy(actor.bytes + 0x3ec, &scene, 4);
}

static uint64_t g_generation = 1;
static bool g_scene = true;
static Game* g_game = nullptr;
static bool Scene(void* game) { return g_scene && game == g_game->bytes; }
static uint64_t Generation() { return g_generation; }

static void CheckWindowAndCutoff() {
    struct Case { unsigned delay, life; };
    // The existing formula already covers 500..550 without a high-delay cap.
    const Case cases[] = {{0, 520}, {1, 520}, {49, 520}, {50, 530}, {55, 531},
        {200, 560}, {499, 619}, {500, 620}, {520, 624}, {549, 629}, {550, 630},
        {2000, 920}};
    for (const auto& item : cases) {
        unsigned life = 0;
        Need(PseudoLife(item.delay, life) && life == item.life,
             "pseudo window = 520 + floor(delay/5) over the full range");
    }
    unsigned ignored = 0;
    Need(!PseudoLife(2001, ignored), "latency above 2000 is not a pseudo window");
    Need(!PlayerExcluded(0) && !PlayerExcluded(200) && !PlayerExcluded(499),
         "ages below 500 still damage players");
    Need(PlayerExcluded(500) && PlayerExcluded(520) && PlayerExcluded(550),
         "ages 500/520/550 are late for players");
    Done("window 500->620/520->624/550->630 and player cutoff499/500");
}

static void CheckPlayerIdentity() {
    Game game{};
    void* world = game.bytes + WorldOffset;
    Actor player{}, transformed{}, monster{}, wrongWorld{}, id0{}, id9{};
    SetActor(player, 1, world);
    SetActor(transformed, 1, world, 0x12345678); // +0x404 is only the avatar
    SetActor(monster, 30300, world, 0x12345678);
    SetActor(wrongWorld, 1, game.bytes + 0x2000);
    SetActor(id0, 0, world);
    SetActor(id9, 9, world);
    Need(DefaultPlayer(&player, game.bytes), "id1 in this world is a player");
    Need(DefaultPlayer(&transformed, game.bytes), "transformed player stays a player");
    Need(!DefaultPlayer(&monster, game.bytes), "monster id30300 is not a player");
    Need(!DefaultPlayer(&wrongWorld, game.bytes), "player id from another world is rejected");
    Need(!DefaultPlayer(&id0, game.bytes) && !DefaultPlayer(&id9, game.bytes),
         "ids outside 1..8 are rejected");
    // The optional features.cpp query is authoritative when bound.
    static bool queryResult = false;
    BindPlayer([](void*, void*) { return queryResult; });
    queryResult = true;
    Need(IsPlayer(&monster, game.bytes), "bound room-scene query is used");
    queryResult = false;
    Need(!IsPlayer(&player, game.bytes), "bound query can reject");
    BindPlayer(nullptr);
    Done("player ids 1..8 + world membership; transformed +0x404 included");
}

static void CheckRecords() {
    Reset();
    Game game{};
    g_game = &game;
    BindScene(&Scene);
    BindGeneration(&Generation);
    g_generation = 7;
    SetTick(game, BaseTick);
    Flame oldFlame(100, 620), freshFlame(50, 620), unrecorded(70, 620);
    Record(&oldFlame, game.bytes, BaseTick, 620);
    Record(&freshFlame, game.bytes, BaseTick + 500, 620);
    Need(Count() == 2, "two records");
    Need(Find(&oldFlame) && Find(&oldFlame)->initialLife == 620, "record keeps raw start data");
    Record(&oldFlame, game.bytes, BaseTick + 10, 620);
    Need(Count() == 2 && Find(&oldFlame)->startTick == BaseTick + 10,
         "same address/pointer overwrite does not grow the table");

    auto sum = [&](const Flame* const* list, unsigned count) {
        uint32_t total = 0;
        for (unsigned i = 0; i < count; ++i)
            total += Read<uint32_t>(list[i]->bytes, FlameRaw);
        return total;
    };
    auto run = [&](uint32_t now, void* victim, const Flame* const* list, unsigned count,
                   uint32_t expect, bool expectChange) {
        SetTick(game, now);
        bool changed = false;
        const uint32_t got = FilteredDamage(game.bytes, victim, reinterpret_cast<const void* const*>(list),
            reinterpret_cast<const void* const*>(list) + count, sum(list, count), changed);
        Need(got == expect && changed == expectChange, "filtered sum/flag");
    };
    Actor player{}, monster{};
    void* world = game.bytes + WorldOffset;
    SetActor(player, 2, world, 0x22222222); // transformed local player
    SetActor(monster, 30300, world, 0x33333333);
    // old age 499 with a fresh 99ms flame: both still hit the player.
    SetTick(game, BaseTick + 10);
    Record(&oldFlame, game.bytes, BaseTick + 10, 620);
    const Flame* both[] = {&oldFlame, &freshFlame};
    run(BaseTick + 509, &player, both, 2, 150, false);   // old age 499
    run(BaseTick + 510, &player, both, 2, 50, true);     // old age 500
    run(BaseTick + 530, &player, both, 2, 50, true);     // old age 520
    run(BaseTick + 560, &player, both, 2, 50, true);     // old age 550
    run(BaseTick + 510, &monster, both, 2, 150, false);  // monsters keep old damage
    const Flame* oldOnly[] = {&oldFlame};
    run(BaseTick + 510, &player, oldOnly, 1, 0, true);   // all late -> native skips 0x10F4
    run(BaseTick + 509, &player, oldOnly, 1, 100, false); // 499 still hits
    const Flame* mixed[] = {&oldFlame, &freshFlame, &unrecorded};
    run(BaseTick + 510, &player, mixed, 3, 120, true);   // unrecorded flame never filtered

    g_scene = false;
    run(BaseTick + 510, &player, both, 2, 150, false);
    g_scene = true;
    g_generation = 8;
    run(BaseTick + 510, &player, both, 2, 150, false);   // previous generation is stale
    Need(Count() == 0, "stale generation records are dropped");
    BindScene(&Scene);
    g_generation = 7;
    Done("age499/500/520/550, player/monster, unrecorded, scene/gen gates");
}

static void CheckWrapAndReuse() {
    Reset();
    Game game{};
    g_game = &game;
    BindScene(&Scene);
    BindGeneration(&Generation);
    g_generation = 1;
    Flame flame(80, 620);
    Record(&flame, game.bytes, 0xffffff00u, 620);
    SetTick(game, 0x00000100u);
    Actor player{};
    SetActor(player, 1, game.bytes + WorldOffset);
    const Flame* list[] = {&flame};
    bool changed = false;
    const uint32_t sum = Read<uint32_t>(flame.bytes, FlameRaw);
    const uint32_t got = FilteredDamage(game.bytes, &player,
        reinterpret_cast<const void* const*>(list), reinterpret_cast<const void* const*>(list) + 1,
        sum, changed);
    Need(changed && got == 0, "uint32 scene-tick wrap keeps age = 0x200");
    Record(&flame, game.bytes, 0x000000f0u, 620);
    changed = false;
    const uint32_t got2 = FilteredDamage(game.bytes, &player,
        reinterpret_cast<const void* const*>(list), reinterpret_cast<const void* const*>(list) + 1,
        sum, changed);
    Need(!changed && got2 == 80, "same pointer restart overwrites the old tick");
    Need(Count() == 1, "restart does not duplicate");
    Reset();
    Need(Count() == 0, "reset clears all records");
    Done("clock wrap, same-pointer reuse, reset");
}

static void CheckTableBound() {
    Reset();
    Game game{};
    g_game = &game;
    BindScene(&Scene);
    BindGeneration(&Generation);
    g_generation = 1;
    static Flame flames[MaxRecords + 17];
    for (unsigned i = 0; i < MaxRecords + 17; ++i) {
        SetTick(game, i + 1);
        Record(&flames[i], game.bytes, i + 1, 620);
        Need(Count() <= MaxRecords, "record table never exceeds its fixed capacity");
    }
    Need(Count() == MaxRecords && recordEvictions == 17, "oldest records are evicted");
    Need(!Find(&flames[0]) && Find(&flames[MaxRecords]), "newest records remain addressable");
    Reset();
    Done("bounded table: capacity1024, eviction17, no unbounded growth");
}

static void CheckInvalidInputs() {
    Reset();
    Game game{};
    g_game = &game;
    BindScene(&Scene);
    BindGeneration(&Generation);
    SetTick(game, 100);
    Actor player{};
    void* world = game.bytes + WorldOffset;
    SetActor(player, 1, world);
    Flame listed(10, 620);
    Record(&listed, game.bytes, 0, 620);
    const Flame* list[] = {&listed};
    bool changed = true;
    uint32_t got = FilteredDamage(game.bytes, &player, nullptr, nullptr, 123, changed);
    Need(!changed && got == 123, "null/empty vector is unchanged");
    SetTick(game, 600);
    changed = true;
    got = FilteredDamage(game.bytes, &player, reinterpret_cast<const void* const*>(list),
                         reinterpret_cast<const void* const*>(list) + 1, 123, changed);
    Need(changed && got == 0, "late listed flame excluded");
    changed = true;
    const Flame* bad[] = {nullptr};
    got = FilteredDamage(game.bytes, &player, reinterpret_cast<const void* const*>(bad),
                         reinterpret_cast<const void* const*>(bad) + 1, 123, changed);
    Need(!changed && got == 123, "unreadable vector entry fails open");
    changed = true;
    const Flame* oversized[MaxCellFlames + 1]{};
    got = FilteredDamage(game.bytes, &player, reinterpret_cast<const void* const*>(oversized),
                         reinterpret_cast<const void* const*>(oversized) + MaxCellFlames + 1,
                         123, changed);
    Need(!changed && got == 123, "oversized vector fails open");
    Reset();
    Done("null/oversized/unreadable vectors fail open");
}

// --- real Client.exe signature and transaction -------------------------------
static std::vector<unsigned char> disk;
static unsigned char* image = nullptr;
static std::size_t imageSize = 0;
static std::vector<std::pair<unsigned char*, std::size_t>> mapped;
static void Load(const wchar_t* path) {
    std::ifstream in{std::filesystem::path(path), std::ios::binary};
    Need(in.good(), "open explicit baseline PE");
    unsigned char header[4096]{}; in.read(reinterpret_cast<char*>(header), sizeof(header));
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(header);
    Need(dos->e_magic == IMAGE_DOS_SIGNATURE, "baseline MZ");
    Need(dos->e_lfanew > 0 && std::size_t(dos->e_lfanew) + sizeof(IMAGE_NT_HEADERS32) < sizeof(header),
        "NT header bounds");
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(header + dos->e_lfanew);
    Need(nt->Signature == IMAGE_NT_SIGNATURE && nt->OptionalHeader.ImageBase == 0x400000 &&
        nt->OptionalHeader.Magic == IMAGE_NT_OPTIONAL_HDR32_MAGIC, "baseline x86 image");
    imageSize = nt->OptionalHeader.SizeOfImage;
    image = static_cast<unsigned char*>(VirtualAlloc(nullptr, imageSize,
        MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
    Need(image != nullptr, "own process allocates a relocated PE fixture");
    mapped.emplace_back(image, imageSize);
    in.clear(); in.seekg(0); disk.assign(std::istreambuf_iterator<char>(in), std::istreambuf_iterator<char>());
    dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(disk.data());
    nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(disk.data() + dos->e_lfanew);
    const auto* sections = IMAGE_FIRST_SECTION(nt);
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i) {
        const auto& s = sections[i];
        Need(std::size_t(s.PointerToRawData) + s.SizeOfRawData <= disk.size() &&
            std::size_t(s.VirtualAddress) + s.SizeOfRawData <= imageSize, "section bounds");
        const auto start = reinterpret_cast<std::uintptr_t>(image + s.VirtualAddress);
        const auto end = start + s.SizeOfRawData;
        for (const auto& range : mapped) {
            const auto left = (std::max)(std::uintptr_t(start), std::uintptr_t(reinterpret_cast<std::uintptr_t>(range.first)));
            const auto right = (std::min)(std::uintptr_t(end), std::uintptr_t(reinterpret_cast<std::uintptr_t>(range.first) + range.second));
            if (left < right) std::memcpy(reinterpret_cast<void*>(left),
                disk.data() + s.PointerToRawData + left - start, right - left);
        }
    }
}

static void CheckSignature() {
    const qqt_practice_latency::Image view{image, imageSize};
    Need(Layout(view), "real 0x607B5F site and 0x10F4 tail are pinned");
    for (unsigned i = 0; i < sizeof(ExpectedHook); ++i) {
        auto* at = view.at(HookVa + i, 1); *at ^= 1;
        Need(!Layout(view), "every hook byte is part of the signature"); *at ^= 1;
    }
    for (std::uintptr_t site : {0x607b45u, 0x607b52u, 0x607b64u, 0x607b9au, 0x607b9cu}) {
        auto* at = view.at(site, 1); *at ^= 1;
        Need(!Layout(view), "surrounding damage instructions are pinned"); *at ^= 1;
    }
    // The neighbouring difficulty/attribution sites must remain exactly as
    // reviewed: our transaction touches only the five 0x607B5F bytes.
    Need(view.branch(0x607ba8, 0x5aa8e8, 0xe8), "difficulty HP getter remains untouched");
    Need(!std::memcmp(view.at(0x607bec, 5), "\x0f\xbf\xc0\x03\xc7", 5),
         "attribution HP replay instructions remain untouched");
    Need(view.branch(0x607c05, 0x5a1de1, 0xe8) && view.branch(0x607c25, 0x87960b, 0xe8),
         "0x10F4 builder/sender remain untouched");
    auto* site = view.at(HookVa, 5);
    unsigned char original[5]{}; std::memcpy(original, site, 5);
    unsigned char before[0x1a]{}; std::memcpy(before, view.at(0x607b45, sizeof(before)), sizeof(before));
    {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view, transaction) && transaction.size() == 1, "single five-byte write is preflighted");
        Need(!transaction.commit(0), "injected write failure rejects transaction");
        Need(!std::memcmp(site, original, 5), "failed transaction leaves the site");
    }
    {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view, transaction) && !transaction.commit(-1, 0), "protection failure leaves the site");
        Need(!std::memcmp(site, original, 5), "protection failure wrote nothing");
    }
    {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view, transaction) && transaction.commit(), "production transaction commits");
        Need(site[0] == 0xe9, "site is a near jump");
        std::int32_t delta = 0; std::memcpy(&delta, site + 1, 4);
        Need(static_cast<std::uintptr_t>(HookVa + 5 + delta) ==
             reinterpret_cast<std::uintptr_t>(&qqtFlameLateDamageHook), "jump reaches the thunk");
        Need(!std::memcmp(view.at(0x607b45, sizeof(before)), before, sizeof(before)),
             "bytes before the hook are unchanged");
        Need(view.branch(0x607ba8, 0x5aa8e8, 0xe8), "difficulty site still untouched after commit");
        std::memcpy(site, original, 5);
        Need(Layout(view), "original site restores the signature");
    }
    Done("real site signature, one-site transaction, rollback, neighbouring hooks intact");
}

// --- execute the copied retail sum loop + production thunk ------------------
extern "C" {
[[maybe_unused]] void *g_frame, *g_victim, *g_block;
[[maybe_unused]] std::uint32_t g_sum;
}
static std::uint32_t g_edx, g_flags, g_continuation;
extern "C" std::uint32_t g_ebxOut = 0;
extern "C" __attribute__((naked)) void RunCopiedBlock();
extern "C" __attribute__((naked)) void RunCopiedBlock() {
    __asm__ volatile(
        "pushal\n\t"
        "movl $0x12345678, %ebx\n\t"
        "pushl $1f\n\t"
        "movl g_frame, %ebp\n\t"
        "movl g_victim, %esi\n\t"
        "movl g_sum, %edx\n\t"
        "movl g_block, %eax\n\t"
        "jmp *%eax\n\t"
        "1:\n\t"
        "movl %ebx, g_ebxOut\n\t"
        "popal\n\t"
        "ret\n\t");
}
static void WriteAbs32(unsigned char* at, const void* value) {
    const auto bits = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(value));
    std::memcpy(at, &bits, 4);
}
static void WriteStub(unsigned char* code, std::uint32_t continuation) {
    // mov [g_edx], edx ; pushfd ; pop [g_flags] ; mov [g_cont], imm ; ret
    code[0] = 0x89; code[1] = 0x15; WriteAbs32(code + 2, &g_edx);
    code[6] = 0x9c;
    code[7] = 0x8f; code[8] = 0x05; WriteAbs32(code + 9, &g_flags);
    code[13] = 0xc7; code[14] = 0x05; WriteAbs32(code + 15, &g_continuation);
    std::memcpy(code + 19, &continuation, 4);
    code[23] = 0xc3;
}
static std::uint32_t ArithmeticFlags(std::uint16_t value) {
    std::uint32_t flags = 0;
    __asm__ volatile("testw %1, %1\n\tpushfl\n\tpopl %0" : "=r"(flags) : "r"(value) : "cc");
    return flags & 0x8d5u; // CF,PF,ZF,SF,OF
}

static void CheckNativeBlock() {
    // Redirect the thunk's two original continuation values to owned stubs;
    // this executes the production thunk without mapping the Client image.
    auto* stubs = static_cast<unsigned char*>(VirtualAlloc(nullptr, 0x1000,
        MEM_RESERVE | MEM_COMMIT, PAGE_EXECUTE_READWRITE));
    Need(stubs != nullptr, "allocate continuation stubs");
    WriteStub(stubs + 0x000, 0);
    WriteStub(stubs + 0x100, 1);
    qqtFlameLateContinueWithoutDamage = reinterpret_cast<std::uintptr_t>(stubs + 0x000);
    qqtFlameLateContinueWithDamage = reinterpret_cast<std::uintptr_t>(stubs + 0x100);

    auto* block = static_cast<unsigned char*>(VirtualAlloc(nullptr, 0x1000,
        MEM_RESERVE | MEM_COMMIT, PAGE_EXECUTE_READWRITE));
    Need(block != nullptr, "allocate copied retail loop");
    // Copy the exact 0x607B45..0x607B5F instructions (26 bytes), then replace
    // the original 0x607B5F test/jne with the production five-byte jump.
    const auto* retail = image + (0x607b45 - 0x400000);
    std::memcpy(block, retail, 0x1a);
    block[0x1a] = 0xe9;
    const auto delta = static_cast<std::uint32_t>(
        reinterpret_cast<std::uintptr_t>(&qqtFlameLateDamageHook) - reinterpret_cast<std::uintptr_t>(block + 0x1a) - 5);
    std::memcpy(block + 0x1b, &delta, 4);
    FlushInstructionCache(GetCurrentProcess(), block, 0x1000);

    Reset();
    Game game{};
    g_game = &game;
    BindScene(&Scene);
    BindGeneration(&Generation);
    g_generation = 3;
    SetTick(game, BaseTick);
    void* world = game.bytes + WorldOffset;
    Actor player{}, monster{};
    SetActor(player, 3, world, 0xabcdef01); // transformed player
    SetActor(monster, 30300, world, 0xabcdef02);
    Flame oldFlame(100, 620), freshFlame(50, 620);
    Record(&oldFlame, game.bytes, BaseTick + 10, 620);
    Record(&freshFlame, game.bytes, BaseTick + 500, 620);
    const Flame* list[] = {&oldFlame, &freshFlame};

    unsigned char frameStorage[0x100]{};
    unsigned char* frame = frameStorage + 0x80;
    std::memcpy(frame - 0x10, &game.mode, 4);
    std::memcpy(frame + 8, &world, 4);
    const void** begin = reinterpret_cast<const void**>(list);
    const void** end = begin + 2;
    std::memcpy(frame - 0x38, &begin, 4);
    std::memcpy(frame - 0x34, &end, 4);

    auto run = [&](std::uint32_t now, void* victim, std::uint32_t sum, std::uint32_t expected,
                   bool expectZero, bool expectContinuation) {
        SetTick(game, now);
        g_frame = frame; g_victim = victim; g_sum = sum; g_block = block;
        g_edx = 0xdeadbeef; g_flags = 0; g_continuation = 0xffffffff; g_ebxOut = 0;
        RunCopiedBlock();
        Need(g_continuation == (expectContinuation ? 1u : 0u), "native continuation selected");
        Need((g_edx & 0xffffu) == (expected & 0xffffu), "native EDX after the real loop and hook");
        Need((g_edx == 0) == expectZero, "zero/nonzero damage matches the 0x607B5F test");
        Need(g_ebxOut == 0x12345678, "EBX survives the thunk");
        Need((g_flags & 0x8d5u) == ArithmeticFlags(static_cast<std::uint16_t>(g_edx)),
             "flags after the thunk equal test dx,dx on the filtered value");
    };
    run(BaseTick + 509, &player, 150, 150, false, true);  // age 499: both hit
    run(BaseTick + 510, &player, 150, 50, false, true);   // age 500: old excluded
    run(BaseTick + 530, &player, 150, 50, false, true);   // age 520
    run(BaseTick + 560, &player, 150, 50, false, true);   // age 550
    run(BaseTick + 510, &monster, 150, 150, false, true); // monster keeps old
    // Only an old flame: filtered sum zero, native takes 0x607B64.
    const void** oneEnd = begin + 1;
    std::memcpy(frame - 0x34, &oneEnd, 4);
    run(BaseTick + 510, &player, 100, 0, true, false);
    std::memcpy(frame - 0x34, &end, 4);
    // Scene disabled: the native sum is passed through unchanged.
    g_scene = false;
    run(BaseTick + 510, &player, 150, 150, false, true);
    g_scene = true;

    Need(VirtualFree(block, 0, MEM_RELEASE) != FALSE, "release copied loop");
    Need(VirtualFree(stubs, 0, MEM_RELEASE) != FALSE, "release continuation page");
    Done("executed real 0x607B45..0x607B5F loop + thunk: 499/500/520/550, player/monster, zero path, flags");
}

int wmain(int argc, wchar_t** argv) {
    std::setvbuf(stdout, nullptr, _IONBF, 0);
    Need(argc == 2, "explicit read-only Client.exe required");
    Load(argv[1]);
    CheckWindowAndCutoff();
    CheckPlayerIdentity();
    CheckRecords();
    CheckWrapAndReuse();
    CheckTableBound();
    CheckInvalidInputs();
    CheckSignature();
    CheckNativeBlock();
    std::printf("{\"status\":\"PASS\",\"cases\":%u,\"assertions\":%u,\"real_game\":false,"
        "\"native_hook_installed\":false}\n", cases, assertions);
    for (const auto& range : mapped) VirtualFree(range.first, 0, MEM_RELEASE);
    return 0;
}
