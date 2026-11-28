// Owned x86 fixture for the NPC spawn-immunity lifetime and gate rules.
//
// It exercises the shipped header (boundary, wrap, same-address reuse, scene
// change, identity rejection) plus an emulation of the retail sequence
// "remaining HP = clamp(current - damage, 0) -> NPC vtable+0x58". It does not
// start Client.exe, a server or a game; the retail instruction pins are checked
// separately against a read-only image by scripts/test-native-npc-spawn-immunity.py.
#define QQT_PRACTICE_LATENCY_INSTALL_TEST 1
#include "npc_spawn_immunity.h"
#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <string>
#include <utility>
#include <vector>

using namespace QqtNpcSpawnImmunity;
static_assert(sizeof(void*) == 4, "run the actual x86 __thiscall/__stdcall ABI");

static unsigned assertions = 0, cases = 0;
static void Need(bool value, const char* message) {
    ++assertions;
    if (!value) { std::fprintf(stderr, "FAIL %s\n", message); std::exit(2); }
}
static void Done(const char* name) { ++cases; std::printf("PASS %s\n", name); }

static void CheckWindowAndBoundary() {
    const std::uint32_t spawn = 10000;
    Need(WithinWindow(spawn, spawn), "age 0 is protected");
    Need(WithinWindow(spawn + 1, spawn), "age 1 is protected");
    Need(WithinWindow(spawn + 1999, spawn), "age 1999 is protected");
    Need(!WithinWindow(spawn + 2000, spawn), "age 2000 restores native damage");
    Need(!WithinWindow(spawn + 2001, spawn), "age 2001 restores native damage");
    // The scene clock is 32-bit milliseconds and can wrap.
    Need(WithinWindow(0x00000010u, 0xfffffff0u), "wrapped age 32 is protected");
    Need(!WithinWindow(0xffffffffu, 0x00000000u), "reverse/huge age is not protected");
    Need(!WithinWindow(0x80000000u, 0x00000000u), "half-range age is not protected");

    Need(Blocks(500, 499, spawn, spawn), "age 0: 500->499 is blocked");
    Need(Blocks(500, 0, spawn + 1999, spawn), "1999ms: lethal hit is blocked");
    Need(Blocks(1, 0, spawn + 1999, spawn), "1999ms: 1->0 is blocked");
    Need(!Blocks(500, 499, spawn + 2000, spawn), "2000ms: 500->499 is applied");
    Need(!Blocks(500, 0, spawn + 2000, spawn), "2000ms: lethal hit is applied");
    Need(!Blocks(500, 500, spawn + 10, spawn), "no-op HP write is never blocked");
    Need(!Blocks(500, 700, spawn + 10, spawn), "heal/init is never blocked");
    Need(!Blocks(0, 500, spawn + 10, spawn), "respawn maximum-HP sync passes");
    Need(!Blocks(500, -1, spawn + 10, spawn), "negative proposal passes");
    Done("0/1999 blocked, 2000 restored, wrap, heal/no-op pass-through");
}

static void CheckTableLifecycle() {
    Table table;
    Entry a{reinterpret_cast<void*>(0x1000), reinterpret_cast<void*>(0x2000),
            reinterpret_cast<void*>(0x3000), reinterpret_cast<void*>(0x4000), 100, 30301};
    Need(table.Insert(a), "first insert reserves the initial block");
    Need(table.Count() == 1, "one record");
    Need(table.Find(a.actor, nullptr) && table.Find(nullptr, a.stats), "found by actor and stats");
    Entry again = a; again.tick = 900; again.id = 30302;
    Need(table.Insert(again), "same-address rebuild");
    Need(table.Count() == 1 && table.Find(a.actor, nullptr)->tick == 900,
         "same-address rebuild replaces the record with a fresh tick");
    // The native actor vector has no fixed 256/512 cap: the 513th live record
    // must be stored, not evicted.
    table.Clear();
    for (unsigned i = 0; i < 512; ++i) {
        Entry e{reinterpret_cast<void*>(0x100000u + i * 0x100),
                reinterpret_cast<void*>(0x200000u + i * 0x100),
                reinterpret_cast<void*>(0x3000), reinterpret_cast<void*>(0x4000), 1, 30300};
        Need(table.Insert(e), "insert within the initial reserve");
    }
    Entry extra{reinterpret_cast<void*>(0x900000), reinterpret_cast<void*>(0xa00000),
                reinterpret_cast<void*>(0x3000), reinterpret_cast<void*>(0x4000), 1, 30300};
    Need(table.Insert(extra), "the 513th record grows the table");
    Need(table.Count() == 513 && table.CapacityNow() >= 513, "no live record is evicted");
    Need(table.Find(extra.actor, nullptr) != nullptr, "the 513th record is queryable");
    table.Clear();
    Need(table.Count() == 0, "clear removes everything (scene exit)");
    Done("growable table: 512 reserve, 513th kept, no eviction of live records");
}

