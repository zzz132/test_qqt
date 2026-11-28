#include <cassert>
#include <cstdio>
#define QQT_NPC_PREDICTION_TEST
#define QQT_GAMEPLAY_TEST
#include "features.cpp"

// Reserve the production vtable addresses inside this test executable's PE,
// before its CRT heaps can claim the low-address region. Production DLLs are
// unchanged. Both fixture runners must fix only this executable's image base:
// MSVC /BASE:0x400000 /DYNAMICBASE:NO /FIXED; MinGW --image-base,0x400000
// --disable-dynamicbase. MSVC's ASLR/relocation switches must be linker arguments.
// Reserving a section alone is insufficient: ASLR relocates the arena while
// the production vtable addresses below remain absolute.
#if defined(_MSC_VER) && !defined(__clang__)
#pragma section(".qqtfixture", read, write)
__declspec(allocate(".qqtfixture")) static unsigned char clockFixtureArena[0x470000];
#else
// LLD places orphan sections after the large zero-initialized fixture data.
// Keep this initialized arena before .bss so 0x7Axxxx remains inside it.
__attribute__((section(".data"), used)) static unsigned char clockFixtureArena[0x470000] = {1};
#endif
static unsigned clockThroughVirtualSlot(void* rule) {
    const auto table = field<uintptr_t>(rule, 0);
    using Limit = unsigned (__thiscall*)(void*);
    return reinterpret_cast<Limit>(*reinterpret_cast<uintptr_t*>(table + 0x24))(rule);
}
static void prepareFootballClockVirtualSlots() {
    const auto start = reinterpret_cast<uintptr_t>(clockFixtureArena);
    for (const auto& entry : practiceRuleLimits) {
        assert(entry.table + 0x24 >= start && entry.table + 0x28 <= start + sizeof(clockFixtureArena));
        *reinterpret_cast<uintptr_t*>(entry.table + 0x24) = entry.original;
    }
    const auto before = supported;
    supported = false;
    assert(!installFootballClock());
    supported = true;
    *reinterpret_cast<uintptr_t*>(0x7a4520) = 0x12345678;
    assert(!installFootballClock() && *reinterpret_cast<uintptr_t*>(0x7a4520) == 0x12345678);
    *reinterpret_cast<uintptr_t*>(0x7a4520) = 0x5f4d51;
    assert(installFootballClock());
    assert(*reinterpret_cast<uintptr_t*>(0x7a4520) == reinterpret_cast<uintptr_t>(&practiceLimit));
    assert(installFootballClock());
    // The independent soccer slot must also be accepted by the old practice
    // installer; it must not make that initializer fail or lose the clock.
    assert(installPracticeLimits());
    for (const auto& entry : practiceRuleLimits)
        assert(*reinterpret_cast<uintptr_t*>(entry.table + 0x24) == reinterpret_cast<uintptr_t>(&practiceLimit));
    supported = before;
}

static unsigned char scene[0x4000], mapData[0x3700], beginData[0x5ae], actor[0x800];
static unsigned char gameData[0x5200], ruleData[0x20], bubbleData[0x50];
static unsigned char bubbleFactoryData[8];
static unsigned bubbleFactoryStyle, bubbleFactoryEffect, bubbleFactoryColor;
static unsigned char bossStats[0x400];
static unsigned originalBossDrops;
static unsigned originalBossDropEvents;
static unsigned originalBossDeaths;
static unsigned unexpectedDeathPoints;
static bool omitNativeDeathPoints;
static const uint32_t* nativeDeathFixture;
static unsigned nativeDeathFixtureCount;
static unsigned originalDeathEvents, clearedSceneItems, periodicDispatchCalls, receivedDispatches;
static bool bossIsLocalOwner;
static unsigned char sceneCell[0x20], emptySceneCell[0x20], scenePickup[0x20],
    secondScenePickup[0x20], hiddenScenePickup[0x20], preservedScenePickup[0x20], mapPickupElement[0x60];
static void* sceneCellItems[4];
static void* firstPickupSeenByWalk = nullptr;
static unsigned walkCalls, mapPickupCalls;
static int itemTargetNativeResult = 1;
static uint8_t visibilitySeenByWalk, secondVisibilitySeenByWalk;
struct BossTestOutput { uint32_t ids[16] = {}; unsigned count = 0; };
static unsigned lastEntry, baseCalls, generated, spawns;
// Optional address models for the separately compiled Bun x86 fixture.
// Production native resolution and this runner's default cases are unchanged.
static uintptr_t (*gameplayAddressOverride)(uintptr_t) = nullptr;
static unsigned decodedObjectiveError;
static int movedSpeed, movedRow, movedCol;
static float actorX, actorY;
static void* expectedItems;
static unsigned spawnA[16], spawnB[16];
static unsigned spawnCellCalls;
static unsigned char stoneSprite[0x330], stoneCloth[0x20];
static void* stoneClothMethods[9];
static unsigned stoneClothDraws;
static unsigned practiceGrantedItems, practiceHudRefreshes;

static void __thiscall practiceAddItemStub(void*, int item, int count, int duration) {
    assert(std::find(std::begin(practiceItems), std::end(practiceItems), item) != std::end(practiceItems));
    assert(count == 999 && duration == -1);
    ++practiceGrantedItems;
}

static void __thiscall practiceHudStub(void* player) {
    assert(field<unsigned char>(player, 0x475) == 1);
    ++practiceHudRefreshes;
}

static void testPracticeStartingItems() {
    unsigned char player[0x600] = {}, stats[0x400] = {}, owner = 0;
    field<void*>(player, 0x400) = stats;
    field<void*>(player, 0x3fc) = &owner;
    // Items obtained from the map stay in the native inventory. The practice
    // policy must skip its bonus, rather than clearing the player's inventory.
    field<unsigned>(stats, 0x10) = 7;
    practiceAdventure = true;
    practiceItemPlayer = practiceItemSyncedPlayer = nullptr;
    grantPracticeItems(player);
    refreshPracticeItemHud(player);
    assert(practiceGrantedItems == 0 && practiceHudRefreshes == 0);
    assert(field<unsigned>(stats, 0x10) == 7 && practiceItemPlayer == nullptr);
    // A previous practice actor address must not re-enable adventure bonuses.
    practiceItemPlayer = player;
    refreshPracticeItemHud(player);
    assert(practiceHudRefreshes == 0);

    practiceAdventure = false;
    practiceItemPlayer = practiceItemSyncedPlayer = nullptr;
    grantPracticeItems(player);
    refreshPracticeItemHud(player);
    grantPracticeItems(player);
    refreshPracticeItemHud(player);
    assert(practiceGrantedItems == 5 && practiceHudRefreshes == 1);
    assert(field<unsigned>(stats, 0x10) == 7);

    practiceAdventure = true;
    practiceItemPlayer = practiceItemSyncedPlayer = nullptr;
    grantPracticeItems(nullptr);
    grantPracticeItems(player);
    assert(practiceGrantedItems == 5 && practiceItemPlayer == nullptr);
    assert(field<unsigned>(stats, 0x10) == 7);
    practiceAdventure = false;
    practiceItemPlayer = practiceItemSyncedPlayer = nullptr;
    std::puts("PASS: adventure practice grants no starting items; competitive bonus and map inventory retained");
}

static void testAdventureRetryScope() {
    const bool beforeSupported = supported;
    supported = true;
    field<void*>(clientLayer(), 0x7d4) = gameData;
    field<unsigned char>(clientLayer(), 0x56f04) = 0;
    field<void*>(gameData, 0x4ea4) = ruleData;
    field<int>(gameData, 8) = 1;
    field<uintptr_t>(ruleData, 0) = 0x7a429c;
    assert(realAdventureRetryGame(gameData));
    supported = false;
    assert(!realAdventureRetryGame(gameData));
    supported = true;
    field<unsigned char>(clientLayer(), 0x56f04) = 1;
    assert(!realAdventureRetryGame(gameData));
    field<unsigned char>(clientLayer(), 0x56f04) = 0;
    field<int>(gameData, 8) = 2;
    assert(!realAdventureRetryGame(gameData));
    field<int>(gameData, 8) = 1;
    field<uintptr_t>(ruleData, 0) = 0x7a37f0;
    assert(!realAdventureRetryGame(gameData));
    field<uintptr_t>(ruleData, 0) = 0x7a429c;
    field<void*>(clientLayer(), 0x7d4) = nullptr;
    assert(!realAdventureRetryGame(gameData) && !realAdventureRetryGame(nullptr));
    field<void*>(gameData, 0x4ea4) = nullptr;
    field<int>(gameData, 8) = 0;
    field<uintptr_t>(ruleData, 0) = 0;
    supported = beforeSupported;
    std::puts("PASS: early UDP retry scope excludes practice, competitive, finished and stale scenes");
}

static void __thiscall stoneClothDrawStub(void* component) {
    assert(component == stoneCloth);
    ++stoneClothDraws;
}

static void* __thiscall bubbleFactoryStub(void* factory, unsigned style,
                                         unsigned effect, unsigned color) {
    assert(factory == bubbleFactoryData);
    bubbleFactoryStyle = style;
    bubbleFactoryEffect = effect;
    bubbleFactoryColor = color;
    field<unsigned>(bubbleData, 4) = style;
    field<unsigned>(bubbleData, 8) = effect;
    field<unsigned>(bubbleData, 0x0c) = color;
    return bubbleData;
}

static void testBubbleAppearanceReplacement() {
    bubbleAppearanceInstalled = true;
    appearance = 1;
    assert(createLocalPlayerBubble(bubbleFactoryData, nullptr, 218, 5, 4) == bubbleData);
    assert(bubbleFactoryStyle == defaultBubbleAppearance);
    assert(bubbleFactoryEffect == 0 && bubbleFactoryColor == 0);
    assert(field<unsigned>(bubbleData, 4) == 218);
    assert(field<unsigned>(bubbleData, 8) == 5 && field<unsigned>(bubbleData, 0x0c) == 4);

    hideReceivedPlayerBubble = false;
    assert(createRemotePlayerBubble(bubbleFactoryData, nullptr, 12, 3, 2) == bubbleData);
    assert(bubbleFactoryStyle == 12 && bubbleFactoryEffect == 3 && bubbleFactoryColor == 2);
    assert(field<unsigned>(bubbleData, 4) == 12);
    assert(field<unsigned>(bubbleData, 8) == 3 && field<unsigned>(bubbleData, 0x0c) == 2);

    hideReceivedPlayerBubble = true;
    assert(createRemotePlayerBubble(bubbleFactoryData, nullptr, 218, 5, 4) == bubbleData);
    assert(bubbleFactoryStyle == defaultBubbleAppearance);
    assert(bubbleFactoryEffect == 0 && bubbleFactoryColor == 0);
    assert(field<unsigned>(bubbleData, 4) == 218);
    assert(field<unsigned>(bubbleData, 8) == 5 && field<unsigned>(bubbleData, 0x0c) == 4);

    appearance = 0;
    bubbleAppearanceInstalled = false;
    hideReceivedPlayerBubble = false;
}

static void testDirectStoneClothDrawing() {
    memset(stoneSprite, 0, sizeof(stoneSprite));
    memset(stoneCloth, 0, sizeof(stoneCloth));
    memset(stoneClothMethods, 0, sizeof(stoneClothMethods));
    stoneClothMethods[8] = reinterpret_cast<void*>(&stoneClothDrawStub);
    field<void**>(stoneCloth, 0) = stoneClothMethods;
    field<void*>(stoneSprite, 0x278 + 13 * 4) = stoneCloth;
    field<int>(stoneSprite, 0x268) = 3;

    drawCharacter(stoneSprite, nullptr);
    drawCharacter(stoneSprite, nullptr);

    assert(stoneClothDraws == 2);
    for (const auto& entry : plain) assert(!entry.sprite);
}

