// Owned x86 fixture for the practice F5/F9 *slot* contract.
//
// It drives the real production paths:
//   journal capture   : resetJournal / beginFrame / endFrame (32 Hz blocks)
//   restore handover  : continueJournal (exactly what stepRestore calls after a
//                       verified replay, before control returns)
//   slot file         : savePackage / loadPackage (encode, CRC, temp file,
//                       MoveFileEx replace, decode, validate)
//   position mode     : qqt_practice_position_restore::save / restore
//
// It does not build a package with makePackage(), because that function hashes
// a live scene through fixed client addresses; that part needs Root's build and
// an in-game pass. Here the package anchor is filled by the fixture from the
// same production globals makePackage copies, and the production `validate()`
// still has to accept the journal, so the recorded frames after a restore are
// checked against the real ordering/boundary rules.
//
// No game process is started, attached to or written to.
#define QQT_CHECKPOINT_OWNED_FIXTURE_LAYER 0x28006a78u
#define QQT_CHECKPOINT_OWNED_FIXTURE_POLL 0x29004c52u
#include "practice_checkpoint_native.h"
#include "practice_position_restore.h"

#include <cstdio>
#include <cstring>
#include <vector>

namespace pc = qqt_practice_checkpoint_native;
namespace pr = qqt_practice_position_restore;

static unsigned g_checks = 0;
static unsigned g_failures = 0;