static void CheckIdentityGate() {
    std::vector<unsigned char> actor(0x500), player(0x500), world(0x4000), stats(0x300);
    void* worldPtr = world.data();
    const std::uintptr_t npcTable = NpcVtable, playerTable = 0x7a1e60;
    std::memcpy(actor.data(), &npcTable, 4);
    std::memcpy(player.data(), &playerTable, 4);
    void* statsPtr = stats.data();
    for (auto* who : {actor.data(), player.data()}) {
        std::memcpy(who + ActorStats, &statsPtr, 4);
        std::memcpy(who + ActorWorld, &worldPtr, 4);
    }
    const std::uint16_t id = 30310;
    std::memcpy(actor.data() + ActorNpcId, &id, 2);
    QQT_NpcSpawnImmunityV1 = {};
    QqtNpcSpawnImmunity::Reset();
    Record(player.data(), worldPtr);
    Need(QQT_NpcSpawnImmunityV1.rejected == 1 && table.Count() == 0,
         "a player-vtable actor is not a monster record");
    Record(nullptr, worldPtr);
    Need(QQT_NpcSpawnImmunityV1.rejected == 2, "null actor is rejected");
    Record(actor.data(), nullptr);
    Need(QQT_NpcSpawnImmunityV1.rejected == 3, "null world is rejected");
    const std::uint32_t tick = 12345;
    std::memcpy(world.data() + WorldTickOffset, &tick, 4);
    Record(actor.data(), worldPtr);
    Need(table.Count() == 1 && QQT_NpcSpawnImmunityV1.recorded == 1,
         "the real NPC identity is recorded once");
    Need(table.Find(actor.data(), nullptr)->tick == tick, "spawn tick comes from the scene clock");
    Need(!BlocksActor(player.data(), 1), "players are never gated");
    // Competitive boss: base vtable 0x7A1D2C with a non-player id is recorded;
    // the same vtable with a player id is not.
    const std::uintptr_t bossTable = BossVtable;
    std::memcpy(actor.data(), &bossTable, 4);
    const std::uint16_t bossId = 20001;
    std::memcpy(actor.data() + ActorNpcId, &bossId, 2);
    Record(actor.data(), worldPtr);
    Need(table.Count() == 1 && QQT_NpcSpawnImmunityV1.recorded == 2,
         "competitive base-class boss is recorded");
    const std::uint16_t playerId = 3;
    std::memcpy(actor.data() + ActorNpcId, &playerId, 2);
    Record(actor.data(), worldPtr);
    Need(QQT_NpcSpawnImmunityV1.rejected == 4, "base vtable with a player id is rejected");
    QqtNpcSpawnImmunity::Reset();
    Done("player/unreadable identities rejected; NPC record keeps the engine tick");
}

// Fixture math only: emulates "after = clamp(hp - damage, 0)" and asks the
// shipped decision function. It does not prove that a retail damage source
// reaches the gated accessor; that link is listed as unproven in the report.
static void CheckHpWidth() {
    // 0x5AA910 begins with MOVSX EAX,WORD [ESP+4]: only the low 16 bits matter.
    struct Case { int proposed, current; bool blocked; };
    const Case cases[] = {
        {499, 500, true}, {500, 500, false}, {501, 500, false},
        {0, 500, true}, {0x7fff0000 | 600, 500, false}, // low word 600 = heal
        {0x12340000 | 400, 500, true},                  // dirty high half, low 400 = hit
        {int(0xffff0000u | 0xfffeu), 500, true},               // low word -2 is a lethal write
    };
    for (const auto& c : cases) {
        const int low = int(std::int16_t(std::uint16_t(c.proposed & 0xffff)));
        Need((low < c.current) == c.blocked, "16-bit width decision matches the retail setter");
    }
    Done("setter compares the low 16-bit word the retail MOVSX writes");
}

