#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cassert>
#include <cmath>
#include <cstdio>
#include <cstdint>
#include <cstring>

// The executable's PE image reserves the fixture arena before the CRT creates
// any heaps, which can otherwise occupy legacy addresses. No game is loaded,
// attached or injected. Original targets below are ABI-correct fixture stubs.
__attribute__((section(".qqtfixture"), used)) static unsigned char fixtureArena[0x470000];
static unsigned protectCalls = 0, failProtectAt = 0;
static BOOL WINAPI FixtureProtect(LPVOID at, SIZE_T size, DWORD mode, PDWORD old) {
    if (++protectCalls == failProtectAt) return FALSE;
    return VirtualProtect(at, size, mode, old);
}
#define VirtualProtect FixtureProtect
#include "forest_grass_visibility.h"
#include "trap_speed_balance.h"
#include "hero_barrel_chain.h"
#undef VirtualProtect

template<class T> static T& field(void* at, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(at) + offset);
}
static unsigned char game[0x5200], avatarActor[0x818], alternateActor[0x818], bubble[0x60];
static auto* const avatar = avatarActor + 0x318;
static auto* const alternate = alternateActor + 0x318;
static unsigned char grass[0x40], otherElement[0x40], barrel[0x40];
static unsigned char trapA[0xc0], trapB[0xc0], playerA[0x410], playerB[0x410];
static std::int64_t speedA = 100, speedB = 100, replacedSpeed = 100;
static int canopyIDs[13][15], obstacleIDs[13][15];
static int* canopyRows[13];
static int* obstacleRows[13];
static void* canopy[13][15];
static void* obstacles[13][15];
static unsigned avatarDraws = 0, alternateDraws = 0, bubbleDraws = 0;
static unsigned emotionDraws = 0;
static unsigned arrowDraws = 0;
static unsigned char emotion[16], emotionController[16];
static unsigned char arrow[16];
static bool emulateNativeEmotion = false;
static void __fastcall EmotionStub(void* value, void*) {
    assert(value == emotion);
    ++emotionDraws;
}
static void __fastcall ArrowStub(void* value, void*) {
    assert(value == arrow);
    ++arrowDraws;
}
static int __fastcall StateStub(void* value, void*) {
    assert(value == emotionController);
    return field<int>(value, 0);
}
// Explicit stand-in for the native unobstructed overlay path. The production
// wrapper must leave that path alone and supplement only its hidden exits.
static void NativeEmotionStub(void* value, int limit) {
    if (!emulateNativeEmotion || !field<void*>(value, 0x108)) return;
    const int state = field<int>(emotionController, 0);
    if (state == 8 || state == 12 ||
        (state == 7 && field<int>(emotionController, 8) >= limit)) return;
    const int row = int(field<float>(value, 0x24)) / 40;
    const int col = int(field<float>(value, 0x20)) / 40;
    if (!canopy[row][col]) EmotionStub(emotion, nullptr);
}
static unsigned attributes = 0, otherAttributes = 0, inits = 0, destroys = 0;
static unsigned moveCalls = 0, rebuildCalls = 0, expandCalls = 0;
static void* expectedMoveGrid = nullptr;
static void* expectedOutputs[4];
static unsigned char treeHead[0x30], nodeA[0x30], nodeB[0x30];
static unsigned char chainBubbleA[0x60], chainBubbleB[0x60];
static void* edgeA[8];
static void* edgeB[8];
static unsigned char motionToken;

static void* actors() { return game + 0x1310; }
static void* bombs() { return game + 0x2250; }
static void* layer() { return reinterpret_cast<void*>(0x806a78); }