#define CHECK(expr)                                                       \
    do {                                                                  \
        ++g_checks;                                                       \
        if (!(expr)) {                                                    \
            ++g_failures;                                                 \
            std::printf("FAIL line %d: %s\n", __LINE__, #expr);           \
        }                                                                 \
    } while (0)

// ------------------------------------------------------------ owned fixture
static uint8_t g_game[0x6400];
static uint64_t g_generation = 41;

static uint64_t identityGeneration() { return g_generation; }
static void* identityGame() { return g_game; }

static bool mapAt(uintptr_t base, size_t size, DWORD protect) {
    return VirtualAlloc(reinterpret_cast<void*>(base), size, MEM_RESERVE | MEM_COMMIT,
                        protect) == reinterpret_cast<void*>(base);
}

static void setupFixture() {
    CHECK(mapAt(0x28000000, 0x70000, PAGE_READWRITE));
    uint8_t* layer = pc::layerBytes();
    void* game = g_game;
    std::memcpy(layer + pc::kOffGame, &game, sizeof(game));
    pc::writeU32(layer + pc::kOffMode, 1);
    layer[pc::kOffPractice] = 1;

    std::memset(g_game, 0, sizeof(g_game));
    pc::writeU32(pc::fieldPtr(game, pc::kOffState), 1);
    pc::writeU32(pc::fieldPtr(game, pc::kOffMap), 1650);
    pc::writeU32(pc::fieldPtr(game, pc::kOffClock), 0);
    pc::writeU32(pc::fieldPtr(game, pc::kOffRng), 0x12345678);

    // GAME_BEGIN copy at game+0x14: map at +4, roster count +0x12, rows +0x13.
    auto* begin = static_cast<uint8_t*>(pc::fieldPtr(game, pc::kOffBegin));
    pc::writeU32(begin + 4, 1650);
    begin[0x12] = 1;
    const uint16_t roster = 1;
    std::memcpy(begin + 0x13, &roster, sizeof(roster));

    pc::bindIdentity({&identityGeneration, &identityGame});
}

static void frame(uint32_t mask) {
    void* game = g_game;
    const uint32_t tick = pc::readU32(pc::fieldPtr(game, pc::kOffClock));
    constexpr uint32_t kDelta = 16;  // one 32 Hz journal window per step
    pc::noteInputMask(tick, mask, 0);
    pc::beginFrame(game, static_cast<int>(kDelta));
    CHECK(pc::g_inFrame && !pc::g_invalid);
    pc::writeU32(pc::fieldPtr(game, pc::kOffClock), tick + kDelta);
    pc::endFrame(game, static_cast<int>(kDelta));
    CHECK(!pc::g_inFrame && !pc::g_invalid);
}

static uint32_t clockOf() {
    return pc::readU32(pc::fieldPtr(g_game, pc::kOffClock));
}

// Fixture stand-in for makePackage's anchor copy. Every field that validate()
// checks comes from the live journal globals; the state hash and the scene
// hashing are the only parts that need a real scene and are left to the build.
static pc::Package captureJournal(uint32_t savedTick, uint64_t stateHash) {
    pc::Package p;
    p.formatVersion = pc::kVersion;
    std::memcpy(p.begin, pc::fieldPtr(g_game, pc::kOffBegin), pc::kBeginBytes);
    p.beginHash = pc::crc32Of(p.begin, pc::kBeginBytes);
    p.mapId = pc::readU32(pc::fieldPtr(g_game, pc::kOffMap));
    p.level = 1;
    p.rule = 12;
    p.role = 5;
    p.playerId = 1;
    p.generation = g_generation;
    p.startTick = pc::g_firstTick;
    p.savedTick = savedTick;
    p.seed = pc::g_seed;
    p.startRng = pc::g_startRng;
    p.startElapsed = pc::g_startElapsed;
    p.startWallMs = pc::g_startWallMs;
    p.constructClock = pc::g_constructClock;
    p.savedAtUnix = 0;
    p.initialHash = pc::g_initialHash;
    p.stateHash = stateHash;
    p.playerHp = 100;
    p.playerMaxHp = 100;
    p.practiceLevel = 1;
    p.practiceRole = 5;
    p.adventure = 1;
    p.entries = pc::g_entries;
    return p;
}

// ------------------------------------------------------- position mode slot
struct PosActor {
    uint32_t id = 0;
    bool alive = true;
    float first = 0, second = 0;
};

static PosActor g_local{1, true, 400.0f, 300.0f};
static PosActor g_monster{20001, true, 120.0f, 80.0f};
static unsigned g_setCellCalls = 0;
static unsigned g_setPositionCalls = 0;

static void* posGame() { return &g_local; }
static void* posLocalPlayer(void*) { return &g_local; }
static uint32_t posSceneGeneration() { return 9; }
static uint32_t posSessionGeneration() { return 3; }
static uint32_t posMapId(void*) { return 1650; }
static pr::Refusal posGuard() { return pr::Refusal::Ok; }
static bool posRead(void* actor, float* first, float* second) {
    auto* sample = static_cast<PosActor*>(actor);
    if (!sample) return false;
    *first = sample->first;
    *second = sample->second;
    return true;
}
static bool posAlive(void* actor) { return actor && static_cast<PosActor*>(actor)->alive; }
static uint32_t posId(void* actor) { return actor ? static_cast<PosActor*>(actor)->id : 0; }
static void* posById(void*, uint32_t id) {
    if (id == g_local.id) return &g_local;
    if (id == g_monster.id) return &g_monster;
    return nullptr;
}
static int posKind(void* actor) {
    if (actor == &g_local) return 1;
    if (actor == &g_monster) return 2;
    return 0;
}
static int posCell(void*, int, int, void*) { return 0; }
static void posSetCell(void*, short, short) { ++g_setCellCalls; }
static void posSetPosition(void* actor, float first, float second) {
    auto* sample = static_cast<PosActor*>(actor);
    if (sample) {
        sample->first = first;
        sample->second = second;
    }
    ++g_setPositionCalls;
}
static unsigned posList(void*, void** out, unsigned cap) {
    unsigned count = 0;
    if (cap > count) out[count++] = &g_local;
    if (cap > count) out[count++] = &g_monster;
    return count;
}

static pr::Callbacks positionCallbacks() {
    pr::Callbacks cb{};
    cb.game = &posGame;
    cb.localPlayer = &posLocalPlayer;
    cb.sceneGeneration = &posSceneGeneration;
    cb.sessionGeneration = &posSessionGeneration;
    cb.mapId = &posMapId;
    cb.guard = &posGuard;
    cb.readPosition = &posRead;
    cb.actorAlive = &posAlive;
    cb.actorId = &posId;
    cb.actorById = &posById;
    cb.actorKind = &posKind;
    cb.cellState = &posCell;
    cb.setCell = &posSetCell;
    cb.setPosition = &posSetPosition;
    cb.listActors = &posList;
    cb.trace = nullptr;
    return cb;
}

static void positionModeSlotTest() {
    CHECK(pr::install(positionCallbacks()));
    CHECK(pr::installed());
    CHECK(pr::recordingAllowed());

    // F5 #1.
    g_local.first = 400.0f;
    g_local.second = 300.0f;
    CHECK(pr::save(true).code == pr::Refusal::Ok);
    CHECK(pr::status().saves == 1);
    CHECK(pr::hasSnapshot());

    // F9 #1 restores the first position; the complete-checkpoint export gate
    // becomes closed but the position slot must stay writable.
    g_local.first = 640.0f;
    g_local.second = 560.0f;
    CHECK(pr::restore(true).code == pr::Refusal::Ok);
    CHECK(g_local.first == 400.0f && g_local.second == 300.0f);
    CHECK(!pr::recordingAllowed());
    CHECK(pr::hasSnapshot());

    // F5 #2 after the restore replaces the same slot instead of being refused.
    g_local.first = 920.0f;
    g_local.second = 80.0f;
    CHECK(pr::save(true).code == pr::Refusal::Ok);
    CHECK(pr::status().saves == 2);
    CHECK(pr::info().first == 920.0f && pr::info().second == 80.0f);

    // F9 #2 targets the second save, not the first one.
    g_local.first = 40.0f;
    g_local.second = 40.0f;
    CHECK(pr::restore(true).code == pr::Refusal::Ok);
    CHECK(g_local.first == 920.0f && g_local.second == 80.0f);
    CHECK(pr::status().restores == 2);
    CHECK(pr::status().saves == 2);
    CHECK(g_setCellCalls > 0 && g_setPositionCalls > 0);
}

// -------------------------------------------------------- complete slot file
static void completeSlotTest() {
    pc::resetJournal(0xffffffffu, 0x2468ace0u);
    // The fixture supplies the scene-derived anchor values; makePackage would
    // take them from the live scene hash.
    pc::g_needInitialHash = false;
    pc::g_initialHash = 0x1122334455667788ull;
    for (unsigned i = 0; i < 8; ++i) frame(0x10u + i);
    const uint32_t firstTick = clockOf();
    CHECK(firstTick == 128);

    const pc::Package first = captureJournal(firstTick, 0xa1a1a1a1a1a1a1a1ull);
    CHECK(pc::validate(first) == pc::Refusal::Ok);
    CHECK(first.startTick == 0);
    CHECK(pc::savePackage(1, first) == pc::Refusal::Ok);
    const std::wstring firstPath = pc::lastFile();
    CHECK(!firstPath.empty());

    pc::Package loadedFirst;
    CHECK(pc::loadPackage(1, loadedFirst) == pc::Refusal::Ok);
    CHECK(loadedFirst.savedTick == firstTick);
    CHECK(loadedFirst.stateHash == first.stateHash);
    CHECK(loadedFirst.entries.size() == first.entries.size());

    // A verified F9 hands the journal over through continueJournal before
    // control returns; F5 in the restored scene must keep recording from the
    // original GAME_BEGIN instead of restarting the journal.
    pc::continueJournal(loadedFirst);
    CHECK(pc::status().recording);
    CHECK(!pc::status().invalid);
    CHECK(pc::status().firstTick == first.startTick);
    CHECK(pc::g_entries.size() == first.entries.size());

    for (unsigned i = 0; i < 6; ++i) frame(0x30u + i);
    const uint32_t secondTick = clockOf();
    CHECK(secondTick == firstTick + 96);
    CHECK(pc::g_entries.size() > first.entries.size());

    // F5 #2 into the same slot.
    const pc::Package second = captureJournal(secondTick, 0xb2b2b2b2b2b2b2b2ull);
    CHECK(pc::validate(second) == pc::Refusal::Ok);
    CHECK(second.startTick == first.startTick);
    CHECK(second.initialHash == first.initialHash);
    CHECK(second.startRng == first.startRng);
    CHECK(pc::savePackage(1, second) == pc::Refusal::Ok);
    CHECK(pc::lastFile() == firstPath);  // same slot name after the restore

    // The next F9 loads the second save, not the first one.
    pc::Package loadedSecond;
    CHECK(pc::loadPackage(1, loadedSecond) == pc::Refusal::Ok);
    CHECK(loadedSecond.savedTick == secondTick);
    CHECK(loadedSecond.stateHash == second.stateHash);
    CHECK(loadedSecond.entries.size() == second.entries.size());
    CHECK(loadedSecond.savedTick != loadedFirst.savedTick);
    pc::Package forRestore = loadedSecond;
    CHECK(pc::beginRestore(std::move(forRestore)));
    CHECK(pc::package().savedTick == secondTick);
    CHECK(pc::phase() == pc::Phase::Rebuild);

    // The slot file itself is the second save (decode the bytes on disk
    // instead of relying on loadPackage alone).
    std::vector<uint8_t> bytes;
    CHECK(pc::readWholeFile(firstPath, bytes));
    pc::Package decoded;
    CHECK(pc::decode(bytes.data(), bytes.size(), decoded) == pc::Refusal::Ok);
    CHECK(decoded.savedTick == secondTick);
    CHECK(decoded.stateHash == second.stateHash);
}

int main() {
    wchar_t root[MAX_PATH * 2] = {};
    const DWORD length = GetEnvironmentVariableW(L"QQT_FIXTURE_SAVE_ROOT", root,
                                                 static_cast<DWORD>(sizeof(root) / sizeof(root[0])));
    CHECK(length > 0 && length < static_cast<DWORD>(sizeof(root) / sizeof(root[0])));
    if (length > 0) CHECK(pc::setSaveRoot(root));

    positionModeSlotTest();
    if (!g_failures) {
        setupFixture();
        completeSlotTest();
    }

    std::printf("checkpoint-slot checks=%u failures=%u\n", g_checks, g_failures);
    return g_failures ? 1 : 0;
}