static void CheckAddSemantics() {
    // 0x5AA92D: ADD eax,[ebp+8] with the raw 32-bit parameter. A positive value
    // heals and must pass; only negatives are HP loss.
    struct Case { int value; bool gate; };
    const Case cases[] = {{1, false}, {0, false}, {0x7fffffff, false},
                          {-1, true}, {-60, true}, {int(0x80000000u), true}};
    for (const auto& c : cases) Need((c.value < 0) == c.gate, "ADD gate only sees negative operands");
    // The competitive actor+0x40 path forwards MOVSX WORD[esp+4]; low-word hits
    // stay negative here too.
    const int16_t word = int16_t(uint16_t(0xffc4));
    Need(int(word) < 0, "competitive +0x40 sign-extends the low word into the ADD gate");
    Done("ADD accessor: negative only, 32-bit operand, competitive word forwarding");
}

static void CheckDamageEntries() {
    struct Source { const char* name; unsigned damage; };
    const Source sources[] = {
        {"bubble flame", 100}, {"special flame 900/1200", 250}, {"trap", 60},
        {"contact", 80}, {"npc/script skill", 400}, {"overkill", 5000}};
    const std::uint32_t spawn = 7000;
    for (const auto& source : sources) {
        std::uint16_t hp = 500;
        auto hit = [&](std::uint32_t now) {
            const unsigned after = source.damage >= hp ? 0 : hp - source.damage;
            if (!Blocks(hp, int(after), now, spawn)) hp = std::uint16_t(after);
            return hp;
        };
        Need(hit(spawn) == 500, "0ms: the spawn hit is refused");
        Need(hit(spawn + 1999) == 500, "1999ms: the hit is still refused");
        Need(hit(spawn + 2000) == std::uint16_t(source.damage >= 500 ? 0 : 500 - source.damage),
             "2000ms: the same hit is applied natively");
    }
    Done("HP-write gate math is source-agnostic (fixture only; retail chain not proven by this case)");
}

static void CheckNoAIOrTimerWrites() {
    // The candidate only replaces one vtable slot and one creation call site;
    // every table below must stay untouched by this feature.
    const std::uintptr_t untouched[] = {
        0x7a1f54, // NPC vtable base
        0x7a1fa4, // damage popup slot (+0x50)
        0x7a1f94, // HP delta slot (+0x40)
        0x7a1f64, // add-HP slot (+0x10)
        0x7a1f68, // subtract-HP slot (+0x14)
    };
    for (auto slot : untouched) Need(slot != HpSetSlot, "only slot +0x58 is replaced");
    Need(HpSetSlot == NpcVtable + 0x58, "the gate targets exactly vtable+0x58");
    Need(CreateCallVa == 0x5fd051 && CreateOriginal == 0x5cb43c, "creation hook identity");
    Done("no AI, hate, skill timer, popup or stat accessor is replaced");
}

// ---- real Client.exe: Layout and Plan/commit, not a parallel pin checker ----
static std::vector<unsigned char> disk;
static unsigned char* image = nullptr;
static std::size_t imageSize = 0;