static void jump(std::uintptr_t at, std::uintptr_t target, unsigned char opcode = 0xe9) {
    auto* bytes = reinterpret_cast<unsigned char*>(at);
    bytes[0] = opcode;
    const std::uint32_t delta = static_cast<std::uint32_t>(target - at - 5);
    std::memcpy(bytes + 1, &delta, 4);
    FlushInstructionCache(GetCurrentProcess(), bytes, 5);
}
static void slot(std::uintptr_t at, std::uintptr_t target) {
    *reinterpret_cast<std::uint32_t*>(at) = static_cast<std::uint32_t>(target);
}
template<class T> static T callTarget(std::uintptr_t at) {
    assert(*reinterpret_cast<unsigned char*>(at) == 0xe8);
    return reinterpret_cast<T>(at + 5 + *reinterpret_cast<std::int32_t*>(at + 1));
}
static void __fastcall AvatarStub(void* value, void*) {
    assert(value == avatar || value == alternate);
    ++avatarDraws;
    NativeEmotionStub(value, 5000);
}
static void __fastcall AlternateStub(void* value, void*) {
    assert(value == alternate);
    ++alternateDraws;
    NativeEmotionStub(value, 3600000);
}
static void __fastcall BubbleStub(void* value, void*) {
    assert(value == bubble);
    ++bubbleDraws;
}
static void* __fastcall LookupStub(void* grid, void*, short row, short column) {
    assert(grid == game + 0x2188 || grid == game + 0x213c);
    if (row < 0 || column < 0 || row >= 13 || column >= 15) return nullptr;
    return grid == game + 0x2188 ? obstacles[row][column] : canopy[row][column];
}
static bool __cdecl EqualStub(const char* left, const void* right) {
    return right && !std::strcmp(left, static_cast<const char*>(right));
}
static void __fastcall AttributeStub(void* trap, void*, const void* name,
                                    const void* value, void* player) {
    assert(trap == trapA || trap == trapB);
    ++attributes;
    if (name && !std::strcmp(static_cast<const char*>(name), "SpeedDel")) {
        if (player && value && field<void*>(player, 0x400))
            *field<std::int64_t*>(player, 0x400) += *static_cast<const int*>(value);
    } else ++otherAttributes;
}
static void __fastcall InitStub(void* trap, void*) {
    assert(trap == trapA || trap == trapB);
    ++inits;
}
static void* __fastcall DestroyStub(void* trap, void*, unsigned char flags) {
    assert((trap == trapA || trap == trapB) && flags == 1);
    ++destroys;
    return trap;
}
static void __fastcall MoveStub(void* grid, void*, void* element,
                               short row, short column, int duration, int flags) {
    assert(grid == expectedMoveGrid && element == barrel);
    assert(duration == 200 && flags == 17);
    ++moveCalls;
    const short oldRow = field<short>(element, 8), oldColumn = field<short>(element, 10);
    obstacles[oldRow][oldColumn] = nullptr;
    obstacles[row][column] = element;
    field<short>(element, 8) = row;
    field<short>(element, 10) = column;
    field<int>(element, 0xc) = 3;
    field<void*>(element, 0x18) = &motionToken;
}
static unsigned short __fastcall ReachStub(void* manager, void*, void* value,
                                          unsigned char direction) {
    assert(manager == bombs() && value && direction <= 4);
    return 10;
}
static void __fastcall NextStub(void** current, void*) {
    assert(*current == nodeA || *current == nodeB);
    *current = *current == nodeA ? nodeB : treeHead;
}
static void __fastcall RebuildStub(void* manager, void*) {
    assert(manager == bombs());
    // Native appending is represented by a stub, while traversal, preflight,
    // clearing and the source-cell reach check are the production functions.
    assert(field<void*>(nodeA, 0x1c) == field<void*>(nodeA, 0x18));
    assert(field<void*>(nodeB, 0x1c) == field<void*>(nodeB, 0x18));
    ++rebuildCalls;
    using Reach = unsigned short (__thiscall*)(void*, void*, unsigned char);
    const auto reach = callTarget<Reach>(0x5d3f49)(manager, chainBubbleA, 0);
    const int distance = field<short>(chainBubbleB, 0x2a) - field<short>(chainBubbleA, 0x2a);
    if (distance > 0 && distance <= reach) {
        edgeA[0] = chainBubbleB;
        edgeB[0] = chainBubbleA;
        field<void*>(nodeA, 0x1c) = edgeA + 1;
        field<void*>(nodeB, 0x1c) = edgeB + 1;
    }
}
static void __fastcall ExpandStub(void* manager, void*, void* first, void* second,
                                 void* third, void* fourth) {
    assert(manager == bombs());
    assert(first == expectedOutputs[0] && second == expectedOutputs[1] &&
           third == expectedOutputs[2] && fourth == expectedOutputs[3]);
    ++expandCalls;
}
static void prepareTargets() {
    jump(0x5c0bda, reinterpret_cast<std::uintptr_t>(&StateStub));
    jump(0x5ac4c8, reinterpret_cast<std::uintptr_t>(&AvatarStub));
    jump(0x5b9fa1, reinterpret_cast<std::uintptr_t>(&AlternateStub));
    jump(0x5df543, reinterpret_cast<std::uintptr_t>(&BubbleStub));
    jump(0x5d865c, reinterpret_cast<std::uintptr_t>(&LookupStub));
    jump(0x5fa37a, reinterpret_cast<std::uintptr_t>(&AttributeStub));
    jump(0x5f96cd, reinterpret_cast<std::uintptr_t>(&InitStub));
    jump(0x5f945b, reinterpret_cast<std::uintptr_t>(&DestroyStub));
    jump(0x5d88d4, reinterpret_cast<std::uintptr_t>(&MoveStub));
    jump(0x5d476f, reinterpret_cast<std::uintptr_t>(&ReachStub));
    jump(0x5d605c, reinterpret_cast<std::uintptr_t>(&NextStub));
    jump(0x5d3fee, reinterpret_cast<std::uintptr_t>(&RebuildStub));
    jump(0x5d4937, reinterpret_cast<std::uintptr_t>(&ExpandStub));
    slot(0x862050, reinterpret_cast<std::uintptr_t>(&EqualStub));
}
static constexpr std::uintptr_t forestSites[] = {0x7a1bc0, 0x7a1d20, 0x7a1f48, 0x7a1e54, 0x7a35d8};
static constexpr std::uintptr_t forestOriginals[] = {0x5ac4c8, 0x5ac4c8, 0x5ac4c8, 0x5b9fa1, 0x5df543};
static constexpr std::uintptr_t trapSites[] = {0x5fa35d, 0x5f994c, 0x5fad03, 0x7a3e1c, 0x7a3e0c};
static constexpr std::uintptr_t barrelSites[] = {0x6042bb, 0x5d3f49, 0x5d444e, 0x5d44ac, 0x5d450e, 0x5d456f, 0x60e82f};

