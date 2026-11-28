// Executes the production rule-factory wrapper against a synthetic native
// factory. This is lifecycle/scope evidence, not a running-game acceptance.
#define QQT_NPC_PREDICTION_TEST
#define QQT_GAMEPLAY_TEST
#define QQT_TURN_TEST_GLOBALS
#include "features.cpp"
#include <cassert>
#include <initializer_list>

static unsigned char sceneGame[0x5200] = {};
static unsigned char sceneActor[0x800] = {};
static int rule;
static bool succeeds = true;
static int expectedMode = 1;
static unsigned adventureCalls = 0, competitiveCalls = 0;
static int lastElapsed = 0;
static void __fastcall adventureTick(void* actor, void*, int elapsed) {
    assert(field<uintptr_t>(actor, 0) == qqt_local_operation_actors::kAdventure.table);
    ++adventureCalls; lastElapsed = elapsed;
}
static void __fastcall competitiveTick(void* actor, void*, int elapsed) {
    assert(field<uintptr_t>(actor, 0) == qqt_local_operation_actors::kCompetitive.table);
    ++competitiveCalls; lastElapsed = elapsed;
}
static void* __cdecl factory(void* game, int mode) {
    assert(game == sceneGame && mode == expectedMode);
    assert(!localOperationScope(game));
    return succeeds ? &rule : nullptr;
}
static uintptr_t gameplayTestAddress(uintptr_t address) {
    if (address == qqt_local_operation_actors::kAdventure.tick) return reinterpret_cast<uintptr_t>(&adventureTick);
    if (address == qqt_local_operation_actors::kCompetitive.tick) return reinterpret_cast<uintptr_t>(&competitiveTick);
    assert(address == 0x5f47a9);
    return reinterpret_cast<uintptr_t>(&factory);
}

int main() {
    supported = true;
    localOperationEnabled = true;
    field<void*>(clientLayer(), 0x7d4) = sceneGame;
    field<int>(sceneGame, 8) = 1;
    field<void*>(sceneGame, 0x4b34) = sceneActor;
    field<uintptr_t>(sceneActor, 0) = 0x7a1e60;
    field<void*>(sceneActor, 0x3fc) = sceneGame + 0x1310;
    assert(!localOperationScope(sceneGame));

    // Opening practice beforehand is not a precondition for the online mode.
    field<unsigned char>(clientLayer(), 0x56f04) = 0;
    assert(practiceSceneGeneration == 0);
    assert(practiceRule(sceneGame, 1) == &rule);
    assert(localOperationSceneGeneration == 1 && localOperationConstructedGame == sceneGame);
    assert(localOperationScope(sceneGame) && practiceSceneGeneration == 0);
    assert(practiceRule(sceneGame, 1) == &rule);
    assert(localOperationSceneGeneration == 2 && localOperationScope(sceneGame));
    succeeds = false;
    assert(practiceRule(sceneGame, 1) == nullptr && localOperationSceneGeneration == 2);
    assert(!localOperationScope(sceneGame));
    succeeds = true;
    assert(practiceRule(sceneGame, 1) == &rule && localOperationSceneGeneration == 3);
    assert(localOperationScope(sceneGame));
    assert(!localOperationScope(nullptr));
    field<uintptr_t>(sceneActor, 0) = 0x123456;
    assert(!localOperationScope(sceneGame));
    field<uintptr_t>(sceneActor, 0) = 0x7a1e60;

    // A mine competitive player must use its smaller native base-class tick;
    // the adventure extension must never be called on this class.
    field<uintptr_t>(sceneActor, 0) = qqt_local_operation_actors::kCompetitive.table;
    assert(localOperationScope(sceneGame));
    auto completed = localOperationHUDCompleted;
    localOperationCompetitivePlayerTick(sceneActor, nullptr, 7);
    assert(competitiveCalls == 1 && adventureCalls == 0 && lastElapsed == 7);
    assert(localOperationHUDCompleted == completed + 1);
    localOperationCompetitivePlayerTick(sceneActor, nullptr, 0);
    assert(competitiveCalls == 2 && localOperationHUDCompleted == completed + 1);
    field<int>(sceneGame, 4) = 16;
    localOperationFullGame = sceneGame; localOperationFullActor = sceneActor;
    localOperationLocalElapsed = 3;
    localOperationCompetitivePlayerTick(sceneActor, nullptr, 16);
    assert(competitiveCalls == 3 && lastElapsed == 3 && field<int>(sceneGame, 4) == 16);
    localOperationFullGame = nullptr; localOperationFullActor = nullptr;
    field<uint32_t>(sceneGame, 0x4b48) = 0;
    localOperationWorldClock.reset();
    localOperationSceneTick(sceneGame + 0x1310, nullptr, 1);
    assert(competitiveCalls == 4 && lastElapsed == 1 && field<uint32_t>(sceneGame, 0x4b48) == 1);
    field<uintptr_t>(sceneActor, 0) = qqt_local_operation_actors::kAdventure.table;
    localOperationPlayerTick(sceneActor, nullptr, 5);
    assert(adventureCalls == 1 && competitiveCalls == 4 && lastElapsed == 5);

    // The native FPS string is forwarded verbatim. The native callsite already
    // supplies the complete "FPS:<count>" value from its 30-frame measurement;
    // no operation counter, cosmetic range or synthetic fallback is used here.
    char hud[32]{};
    assert(localOperationHUDFormat(hud, "%s", "FPS:30") == 6);
    assert(std::strcmp(hud, "FPS:30") == 0 && std::strcmp(localOperationHUDText, "FPS:30") == 0 &&
           localOperationHUDValue == 30);
    assert(localOperationHUDFormat(hud, "FPS:%s", "128") == 7);
    assert(std::strcmp(hud, "FPS:128") == 0 && localOperationHUDValue == 128);
    // A first native sample may legitimately be zero until 30 frames exist.
    assert(localOperationHUDFormat(hud, "%s", "FPS:0") == 5);
    assert(std::strcmp(hud, "FPS:0") == 0 && localOperationHUDValue == 0);
    assert(localOperationHUDFormat(hud, nullptr, "FPS:1") == 0);
    assert(localOperationHUDFormat(hud, "%s", nullptr) == 0);

    std::puts("PASS production online factory wrapper, same-address reconstruction, failure, unsupported actor scope and native FPS passthrough");
    return 0;
}