static unsigned char __thiscall spawnStub(void* s, void* b, void* m) {
    assert(s == scene && b == beginData && m == mapData);
    field<void*>(s, 0x3828) = actor;
    field<void*>(s, 0x3804) = spawnA;
    const bool solo = inPractice() && !practiceAdventure;
    const unsigned count = solo ? field<unsigned>(m, 0x363c) : 8;
    if (solo) {
        // The native constructor now places and registers the single actor
        // while group B is hidden. Post-construction movement is forbidden.
        assert(field<unsigned>(m, 0x3660) == 0);
        assert(field<unsigned>(m, 0x24) == unsigned(practiceNativeRule));
        assert(field<unsigned char>(b, 0x16) == 1);
        memcpy(spawnA, static_cast<unsigned char*>(m) + 0x3640, count * 4);
        movedRow = field<short>(m, 0x3640);
        movedCol = field<short>(m, 0x3642);
        actorX = float(movedCol * 40 + 20);
        actorY = float(movedRow * 40 + 20);
    }
    field<void*>(s, 0x3808) = spawnA + count;
    field<void*>(s, 0x380c) = spawnA + 16;
    field<void*>(s, 0x3814) = spawnB;
    field<void*>(s, 0x3818) = spawnB;
    field<void*>(s, 0x381c) = spawnB + 16;
    ++spawns;
    return 1;
}
static void __thiscall spawnCellsStub(void* m, void* out) {
    assert(m == mapData);
    const bool a = out == scene + 0x3800;
    assert(a || out == scene + 0x3810);
    assert(field<void*>(out, 4) == field<void*>(out, 8));
    assert(field<void*>(out, 12) == (a ? spawnA : spawnB) + 16);
    const unsigned count = field<unsigned>(m, a ? 0x363c : 0x3660);
    memcpy(field<void*>(out, 4), static_cast<unsigned char*>(m) + (a ? 0x3640 : 0x3664), count * 4);
    field<unsigned*>(out, 8) = field<unsigned*>(out, 4) + count;
    ++spawnCellCalls;
}
static unsigned char __thiscall basesStub(void* s, void* b, void* m) {
    assert(s == scene && m == mapData);
    assert(field<unsigned char>(b, 0x12) == 2);
    assert(field<unsigned char>(b, 0x16) == 1);
    assert(field<unsigned char>(b, 0x5f) == 2);
    assert(field<unsigned>(m, 0x3688) == 0x00080002); // original base cell
    ++baseCalls;
    return 1;
}
static void __thiscall cellStub(void* p, int row, int col) {
    assert(p == actor);
    movedRow = row; movedCol = col;
}
static void __thiscall positionStub(void* p, float x, float y) {
    assert(p == actor);
    actorX = x; actorY = y;
}
static void __thiscall itemsStub(void* m, int players, int count, void* items, void* out) {
    assert(m == mapData && players == 1 && count == 3 && items == expectedItems && out == actor);
    assert(field<unsigned char>(clientLayer(), 0x56f04) == 0);
    ++generated;
}
static unsigned char __thiscall decodeMapStub(void* map, const char*) {
    assert(map == mapData && !inPractice());
    assert(field<uint32_t>(gameData, 0x20) == practiceRecipe.seed);
    assert(field<uint32_t>(clientLayer(), 0x1a) == practiceRecipe.seed);
    for (unsigned offset = 0x3684; offset < 0x36a8; ++offset)
        assert(field<unsigned char>(map, offset) == 0);
    field<unsigned>(map, 0x24) = practiceRecipe.rule;
    // The actual decoder only writes objective metadata for these rules.
    if (practiceRecipe.rule == 3 || practiceRecipe.rule == 6 ||
        practiceRecipe.rule == 7 || practiceRecipe.rule == 13) {
        field<unsigned>(map, 0x3684) = practiceRecipe.objectiveCount;
        std::memcpy(static_cast<unsigned char*>(map) + 0x3688, practiceRecipe.objectives, practiceRecipe.objectiveCount * 4);
    }
    if (decodedObjectiveError == 1) ++field<unsigned>(map, 0x3684);
    if (decodedObjectiveError == 2) ++field<uint16_t>(map, 0x3688);
    return 1;
}
static unsigned __thiscall limitStub(void* rule) {
    assert(!inPractice());
    const uintptr_t table = field<uintptr_t>(rule, 0);
    if (table == 0x7a429c) return field<unsigned>(rule, 0x14);
    return table == 0x7a4464 || table == 0x7a4418 ? 180000U : 240000U;
}
static void testFootballBossRoundLimit() {
    prepareFootballClockVirtualSlots();
    unsigned char onlineGame[0x5200] = {}, onlineRule[0x20] = {}, otherRule[0x20] = {};
    void* savedGame = field<void*>(clientLayer(), 0x7d4);
    const auto savedPractice = field<unsigned char>(clientLayer(), 0x56f04);
    const bool savedSupported = supported;
    supported = true;
    field<unsigned char>(clientLayer(), 0x56f04) = 0;
    field<void*>(clientLayer(), 0x7d4) = onlineGame;
    field<void*>(onlineGame, 0x4ea4) = onlineRule;
    field<uintptr_t>(onlineRule, 0) = 0x7a44fc;
    field<void*>(onlineRule, 4) = onlineGame;
    field<int>(onlineRule, 8) = 2;
    for (unsigned map : {701U, 702U}) {
        field<unsigned>(onlineGame, 0x18) = map;
        // Reused game/rule allocations, ordinary match between two Boss rounds.
        for (unsigned marker : {270000U, 240000U, 270000U, 0U, 269999U, 270001U}) {
            field<unsigned>(onlineGame, 0x5be) = marker;
            assert(clockThroughVirtualSlot(onlineRule) == (marker == 270000 ? 270000U : 240000U));
        }
    }
    field<unsigned>(onlineGame, 0x5be) = 270000;
    for (unsigned map : {0U, 700U, 703U, 1001U, 1601U}) {
        field<unsigned>(onlineGame, 0x18) = map;
        assert(clockThroughVirtualSlot(onlineRule) == 240000);
    }
    field<unsigned>(onlineGame, 0x18) = 701;
    for (int rule : {0, 1, 3, 12, 13}) {
        field<int>(onlineRule, 8) = rule;
        assert(clockThroughVirtualSlot(onlineRule) == 240000);
    }
    field<int>(onlineRule, 8) = 2;
    field<void*>(onlineRule, 4) = nullptr;
    assert(clockThroughVirtualSlot(onlineRule) == 240000);
    field<void*>(onlineRule, 4) = onlineGame;
    field<void*>(clientLayer(), 0x7d4) = nullptr;
    assert(clockThroughVirtualSlot(onlineRule) == 240000);
    field<void*>(clientLayer(), 0x7d4) = onlineGame;
    field<void*>(onlineGame, 0x4ea4) = otherRule;
    assert(clockThroughVirtualSlot(onlineRule) == 240000);
    field<void*>(onlineGame, 0x4ea4) = onlineRule;
    supported = false;
    assert(clockThroughVirtualSlot(onlineRule) == 240000);
    supported = true;
    field<unsigned char>(clientLayer(), 0x56f04) = 1;
    assert(clockThroughVirtualSlot(onlineRule) == 0x7fffffffU);
    field<unsigned char>(clientLayer(), 0x56f04) = 0;
    // A matching marker cannot override another vtable, PVE or short rules.
    for (const auto& entry : practiceRuleLimits) {
        if (entry.table == 0x7a44fc) continue;
        field<uintptr_t>(onlineRule, 0) = entry.table;
        field<unsigned>(onlineRule, 0x14) = 1500;
        const unsigned expected = entry.table == 0x7a429c ? 1500U :
            entry.table == 0x7a4464 || entry.table == 0x7a4418 ? 180000U : 240000U;
        assert(clockThroughVirtualSlot(onlineRule) == expected && lastEntry == entry.original);
    }
    field<void*>(clientLayer(), 0x7d4) = savedGame;
    field<unsigned char>(clientLayer(), 0x56f04) = savedPractice;
    supported = savedSupported;
    std::puts("PASS: installed soccer timer virtual slots, standalone/old-practice compatibility, repeated matches, owner guards and native fallbacks");
}
static void __thiscall moveStub(void* m, void* b, int row, int col, int speed, int wrap) {
    assert(m == scene && b == bubbleData && row == 7 && col == 12 && wrap == 0);
    movedSpeed = speed;
}
static void __thiscall originalBossDropStub(void*, void*, void*) { ++originalBossDrops; }
static void __thiscall originalBossDeathStub(void*, void* source, void* output) {
    ++originalBossDeaths;
    if (nativeDeathFixture) {
        auto* end = field<uint32_t*>(output, 8);
        assert(end + nativeDeathFixtureCount <= field<uint32_t*>(output, 12));
        std::copy_n(nativeDeathFixture, nativeDeathFixtureCount, end);
        field<uint32_t*>(output, 8) = end + nativeDeathFixtureCount;
        return;
    }
    void* stats = field<void*>(source, 0x400);
    auto* normal = field<BossDropEntry*>(stats, 0x2dc);
    auto* death = field<BossDropEntry*>(stats, 0x2cc);
    assert(normal[0].id == 88 && normal[0].count == 0);
    assert(death[0].id == 88);
    // Native 0x5f4b16 receives the vector itself: +4 begin, +8 end, +12 capacity.
    void* vector = output;
    auto* end = field<uint32_t*>(vector, 8);
    for (unsigned index = 0; index < 50; ++index) *end++ = 1 + index % 3;
    if (!omitNativeDeathPoints)
        for (unsigned index = 0; index < death[0].count; ++index) *end++ = 88;
    for (unsigned index = 0; index < unexpectedDeathPoints; ++index) *end++ = 88;
    for (unsigned index = 0; index < 25; ++index) *end++ = 403;
    field<uint32_t*>(vector, 8) = end;
}
static void __thiscall originalBossDropEventStub(void*, int schema, short* drop) {
    assert(schema == 0x116b && drop[0] == 30001);
    ++originalBossDropEvents;
}
static void __thiscall originalDeathEventStub(void*, int schema, short* death) {
    assert(schema == 0x0fa7);
    if (death[0] == 30001) assert(clearedSceneItems == 2);
    ++originalDeathEvents;
}
static unsigned char __thiscall periodicDispatchStub(void* dispatcher) {
    assert(dispatcher == gameData + 0x4418);
    ++periodicDispatchCalls;
    return 1;
}
static void __thiscall receivedDispatchStub(void*, int schema, short*) {
    assert(schema == 0x0fae);
    ++receivedDispatches;
}
static bool __thiscall bossOwnerStub(void* manager, uint16_t id) {
    assert(manager == gameData + 0x1310 && id == 30001);
    return bossIsLocalOwner;
}
static void* __thiscall bossActorStub(void* manager, uint16_t id) {
    assert(manager == gameData + 0x1310 && id == 30001);
    return actor;
}
static unsigned __thiscall bossHealthStub(void* stats) {
    assert(stats == bossStats);
    return field<unsigned>(stats, 0xe0);
}
static void __thiscall bossAppendStub(void* output, BossDropEntry* item) {
    auto& result = *static_cast<BossTestOutput*>(output);
    assert(result.count < 16);
    result.ids[result.count++] = item->id;
}
static void* __thiscall sceneCellStub(void* map, int row, int col) {
    assert(map == gameData + 0x2220 || map == gameData + 0xf10);
    return row == 3 && col == 2 ? sceneCell : emptySceneCell;
}
static void __thiscall bossInsertStub(void* vector, uint32_t* position,
                                     unsigned count, const uint32_t* value) {
    auto* end = field<uint32_t*>(vector, 8);
    assert(position == end && end + count <= field<uint32_t*>(vector, 12));
    for (unsigned index = 0; index < count; ++index) end[index] = *value;
    field<uint32_t*>(vector, 8) = end + count;
}
static void __thiscall removeSceneItemStub(void* map, void* item) {
    assert(map == gameData + 0x2220);
    auto** begin = field<void**>(sceneCell, 4);
    auto** end = field<void**>(sceneCell, 8);
    auto** at = std::find(begin, end, item);
    assert(at != end);
    std::move(at + 1, end, at);
    field<void**>(sceneCell, 8) = end - 1;
    ++clearedSceneItems;
}
static int __thiscall itemTargetStub(void*, int row, int col) {
    assert(row == 3 && col == 2);
    return itemTargetNativeResult;
}
static void* __thiscall mapPickupLookupStub(void* map, int row, int col) {
    assert(map == gameData + 0x4e30 && row == 3 && col == 2);
    return mapPickupElement;
}
static void __thiscall mapPickupStub(void*, void*) { ++mapPickupCalls; }
static void __thiscall walkPickupStub(void* listener, void* owner) {
    ++walkCalls;
    auto** first = field<void**>(sceneCell, 4);
    firstPickupSeenByWalk = first != field<void**>(sceneCell, 8) ? *first : nullptr;
    visibilitySeenByWalk = field<uint8_t>(scenePickup, 0x18);
    secondVisibilitySeenByWalk = field<uint8_t>(secondScenePickup, 0x18);
    bossMapPickup(listener, nullptr, owner);
}
static unsigned activityBirdCopies=0,activityBirdStarts=0,activityBirdTicks=0,activityRecycles=0;
static std::vector<uint32_t> activityBirdItems;
static std::vector<std::string> activityCommands;
static bool activitySendStub(int inRoom,const char* command) {
    assert(inRoom==1);activityCommands.emplace_back(command);return true;
}
static void __thiscall activityCopyStub(void* dispatcher,int count,const void* data) {
    assert(dispatcher==gameData+0x4418);++activityBirdCopies;activityBirdItems.clear();
    for(int i=0;i<count;++i)activityBirdItems.push_back(field<uint32_t>(const_cast<void*>(data),unsigned(i)*6));
}
static void __thiscall activityStartStub(void* dispatcher) {++activityBirdStarts;field<uint8_t>(dispatcher,4)=1;}
static void __thiscall activityTickStub(void* dispatcher,int elapsed) {assert(elapsed>0);++activityBirdTicks;field<uint8_t>(dispatcher,4)=0;}
static void __thiscall activityRecycleStub(void*,uint32_t id) {assert(id==1);++activityRecycles;}
static bool activityVisibleFixtureFlag=false;
static bool activityVisibleFixture(uint32_t id,uint8_t row,uint8_t col) {
    assert(id==32005&&row==3&&(col==2||col==3));return activityVisibleFixtureFlag;
}
static unsigned char activityFactoryObject[0x34]{};
static unsigned char activityFactoryImage[0x30]{},activityFactoryAnimation[0x48]{},activityFactoryStanding[0x48]{};
static bool activityFactoryHasSprite=true,activityFactoryInitOK=true;
static unsigned activityFactoryDeletes=0,activityFactoryOriginalCalls=0;
static uint32_t activityFactoryVisualID=0;
static void __thiscall activityFactoryDelete(void* object,unsigned freeMemory) {assert(object==activityFactoryObject&&freeMemory==1);++activityFactoryDeletes;}
static bool __thiscall activityFactoryInit(void* object) {
    assert(object==activityFactoryObject);
    field<uintptr_t>(activityFactoryImage,0)=0x7a22e0;
    field<void*>(activityFactoryImage,4)=activityFactoryAnimation;
    field<uintptr_t>(activityFactoryAnimation,0)=0x79725c;
    field<int32_t>(activityFactoryAnimation,0x20)=270;
    field<void*>(activityFactoryAnimation,0x44)=activityFactoryStanding;
    field<uintptr_t>(activityFactoryStanding,0)=0x79a63c;
    field<int32_t>(activityFactoryStanding,0x18)=300;
    field<void*>(object,8)=activityFactoryHasSprite?activityFactoryImage:nullptr;
    return activityFactoryInitOK;
}
static bool __thiscall activityFactoryProof(void*) {return false;}
static uintptr_t activityFactoryTable[13]={reinterpret_cast<uintptr_t>(&activityFactoryDelete),reinterpret_cast<uintptr_t>(&activityFactoryInit),0,0x5ccc77,0,0,0,reinterpret_cast<uintptr_t>(&activityFactoryProof)};
static void __thiscall centeredPickupDrawStub(void* object) {
    assert(object==activityFactoryObject);
    const bool star=field<uint32_t>(object,0x0c)==32738;
    assert(field<int>(activityFactoryImage,0x1c)==(star?0:6)&&field<int>(activityFactoryImage,0x20)==(star?9:27));
    if(field<uint8_t>(object,0x18)==1) {
        assert(field<int>(activityFactoryImage,0x14)==300);
        assert(field<int>(activityFactoryImage,0x18)==260);
    }
    assert(field<uintptr_t>(activityFactoryImage,0)==0x7a22e0);
}
static void* __cdecl activityFactoryAllocate(unsigned size) {assert(size==0x34);std::memset(activityFactoryObject,0,sizeof(activityFactoryObject));return activityFactoryObject;}
static void* __thiscall activityFactoryConstruct(void* object,uint32_t id) {activityFactoryVisualID=id;field<uintptr_t*>(object,0)=activityFactoryTable;field<uint32_t>(object,0x0c)=id;return object;}
static void* __thiscall activityFactoryOriginal(void*,uint32_t id,uint32_t argument) {
    ++activityFactoryOriginalCalls;
    if(id>=28001&&id<=28087) {
        activityFactoryAllocate(0x34);activityFactoryConstruct(activityFactoryObject,id);
        activityFactoryInit(activityFactoryObject);return activityFactoryObject;
    }
    assert(id==1&&argument==7);return secondScenePickup;
}
static unsigned activityGroundPositions=0,activityGroundAdds=0,activityGroundAnimations=0;
static void __thiscall activityGroundPositionStub(void* object,short row,short col){assert(object==activityFactoryObject&&row>=0&&row<40&&col>=0&&col<40);++activityGroundPositions;}
static void __thiscall activityGroundAddStub(void* map,void* object){assert(map==gameData+0x2220&&object==activityFactoryObject);++activityGroundAdds;}
static void __thiscall activityGroundAnimateStub(void* map,void* object,short row,short col,int ms,int flag){assert(map==gameData+0x2220&&object==activityFactoryObject&&row>=0&&row<40&&col>=0&&col<40&&ms==400&&flag==0);++activityGroundAnimations;}
static bool activityLandingBlocked=false;
static unsigned __thiscall activityLandingTileStub(void*,int,int){return activityLandingBlocked;}
static void* __thiscall activityLandingBombStub(void*,int,int){return nullptr;}
static uintptr_t gameplayTestAddress(uintptr_t address) {
    lastEntry = unsigned(address);
    if (gameplayAddressOverride) {
        const auto replacement=gameplayAddressOverride(address);
        if (replacement) return replacement;
    }
    switch (address) {
    case 0x5b653f: case 0x5b68d3: return reinterpret_cast<uintptr_t>(&spawnStub);
    case 0x5b748f: case 0x5b720c: case 0x5b7355: case 0x5b75c9:
        return reinterpret_cast<uintptr_t>(&basesStub);
    case 0x5c1b2a: case 0x5c1b71: return reinterpret_cast<uintptr_t>(&spawnCellsStub);
    case 0x5ad5e1: return reinterpret_cast<uintptr_t>(&cellStub);
    case 0x5ad322: return reinterpret_cast<uintptr_t>(&positionStub);
    case 0x5c2ce7: return reinterpret_cast<uintptr_t>(&itemsStub);
    case 0x87c386: return reinterpret_cast<uintptr_t>(&decodeMapStub);
    case 0x5f4d51: case 0x60b3e7: case 0x60b1d9: case 0x6094d6:
        return reinterpret_cast<uintptr_t>(&limitStub);
    case 0x5d3c1d: return reinterpret_cast<uintptr_t>(&moveStub);
    case 0x5f4a7a: return reinterpret_cast<uintptr_t>(&originalBossDropStub);
    case 0x5f4b16: return reinterpret_cast<uintptr_t>(&originalBossDeathStub);
    case 0x5fd837: return reinterpret_cast<uintptr_t>(&originalBossDropEventStub);
    case 0x534ad0: return reinterpret_cast<uintptr_t>(&bossOwnerStub);
    case 0x5a287f: return reinterpret_cast<uintptr_t>(&bossActorStub);
    case 0x5aa8e8: return reinterpret_cast<uintptr_t>(&bossHealthStub);
    case 0x5e2c48: return reinterpret_cast<uintptr_t>(&bossAppendStub);
    case 0x5e2d3b: return reinterpret_cast<uintptr_t>(&bossInsertStub);
    case 0x60c357: return reinterpret_cast<uintptr_t>(&walkPickupStub);
    case 0x60c518: return reinterpret_cast<uintptr_t>(&mapPickupStub);
    case 0x5e24b6: return reinterpret_cast<uintptr_t>(&activityCopyStub);
    case 0x5e24ef: return reinterpret_cast<uintptr_t>(&activityStartStub);
    case 0x5e259d: return reinterpret_cast<uintptr_t>(&activityTickStub);
    case 0x5c45e2: return reinterpret_cast<uintptr_t>(&activityFactoryAllocate);
    case 0x5ce720: return reinterpret_cast<uintptr_t>(&activityFactoryConstruct);
    case 0x5ccc77: return reinterpret_cast<uintptr_t>(&centeredPickupDrawStub);
    case 0x5d9b59: return reinterpret_cast<uintptr_t>(&sceneCellStub);
    case 0x5d865c: return reinterpret_cast<uintptr_t>(&activityLandingTileStub);
    case 0x5d3bd3: return reinterpret_cast<uintptr_t>(&activityLandingBombStub);
    case 0x5cce0a: return reinterpret_cast<uintptr_t>(&activityGroundPositionStub);
    case 0x5d9a79: return reinterpret_cast<uintptr_t>(&activityGroundAddStub);
    case 0x5d9bbf: return reinterpret_cast<uintptr_t>(&activityGroundAnimateStub);
    case 0x5d9a97: return reinterpret_cast<uintptr_t>(&removeSceneItemStub);
    case 0x606606: return reinterpret_cast<uintptr_t>(&originalDeathEventStub);
    case 0x5e280c: return reinterpret_cast<uintptr_t>(&periodicDispatchStub);
    case 0x603f01: return reinterpret_cast<uintptr_t>(&receivedDispatchStub);
    case 0x5b275e: return reinterpret_cast<uintptr_t>(&itemTargetStub);
    case 0x5dbd54: return reinterpret_cast<uintptr_t>(&mapPickupLookupStub);
    case 0x5cc58f: return reinterpret_cast<uintptr_t>(&bubbleFactoryStub);
    case 0x5a9e83: return reinterpret_cast<uintptr_t>(&practiceAddItemStub);
    case 0x5ac43d: return reinterpret_cast<uintptr_t>(&practiceHudStub);
    default:
        std::fprintf(stderr,"Unexpected native fixture entry: 0x%08x\n",unsigned(address));
        assert(false);
        return 0;
    }
}