static void prepareForest() {
    QqtForestGrassVisibility::installed = false;
    for (unsigned i = 0; i != 5; ++i) slot(forestSites[i], forestOriginals[i]);
}
static void prepareTrap() {
    QqtTrapSpeedBalance::installed = false;
    for (unsigned i = 0; i != 3; ++i) {
        jump(trapSites[i], 0x5fa37a, 0xe8);
        *reinterpret_cast<unsigned char*>(trapSites[i] + 5) = 0xc3;
    }
    slot(trapSites[3], 0x5f96cd);
    slot(trapSites[4], 0x5f945b);
}
static void prepareBarrel() {
    QqtHeroBarrelChain::installed = false;
    for (unsigned i = 0; i != 7; ++i) {
        jump(barrelSites[i], i == 0 ? 0x5d88d4 : i == 6 ? 0x5d4937 : 0x5d476f, 0xe8);
        *reinterpret_cast<unsigned char*>(barrelSites[i] + 5) = 0xc3;
    }
}
static void testInstallers() {
    auto verify = [](const std::uintptr_t* addresses, unsigned count, auto prepare, auto install) {
        unsigned char before[7][5] = {};
        prepare();
        for (unsigned i = 0; i != count; ++i) std::memcpy(before[i], reinterpret_cast<void*>(addresses[i]), 5);
        for (unsigned mismatch = 0; mismatch != count; ++mismatch) {
            prepare();
            *reinterpret_cast<unsigned char*>(addresses[mismatch]) ^= 1;
            unsigned char altered[7][5] = {};
            for (unsigned i = 0; i != count; ++i) std::memcpy(altered[i], reinterpret_cast<void*>(addresses[i]), 5);
            protectCalls = failProtectAt = 0;
            assert(!install() && protectCalls == 0);
            for (unsigned i = 0; i != count; ++i)
                assert(!std::memcmp(altered[i], reinterpret_cast<void*>(addresses[i]), 5));
        }
        for (unsigned failure = 0; failure != count; ++failure) {
            prepare();
            protectCalls = 0;
            failProtectAt = failure * 2 + 1;
            assert(!install());
            for (unsigned i = 0; i != count; ++i)
                assert(!std::memcmp(before[i], reinterpret_cast<void*>(addresses[i]), 5));
        }
        prepare();
        protectCalls = failProtectAt = 0;
        assert(install());
        const auto calls = protectCalls;
        assert(install() && calls == protectCalls);
    };
    verify(forestSites, 5, prepareForest, QqtForestGrassVisibility::Install);
    verify(trapSites, 5, prepareTrap, QqtTrapSpeedBalance::Install);
    verify(barrelSites, 7, prepareBarrel, QqtHeroBarrelChain::Install);
    std::puts("PASS installers: 17 exact-site mismatches, 17 write failures with rollback, three idempotent installs");
}
static void prepareScene() {
    std::memset(game, 0, sizeof(game));
    field<int>(layer(), 0x12) = 112;
    field<void*>(layer(), 0x7d4) = game;
    field<int>(actors(), 0x3b78) = 15;
    field<int>(actors(), 0x3b7c) = 13;
    for (unsigned i = 0; i != 13; ++i) {
        canopyRows[i] = canopyIDs[i];
        obstacleRows[i] = obstacleIDs[i];
    }
    field<int**>(game + 0x213c, 0x2c) = canopyRows;
    field<int**>(game + 0x2188, 0x2c) = obstacleRows;
    field<void*>(game + 0x2188, 0x34) = actors();
    field<void*>(bombs(), 0x44) = actors();
    field<int>(grass, 4) = 6003;
    field<int>(otherElement, 4) = 6004;
    for (auto* value : {avatar, alternate}) {
        field<void*>(value, 0xe4) = actors();
        field<float>(value, 0x20) = 100.0f;
        field<float>(value, 0x24) = 140.0f;
    }
    field<void*>(bubble, 0x34) = bombs();
    field<short>(bubble, 0x28) = 3;
    field<short>(bubble, 0x2a) = 2;
    field<void*>(playerA, 0x400) = &speedA;
    field<void*>(playerB, 0x400) = &speedB;
}
static void draw(std::uintptr_t address, void* value) {
    reinterpret_cast<void (__thiscall*)(void*)>(*reinterpret_cast<std::uintptr_t*>(address))(value);
}
static void testForest() {
    canopy[3][2] = grass;
    draw(forestSites[0], avatar);
    draw(forestSites[1], avatar);
    draw(forestSites[2], avatar);
    draw(forestSites[3], alternate);
    draw(forestSites[4], bubble);
    assert(!avatarDraws && !alternateDraws && !bubbleDraws);
    canopy[3][2] = nullptr;
    obstacleIDs[3][2] = 6003;
    draw(forestSites[0], avatar);
    draw(forestSites[4], bubble);
    assert(!avatarDraws && !bubbleDraws);
    obstacles[3][2] = otherElement;
    draw(forestSites[0], avatar);
    draw(forestSites[3], alternate);
    draw(forestSites[4], bubble);
    assert(avatarDraws == 1 && alternateDraws == 1 && bubbleDraws == 1);
    obstacles[3][2] = nullptr;
    obstacleIDs[3][2] = 0;
    draw(forestSites[0], avatar);
    draw(forestSites[4], bubble);
    assert(avatarDraws == 2 && bubbleDraws == 2);
    canopy[3][2] = grass;
    field<float>(avatar, 0x20) = 140;
    draw(forestSites[0], avatar);
    assert(avatarDraws == 3);
    field<float>(avatar, 0x20) = 100;
    field<int>(layer(), 0x12) = 111;
    draw(forestSites[0], avatar);
    draw(forestSites[4], bubble);
    assert(avatarDraws == 4 && bubbleDraws == 3);
    field<int>(layer(), 0x12) = 112;
    field<void*>(avatar, 0xe4) = nullptr;
    draw(forestSites[0], avatar);
    assert(avatarDraws == 5);
    field<void*>(avatar, 0xe4) = actors();
    for (float invalid : {-1.0f, 600.0f, INFINITY, NAN}) {
        field<float>(avatar, 0x20) = invalid;
        draw(forestSites[0], avatar);
    }
    assert(avatarDraws == 9);
    field<float>(avatar, 0x20) = 100;
    field<short>(bubble, 0x28) = -1;
    draw(forestSites[4], bubble);
    assert(bubbleDraws == 4);
    canopy[3][2] = nullptr;
    std::puts("PASS forest: all five virtual slots, live grass/destruction/ID fallback, map/owner/cell boundaries");
}
static void attribute(std::uintptr_t site, void* trap, int amount, void* player, const char* name = "SpeedDel") {
    callTarget<void (__thiscall*)(void*, const void*, const void*, void*)>(site)(trap, name, &amount, player);
}
static void testHiddenEmotion() {
    void* methods[4] = {nullptr, nullptr, nullptr, reinterpret_cast<void*>(&EmotionStub)};
    field<void**>(emotion, 0) = methods;
    for (auto* value : {avatar, alternate}) {
        field<void*>(value, 0x108) = emotion;
        field<void*>(value, 0x54) = emotionController;
    }
    emulateNativeEmotion = true;
    // All three ordinary character slots and the alternate character slot.
    for (unsigned slotIndex = 0; slotIndex < 4; ++slotIndex) {
        auto* value = slotIndex == 3 ? alternate : avatar;
        field<void*>(value, 0x108) = emotion;
        field<int>(emotionController, 0) = 0;
        field<int>(layer(), 0x12) = 111;
        canopy[3][2] = otherElement;
        unsigned before = emotionDraws;
        draw(forestSites[slotIndex], value);
        assert(emotionDraws == before + 1); // ordinary shelter
        canopy[3][2] = nullptr;
        draw(forestSites[slotIndex], value);
        assert(emotionDraws == before + 2); // native visible path, no duplicate
        field<int>(layer(), 0x12) = 112;
        canopy[3][2] = grass;
        const unsigned bodies = avatarDraws + alternateDraws;
        draw(forestSites[slotIndex], value);
        assert(emotionDraws == before + 3 && avatarDraws + alternateDraws == bodies);
        canopy[3][2] = nullptr;
        obstacleIDs[3][2] = 6003;
        draw(forestSites[slotIndex], value);
        assert(emotionDraws == before + 4 && avatarDraws + alternateDraws == bodies);
        obstacleIDs[3][2] = 0; // grass destroyed
        draw(forestSites[slotIndex], value);
        assert(emotionDraws == before + 5 && avatarDraws + alternateDraws == bodies + 1);
        canopy[3][2] = grass;
        for (int state : {8, 12, 7}) {
            field<int>(emotionController, 0) = state;
            field<int>(emotionController, 8) = slotIndex == 3 ? 3600000 : 5000;
            before = emotionDraws;
            draw(forestSites[slotIndex], value);
            assert(emotionDraws == before);
        }
        field<int>(emotionController, 8) -= 1;
        draw(forestSites[slotIndex], value);
        assert(emotionDraws == before + 1);
        field<void*>(value, 0x108) = nullptr;
        draw(forestSites[slotIndex], value);
        assert(emotionDraws == before + 1);
        canopy[3][2] = nullptr;
    }
    field<void*>(alternate, 0x108) = nullptr;
    emulateNativeEmotion = false;
    std::puts("PASS hidden emotion: four avatar slots, ordinary shelter, native no-duplicate, forest canopy/obstacle ID fallback, destruction, hidden bodies, null overlay and native state/time gates");
}