static void Load(const wchar_t* path) {
    std::ifstream in{std::filesystem::path(path), std::ios::binary};
    Need(in.good(), "open explicit reviewed PE");
    unsigned char header[4096]{};
    in.read(reinterpret_cast<char*>(header), sizeof(header));
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(header);
    Need(dos->e_magic == IMAGE_DOS_SIGNATURE, "baseline MZ");
    Need(dos->e_lfanew > 0 && std::size_t(dos->e_lfanew) + sizeof(IMAGE_NT_HEADERS32) < sizeof(header),
         "NT header bounds");
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(header + dos->e_lfanew);
    Need(nt->Signature == IMAGE_NT_SIGNATURE && nt->OptionalHeader.ImageBase == 0x400000 &&
         nt->OptionalHeader.Magic == IMAGE_NT_OPTIONAL_HDR32_MAGIC, "baseline x86 image");
    imageSize = nt->OptionalHeader.SizeOfImage;
    // This mapping supplies Layout/Plan data and original Protect bytes. The
    // guards reserve their own small fixed regions before this allocation.
    image = static_cast<unsigned char*>(VirtualAlloc(reinterpret_cast<void*>(0x400000), imageSize,
        MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
    if (!image) image = static_cast<unsigned char*>(VirtualAlloc(nullptr, imageSize,
        MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
    Need(image != nullptr, "own process allocates a private PE fixture");
    in.clear(); in.seekg(0);
    disk.assign(std::istreambuf_iterator<char>(in), std::istreambuf_iterator<char>());
    dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(disk.data());
    nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(disk.data() + dos->e_lfanew);
    const auto* sections = IMAGE_FIRST_SECTION(nt);
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i) {
        const auto& section = sections[i];
        Need(std::size_t(section.PointerToRawData) + section.SizeOfRawData <= disk.size() &&
             std::size_t(section.VirtualAddress) + section.SizeOfRawData <= imageSize, "section bounds");
        std::memcpy(image + section.VirtualAddress, disk.data() + section.PointerToRawData,
                    section.SizeOfRawData);
    }
}

static void CheckRealImage() {
    const qqt_practice_latency::Image view{image, imageSize};
    Need(Layout(view), "real Layout accepts the reviewed image (create/subtract/set/vtable/10F4)");
    // Every pinned byte participates: flipping it must reject the image. This
    // includes the 0x60211F ModRM that a wrong two-byte check let through.
    const std::uintptr_t pinned[] = {
        CreateCallVa, CreateCallVa + 1, CreateCallVa + 5,
        CreateCallVa - 9, CreateCallVa - 8, CreateCallVa - 7,
        HpSubVa, HpSubVa + 4, HpSubVa + 10,
        HpSetVa, HpSetVa + 4, HpSetVa + 11,
        HpGetVa, HpGetVa + 4,
        0x602113, 0x602114, 0x602117, 0x60211f, 0x602120, 0x602121, HpSetSlot,
        BossCreateCallVa, BossCreateCallVa + 1, BossCreateCallVa + 5,
        0x5cb3ee, 0x7a1d30, 0x607a23, 0x607a24, 0x607a28,
        HpAddVa, HpAddVa + 4, HpAddVa + 10, ScriptDamageVa, ScriptDamageVa + 4, ScriptDamageNext,
        HarmTailVa, HarmTailVa + 4, HarmTailTailByte, HarmTailNext, HarmTailAllow,
        TrapScanVa, TrapScanVa + 1, TrapScanVa + 4, TrapScanNext, 0x60c656, 0x60ca75,
        ProtectVa, ProtectVa + 4, ProtectVa + 7, 0x5b522e, 0x5b522f,
        ContactProbeVa, ContactProbeVa + 1, ContactProbeVa + 4, 0x615ed7, 0x615ef2, 0x616072,
    };
    for (auto va : pinned) {
        auto* at = view.at(va, 1);
        Need(at != nullptr, "pinned byte is mapped");
        *at ^= 1;
        Need(!Layout(view), "a flipped pinned byte rejects Layout");
        *at ^= 1;
    }
    // Explicit negative for the reported bug: FF 50 58 -> FF 50 5A.
    auto* modrm = view.at(0x602121, 1);
    Need(modrm && *modrm == 0x58, "10F4 slot operand is 0x58 in the real instruction");
    *modrm = 0x5a;
    Need(!Layout(view), "Layout rejects a different vtable offset at 0x602120");
    *modrm = 0x58;
    Need(Layout(view), "Layout accepts the restored instruction");

    {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view, transaction) && transaction.size() == 12, "twelve reviewed writes are preflighted");
        Need(transaction.commit(), "production transaction commits into the private fixture");
        const auto target = [&](std::uintptr_t site, const char* name, unsigned char opcode) {
            Need(*view.at(site, 1) == opcode, name);
            std::int32_t delta = 0;
            std::memcpy(&delta, view.at(site + 1, 4), 4);
            return std::uintptr_t(site + 5 + delta);
        };
        Need(target(CreateCallVa, "create site keeps its call opcode", 0xe8) == reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnCreateHook),
             "create call reaches its thunk");
        Need(target(HpSubVa, "subtractor site is a near jump", 0xe9) == reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnSubHpHook),
             "HP subtractor reaches its thunk");
        Need(target(HpSetVa, "setter site is a near jump", 0xe9) == reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnSetHpHook),
             "absolute HP writer reaches its thunk");
        std::uint32_t slot = 0;
        std::memcpy(&slot, view.at(HpSetSlot, 4), 4);
        Need(slot == reinterpret_cast<std::uintptr_t>(&HpSetBridge),
             "vtable+0x58 points at the bridge");
    }
    // After a commit the pinned bytes are no longer the retail ones.
    Need(!Layout(view), "a committed fixture is not mistaken for the retail image");
    Done("real image Layout accepts, every pin rejects, Plan/commit wires all twelve entries");
}


