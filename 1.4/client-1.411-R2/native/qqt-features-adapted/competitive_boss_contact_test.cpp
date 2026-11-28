// Offline x86 tests for competitive_boss_contact.h.
//
// These do not load the game. They drive the production filter with owned
// actor/game/layer fixtures and a test double for the original 0x60C148
// callback. The fake state object answers the same vtable+0x34 getter the
// native 0x5AD1D9 predicate uses. Passing here only proves the filtering and
// call wiring; it is not an in-game kill/contact result.
#include "competitive_boss_contact.h"
#include <cstdio>
#include <cstring>

namespace contact = qqt_competitive_boss_contact;

static int failures = 0;
static unsigned checks = 0;
#define CHECK(condition) do { \
    ++checks; \
    if (!(condition)) { std::printf("FAIL %s:%d %s\n", __FILE__, __LINE__, #condition); ++failures; } \
} while (0)

template <class T>
static void put(void* base, unsigned offset, T value) {
    std::memcpy(static_cast<unsigned char*>(base) + offset, &value, sizeof value);
}
template <class T>
static T get(const void* base, unsigned offset) {
    T value{};
    std::memcpy(&value, static_cast<const unsigned char*>(base) + offset, sizeof value);
    return value;
}
static uintptr_t addressOf(void* pointer) {
    return reinterpret_cast<uintptr_t>(pointer);
}

alignas(8) static unsigned char gameData[0x5000];
alignas(8) static unsigned char layerData[0x800];
alignas(8) static unsigned char ruleData[0x20];
alignas(8) static unsigned char authorityLocal[0x10];
alignas(8) static unsigned char playerData[0x500];
alignas(8) static unsigned char bossData[0x500];
alignas(8) static unsigned char boss2Data[0x500];
alignas(8) static unsigned char extraData[0x500];
alignas(8) static unsigned char bossStats[0x100];
alignas(8) static unsigned char holderData[0x10];
alignas(8) static unsigned char currentData[0x20];
alignas(8) static uintptr_t stateVTable[16];
alignas(8) static uintptr_t actorTable[8];

static contact::Input input;
static unsigned contactCalls = 0;
static uintptr_t lastListenerVTable = 0;
static uintptr_t lastListenerGame = 0;
static uintptr_t lastContactActor = 0;
static bool reentryArmed = false;
static bool reentryResult = true;
static bool clearTableOnContact = false;
static uint64_t generationCounter = 0;

static int __thiscall fakeStateId(void* self) {
    return get<int>(self, 8);
}

static void __thiscall fakeContact(void* listener, void* actor) {
    auto* object = static_cast<contact::Listener*>(listener);
    ++contactCalls;
    lastListenerVTable = object->vtable;
    lastListenerGame = object->game;
    lastContactActor = addressOf(actor);
    if (reentryArmed) {
        // A fresh boundary would otherwise allow the nested pass; only the
        // in-callback guard may refuse it.
        put<uint32_t>(gameData, 0x4b48, 1016);
        put<int>(gameData, 4, 16);
        reentryResult = contact::tick(input, &fakeContact);
    }
    if (clearTableOnContact) {
        put<uintptr_t>(gameData, 0x264c, 0);
        put<uintptr_t>(gameData, 0x2650, 0);
    }
}

static void clearFixture() {
    std::memset(gameData, 0, sizeof gameData);
    std::memset(layerData, 0, sizeof layerData);
    std::memset(ruleData, 0, sizeof ruleData);
    std::memset(authorityLocal, 0, sizeof authorityLocal);
    std::memset(playerData, 0, sizeof playerData);
    std::memset(bossData, 0, sizeof bossData);
    std::memset(boss2Data, 0, sizeof boss2Data);
    std::memset(extraData, 0, sizeof extraData);
    std::memset(bossStats, 0, sizeof bossStats);
    std::memset(holderData, 0, sizeof holderData);
    std::memset(currentData, 0, sizeof currentData);
    std::memset(stateVTable, 0, sizeof stateVTable);
    std::memset(actorTable, 0, sizeof actorTable);
    contact::state() = contact::State();
    contact::diagnostics() = contact::Diagnostics();
    contactCalls = 0;
    lastListenerVTable = lastListenerGame = lastContactActor = 0;
    reentryArmed = false;
    reentryResult = true;
    clearTableOnContact = false;
}

static void setPlayer(uintptr_t table, uint16_t id, float x, float y,
                      unsigned char team, int state) {
    put<uintptr_t>(playerData, 0, table);
    put<uint16_t>(playerData, 0x328, id);
    put<float>(playerData, 0x338, x);
    put<float>(playerData, 0x33c, y);
    put<unsigned char>(playerData, 0x395, team);
    put<uintptr_t>(playerData, 0x3fc, addressOf(gameData) + 0x1310);
    stateVTable[0x34 / 4] = reinterpret_cast<uintptr_t>(&fakeStateId);
    put<uintptr_t>(holderData, 4, addressOf(currentData));
    put<uintptr_t>(currentData, 0, addressOf(stateVTable));
    put<int>(currentData, 8, state);
    put<uintptr_t>(playerData, 0x36c, addressOf(holderData));
}

static void setBoss(unsigned char* boss, uintptr_t table, uint16_t id, float x,
                    float y, unsigned char team) {
    put<uintptr_t>(boss, 0, table);
    put<uint16_t>(boss, 0x328, id);
    put<float>(boss, 0x338, x);
    put<float>(boss, 0x33c, y);
    put<unsigned char>(boss, 0x395, team);
    put<uintptr_t>(boss, 0x3fc, addressOf(gameData) + 0x1310);
    put<uintptr_t>(boss, 0x400, addressOf(bossStats));
    put<int>(bossStats, 0xe0, 100 ^ 0x1234);
}

static void setRoster(unsigned count, uint16_t id) {
    put<unsigned char>(layerData, 0x20, static_cast<unsigned char>(count));
    if (count) put<short>(layerData, 0x21, static_cast<short>(id));
}

// One eligible competitive scene: rule 1, primary authority, elapsed 16 ms at
// clock 1000, one Boss and one trapped hostile formal player 12 px away.
static void setupScene() {
    clearFixture();
    input.layer = layerData;
    input.game = gameData;
    input.constructed = gameData;
    input.generation = ++generationCounter;
    input.supported = true;
    input.practice = false;
    input.replay = false;

    put<int>(gameData, 4, 16);              // frame elapsed
    put<int>(gameData, 8, 1);               // active native scene
    put<uint32_t>(gameData, 0x10, 1);       // scene epoch
    put<uint32_t>(gameData, 0x4b48, 1000);  // engine/scene clock
    put<int>(ruleData, 8, 1);               // native rule 1
    put<uintptr_t>(gameData, 0x4ea4, addressOf(ruleData));
    put<uintptr_t>(gameData, 0x4b34, addressOf(authorityLocal));
    put<uintptr_t>(gameData, 0x4b40, addressOf(authorityLocal));
    put<uintptr_t>(layerData, 0x7d4, addressOf(gameData));

    setPlayer(contact::kPlayerVTable, 3, 112, 104, 1, 5);
    setBoss(bossData, contact::kNpcVTable, 30001, 100, 100, 0);
    setRoster(1, 3);
    actorTable[0] = addressOf(bossData);
    actorTable[1] = addressOf(playerData);
    put<uintptr_t>(gameData, 0x264c, addressOf(actorTable));
    put<uintptr_t>(gameData, 0x2650, addressOf(actorTable) + 2 * 4);
}

static unsigned runTick() {
    contactCalls = 0;
    contact::tick(input, &fakeContact);
    return contactCalls;
}

// Force a fresh scene identity so the 64 Hz boundary state starts clean.
static unsigned runFresh() {
    input.generation = ++generationCounter;
    return runTick();
}

static void testEligibleCall() {
    setupScene();
    CHECK(runTick() == 1);
    CHECK(lastListenerVTable == contact::kListenerVTable);
    CHECK(lastListenerGame == addressOf(gameData));
    CHECK(lastContactActor == addressOf(bossData));
    CHECK(contact::diagnostics().calls == 1);
}

static void testAuthority() {
    setupScene();
    put<uintptr_t>(gameData, 0x4b40, addressOf(ruleData));
    CHECK(runTick() == 0);
    setupScene();
    put<uintptr_t>(gameData, 0x4b34, 0);
    CHECK(runTick() == 0);
    setupScene();
    put<uintptr_t>(gameData, 0x4b40, 0);
    CHECK(runTick() == 0);
}

static void testRules() {
    setupScene();
    put<int>(ruleData, 8, 2);
    CHECK(runTick() == 1);
    setupScene();
    put<int>(ruleData, 8, 3);
    CHECK(runTick() == 0);
    setupScene();
    put<int>(ruleData, 8, 9);
    CHECK(runTick() == 0);
    // The NPC class is only a Boss candidate inside competitive rule 1/2.
    setupScene();
    put<int>(ruleData, 8, 9);
    CHECK(runTick() == 0);
    setupScene();
    put<uintptr_t>(gameData, 0x4ea4, 0);
    CHECK(runTick() == 0);
}

static void testPracticeAndSupport() {
    setupScene();
    input.practice = true;
    CHECK(runTick() == 0);
    setupScene();
    input.supported = false;
    CHECK(runTick() == 0);
    setupScene();
    input.replay = true;
    CHECK(runTick() == 0);
    setupScene();
    put<int>(gameData, 8, 2);
    CHECK(runTick() == 0);
}

static void testConstructedScene() {
    setupScene();
    input.constructed = bossData;
    CHECK(runTick() == 0);
    setupScene();
    input.generation = 0;
    CHECK(runTick() == 0);
    setupScene();
    put<uintptr_t>(layerData, 0x7d4, addressOf(ruleData));
    CHECK(runTick() == 0);
    setupScene();
    input.game = 0;
    CHECK(runTick() == 0);
}

static void testElapsedAndClockBoundary() {
    setupScene();
    put<int>(gameData, 4, 0);
    CHECK(runTick() == 0);
    setupScene();
    put<int>(gameData, 4, -16);
    CHECK(runTick() == 0);
    // No new 64 Hz boundary across the frame: nothing to compensate.
    setupScene();
    put<uint32_t>(gameData, 0x4b48, 1010);
    put<int>(gameData, 4, 10);
    CHECK(runTick() == 0);
    // One boundary crossing, then the same frame again is not a second pass.
    setupScene();
    CHECK(runTick() == 1);
    CHECK(runTick() == 0);
    // 4 ms frames: only the frames that cross 16 ms boundaries call.
    setupScene();
    put<uint32_t>(gameData, 0x4b48, 1000);
    put<int>(gameData, 4, 16);
    CHECK(runTick() == 1);
    unsigned calls = 0;
    for (unsigned now = 1004; now <= 1032; now += 4) {
        put<uint32_t>(gameData, 0x4b48, now);
        put<int>(gameData, 4, 4);
        calls += runTick();
    }
    CHECK(calls == 2);  // 1016 and 1032
}

static void testStrictRadius() {
    setupScene();
    put<float>(playerData, 0x338, 140.999f);
    CHECK(runFresh() == 1);
    setupScene();
    put<float>(playerData, 0x338, 141.0f);
    CHECK(runTick() == 0);
    setupScene();
    put<float>(playerData, 0x33c, 141.0f);
    CHECK(runTick() == 0);
    setupScene();
    put<float>(playerData, 0x33c, 140.999f);
    CHECK(runTick() == 1);
    setupScene();
    put<float>(playerData, 0x338, 59.0f);
    CHECK(runTick() == 0);
    setupScene();
    put<float>(playerData, 0x338, 59.5f);
    CHECK(runTick() == 1);
}

static void testTrappedState() {
    setupScene();
    put<int>(currentData, 8, 4);
    CHECK(runTick() == 0);
    setupScene();
    put<int>(currentData, 8, 6);
    CHECK(runTick() == 0);
    setupScene();
    put<int>(currentData, 8, 5);
    CHECK(runTick() == 1);
}

static void testTeam() {
    setupScene();
    put<unsigned char>(bossData, 0x395, 1);
    CHECK(runTick() == 0);
    setupScene();
    put<unsigned char>(bossData, 0x395, 2);
    CHECK(runTick() == 1);
}

static void testBossClasses() {
    // The proven competitive Boss class is a candidate.
    setupScene();
    put<uintptr_t>(bossData, 0, contact::kBossVTable);
    CHECK(runTick() == 1);
    // The real NPC class is a candidate only under the rule 1/2 gate.
    setupScene();
    put<uintptr_t>(bossData, 0, contact::kNpcVTable);
    CHECK(runTick() == 1);
    // A Boss-class actor outside the monster id range is not a Boss.
    setupScene();
    put<uintptr_t>(bossData, 0, contact::kBossVTable);
    put<uint16_t>(bossData, 0x328, 18117);
    CHECK(runTick() == 0);
    // Player actors are never Boss candidates, even with a monster id.
    setupScene();
    put<uintptr_t>(bossData, 0, contact::kPlayerVTable);
    put<uint16_t>(bossData, 0x328, 30001);
    CHECK(runTick() == 0);
    setupScene();
    put<uintptr_t>(bossData, 0, contact::kBasePlayerVTable);
    put<uint16_t>(bossData, 0x328, 30001);
    CHECK(runTick() == 0);
    // Non-Boss vtables in the actor table are ignored.
    setupScene();
    put<uintptr_t>(bossData, 0, 0x7a2198u);
    CHECK(runTick() == 0);
}

static void testRealPlayerIdentity() {
    // The base competitive player class is also a real player.
    setupScene();
    put<uintptr_t>(playerData, 0, contact::kBasePlayerVTable);
    CHECK(runTick() == 1);
    // Room membership, not the id bound: 18117 is a real observed id.
    setupScene();
    setPlayer(contact::kPlayerVTable, 18117, 112, 104, 1, 5);
    setRoster(1, 18117);
    CHECK(runTick() == 1);
    // The whole accepted player range ends at 19999, not at the room size.
    setupScene();
    setPlayer(contact::kPlayerVTable, 19999, 112, 104, 1, 5);
    setRoster(1, 19999);
    CHECK(runTick() == 1);
    // 20000 is the first Boss/NPC id and can never be a formal player.
    setupScene();
    setPlayer(contact::kPlayerVTable, 20000, 112, 104, 1, 5);
    setRoster(1, 20000);
    CHECK(runTick() == 0);
    // An NPC within the window is not a real trapped player.
    setupScene();
    put<uintptr_t>(playerData, 0, contact::kNpcVTable);
    put<uint16_t>(playerData, 0x328, 20001);
    CHECK(runTick() == 0);
    // A real player outside the room roster is not a real player.
    setupScene();
    setRoster(1, 4);
    CHECK(runTick() == 0);
    setupScene();
    setRoster(0, 0);
    CHECK(runTick() == 0);
}

static void testPerBossOnce() {
    setupScene();
    setBoss(boss2Data, contact::kBossVTable, 30002, 98, 102, 0);
    actorTable[2] = addressOf(boss2Data);
    put<uintptr_t>(gameData, 0x2650, addressOf(actorTable) + 3 * 4);
    CHECK(runTick() == 2);  // one call per distinct Boss
    setupScene();
    actorTable[2] = addressOf(bossData);  // duplicate roster entry
    put<uintptr_t>(gameData, 0x2650, addressOf(actorTable) + 3 * 4);
    CHECK(runTick() == 1);
    setupScene();
    setBoss(extraData, contact::kNpcVTable, 30003, 100, 100, 0);
    actorTable[2] = addressOf(extraData);
    put<uintptr_t>(gameData, 0x2650, addressOf(actorTable) + 3 * 4);
    CHECK(runTick() == 2);
}

static void testSameAddressRebuild() {
    setupScene();
    CHECK(runTick() == 1);
    CHECK(runTick() == 0);  // same frame/identity is throttled
    put<uint32_t>(gameData, 0x10, 2);  // rebuilt at the same address
    CHECK(runTick() == 1);
    CHECK(runTick() == 0);
    input.generation = ++generationCounter;  // new construction generation
    CHECK(runTick() == 1);
}

static void testNoRecursion() {
    setupScene();
    reentryArmed = true;
    CHECK(runTick() == 1);
    CHECK(reentryResult == false);
    CHECK(contactCalls == 1);
}

static void testTableMutationDuringContact() {
    // The original handler may remove actors. A snapshot must never cause
    // a second call on an actor no longer registered in the scene.
    setupScene();
    setBoss(boss2Data, contact::kBossVTable, 30002, 98, 102, 0);
    actorTable[2] = addressOf(boss2Data);
    put<uintptr_t>(gameData, 0x2650, addressOf(actorTable) + 3 * 4);
    clearTableOnContact = true;
    CHECK(runTick() == 1);
}
static void testDeadBoss() {
    setupScene();
    put<int>(bossStats, 0xe0, 0 ^ 0x1234);
    CHECK(runTick() == 0);
    setupScene();
    put<uintptr_t>(bossData, 0x400, 0);
    CHECK(runTick() == 0);
}

static void testBadActorTables() {
    setupScene();
    put<uintptr_t>(gameData, 0x264c, 0);
    put<uintptr_t>(gameData, 0x2650, 0);
    CHECK(runTick() == 0);
    setupScene();
    put<uintptr_t>(gameData, 0x2650, addressOf(actorTable) - 4);
    CHECK(runTick() == 0);
    setupScene();
    put<uintptr_t>(gameData, 0x2650, addressOf(actorTable) + (contact::kMaxActors + 1) * 4);
    CHECK(runTick() == 0);
    setupScene();
    actorTable[0] = 0;
    actorTable[1] = 0;
    actorTable[2] = addressOf(bossData);
    actorTable[3] = addressOf(playerData);
    put<uintptr_t>(gameData, 0x2650, addressOf(actorTable) + 4 * 4);
    CHECK(runTick() == 1);
}

static void testWorldOwnership() {
    setupScene();
    put<uintptr_t>(bossData, 0x3fc, addressOf(gameData) + 0x1310 + 0x40);
    CHECK(runTick() == 0);
    setupScene();
    put<uintptr_t>(playerData, 0x3fc, addressOf(gameData) + 0x1310 + 0x40);
    CHECK(runTick() == 0);
}

int main() {
    static_assert(sizeof(void*) == 4, "native fixture must be x86");
    testEligibleCall();
    testAuthority();
    testRules();
    testPracticeAndSupport();
    testConstructedScene();
    testElapsedAndClockBoundary();
    testStrictRadius();
    testTrappedState();
    testTeam();
    testBossClasses();
    testRealPlayerIdentity();
    testPerBossOnce();
    testSameAddressRebuild();
    testNoRecursion();
    testTableMutationDuringContact();
    testBadActorTables();
    testWorldOwnership();
    testDeadBoss();
    std::printf("checks=%u failures=%d\n", checks, failures);
    return failures ? 1 : 0;
}