static void testHiddenLocalArrow() {
    void* methods[4] = {nullptr, nullptr, nullptr, reinterpret_cast<void*>(&ArrowStub)};
    field<void**>(arrow, 0) = methods;
    canopy[3][2] = grass;
    for (unsigned i = 0; i != 4; ++i) {
        auto* value = i == 3 ? alternate : avatar;
        field<void*>(value, 0x54) = emotionController;
        field<void*>(value, 0xf4) = arrow;
        field<void*>(actors(), 0x3824) = playerA;
        field<int>(emotionController, 0) = 0;
        const auto before = arrowDraws;
        draw(forestSites[i], value);
        assert(arrowDraws == before); // a remote actor with an arrow object
        field<void*>(actors(), 0x3824) = nullptr;
        draw(forestSites[i], value);
        assert(arrowDraws == before);
        field<void*>(actors(), 0x3824) = value - 0x318;
        draw(forestSites[i], value);
        assert(arrowDraws == before + 1);
        for (int state : {8, 12, 7}) {
            field<int>(emotionController, 0) = state;
            field<int>(emotionController, 8) = i == 3 ? 3600000 : 5000;
            draw(forestSites[i], value);
        }
        assert(arrowDraws == before + 1);
        field<int>(emotionController, 0) = 0;
        field<int>(layer(), 0x12) = 910;
        draw(forestSites[i], value);
        assert(arrowDraws == before + 1); // native shelter owns its arrow
        field<int>(layer(), 0x12) = 112;
        field<void*>(value, 0xf4) = nullptr;
    }
    field<void*>(actors(), 0x3824) = nullptr;
    canopy[3][2] = nullptr;
    std::puts("PASS forest arrow: four draw slots, local actor only, native state gates and shelter ownership");
}
static void testTrap() {
    attribute(trapSites[1], trapA, 20, playerA);
    assert(speedA == 100);
    attribute(trapSites[0], trapA, -20, playerA);
    attribute(trapSites[1], trapA, 20, playerA);
    attribute(trapSites[2], trapA, 20, playerA);
    assert(speedA == 100 && QqtTrapSpeedBalance::debts.empty());
    attribute(trapSites[0], trapA, -30, playerA);
    attribute(trapSites[0], trapB, -20, playerA);
    attribute(trapSites[1], trapA, 100, playerA);
    assert(speedA == 80);
    attribute(trapSites[2], trapB, 20, playerA);
    assert(speedA == 100);
    attribute(trapSites[0], trapA, -15, playerA);
    attribute(trapSites[0], trapA, -15, playerA);
    attribute(trapSites[1], trapA, 15, playerA);
    assert(speedA == 85);
    attribute(trapSites[2], trapA, 15, playerA);
    assert(speedA == 100);
    attribute(trapSites[0], trapA, -20, playerA);
    attribute(trapSites[2], trapA, 20, playerB);
    assert(speedA == 80 && speedB == 100);
    field<void*>(playerA, 0x400) = &replacedSpeed;
    attribute(trapSites[2], trapA, 20, playerA);
    assert(replacedSpeed == 100);
    field<void*>(playerA, 0x400) = &speedA;
    draw(trapSites[3], trapA);
    assert(inits == 1 && QqtTrapSpeedBalance::debts.empty());
    attribute(trapSites[2], trapA, 20, playerA);
    assert(speedA == 80);
    speedA = 100;
    attribute(trapSites[0], trapA, 20, playerA);
    attribute(trapSites[2], trapA, -20, playerA);
    assert(speedA == 100);
    attribute(trapSites[0], trapA, -20, playerA, "PowerDel");
    attribute(trapSites[2], trapA, 20, playerA, "PowerDel");
    assert(otherAttributes == 2);
    attribute(trapSites[0], trapA, -20, playerA);
    using Destroy = void* (__thiscall*)(void*, unsigned char);
    assert(reinterpret_cast<Destroy>(*reinterpret_cast<std::uintptr_t*>(trapSites[4]))(trapA, 1) == trapA);
    assert(destroys == 1 && QqtTrapSpeedBalance::debts.empty());
    // Repeating the installed call targets also exercises ECX and callee
    // stack cleanup, rather than invoking the wrapper as a plain C function.
    speedA = 100;
    for (unsigned i = 0; i != 65536; ++i) {
        attribute(trapSites[0], trapA, -20, playerA);
        attribute(trapSites[2], trapA, 20, playerA);
        attribute(trapSites[2], trapA, 20, playerA);
    }
    assert(speedA == 100 && QqtTrapSpeedBalance::debts.empty());
    std::puts("PASS trap: unmatched/duplicate undo, overlap/partial, replacement/init/delete, other attributes, 196608 x86 installed-target invocations");
}
static void prepareTree() {
    field<unsigned>(bombs(), 0x20) = 2;
    field<void*>(bombs(), 0x18) = treeHead;
    field<void*>(treeHead, 0) = nodeA;
    field<void*>(nodeA, 0x10) = chainBubbleA;
    field<void*>(nodeB, 0x10) = chainBubbleB;
    for (auto pair : {std::pair<void*, void**>(nodeA, edgeA), std::pair<void*, void**>(nodeB, edgeB)}) {
        field<void*>(pair.first, 0x18) = pair.second;
        field<void*>(pair.first, 0x1c) = pair.second + 1;
        field<void*>(pair.first, 0x20) = pair.second + 8;
    }
    field<short>(chainBubbleA, 0x28) = field<short>(chainBubbleB, 0x28) = 3;
    field<short>(chainBubbleA, 0x2a) = 2;
    field<short>(chainBubbleB, 0x2a) = 8;
}
static void expand() {
    callTarget<void (__thiscall*)(void*, void*, void*, void*, void*)>(0x60e82f)(bombs(),
        expectedOutputs[0], expectedOutputs[1], expectedOutputs[2], expectedOutputs[3]);
}
static void testBarrel() {
    field<int>(layer(), 0x12) = 1201;
    field<std::uint32_t>(game, 0x10) = 77;
    field<int>(barrel, 4) = 12004;
    field<short>(barrel, 8) = 3;
    field<short>(barrel, 10) = 5;
    obstacles[3][5] = barrel;
    prepareTree();
    expectedMoveGrid = game + 0x2188;
    using Move = void (__thiscall*)(void*, void*, short, short, int, int);
    callTarget<Move>(0x6042bb)(expectedMoveGrid, barrel, 4, 5, 200, 17);
    assert(moveCalls == 1 && rebuildCalls == 1 && QqtHeroBarrelChain::moving.size() == 1);
    assert(obstacles[3][5] == nullptr && obstacles[4][5] == barrel);
    assert(field<void*>(nodeA, 0x1c) == field<void*>(nodeA, 0x18));
    using Reach = unsigned short (__thiscall*)(void*, void*, unsigned char);
    const short rows[] = {3, 6, 3, 1}, columns[] = {2, 5, 8, 5};
    const unsigned short expected[] = {2, 2, 2, 1};
    for (unsigned direction = 0; direction != 4; ++direction) {
        field<short>(bubble, 0x28) = rows[direction];
        field<short>(bubble, 0x2a) = columns[direction];
        for (unsigned i = 1; i != 6; ++i)
            assert(callTarget<Reach>(barrelSites[i])(bombs(), bubble, static_cast<unsigned char>(direction)) == expected[direction]);
    }
    assert(callTarget<Reach>(barrelSites[1])(bombs(), bubble, 4) == 10);
    expand();
    assert(rebuildCalls == 2 && expandCalls == 1);
    field<int>(barrel, 0xc) = 0;
    field<void*>(barrel, 0x18) = nullptr;
    expand();
    assert(rebuildCalls == 3 && expandCalls == 2 && QqtHeroBarrelChain::moving.empty());
    assert(field<void*>(nodeA, 0x1c) == edgeA + 1);
    // Layout rejection is atomic even when the first vector is valid.
    const auto savedEnd = field<void*>(nodeA, 0x1c);
    field<std::uintptr_t>(nodeB, 0x1c) += 1;
    assert(!QqtHeroBarrelChain::Rebuild(bombs()));
    assert(field<void*>(nodeA, 0x1c) == savedEnd && rebuildCalls == 3);
    field<void*>(nodeB, 0x1c) = edgeB + 1;
    QqtHeroBarrelChain::moving.push_back({game, 77, barrel, 3, 5, 4, 5});
    obstacles[4][5] = nullptr;
    expand();
    assert(QqtHeroBarrelChain::moving.empty() && expandCalls == 3);
    QqtHeroBarrelChain::moving.push_back({game, 77, barrel, 3, 5, 4, 5});
    field<std::uint32_t>(game, 0x10) = 78;
    expand();
    assert(QqtHeroBarrelChain::moving.empty());
    field<int>(layer(), 0x12) = 701;
    const unsigned savedRebuilds = rebuildCalls;
    field<short>(barrel, 8) = 4;
    field<short>(barrel, 10) = 5;
    callTarget<Move>(0x6042bb)(expectedMoveGrid, barrel, 5, 5, 200, 17);
    assert(moveCalls == 2 && rebuildCalls == savedRebuilds);
    std::puts("PASS barrel: five range sites/four rays, move ABI, all four expansion outputs, source reservation release, layout preflight, deletion/epoch/map scope");
}
int main() {
    static_assert(sizeof(void*) == 4, "Execute with genuine x86 conventions");
    const auto arenaBegin = reinterpret_cast<std::uintptr_t>(fixtureArena);
    assert(reinterpret_cast<std::uintptr_t>(GetModuleHandleW(nullptr)) == 0x400000);
    assert(arenaBegin <= 0x5ac4c8 && arenaBegin + sizeof(fixtureArena) > 0x862054);
    DWORD oldProtection = 0;
    assert(VirtualProtect(fixtureArena, sizeof(fixtureArena), PAGE_EXECUTE_READWRITE, &oldProtection));
    prepareTargets();
    testInstallers();
    prepareScene();
    testForest();
    testHiddenEmotion();
    testHiddenLocalArrow();
    testTrap();
    expectedOutputs[0] = avatar;
    expectedOutputs[1] = alternate;
    expectedOutputs[2] = bubble;
    expectedOutputs[3] = grass;
    testBarrel();
    DWORD unused = 0;
    assert(VirtualProtect(fixtureArena, sizeof(fixtureArena), oldProtection, &unused));
    std::puts("PASS ordinary fixed-address x86 fixture; native game scene and multiplayer still require acceptance");
}
