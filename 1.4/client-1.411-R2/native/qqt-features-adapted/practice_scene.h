#pragma once
#include "online_bun_spawn.h"
#include "../qqt-features/competitive_seat_spawn.h"
#ifdef QQT_PRACTICE_SCENE_PREDICTOR
extern "C" void qqt_practice_checkpoint_note_seed(uint32_t seed);
#endif
struct PracticeRuleLimit { uintptr_t table, original; };
static constexpr PracticeRuleLimit practiceRuleLimits[] = {
    {0x7a37f0, 0x5f4d51}, {0x7a44fc, 0x5f4d51}, {0x7a44b0, 0x5f4d51},
    {0x7a4464, 0x60b3e7}, {0x7a4418, 0x60b1d9}, {0x7a43cc, 0x5f4d51},
    {0x7a4380, 0x5f4d51}, {0x7a4334, 0x5f4d51}, {0x7a4250, 0x5f4d51},
    {0x7a429c, 0x6094d6},
};
static uintptr_t practiceOriginalLimit(void* rule) {
    if (rule) for (const auto& entry : practiceRuleLimits)
        if (field<uintptr_t>(rule, 0) == entry.table) return entry.original;
    return 0x5f4d51;
}
static void* __cdecl practiceRule(void* game, int mode) {
#ifdef QQT_PRACTICE_SCENE_PREDICTOR
    // A rebuild may reuse the same address and may fail. Revoke the old
    // operation owner before entering native construction; only success
    // below binds a new construction generation.
    localOperationConstructedGame = nullptr;
#endif
    using Factory = void* (__cdecl*)(void*, int);
#ifdef QQT_PRACTICE_SCENE_PREDICTOR
    practiceTracef("rule enter game=%08x mode=%d\n", static_cast<unsigned>(reinterpret_cast<uintptr_t>(game)), mode);
#endif
    if (!inPractice()) {
        void* result = native<Factory>(0x5f47a9)(game, mode);
#ifdef QQT_PRACTICE_SCENE_PREDICTOR
        if (result) {
            localOperationSceneConstructed(game, mode);
            qqt_bubble_fallback::sceneConstructed(game);
#ifdef QQT_NPC_INTENT_NATIVE
            native_npc_intent::constructed(game);
#endif
        }
#endif
        return result;
    }
    if (practiceRole) {
        // Both copies feed native player construction. Change only the solo
        // practice GAME_BEGIN rows, leaving the account and room role intact.
        if (!qqt_practice::selectCharacter(static_cast<unsigned char*>(game) + 0x14, practiceRole) ||
            !qqt_practice::selectCharacter(static_cast<unsigned char*>(clientLayer()) + 0x0e, practiceRole)) return nullptr;
    }
    if (practiceAdventure) {
        // The game constructor already copied GAME_BEGIN into game+0x14.
        // Update both that owned copy (used to construct PVE stats) and the
        // layer's presentation copy. Updating only the layer leaves gameplay
        // at the original tutorial level. Player rows are packed 0x49 bytes.
        auto* layer = static_cast<unsigned char*>(clientLayer());
        unsigned count = std::min<unsigned>(field<unsigned char>(layer, 0x20), 8);
        for (unsigned i = 0; i < count; ++i)
            field<uint32_t>(layer, 0x21 + i * 0x49 + 8) = adventurePoints[practiceLevel];
        count = std::min<unsigned>(field<unsigned char>(game, 0x26), 8);
        for (unsigned i = 0; i < count; ++i)
            field<uint32_t>(game, 0x27 + i * 0x49 + 8) = adventurePoints[practiceLevel];
    } else {
        if (!qqt_practice::applyRecipe(static_cast<unsigned char*>(game) + 0x14, practiceRecipe) ||
            !qqt_practice::applyRecipe(static_cast<unsigned char*>(clientLayer()) + 0x0e, practiceRecipe)) return nullptr;
    }
#ifdef QQT_PRACTICE_SCENE_PREDICTOR
    // The game constructor has already set game+0x10 to GetTickCount. Record
    // that scene-init seed before the real rule factory consumes it.
    if (practiceAdventure) qqt_practice_checkpoint_note_seed(field<uint32_t>(game, 0x10));
    practiceTracef("rule seed=%08x noted\n", field<uint32_t>(game, 0x10));
#endif
    // Special competitive maps need their own native controller: rule 3 owns
    // bun scoring and rule 13 owns tank bases, floor and dedicated pickups.
    // Adventure practice continues to use the original PVE controller.
    const int modeToCreate = practiceAdventure ? 0x0c : practiceNativeRule;
    void* result = native<Factory>(0x5f47a9)(game, modeToCreate);
#ifdef QQT_PRACTICE_SCENE_PREDICTOR
    practiceTracef("rule factory result=%08x\n", static_cast<unsigned>(reinterpret_cast<uintptr_t>(result)));
    if (result) {
        qqt_bubble_fallback::sceneConstructed(game);
        // This factory invocation is a real construction boundary. The same
        // allocation address can be reused; game+0x10 is mutable game data.
        resetPseudoClient();
        ++practiceSceneGeneration;
        if (!practiceSceneGeneration) ++practiceSceneGeneration;
        activeConstructedGame = game;
        practicePositionSceneConstructed();
        practiceGrantedScene = false;
    }
    if (result) localOperationSceneConstructed(game, modeToCreate);
#endif
    return result;
}
using InitScene = unsigned char (__thiscall*)(void*, void*, void*);
static bool soloTeamPractice(void* begin) {
    return inPractice() && !practiceAdventure && qqt_practice::teamRule(practiceNativeRule)
        && qqt_practice::singlePlayer(begin);
}
static unsigned char __fastcall practiceTeamSpawn(void* scene, void*, void* begin, void* map) {
    if (!inPractice() && scene && begin && map && field<unsigned>(map,0x24)==3) {
        qqt_online_bun::Layout layout;
        if (!qqt_online_bun::layout(begin,layout) || layout.countA!=layout.countB) return 0;
        const unsigned a=field<unsigned>(map,0x363c),b=field<unsigned>(map,0x3660);
        if (layout.countA>a || layout.countB>b) return 0;
        // Retain the bounded original-map checks, but never stage borrowed
        // cells or invoke the single-pool constructor for an online Bun game.
        qqt_online_bun::Plan checked;
        if (!qqt_online_bun::makePlan(begin,map,checked)) return 0;
    }
    if (!soloTeamPractice(begin)) return QqtSeatSpawn::Initialize(0x5b68d3, scene, begin, map);
    qqt_practice::assignSoloTeam(begin, practiceNativeRule);
    // Team initialization rejects an odd player count. Reuse the original
    // single-player constructor and temporarily hide group B's spawn cells so
    // the native constructor both places and registers the actor in group A.
    // Moving it after construction leaves the map's object grid at the old
    // cell and crashes its first update.
    if (!map || field<unsigned>(map, 0x363c) == 0 || field<unsigned>(map, 0x363c) > 8 ||
        field<unsigned>(map, 0x3660) == 0 || field<unsigned>(map, 0x3660) > 8)
        return 0;
    // The single-player constructor registers map deal data before the
    // rule-specific objective initializer runs. Keep the live map aligned
    // with the controller selected by practiceRule for the whole scene.
    auto& mapRule = field<unsigned>(map, 0x24);
    auto& secondTeamSpawns = field<unsigned>(map, 0x3660);
    const auto savedSecondTeamSpawns = secondTeamSpawns;
    mapRule = static_cast<unsigned>(practiceNativeRule);
    secondTeamSpawns = 0;
    const unsigned char ok = native<InitScene>(0x5b653f)(scene, begin, map);
    secondTeamSpawns = savedSecondTeamSpawns;
    void* player = ok ? field<void*>(scene, 0x3828) : nullptr;
    if (!player) return 0;
    return ok;
}
static unsigned char practiceBases(uintptr_t entry, void* scene, void* begin, void* map) {
    if (!soloTeamPractice(begin)) return native<InitScene>(entry)(scene, begin, map);
    if (!map) return 0;
    unsigned char teams[qqt_practice::beginSize];
    qqt_practice::objectiveTeams(begin, teams);
    return native<InitScene>(entry)(scene, teams, map);
}
static unsigned char __fastcall practiceTankBases(void* scene, void*, void* begin, void* map) {
    return practiceBases(0x5b748f, scene, begin, map);
}
static unsigned char __fastcall practiceBunBases(void* scene, void*, void* begin, void* map) {
    return practiceBases(0x5b720c, scene, begin, map);
}
static unsigned char __fastcall practiceSculptureBases(void* scene, void*, void* begin, void* map) {
    return practiceBases(0x5b7355, scene, begin, map);
}
static unsigned char __fastcall practiceMechanicalBases(void* scene, void*, void* begin, void* map) {
    return practiceBases(0x5b75c9, scene, begin, map);
}
static int practiceGridExtent(void* value) {
    int result = field<int>(value, 0);
    using Read = void (__thiscall*)(void*, int, int*);
    native<Read>(0x5bdbc4)(value, 0, &result);
    return result;
}
static void repairPracticeGrid(void* grid) {
    if (!grid || !inPractice() || practiceAdventure ||
        !qqt_practice::teamRule(practiceNativeRule)) return;
    const int rows = practiceGridExtent(static_cast<unsigned char*>(grid) + 0x18);
    const int columns = practiceGridExtent(static_cast<unsigned char*>(grid) + 0x04);
    if (rows <= 0 || rows > 256 || columns <= 0 || columns > 256) return;
    auto** ids = field<int**>(grid, 0x2c);
    auto*** objects = field<void***>(grid, 0x30);
    if (!ids || !objects) return;
    for (int row = 0; row < rows; ++row) {
        int* idRow = ids[row];
        void** objectRow = objects[row];
        if (!idRow || !objectRow) continue;
        for (int column = 0; column < columns; ++column) {
            // The native tick assumes every positive deal ID has an object
            // and dereferences it without a null check at 0x005D8AE1. Local
            // team practice can retain an ID after its serverless object was
            // removed. Clear that stale cell before entering the native tick.
            if (idRow[column] > 0 && !objectRow[column]) idRow[column] = 0;
        }
    }
}
static void __fastcall practiceGridTick(void* grid, void*, int elapsed) {
    repairPracticeGrid(grid);
    using Tick = void (__thiscall*)(void*, int);
    native<Tick>(0x5d8a77)(grid, elapsed);
}
// Restrict flag changes to the native map decoder and item generator. Other
// game initialization still sees a local practice session, never an online one.
class PracticeFlagScope {
    unsigned char& flag;
    const unsigned char saved;
public:
    explicit PracticeFlagScope(bool suspend) : flag(field<unsigned char>(clientLayer(), 0x56f04)), saved(flag) {
        if (suspend) flag = 0;
    }
    ~PracticeFlagScope() { flag = saved; }
};
static unsigned char __fastcall practiceDecodeMap(void* map, void*, const char* filename) {
    using Decode = unsigned char (__thiscall*)(void*, const char*);
    const bool competitive = inPractice() && !practiceAdventure;
    if (!competitive) return native<Decode>(0x87c386)(map, filename);
    void* game = field<void*>(clientLayer(), 0x7d4);
    if (!game || !qqt_practice::applyRecipe(static_cast<unsigned char*>(game) + 0x14, practiceRecipe) ||
        !qqt_practice::applyRecipe(static_cast<unsigned char*>(clientLayer()) + 0x0e, practiceRecipe)) return 0;
    PracticeFlagScope scope(true);
    // The native map constructor leaves objective metadata uninitialized.
    // Rules 1/2/4/5/8 skip it during decoding, so comparing that stack memory
    // with a zero-objective recipe can reject a valid map and open a modal
    // error dialog. Initialize only this count and its eight coordinate pairs;
    // objective modes still decode and validate their real file values below.
    std::memset(static_cast<unsigned char*>(map) + 0x3684, 0,
        sizeof(uint32_t) + sizeof(practiceRecipe.objectives));
    const unsigned char ok = native<Decode>(0x87c386)(map, filename);
    if (!ok || field<unsigned>(map, 0x24) != practiceRecipe.rule ||
        field<unsigned>(map, 0x3684) != practiceRecipe.objectiveCount) return 0;
    for (unsigned i = 0; i < practiceRecipe.objectiveCount * 2U; ++i)
        if (field<uint16_t>(map, 0x3688 + i * 2) != practiceRecipe.objectives[i]) return 0;
    return ok;
}
static void __fastcall practiceSceneItems(void* map, void*, int players, int count, void* items, void* output) {
    using Generate = void (__thiscall*)(void*, int, int, const void*, void*);
    const bool competitive = inPractice() && !practiceAdventure;
    uint8_t scratch[606];
    const void* source = competitive ? qqt_practice::generationItems(count, items, scratch) : items;
    PracticeFlagScope scope(competitive);
    native<Generate>(0x5c2ce7)(map, players, count, source, output);
}