static void testUniversalBossDeathLimit() {
    auto* normalBefore = field<BossDropEntry*>(bossStats, 0x2dc);
    auto* normalEndBefore = field<BossDropEntry*>(bossStats, 0x2e0);
    auto* deathBefore = field<BossDropEntry*>(bossStats, 0x2cc);
    auto* deathEndBefore = field<BossDropEntry*>(bossStats, 0x2d0);
    BossDropEntry smallNormal[] = {{86, 9, 0}};
    BossDropEntry smallDeath[] = {{82, 36, 0}, {87, 36, 0}};
    BossDropEntry largeNormal[] = {{88, 9, 0}, {82, 0, 0}};
    BossDropEntry largeDeath[] = {{88, 16, 0}};
    uint32_t deathItems[512] = {}, items[512] = {};
    unsigned char vector[16] = {};
    nativeDeathFixture = deathItems;
    field<uint32_t*>(vector, 4) = items;
    field<uint32_t*>(vector, 12) = items + 512;
    for (int rule : {1, 2}) {
        field<int>(ruleData, 8) = rule;
        field<BossDropEntry*>(bossStats, 0x2dc) = smallNormal;
        field<BossDropEntry*>(bossStats, 0x2e0) = smallNormal + 1;
        field<BossDropEntry*>(bossStats, 0x2cc) = smallDeath;
        field<BossDropEntry*>(bossStats, 0x2d0) = smallDeath + 2;
        field<unsigned>(gameData, 0x18) = 11; // Water11, five-HP sailor.
        for (unsigned count : {0U, 1U, 63U, 64U, 65U, 78U, 96U, 300U}) {
            // Currency/outfit-only drops cannot be fixed by removing +1 items.
            const uint32_t rewards[] = {82, 87, 403};
            for (unsigned i = 0; i < count; ++i) deathItems[i] = rewards[i % 3];
            nativeDeathFixtureCount = count;
            field<uint32_t*>(vector, 8) = items;
            bossDeathWithinWireLimit(ruleData, nullptr, actor, vector);
            const unsigned expected = std::min(count, 64U);
            assert(field<uint32_t*>(vector, 8) == items + expected);
            assert(std::equal(items, items + expected, deathItems));
            assert(smallNormal[0].count == 9);
            assert(smallDeath[0].count == 36 && smallDeath[1].count == 36);
        }
        // Recycle basic attributes before cutting any other native reward.
        std::fill_n(deathItems, 50, 1U);
        std::fill_n(deathItems + 50, 30, 403U);
        nativeDeathFixtureCount = 80;
        field<uint32_t*>(vector, 8) = items;
        bossDeathWithinWireLimit(ruleData, nullptr, actor, vector);
        assert(field<uint32_t*>(vector, 8) == items + 64);
        assert(std::count(items, items + 64, 403U) == 30);

        field<BossDropEntry*>(bossStats, 0x2dc) = largeNormal;
        field<BossDropEntry*>(bossStats, 0x2e0) = largeNormal + 2;
        field<BossDropEntry*>(bossStats, 0x2cc) = largeDeath;
        field<BossDropEntry*>(bossStats, 0x2d0) = largeDeath + 1;
        // Even with more than 64 non-basic rewards, retain the fixed points
        // required by settlement for every supported room population.
        for (unsigned players = 1; players <= 8; ++players) {
            const unsigned points = 2 * players;
            largeDeath[0].count = static_cast<uint16_t>(points);
            std::fill_n(deathItems, 80, 403U);
            std::fill_n(deathItems + 80, points, 88U);
            nativeDeathFixtureCount = 80 + points;
            field<uint32_t*>(vector, 8) = items;
            bossDeathWithinWireLimit(ruleData, nullptr, actor, vector);
            assert(field<uint32_t*>(vector, 8) == items + 64);
            assert(static_cast<unsigned>(std::count(items, items + 64, 88U)) == points);
            assert(static_cast<unsigned>(std::count(items, items + 64, 403U)) == 64 - points);
            assert(largeNormal[0].count == 9);
        }
    }
    // Only competitive Boss output is changed, never another entity/rule.
    nativeDeathFixtureCount = 96;
    std::fill_n(deathItems, 96, 403U);
    field<uint16_t>(actor, 0x328) = 100;
    field<uint32_t*>(vector, 8) = items;
    bossDeathWithinWireLimit(ruleData, nullptr, actor, vector);
    assert(field<uint32_t*>(vector, 8) == items + 96);
    field<uint16_t>(actor, 0x328) = 30001;
    field<int>(ruleData, 8) = 7;
    field<uint32_t*>(vector, 8) = items;
    bossDeathWithinWireLimit(ruleData, nullptr, actor, vector);
    assert(field<uint32_t*>(vector, 8) == items + 96);
    nativeDeathFixture = nullptr;
    field<BossDropEntry*>(bossStats, 0x2dc) = normalBefore;
    field<BossDropEntry*>(bossStats, 0x2e0) = normalEndBefore;
    field<BossDropEntry*>(bossStats, 0x2cc) = deathBefore;
    field<BossDropEntry*>(bossStats, 0x2d0) = deathEndBefore;
    field<int>(ruleData, 8) = 1;
    std::puts("PASS: five/ten-HP Boss deaths cap every native drop at 64 and retain fixed points");
}