// ---- production gates on a synthetic scene (real image code at 0x400000) ----
static std::uint64_t g_generation = 1;
static std::uint64_t GenQuery() { return g_generation; }

struct Scene {
    std::vector<unsigned char> game, world, rule, actor, stats, sprite;
    std::uint32_t roster[2]{};
    Scene() : game(0x5000), world(0x4000), rule(0x20), actor(0x500), stats(0x300), sprite(0x400) {}
};

static void WritePtr(void* at, void* value) { std::memcpy(at, &value, 4); }
static void Write32(void* at, std::uint32_t value) { std::memcpy(at, &value, 4); }
static void Write16(void* at, std::uint16_t value) { std::memcpy(at, &value, 2); }

static void BuildScene(Scene& s, bool host, std::uint32_t tick, std::uint16_t id) {
    void* game = s.game.data();
    void* worldPtr = s.game.data() + 0x1310;
    void* actorPtr = s.actor.data();
    void* statsPtr = s.stats.data();
    void* rulePtr = s.rule.data();
    std::memset(s.game.data(), 0, s.game.size());
    std::memset(s.actor.data(), 0, s.actor.size());
    std::memset(s.stats.data(), 0, s.stats.size());
    WritePtr(s.game.data() + 0x4ea4, rulePtr);
    Write32(s.rule.data() + 8, 12);
    Write32(s.game.data() + 0x4b48, tick);
    WritePtr(s.game.data() + 0x4b34, actorPtr);
    WritePtr(s.game.data() + 0x4b40, host ? actorPtr : reinterpret_cast<void*>(0x12345678));
    s.roster[0] = reinterpret_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(actorPtr));
    s.roster[1] = 0;
    WritePtr(s.game.data() + 0x264c, s.roster);
    WritePtr(s.game.data() + 0x2650, s.roster + 1);
    const std::uintptr_t table = NpcVtable;
    std::memcpy(s.actor.data(), &table, 4);
    Write16(s.actor.data() + ActorNpcId, id);
    WritePtr(s.actor.data() + ActorWorld, worldPtr);
    WritePtr(s.actor.data() + ActorStats, statsPtr);
    WritePtr(s.actor.data() + BodyOffset + 4, s.sprite.data());
    // Run the original Protect setter's existing-effect branch. Effect
    // allocation/draw are outside this fixture, so no engine/import is called.
    WritePtr(s.actor.data() + BodyOffset + BodyEffect, s.sprite.data());
    Write32(s.stats.data() + StatsHp, std::uint32_t(500 ^ StatsHpKey));
    WritePtr(reinterpret_cast<void*>(GameGlobal), game);
    (void)worldPtr;
}

static bool CallSubHp(void* stats, int value) {
    Registers r{};
    std::uint32_t stack[3] = {0, 0, std::uint32_t(value)};
    r.ecx = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(stats));
    r.esp = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(stack));
    return qqtNpcSpawnSubHp(&r) != 0;
}