static void testSpecialActivities() {
    using namespace qqt_activity_pickups;
    struct ReportLegacyCallbacks {
        ~ReportLegacyCallbacks() {
            std::printf("OBSERVED: retail bird ticks=%u ground positions=%u ground animations=%u\n",
                activityBirdTicks,activityGroundPositions,activityGroundAnimations);
        }
    } reportLegacyCallbacks;
    materialsLoaded=true;dynamicMaterials.fill(false);dynamicMaterials[1]=true;
    batches.clear();attempts={};qqt_activity_carrier::state.reset();
    assert(material(32005)&&material(32006)&&material(32738)&&material(34990)&&material(34991)&&material(34992)&&material(33001)&&!material(33002)&&!material(32999));
    supported=true;bossPickupInstalled=true;activityPickupBridgeInstalled=true;activityRecycleInstalled=true;activityFactoryInstalled=true;qqt_workbook_dispatch::installed=true;
    activitySendCommand=&activitySendStub;activityOriginalRecycle=&activityRecycleStub;
    activityOriginalFactory=&activityFactoryOriginal;
    // The real startup remaps the generic draw before any drop is created.
    // Cover that vtable too; testing only the retail address missed live centering.
    activityNativeDraw=reinterpret_cast<uintptr_t>(&centeredPickupDrawStub);
    activityFactoryTable[3]=activityNativeDraw;
    assert(activitySceneFactory(nullptr,nullptr,1,7)==secondScenePickup&&activityFactoryOriginalCalls==1);
    using CanExplode=bool (__thiscall*)(void*);
    // Alternate permanent and custom materials so a shared cloned vtable
    // cannot accidentally make later Halloween drops destructible again.
    for(uint32_t id:{32005U,33001U,34990U,34991U,34992U,32738U,32006U,33001U,32005U}) {
        assert(activitySceneFactory(nullptr,nullptr,id,0)==activityFactoryObject&&field<uint32_t>(activityFactoryObject,0x0c)==id);
        auto* table=field<uintptr_t*>(activityFactoryObject,0);
        assert((table==activityFactoryTable)==(id==32005||id==32006));
        if(id==32738||id==34990) {
            assert(table==centeredPickupVtable.data());
            field<int>(activityFactoryImage,0x20)=15; // Retail stand/landing reset.
            field<uint8_t>(activityFactoryObject,0x18)=1;
            field<short>(activityFactoryObject,0x10)=6;field<short>(activityFactoryObject,0x12)=7;
            field<int>(activityFactoryImage,0x14)=293;field<int>(activityFactoryImage,0x18)=252;
            reinterpret_cast<void (__thiscall*)(void*)>(table[3])(activityFactoryObject);
            assert(field<int>(activityFactoryImage,0x14)==293&&field<int>(activityFactoryImage,0x18)==252);
            assert(field<short>(activityFactoryObject,0x10)==6&&field<short>(activityFactoryObject,0x12)==7);
            field<uint8_t>(activityFactoryObject,0x18)=0;
            reinterpret_cast<void (__thiscall*)(void*)>(table[3])(activityFactoryObject);
            assert(field<int>(activityFactoryImage,0x14)==293&&field<int>(activityFactoryImage,0x18)==252);
        }
        assert(activityFactoryVisualID==(id==34990?28001:id==34991?82:id==34992?83:id));
        for(unsigned explosion=0;explosion<3;++explosion)
            assert(reinterpret_cast<CanExplode>(table[7])(activityFactoryObject)==(id==33001));
        assert(field<void*>(activityFactoryObject,8)==activityFactoryImage);
        assert(field<int32_t>(activityFactoryAnimation,0x20)==270);
        assert(field<int32_t>(activityFactoryStanding,0x18)==(id==32738?50:300));
    }
    for(uint32_t id:{28001U,28041U,28086U,28087U}) {
        auto* pet=activitySceneFactory(nullptr,nullptr,id,0);
        assert(pet==activityFactoryObject);
        assert((field<uintptr_t*>(pet,0)==centeredPickupVtable.data())==(id<=28086));
    }
    assert(activitySceneFactory(nullptr,nullptr,34991,0)==activityFactoryObject);
    assert(field<uintptr_t*>(activityFactoryObject,0)==adventureCoinVtable.data());
    assert(adventureCoinVtable[8]==reinterpret_cast<uintptr_t>(&adventureCoinConsumed));
    field<void*>(activityFactoryObject,0x1c)=gameData+0x2220;
    sceneCellItems[0]=activityFactoryObject;
    field<void**>(sceneCell,4)=sceneCellItems;field<void**>(sceneCell,8)=sceneCellItems+1;
    const auto removedBefore=clearedSceneItems;
    adventureCoinConsumed(activityFactoryObject,nullptr);assert(clearedSceneItems==removedBefore);
    adventureCoinConsumed(activityFactoryObject,actor);assert(clearedSceneItems==removedBefore+1);
    assert(field<void*>(activityFactoryObject,0x2c)==actor);
    assert(!reinterpret_cast<CanExplode>(activityFactoryTable[7])(activityFactoryObject)); // old permanent materials unchanged
    activityFactoryHasSprite=false;assert(!activitySceneFactory(nullptr,nullptr,32005,0)&&activityFactoryDeletes==1);
    activityFactoryHasSprite=true;activityFactoryInitOK=false;assert(!activitySceneFactory(nullptr,nullptr,32006,0)&&activityFactoryDeletes==2);activityFactoryInitOK=true;
    // Activity receipts use the shared scoped public route; manually setting
    // a text scope alone still cannot bypass private/kin validation.
    static std::array<unsigned char,0xc5e0> chatContext{};
    const char* receipt="/qqt activities 00000000000000000000000000000001 landed 456 32005 3 2 60000";
    assert(QqtFeatureCommands::SceneReceipt(receipt));
    assert(!QqtFeatureCommands::SceneReceipt("/qqt activities 00000000000000000000000000000001 act x draw 1 1"));
    assert(!QqtFeatureCommands::SceneReceipt("/qqt activities 00000000000000000000000000000001 landed 456 32005 3 2"));
    field<uint32_t>(chatContext.data(),0xc5b0)=123;field<uint32_t>(chatContext.data(),0xc5dc)=456;
    QqtFeatureCommands::sending=receipt;
    assert(QqtFeatureCommands::Classify(chatContext.data(),receipt)==-1);
    QqtFeatureCommands::sending=nullptr;
    assert(QqtFeatureCommands::DispatchControl([](int target,const char* text) {
        assert(target==0);
        assert(QqtFeatureCommands::Classify(chatContext.data(),text)==1);
        assert(!field<uint32_t>(chatContext.data(),0xc5b0)&&!field<uint32_t>(chatContext.data(),0xc5dc));
        assert(QqtFeatureCommands::Classify(chatContext.data(),text)==1);
    },receipt));
    assert(field<uint32_t>(chatContext.data(),0xc5b0)==123&&field<uint32_t>(chatContext.data(),0xc5dc)==456);
    assert(!QqtFeatureCommands::Classify(chatContext.data(),receipt));
    field<void*>(clientLayer(),0x7d4)=gameData;field<unsigned char>(clientLayer(),0x56f04)=0;
    field<void*>(gameData,0x4ea4)=ruleData;field<int>(ruleData,8)=1;
    field<int>(gameData,8)=1;field<uint32_t>(gameData,0x14)=456;
    field<void*>(gameData,0x4b34)=actor;field<uint16_t>(actor,0x328)=18117;
    field<float>(actor,0x338)=100;field<float>(actor,0x33c)=140;
    field<uint32_t>(gameData,0x1310+0x3838)=60000;
    unsigned char listener[8]{};field<void*>(listener,4)=gameData;
    sceneCellItems[0]=scenePickup;sceneCellItems[1]=secondScenePickup;
    field<void**>(sceneCell,4)=sceneCellItems;field<void**>(sceneCell,8)=sceneCellItems+2;
    field<uint32_t>(scenePickup,0x0c)=32005;field<uint8_t>(scenePickup,0x18)=1;
    field<uint32_t>(secondScenePickup,0x0c)=6;field<uint8_t>(secondScenePickup,0x18)=1;
    Batch collisionBatch;collisionBatch.game=456;collisionBatch.time=59999;collisionBatch.started=true;collisionBatch.items={{32005,3,2}};batches.push_back(collisionBatch);
    bossPickupOnWalk(listener,nullptr,actor);
    assert(visibilitySeenByWalk==1&&secondVisibilitySeenByWalk==1&&field<uint8_t>(scenePickup,0x18)==1);
    assert(activityCommands.empty()); // walking alone cannot bypass the native predicate
    std::array<unsigned char,14> candidate{};
    field<uint16_t>(candidate.data(),0)=18117;field<uint32_t>(candidate.data(),2)=60000;
    field<uint32_t>(candidate.data(),6)=32005;field<uint16_t>(candidate.data(),10)=100;field<uint16_t>(candidate.data(),12)=140;
    assert(activityNativeCandidate(candidate.data()));
    assert(activityCommands.size()==2&&activityCommands.back().find(" pickup 456 32005 100 140 60000 59999")!=std::string::npos);
    assert(activityCommands[0].find(" landed 456 32005 3 2 59999")!=std::string::npos);
    assert(QqtFeatureCommands::SceneReceipt(activityCommands[0].c_str()));
    assert(QqtFeatureCommands::SceneReceipt(activityCommands.back().c_str()));
    assert(activityNativeCandidate(candidate.data())&&activityCommands.size()==2);
    field<void*>(gameData,0x1310+0x3830)=actor;
    assert(activityNativeConfirmation(candidate.data()));
    assert(activityCommands.size()==3&&activityCommands.back().find(" pickup-confirm 456 32005 100 140 60000 59999 18117")!=std::string::npos);
    assert(QqtFeatureCommands::SceneReceipt(activityCommands.back().c_str()));
    assert(field<uint8_t>(scenePickup,0x18)==1); // only server FAD consumes
    field<uint16_t>(candidate.data(),0)=0xffff;
    assert(activityNativeConfirmation(candidate.data())&&activityCommands.size()==3);
    field<uint32_t>(candidate.data(),6)=81;
    assert(!activityNativeConfirmation(candidate.data())&&!activityNativeCandidate(candidate.data()));
    field<void*>(gameData,0x4b34)=nullptr;bossPickupOnWalk(listener,nullptr,actor);
    assert(visibilitySeenByWalk==0&&activityCommands.size()==3);
    field<uint16_t>(actor,0x328)=30001;bossPickupOnWalk(listener,nullptr,actor);
    assert(visibilitySeenByWalk==0&&activityCommands.size()==3);
    auto first=request(secondScenePickup,456,100,32006,100,140,60000,1000,1);
    auto retry=request(secondScenePickup,456,100,32006,110,150,61000,2000,1);
    assert(!first.empty()&&first==retry); // same cell/instance retains identity
    assert(request(secondScenePickup,456,30001,32006,100,140,60000,4000,1).empty());
    assert(first!=request(secondScenePickup,456,100,32006,100,140,60000,2001,2)); // new physical batch, new identity
    const auto privatePetNotice=[](const std::string& text,uint32_t source=0) {
        std::array<unsigned char,0x410> wire{};
        field<uint16_t>(wire.data(),4)=uint16_t(text.size());
        field<uint32_t>(wire.data(),0x406)=source;
        field<uint32_t>(wire.data(),0x40a)=0x4000;
        std::memcpy(wire.data()+6,text.data(),text.size());
        return QqtAdventureNotices::Capture(wire.data());
    };
    field<void*>(gameData,0x4b34)=actor;field<uint16_t>(actor,0x328)=18117;
    field<uint16_t>(candidate.data(),0)=18117;field<uint32_t>(candidate.data(),6)=28057;
    assert(!privatePetNotice("QQT_PET_EGGS|456",1)&&!activityNativeCandidate(candidate.data()));
    assert(privatePetNotice("QQT_PET_EGGS|456")&&managedPetCard(456,28057));
    assert(activityNativeCandidate(candidate.data())&&activityCommands.size()==3); // hold unregistered native pickup
    assert(privatePetNotice("QQTACTDROP4|455|60100|28057,3,2"));
    uint32_t nativeInstance=0;
    assert(!instanceAt(455,28057,3,2,nativeInstance));
    assert(privatePetNotice("QQTACTDROP4|456|60100|28057,3,2"));
    assert(instanceAt(456,28057,3,2,nativeInstance)&&nativeInstance==60100);
    Batch nativeBatch;
    assert(!take(456,nativeBatch)); // authorization should never spawn a second primary
    assert(activityNativeCandidate(candidate.data())&&activityNativeConfirmation(candidate.data()));
    assert(activityCommands.size()==6);
    assert(activityCommands[3].find(" landed 456 28057 3 2 60100")!=std::string::npos);
    assert(activityCommands[4].find(" pickup 456 28057 100 140 60000 60100")!=std::string::npos);
    assert(activityCommands[5].find(" pickup-confirm 456 28057 100 140 60000 60100 18117")!=std::string::npos);
    assert(privatePetNotice("QQT_PET_EGGS|457")&&!managedPetCard(456,28057));
    assert(!activityNativeCandidate(candidate.data()));
    field<void*>(gameData,0x4b34)=nullptr;field<uint16_t>(actor,0x328)=30001;
    batches.clear();
    activityRecycle(nullptr,nullptr,32005);activityRecycle(nullptr,nullptr,32006);
    activityRecycle(nullptr,nullptr,33001);assert(activityRecycles==0);
    activityRecycle(nullptr,nullptr,1);assert(activityRecycles==1);
    const auto beforeStack=activityGroundAdds;
    field<uint32_t>(scenePickup,0x0c)=82;
    field<uint32_t>(secondScenePickup,0x0c)=88;
    assert(activityCarrierCreate(gameData,{32005,3,2}));
    assert(activityGroundAdds==beforeStack+1);
    field<uint8_t>(secondScenePickup,0x18)=0;
    assert(!activityCarrierCreate(gameData,{32005,3,2}));
    field<uint8_t>(secondScenePickup,0x18)=1;
    field<uint32_t>(secondScenePickup,0x0c)=32990;
    assert(!activityCarrierCreate(gameData,{32005,3,2}));
    field<uint32_t>(secondScenePickup,0x0c)=34990;
    assert(!activityCarrierCreate(gameData,{32005,3,2}));
    activityLandingBlocked=true;
    assert(!activityCarrierCreate(gameData,{32005,3,3}));
    activityLandingBlocked=false;
    field<void**>(sceneCell,8)=sceneCellItems;
    assert(activityGroundAdds==beforeStack+1);
    std::array<unsigned char,0x2c6> body{};
    field<uint32_t>(body.data(),0)=60000;body[4]=2;
    field<uint32_t>(body.data(),5)=32005;body[9]=3;body[10]=2;
    field<uint32_t>(body.data(),11)=32005;body[15]=3;body[16]=3;
    assert(dispatch(456,body.data()));Batch result;assert(!take(456,result));
    const std::string notice="QQTACTDROP1|456|60000|32005,3,2;32005,3,3";
    std::array<unsigned char,0x420> record{};
    field<uint16_t>(record.data(),4)=uint16_t(notice.size());std::memcpy(record.data()+6,notice.data(),notice.size());
    field<uint32_t>(record.data(),0x40a)=0x4000;field<uint32_t>(record.data(),0x406)=999;
    assert(!QqtAdventureNotices::Capture(record.data())&&batches.empty());
    field<uint32_t>(record.data(),0x406)=0;
    const auto pythonQueue=QqtAdventureNotices::pending.size();
    assert(QqtAdventureNotices::Capture(record.data())&&batches.size()==1&&QqtAdventureNotices::pending.size()==pythonQueue);
    assert(dispatch(999,body.data())&&!take(456,result)); // wrong round cannot arm
    body[16]=4;assert(dispatch(456,body.data())&&!take(456,result));body[16]=3;
    assert(dispatch(456,body.data()));assert(dispatch(456,body.data())); // duplicate no second batch
    const auto quotas=qqt_workbook_dispatch::round.quotas.size();
    const auto pending=qqt_workbook_dispatch::round.deferred.size();
    void* dispatcher=gameData+0x4418;
    field<uint8_t>(dispatcher,4)=1;
    const auto nativeStarts=activityBirdStarts,nativeCopies=activityBirdCopies;
    activitySceneTick(gameData);
    auto& carriers=qqt_activity_carrier::state;
    assert(carriers.flights.size()==1 && field<uint8_t>(dispatcher,4)==1);
    assert(activityBirdStarts==nativeStarts&&activityBirdCopies==nativeCopies);
    const auto landedBefore=activityGroundAdds;
    activityCarrierClock-=400;activitySceneTick(gameData);
    assert(activityGroundAdds==landedBefore); // no material before flight reaches its target
    activityCarrierClock-=2600;activitySceneTick(gameData);
    assert(activityGroundAdds==landedBefore+2&&carriers.flights.empty());
    assert(qqt_workbook_dispatch::round.quotas.size()==quotas&&qqt_workbook_dispatch::round.deferred.size()==pending);
    assert(dispatch(456,body.data()));activitySceneTick(gameData);
    assert(activityGroundAdds==landedBefore+2); // replay cannot manufacture another item
    const auto beforeLanding=activityCommands.size();
    reportLandings(456,100,1000,&activityVisibleFixture,&activitySendStub);
    assert(activityCommands.size()==beforeLanding);
    activityVisibleFixtureFlag=true;
    reportLandings(456,30001,1000,&activityVisibleFixture,&activitySendStub);
    assert(activityCommands.size()==beforeLanding);
    reportLandings(456,100,1000,&activityVisibleFixture,&activitySendStub);
    assert(activityCommands.size()==beforeLanding+2);
    const auto landingFirst=activityCommands.back();
    reportLandings(456,100,1500,&activityVisibleFixture,&activitySendStub);assert(activityCommands.size()==beforeLanding+2);
    reportLandings(456,100,2000,&activityVisibleFixture,&activitySendStub);
    assert(activityCommands.size()==beforeLanding+4&&activityCommands.back()==landingFirst);
    reportLandings(456,100,4000,&activityVisibleFixture,&activitySendStub);assert(activityCommands.size()==beforeLanding+4);
    assert(acceptNotice(notice)&&batches.size()==1&&!take(456,result));
    // Ordinary messages do not wait for a carrier, including non-workbook modes.
    qqt_workbook_dispatch::round.managed=false;bossDeathDispatchGame=nullptr;
    field<int>(ruleData,8)=2; // non-workbook ordinary mode
    field<uint32_t>(body.data(),5)=1;field<uint32_t>(body.data(),11)=2;
    assert(!dispatch(456,body.data()));
    const auto ordinaryCalls=receivedDispatches;
    bossPeriodicItemReceived(listener,nullptr,0x0fae,reinterpret_cast<short*>(body.data()));
    assert(receivedDispatches==ordinaryCalls+1);
    // Both transport styles authenticate private records and large-map cells.
    for(unsigned rule:{1U,2U,3U,4U,5U,6U,7U,8U,12U,13U}) {
        batches.clear();carriers.reset(456);field<int>(ruleData,8)=int(rule);
        body.fill(0);field<uint32_t>(body.data(),0)=70000+rule;body[4]=1;
        field<uint32_t>(body.data(),5)=32006;body[9]=30;body[10]=31;
        const auto authority="QQTACTDROP3|456|"+std::to_string(70000+rule)+"|short|32006,30,31";
        record.fill(0);field<uint16_t>(record.data(),4)=uint16_t(authority.size());std::memcpy(record.data()+6,authority.data(),authority.size());
        field<uint32_t>(record.data(),0x40a)=0x4000;
        assert(QqtAdventureNotices::Capture(record.data())&&dispatch(456,body.data()));
        const auto before=activityGroundAdds;
        field<int>(gameData+0x2220,0x14)=40;
        activitySceneTick(gameData);assert(carriers.flights.size()==1);
        field<int>(clientLayer(),0x56fec)=1000;field<int>(clientLayer(),0x56ff0)=1000;
        assert(activityCarrierViewText().empty());
        activityCarrierClock-=2100;activitySceneTick(gameData);
        assert(!activityCarrierViewText().empty());
        activityCarrierClock-=900;activitySceneTick(gameData);
        assert(activityGroundAdds==before+1&&carriers.flights.empty());
        assert(field<uint8_t>(dispatcher,4)==1&&activityBirdCopies==nativeCopies);
        assert(dispatch(456,body.data()));activitySceneTick(gameData);assert(activityGroundAdds==before+1);
    }
    // Boss eggs, adventure coins, and event stars share ground drops.
    constexpr std::array<std::pair<unsigned,uint32_t>,5> groundCases={{{1,34990},{12,34990},{2,32738},{12,adventureCoinID},{12,adventureGoldCoinID}}};
    for (const auto& [rule,sceneID] : groundCases) {
        batches.clear();
        carriers.reset(456);
        field<int>(ruleData,8)=int(rule);
        field<int>(clientLayer(),0x56fec)=0;
        field<int>(clientLayer(),0x56ff0)=0;
        const auto stamp=80000+rule;
        const auto id=std::to_string(sceneID);
        const auto authority="QQTACTDROP2|456|"+std::to_string(stamp)+"|"+id+",3,2;"+id+",4,3";
        record.fill(0);
        field<uint16_t>(record.data(),4)=uint16_t(authority.size());
        std::memcpy(record.data()+6,authority.data(),authority.size());
        field<uint32_t>(record.data(),0x40a)=0x4000;
        body.fill(0);
        field<uint32_t>(body.data(),0)=stamp;
        body[4]=2;
        field<uint32_t>(body.data(),5)=sceneID;
        body[9]=3;body[10]=2;
        field<uint32_t>(body.data(),11)=sceneID;
        body[15]=4;body[16]=3;
        if(adventureCoin(sceneID)) {
            assert(acceptNotice("QQTACTDROP1|456|"+std::to_string(stamp)+"|"+id+",3,2"));
            assert(batches.empty());
            assert(dispatch(456,body.data())&&batches.empty());
        }
        assert(QqtAdventureNotices::Capture(record.data())&&dispatch(456,body.data()));
        const auto before=activityGroundAdds;
        activitySceneTick(gameData);
        activityCarrierClock-=1;
        activitySceneTick(gameData);
        assert(activityGroundAdds==before+2&&"Ground drops must land without waiting for a carrier");
        assert(carriers.flights.empty()&&activityCarrierViewText().empty());
        assert(field<uint32_t>(activityFactoryObject,0x0c)==sceneID&&activityFactoryVisualID==(sceneID==34990?28001:sceneID==adventureCoinID?82:sceneID==adventureGoldCoinID?83:sceneID));
        assert(dispatch(456,body.data()));
        activitySceneTick(gameData);
        assert(activityGroundAdds==before+2);
    }
    // Scene exit cancels pending flights rather than allowing late drops.
    Batch cancelled;cancelled.game=456;cancelled.time=99999;cancelled.items={{32005,3,2}};
    assert(carriers.enqueue(cancelled));field<int>(gameData,8)=2;activitySceneTick(gameData);
    assert(carriers.flights.empty()&&activityCarrierViewText().empty());field<int>(gameData,8)=1;
    activitySendCommand=&QqtFeatureCommands::SendActivityScene;
    // Execute the production walk hook with a blocked head, then with two
    // asynchronous activity objects that both remain until server confirmation.
    field<void*>(gameData,0x4b34)=actor;
    field<uint16_t>(actor,0x328)=18117;
    field<uint32_t>(scenePickup,0xc)=34990;
    field<uint32_t>(secondScenePickup,0xc)=32738;
    field<uint8_t>(scenePickup,0x18)=0;
    field<uint8_t>(secondScenePickup,0x18)=1;
    sceneCellItems[0]=scenePickup;sceneCellItems[1]=secondScenePickup;
    field<void**>(sceneCell,4)=sceneCellItems;field<void**>(sceneCell,8)=sceneCellItems+2;
    bossPickupOnWalk(listener,nullptr,actor);
    assert(firstPickupSeenByWalk==secondScenePickup && "A skipped head must not block the visible star");
    field<uint8_t>(scenePickup,0x18)=1;
    sceneCellItems[0]=scenePickup;sceneCellItems[1]=secondScenePickup;
    bossPickupOnWalk(listener,nullptr,actor);
    assert(firstPickupSeenByWalk==scenePickup);
    bossPickupOnWalk(listener,nullptr,actor);
    assert(firstPickupSeenByWalk==secondScenePickup && "A pending egg must not starve another pickup");
    attempts={};
    attempts[0].game=456;attempts[0].player=18117;attempts[0].id=32738;
    attempts[0].x=100;attempts[0].y=140;attempts[0].sent=GetTickCount()-1000;
    const auto walksBeforeRetry=walkCalls;
    activitySceneTick(gameData);
    assert(walkCalls==walksBeforeRetry+1 && "Standing on a pending item must retry native collision");
    field<float>(actor,0x338)=180.0f;
    activitySceneTick(gameData);
    assert(walkCalls==walksBeforeRetry+1 && "Leaving the item must stop retries");
    field<float>(actor,0x338)=100.0f;
    attempts={};
    field<uint32_t>(gameData,0x4b48)+=200;
    const auto walksWithoutAttempt=walkCalls;
    activitySceneTick(gameData);
    assert(walkCalls==walksWithoutAttempt+1 && "A stationary player on a landed drop needs a first pickup check without an earlier request");
    // A secondary can receive reliable reward batches before its delayed
    // native Boss-death event. Cleanup must retain these exact instances.
    batches.clear();
    for(uint32_t id:{34990U,32738U}) {
        Batch reward;reward.game=456;reward.time=id;reward.consumed=reward.started=true;
        reward.items={{id,3,2}};batches.push_back(reward);
    }
    field<int>(gameData+0x2220,0x14)=15;field<int>(gameData+0x2220,0x18)=13;
    field<uint32_t>(scenePickup,0xc)=34990;field<uint32_t>(secondScenePickup,0xc)=32738;
    field<uint32_t>(hiddenScenePickup,0xc)=88;field<uint32_t>(preservedScenePickup,0xc)=32005;
    for(void* item:{scenePickup,secondScenePickup,hiddenScenePickup,preservedScenePickup})field<uint8_t>(item,0x18)=1;
    sceneCellItems[0]=scenePickup;sceneCellItems[1]=secondScenePickup;
    sceneCellItems[2]=hiddenScenePickup;sceneCellItems[3]=preservedScenePickup;
    field<void**>(sceneCell,8)=sceneCellItems+4;
    assert(!keepDuringBossClear(456,34990,3,3) && !keepDuringBossClear(456,32738,4,2));
    batches.front().consumed=false;
    assert(!keepDuringBossClear(456,34990,3,2) && "An authorization without its matching dispatch must not preserve an object");
    batches.front().consumed=true;
    const auto clearedBeforeRewards=clearedSceneItems;
    clearBossSceneItems(gameData);
    assert(clearedSceneItems==clearedBeforeRewards+2 && "Late Boss cleanup must retain authorized eggs/stars while clearing ordinary and unauthorized objects");
    assert(field<void**>(sceneCell,8)==sceneCellItems+2);
    field<uint32_t>(gameData,0x14)=457;
    clearBossSceneItems(gameData);
    assert(clearedSceneItems==clearedBeforeRewards+4 && "An earlier round must not protect current scene objects");
    field<uint32_t>(gameData,0x14)=456;
    std::puts("PASS: authenticated activity batches, native pickup routing, fair stacked pickups and independent material animation");
}

int main(int argc, char** argv) {
    static_assert(sizeof(void*) == 4, "Test the real x86 calling conventions");
    if (argc == 2 && strcmp(argv[1], "--stone-only") == 0) {
        testBubbleAppearanceReplacement();
        testDirectStoneClothDrawing();
        std::puts("PASS: stone live cloth drawing and player bubble appearance paths");
        return 0;
    }
    if (argc == 2 && strcmp(argv[1], "--football-duration-only") == 0) {
        testFootballBossRoundLimit();
        return 0;
    }
    if (argc == 2 && strcmp(argv[1], "--activity-carrier-only") == 0) { testSpecialActivities(); return 0; }
    const bool bossOnly = argc == 2 && strcmp(argv[1], "--boss-only") == 0;
    if (!bossOnly) {
    testPracticeStartingItems();
    testAdventureRetryScope();
    testBubbleAppearanceReplacement();
    testDirectStoneClothDrawing();
    supported = true;
    field<unsigned char>(clientLayer(), 0x56f04) = 1;
    beginData[0x12] = 1;
    beginData[0x16] = 1;
    field<unsigned short>(beginData, 0x13) = 7;
    field<unsigned>(mapData, 0x363c) = 4;
    field<short>(mapData, 0x3640) = 3;
    field<short>(mapData, 0x3642) = 11;
    field<unsigned>(mapData, 0x3660) = 2;
    field<unsigned>(mapData, 0x3664) = 0x00030009;
    field<unsigned>(mapData, 0x3688) = 0x00080002;
    for (int rule : {3, 6, 7, 8, 13}) {
        practiceNativeRule = rule;
        assert(practiceTeamSpawn(scene, nullptr, beginData, mapData));
        assert(movedRow == 3 && movedCol == 11 && actorX == 460 && actorY == 140);
        assert(beginData[0x12] == 1 && field<unsigned short>(beginData, 0x13) == 7);
        assert(field<unsigned*>(scene, 0x3808) - spawnA == 4 && spawnA[0] == 0x000b0003);
        assert(field<unsigned*>(scene, 0x3818) == spawnB);
        assert(field<unsigned>(mapData, 0x3660) == 2); // live map restored
    }
    assert(spawns == 5 && spawnCellCalls == 0); // registered by the constructor
    practiceNativeRule = 13;
    assert(practiceTankBases(scene, nullptr, beginData, mapData));
    practiceNativeRule = 3;
    assert(practiceBunBases(scene, nullptr, beginData, mapData));
    practiceNativeRule = 6;
    assert(practiceSculptureBases(scene, nullptr, beginData, mapData));
    practiceNativeRule = 7;
    assert(practiceMechanicalBases(scene, nullptr, beginData, mapData));
    assert(baseCalls == 4 && beginData[0x12] == 1 && beginData[0x5f] == 0);
    field<unsigned char>(clientLayer(), 0x56f04) = 0;
    practiceTeamSpawn(scene, nullptr, beginData, mapData);
    assert(lastEntry == 0x5b68d3); // online is unchanged
    field<unsigned char>(clientLayer(), 0x56f04) = 1;

    practiceNativeRule = 13;
    for (unsigned i = 0; i < 3; ++i) {
        field<unsigned>(beginData, 0x33e + i * 6) = i == 0 ? 116U : 118U + i;
        field<unsigned short>(beginData, 0x342 + i * 6) = 4;
    }
    beginData[0x33d] = 3;
    expectedItems = beginData + 0x33e;
    practiceSceneItems(mapData, nullptr, 1, 3, expectedItems, actor);
    assert(generated == 1 && inPractice());
    assert(beginData[0x25b] == 0); // not the airborne respawn queue

    practiceRecipe.map = 1201;
    practiceRecipe.rule = 6;
    practiceRecipe.seed = 123;
    practiceRecipe.objectiveCount = 2;
    practiceRecipe.objectives[0] = 2;
    practiceRecipe.objectives[1] = 8;
    practiceRecipe.objectives[2] = 10;
    practiceRecipe.objectives[3] = 8;
    practiceNativeRule = 6;
    gameData[0x26] = 1;
    field<uint32_t>(gameData, 0x18) = 1201;
    field<uint32_t>(clientLayer(), 0x12) = 1201;
    field<uint8_t>(clientLayer(), 0x20) = 1;
    field<void*>(clientLayer(), 0x7d4) = gameData;
    std::memset(mapData + 0x3684, 0xcc, 0x24);
    field<uint32_t>(mapData, 0x3680) = 0x12345678;
    field<uint32_t>(mapData, 0x36a8) = 0x87654321;
    assert(practiceDecodeMap(mapData, nullptr, "hero.map") == 1 && inPractice());
    assert(field<unsigned>(mapData, 0x3684) == 2);
    for (unsigned rule : {1U, 2U, 4U, 5U, 7U, 8U}) {
        practiceRecipe.rule = rule;
        practiceRecipe.objectiveCount = 0;
        if (rule==8) {
            // Box mode now requires all six real quota types. The old empty
            // fixture predates that production check and rejected rule 8.
            practiceRecipe.count=6;
            const uint32_t ids[]={1,2,23,25,27,115};
            for(unsigned i=0;i<6;++i) {
                field<uint32_t>(practiceRecipe.items,i*6)=ids[i];
                field<uint16_t>(practiceRecipe.items,i*6+4)=i<2?2:1;
            }
        }
        std::memset(mapData + 0x3684, 0xcc, 0x24);
        assert(practiceDecodeMap(mapData, nullptr, "no-objectives.map") == 1 && inPractice());
        assert(field<unsigned>(mapData, 0x3684) == 0);
        assert(field<uint32_t>(mapData, 0x3680) == 0x12345678);
        assert(field<uint32_t>(mapData, 0x36a8) == 0x87654321);
    }
    for (uint32_t rule : {3U, 6U, 13U}) {
        practiceRecipe.rule = rule;
        practiceRecipe.objectiveCount = 2;
        std::memset(mapData + 0x3684, 0xcc, 36);
        assert(practiceDecodeMap(mapData, nullptr, "objective.map") == 1 && inPractice());
        assert(field<unsigned>(mapData, 0x3684) == 2);
    }
    for (unsigned error : {1U, 2U}) {
        decodedObjectiveError = error;
        assert(practiceDecodeMap(mapData, nullptr, "invalid-objective.map") == 0 && inPractice());
    }
    decodedObjectiveError = 0;
    field<uint32_t>(gameData, 0x18) = 1;
    assert(practiceDecodeMap(mapData, nullptr, "wrong.map") == 0 && inPractice());
    for (const auto& entry : practiceRuleLimits) {
        field<uintptr_t>(ruleData, 0) = entry.table;
        field<unsigned>(ruleData, 0x14) = 1500;
        assert(practiceLimit(ruleData, nullptr) == 0x7fffffffU);
        field<uint8_t>(clientLayer(), 0x56f04) = 0;
        const unsigned expected = entry.table == 0x7a429c ? 1500U :
            entry.table == 0x7a4464 || entry.table == 0x7a4418 ? 180000U : 240000U;
        assert(practiceLimit(ruleData, nullptr) == expected && lastEntry == entry.original);
        field<uint8_t>(clientLayer(), 0x56f04) = 1;
    }
    testFootballBossRoundLimit();
    field<uintptr_t>(ruleData, 0) = 0;
    practiceNativeRule = 13;

    field<void*>(clientLayer(), 0x7d4) = gameData;
    field<void*>(gameData, 0x4ea4) = ruleData;
    field<int>(ruleData, 8) = 2;
    field<int>(bubbleData, 4) = 12;
    field<int>(bubbleData, 0x30) = 3000;
    for (unsigned map : {701U, 702U, 703U}) {
        field<unsigned>(gameData, 0x18) = map;
        footballSatelliteMove(scene, nullptr, bubbleData, 7, 12, 10, 0);
        assert(movedSpeed == (map == 702 ? 400 : 10));
        assert(field<int>(bubbleData, 0x30) == 3000);
    }
    assert(qqt_football::dispatchSpeed(702, 1, 12, 10) == 10);
    assert(qqt_football::dispatchSpeed(702, 2, 11, 10) == 10);
    assert(qqt_football::dispatchSpeed(702, 2, 12, 500) == 500);
    // Longest map trip arrives before 3s on 02, still has the old late phase on 01.
    assert(560.0 / qqt_football::dispatchSpeed(702, 2, 12, 10) < 3.0);
    assert(560.0 / qqt_football::dispatchSpeed(701, 2, 12, 10) > 3.0);
    }
    supported = true;
    field<void*>(clientLayer(), 0x7d4) = gameData;
    field<void*>(gameData, 0x4ea4) = ruleData;
    field<unsigned>(gameData, 0x18) = 906; // Reported Kungfu06 map.
    field<unsigned char>(clientLayer(), 0x56f04) = 0;
    bossScoreDropsInstalled = true;
    field<void*>(ruleData, 4) = gameData;
    field<int>(ruleData, 8) = 1;
    field<DWORD>(gameData, 0x10) = 20260926;
    field<uint16_t>(actor, 0x328) = 30001;
    field<void*>(actor, 0x3fc) = gameData;
    field<void*>(actor, 0x400) = bossStats;
    BossDropEntry inventory[2] = {{88, 9, 0}, {82, 36, 0}};
    field<BossDropEntry*>(bossStats, 0x2dc) = inventory;
    field<BossDropEntry*>(bossStats, 0x2e0) = inventory + 2;
    unsigned droppedPoints = 0, droppedMoney = 0;
    for (unsigned hp = 9; hp >= 1; --hp) {
        field<unsigned>(bossStats, 0xe0) = hp;
        BossTestOutput output;
        bossRewardOnHit(ruleData, nullptr, actor, &output);
        for (unsigned i = 0; i < output.count; ++i) {
            assert(output.ids[i] == 88 || output.ids[i] == 82);
            if (output.ids[i] == 88) ++droppedPoints;
            else ++droppedMoney;
        }
        BossTestOutput duplicate;
        bossRewardOnHit(ruleData, nullptr, actor, &duplicate);
        assert(duplicate.count == 0);
        if (hp == 1) break;
    }
    assert(originalBossDrops == 0);
    assert(droppedPoints + inventory[0].count == 9);
    assert(droppedMoney == 36 && inventory[1].count == 0);
    ++field<DWORD>(gameData, 0x10);
    inventory[0].count = inventory[1].count = 6;
    field<unsigned>(bossStats, 0xe0) = 9;
    BossTestOutput newRound;
    bossRewardOnHit(ruleData, nullptr, actor, &newRound);
    assert(inventory[1].count == 5);
    field<unsigned char>(clientLayer(), 0x56f04) = 1;
    bossRewardOnHit(ruleData, nullptr, actor, &newRound);
    assert(originalBossDrops == 1);
    field<unsigned char>(clientLayer(), 0x56f04) = 0;
    bossDropSyncInstalled = true;
    unsigned char dropListener[8] = {};
    field<void*>(dropListener, 4) = gameData;
    field<void*>(gameData, 0x4ea4) = ruleData;
    ++field<DWORD>(gameData, 0x10);
    inventory[0].count = inventory[1].count = 6;
    field<unsigned>(bossStats, 0xe0) = 9;
    short dropEvent[16] = {};
    dropEvent[0] = 30001;
    auto* dropBytes = reinterpret_cast<uint8_t*>(dropEvent);
    dropBytes[6] = 3;
    const uint32_t pointID = 88, coinID = 82;
    memcpy(dropBytes + 7, &pointID, sizeof(pointID));
    memcpy(dropBytes + 13, &coinID, sizeof(coinID));
    memcpy(dropBytes + 19, &coinID, sizeof(coinID));
    bossIsLocalOwner = false;
    bossDropObserved(dropListener, nullptr, 0x116b, dropEvent);
    assert(originalBossDropEvents == 1 && inventory[0].count == 5 && inventory[1].count == 4);
    // An owner migration after silent hits must roll only the new hit. The
    // received drop already removed old rewards from this peer's inventory.
    bossIsLocalOwner = true;
    field<unsigned>(bossStats, 0xe0) = 2;
    BossTestOutput migrated;
    bossRewardOnHit(ruleData, nullptr, actor, &migrated);
    assert(inventory[1].count == 2 && migrated.count <= 3);
    const auto beforeLocalEcho = inventory[0].count;
    bossDropObserved(dropListener, nullptr, 0x116b, dropEvent);
    assert(originalBossDropEvents == 2 && inventory[0].count == beforeLocalEcho && inventory[1].count == 2);
    // A former owner can miss a remote hit entirely after the coin pool is
    // exhausted and the 50% point roll fails. Regaining arbitration must
    // roll only the current hit, never the unobserved health gap.
    ++field<DWORD>(gameData, 0x10);
    inventory[0].count = 6;
    inventory[1].count = 0;
    field<unsigned>(bossStats, 0xe0) = 2;
    BossScoreState* formerOwner = bossScoreState(gameData, actor, 30001);
    assert(formerOwner);
    formerOwner->lastHealth = 4;
    formerOwner->wasOwner = true;
    bossScoreRandom = 1;
    BossTestOutput silentMigration;
    bossRewardOnHit(ruleData, nullptr, actor, &silentMigration);
    assert(formerOwner->lastHealth == 2 && silentMigration.count == 1 &&
           silentMigration.ids[0] == 88 && inventory[0].count == 5);
    bossDeathLimitInstalled = true;
    BossDropEntry deathInventory[1] = {{88, 12, 0}};
    field<BossDropEntry*>(bossStats, 0x2cc) = deathInventory;
    field<BossDropEntry*>(bossStats, 0x2d0) = deathInventory + 1;
    uint32_t deathItems[96] = {};
    unsigned char deathVector[16] = {};
    field<uint32_t*>(deathVector, 4) = deathItems;
    field<uint32_t*>(deathVector, 8) = deathItems;
    field<uint32_t*>(deathVector, 12) = deathItems + 96;
    bossDeathWithinWireLimit(ruleData, nullptr, actor, deathVector);
    assert(originalBossDeaths == 1 && field<uint32_t*>(deathVector, 8) == deathItems + 64);
    unsigned deathPoints = 0, deathOutfits = 0, deathAttrs = 0;
    for (const auto* item = deathItems; item != deathItems + 64; ++item) {
        if (*item == 88) ++deathPoints;
        else if (*item == 403) ++deathOutfits;
        else if (*item >= 1 && *item <= 3) ++deathAttrs;
    }
    assert(deathPoints == 12 && deathOutfits == 25 && deathAttrs == 27);
    assert(inventory[0].count == 5 && deathInventory[0].count == 12);
    // Keep the actual end iterator on a guard page: treating +8 as a nested
    // vector would read end+4 and crash rather than silently skip the limit.
    SYSTEM_INFO systemInfo = {};
    GetSystemInfo(&systemInfo);
    auto* guarded = static_cast<unsigned char*>(VirtualAlloc(nullptr,
        systemInfo.dwPageSize * 2, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE));
    assert(guarded);
    DWORD oldProtection = 0;
    assert(VirtualProtect(guarded + systemInfo.dwPageSize,
        systemInfo.dwPageSize, PAGE_NOACCESS, &oldProtection));
    auto* guardedEnd = reinterpret_cast<uint32_t*>(guarded + systemInfo.dwPageSize);
    auto* guardedBegin = guardedEnd - 87;
    unsigned char guardedVector[16] = {};
    field<uint32_t*>(guardedVector, 4) = guardedBegin;
    field<uint32_t*>(guardedVector, 8) = guardedBegin;
    field<uint32_t*>(guardedVector, 12) = guardedEnd;
    bossDeathWithinWireLimit(ruleData, nullptr, actor, guardedVector);
    assert(field<uint32_t*>(guardedVector, 8) == guardedBegin + 64);
    unsigned guardedPoints = 0;
    for (auto* item = guardedBegin; item != guardedBegin + 64; ++item)
        if (*item == 88) ++guardedPoints;
    assert(guardedPoints == 12);
    assert(VirtualFree(guarded, 0, MEM_RELEASE));
    // A solo death can leak one normal point into the native output. The
    // client must send only its two fixed death points to the server.
    deathInventory[0].count = 2;
    unexpectedDeathPoints = 1;
    field<uint32_t*>(deathVector, 8) = deathItems;
    bossDeathWithinWireLimit(ruleData, nullptr, actor, deathVector);
    deathPoints = 0;
    for (auto* item = deathItems; item != field<uint32_t*>(deathVector, 8); ++item)
        if (*item == 88) ++deathPoints;
    assert(deathPoints == 2);
    unexpectedDeathPoints = 0;
    omitNativeDeathPoints = true;
    bossIsLocalOwner = true;
    field<uint32_t*>(deathVector, 8) = deathItems;
    bossDeathWithinWireLimit(ruleData, nullptr, actor, deathVector);
    deathPoints = 0;
    for (auto* item = deathItems; item != field<uint32_t*>(deathVector, 8); ++item)
        if (*item == 88) ++deathPoints;
    assert(deathPoints == 2);
    omitNativeDeathPoints = false;
    testUniversalBossDeathLimit();
    bossPickupInstalled = true;
    unsigned char listener[8] = {};
    field<void*>(listener, 4) = gameData;
    field<void*>(gameData, 0x4ea4) = ruleData;
    field<float>(actor, 0x338) = 100.0f;
    field<float>(actor, 0x33c) = 140.0f;
    sceneCellItems[0] = scenePickup;
    field<void**>(sceneCell, 4) = sceneCellItems;
    field<void**>(sceneCell, 8) = sceneCellItems + 1;
    field<uint8_t>(scenePickup, 0x18) = 1;
    field<uint8_t>(secondScenePickup, 0x18) = 1;
    field<uint32_t>(scenePickup, 0x0c) = 1;
    field<uint32_t>(mapPickupElement, 4) = 2;
    bossPickupOnWalk(listener, nullptr, actor);
    assert(walkCalls == 1 && visibilitySeenByWalk == 0 && mapPickupCalls == 0);
    assert(field<uint8_t>(scenePickup, 0x18) == 1);
    sceneCellItems[1] = secondScenePickup;
    field<void**>(sceneCell, 8) = sceneCellItems + 2;
    field<uint32_t>(scenePickup, 0x0c) = 6;
    field<uint32_t>(secondScenePickup, 0x0c) = 3;
    bossPickupOnWalk(listener, nullptr, actor);
    assert(walkCalls == 2 && visibilitySeenByWalk == 1 && secondVisibilitySeenByWalk == 0);
    assert(field<uint8_t>(secondScenePickup, 0x18) == 1);
    field<void**>(sceneCell, 8) = sceneCellItems + 1;
    field<uint32_t>(scenePickup, 0x0c) = 6; // full-capacity pickup stays native
    field<uint32_t>(mapPickupElement, 4) = 6;
    bossPickupOnWalk(listener, nullptr, actor);
    assert(walkCalls == 3 && visibilitySeenByWalk == 1 && mapPickupCalls == 1);
    field<uint32_t>(scenePickup, 0x0c) = 10; // transformation/emergency items stay native
    field<uint32_t>(mapPickupElement, 4) = 10;
    bossPickupOnWalk(listener, nullptr, actor);
    assert(walkCalls == 4 && mapPickupCalls == 2);
    field<uint16_t>(actor, 0x328) = 100;
    field<uint32_t>(scenePickup, 0x0c) = 1;
    bossPickupOnWalk(listener, nullptr, actor);
    assert(walkCalls == 5 && visibilitySeenByWalk == 1 && mapPickupCalls == 3);
    field<uint16_t>(actor, 0x328) = 30001;
    bossItemTargetInstalled = true;
    for (uint32_t ignored : {1U, 2U, 3U, 24U, 27U}) {
        field<uint32_t>(scenePickup, 0x0c) = ignored;
        assert(bossItemTargetCell(actor, nullptr, 3, 2) == 0);
    }
    field<uint32_t>(scenePickup, 0x0c) = 24;
    field<uint32_t>(secondScenePickup, 0x0c) = 27;
    field<void**>(sceneCell, 8) = sceneCellItems + 2;
    assert(bossItemTargetCell(actor, nullptr, 3, 2) == 0);
    field<uint32_t>(secondScenePickup, 0x0c) = 6;
    assert(bossItemTargetCell(actor, nullptr, 3, 2) == 1);
    field<void**>(sceneCell, 8) = sceneCellItems + 1;
    itemTargetNativeResult = 0;
    assert(bossItemTargetCell(actor, nullptr, 3, 2) == 0);
    itemTargetNativeResult = 1;
    field<uint16_t>(actor, 0x328) = 100;
    assert(bossItemTargetCell(actor, nullptr, 3, 2) == 1);
    field<uint16_t>(actor, 0x328) = 30001;
    field<int>(ruleData, 8) = 1;
    field<int>(gameData + 0x2220, 0x14) = 15;
    field<int>(gameData + 0x2220, 0x18) = 13;
    field<uint32_t>(scenePickup, 0x0c) = 88;
    field<uint32_t>(secondScenePickup, 0x0c) = 42;
    field<uint32_t>(hiddenScenePickup, 0x0c) = 88;
    field<uint32_t>(preservedScenePickup, 0x0c) = 0x2c;
    field<uint8_t>(scenePickup, 0x18) = 1;
    field<uint8_t>(secondScenePickup, 0x18) = 1;
    field<uint8_t>(hiddenScenePickup, 0x18) = 0;
    field<uint8_t>(preservedScenePickup, 0x18) = 1;
    sceneCellItems[0] = scenePickup;
    sceneCellItems[1] = hiddenScenePickup;
    sceneCellItems[2] = secondScenePickup;
    sceneCellItems[3] = preservedScenePickup;
    field<void**>(sceneCell, 4) = sceneCellItems;
    field<void**>(sceneCell, 8) = sceneCellItems + 4;
    // Rule 1 needs the existing authoritative supply boundary. This fixture
    // has none, so validate rejection before exercising retail rule 2.
    assert(bossPeriodicItemDispatch(gameData + 0x4418, nullptr) == 0 && periodicDispatchCalls == 0);
    field<int>(ruleData, 8) = 2;
    assert(bossPeriodicItemDispatch(gameData + 0x4418, nullptr) == 1 && periodicDispatchCalls == 1);
    std::array<unsigned char,0x2c6> periodicBody{};
    auto* periodicItems = reinterpret_cast<short*>(periodicBody.data());
    bossPeriodicItemReceived(listener, nullptr, 0x0fae, periodicItems);
    assert(receivedDispatches == 1);
    short bossDeath[] = {30001};
    competitiveBossDeath(listener, nullptr, 0x0fa7, bossDeath);
    assert(originalDeathEvents == 1 && clearedSceneItems == 2);
    assert(sceneCellItems[0] == hiddenScenePickup && sceneCellItems[1] == preservedScenePickup);
    assert(bossPeriodicItemDispatch(gameData + 0x4418, nullptr) == 0 && periodicDispatchCalls == 1);
    bossPeriodicItemReceived(listener, nullptr, 0x0fae, periodicItems);
    assert(receivedDispatches == 1);
    short playerDeath[] = {100};
    competitiveBossDeath(listener, nullptr, 0x0fa7, playerDeath);
    assert(originalDeathEvents == 2 && clearedSceneItems == 2);
    ++field<DWORD>(gameData, 0x10);
    assert(bossPeriodicItemDispatch(gameData + 0x4418, nullptr) == 1 && periodicDispatchCalls == 2);
    bossPeriodicItemReceived(listener, nullptr, 0x0fae, periodicItems);
    assert(receivedDispatches == 2);
    field<int>(ruleData, 8) = 2;
    void* kickBombGame = nullptr;
    assert(isCompetitiveBossDeath(listener, 0x0fa7, bossDeath, &kickBombGame) && kickBombGame == gameData);
    std::puts("PASS: Boss death clears visible items and stops periodic birds; new round restores dispatch");
    testSpecialActivities();
    if (!bossOnly)
        std::puts("PASS: native practice initialization, scene items, team bases and per-map football dispatch");
    return 0;
}