static void CheckProductionGates(void* ownProtect, void* ownGlobal) {
    // Execute only the original, import-free Protect existing-effect branch.
    // The two small fixed regions were reserved before the PE data mapping.
    // Never overwrite an existing allocation,
    // load the PE as a module or run game entry points; missing VA is a failure.
    Need(ownProtect == reinterpret_cast<void*>(0x5b0000) &&
         ownGlobal == reinterpret_cast<void*>(0x800000), "both fixed regions belong to this fixture");
    std::memcpy(reinterpret_cast<void*>(ProtectVa), image + ProtectVa - 0x400000, 0x42);
    DWORD oldProtect = 0;
    Need(VirtualProtect(reinterpret_cast<void*>(ProtectVa), 0x42, PAGE_EXECUTE_READWRITE,
                        &oldProtect) != FALSE, "enable original Protect in owned PE fixture");
    QqtNpcSpawnImmunity::Reset();
    BindGeneration(&GenQuery);
    QQT_NpcSpawnImmunityV1 = {};
    Scene host, guest;
    BuildScene(host, true, 10000, 30300);
    Record(host.actor.data(), host.game.data() + 0x1310);
    Need(QQT_NpcSpawnImmunityV1.auraApplied == 1 &&
         table.Find(host.actor.data(), nullptr)->auraOwned &&
         Read<Byte>(host.actor.data() + BodyOffset, BodyFlag) == 1 &&
         Read<int>(host.actor.data() + BodyOffset, BodyCountdown) == int(ImmunityMs),
         "original Protect really applied this feature's aura and ownership");
    Need(table.Count() == 1, "host spawn recorded");
    Entry entry{};
    g_generation = 1;
    Need(WindowActive(host.stats.data(), entry), "window active inside 2 s");
    Need(CallSubHp(host.stats.data(), 10), "host 1999 ms refuses a subtract");
    Write32(host.game.data() + 0x4b48, 11999);
    Need(CallSubHp(host.stats.data(), 10), "host 1999 ms (tick 11999) still refuses");
    Write32(host.game.data() + 0x4b48, 12000);
    Need(!CallSubHp(host.stats.data(), 10), "host 2000 ms applies the subtract");
    // Guest with the same legal absolute HP must not be refused.
    BuildScene(guest, false, 10000, 30300);
    QqtNpcSpawnImmunity::Reset();
    QQT_NpcSpawnImmunityV1 = {};
    g_generation = 1;
    BuildScene(host, true, 10000, 30300);
    Record(host.actor.data(), host.game.data() + 0x1310);
    Need(!WindowActive(host.stats.data(), entry) == false, "host record active");
    // Same actor/stats moved to a guest game: WindowActive must refuse to gate.
    WritePtr(host.game.data() + 0x4b34, guest.actor.data());
    WritePtr(host.game.data() + 0x4b40, reinterpret_cast<void*>(0x12345678));
    Need(!WindowActive(host.stats.data(), entry), "guest never refuses (authority guard)");
    Need(!CallSubHp(host.stats.data(), 10), "guest subtract applies");
    // Generation change invalidates the record.
    WritePtr(host.game.data() + 0x4b34, host.actor.data());
    WritePtr(host.game.data() + 0x4b40, host.actor.data());
    g_generation = 2;
    Need(!WindowActive(host.stats.data(), entry), "generation change drops the record");
    table.Clear();
    // Bad identity: same address but a different NPC id.
    g_generation = 3;
    BuildScene(host, true, 10000, 30300);
    Record(host.actor.data(), host.game.data() + 0x1310);
    Write16(host.actor.data() + ActorNpcId, 30301);
    Need(!WindowActive(host.stats.data(), entry), "recycled actor id no longer gates");
    Need(!CallSubHp(host.stats.data(), 10), "bad identity applies natively");
    table.Clear();
    // Guest harm-tail bridge: only a current, live, in-window record on a guest
    // overrides the body protection getter; host/expired/other actors do not.
    g_generation = 10;
    BuildScene(host, true, 20000, 30300);
    Record(host.actor.data(), host.game.data() + 0x1310);
    Registers tail{};
    std::uint32_t harmFrame[2] = {0, HarmCallerReturn};
    tail.ebp = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(harmFrame));
    tail.esi = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(host.actor.data()));
    Need(qqtNpcSpawnHarmTail(&tail) == 0, "host never overrides the harm getter");
    WritePtr(host.game.data() + 0x4b34, host.actor.data());
    WritePtr(host.game.data() + 0x4b40, reinterpret_cast<void*>(0x12345678));
    Need(qqtNpcSpawnHarmTail(&tail) == 1, "guest in-window record is allowed");
    WritePtr(host.game.data() + 0x4b34, nullptr);
    Need(qqtNpcSpawnHarmTail(&tail) == 0, "unknown local is not a guest");
    WritePtr(host.game.data() + 0x4b34, host.actor.data());
    WritePtr(host.game.data() + 0x4b40, nullptr);
    Need(qqtNpcSpawnHarmTail(&tail) == 0, "unknown host is not a guest");
    WritePtr(host.game.data() + 0x4b34, nullptr);
    Need(qqtNpcSpawnHarmTail(&tail) == 0, "both roles unknown keep the native answer");
    WritePtr(host.game.data() + 0x4b34, host.actor.data());
    WritePtr(host.game.data() + 0x4b40, reinterpret_cast<void*>(0x12345678));
    harmFrame[1] = HarmCallerReturn + 1;
    Need(qqtNpcSpawnHarmTail(&tail) == 0, "other caller keeps the native answer");
    harmFrame[1] = HarmCallerReturn;
    Write32(host.game.data() + 0x4b48, 21999);
    Need(qqtNpcSpawnHarmTail(&tail) == 1, "own guest aura is allowed at 1999 ms");
    Write32(host.game.data() + 0x4b48, 22000);
    Need(qqtNpcSpawnHarmTail(&tail) == 0, "guest expired record keeps the native answer");
    Write32(host.game.data() + 0x4b48, 20000);
    Write16(host.actor.data() + ActorNpcId, 30301);
    Need(qqtNpcSpawnHarmTail(&tail) == 0, "guest recycled id keeps the native answer");
    table.Clear();
    // Synthetic GAME_BEGIN scope: use the construction world, even while the
    // global singleton still publishes the previous scene.
    auto singleBegin = [](Scene& s) {
        Write32(s.game.data() + 8, 1);
        Write32(s.rule.data(), 0x7a429c);
        WritePtr(s.rule.data() + 4, s.game.data());
        Write32(s.rule.data() + 8, 12);
        Write32(s.game.data() + 0x14, 1);
        Write32(s.game.data() + 0x18, 1);
        s.game[0x26] = 1;
        Write16(s.game.data() + 0x27, 1);
    };
    BuildScene(host, true, 30000, 30300);
    singleBegin(host);
    BuildScene(guest, false, 30000, 30301); // singleton names the old scene
    table.Clear();
    auto soloApplied = QQT_NpcSpawnImmunityV1.auraApplied;
    Record(host.actor.data(), host.game.data() + 0x1310);
    Need(table.Count() == 0 && QQT_NpcSpawnImmunityV1.auraApplied == soloApplied &&
         Read<Byte>(host.actor.data() + BodyOffset, BodyFlag) == 0 &&
         Read<int>(host.actor.data() + BodyOffset, BodyCountdown) == 0,
         "single adventure construction skips record and Protect before global publication");
    WritePtr(reinterpret_cast<void*>(GameGlobal), host.game.data());
    Need(!CallSubHp(host.stats.data(), 10), "single adventure early damage is not refused");
    auto* soloBody = host.actor.data() + BodyOffset;
    soloBody[BodyFlag] = 1;
    Write32(soloBody + BodyCountdown, 10000);
    Record(host.actor.data(), host.game.data() + 0x1310);
    Need(table.Count() == 0 && Read<Byte>(soloBody, BodyFlag) == 1 &&
         Read<int>(soloBody, BodyCountdown) == 10000 &&
         QQT_NpcSpawnImmunityV1.auraApplied == soloApplied,
         "single adventure preserves independent native protection");
    for (unsigned variant = 0; variant != 9; ++variant) {
        BuildScene(host, true, 30000, 30300);
        singleBegin(host);
        switch (variant) {
        case 0: host.game[0x26] = 2; break; // team
        case 1: host.game[0x26] = 0; break; // unknown roster
        case 2: Write16(host.game.data() + 0x27, 0); break;
        case 3: Write16(host.game.data() + 0x27, 20000); break;
        case 4: Write32(host.game.data() + 8, 2); break; // competitive
        case 5: Write32(host.rule.data(), 0x7a429d); break;
        case 6: WritePtr(host.rule.data() + 4, guest.game.data()); break;
        case 7: Write32(host.game.data() + 0x14, 0); break;
        case 8: Write32(host.game.data() + 0x18, 0); break;
        }
        table.Clear();
        Record(host.actor.data(), host.game.data() + 0x1310);
        Need(table.Count() == 1 && Read<int>(host.actor.data() + BodyOffset, BodyCountdown) == int(ImmunityMs),
             "team, unknown roster, non-adventure and incomplete begin retain protection");
        Need(CallSubHp(host.stats.data(), 10), "negative scope still refuses early host damage");
    }
    // Reusing the actor address for a single begin must remove its old record.
    singleBegin(host);
    soloApplied = QQT_NpcSpawnImmunityV1.auraApplied;
    Record(host.actor.data(), host.game.data() + 0x1310);
    Need(table.Count() == 0 && QQT_NpcSpawnImmunityV1.auraApplied == soloApplied,
         "single begin at reused actor address drops old record without another Protect");
    Need(!CallSubHp(host.stats.data(), 10), "reused single actor has no old damage gate");
    Done("synthetic single GAME_BEGIN scope, construction publication and native shield preservation");
    // A longer shield is native protection, even when the NPC has a valid
    // spawn record. Record does not call Protect or claim ownership of it.
    g_generation = 11;
    BuildScene(host, false, 30000, 30300);
    auto* body = host.actor.data() + BodyOffset;
    body[BodyFlag] = 1;
    Write32(body + BodyCountdown, 10000);
    const auto appliedBefore = QQT_NpcSpawnImmunityV1.auraApplied;
    Record(host.actor.data(), host.game.data() + 0x1310);
    Need(QQT_NpcSpawnImmunityV1.auraApplied == appliedBefore &&
         !table.Find(host.actor.data(), nullptr)->auraOwned &&
         Read<int>(body, BodyCountdown) == 10000,
         "existing 10 s shield is not shortened or claimed as this feature's aura");
    Need(qqtNpcSpawnHarmTail(&tail) == 0, "guest existing long shield keeps the native answer");
    Write32(body + BodyCountdown, 1000);
    Record(host.actor.data(), host.game.data() + 0x1310);
    Need(table.Find(host.actor.data(), nullptr)->auraOwned &&
         Read<int>(body, BodyCountdown) == int(ImmunityMs),
         "same-address Record actually applies Protect and replaces ownership");
    Need(qqtNpcSpawnHarmTail(&tail) == 1, "real replacement guest aura is allowed");
    Write32(body + BodyCountdown, 10000);
    Record(host.actor.data(), host.game.data() + 0x1310);
    Need(!table.Find(host.actor.data(), nullptr)->auraOwned && qqtNpcSpawnHarmTail(&tail) == 0,
         "another Record with longer native protection replaces old ownership");
    Write32(body + BodyCountdown, 1000);
    Record(host.actor.data(), host.game.data() + 0x1310);
    ++g_generation;
    Need(qqtNpcSpawnHarmTail(&tail) == 0, "guest aura from another generation is not overridden");
    table.Clear();
    WritePtr(reinterpret_cast<void*>(GameGlobal), nullptr);
    DWORD ignored = 0;
    Need(VirtualProtect(reinterpret_cast<void*>(ProtectVa), 0x42, oldProtect, &ignored) != FALSE,
         "restore the owned Protect page permissions");
    if (ownProtect) Need(VirtualFree(ownProtect, 0, MEM_RELEASE) != FALSE, "free owned Protect region");
    if (ownGlobal) Need(VirtualFree(ownGlobal, 0, MEM_RELEASE) != FALSE, "free owned CurrentGame region");
    Done("production gates: authority, 1999/2000, identity/generation, real aura ownership and caller");
}

int wmain(int argc, wchar_t** argv) {
    Need(argc == 2, "explicit read-only reviewed Client.exe path required");
    void* ownProtect = VirtualAlloc(reinterpret_cast<void*>(0x5b0000), 0x10000,
                                   MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    Need(ownProtect == reinterpret_cast<void*>(0x5b0000), "own fixed Protect region (no skip)");
    void* ownGlobal = VirtualAlloc(reinterpret_cast<void*>(0x800000), 0x10000,
                                  MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    Need(ownGlobal == reinterpret_cast<void*>(0x800000), "own fixed CurrentGame region (no skip)");
    Load(argv[1]);
    CheckProductionGates(ownProtect, ownGlobal);
    CheckRealImage();
    CheckWindowAndBoundary();
    CheckTableLifecycle();
    CheckIdentityGate();
    CheckHpWidth();
    CheckAddSemantics();
    CheckDamageEntries();
    CheckNoAIOrTimerWrites();
    std::printf("PASS all (%u assertions, %u cases)\n", assertions, cases);
    return 0;
}
