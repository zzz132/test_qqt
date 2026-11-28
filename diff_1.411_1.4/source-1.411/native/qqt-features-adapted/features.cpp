// Optional Python 2.3 extension for the resource-verified legacy client.
// All native calls run on the client's UI/render thread. No account or
// gameplay equipment data is modified by the appearance switch.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include "../common/held_direction_keys.h"
#include "../qqt-features/inventory_ids.h"
#include "../qqt-features/bubble_forge.h"
#include "../qqt-features/memory_patch_observer_win32_v2.h"
#include "../qqt-features/memory_patch_observer_descriptors_v2.h"

extern "C" __declspec(dllexport) const QqtMemoryPatchObserverV2::Api* __cdecl QQT_MemoryPatchObserverV2() noexcept {
    static const auto api=QqtMemoryPatchObservationV2::MakeApi(QqtMemoryPatchObserverV2::FeaturesPredictorCoverageSHA256,
        QqtMemoryPatchObserverV2::FeaturesPredictorWriters.data(),QqtMemoryPatchObserverV2::FeaturesPredictorWriters.size());
    return &api;
}
#include <wincred.h>
#include <cstdlib>
#include <cstdint>
#include <cstring>
#include <cstdarg>
#include <cstdio>
#include <algorithm>
#if defined(_MSC_VER)
#include <intrin.h>
#endif
#include "../qqt-features/appearance_rules.h"
#include "../qqt-features/adventure_maps.h"
#include "../qqt-features/practice_health_guard.h"
#include "../qqt-features/adventure_notices.h"
#include "../qqt-features/petrification_native.h"
#include "../qqt-features/petrification_events.h"
#include "../qqt-features/team_steps_native.h"
#include "../qqt-features/forest_grass_visibility.h"
#include "../qqt-features/trap_speed_balance.h"
#include "../qqt-features/hero_barrel_chain.h"
#include "../qqt-features/objective_departure.h"
#include "../qqt-features/adventure_invincibility.h"
#include "../qqt-features/npc_spawn_immunity.h"
#include "../qqt-features/adventure_flame_rearm.h"
#include "../qqt-features/adventure_flame_late_damage.h"
#include "../qqt-features/avatar_recovery_protection.h"
#include "../qqt-features/adventure_revive_protection.h"
#include "../qqt-features/adventure_peer_hit_position.h"
#include "../qqt-features/adventure_drop_range.h"
#include "../qqt-features/adventure_player_regions.h"
#include "../qqt-features/display_build.h"
#include "../qqt-features/pet_follow.h"
#include "../qqt-features/feline_pet_animation.h"
#include "../qqt-features/room_pet_appearance.h"
#include "../qqt-features/runtime_admission_gate.h"
#include "../qqt-features/native_recording.h"
#include "../qqt-features/self_placed_fields.h"
#include "../qqt-features/adventure_chat.h"
#include "npc_prediction.h"
#include "npc_tick_rate.h"
#include "practice_recipe_io.h"
#include "practice_latency_install.h"
#include "practice_bubble_sound.h"
#include "practice_peer.h"
#include "practice_space_delay.h"
#include "practice_pending_visual.h"
#include "practice_space_input.h"
#include "practice_target_history.h"
#include "practice_region_bounds.h"
#include "practice_frame_timing.h"
#include "local_operation_rate.h"
#include "local_operation_actors.h"
#include "local_operation_diagnostics.h"
#include "world_damage_cadence.h"
#include "practice_native_record.h"
#include "practice_record_candidate.h"
#include "practice_record_qbv.h"
#include "practice_native_save_adapter.h"
#include "ordinary_bubble_fallback.h"
#include "football_rules.h"
#include "boss_score_rules.h"
#include "competitive_boss_contact.h"
#include "../qqt-adventure-security/hooks.h"
#include "../qqt-shop-auth/hooks.h"
#include "../qqt-udp-recovery/hooks.h"
#include "../qqt-udp-recovery/retransmit.h"

#if defined(_MSC_VER) && (defined(QQT_GAMEPLAY_TEST) || defined(QQT_TURN_TEST_GLOBALS))
// Standalone tests use cdecl native-function stand-ins under MSVC. Apply
// this after the system headers so their calling-convention overloads stay
// intact; production builds retain the original x86 thiscall pointers.
#define __thiscall __cdecl
#endif

#define QQT_TURN_STATE_INTERNAL
namespace real_turn {
#include "turn_receive.cpp"
#include "turn_draw.cpp"
#include "turn_predict.cpp"
}
#undef INLINE
#include "practice_native_record.cpp"
#include "practice_record_qbv_file.cpp"

static bool realSecondaryRoutesInstalled = false;
static bool realSecondaryCornerInstalled = false;

// The native callers use ECX plus stack arguments. These fastcall bridges
// preserve that x86 ABI on both LLVM-MinGW and MSVC.
static void __fastcall realSecondaryReceiveTurn(uintptr_t controller, uintptr_t,
                                                uintptr_t event, int elapsed) {
    real_turn::receiveTurn(controller, event, elapsed);
}
static void __fastcall realSecondaryTick(uintptr_t controller, uintptr_t, int elapsed) {
    real_turn::tickRemote(controller, elapsed);
}
static void __fastcall realSecondaryPlainAdvance(uintptr_t controller, uintptr_t, int elapsed) {
    real_turn::advanceRemoteOnly(controller, elapsed);
}
static void __fastcall realSecondaryAlignment(uintptr_t controller, uintptr_t, int elapsed) {
    real_turn::adjustRemoteOnly(controller, elapsed);
}

#include "../qqt-features/feature_commands.h"
#include "../qqt-features/tab_sample_test_native.h"

struct PyObject;
using PyMethod = PyObject* (__cdecl*)(PyObject*, PyObject*);
struct PyMethodDef { const char* name; PyMethod call; int flags; const char* doc; };
static int (__cdecl* parse)(PyObject*, const char*, ...);
static PyObject* (__cdecl* integer)(long);
static PyObject* (__cdecl* buildValue)(const char*, ...);
static PyObject* (__cdecl* initModule)(const char*, PyMethodDef*, const char*, PyObject*, int);
#include "../qqt-features/spectator_screen.h"
#include "../qqt-features/memory_monitor_runtime.h"
#include "../qqt-features/item_hotkeys_python.h"
static bool supported = false;
static bool drawInstalled = false;
static bool bubbleAppearanceInstalled = false;
static bool appearanceScopesInstalled = false;
static int appearance = 0;
static unsigned hiddenDraws = 0;
static bool practiceInstalled = false;
static bool practiceAdventure = false;
static int practiceNativeRule = 1;
static qqt_practice::Recipe practiceRecipe;
static bool practiceInfinite = false;
static bool practiceBubbles = false;
static bool practiceUnlockRegions = false;
static bool practiceOneCross = false;
static unsigned practiceExplosionTraces = 0; // bounded explosion-record trace
static bool practiceBreakHard = false; // legacy replay only
static bool practiceMonsterFrozen = false;
static bool practiceMonsterNoSkills = false;
static bool practiceBubblePositionCorrection = false;
static unsigned practiceExtraInstalled = 0;
// Both hard-obstacle redirections (ray predicate 5EF264 and real hit entry
// 5EF322) must be in place before the option may report installed.
static bool practiceHardChain = false;
static bool practiceControlsInstalled = false;
static bool practiceLatencyInstalled = false;
static bool practiceNativeRecordImage = false;
static int practiceLatencyMs = 0;
static int practiceLevel = 20;
static int practiceRole = 0;
static void* practiceDeathPlayer = nullptr;
static void* practiceItemPlayer = nullptr;
static void* practiceItemSyncedPlayer = nullptr;
static void* practiceStageGame = nullptr;
static bool practiceStageSawMonsters = false;
static bool practiceStageEndSignalled = false;
static bool practiceStageReady = false;
static unsigned practiceStageRemaining = 0;
static DWORD practiceStageClearSince = 0;
static constexpr int practiceItems[] = {
    63, // fork
    44, // dart
    42, // banana peel
    43, // slow glue
    41, // electric net
};
// Test/acquisition path for the checkpoint inventory round: the same native
// AddItem calls the competitive practice scene already uses. The grant is
// scheduled before the first recorded frame so the package's initial hash
// includes it and restore rebuilds it before the baseline hash.
static bool practiceGrantedScene = false;
static bool practiceGrantItemsNow(void* game);
static float practiceDeathFirst = 0, practiceDeathSecond = 0;
static bool petrificationInstalled = false;
static bool bossScoreDropsInstalled = false;
static bool bossDropSyncInstalled = false;
static bool bossDeathLimitInstalled = false;
static bool bossPickupInstalled = false;
static bool bossItemTargetInstalled = false;
static unsigned petrificationDelayed = 0;
static unsigned petrificationImmune = 0;
static wchar_t settingsPath[MAX_PATH] = {};

template<class T> static T& field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
#ifdef QQT_GAMEPLAY_TEST
static uintptr_t gameplayTestAddress(uintptr_t address);
#endif
template<class T> static T native(uintptr_t address) {
#ifdef QQT_GAMEPLAY_TEST
    address = gameplayTestAddress(address);
#endif
    return reinterpret_cast<T>(address);
}
#ifdef QQT_NPC_PREDICTION_TEST
static unsigned char predictorTestLayer[0x57000] = {};
static uintptr_t predictorTestDrawAddress = 0;
static unsigned predictorTestCaptureScans = 0;
#endif
static void* clientLayer() {
#ifdef QQT_NPC_PREDICTION_TEST
    return predictorTestLayer;
#else
    return reinterpret_cast<void*>(0x806a78);
#endif
}
static uintptr_t originalDrawAddress() {
#ifdef QQT_NPC_PREDICTION_TEST
    return predictorTestDrawAddress;
#else
    return 0x425220;
#endif
}
static bool writeCode(void* address, const void* bytes, size_t length) {
    QqtMemoryPatchObservationV2::WriteGuard observedWrite(1,address,bytes,length);
    DWORD old = 0;
    if (!VirtualProtect(address, length, PAGE_EXECUTE_READWRITE, &old)) return false;
    memcpy(address, bytes, length);
    FlushInstructionCache(GetCurrentProcess(), address, length);
    DWORD unused = 0;
    const BOOL observedProtectionRestored=VirtualProtect(address, length, old, &unused);
    observedWrite.Complete(observedProtectionRestored!=FALSE);
    return true;
}
static bool redirect(uintptr_t address, uintptr_t original, void* target, unsigned char opcode = 0xe9) {
    auto* code = reinterpret_cast<unsigned char*>(address);
    if (code[0] != opcode || address + 5 + field<int32_t>(code, 1) != original) return false;
    int32_t displacement = static_cast<int32_t>(reinterpret_cast<uintptr_t>(target) - address - 5);
    return writeCode(code + 1, &displacement, 4);
}

// The native rule-7 scan already found item 201 in the bubble's cell.
// A flying bubble stores its destination before it reaches that cell.
#ifdef _MSC_VER
__declspec(naked) static void mechanicalNailDetonation() {
    __asm {
        cmp byte ptr [esi + 0x2c], 1
        jne airborne
        pop edi
        mov al, 1
        pop esi
        pop ebx
        ret
    airborne:
        push 0x5df86a
        ret
    }
}
#else
__attribute__((naked)) static void mechanicalNailDetonation() {
    __asm__("cmpb $1, 0x2c(%esi)\n\t"
            "jne 1f\n\t"
            "popl %edi\n\tmovb $1, %al\n\tpopl %esi\n\tpopl %ebx\n\tret\n"
            "1: pushl $0x5df86a\n\tret");
}
#endif

#include "npc_remote_speed.h"

static bool installRealSecondaryRoutes() {
    constexpr uintptr_t turnCall = 0x5d0a54, turnTarget = 0x5d0b55;
    constexpr uintptr_t tickCall = 0x5abfb7, tickTarget = 0x5d09d6;
    constexpr uintptr_t advanceCall = 0x5d0a5b, advanceTarget = 0x5d13c2;
    constexpr uintptr_t alignmentCall = 0x5d09ed, alignmentTarget = 0x5d0f2b;
    auto matches = [](uintptr_t call, uintptr_t target) {
        auto* code = reinterpret_cast<unsigned char*>(call);
        return code[0] == 0xe8 && call + 5 + field<int32_t>(code, 1) == target;
    };
    if (!matches(turnCall, turnTarget) || !matches(tickCall, tickTarget) ||
        !matches(advanceCall, advanceTarget) || !matches(alignmentCall, alignmentTarget)) return false;
    unsigned char before[5], tickBefore[5], advanceBefore[5];
    memcpy(before, reinterpret_cast<void*>(turnCall), sizeof(before));
    memcpy(tickBefore, reinterpret_cast<void*>(tickCall), sizeof(tickBefore));
    memcpy(advanceBefore, reinterpret_cast<void*>(advanceCall), sizeof(advanceBefore));
    if (!redirect(turnCall, turnTarget, reinterpret_cast<void*>(&realSecondaryReceiveTurn), 0xe8))
        return false;
    if (!redirect(tickCall, tickTarget, reinterpret_cast<void*>(&realSecondaryTick), 0xe8)) {
        writeCode(reinterpret_cast<void*>(turnCall), before, sizeof(before));
        return false;
    }
    if (!redirect(advanceCall, advanceTarget, reinterpret_cast<void*>(&realSecondaryPlainAdvance), 0xe8)) {
        writeCode(reinterpret_cast<void*>(tickCall), tickBefore, sizeof(tickBefore));
        writeCode(reinterpret_cast<void*>(turnCall), before, sizeof(before));
        return false;
    }
    if (!redirect(alignmentCall, alignmentTarget, reinterpret_cast<void*>(&realSecondaryAlignment), 0xe8)) {
        writeCode(reinterpret_cast<void*>(advanceCall), advanceBefore, sizeof(advanceBefore));
        writeCode(reinterpret_cast<void*>(tickCall), tickBefore, sizeof(tickBefore));
        writeCode(reinterpret_cast<void*>(turnCall), before, sizeof(before));
        return false;
    }
    return true;
}
#ifdef QQT_ADVENTURE_SECURITY_TEST
static unsigned char* adventureFixtureClient = nullptr;
extern "C" __declspec(dllexport) DWORD __stdcall QqtSetAdventureFixtureClientForTest(void* mappedClient) {
    adventureFixtureClient = static_cast<unsigned char*>(mappedClient);
    return mappedClient ? 1 : 0;
}
#endif
static bool identifyClient() {
#ifdef QQT_ADVENTURE_SECURITY_TEST
    auto* base = adventureFixtureClient;
#else
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
#endif
#ifdef QQT_ADVENTURE_SECURITY_TEST
    if (!base) return false;
#else
    if (reinterpret_cast<uintptr_t>(base) != 0x400000) return false;
#endif
    auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC ||
        nt->OptionalHeader.SizeOfImage < 0x406a80) return false;
    const unsigned char draw[] = {0x55,0x8b,0xec,0x83,0xec,0x4c,0x53,0x56,0x57};
    // Constructor is checked separately by its call thunk; this pattern also
    // protects the game singleton layout used for owner matching.
    const unsigned char singleton[] = {0xb8,0x78,0x6a,0x80,0x00,0xc3};
    return !memcmp(base + 0x25220, draw, sizeof(draw)) &&
           !memcmp(base + 0x1a1e06, singleton, sizeof(singleton));
}

#include "../qqt-features/spectator_name_capture.h"

#include "../qqt-adventure-progress/hooks.h"

static PyObject* adventureProgressReady(PyObject*, PyObject*) {
    return integer(supported && QqtAdventureProgress::install());
}

using NoArgs = void (__thiscall*)(void*);
using OneArg = void (__thiscall*)(void*, int);
using TwoArgs = void (__thiscall*)(void*, int, int);
using Constructor = void* (__thiscall*)(void*, unsigned, unsigned);
using PetrifyState = void (__thiscall*)(void*);
using BossDeathHandler = void (__thiscall*)(void*, int, short*);
using ItemDispatchHandler = void (__thiscall*)(void*, int, short*);
static bool inPractice() {
    return supported && field<unsigned char>(clientLayer(), 0x56f04) != 0;
}
// Placement and contact run on the game's event thread.
static qqt_self_placed_fields::State selfPlacedFields;
static bool selfPlacedScene(void* game) {
    if (!supported || inPractice() || !game || field<uint32_t>(clientLayer(),0x56ee0) != 1 ||
        game != field<void*>(clientLayer(),0x7d4) || field<int>(game,8) != 1) return false;
    void* rule = field<void*>(game,0x4ea4);
    const int mode = rule ? field<int>(rule,8) : 0;
    return (mode >= 1 && mode <= 8) || mode == 13;
}
static void observeActivityPickupRecordedEvent(uint32_t schema, const unsigned char* body, size_t length);
static void observeSelfPlacement(uint32_t schema, const unsigned char* body, size_t length) {
    observeActivityPickupRecordedEvent(schema,body,length);
    void* game = field<void*>(clientLayer(),0x7d4);
    if (selfPlacedScene(game)) {
        selfPlacedFields.scene(game,field<uint32_t>(game,0x14));
        selfPlacedFields.observe(schema,body,length);
    }
}
static bool adventurePeerHitScene(void* game) {
    return supported && !inPractice() && game && game == field<void*>(clientLayer(), 0x7d4);
}
static bool practiceTraceEnabled() {
    static int enabled = -1;
    if (enabled < 0) {
        wchar_t value[16] = {};
        enabled = GetEnvironmentVariableW(L"QQT_CHECKPOINT_TRACE", value, 16) ? 1 : 0;
    }
    return enabled != 0;
}
static void practiceTracef(const char* format, ...) {
    if (!practiceTraceEnabled()) return;
    char buffer[256] = {};
    va_list args;
    va_start(args, format);
    std::vsnprintf(buffer, sizeof(buffer), format, args);
    va_end(args);
    HANDLE file = CreateFileW(L"practice-checkpoint-trace.log", FILE_APPEND_DATA,
                              FILE_SHARE_READ | FILE_SHARE_WRITE, nullptr, OPEN_ALWAYS,
                              FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE) return;
    DWORD written = 0;
    WriteFile(file, buffer, static_cast<DWORD>(std::strlen(buffer)), &written, nullptr);
    CloseHandle(file);
}
static bool practiceTraceVerboseEnabled() {
    static int enabled = -1;
    if (enabled < 0) {
        wchar_t value[8] = {};
        enabled = GetEnvironmentVariableW(L"QQT_CHECKPOINT_TRACE_VERBOSE", value, 8) ? 1 : 0;
    }
    return enabled != 0;
}
static void practiceTraceVerbosef(const char* format, ...) {
    if (!practiceTraceVerboseEnabled()) return;
    char buffer[256] = {};
    va_list args;
    va_start(args, format);
    std::vsnprintf(buffer, sizeof(buffer), format, args);
    va_end(args);
    practiceTracef("%s", buffer);
}
static bool practiceCheckpointReplaySuppressPseudo();
static unsigned practicePseudoPending();
static uint64_t pseudoSimulationNow();
static uint32_t pseudoSpaceInput(void* game, uint32_t mask,
    uint32_t presses = qqt_practice_space_input::kLegacyEdge);
static uint64_t practicePseudoRuntimeHash(uint64_t hash);
static qqt_practice_peer::DelayedSpace pseudoDelayedSpace;
static uint32_t practiceLogicalInputMask = 0;
static void practiceTickApply(void* game, int elapsed);
static bool localOperationWorldDue(void* game, int elapsed);
static void samplePracticeTargetHistory(void* game, int elapsed);
static bool pseudoSceneCurrent(void* game);
static bool pseudoClientActive() {
    if (practiceCheckpointReplaySuppressPseudo()) return false;
    return practiceLatencyInstalled && practiceLatencyMs > 0 && inPractice() && practiceAdventure;
}

struct BossDropEntry {
    uint32_t id;
    uint16_t count;
    uint16_t dropTime;
};
struct BossScoreState {
    void* actor = nullptr;
    uint16_t id = 0;
    int lastHealth = 10;
    bool wasOwner = false;
};
static BossScoreState bossScores[8];
static void* bossScoreGame = nullptr;
static DWORD bossScoreEpoch = 0;
static uint32_t bossScoreRandom = 0;

static BossScoreState* bossScoreState(void* game, void* actor, uint16_t id) {
    const DWORD epoch = field<DWORD>(game, 0x10);
    if (bossScoreGame != game || bossScoreEpoch != epoch) {
        memset(bossScores, 0, sizeof(bossScores));
        bossScoreGame = game;
        bossScoreEpoch = epoch;
        bossScoreRandom = 0;
    }
    for (auto& candidate : bossScores) {
        if (candidate.actor == actor && candidate.id == id) return &candidate;
    }
    for (auto& candidate : bossScores) {
        if (candidate.actor) continue;
        candidate.actor = actor;
        candidate.id = id;
        candidate.lastHealth = 10;
        candidate.wasOwner = false;
        return &candidate;
    }
    return nullptr;
}

static bool rollBossScore() {
    if (!bossScoreRandom) {
        LARGE_INTEGER clock;
        QueryPerformanceCounter(&clock);
        bossScoreRandom = static_cast<uint32_t>(clock.QuadPart) ^ GetTickCount() ^
            static_cast<uint32_t>(reinterpret_cast<uintptr_t>(bossScoreGame));
        if (!bossScoreRandom) bossScoreRandom = 0x9e3779b9U;
    }
    uint32_t next = bossScoreRandom;
    next ^= next << 13;
    next ^= next >> 17;
    next ^= next << 5;
    bossScoreRandom = next;
    return (next & 1U) != 0;
}

// Rule 1 and rule 2 share the original 0x5f4a7a hit-drop callback. Its
// random-suffix selection cannot express nine independent 50% point trials.
// The 10-HP contract keeps hit points and money in the normal vector.
static void __fastcall bossRewardOnHit(void* rule, void*, void* actor, void* output) {
    using NativeDrop = void (__thiscall*)(void*, void*, void*);
    auto original = native<NativeDrop>(0x5f4a7a);
    void* game = rule ? field<void*>(rule, 4) : nullptr;
    void* stats = actor ? field<void*>(actor, 0x400) : nullptr;
    if (!supported || !bossScoreDropsInstalled || inPractice() || !game ||
        game != field<void*>(clientLayer(), 0x7d4) ||
        !stats || !output || (field<int>(rule, 8) != 1 && field<int>(rule, 8) != 2)) {
        original(rule, actor, output);
        return;
    }
    const uint16_t id = field<uint16_t>(actor, 0x328);
    auto* begin = field<BossDropEntry*>(stats, 0x2dc);
    auto* end = field<BossDropEntry*>(stats, 0x2e0);
    const uintptr_t start = reinterpret_cast<uintptr_t>(begin);
    const uintptr_t stop = reinterpret_cast<uintptr_t>(end);
    if (id < 30000 || id > 30200 || !start || stop < start ||
        (stop - start) % sizeof(BossDropEntry) || stop - start != 2 * sizeof(BossDropEntry)) {
        original(rule, actor, output);
        return;
    }
    BossDropEntry* points = nullptr;
    BossDropEntry* coins = nullptr;
    for (auto* item = begin; item != end; ++item) {
        if (item->id == 88) points = item;
        if (item->id == 82) coins = item;
    }
    if (!points || !coins) {
        original(rule, actor, output);
        return;
    }
    BossScoreState* state = bossScoreState(game, actor, id);
    if (!state) return;
    using Health = unsigned (__thiscall*)(void*);
    const int health = static_cast<int>(native<Health>(0x5aa8e8)(stats));
    // This callback represents the current damage event. After an arbitrator
    // change, earlier hits happened on another client. An earlier hit can
    // produce no 0x116B at all once the coin pool is empty, so even a former
    // owner must not roll again for an unobserved gap in the health counter.
    if (health >= 1 && health <= 9 &&
        (!state->wasOwner || state->lastHealth > health + 1))
        state->lastHealth = health + 1;
    state->wasOwner = true;
    unsigned pointsLeft = points->count;
    unsigned moneyLeft = coins->count;
    const auto plan = qqt_boss_score::onHarm(state->lastHealth, health, pointsLeft,
                                             moneyLeft, rollBossScore);
    using Append = void (__thiscall*)(void*, BossDropEntry*);
    auto append = native<Append>(0x5e2c48);
    for (unsigned i = 0; i < plan.points; ++i) append(output, points);
    for (unsigned i = 0; i < plan.money; ++i) append(output, coins);
    points->count = static_cast<uint16_t>(pointsLeft);
    coins->count = static_cast<uint16_t>(moneyLeft);
}

// The native lethal callback would also append unused hit-trial points from
// NormalItems. Suppress that pool only while it builds the death list; the
// fixed two-per-player point reward comes from OutfitItems. The wire limit
// applies to every rule-1/2 Boss, including five-HP inventories without that
// point pool. Discard recycled +1 items first, then cap the remaining rewards.
static void __fastcall bossDeathWithinWireLimit(void* rule, void*, void* actor, void* output) {
    using NativeDeath = void (__thiscall*)(void*, void*, void*);
    constexpr unsigned maxDropItems = 64;
    bool limitDrops = false;
    BossDropEntry* hitPoints = nullptr;
    unsigned fixedDeathPoints = 0;
    if (supported && bossDeathLimitInstalled && !inPractice() && rule && actor && output &&
        (field<int>(rule, 8) == 1 || field<int>(rule, 8) == 2) &&
        field<void*>(rule, 4) == field<void*>(clientLayer(), 0x7d4)) {
        const uint16_t id = field<uint16_t>(actor, 0x328);
        void* stats = field<void*>(actor, 0x400);
        if (id >= 30000 && id <= 30200 && stats) {
            limitDrops = true;
            auto* death = field<BossDropEntry*>(stats, 0x2cc);
            auto* deathEnd = field<BossDropEntry*>(stats, 0x2d0);
            const uintptr_t deathStart = reinterpret_cast<uintptr_t>(death);
            const uintptr_t deathStop = reinterpret_cast<uintptr_t>(deathEnd);
            if (deathStart && deathStop >= deathStart &&
                (deathStop - deathStart) % sizeof(BossDropEntry) == 0 &&
                deathStop - deathStart <= 16 * sizeof(BossDropEntry)) {
                for (auto* item = death; item != deathEnd; ++item)
                    if (item->id == 88) fixedDeathPoints += item->count;
            }
            auto* pool = field<BossDropEntry*>(stats, 0x2dc);
            auto* poolEnd = field<BossDropEntry*>(stats, 0x2e0);
            if (pool && poolEnd == pool + 2 &&
                ((pool[0].id == 88 && pool[1].id == 82) ||
                 (pool[0].id == 82 && pool[1].id == 88)))
                hitPoints = pool[0].id == 88 ? &pool[0] : &pool[1];
        }
    }
    fixedDeathPoints = std::min(fixedDeathPoints, maxDropItems);
    const uint16_t unusedHitPoints = hitPoints ? hitPoints->count : 0;
    if (hitPoints) hitPoints->count = 0;
    native<NativeDeath>(0x5f4b16)(rule, actor, output);
    if (hitPoints) hitPoints->count = unusedHitPoints;
    if (!limitDrops) return;
    // Client 0x5F4B16 calls 0x5E2C48 with output as the vector itself.
    // Its layout is allocator/+4 begin/+8 end/+12 capacity. Dereferencing
    // output+8 as another object reads past the last drop and can crash.
    void* vector = output;
    if (!vector) return;
    auto* begin = field<uint32_t*>(vector, 4);
    auto* end = field<uint32_t*>(vector, 8);
    auto* capacity = field<uint32_t*>(vector, 12);
    const uintptr_t start = reinterpret_cast<uintptr_t>(begin);
    const uintptr_t stop = reinterpret_cast<uintptr_t>(end);
    const uintptr_t limit = reinterpret_cast<uintptr_t>(capacity);
    if (!start || stop < start || limit < stop ||
        (stop - start) % sizeof(uint32_t) || (limit - start) % sizeof(uint32_t)) return;
    // The native callback can return too many or too few points. Make its
    // visible death rewards match the fixed OutfitItems count exactly.
    if (fixedDeathPoints) {
        unsigned seen = 0;
        auto* kept = begin;
        for (auto* entry = begin; entry != end; ++entry) {
            if (*entry == 88 && ++seen > fixedDeathPoints) continue;
            *kept++ = *entry;
        }
        end = kept;
        field<uint32_t*>(vector, 8) = end;
        using Owner = bool (__thiscall*)(void*, uint16_t);
        if (seen < fixedDeathPoints &&
            native<Owner>(0x534ad0)(static_cast<unsigned char*>(field<void*>(rule, 4)) + 0x1310,
                                  field<uint16_t>(actor, 0x328))) {
            using Insert = void (__thiscall*)(void*, uint32_t*, unsigned, const uint32_t*);
            const uint32_t pointID = 88;
            native<Insert>(0x5e2d3b)(vector, end, fixedDeathPoints - seen, &pointID);
            begin = field<uint32_t*>(vector, 4);
            end = field<uint32_t*>(vector, 8);
        }
    }
    const size_t count = static_cast<size_t>(end - begin);
    if (count <= maxDropItems) return;
    size_t excess = count - maxDropItems;
    auto* kept = begin;
    for (auto* entry = begin; entry != end; ++entry) {
        if (excess && *entry >= 1 && *entry <= 3) {
            --excess;
            continue;
        }
        *kept++ = *entry;
    }
    end = kept;
    if (excess) {
        // A small Boss can emit more than 64 currency/outfit items alone.
        // Preserve native order, reserving space for the fixed death points
        // checked by large-Boss settlement even when they occur at the end.
        unsigned pointsLeft = fixedDeathPoints ? std::min<unsigned>(
            static_cast<unsigned>(std::count(begin, end, 88U)), maxDropItems) : 0;
        unsigned otherLeft = maxDropItems - pointsLeft;
        kept = begin;
        for (auto* entry = begin; entry != end; ++entry) {
            auto& slots = fixedDeathPoints && *entry == 88 ? pointsLeft : otherLeft;
            if (!slots) continue;
            --slots;
            *kept++ = *entry;
        }
        end = kept;
    }
    field<uint32_t*>(vector, 8) = end;
}

// Each peer receives the native 0x116B drop notification. A peer may become
// the new arbitrator later, so mirror only the advertised 100-point/coin
// removals into its otherwise untouched BOSS_INFO inventory. The sender has
// already removed those units in bossRewardOnHit and must not remove twice.
static void __fastcall bossDropObserved(void* listener, void*, int schema, short* drop) {
    using NativeEvent = void (__thiscall*)(void*, int, short*);
    native<NativeEvent>(0x5fd837)(listener, schema, drop);
    if (!supported || !bossDropSyncInstalled || inPractice() || !listener ||
        schema != 0x116b || !drop) return;
    void* game = field<void*>(listener, 4);
    if (!game || game != field<void*>(clientLayer(), 0x7d4)) return;
    void* rule = field<void*>(game, 0x4ea4);
    if (!rule || (field<int>(rule, 8) != 1 && field<int>(rule, 8) != 2)) return;
    const uint16_t id = static_cast<uint16_t>(drop[0]);
    if (id < 30000 || id > 30200) return;
    using Owner = bool (__thiscall*)(void*, uint16_t);
    // Native 0x40A66E forwards to 0x534AD0 with the actor manager at
    // game+0x1310, rather than the game object. Its owned-actor vector
    // is another +0x1348 bytes into that manager.
    if (native<Owner>(0x534ad0)(static_cast<unsigned char*>(game) + 0x1310, id)) return;
    using FindActor = void* (__thiscall*)(void*, uint16_t);
    void* actor = native<FindActor>(0x5a287f)(static_cast<unsigned char*>(game) + 0x1310, id);
    void* stats = actor ? field<void*>(actor, 0x400) : nullptr;
    if (!stats) return;
    auto* begin = field<BossDropEntry*>(stats, 0x2dc);
    auto* end = field<BossDropEntry*>(stats, 0x2e0);
    const uintptr_t start = reinterpret_cast<uintptr_t>(begin);
    const uintptr_t stop = reinterpret_cast<uintptr_t>(end);
    if (!start || stop < start || stop - start != 2 * sizeof(BossDropEntry)) return;
    BossDropEntry* points = nullptr;
    BossDropEntry* coins = nullptr;
    for (auto* item = begin; item != end; ++item) {
        if (item->id == 88) points = item;
        if (item->id == 82) coins = item;
    }
    if (!points || !coins) return;
    const auto* bytes = reinterpret_cast<const uint8_t*>(drop);
    const unsigned count = bytes[6];
    if (count > 64) return;
    unsigned pointsSeen = 0, coinsSeen = 0;
    for (unsigned index = 0; index < count; ++index) {
        uint32_t itemID = 0;
        memcpy(&itemID, bytes + 7 + index * 6, sizeof(itemID));
        if (itemID == 88) ++pointsSeen;
        if (itemID == 82) ++coinsSeen;
    }
    if (pointsSeen > points->count || coinsSeen > coins->count) return;
    points->count = static_cast<uint16_t>(points->count - pointsSeen);
    coins->count = static_cast<uint16_t>(coins->count - coinsSeen);
    if (auto* state = bossScoreState(game, actor, id)) {
        using Health = unsigned (__thiscall*)(void*);
        state->lastHealth = static_cast<int>(native<Health>(0x5aa8e8)(stats));
        state->wasOwner = false;
    }
}

static bool normalBossPickupActor(void* listener, void* actor) {
    if (!supported || !bossPickupInstalled || inPractice() || !listener || !actor)
        return false;
    void* game = field<void*>(listener, 4);
    if (!game || game != field<void*>(clientLayer(), 0x7d4)) return false;
    void* rule = field<void*>(game, 0x4ea4);
    if (!rule || (field<int>(rule, 8) != 1 && field<int>(rule, 8) != 2))
        return false;
    const uint16_t id = field<uint16_t>(actor, 0x328);
    return id >= 30000 && id <= 30200;
}
static bool incrementalBossPickup(uint32_t id) { return id >= 1 && id <= 3; }
static bool (*activitySendCommand)(int,const char*)=&QqtFeatureCommands::SendActivityScene;
static void observeActivityPickupRecordedEvent(uint32_t schema, const unsigned char* body, size_t length) {
    if(!body||length!=14||(schema!=0xfac&&schema!=0xfad))return;
    const auto id=qqt_activity_pickups::read<uint32_t>(body,6);
    void* game=field<void*>(clientLayer(),0x7d4);
    const auto wire=game?field<uint32_t>(game,0x14):0;
    if(!qqt_activity_pickups::material(id)&&!qqt_activity_pickups::managedPetCard(wire,id))return;
    QqtPickupDiagnostics::add(schema==0xfac?QqtPickupDiagnostics::RecordedFAC:QqtPickupDiagnostics::RecordedFAD);
}
using ActivityFactory = void* (__thiscall*)(void*,uint32_t,uint32_t);
static ActivityFactory activityOriginalFactory=nullptr;
static bool activityFactoryInstalled=false;
static std::array<uintptr_t,13> activityMaterialVtable{};
static std::array<uintptr_t,13> centeredPickupVtable{};
static uintptr_t activityNativeDraw=0x5ccc77;
static NoArgs centeredPickupOriginalDraw=nullptr;
static void __thiscall drawCenteredPickup(void* object) {
    auto* image=field<void*>(object,8);
    int originalX=0,originalY=0;
    const bool landed=image&&field<uintptr_t>(image,0)==0x7a22e0&&field<uint8_t>(object,0x18)==1;
    if(image&&field<uintptr_t>(image,0)==0x7a22e0) {
        // The native look places the canvas at (worldX-12,worldY-offsetY+1).
        // Centre horizontally. Keep the egg's visible bottom at cellY+24,
        // the old 36px egg's baseline, so foreground blocks do not hide it.
        // The 40px star sits 8px above the floor centre (cellY+20).
        // Landed objects use their pickup cell, not a retained flight position.
        // Only drawing borrows that position; collision and flight stay native.
        const bool star=field<uint32_t>(object,0x0c)==32738;
        field<int>(image,0x1c)=star?0:6;
        field<int>(image,0x20)=star?9:27;
        if(landed) {
            originalX=field<int>(image,0x14);originalY=field<int>(image,0x18);
            field<int>(image,0x14)=40*field<short>(object,0x12)+20;
            field<int>(image,0x18)=40*field<short>(object,0x10)+20;
        }
    }
    centeredPickupOriginalDraw(object);
    if(landed) {
        field<int>(image,0x14)=originalX;field<int>(image,0x18)=originalY;
    }
}
static void* centerScenePickup(void* object) {
    if(!object)return nullptr;
    const auto id=field<uint32_t>(object,0x0c);
    if(id!=32738&&id!=34990&&(id<28001||id>28086))return object;
    auto* table=field<uintptr_t*>(object,0);
    if(table[3]!=0x5ccc77&&table[3]!=activityNativeDraw)return object;
    if(!centeredPickupVtable[0]) {
        if(!centeredPickupOriginalDraw)
            centeredPickupOriginalDraw=table[3]==0x5ccc77?native<NoArgs>(0x5ccc77):reinterpret_cast<NoArgs>(table[3]);
        std::copy_n(table,centeredPickupVtable.size(),centeredPickupVtable.begin());
        centeredPickupVtable[3]=reinterpret_cast<uintptr_t>(&drawCenteredPickup);
    }
    field<uintptr_t*>(object,0)=centeredPickupVtable.data();
    return object;
}
static bool __thiscall activityCanExplode(void*) { return true; }
// Ground money is credited by the server before FAD. Remove only the scene
// object here; permanent-item handling must not insert a coin shell in the bag.
static std::array<uintptr_t,13> adventureCoinVtable{};
static void __thiscall adventureCoinConsumed(void* object,void* actor) {
    if(!actor)return;
    field<void*>(object,0x2c)=actor;
    native<void (__thiscall*)(void*,void*)>(0x5d9a97)(field<void*>(object,0x1c),object);
}
static void* __fastcall activitySceneFactory(void* context,void*,uint32_t id,uint32_t argument) {
    if(!qqt_activity_pickups::material(id)) {
        void* object = centerScenePickup(activityOriginalFactory ? activityOriginalFactory(context,id,argument) : nullptr);
        if (id == 42 || id == 43) selfPlacedFields.removed(object);
        return object;
    }
    // Retail 0x5CC4E9 creates permanent pickups, but its range dispatch ends
    // at 31999. Reuse that exact object ABI for registered event materials.
    using Allocate=void* (__cdecl*)(unsigned);
    using Construct=void* (__thiscall*)(void*,uint32_t);
    void* storage=native<Allocate>(0x5c45e2)(0x34);
    if(!storage)return nullptr;
    // Loot eggs reuse the registered pet-drop artwork; the shell identity
    // stays separate from both pet-card inventory and the ordinary item list.
    const bool adventureCoin=qqt_activity_pickups::adventureCoin(id);
    const uint32_t visualID=id==34990?28001:adventureCoin?qqt_activity_pickups::adventureCoinVisual(id):id;
    void* object=native<Construct>(0x5ce720)(storage,visualID);
    if(!object)return nullptr;
    auto* table=field<uintptr_t*>(object,0);
    using Initialize=bool (__thiscall*)(void*);
    using Destroy=void (__thiscall*)(void*,unsigned);
    const bool initialized=reinterpret_cast<Initialize>(table[1])(object);
    auto* image=field<void*>(object,8);
    if(initialized&&field<uint32_t>(object,0x0c)==visualID&&image) {
        field<uint32_t>(object,0x0c)=id;
        if(id==32738&&field<uintptr_t>(image,0)==0x7a22e0) {
            // The animator owns a clip for each action. Retail loads the
            // standing clip (action 1) during scene-image initialization and
            // divides elapsed milliseconds by the clip's +0x18 interval.
            auto* animation=field<void*>(image,4);
            if(animation&&field<uintptr_t>(animation,0)==0x79725c) {
                auto* standing=field<void*>(animation,0x44);
                if(standing&&field<uintptr_t>(standing,0)==0x79a63c)
                    field<int32_t>(standing,0x18)=50; // 48 frames, 2.4 seconds
            }
        }
        // Halloween candy/boxes retain the permanent pickup's explosion-proof
        // slot +0x1C, just like retail loot. Custom event materials keep their
        // existing destructible behavior without changing the retail table.
        if(adventureCoin) {
            if(!adventureCoinVtable[0]) {
                std::copy_n(table,adventureCoinVtable.size(),adventureCoinVtable.begin());
                adventureCoinVtable[8]=reinterpret_cast<uintptr_t>(&adventureCoinConsumed);
            }
            field<uintptr_t*>(object,0)=adventureCoinVtable.data();
        } else if(id!=32005&&id!=32006&&id!=32738&&id!=34990) {
            if(!activityMaterialVtable[0]) {
                std::copy_n(table,activityMaterialVtable.size(),activityMaterialVtable.begin());
                activityMaterialVtable[7]=reinterpret_cast<uintptr_t>(&activityCanExplode);
            }
            field<uintptr_t*>(object,0)=activityMaterialVtable.data();
        }
        return centerScenePickup(object);
    }
    reinterpret_cast<Destroy>(table[0])(object,1);
    return nullptr;
}
static bool installActivityFactory() {
    if(activityOriginalFactory)return true;
    auto* entry=reinterpret_cast<unsigned char*>(0x5cb79a);
    constexpr unsigned char expected[]={0xb8,0x5c,0xa4,0x65,0x00,0xe8,0x60,0x4d,0x05,0x00};
    if(std::memcmp(entry,expected,sizeof(expected))||*reinterpret_cast<uintptr_t*>(0x7a2dcc+4)!=0x5ce765)return false;
    auto* bridge=static_cast<unsigned char*>(VirtualAlloc(nullptr,16,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    if(!bridge)return false;
    QqtMemoryPatchObservationV2::ObserveAllocation(bridge,16);
    // Copy only the complete MOV, then return to the original relative CALL.
    // Copying all ten bytes would relocate its SEH target incorrectly.
    unsigned char observedBridgeBytes[10]{};
    std::memcpy(observedBridgeBytes,expected,5);observedBridgeBytes[5]=0xe9;
    const int32_t observedBack=static_cast<int32_t>(reinterpret_cast<uintptr_t>(entry+5)-reinterpret_cast<uintptr_t>(bridge+10));
    std::memcpy(observedBridgeBytes+6,&observedBack,4);
    QqtMemoryPatchObservationV2::WriteGuard observedBridge(25,bridge,observedBridgeBytes,sizeof(observedBridgeBytes));
    std::memcpy(bridge,expected,5);bridge[5]=0xe9;
    const int32_t back=static_cast<int32_t>(reinterpret_cast<uintptr_t>(entry+5)-reinterpret_cast<uintptr_t>(bridge+10));
    std::memcpy(bridge+6,&back,4);
    DWORD old=0;
    if(!VirtualProtect(bridge,16,PAGE_EXECUTE_READ,&old)){QqtMemoryPatchObservationV2::ObservedVirtualFree(bridge,0,MEM_RELEASE);return false;}
    FlushInstructionCache(GetCurrentProcess(),bridge,16);
    observedBridge.Complete(true);
    unsigned char jump[5]={0xe9,0,0,0,0};
    const int32_t target=static_cast<int32_t>(reinterpret_cast<uintptr_t>(&activitySceneFactory)-reinterpret_cast<uintptr_t>(entry+5));
    std::memcpy(jump+1,&target,4);
    activityOriginalFactory=reinterpret_cast<ActivityFactory>(bridge);
    if(!writeCode(entry,jump,sizeof(jump))){activityOriginalFactory=nullptr;QqtMemoryPatchObservationV2::ObservedVirtualFree(bridge,0,MEM_RELEASE);return false;}
    return true;
}
using ActivityRecycle = void (__thiscall*)(void*,uint32_t);
static ActivityRecycle activityOriginalRecycle=nullptr;
static bool activityRecycleInstalled=false;
static void __fastcall activityRecycle(void* dispatcher,void*,uint32_t id) {
    if (!qqt_activity_pickups::material(id) && activityOriginalRecycle) activityOriginalRecycle(dispatcher,id);
}
static bool installActivityRecycle() {
    if(activityOriginalRecycle)return true;
    auto* entry=reinterpret_cast<unsigned char*>(0x5e2b40);
    constexpr unsigned char expected[]={0x55,0x8b,0xec,0x51,0x51};
    if(std::memcmp(entry,expected,sizeof(expected)))return false;
    auto* bridge=static_cast<unsigned char*>(VirtualAlloc(nullptr,16,MEM_COMMIT|MEM_RESERVE,PAGE_READWRITE));
    if(!bridge)return false;
    QqtMemoryPatchObservationV2::ObserveAllocation(bridge,16);
    unsigned char observedBridgeBytes[10]{};
    std::memcpy(observedBridgeBytes,expected,5);observedBridgeBytes[5]=0xe9;
    const int32_t observedBack=static_cast<int32_t>(reinterpret_cast<uintptr_t>(entry+5)-reinterpret_cast<uintptr_t>(bridge+10));
    std::memcpy(observedBridgeBytes+6,&observedBack,4);
    QqtMemoryPatchObservationV2::WriteGuard observedBridge(26,bridge,observedBridgeBytes,sizeof(observedBridgeBytes));
    std::memcpy(bridge,expected,sizeof(expected));bridge[5]=0xe9;
    const int32_t back=static_cast<int32_t>(reinterpret_cast<uintptr_t>(entry+5)-reinterpret_cast<uintptr_t>(bridge+10));
    std::memcpy(bridge+6,&back,4);
    DWORD old=0;
    if(!VirtualProtect(bridge,16,PAGE_EXECUTE_READ,&old)){QqtMemoryPatchObservationV2::ObservedVirtualFree(bridge,0,MEM_RELEASE);return false;}
    FlushInstructionCache(GetCurrentProcess(),bridge,16);
    observedBridge.Complete(true);
    unsigned char jump[5]={0xe9,0,0,0,0};
    const int32_t target=static_cast<int32_t>(reinterpret_cast<uintptr_t>(&activityRecycle)-reinterpret_cast<uintptr_t>(entry+5));
    std::memcpy(jump+1,&target,4);
    activityOriginalRecycle=reinterpret_cast<ActivityRecycle>(bridge);
    if(!writeCode(entry,jump,sizeof(jump))){activityOriginalRecycle=nullptr;QqtMemoryPatchObservationV2::ObservedVirtualFree(bridge,0,MEM_RELEASE);return false;}
    return true;
}

// The native item-cell predicate feeds both the nearby and whole-map AI
// target scans. Ignore cells containing only pickups that a Boss must pass
// through, or emergency tools that it may collect only along another route.
static int __fastcall bossItemTargetCell(void* actor, void*, int row, int col) {
    using Predicate = int (__thiscall*)(void*, int, int);
    const int nativeResult = native<Predicate>(0x5b275e)(actor, row, col);
    if (!nativeResult || !supported || !bossPickupInstalled || !bossItemTargetInstalled ||
        inPractice() || !actor) return nativeResult;
    void* game = field<void*>(actor, 0x3fc);
    if (!game || game != field<void*>(clientLayer(), 0x7d4)) return nativeResult;
    void* rule = field<void*>(game, 0x4ea4);
    if (!rule || (field<int>(rule, 8) != 1 && field<int>(rule, 8) != 2)) return nativeResult;
    const uint16_t id = field<uint16_t>(actor, 0x328);
    if (id < 30000 || id > 30200) return nativeResult;
    using Lookup = void* (__thiscall*)(void*, int, int);
    void* cell = native<Lookup>(0x5d9b59)(static_cast<unsigned char*>(game) + 0xf10, row, col);
    if (!cell) return nativeResult;
    auto** begin = field<void**>(cell, 4);
    auto** end = field<void**>(cell, 8);
    if (!begin || !end || end <= begin || end - begin > 64) return nativeResult;
    for (auto** entry = begin; entry != end; ++entry) {
        if (!*entry) return nativeResult;
        const uint32_t itemID = field<uint32_t>(*entry, 0x0c);
        if (!incrementalBossPickup(itemID) && itemID != 24 && itemID != 27)
            return nativeResult;
    }
    return 0;
}

#include "../qqt-features/activity_pickup_bridge.h"
#include "../qqt-features/competitive_contacts.h"

// The shared scene-item collision callback sends 0x0FAC. Temporarily mark
// each blocked incremental pickup invisible while the original callback
// runs, so its other map interactions and every allowed pickup keep their
// native behaviour. Restore the scene objects before this tick ends.
static void __fastcall bossPickupOnWalk(void* listener, void*, void* actor) {
    using Walk = void (__thiscall*)(void*, void*);
    auto original = native<Walk>(0x60c357);
    const bool boss = normalBossPickupActor(listener, actor);
    if (!supported || !bossPickupInstalled || inPractice() || !listener || !actor) {
        original(listener, actor);
        return;
    }
    void* game = field<void*>(listener, 4);
    if (!game || game != field<void*>(clientLayer(),0x7d4)) { original(listener,actor); return; }
    if(QqtCompetitiveContacts::stationaryNativeWalk(game,actor)) {
        QqtCompetitiveContacts::standingPickup(game,actor,&bossPickupOnWalk);
        return;
    }
    QqtCompetitiveContacts::observeWalk(game,actor);
    const int row = static_cast<int>(field<float>(actor, 0x33c)) / 40;
    const int col = static_cast<int>(field<float>(actor, 0x338)) / 40;
    const bool protectFields = selfPlacedScene(game);
    const auto owner = field<uint16_t>(actor,0x328);
    if (protectFields) {
        selfPlacedFields.scene(game,field<uint32_t>(game,0x14));
        selfPlacedFields.walk(owner,row,col,field<uint32_t>(game,0x4b48));
    }
    using Lookup = void* (__thiscall*)(void*, int, int);
    void* cell = native<Lookup>(0x5d9b59)(static_cast<unsigned char*>(game) + 0x2220, row, col);
    if (!cell) {
        original(listener, actor);
        return;
    }
    auto** begin = field<void**>(cell, 4);
    auto** end = field<void**>(cell, 8);
    if (!begin || !end || end < begin || end - begin > 64) {
        original(listener, actor);
        return;
    }
    struct Restore {
        void* hidden[64] = {};
        unsigned count = 0;
        ~Restore() {
            for (unsigned index = 0; index < count; ++index)
                field<uint8_t>(hidden[index], 0x18) = 1;
        }
    } restore;
    for (auto** entry = begin; entry != end; ++entry) {
        void* item = *entry;
        const auto itemID = item ? field<uint32_t>(item,0x0c) : 0;
        const bool activity = item && (qqt_activity_pickups::material(itemID) ||
            qqt_activity_pickups::managedPetCard(field<uint32_t>(game,0x14),itemID));
        const bool capped = item && QqtPickupCaps::Blocks(field<uint32_t>(game,0x14),field<uint16_t>(actor,0x328),field<uint32_t>(item,0x0c));
        const bool hideActivity=activity&&(!activityPickupBridgeInstalled||actor!=field<void*>(game,0x4b34)||!qqt_activity_pickups::validPlayer(field<uint16_t>(actor,0x328)));
        bool ownField = false;
        if (protectFields && (itemID == 42 || itemID == 43)) {
            const auto tick = field<uint32_t>(item,0x14);
            const bool unique = std::none_of(begin,end,[&](void* other) {
                return other && other != item && field<uint32_t>(other,0x0c) == itemID &&
                    field<uint32_t>(other,0x14) == tick;
            });
            ownField = unique && selfPlacedFields.blocks(owner,row,col,itemID,tick,item);
        }
        if (item && (ownField || capped || hideActivity || (boss && incrementalBossPickup(field<uint32_t>(item, 0x0c)))) &&
            field<uint8_t>(item, 0x18) == 1) {
            restore.hidden[restore.count++] = item;
            field<uint8_t>(item, 0x18) = 0;
            if(capped && actor==field<void*>(game,0x4b34))
                QqtPickupCaps::Attempt(field<uint32_t>(game,0x14),field<uint16_t>(actor,0x328),field<uint32_t>(item,0x0c),GetTickCount(),&QqtFeatureCommands::Send);
        }
    }
    // Retail checks only the first object in a cell. Keep blocked objects in
    // the real vector, but move the first landed eligible object to its head.
    QqtCompetitiveContacts::rotateReady(begin,end);
    void* attempted=begin!=end?*begin:nullptr;
    original(listener, actor);
    // An activity waits for the server and remains at the head. Give the
    // next object a turn even if this player has already claimed an egg.
    // Re-read the native vector because ordinary pickup can remove objects.
    QqtCompetitiveContacts::yieldHead(static_cast<unsigned char*>(game)+0x2220,row,col,attempted);
}

// Map-element pickup requests use a second path reached before the scene
// object scan. It must apply the same filter, otherwise a Boss can still
// consume a +1 item embedded in a map cell.
static void __fastcall bossMapPickup(void* listener, void*, void* actor) {
    using Pickup = void (__thiscall*)(void*, void*);
    auto original = native<Pickup>(0x60c518);
    if (!supported || !bossPickupInstalled || inPractice() || !listener || !actor) { original(listener,actor);return; }
    void* game = field<void*>(listener, 4);
    if(!game || game!=field<void*>(clientLayer(),0x7d4)){original(listener,actor);return;}
    const bool boss=normalBossPickupActor(listener,actor);
    const int row = static_cast<int>(field<float>(actor, 0x33c)) / 40;
    const int col = static_cast<int>(field<float>(actor, 0x338)) / 40;
    using Lookup = void* (__thiscall*)(void*, int, int);
    void* element = native<Lookup>(0x5dbd54)(static_cast<unsigned char*>(game) + 0x4e30, row, col);
    if(element&&!QqtCompetitiveContacts::allowMapPickup(game,field<uint32_t>(element,4)))return;
    if(element && QqtPickupCaps::Blocks(field<uint32_t>(game,0x14),field<uint16_t>(actor,0x328),field<uint32_t>(element,4))) {
        if(actor==field<void*>(game,0x4b34))QqtPickupCaps::Attempt(field<uint32_t>(game,0x14),field<uint16_t>(actor,0x328),field<uint32_t>(element,4),GetTickCount(),&QqtFeatureCommands::Send);
        return;
    }
    if (boss && element && incrementalBossPickup(field<uint32_t>(element, 4))) return;
    original(listener, actor);
}
static void resetPseudoClient();
static bool pseudoClientHasState();
static void releasePendingPreview();
static void capturePseudoNPCs(void* game);
static void processPseudoClientQueues();
static bool beginWorldDamageFrame(void* game, int elapsed);
static void endWorldDamageFrame(bool owner);
// Incremented exactly once per successful practice scene construction by the
// practiceRule factory hook below. It is independent of game+0x10, which is
// not a stable epoch (checkpoint field audit, 2026-10-30).
static uint64_t practiceSceneGeneration = 0;
static void* activeConstructedGame = nullptr;
// This identity is independent of practice: online and practice rule-factory
// success both mark a real scene construction, including same-address reuse.
static uint64_t localOperationSceneGeneration = 0;
static void* localOperationConstructedGame = nullptr;
static qqt_input::HeldDirections heldGameDirections;
static void localOperationSceneConstructed(void* game, int nativeRule) {
    heldGameDirections.beginScene(nativeRule == 12);
    selfPlacedFields.scene(nullptr,0);
    ++localOperationSceneGeneration;
    if (!localOperationSceneGeneration) ++localOperationSceneGeneration;
    localOperationConstructedGame = game;
}
#include "practice_position_restore.h"
#include "practice_mp4_recorder.h"
#include "practice_section_role_restore.h"
#include "practice_restore_mode.h"
#include "practice_record_keys.h"
static void practiceSectionRoleCapture();
static void practiceSectionRolePoll(bool active);
// Default mode is the legacy complete checkpoint (0), matching the Python UI
// default qqtPositionMode=0. The gate below only refuses a restore after the
// mode really changed: a fresh entry keeps the old full-checkpoint semantics.
static bool practicePositionMode = false;
static qqt_practice_restore_mode::State practiceRestoreModeState;
static void practiceMp4Hotkeys(void* game, unsigned now);
static void practiceTrainingHotkeys(void* game, unsigned now);
static void practicePositionInit();
static void practicePositionNewSetup();
static void practicePositionSceneConstructed();
static void practicePositionFullRestored();
static bool practicePositionCanRecord();
static int practicePositionSaveNative();
static int practicePositionRestoreNative();
static constexpr auto& adventurePoints = QqtAdventureProgress::points;
using Lookup = int (__thiscall*)(void*, int, int);
static int __fastcall stoneResource(void* config, void*, int part, int action) {
    // The provider already maps cloth action 3 to the full-character _sit.img
    // stone sprite. The old seven-action table only prevents part 13 from
    // being constructed, so borrow its action-1 presence entry here.
    return native<Lookup>(0x453a60)(config, part, action == 3 && part == 13 ? 1 : action);
}
#define QQT_PRACTICE_SCENE_PREDICTOR 1
#define QQT_NPC_INTENT_NATIVE 1
namespace native_npc_intent {static void constructed(void*);}
#include "practice_scene.h"
#undef QQT_PRACTICE_SCENE_PREDICTOR
static bool practiceGrantItemsNow(void* game) {
    if (!game || !inPractice() || field<int>(game, 8) != 1) return false;
    void* player = field<void*>(game, 0x4b34);
    void* stats = player ? field<void*>(player, 0x400) : nullptr;
    if (!stats) return false;
    using AddItem = void (__thiscall*)(void*, int, int, int);
    using Refresh = void (__thiscall*)(void*);
    for (int item : practiceItems)
        native<AddItem>(0x5a9e83)(stats, item, 999, -1);
    practiceItemPlayer = player;
    field<unsigned char>(player, 0x475) = 1;
    native<Refresh>(0x5ac43d)(player);
    practiceItemSyncedPlayer = player;
    practiceGrantedScene = true;
    return true;
}
#include "practice_checkpoint_native.h"
#include "practice_data_replay.h"
static bool installPracticeInputPoll();
extern "C" void qqt_practice_checkpoint_note_seed(uint32_t seed) {
    installPracticeInputPoll();
    qqt_practice_checkpoint_native::noteSceneSeed(seed);
}
namespace practice_checkpoint = qqt_practice_checkpoint_native;
#include "practice_bubble_buffer_native.h"
#include "practice_monster_controls.h"
static void __fastcall footballSatelliteMove(void* manager, void*, void* bubble,
    int row, int col, int speed, int wrap) {
    void* game = field<void*>(clientLayer(), 0x7d4);
    void* rule = game ? field<void*>(game, 0x4ea4) : nullptr;
    if (bubble && rule) speed = qqt_football::dispatchSpeed(field<unsigned>(game, 0x18),
        field<int>(rule, 8), field<int>(bubble, 4), speed);
    using Move = void (__thiscall*)(void*, void*, int, int, int, int);
    native<Move>(0x5d3c1d)(manager, bubble, row, col, speed, wrap);
}
static void __fastcall practiceWaves(void* waves, void*, int player) {
    // This is the free-practice dummy generator (IDs 1000+), not the PVE
    // battlefield spawner. The PVE controller creates its own map monsters.
    if (!inPractice()) native<OneArg>(0x5c8cef)(waves, player);
}
static unsigned __fastcall practiceLimit(void* rule, void*) {
    if (inPractice()) return 0x7fffffffU;
    using Limit = unsigned (__thiscall*)(void*);
    const unsigned original = native<Limit>(practiceOriginalLimit(rule))(rule);
    if (!supported || !rule || field<uintptr_t>(rule, 0) != 0x7a44fc ||
        field<int>(rule, 8) != 2) return original;
    // 0x5f4960 binds rule+4 to its game; 0x5c8253 copies the complete
    // 0x5ae-byte GAME_BEGIN at game+0x14, including GameTime at +0x5aa.
    void* game = field<void*>(rule, 4);
    if (!game || field<void*>(clientLayer(), 0x7d4) != game ||
        field<void*>(game, 0x4ea4) != rule) return original;
    return qqt_football::roundLimit(original, field<unsigned>(game, 0x18),
        field<int>(rule, 8), field<unsigned>(game, 0x5be));
}
namespace qqt_workbook_dispatch { inline void sceneTick(void*); inline void cancel(void*); }
static void resetPracticeStage() {
    practiceStageGame = nullptr;
    practiceStageSawMonsters = false;
    practiceStageEndSignalled = false;
    practiceStageReady = false;
    practiceStageRemaining = 0;
    practiceStageClearSince = 0;
}
static unsigned countLivingPracticeMonsters(void* game) {
    if (!game) return 0;
    auto** begin = field<void**>(game, 0x264c);
    auto** end = field<void**>(game, 0x2650);
    if (!begin || end < begin || end - begin > 256) return 0;
    unsigned count = 0;
    for (auto** at = begin; at != end; ++at) {
        void* actor = *at;
        if (!actor || field<unsigned short>(actor, 0x328) < 20000) continue;
        void* stats = field<void*>(actor, 0x400);
        if (stats && (field<int>(stats, 0xe0) ^ 0x1234) > 0) ++count;
    }
    return count;
}
static void __fastcall practiceRoundEnd(void* rule, void*, int player) {
    // The original callback enters a terminal round state and may leave the
    // tutorial. Keep local practice alive, but retain its completion signal.
    if (!inPractice()) { native<OneArg>(0x5f4d1f)(rule, player); return; }
    if (practiceAdventure && rule && field<uintptr_t>(rule, 0) == 0x7a429c)
        practiceStageEndSignalled = true;
}
static void grantPracticeItems(void* player) {
    if (practiceAdventure || !player || practiceItemPlayer == player) return;
    void* stats = field<void*>(player, 0x400);
    if (!stats) return;
    // Use the native inventory path. The last argument is the original
    // unlimited-duration sentinel.
    using AddItem = void (__thiscall*)(void*, int, int, int);
    for (int item : practiceItems)
        native<AddItem>(0x5a9e83)(stats, item, 999, -1);
    practiceItemPlayer = player;
}
static void refreshPracticeItemHud(void* player) {
    if (practiceAdventure || !player || practiceItemPlayer != player || practiceItemSyncedPlayer == player) return;
    void* owner = field<void*>(player, 0x3fc);
    if (!owner) return;
    // The native player update uses this flag to copy all seven inventory
    // slots into the status bar. Adding an item does not set it, while using
    // an item reaches the same status-bar update through a separate path.
    field<unsigned char>(player, 0x475) = 1;
    native<NoArgs>(0x5ac43d)(player);
    practiceItemSyncedPlayer = player;
}
static bool realAdventureRetryGame(void* game) {
    void* rule = game ? field<void*>(game, 0x4ea4) : nullptr;
    return supported && game && field<void*>(clientLayer(), 0x7d4) == game &&
        !inPractice() && field<int>(game, 8) == 1 && rule && field<uintptr_t>(rule, 0) == 0x7a429c;
}
static void __fastcall realSecondaryCornerTick(uintptr_t controller,uintptr_t,int elapsed) {
    real_turn::tickNativeCorner(controller,elapsed,realAdventureRetryGame(real_turn::field<void*>(0x80724c)));
}
#include "npc_intent_native.h"
static void sampleTeamSteps(void* game) {
    QqtTabSampleTestNative::Sample(clientLayer(),game,supported);
    QqtTeamStepsNative::Sample(clientLayer(),game,supported && QqtTeamSteps::installed);
}
// The stage timer belongs to game time. While a checkpoint replay drives the
// scene clock, follow the same virtual wall timeline that the client uses so
// the saved age is reproduced instead of advancing with the real clock.
static DWORD practiceStageNow() {
    uint32_t mapped = 0;
    if (practice_checkpoint::replayActive() && practice_checkpoint::sceneWallTime(mapped)) return mapped;
    return GetTickCount();
}
static void activitySceneTick(void* game);
static bool practiceExtraScene(void* game) {
    return supported && inPractice() && practiceAdventure && game &&
        field<void*>(clientLayer(), 0x7d4) == game && field<int>(game, 8) == 1;
}
static bool practiceMonsterActor(void* actor) {
    void* game = field<void*>(clientLayer(), 0x7d4);
    if (!actor || !practiceExtraScene(game) || game != activeConstructedGame ||
        !practiceSceneGeneration || field<uintptr_t>(actor, 0) != 0x7a1f54 ||
        field<void*>(actor, 0x3fc) != static_cast<unsigned char*>(game) + 0x1310 ||
        actor == field<void*>(game, 0x4b34) || field<uint16_t>(actor, 0x328) < 20000)
        return false;
    // A constructor's not-yet-registered actor must keep its spawn position.
    // Pets, other players and a previous scene's actor never enter this gate.
    auto** begin = field<void**>(game, 0x264c);
    auto** end = field<void**>(game, 0x2650);
    if (!begin || !end || end < begin || end - begin > 256) return false;
    for (auto** at = begin; at != end; ++at) if (*at == actor) return true;
    return false;
}
static void* practiceMonsterCustomCaster(void* game, unsigned family) {
    // Read the same registered actor id/role contract as the custom handlers,
    // without installing development-only Boss handlers into a formal build.
    if (!practiceExtraScene(game) || (family != 1 && family != 2)) return nullptr;
    auto** begin = field<void**>(game, 0x264c);
    auto** end = field<void**>(game, 0x2650);
    if (!begin || !end || end < begin || end - begin > 256) return nullptr;
    const uint8_t role = family == 1 ? 203 : 202;
    for (auto** at = begin; at != end; ++at) {
        void* actor = *at;
        if (actor && field<uint16_t>(actor, 0x328) == 30001 &&
            field<uint8_t>(actor, 0x394) == role && practiceMonsterActor(actor)) return actor;
    }
    return nullptr;
}
static void __fastcall practiceMonsterSkillEvent(void* receiver, void*, int schema, void* body) {
    // These custom skills arrive through a separate native receiver instead
    // of CNPCActor::DispatchSkill. Gate only new casts from a registered prince
    // in this practice scene. Tick cleanup, existing projectiles/ground items,
    // HP/loot/Ready/state messages and cancellation callbacks remain native.
    if (schema == 0x1169 && body && practiceMonsterNoSkills &&
        qqt_practice_monster::state.installed) {
        const auto family = qqt_practice_monster::customSkillFamily(field<uint16_t>(body, 10));
        void* game = receiver ? field<void*>(receiver, 4) : nullptr;
        if (family && practiceExtraScene(game) && game == activeConstructedGame) {
            void* caster = practiceMonsterCustomCaster(game, family);
            if (practiceMonsterActor(caster)) {
                ++qqt_practice_monster::state.blockedSkills;
                return;
            }
        }
    }
    QqtPetrificationEvents::Skill(receiver, nullptr, schema, body);
}
static void installPracticeMonsterControls() {
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(base) != 0x400000) return;
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    qqt_practice_monster::install(image,
        {&practiceMonsterActor, &practiceMonsterFrozen, &practiceMonsterNoSkills});
}
static bool practiceRegionCursor(void* game, void*& manager, QqtAdventureRegions::Cursor& cursor) {
    manager = nullptr;
    if (!practiceExtraScene(game)) return false;
    auto* world = static_cast<unsigned char*>(game) + 0x1310;
    manager = field<void*>(world, 0x3b80);
    return manager && QqtAdventureRegions::Inspect(manager, cursor) &&
        field<void*>(manager, 0x1c) == world;
}
struct PracticeRegionState {
    uintptr_t manager = 0;
    uint32_t count = 0, cleared = 0, all = 0;
    int32_t rect[4] = {0, 0, 0, 0};
    bool valid = false;
};
static PracticeRegionState practiceRegionLogged;
static DWORD practiceRegionLoggedAt = 0;
// 5E801B's terminal branch (index >= count-1) is the native terminal field
// state: byte[+0xA4] = 1, [0x20] = [0x24] = 0 and [0x28]/[0x2C] = the two cell
// extents from 5C378F/5C3795. Those globals start at 15/13 in the image but are
// rewritten at runtime (practice measured 40/17, map 1650 then 21/18), so always
// call the getters; 5EF073 uses them as column/row bound. A scene can
// already carry +0xA4 = 1 while the rect is still the single field rect
// (observed live as 4,1,12,11), which leaves native rect consumers on that
// field. Write only the exact bytes 5E801B writes on that branch; never
// invent +0xA4 or a size of our own.
static bool practiceRegionOpenWholeMap(void* manager) {
    if (!manager || field<unsigned char>(manager, 0xa4) != 1) return false;
    using Bounds = int (*)();
    const int columns = native<Bounds>(0x5c378f)();
    const int rows = native<Bounds>(0x5c3795)();
    if (columns <= 0 || rows <= 0 || columns > 256 || rows > 256) return false;
    int32_t* rect = reinterpret_cast<int32_t*>(static_cast<unsigned char*>(manager) + 0x20);
    if (rect[0] == 0 && rect[1] == 0 && rect[2] == columns && rect[3] == rows) return false;
    rect[0] = 0;
    rect[1] = 0;
    rect[2] = columns;
    rect[3] = rows;
    return true;
}
// The manager this module has opened and whose rectangle is the whole map.
// Closing the toggle must restore a field boundary on that same scene, so the
// marker is keyed by the audited construction identity (practiceSceneGeneration
// and activeConstructedGame from practice_scene.h), not by the manager pointer
// alone: a rebuilt scene can reuse the same manager address and must not
// inherit this state.
struct PracticeRegionApplied {
    uint64_t generation = 0;
    uintptr_t game = 0;
    uintptr_t manager = 0;
    bool opened = false;  // this module put the whole-map rectangle here
};
static PracticeRegionApplied practiceRegionApplied;

// Copy the native field records out of the manager. Layout audited in
// QqtAdventureRegions: begin at +0x0c, end at +0x10, stride 16 bytes, each
// record being the four words the terminal branch copies from.
static bool practiceRegionFields(void* manager, qqt_practice_region_bounds::Rect* out,
                                 unsigned& count) {
    count = 0;
    if (!manager || !out) return false;
    const uintptr_t begin = QqtAdventureRegions::Read<uintptr_t>(manager, 0x0c);
    const uintptr_t end = QqtAdventureRegions::Read<uintptr_t>(manager, 0x10);
    if (!begin || end <= begin || (end - begin) % 16) return false;
    const unsigned total = static_cast<unsigned>((end - begin) / 16);
    if (!total || total > QqtAdventureRegions::maximumRegions) return false;
    if (!QqtAdventureRegions::Readable(reinterpret_cast<const void*>(begin),
                                       static_cast<size_t>(end - begin))) return false;
    for (unsigned i = 0; i < total; ++i) {
        const void* entry = reinterpret_cast<const void*>(begin + i * 16);
        out[i].left = QqtAdventureRegions::Read<int32_t>(entry, 0);
        out[i].top = QqtAdventureRegions::Read<int32_t>(entry, 4);
        out[i].width = QqtAdventureRegions::Read<int32_t>(entry, 8);
        out[i].height = QqtAdventureRegions::Read<int32_t>(entry, 12);
    }
    count = total;
    return true;
}
// Local player cell for the field lookup. The native cell check reads the
// movement actor at world+0x3828 (game+0x4b38) and derives row from +0x33c
// and column from +0x338 after an integer divide by 40 (0x5B7C6B..0x5B7C93),
// so that actor is used first; the checkpoint's local player (game+0x4b34) is
// only a fallback for scenes that leave the movement slot empty.
static bool practiceRegionPlayerCell(void* game, int& column, int& row) {
    void* player = game ? field<void*>(game, 0x4b38) : nullptr;
    if (!player) player = game ? field<void*>(game, 0x4b34) : nullptr;
    if (!player) return false;
    const float x = field<float>(player, 0x338);
    const float y = field<float>(player, 0x33c);
    constexpr float kCell = 40.0f;
    if (!(x >= 0.0f && x < 1.0e6f && y >= 0.0f && y < 1.0e6f)) return false;
    column = static_cast<int>(x / kCell);
    row = static_cast<int>(y / kCell);
    return true;
}
static qqt_practice_region_bounds::Rect practiceRegionRect(void* manager) {
    qqt_practice_region_bounds::Rect rect;
    rect.left = field<int32_t>(manager, 0x20);
    rect.top = field<int32_t>(manager, 0x24);
    rect.width = field<int32_t>(manager, 0x28);
    rect.height = field<int32_t>(manager, 0x2c);
    return rect;
}
// Closing side, re-applied on every tick while the toggle stays closed: write
// the current field rectangle to manager+0x20..0x2c, the four words the native
// movement getter 0x5E7F92 copies. The cursor, the +0xA4 terminal byte and
// every actor stay untouched, so nothing is rebuilt and no dead monster comes
// back; a later native 0x5E801B terminal rewrite of the whole map is corrected
// on the next tick instead of leaving the boundary open.
static bool practiceRegionLockBounds(void* game, void* manager,
                                     QqtAdventureRegions::Cursor cursor) {
    qqt_practice_region_bounds::Rect fields[QqtAdventureRegions::maximumRegions] = {};
    unsigned count = 0;
    if (!practiceRegionFields(manager, fields, count)) {
        practiceTracef("region-lock refused: field list unreadable\n");
        return false;
    }
    int column = -1, row = -1;
    practiceRegionPlayerCell(game, column, row);
    const int index = field<int32_t>(manager, 4);
    const auto plan = qqt_practice_region_bounds::plan(fields, count, index, column, row);
    if (!plan.write) {
        practiceTracef("region-lock refused count=%u cleared=%u cursor=%d cell=%d,%d\n",
                       count, cursor.cleared, index, column, row);
        return false;
    }
    const auto current = practiceRegionRect(manager);
    if (qqt_practice_region_bounds::same(current, plan.rect)) return false;
    int32_t* rect = reinterpret_cast<int32_t*>(static_cast<unsigned char*>(manager) + 0x20);
    rect[0] = plan.rect.left;
    rect[1] = plan.rect.top;
    rect[2] = plan.rect.width;
    rect[3] = plan.rect.height;
    practiceTracef("region-lock count=%u cleared=%u cursor=%d cell=%d,%d field=%d source=%s "
                   "rect=%d,%d,%d,%d was=%d,%d,%d,%d\n",
                   count, cursor.cleared, index, column, row, plan.index,
                   qqt_practice_region_bounds::describe(plan.source),
                   static_cast<int>(plan.rect.left), static_cast<int>(plan.rect.top),
                   static_cast<int>(plan.rect.width), static_cast<int>(plan.rect.height),
                   static_cast<int>(current.left), static_cast<int>(current.top),
                   static_cast<int>(current.width), static_cast<int>(current.height));
    return true;
}
static void practiceUnlockRegionTick(void* game) {
    if (!(practiceExtraInstalled & 1u)) return;
    void* manager = nullptr;
    QqtAdventureRegions::Cursor cursor;
    if (!practiceRegionCursor(game, manager, cursor)) {
        practiceRegionApplied = PracticeRegionApplied{};
        return;
    }
    if (practiceRegionApplied.manager != reinterpret_cast<uintptr_t>(manager) ||
        practiceRegionApplied.game != reinterpret_cast<uintptr_t>(game) ||
        practiceRegionApplied.generation != practiceSceneGeneration)
        practiceRegionApplied = PracticeRegionApplied{};
    if (!practiceUnlockRegions) {
        // Toggle closed: keep the current field boundary in force. This is
        // re-evaluated on every tick by value, so a native 0x5E801B terminal
        // rewrite of the whole map is corrected again instead of staying open,
        // and no extra write happens while the rectangle already matches.
        if (practiceRegionApplied.opened && !practice_checkpoint::legacyPracticeRules())
            practiceRegionLockBounds(game, manager, cursor);
        return;
    }
    bool changed = false;
    if (cursor.cleared < cursor.count) {
        changed = QqtAdventureRegions::Reconcile(manager, cursor.count, cursor.count,
                                                &QqtAdventureRegions::AdvanceNative);
        auto* world = static_cast<unsigned char*>(game) + 0x1310;
        if (!QqtAdventureRegions::Inspect(manager, cursor) ||
            field<void*>(manager, 0x1c) != world) return;
    }
    if (practiceRegionOpenWholeMap(manager)) changed = true;
    // Only the native terminal state (all fields cleared) carries the whole
    // map; remember it so closing the toggle knows there is a rectangle to
    // put back. A partially advanced manager is left to the next tick.
    if (field<unsigned char>(manager, 0xa4) == 1)
        practiceRegionApplied = PracticeRegionApplied{
            practiceSceneGeneration, reinterpret_cast<uintptr_t>(game),
            reinterpret_cast<uintptr_t>(manager), true};
    PracticeRegionState state;
    state.manager = reinterpret_cast<uintptr_t>(manager);
    state.count = cursor.count;
    state.cleared = cursor.cleared;
    state.all = field<unsigned char>(manager, 0xa4);
    for (int i = 0; i < 4; ++i) state.rect[i] = field<int32_t>(manager, 0x20 + i * 4);
    state.valid = true;
    const bool same = practiceRegionLogged.valid &&
        practiceRegionLogged.manager == state.manager &&
        practiceRegionLogged.count == state.count &&
        practiceRegionLogged.cleared == state.cleared &&
        practiceRegionLogged.all == state.all &&
        practiceRegionLogged.rect[0] == state.rect[0] &&
        practiceRegionLogged.rect[1] == state.rect[1] &&
        practiceRegionLogged.rect[2] == state.rect[2] &&
        practiceRegionLogged.rect[3] == state.rect[3];
    if (!changed && same) return;
    // The field manager may rewrite the rect on its own schedule; keep the
    // diagnostic to one line per second instead of logging that race per tick.
    const DWORD now = GetTickCount();
    if (!changed && practiceRegionLogged.valid && now - practiceRegionLoggedAt < 1000) return;
    practiceRegionLoggedAt = now;
    practiceRegionLogged = state;
    practiceTracef("region-unlock count=%u cleared=%u all=%u rect=%d,%d,%d,%d changed=%u\n",
                   state.count, state.cleared, state.all, static_cast<int>(state.rect[0]),
                   static_cast<int>(state.rect[1]), static_cast<int>(state.rect[2]),
                   static_cast<int>(state.rect[3]), changed ? 1u : 0u);
}
static void practiceTickApply(void* game, int elapsed) {
    if(supported&&!inPractice()&&QqtMatchStart::Hold(game))return;
    const bool worldDue = localOperationWorldDue(game, elapsed);
    if (worldDue) {
        QqtPetrificationNative::Tick(clientLayer(),game,supported&&petrificationInstalled);
        QqtPetrificationEvents::Tick(clientLayer(),game);
        sampleTeamSteps(game);
        QqtUDPRecovery::Retransmit::Instance().Observe(realAdventureRetryGame(game), reinterpret_cast<uintptr_t>(game),
            game ? field<DWORD>(game, 0x10) : 0, GetTickCount());
    }
    // Sample on the same game clock and before the native tick. The monster
    // chase then reads the current tick's n-ms-old cell without adding a frame.
    samplePracticeTargetHistory(game, elapsed);
    const bool damageFrameOwner = beginWorldDamageFrame(game, elapsed);
    {
        QqtAdventurePlayerRegions::MovementTickScope movement(
            game == localOperationConstructedGame ? game : nullptr, localOperationSceneGeneration);
        native<OneArg>(0x5c8703)(game, elapsed);
    }
    endWorldDamageFrame(damageFrameOwner);
    if (worldDue) {
        native_npc_intent::tick(game);
        QqtJiePrinceNative::tick(game);
        QqtGoldenPrinceNative::tick(game);
        QqtPetrificationNative::Tick(clientLayer(),game,supported&&petrificationInstalled);
        QqtPetrificationEvents::Tick(clientLayer(),game);
        QqtAdventureRegions::Tick(clientLayer(),game,supported && QqtAdventureRegions::installed,GetTickCount());
        sampleTeamSteps(game);
        qqt_workbook_dispatch::sceneTick(game);
        activitySceneTick(game);
        // The original type-3 contact callback is a grid-crossing event.
        // Recheck after real world movement on a 64 Hz boundary, including
        // competitive Boss classes that take the native movement pass.
        // Custom lock-state observations above must be sent before a kill.
        qqt_competitive_boss_contact::tick({clientLayer(),game,
            localOperationConstructedGame,localOperationSceneGeneration,
            supported,inPractice(),practice_checkpoint::g_watchOnly ||
                field<int>(clientLayer(),0x56ee0)==3});
        // The reviewed 64 Hz pass above owns contact. Keep only pickup
        // liveness here so one frame cannot invoke two contact compensators.
        QqtCompetitiveContacts::tick(clientLayer(),game,supported&&bossPickupInstalled&&!inPractice()&&
            !practice_checkpoint::g_watchOnly&&field<int>(clientLayer(),0x56ee0)!=3&&
            !field<uint8_t>(clientLayer(),0x56f04),&bossPickupOnWalk,false);
    }
    qqt_bubble_fallback::tick(game, practiceLatencyInstalled && !inPractice(), GetTickCount());
    if (!inPractice() || field<void*>(clientLayer(), 0x7d4) != game) {
        if (pseudoClientHasState()) resetPseudoClient();
        resetPracticeStage();
        return;
    }
    if (practiceStageGame != game) {
        resetPracticeStage();
        practiceStageGame = game;
    }
    practiceUnlockRegionTick(game);
    if (practiceAdventure && (worldDue || practice_checkpoint::legacyReplayCadence())) {
        practiceStageRemaining = countLivingPracticeMonsters(game);
        if (practiceStageRemaining) {
            practiceStageSawMonsters = true;
            practiceStageClearSince = 0;
            practiceStageReady = false;
        } else if (practiceStageSawMonsters && !practiceStageReady) {
            const DWORD now = practiceStageNow();
            if (!practiceStageClearSince) practiceStageClearSince = now;
            // A short empty interval can occur between spawn waves. Do not
            // unlock the next stage until the roster stays clear.
            const DWORD stable = practiceStageEndSignalled ? 1500 : 3000;
            if (now - practiceStageClearSince >= stable) practiceStageReady = true;
        }
    }
    if (pseudoClientActive()) {
        capturePseudoNPCs(game);
        processPseudoClientQueues();
    } else if (!practiceCheckpointReplaySuppressPseudo() && pseudoClientHasState()) {
        resetPseudoClient();
    }
    void* player = field<void*>(game, 0x4b34);
    if (!player) return;
    grantPracticeItems(player);
    if (field<int>(game, 8) == 1 && field<unsigned>(game, 0x0c) >= 100)
        refreshPracticeItemHud(player);
    void* state = field<void*>(player, 0x36c);
    void* active = state ? field<void*>(state, 4) : nullptr;
    if (!active || field<uintptr_t>(active, 0) != 0x7a2198) {
        practiceDeathPlayer = nullptr;
        return;
    }
    if (practiceDeathPlayer != player) {
        practiceDeathPlayer = player;
        practiceDeathFirst = field<float>(player, 0x338);
        practiceDeathSecond = field<float>(player, 0x33c);
    }
    if (field<unsigned>(state, 8) < 5000) return;
    // Local practice has no server to send Relive. Reuse the original Relive
    // transition (also called by the native property-message handler), then
    // restore HP through the real stat methods. NPCs retain the selected
    // stage's original lifecycle. Clear the native death overlay using its
    // own setter; it otherwise waits at zero for a server notification.
    // The legacy angel can select another respawn cell. Local practice uses
    // the death cell instead, retaining the exact sub-cell (half-step) position.
    using SetCell = void (__thiscall*)(void*, short, short);
    using SetPosition = void (__thiscall*)(void*, float, float);
    native<SetCell>(0x5ad5e1)(player, static_cast<short>(practiceDeathSecond / 40),
                           static_cast<short>(practiceDeathFirst / 40));
    native<NoArgs>(0x5c0b08)(state);
    native<SetPosition>(0x5ad322)(player, practiceDeathFirst, practiceDeathSecond);
    void* dialog = field<void*>(game, 0x1310 + 0x3958);
    if (dialog && field<uintptr_t>(dialog, 0) == 0x7a4ac4)
        native<OneArg>(0x5b8ea4)(static_cast<unsigned char*>(game) + 0x1310, 0);
    void* stats = field<void*>(player, 0x400);
    if (stats) {
        uintptr_t table = field<uintptr_t>(stats, 0);
        using GetHealth = int (__thiscall*)(void*);
        const int maximum = native<GetHealth>(*reinterpret_cast<uintptr_t*>(table + 0x18))(stats);
        if (maximum > 0)
            native<OneArg>(*reinterpret_cast<uintptr_t*>(table + 0x0c))(stats, maximum);
    }
}
static bool practiceCheckpointReplaySuppressPseudo() {
    const auto phase = practice_checkpoint::phase();
    // Replay must reproduce delayed host messages and monster bubble queries,
    // not merely the final display delay. Suppressing these during simulation
    // changes explosions/AI and their RNG even after every queue has drained.
    return phase != practice_checkpoint::Phase::Idle &&
           phase != practice_checkpoint::Phase::Replay;
}
static bool practicePseudoFlameWindowScene(void* game) {
    return supported && practiceInstalled && pseudoClientActive() &&
        !practice_checkpoint::g_watchOnly && game && game == practice_checkpoint::currentGame() &&
        game == activeConstructedGame && practiceSceneGeneration &&
        GetCurrentThreadId() == qqt_practice_frame_timing::state.uiThread &&
        (field<int>(game, 8) == 1 || field<int>(game, 8) == 2);
}
static unsigned practicePseudoFlameWindowMs(void*) {
    return practice_checkpoint::legacyPseudoTiming() ? QqtAdventureFlameRearm::PseudoLifeMs :
        QqtAdventureFlameRearm::PseudoLifeForDelay(static_cast<unsigned>(practiceLatencyMs));
}
// Historical replay keeps the recorded rules until verified resume records
// Control11=0. New practice sessions use the player-only late-flame cutoff.
static bool practicePseudoLateFlameScene(void* game) {
    return practicePseudoFlameWindowScene(game) &&
        !practice_checkpoint::legacyPseudoTiming() &&
        !practice_checkpoint::legacyPracticeRules();
}
static bool practiceReviveProtectionScene(void*) {
    // Preserve old checkpoints' native revival until the verified resume
    // records the version-18 rule switch. Ordinary adventure returns true.
    return !practice_checkpoint::legacyPracticeRules();
}
static void practicePseudoFlameStarted(void* flame, void* game, unsigned life) {
    if (!flame || !game || !practicePseudoFlameWindowScene(game)) return;
    QqtAdventureFlameLate::Record(flame, game, field<uint32_t>(game, 0x4b48), life);
}
static uint64_t practicePseudoLateFlameGeneration() { return practiceSceneGeneration; }
static uint32_t practiceMonsterTargetDelayMs() {
    return qqt_practice_target::chaseDelayMs(static_cast<uint32_t>(practiceLatencyMs),
        practice_checkpoint::legacyPseudoTiming());
}
static bool practiceLegacyFlameWindowScene(void* game) {
    // Historical journals reproduce their original lifetime only until hash
    // verification. Continuing play appends Control9=0 at that exact tick.
    return supported && inPractice() && practiceAdventure && game &&
        game == practice_checkpoint::currentGame() && game == activeConstructedGame && practiceSceneGeneration &&
        GetCurrentThreadId() == qqt_practice_frame_timing::state.uiThread &&
        practice_checkpoint::legacyFlameWindow();
}
static void practiceCheckpointApplyControl(unsigned option, uint32_t value) {
    if (option == 0) practiceInfinite = value != 0;
    else if (option == 1) practiceBubbles = value != 0;
    else if (option == 2) {
        resetPseudoClient();
        practiceLatencyMs = static_cast<int>(value);
    }
    else if (option == 3) practiceUnlockRegions = value != 0;
    else if (option == 4) practiceOneCross = value != 0;
    else if (option == 5) practiceBreakHard = value != 0;
    else if (option == 6) practiceMonsterFrozen = value != 0;
    else if (option == 7) practiceMonsterNoSkills = value != 0;
    else if (option == 8) {
        practiceBubbleCorrectionReset();
        practiceBubblePositionCorrection = value != 0;
    }
    else if (option == 9) practice_checkpoint::setLegacyFlameWindow(value != 0);
    else if (option == 10) practice_checkpoint::setLegacyPseudoTiming(value != 0);
    else if (option == 11) practice_checkpoint::setLegacyPracticeRules(value != 0);
}
static void practiceCheckpointCaptureRuntime(qqt_practice_checkpoint_v2::RuntimeState& state) {
    using namespace qqt_practice_checkpoint_v2;
    state.stageClearAgeMs = practiceStageClearSince ? (GetTickCount() - practiceStageClearSince) : 0;
    state.stageRemaining = static_cast<uint16_t>(std::min<unsigned>(practiceStageRemaining, 256));
    state.stageSawMonsters = practiceStageSawMonsters ? 1 : 0;
    state.stageEndSignalled = practiceStageEndSignalled ? 1 : 0;
    state.stageReady = practiceStageReady ? 1 : 0;
    state.deathCached = practiceDeathPlayer ? 1 : 0;
    state.deathFirst = practiceDeathFirst;
    state.deathSecond = practiceDeathSecond;
}
static void practiceCheckpointApplyRuntime(const qqt_practice_checkpoint_v2::RuntimeState& state,
                                           uint32_t referenceNow) {
    void* game = field<void*>(clientLayer(), 0x7d4);
    practiceStageGame = game;
    practiceStageRemaining = state.stageRemaining;
    practiceStageSawMonsters = state.stageSawMonsters != 0;
    practiceStageEndSignalled = state.stageEndSignalled != 0;
    practiceStageReady = state.stageReady != 0;
    if (!state.stageClearAgeMs) practiceStageClearSince = 0;
    else if (state.stageClearAgeMs >= referenceNow) practiceStageClearSince = 1;
    else practiceStageClearSince = referenceNow - state.stageClearAgeMs;
    practiceDeathPlayer = state.deathCached && game ? field<void*>(game, 0x4b34) : nullptr;
    practiceDeathFirst = state.deathFirst;
    practiceDeathSecond = state.deathSecond;
    practiceItemPlayer = nullptr;
    practiceItemSyncedPlayer = nullptr;
}
static uint64_t practiceCheckpointRuntimeHash() {
    using namespace qqt_practice_checkpoint_v2;
    using namespace practice_checkpoint;
    uint64_t h = hashBegin();
    mixU32(h, practiceAdventure ? 1u : 0u);
    mixU32(h, practiceInfinite ? 1u : 0u);
    mixU32(h, practiceBubbles ? 1u : 0u);
    mixU8(h, practiceUnlockRegions ? 1 : 0);
    mixU8(h, practiceOneCross ? 1 : 0);
    mixU8(h, practiceBreakHard ? 1 : 0);
    if (!practice_checkpoint::legacyReplayHash()) {
        mixU8(h, practiceMonsterFrozen ? 1 : 0);
        mixU8(h, practiceMonsterNoSkills ? 1 : 0);
        mixU8(h, practiceBubblePositionCorrection ? 1 : 0);
    }
    void* regionManager = nullptr;
    QqtAdventureRegions::Cursor regionCursor;
    const bool hasRegions = practiceRegionCursor(field<void*>(clientLayer(), 0x7d4), regionManager, regionCursor);
    mixU8(h, hasRegions ? 1 : 0);
    if (hasRegions) {
        mixU32(h, regionCursor.count);
        mixU32(h, regionCursor.cleared);
        for (unsigned offset = 0x20; offset <= 0x2c; offset += 4)
            mixU32(h, field<uint32_t>(regionManager, offset));
    }
    mixU32(h, static_cast<uint32_t>(practiceLatencyMs));
    mixU32(h, static_cast<uint32_t>(practiceLevel));
    mixU32(h, static_cast<uint32_t>(practiceRole));
    mixU32(h, practiceStageRemaining);
    mixU8(h, practiceStageSawMonsters ? 1 : 0);
    mixU8(h, practiceStageEndSignalled ? 1 : 0);
    mixU8(h, practiceStageReady ? 1 : 0);
    const uint32_t age = practiceStageClearSince ? (GetTickCount() - practiceStageClearSince) : 0;
    mixU32(h, age / 50);
    mixU8(h, practiceDeathPlayer ? 1 : 0);
    mixF32(h, practiceDeathFirst);
    mixF32(h, practiceDeathSecond);
    return practicePseudoRuntimeHash(h);
}
struct PracticeReturnControls {
    bool pending = false;
    bool infinite = false;
    bool bubbles = false;
    int latency = 0;
    bool unlockRegions = false;
    bool oneCross = false;
    bool breakHard = false;
    bool monsterFrozen = false;
    bool monsterNoSkills = false;
    bool bubblePositionCorrection = false;
};
static PracticeReturnControls practiceReturnControls;
static void practiceCheckpointAfterReplay(uint32_t replayWallMs) {
    practicePositionFullRestored();
    (void)QqtPracticeMp4Rewind();
    (void)replayWallMs;
    // The replay used the original save wall-clock for deterministic timers.
    // Re-base the one practice timer we own to the current real clock while
    // preserving the saved age; do not leave it in the replay epoch.
    const uint32_t age = practice_checkpoint::package().runtime.stageClearAgeMs;
    practiceStageClearSince = age ? (GetTickCount() - age) : 0;
    if (age && !practiceStageClearSince) practiceStageClearSince = 1;
    practiceGrantedScene = practice_checkpoint::package().grantItems != 0;
    // Queues and display history were regenerated on the scene clock. Keep
    // them, including an unexpired delayed Space request, after control returns.
    if (!practice_checkpoint::g_watchOnly && practice_checkpoint::legacyFlameWindow()) {
        practice_checkpoint::setLegacyFlameWindow(false);
        practice_checkpoint::recordControl(practice_checkpoint::currentGame(), 9, 0);
    }
    if (!practice_checkpoint::g_watchOnly && practice_checkpoint::legacyPseudoTiming()) {
        practice_checkpoint::setLegacyPseudoTiming(false);
        practice_checkpoint::recordControl(practice_checkpoint::currentGame(), 10, 0);
    }
    if (!practice_checkpoint::g_watchOnly && practice_checkpoint::legacyPracticeRules()) {
        practice_checkpoint::setLegacyPracticeRules(false);
        practice_checkpoint::recordControl(practice_checkpoint::currentGame(), 11, 0);
    }
    if (practiceReturnControls.pending) {
        const PracticeReturnControls wanted = practiceReturnControls;
        practiceReturnControls.pending = false;
        void* game = field<void*>(clientLayer(), 0x7d4);
        const uint32_t values[] = {wanted.infinite ? 1u : 0u,
                                   wanted.bubbles ? 1u : 0u,
                                   static_cast<uint32_t>(wanted.latency),
                                   wanted.unlockRegions ? 1u : 0u, wanted.oneCross ? 1u : 0u,
                                   wanted.breakHard ? 1u : 0u,
                                   wanted.monsterFrozen ? 1u : 0u, wanted.monsterNoSkills ? 1u : 0u,
                                   wanted.bubblePositionCorrection ? 1u : 0u};
        const uint32_t restored[] = {practiceInfinite ? 1u : 0u,
                                     practiceBubbles ? 1u : 0u,
                                     static_cast<uint32_t>(practiceLatencyMs),
                                     practiceUnlockRegions ? 1u : 0u, practiceOneCross ? 1u : 0u,
                                     practiceBreakHard ? 1u : 0u,
                                     practiceMonsterFrozen ? 1u : 0u, practiceMonsterNoSkills ? 1u : 0u,
                                     practiceBubblePositionCorrection ? 1u : 0u};
        for (unsigned option = 0; option < 9; ++option) {
            if (values[option] == restored[option]) continue;
            // Preserve current preferences only AFTER verifying the exact
            // saved scene. Append changes to the continued input journal so
            // later saves and recordings can reconstruct this new branch.
            practiceCheckpointApplyControl(option, values[option]);
            practice_checkpoint::recordControl(game, option, values[option]);
        }
    }
}
static void practiceTraceText(const char* text) {
    practiceTracef("%s\n", text ? text : "");
}
static bool practiceCheckpointInitialized = false;
static void practiceRecordCapture(unsigned schema, const void* data, unsigned size);
static void practiceCheckpointInit() {
    if (practiceCheckpointInitialized) return;
    practice_checkpoint::g_traceText = &practiceTraceText;
    practice_checkpoint::Identity identity;
    identity.generation = []() -> uint64_t { return practiceSceneGeneration; };
    identity.activeGame = []() -> void* { return activeConstructedGame; };
    practice_checkpoint::bindIdentity(identity);
    practice_checkpoint::RuntimeCallbacks callbacks;
    callbacks.control = &practiceCheckpointApplyControl;
    callbacks.capture = &practiceCheckpointCaptureRuntime;
    callbacks.apply = &practiceCheckpointApplyRuntime;
    callbacks.hash = &practiceCheckpointRuntimeHash;
    callbacks.tick = &practiceTickApply;
    callbacks.afterReplay = &practiceCheckpointAfterReplay;
    callbacks.grant = &practiceGrantItemsNow;
    practice_checkpoint::bindRuntime(callbacks);
    practice_checkpoint::g_eventCapture = &practiceRecordCapture;
    wchar_t root[1024] = {};
    const DWORD length = GetEnvironmentVariableW(L"QQT_PRACTICE_CHECKPOINT_ROOT", root,
                                                 static_cast<DWORD>(sizeof(root) / sizeof(root[0])));
    if (length && length < sizeof(root) / sizeof(root[0])) practice_checkpoint::setSaveRoot(root);
    practiceCheckpointInitialized = true;
}
static unsigned practiceChannels[14] = {};
static void* currentGame();
// --- Local practice recording candidate (integrated) ----------------------
// 0x5c8bf8 blocks 0x5a2f4c in practice, so the send path never reaches the
// recorder. These wrappers append locally instead: encoder from layer+0x7cc
// (vtable+0x10, COM stdcall with the encoder this pushed last), then the
// native append 0x5c54f4 on layer+0x44e2c. No network sender is called and the
// practice byte is never written.
static QqtPracticeRecordCandidate::Recorder practiceRecorder;

// Complete-log state for the QBV writer, fed by the recorder's log hook.
static QqtPracticeQbv::Log practiceQbvLog;
static uint64_t practiceQbvGeneration = 0;
// The native writer produces one file per scene: after the first save the
// container state is 3 and a second 0x5a35fb in the same scene writes nothing
// (measured in this session). The envelope of the rewrite already produced for
// this scene generation is kept so a later save can still flush the complete
// log over that file instead of returning 0 and leaving later events unsaved.
// A new generation always invalidates it.
static QqtPracticeQbv::Envelope practiceQbvCachedEnvelope;
static bool practiceQbvHasCachedEnvelope = false;
static uint64_t practiceQbvCachedGeneration = 0;
static wchar_t practiceQbvCachedPath[512] = {};
static void practiceQbvForgetEnvelope() {
    practiceQbvHasCachedEnvelope = false;
    practiceQbvCachedGeneration = 0;
    practiceQbvCachedPath[0] = 0;
}
static void practiceQbvAppend(uint32_t tick, unsigned schema, const void* payload, uint16_t size,
                              uint32_t sequence) {
    if (practiceQbvLog.Append(tick, static_cast<uint16_t>(schema), sequence, payload, size, 0, 0)) {
        practiceChannels[5] = practiceQbvLog.Count();
        practiceChannels[6] = static_cast<unsigned>(practiceQbvLog.PayloadBytes());
    } else if (practiceQbvLog.Overflowed()) {
        practiceChannels[5] = practiceQbvLog.Count();
    }
}
static bool practiceRecordLayoutOk() {
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(base) != 0x400000) return false;
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE) return false;
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    using namespace QqtPracticeEventRecord;
    return image.at(AppendVa, AppendWindowBytes) && image.at(CopyPacketVa, CopyWindowBytes) &&
        MatchesAppendWindow(base, image.size, 0x400000) &&
        MatchesCopyWindow(base, image.size, 0x400000);
}
// Forward declaration: pseudoExplosion is defined before the wrapper block.
static QqtPracticeRecordCandidate::Result practiceRecordLocalEvent(unsigned schema, void* data,
                                                                  unsigned short size);
static unsigned __stdcall practiceRecordEncode(void* encoder, unsigned schema, void* out,
                                              uint32_t* outLength, const void* input, int flag) {
    using Call = unsigned(__stdcall*)(void*, unsigned, void*, uint32_t*, const void*, int);
    void* table = *reinterpret_cast<void**>(encoder);
    return reinterpret_cast<Call>(*reinterpret_cast<void**>(static_cast<unsigned char*>(table) + 0x10))(
        encoder, schema, out, outLength, input, flag);
}
static void practiceRecordAppend(void* container, void* packet, void*) {
    using Call = void(__thiscall*)(void*, void*);
    reinterpret_cast<Call>(0x5c54f4)(container, packet);
}
// practiceSceneGeneration is bumped by the construction factory and
// activeConstructedGame is the scene the factory built; both come from
// practice_scene.h. The recorder resets on every change, so no event from a
// previous scene can be recorded into the current one.
static QqtPracticeRecordCandidate::Result practiceRecordLocalEvent(unsigned schema, void* data,
                                                                  unsigned short size) {
    if (!supported || !practiceInstalled || !practiceAdventure || !inPractice())
        return QqtPracticeRecordCandidate::Result::NotAdventure;
    void* game = currentGame();
    if (!game || game != activeConstructedGame || field<int>(game, 8) != 1)
        return QqtPracticeRecordCandidate::Result::NotInGame;
    static const bool layoutVerified = practiceRecordLayoutOk();
    if (!practiceNativeRecordImage || !layoutVerified)
        return QqtPracticeRecordCandidate::Result::AppendFailed;
    if (practiceQbvGeneration != practiceSceneGeneration) {
        practiceQbvLog.Reset();
        practiceQbvGeneration = practiceSceneGeneration;
        practiceChannels[5] = 0;
        practiceChannels[6] = 0;
        practiceQbvForgetEnvelope();
    }
    practiceRecorder.Sync(practiceSceneGeneration, activeConstructedGame);
    return practiceRecorder.Record(clientLayer(), schema, data, size, &practiceRecordEncode,
                                   &practiceRecordAppend, nullptr, practiceSceneGeneration);
}
// Save binding: mirrors the audited 0x5a35fb preconditions (game object plus
// the begin-request flag), refuses empty recordings, and only reports that the
// native writer was invoked. The 39-byte save window is checked first so a
// different client build cannot be poked.
static bool practiceSaveWindowOk() {
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(base) != 0x400000) return false;
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE) return false;
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    return image.at(0x5a35fb, QqtPracticeNativeSave::SaveWindowBytes) &&
        QqtPracticeNativeSave::MatchesSaveWindow(base, image.size, 0x400000);
}
static PyObject* practiceNativeSaveSafe(PyObject*, PyObject*) {
    if (!practicePositionCanRecord()) return integer(0);
    if (!supported || !inPractice() || !practiceAdventure) return integer(0);
    void* layer = reinterpret_cast<void*>(0x806a78);
    if (!layer || !practiceSaveWindowOk()) return integer(0);
    void* game = field<void*>(layer, 0x7d4);
    if (!game || game != activeConstructedGame || field<int>(game, 8) != 1 ||
        !field<void*>(game, 0x4b34)) return integer(0);
    if (!field<unsigned char>(layer, 0x56eec)) return integer(0);
    // The native container holds at most 0x400 events; the complete log is the
    // source of truth for the file. An overflowed log is refused instead of
    // silently writing a truncated recording.
    if (!practiceQbvLog.Count() || practiceQbvLog.Overflowed()) return integer(0);
    ++practiceChannels[7];
    FILETIME since{};
    GetSystemTimeAsFileTime(&since);
    using Call = void(__thiscall*)(void*);
    // 0x5a35fb builds the path and calls the file writer 0x5c557d before it
    // returns, so the native file exists when the rewrite below reads it.
    reinterpret_cast<Call>(0x5a35fb)(layer);          // native envelope + file
    const unsigned uin = field<unsigned>(layer, 0x44e2c + 0x08);
    const bool reuse = practiceQbvHasCachedEnvelope &&
        practiceQbvCachedGeneration == practiceSceneGeneration && practiceQbvCachedPath[0];
    const QqtPracticeQbv::WriteOutcome outcome = QqtPracticeQbv::RewriteNativeSave(
        layer, uin, since, practiceQbvLog, reuse ? &practiceQbvCachedEnvelope : nullptr,
        reuse ? practiceQbvCachedPath : nullptr);
    practiceChannels[9] = static_cast<unsigned>(outcome.status);
    if (outcome.status != QqtPracticeQbv::WriteOk) return integer(0);
    practiceChannels[10] = outcome.entries;
    practiceChannels[11] = static_cast<unsigned>(outcome.compressedBytes);
    if (outcome.hasEnvelope) {
        practiceQbvCachedEnvelope = outcome.envelope;
        practiceQbvHasCachedEnvelope = true;
        practiceQbvCachedGeneration = practiceSceneGeneration;
        wcsncpy_s(practiceQbvCachedPath, sizeof(practiceQbvCachedPath) / sizeof(wchar_t),
                  outcome.path, _TRUNCATE);
    }
    ++practiceChannels[8];
    return integer(1);              // verified rewrite of the native file
}

static PyObject* practiceRecordChannels(PyObject*, PyObject*) {
    practiceChannels[5] = practiceQbvLog.Count();
    practiceChannels[6] = static_cast<unsigned>(practiceQbvLog.PayloadBytes());
    return buildValue("(iiiiiiiiiiiiii)", int(practiceChannels[0]), int(practiceChannels[1]),
                      int(practiceChannels[2]), int(practiceChannels[3]), int(practiceChannels[4]),
                      int(practiceChannels[5]), int(practiceChannels[6]), int(practiceChannels[7]),
                      int(practiceChannels[8]), int(practiceChannels[9]),
                      int(practiceChannels[10]), int(practiceChannels[11]),
                      int(practiceChannels[12]), int(practiceChannels[13]));
}


static PyObject* practiceRecordDiagnostics(PyObject*, PyObject*) {
 const auto& d = practiceRecorder.diag();
 return buildValue("(iiiiiiiiii)", int(d.accepted), int(d.refused), int(d.duplicates),
  int(d.encodeFailed), int(d.appendFailed), int(d.lastSchema), int(d.lastTick),
  int(d.lastResult), int(d.lastEncodedLength), practice_checkpoint::g_hooked ? 3 : 0);
}
static void practiceRecordCapture(unsigned schema, const void* data, unsigned size) {
    if (practice_checkpoint::phase() != practice_checkpoint::Phase::Idle) return;
    if (schema == 0xfa2) ++practiceChannels[0];
    if (schema == 0xfa3) ++practiceChannels[2];
    practiceRecordLocalEvent(schema, const_cast<void*>(data), static_cast<unsigned short>(size));
}
static bool practiceCheckpointSave(unsigned slot) {
    practiceBubbleCorrectionReset();
    practiceCheckpointInit();
    if (!qqt_practice_position_restore::recordingAllowed()) {
        practice_checkpoint::setResult(practice_checkpoint::Refusal::ReplayOrder,
            "position restore used; restore a complete checkpoint or start a new scene first");
        return false;
    }
    void* game = field<void*>(clientLayer(), 0x7d4);
    if (!practiceInstalled || !inPractice() || !practiceAdventure || !game) {
        practice_checkpoint::setResult(practice_checkpoint::Refusal::NotPractice,
                                       "checkpoint save requires a live practice adventure scene");
        return false;
    }
    if (practice_checkpoint::phase() != practice_checkpoint::Phase::Idle ||
        !practice_checkpoint::status().recording) {
        practice_checkpoint::setResult(practice_checkpoint::Refusal::ReplayOrder,
                                       "checkpoint save requires an idle, recording journal");
        return false;
    }
    practice_checkpoint::CaptureOptions options;
    options.rule = static_cast<uint16_t>(practiceNativeRule);
    options.level = static_cast<uint8_t>(std::max(1, std::min(40, practiceLevel)));
    options.role = static_cast<uint8_t>(practiceRole);
    options.adventure = 1;
    options.infinite = practiceInfinite ? 1 : 0;
    options.bubbles = practiceBubbles ? 1 : 0;
    options.unlockRegions = practiceUnlockRegions ? 1 : 0;
    options.oneCross = practiceOneCross ? 1 : 0;
    options.breakHard = practiceBreakHard ? 1 : 0;
    options.monsterFrozen = practiceMonsterFrozen ? 1 : 0;
    options.monsterNoSkills = practiceMonsterNoSkills ? 1 : 0;
    options.bubblePositionCorrection = practiceBubblePositionCorrection ? 1 : 0;
    options.grantItems = practiceGrantedScene ? 1 : 0;
    options.latencyMs = static_cast<uint16_t>(std::max(0, std::min(2000, practiceLatencyMs)));
    qqt_practice_checkpoint_v2::Package package;
    const uint32_t target = field<uint32_t>(game, 0x4b48);
    practice_checkpoint::Refusal code = practice_checkpoint::makePackage(options, target, package);
    if (code != practice_checkpoint::Refusal::Ok) {
        char text[192];
        std::snprintf(text, sizeof(text), "package refused %d map=%u lvl=%u rule=%u pid=%u gen=%u ticks=%u..%u hp=%u/%u",
                      static_cast<int>(code), package.mapId, package.level, package.rule,
                      package.playerId, static_cast<unsigned>(package.generation),
                      package.startTick, package.savedTick, package.playerHp, package.playerMaxHp);
        practice_checkpoint::setResult(code, text);
        return false;
    }
    code = practice_checkpoint::savePackage(slot, package);
    if (code != practice_checkpoint::Refusal::Ok) {
        practice_checkpoint::setResult(code, "checkpoint write failed");
        return false;
    }
    practice_checkpoint::setResult(practice_checkpoint::Refusal::Ok, "checkpoint saved");
    qqt_practice_restore_mode::noteSave(practiceRestoreModeState,qqt_practice_restore_mode::kFull);
    QqtPracticeMp4Mark();
    return true;
}
static bool practiceCheckpointRestore(unsigned slot) {
    practiceBubbleCorrectionReset();
    practiceCheckpointInit();
    if (!practiceInstalled || !inPractice() || !practiceAdventure) {
        practice_checkpoint::setResult(practice_checkpoint::Refusal::NotPractice,
                                       "checkpoint restore requires a live practice adventure scene");
        return false;
    }
    if (practice_checkpoint::phase() != practice_checkpoint::Phase::Idle &&
        practice_checkpoint::phase() != practice_checkpoint::Phase::Failed) {
        practice_checkpoint::setResult(practice_checkpoint::Refusal::ReplayOrder,
                                       "checkpoint restore is already running");
        return false;
    }
    // Gate: after switching between the complete-checkpoint and position
    // modes, a full restore must not read the other mode's save. Refuse until
    // an F5 in the current mode succeeded (or the run was restarted).
    if (!qqt_practice_restore_mode::restoreAllowed(practiceRestoreModeState)) {
        ++practiceRestoreModeState.refusals;
        practice_checkpoint::setResult(practice_checkpoint::Refusal::ReplayOrder,
                                       "mode changed: press F5 once in this mode or restart");
        return false;
    }
    qqt_practice_checkpoint_v2::Package package;
    practice_checkpoint::Refusal code = practice_checkpoint::loadPackage(slot, package);
    if (code != practice_checkpoint::Refusal::Ok) {
        practice_checkpoint::setResult(code, "checkpoint load failed");
        return false;
    }
    const PracticeReturnControls currentControls{true, practiceInfinite, practiceBubbles, practiceLatencyMs,
        practiceUnlockRegions, practiceOneCross, practiceBreakHard,
        practiceMonsterFrozen, practiceMonsterNoSkills, practiceBubblePositionCorrection};
    practiceAdventure = true;
    practiceLevel = package.practiceLevel;
    practiceRole = package.practiceRole;
    // practice_setup starts every scene with these options off. The v6
    // journal re-applies each user change at its original clock boundary.
    practiceInfinite = false;
    practiceBubbles = false;
    practiceLatencyMs = 0;
    practiceRecipe = qqt_practice::Recipe{};
    practiceUnlockRegions = practiceOneCross = practiceBreakHard = false;
    practiceMonsterFrozen = practiceMonsterNoSkills = false;
    practiceBubblePositionCorrection = false;
    practiceBubbleCorrectionReset();
    if (!practice_checkpoint::beginRestore(std::move(package))) {
        practiceInfinite = currentControls.infinite;
        practiceBubbles = currentControls.bubbles;
        practiceLatencyMs = currentControls.latency;
        practiceUnlockRegions = currentControls.unlockRegions;
        practiceOneCross = currentControls.oneCross;
        practiceBreakHard = currentControls.breakHard;
        practiceMonsterFrozen = currentControls.monsterFrozen;
        practiceMonsterNoSkills = currentControls.monsterNoSkills;
        practiceBubblePositionCorrection = currentControls.bubblePositionCorrection;
        practice_checkpoint::setResult(practice_checkpoint::Refusal::BadJournal, "checkpoint empty");
        return false;
    }
    practiceReturnControls = currentControls;
    practice_checkpoint::setResult(practice_checkpoint::Refusal::Ok, "checkpoint restore queued");
    return true;
}
static unsigned g_inputPollInstalled = 0;
static unsigned g_inputPollCalls = 0;
static unsigned g_inputPollFailures = 0;
static SHORT (WINAPI* practiceOriginalAsyncKey)(int) = nullptr;
static bool practiceMp4EditFocusNative();

static SHORT WINAPI practiceReplayAsyncKey(int key) {
#ifdef _MSC_VER
    const uintptr_t caller = reinterpret_cast<uintptr_t>(_ReturnAddress());
#else
    const uintptr_t caller = reinterpret_cast<uintptr_t>(__builtin_return_address(0));
#endif
    const auto phase = practice_checkpoint::phase();
    if (phase == practice_checkpoint::Phase::Replay || phase == practice_checkpoint::Phase::Verify) {
        // These are the two native Poll calls, after DIK->VK conversion.
        // In particular Space's >2 s repeat path must see recorded held state,
        // rather than the viewer's real keyboard. Every other caller forwards.
        if (caller == 0x5a504a)
            return (practiceLogicalInputMask & (1u << 4)) ? static_cast<SHORT>(0x8000u) : 0;
        if (caller == 0x5a4cd6)
            return (practice_checkpoint::g_supplyInputMask & (1u << 30)) ? static_cast<SHORT>(0x8000u) : 0;
    }
    if (supported && inPractice() && practiceAdventure && currentGame()) {
        // Practice records the acquired device sample. Global async state
        // from another foreground window must not add unrecorded commands.
        if (caller == 0x5a504a)
            return (practiceLogicalInputMask & (1u << 4)) ? static_cast<SHORT>(0x8000u) : 0;
        if (caller == 0x5a4cd6)
            return (practiceLogicalInputMask & (1u << 30)) ? static_cast<SHORT>(0x8000u) : 0;
    }
    return practiceOriginalAsyncKey ? practiceOriginalAsyncKey(key) : 0;
}

static bool practiceInputCodes(void* manager, uint8_t codes[32]) {
    auto* bytes = static_cast<unsigned char*>(manager);
    if (!bytes) return false;
    for (int i = 0; i < 32; ++i) {
        codes[i] = bytes[0x4f + i];
        if (i < 4 && (!codes[i] || codes[i] > 0xdd)) return false;
    }
    return true;
}

static void practiceInputApply(unsigned char* keys, const uint8_t codes[32], uint32_t mask) {
    std::memset(keys, 0, 256);
    for (int bit = 0; bit < 32; ++bit)
        if (codes[bit] && (mask & (1u << bit))) keys[codes[bit]] = 0x80;
}

static void practiceSpaceInputTrace(const char* line) { practiceTracef("%s", line); }

// UI-thread count of successful keyboard-state reads, including idle keys
// and zero-elapsed polls. Replayed input and failure recovery skip this count.
static uint64_t localOperationSuccessfulReads = 0;
#include "direction_input_native.h"

static int __stdcall practiceInputFillBuffer(void* manager) {
    auto* base = static_cast<unsigned char*>(manager);
    if (!base) return -1;
    auto* keys = base + practice_checkpoint::kOffInputKeyboard;
    uint8_t codes[32] = {};
    const bool codesOk = practiceInputCodes(manager, codes);
    const bool pseudoInput = pseudoClientActive();
    const bool correctionInput = practiceBubbleCorrectionAllowed();
    if (!correctionInput) practiceBubbleCorrectionReset();
    // Buffered device transitions serve pseudo latency or the explicit local
    // correction switch. The default-off path remains ordinary native input.
    if (!supported || !inPractice() || !practiceAdventure ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle || (!pseudoInput && !correctionInput))
        qqt_practice_space_input::keyboard.stop();
    ++g_inputPollCalls;
    if (practice_checkpoint::phase() != practice_checkpoint::Phase::Idle &&
        (practice_checkpoint::phase() != practice_checkpoint::Phase::Failed ||
         practice_checkpoint::g_watchOnly)) {
        // The outer client frame also calls Poll before practiceTick. During
        // checkpoint replay it must not inject live keys or consume a mask;
        // replayOneFrame performs the one native Poll per replayed frame.
        if (practice_checkpoint::g_supplyInputValid) {
            if (!codesOk) return -1;   // do not consume a mask with invalid key config
            practiceLogicalInputMask = pseudoSpaceInput(currentGame(), practice_checkpoint::g_supplyInputMask,
                                                       practice_checkpoint::g_supplySpacePresses);
            // Replay reproduces the recorded press pulse, including the one
            // synthetic retry that produced it. The action-5 release only
            // rearms; it does not create, repeat or key-up a bubble.
            if ((practiceLogicalInputMask & (1u << 4)) &&
                practice_checkpoint::g_supplySpacePresses > 0 &&
                practice_checkpoint::g_supplySpacePresses <= 64)
                practiceReplayBubbleRearm(manager);
            practiceInputApply(keys, practice_checkpoint::g_inputCodes,
                               practiceLogicalInputMask);
            practice_checkpoint::g_supplyInputValid = false;
            return 0;
        }
        std::memset(keys, 0, 256);
        return 0;
    }
    std::memset(keys, 0, 256);
    void* device = nullptr;
    std::memcpy(&device, base + 8, sizeof(device));
    int hr = -1;
    if (device) {
        auto* vtable = *reinterpret_cast<void***>(device);
        using GetState = int(__stdcall*)(void*, unsigned, void*);
        const GetState real = vtable ? reinterpret_cast<GetState>(vtable[0x24 / 4]) : nullptr;
        if (real) hr = real(device, 256, keys);
    }
    const bool immediateReadOk = hr >= 0;
    if (immediateReadOk) ++localOperationSuccessfulReads;
    // Same clock as DIDEVICEOBJECTDATA.dwTimeStamp; tells whether a buffered
    // transition is older than this snapshot or arrived after it.
    const uint32_t snapshotTick = GetTickCount();
    filterLiveGameDirections(manager, keys, immediateReadOk, snapshotTick);
    if (hr < 0) {
        ++g_inputPollFailures;
        if (!codesOk || !supported || !inPractice() || !practiceAdventure) {
            return hr;
        }
        // The original Poll reacquires after GetDeviceState fails, then
        // processes its zeroed buffer without retrying GetDeviceState. Make
        // that idle sample explicit in local practice even while unfocused,
        // so the native simulation and its journal have the same boundary.
        // Keep reacquiring or the device could never recover on focus gain.
        if (device) {
            auto* vtable = *reinterpret_cast<void***>(device);
            using Acquire = int(__stdcall*)(void*);
            const Acquire acquire = vtable ? reinterpret_cast<Acquire>(vtable[0x1c / 4]) : nullptr;
            if (acquire) (void)acquire(device);
        }
        std::memset(keys, 0, 256);
        hr = 0;
    }
    if (!codesOk || !supported || !inPractice() || !practiceAdventure) {
        return hr;
    }
    void* game = field<void*>(clientLayer(), 0x7d4);
    if (!game || field<int>(game, 8) != 1) {
        return hr;
    }
    uint32_t mask = 0;
    for (int bit = 0; bit < 32; ++bit)
        if (codes[bit] && (keys[codes[bit]] & 0x80)) mask |= 1u << bit;
    // F7/F8 name/display toggles and Escape are viewer preferences/UI actions,
    // not simulation inputs. Watching a file must not replay those commands.
    mask &= ~((1u << 22) | (1u << 23) | (1u << 31));
    if (practice_checkpoint::g_inputCodesRecorded &&
        std::memcmp(practice_checkpoint::g_inputCodes, codes, sizeof(codes))) {
        practice_checkpoint::g_invalid = true;
        practice_checkpoint::setResult(practice_checkpoint::Refusal::BadFlags,
                                      "control bindings changed during this scene");
        return hr;
    }
    std::memcpy(practice_checkpoint::g_inputCodes, codes, sizeof(codes));
    practice_checkpoint::g_inputCodesRecorded = true;

    const bool pseudo = pseudoInput;
    const bool snapshotDown = (mask & (1u << 4)) != 0;
    uint32_t spacePresses = qqt_practice_space_input::kLegacyEdge;
    if (device && (pseudo || correctionInput)) {
        auto& keyboard = qqt_practice_space_input::keyboard;
        keyboard.setTrace(&practiceSpaceInputTrace);
        if (immediateReadOk) {
            // `mask` already carries this frame's GetDeviceState Space/A bit,
            // which is the same sample the native poll consumes, so the
            // buffered stream only contributes explicit press counts. Letting
            // it move `held` would let an older release hide a newer press.
            const auto sample = keyboard.sample(device, codes[4], snapshotDown,
                                                pseudo ? pseudoDelayedSpace.held : practiceBubbleCorrectionState.held(),
                                                snapshotTick);
            spacePresses = sample.presses;
        } else {
            // A transient GetDeviceState failure must not tear the buffered
            // stream down (stop() would unacquire the device and clear every
            // queued transition). Keep both, and discard the next batch so a
            // press made while the key state was unreadable is never replayed
            // in a later cell.
            keyboard.invalidate();
        }
    } else qqt_practice_space_input::keyboard.stop();

    // A correction is a separate final press pulse, never a physical tap
    // for activation. Recheck context immediately before emitting it.
    bool correctionPulse = false;
    if (immediateReadOk && correctionInput && practiceBubbleCorrectionAllowed())
        correctionPulse = practiceBubbleCorrectionState.poll(
            qqt_practice_frame_timing::wallMs(), snapshotDown, spacePresses);
    else practiceBubbleCorrectionReset();
    uint32_t journalPresses = spacePresses;
    if (correctionPulse) {
        mask |= 1u << 4;
        if (pseudo) {
            // The explicit buffered count is zero in a due-only poll. A
            // legacy edge fallback carries no physical press at this point.
            if (journalPresses == qqt_practice_space_input::kLegacyEdge) journalPresses = 0;
            ++journalPresses;
        } else {
            practiceNativeBubbleRearm(manager);
            journalPresses = 1;
        }
    }
    practice_checkpoint::noteInputMask(field<uint32_t>(game, 0x4b48), mask, journalPresses);
    practiceLogicalInputMask = pseudoSpaceInput(game, mask, journalPresses);
    if (codes[4]) keys[codes[4]] = (practiceLogicalInputMask & (1u << 4)) ? 0x80 : 0;
    return hr;
}

// One increment per outer client frame (the checkpoint replay path calls the
// inner Poll directly and must not advance a rendered frame). The preview
// uses this serial instead of the game clock so a paused scene still draws.
static unsigned long long practicePendingPreviewFrame = 0;

static void __fastcall practiceOuterInputPoll(void* manager, void*) {
    ++practicePendingPreviewFrame;
    const auto phase = practice_checkpoint::phase();
    if (phase != practice_checkpoint::Phase::Idle &&
        (phase != practice_checkpoint::Phase::Failed || practice_checkpoint::g_watchOnly)) return;
    using Poll = void(__thiscall*)(void*);
    native<Poll>(practice_checkpoint::kFnInputPoll)(manager);
}

static bool installPracticeInputPoll() {
    if (g_inputPollInstalled) return true;
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(base) != 0x400000) return false;
    auto* call = reinterpret_cast<unsigned char*>(0x5a4c7c);
    const unsigned char expected[6] = {0x57, 0x55, 0x50, 0xff, 0x51, 0x24};
    if (std::memcmp(call, expected, sizeof(expected))) return false;
    const unsigned char keyUp[] = {0x56,0x8b,0x71,0x78,0x6a,0x01,0x58,0x3b,0xf0};
    const unsigned char removeAction[] = {0x8b,0x44,0x24,0x04,0x83,0xf8,0x05,0x7e,0x04};
    if (std::memcmp(base + (0x5a52d7 - 0x400000), keyUp, sizeof(keyUp)) ||
        std::memcmp(base + (0x5cafc2 - 0x400000), removeAction, sizeof(removeAction))) return false;
    auto* outer = reinterpret_cast<unsigned char*>(0x5a3df6);
    const unsigned char outerExpected[5] = {0xe8, 0x57, 0x0e, 0, 0};
    if (std::memcmp(outer, outerExpected, sizeof(outerExpected))) return false;
    auto* asyncSlot = reinterpret_cast<void**>(0x8624f0);
    const auto asyncExpected = GetProcAddress(GetModuleHandleW(L"user32.dll"), "GetAsyncKeyState");
    if (!asyncExpected || *asyncSlot != reinterpret_cast<void*>(asyncExpected)) return false;
    unsigned char bytes[6] = {0x56, 0xe8, 0, 0, 0, 0};
    const int32_t delta = static_cast<int32_t>(
        reinterpret_cast<uintptr_t>(&practiceInputFillBuffer) - (0x5a4c7c + 1 + 5));
    std::memcpy(bytes + 2, &delta, sizeof(delta));
    unsigned char outerBytes[5] = {0xe8, 0, 0, 0, 0};
    const int32_t outerDelta = static_cast<int32_t>(
        reinterpret_cast<uintptr_t>(&practiceOuterInputPoll) - (0x5a3df6 + 5));
    std::memcpy(outerBytes + 1, &outerDelta, sizeof(outerDelta));
    if (!practice_checkpoint::writeCode(call, bytes, sizeof(bytes))) return false;
    if (!practice_checkpoint::writeCode(outer, outerBytes, sizeof(outerBytes))) {
        practice_checkpoint::writeCode(call, expected, sizeof(expected));
        return false;
    }
    practiceOriginalAsyncKey = reinterpret_cast<SHORT (WINAPI*)(int)>(*asyncSlot);
    void* asyncHook = reinterpret_cast<void*>(&practiceReplayAsyncKey);
    if (!practice_checkpoint::writeCode(asyncSlot, &asyncHook, sizeof(asyncHook))) {
        practice_checkpoint::writeCode(call, expected, sizeof(expected));
        practice_checkpoint::writeCode(outer, outerExpected, sizeof(outerExpected));
        practiceOriginalAsyncKey = nullptr;
        return false;
    }
    g_inputPollInstalled = 1;
    return true;
}

static PyObject* practiceCheckpointInputStatusPy(PyObject*, PyObject*) {
    return buildValue("(iiiiii)", static_cast<int>(g_inputPollInstalled),
                      static_cast<int>(g_inputPollCalls), static_cast<int>(g_inputPollFailures),
                      practice_checkpoint::g_pendingInputValid ? 1 : 0,
                      static_cast<int>(practice_checkpoint::g_pendingInputMask),
                      static_cast<int>(practice_checkpoint::g_pendingInputTick));
}

static DWORD practiceCheckpointLastSave = 0;
static DWORD practiceCheckpointLastRestore = 0;
static void practiceCheckpointKeys(void* game, DWORD now) {
    if (!game || !inPractice() || !practiceAdventure) return;
    static unsigned previous = 0;
    const unsigned down = ((GetAsyncKeyState(VK_F5) & 0x8000) ? 1u : 0u) |
                          ((GetAsyncKeyState(VK_F9) & 0x8000) ? 2u : 0u);
    const unsigned pressed = down & ~previous;
    previous = down;
    if (!pressed) return;
    DWORD foregroundPid = 0;
    GetWindowThreadProcessId(GetForegroundWindow(), &foregroundPid);
    if (foregroundPid != GetCurrentProcessId()) return;
    // A real release followed by another F5 must overwrite the same slot even
    // within 600 ms. Press edges already suppress holding/repeat; the former
    // time throttle silently discarded deliberate second saves after F9.
    if (pressed & 1u) {
        practiceCheckpointLastSave = now;
        practiceTracef("checkpoint-key F5 wall=%u mode=%u\n", practiceCheckpointLastSave,
                       practicePositionMode ? 1u : 0u);
        // A pending correction or activation cannot cross save/restore.
        practiceBubbleCorrectionReset();
        if (practicePositionMode) practicePositionSaveNative();
        else practiceCheckpointSave(1);
    }
    if (pressed & 2u) {
        practiceCheckpointLastRestore = now;
        practiceTracef("checkpoint-key F9 wall=%u mode=%u\n", practiceCheckpointLastRestore,
                       practicePositionMode ? 1u : 0u);
        practiceBubbleCorrectionReset();
        if (practicePositionMode) practicePositionRestoreNative();
        else practiceCheckpointRestore(1);
    }
}
static void __fastcall practiceTick(void* game, void*, int elapsed) {
    practiceTraceVerbosef("tick enter game=%08x elapsed=%d\n", static_cast<unsigned>(reinterpret_cast<uintptr_t>(game)), elapsed);
    practiceCheckpointInit();
    // Digit MP4 hotkeys (1 start / 2 stop) are sampled before every phase
    // gate, so '2' still stops a recording during the full-restore curtain or
    // a Failed replay. They never run the F5/F9 branch below.
    practiceMp4Hotkeys(game, GetTickCount());
    // Training panel digits 3 (infinite health + bubbles) and 4 (restart) use
    // their own lease and press edges; F5/F9 and the 1/2 recorder keys keep
    // their existing branches untouched.
    practiceTrainingHotkeys(game, GetTickCount());
    practiceTraceVerbosef("tick init phase=%d\n", static_cast<int>(practice_checkpoint::phase()));
    // A practice session can be left while a restore is Failed (hash
    // mismatch). The live practice flag is already 0, so this is a real
    // session boundary: drop local replay/watch cursors and always run the
    // native tick for the ordinary scene. Otherwise the Failed gate below
    // would freeze the next match (clock 0, black screen).
    if (!inPractice()) {
        practice_checkpoint::leavePracticeSession();
        practiceTraceVerbosef("tick left-practice cleanup phase=%d\n",
                              static_cast<int>(practice_checkpoint::phase()));
        practiceTickApply(game, elapsed);
        return;
    }
    if (!practiceAdventure || !practice_checkpoint::ensureHooksForPractice()) {
        practiceTraceVerbosef("tick no-hooks adventure=%d\n", practiceAdventure ? 1 : 0);
        practiceTickApply(game, elapsed);
        return;
    }
    practiceTraceVerbosef("tick hooks ready tick=%u\n", game ? field<unsigned>(game, 0x4b48) : 0u);
    if (practice_checkpoint::phase() == practice_checkpoint::Phase::Failed) {
        // A failed replay must not freeze the rebuilt scene. The journal is
        // left untouched and saving stays refused until a new scene starts.
        // A playable practice scene still samples F9 so the user can retry
        // the restore; F5 remains refused by practiceCheckpointSave's Idle
        // phase check, and the retry runs the full rebuild/replay/hash path.
        if (!practice_checkpoint::g_watchOnly && practice_checkpoint::validGameForRecord(game)) {
            practiceTickApply(game, elapsed);
            practiceCheckpointKeys(game, GetTickCount());
        }
        return;
    }
    if (practice_checkpoint::phase() != practice_checkpoint::Phase::Idle) {
        practice_checkpoint::stepRestore();
        if (practice_checkpoint::phase() == practice_checkpoint::Phase::Failed &&
            practice_checkpoint::validGameForRecord(game)) practiceTickApply(game, elapsed);
        return;
    }
    // A scene can be constructed during the outer Poll. Its first active
    // tick then has no Poll for this new game (the previous Poll belonged to
    // the lobby). Establish one real native input sample for that first tick,
    // with exactly the same Poll-before-simulation order used by replay.
    if (practice_checkpoint::g_firstTick == 0xffffffffu &&
        practice_checkpoint::validGameForRecord(game) &&
        (!practice_checkpoint::g_pendingInputValid ||
         practice_checkpoint::g_pendingInputTick != field<uint32_t>(game, 0x4b48))) {
        using Poll = void(__thiscall*)(void*);
        native<Poll>(practice_checkpoint::kFnInputPoll)(
            reinterpret_cast<void*>(practice_checkpoint::kLayer + practice_checkpoint::kOffInputManager));
    }
    practiceTraceVerbosef("tick frame begin tick=%u\n", game ? field<unsigned>(game, 0x4b48) : 0u);
    practice_checkpoint::beginFrame(game, elapsed);
    practiceTraceVerbosef("tick apply begin\n");
    practiceTickApply(game, elapsed);
    practiceTraceVerbosef("tick apply end tick=%u\n", game ? field<unsigned>(game, 0x4b48) : 0u);
    practice_checkpoint::endFrame(game, elapsed);
    practiceTraceVerbosef("tick frame end\n");
    // F5 must snapshot a completed journal boundary. Poll can have just
    // queued or delivered a delayed Space request; saving before beginFrame
    // hashes that change without its input entry and cannot replay it.
    practiceCheckpointKeys(game, GetTickCount());
}
static void __fastcall practiceDeathOverlay(void* overlay, void*) {
    if (!inPractice()) { native<NoArgs>(0x6121ae)(overlay); return; }
    // Keep the native countdown/dimming, but omit the respawn-location arrow
    // (overlay+0x0c). This changes neither ordinary matches nor their controls.
    void* renderer = *reinterpret_cast<void**>(0x7fa3c0);
    using Bar = void (__thiscall*)(void*, int, int, int, int, unsigned);
    uintptr_t table = field<uintptr_t>(renderer, 0);
    native<Bar>(*reinterpret_cast<uintptr_t*>(table + 0x90))(
        renderer, 4, 4, 0x262, 0x21a, field<unsigned>(overlay, 0x20) << 24);
    void* countdown = field<void*>(overlay, 0x10);
    if (countdown) {
        table = field<uintptr_t>(countdown, 0);
        native<NoArgs>(*reinterpret_cast<uintptr_t*>(table + 0x18))(countdown);
    }
}
static bool replacePointer(uintptr_t address, uintptr_t expected, void* replacement) {
    if (*reinterpret_cast<uintptr_t*>(address) != expected) return false;
    return writeCode(reinterpret_cast<void*>(address), &replacement, sizeof(replacement));
}
#include "banana_slide.h"

static bool installFootballClock() {
    if (!supported) return false;
    const uintptr_t slot = 0x7a44fc + 0x24;
    const uintptr_t wrapper = reinterpret_cast<uintptr_t>(&practiceLimit);
    if (*reinterpret_cast<uintptr_t*>(slot) == wrapper) return true;
    return replacePointer(slot, 0x5f4d51, reinterpret_cast<void*>(&practiceLimit));
}
static bool installPracticeLimits() {
    for (const auto& entry : practiceRuleLimits) {
        const auto slot = entry.table + 0x24;
        if (*reinterpret_cast<uintptr_t*>(slot) == reinterpret_cast<uintptr_t>(&practiceLimit)) continue;
        if (!replacePointer(slot, entry.original, reinterpret_cast<void*>(&practiceLimit))) return false;
    }
    return true;
}

static bool replaceFunctionReferences(uintptr_t expected, void* replacement) {
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (!base) return false;
    auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    auto* section = IMAGE_FIRST_SECTION(nt);
    unsigned replaced = 0;
    for (unsigned index = 0; index < nt->FileHeader.NumberOfSections; ++index) {
        if (!(section[index].Characteristics & IMAGE_SCN_MEM_READ) ||
            (section[index].Characteristics & IMAGE_SCN_MEM_EXECUTE) ||
            section[index].VirtualAddress >= nt->OptionalHeader.SizeOfImage) continue;
        auto* start = base + section[index].VirtualAddress;
        const size_t size = std::min<size_t>(section[index].Misc.VirtualSize, nt->OptionalHeader.SizeOfImage - section[index].VirtualAddress);
        for (size_t offset = 0; offset + sizeof(uintptr_t) <= size; offset += sizeof(uintptr_t)) {
            auto* slot = reinterpret_cast<uintptr_t*>(start + offset);
            if (*slot == expected && writeCode(slot, &replacement, sizeof(replacement))) ++replaced;
        }
    }
    return replaced != 0;
}
static bool isCompetitiveBossDeath(void* receiver, int schema, short* body, void** gameOut) {
    if (schema != 0x0fa7 || !body || inPractice()) return false;
    void* game = field<void*>(receiver, 4);
    void* layer = clientLayer();
    if (!game || field<void*>(layer, 0x7d4) != game) return false;
    void* rule = field<void*>(game, 0x4ea4);
    if (!rule || (field<int>(rule, 8) != 1 && field<int>(rule, 8) != 2)) return false;
    const uint16_t objectID = static_cast<uint16_t>(body[0]);
    if (objectID < 30000 || objectID > 30200) return false;
    void* boss = native<void* (__thiscall*)(void*, uint16_t)>(0x5a287f)(
        static_cast<unsigned char*>(game) + 0x1310, objectID);
    if (!boss || field<uint16_t>(boss, 0x328) != objectID) return false;
    *gameOut = game;
    return true;
}
static bool isRoomPlayer(void* layer, void* player) {
    const unsigned count = std::min<unsigned>(field<unsigned char>(layer, 0x20), 8);
    const short playerID = field<short>(player, 0x328);
    for (unsigned index = 0; index < count; ++index)
        if (field<short>(layer, 0x21 + index * 0x49) == playerID) return true;
    return false;
}
// actor+0x404 is a transformed-avatar pointer, not a player/NPC discriminator.
// Use real player ids and world ownership, including the local practice actor
// before the live room-player table is populated.
static bool practicePseudoLateFlamePlayer(void* victim, void* game) {
    if (!victim || !game) return false;
    const unsigned short id = field<unsigned short>(victim, 0x328);
    if (id < 1 || id > 8) return false;
    if (field<void*>(victim, 0x3fc) != static_cast<unsigned char*>(game) + 0x1310)
        return false;
    void* layer = clientLayer();
    if (layer && isRoomPlayer(layer, victim)) return true;
    return victim == field<void*>(game, 0x4b34);
}
static bool keepSceneObjectDuringBossClear(unsigned itemID) {
    // The native scene rebuild deliberately keeps these special IDs.
    return itemID == 0x2c || itemID == 0x2e || itemID == 0x50 ||
           itemID == 0xc9 || itemID == 0xcb || itemID == 0xcc;
}
static void clearBossSceneItems(void* game) {
    void* manager = static_cast<unsigned char*>(game) + 0x2220;
    const int rows = field<int>(manager, 0x18);
    const int columns = field<int>(manager, 0x14);
    if (rows <= 0 || rows > 64 || columns <= 0 || columns > 64) return;
    using CellItems = void* (__thiscall*)(void*, short, short);
    using RemoveItem = void (__thiscall*)(void*, void*);
    auto getCell = native<CellItems>(0x5d9b59);
    auto removeItem = native<RemoveItem>(0x5d9a97);
    for (short row = 0; row < rows; ++row) {
        for (short col = 0; col < columns; ++col) {
            void* cell = getCell(manager, row, col);
            if (!cell) continue;
            auto** begin = field<void**>(cell, 4);
            auto** end = field<void**>(cell, 8);
            if (!begin || end < begin || end - begin > 512) continue;
            auto** at = begin;
            while (at != end) {
                void* item = *at;
                if (!item || field<unsigned char>(item, 0x18) != 1 ||
                    keepSceneObjectDuringBossClear(field<unsigned>(item, 0x0c)) ||
                    QqtGoldenPrinceNative::keepRewardDuringClear(game,field<unsigned>(item,0x0c)) ||
                    qqt_activity_pickups::keepDuringBossClear(field<uint32_t>(game,0x14),field<unsigned>(item,0x0c),row,col)) {
                    ++at;
                    continue;
                }
                const auto previousCount = end - begin;
                removeItem(manager, item);
                // Removal compacts this cell vector, so the next object now
                // occupies the current slot.
                cell = getCell(manager, row, col);
                if (!cell) break;
                begin = field<void**>(cell, 4);
                end = field<void**>(cell, 8);
                if (!begin || end < begin || end - begin >= previousCount) break;
                at = begin;
            }
        }
    }
}
static bool practiceStats(void* stats, bool selfOnly) {
    if (!inPractice() || !practiceAdventure) return false;
    void* game = field<void*>(clientLayer(), 0x7d4);
    if (!game) return false;
    if (selfOnly) {
        void* player = field<void*>(game, 0x4b34);
        return player && field<void*>(player, 0x400) == stats;
    }
    auto** begin = field<void**>(game, 0x264c);
    auto** end = field<void**>(game, 0x2650);
    if (!begin || end < begin || end - begin > 256) return false;
    for (auto** at = begin; at != end; ++at) {
        if (*at && field<void*>(*at, 0x400) == stats) return true;
    }
    return false;
}
static int readStat(void* stats, unsigned offset) {
    int value = field<int>(stats, offset);
    using Decode = void (__thiscall*)(void*, int, int*);
    native<Decode>(0x5bdbc4)(static_cast<unsigned char*>(stats) + offset, 0, &value);
    return value;
}

// Adventure practice can imitate the view of a stable-latency secondary
// client without delaying local input. Host-owned effects are buffered while
// NPC sprites are rendered from position history. A locally placed bubble is
// still visible immediately, but it is excluded from host chain calculations
// until its configured acknowledgement delay has elapsed.
static constexpr unsigned pseudoNPCCount = 96;
// At least 2000ms of delay plus the 48ms speed window at 16ms sampling.
static constexpr unsigned pseudoSampleCount = 256;
static constexpr unsigned pseudoMessageCount = 64;
using PseudoPosition = qqt_npc_prediction::Sample;
struct PseudoNPC {
    void* entity = nullptr;
    void* sprite = nullptr;
    unsigned short id = 0;
    unsigned short next = 0;
    unsigned short count = 0;
    uint32_t lastSample = 0;
    uint64_t seen = 0;
    qqt_npc_prediction::State prediction;
    PseudoPosition samples[pseudoSampleCount];
};
struct PseudoMessage {
    void* receiver = nullptr;
    void* game = nullptr;
    uintptr_t handler = 0;
    int schema = 0;
    unsigned size = 0;
    uint64_t due = 0;
    uint32_t sequence = 0;
    unsigned char data[0x489] = {};
};
struct PseudoBubbleAck {
    void* bubble = nullptr;
    uint32_t clientTime = 0;
    uint32_t hostTime = 0;
    bool hostAccepted = false;
    uint64_t seen = 0;
};
struct PseudoExplosionKey {
    unsigned short owner = 0;
    uint32_t clientTime = 0;
    unsigned char row = 0;
    unsigned char column = 0;
    uint64_t seen = 0;
};
struct PseudoBubbleUpload {
    void* container = nullptr;
    void* bubble = nullptr;
    void* game = nullptr;
    int row = 0;
    int column = 0;
    uint64_t due = 0;
};
struct EmptyBubbleLookup {
    uint32_t unused = 0;
    void** begin = nullptr;
    void** end = nullptr;
};
static PseudoNPC pseudoNPCs[pseudoNPCCount];
struct PseudoNPCCaptureState {
    void** begin = nullptr;
    void** end = nullptr;
    uint32_t tick = 0;
    bool ready = false;
};
static PseudoNPCCaptureState pseudoNPCCapture;
static PseudoMessage pseudoMessages[pseudoMessageCount];
static PseudoBubbleAck pseudoBubbleAcks[64];
static PseudoExplosionKey pseudoExplosionKeys[64];
static PseudoBubbleUpload pseudoBubbleUploadQueue[64];
static EmptyBubbleLookup emptyBubbleLookup;
static qqt_practice_peer::Session pseudoSession;
static void* pseudoGame = nullptr;
static bool pseudoHasState = false;
static bool pseudoDelivering = false;
static bool pseudoLocalBubbleCreating = false;
static void* pseudoLocalBubbleReceiver[2] = {};
static uint32_t pseudoSequence = 0;
static unsigned pseudoNPCSamples = 0;
static unsigned pseudoNPCDraws = 0;
static unsigned pseudoEventsQueued = 0;
static unsigned pseudoEventsDelivered = 0;
static unsigned pseudoBubbleUploads = 0;
static unsigned pseudoBubbleUploadsDelivered = 0;
static unsigned pseudoBubbleExclusions = 0;
static unsigned pseudoMonsterBubbleExclusions = 0;
static unsigned pseudoMonsterQueryDepth = 0;
static qqt_practice_target::History practiceTargetHistory;
static uint64_t practiceTargetHistoryGeneration = 0;
static void* practiceTargetHistoryGame = nullptr;
static unsigned pseudoTargetDelays = 0;
static unsigned pseudoTargetSamples = 0;

using EventHandler = void (__thiscall*)(void*, int, void*);
using BubbleFactory = void* (__thiscall*)(void*, unsigned, unsigned, unsigned);
using BubbleLookup = void* (__thiscall*)(void*, int, int);
using BubbleBlocked = unsigned char (__thiscall*)(void*, int, int);
using BubbleInsert = void (__thiscall*)(void*, void*, int, int);
static constexpr unsigned defaultBubbleAppearance = 0xf20c7fffU;
#include "../qqt-features/appearance_matrix.h"
#include "../qqt-features/nameplate_preference.h"
static bool hideReceivedPlayerBubble = false;
static bool hideReceivedBubbleForge = false;

static bool normalizePlayerBubbleAppearance(bool hide, unsigned& style,
                                            unsigned& effect, unsigned& color) {
    if (!hide || !bubbleAppearanceInstalled) return false;
    style = defaultBubbleAppearance;
    effect = 0;
    color = 0;
    return true;
}

static void restoreBubbleMetadata(void* bubble, bool hidden, unsigned style,
                                  unsigned effect, unsigned color) {
    if (!bubble || !hidden) return;
    // The constructor has already loaded the default render resources. Keep
    // original identity metadata for packet emission and explosion matching.
    field<unsigned>(bubble, 4) = style;
    field<unsigned>(bubble, 8) = effect;
    field<unsigned>(bubble, 0x0c) = color;
}

static void extendPracticeBubbleFuse(void* bubble) {
    if (!bubble || !supported || !practiceLatencyInstalled || !practiceAdventure ||
        !inPractice() || practiceLatencyMs <= 0) return;
    // Retail 5DF50C initializes +30 to 3000; 5DF53B subtracts elapsed ms.
    // Apply once at successful player-bubble construction, before insertion.
    // Keep the existing simulated host-event transit delay separate. Replay
    // constructs through these same factories and needs the same fuse even
    // while its event/input re-delay is suppressed by pseudoClientActive().
    const int extra = std::min(practiceLatencyMs / 2, 100);
    int& remaining = field<int>(bubble, 0x30);
    if (remaining > 0 && remaining <= 0x7fffffff - extra)
        remaining += extra;
}

static void* __fastcall createLocalPlayerBubble(void* factory, void*, unsigned style,
                                                unsigned effect, unsigned color) {
    // Native 610D0E tests the factory result and safely aborts on nullptr.
    if(QqtPetrificationNative::Current(clientLayer(),QqtPetrificationNative::scene)) {
        void* actor=field<void*>(QqtPetrificationNative::scene,0x4b38);
        if(actor&&QqtPetrificationNative::Frozen(field<void*>(actor,0x31c)))return nullptr;
    }
    // 0x610D07 is the ordinary local Space-key placement path. Mode-created
    // football, mechanical and NPC-skill bubbles use separate constructors.
    const unsigned originalStyle = style, originalEffect = effect, originalColor = color;
    const bool hidden = appearanceMatrixEnabled || normalizePlayerBubbleAppearance(
        qqt_appearance::hidesPlayer(appearance, true), style, effect, color);
    if (appearanceMatrixEnabled) {
        style=appearanceVisible(true,false,13)?originalStyle:defaultBubbleAppearance;
        effect=appearanceVisible(true,true,13)?originalEffect:0;
        color=appearanceVisible(true,true,13)?originalColor:0;
    }
    void* bubble = native<BubbleFactory>(0x5cc58f)(factory, style, effect, color);
    extendPracticeBubbleFuse(bubble);
    restoreBubbleMetadata(bubble, hidden, originalStyle, originalEffect, originalColor);
    return bubble;
}

static void* __fastcall createRemotePlayerBubble(void* factory, void*, unsigned style,
                                                 unsigned effect, unsigned color) {
    const unsigned originalStyle = style, originalEffect = effect, originalColor = color;
    const bool hidden = appearanceMatrixEnabled || normalizePlayerBubbleAppearance(hideReceivedPlayerBubble, style, effect, color);
    if (appearanceMatrixEnabled) {
        style=hideReceivedPlayerBubble?defaultBubbleAppearance:originalStyle;
        effect=hideReceivedBubbleForge?0:originalEffect; color=hideReceivedBubbleForge?0:originalColor;
    }
    void* bubble = native<BubbleFactory>(0x5cc58f)(factory, style, effect, color);
    extendPracticeBubbleFuse(bubble);
    restoreBubbleMetadata(bubble, hidden, originalStyle, originalEffect, originalColor);
    return bubble;
}

static bool shouldHideReceivedPlayerBubble(void* receiver, int schema, void* data) {
    if ((!appearanceMatrixEnabled && appearance != 2 && appearance != 3) || schema != 0x0fa3 || !receiver || !data) return false;
    void* game = field<void*>(receiver, 4);
    if (!game) return false;
    const uint16_t playerID = field<uint16_t>(data, 0);
    void* player = native<void* (__thiscall*)(void*, uint16_t)>(0x5a287f)(
        static_cast<unsigned char*>(game) + 0x1310, playerID);
    if (!player || !isRoomPlayer(clientLayer(), player)) return false;
    void* local = field<void*>(game, 0x4b34);
    // A missing local actor during scene setup cannot identify "other" players.
    if (appearance == 3 && !local) return false;
    if (!appearanceMatrixEnabled && !qqt_appearance::hidesPlayer(appearance, player == local)) return false;
    if (appearanceMatrixEnabled && !local) return false;

    // Sculpture rule 6 can route its built-in style 9 through the otherwise
    // ordinary player-bubble receiver. It is a mode object, not equipment.
    void* rule = field<void*>(game, 0x4ea4);
    if (rule && field<int>(rule,8)==6 && field<uint32_t>(data,6)==9) return false;
    if (appearanceMatrixEnabled) {hideReceivedBubbleForge=!appearanceVisible(player==local,true,13);return !appearanceVisible(player==local,false,13);}
    return true;
}

static void practiceCheckpointRecordLocalAction(unsigned schema, void* data, unsigned size) {
    void* game = field<void*>(clientLayer(), 0x7d4);
    qqt_practice_checkpoint_native::recordLocalAction(game, schema, data, size);
}
static void __fastcall receivePlayerBubble(void* receiver, void*, int schema, void* data) {
    if (schema == 0x0fa3 && data) practiceCheckpointRecordLocalAction(0x0fa3, data, 15);
    if(receiver&&QqtPetrificationNative::BlockBubble(field<void*>(receiver,4),data))return;
    const bool previous = hideReceivedPlayerBubble;
    const bool previousForge=hideReceivedBubbleForge;hideReceivedBubbleForge=false;
    hideReceivedPlayerBubble = shouldHideReceivedPlayerBubble(receiver, schema, data);
    native<EventHandler>(0x6084bf)(receiver, schema, data);
    qqt_bubble_fallback::received(receiver, schema, data, practiceLatencyInstalled && !inPractice(), GetTickCount());
    hideReceivedPlayerBubble = previous;hideReceivedBubbleForge=previousForge;
}

static void acknowledgePseudoBubble(void* data, unsigned size) {
    if (!data || size < 6) return;
    uint32_t clientTime = 0;
    memcpy(&clientTime, static_cast<unsigned char*>(data) + 2, sizeof(clientTime));
    for (auto& entry : pseudoBubbleAcks) {
        if (entry.bubble && entry.clientTime == clientTime) {
            entry.hostAccepted = true;
            entry.seen = pseudoSimulationNow();
        }
    }
}

static void* currentGame() {
    return field<void*>(clientLayer(), 0x7d4);
}

// ABI evidence in the exact dd27 Client image:
// 5A293F calls 5A3DD9 with ECX=literal layer, one elapsed stack argument;
// 5A3DD9 polls the native input device and calls game vtable+4, then ret 4.
// SceneTick 5B8009 is called only at 5C8BAD/5C8BF0, thiscall(scene,dt), ret 4.
// Player vtable+30 at 7A1E90 holds 5B9F1C, thiscall(actor,dt), ret 4.
// All added calls remain on the existing UI thread. No keyboard worker,
// global input injection, cloned scene, or extra rendering pass is used.
static bool localOperationInstalled = false, localOperationEnabled = false;
static unsigned localOperationMode = 0;
static bool clientPath(wchar_t* path, const wchar_t* relative);
static qqt_local_operation_rate::Deadline localOperationDeadline;
static qqt_local_operation_rate::LayerClock localOperationLayerClock;
static qqt_local_operation_rate::WorldClock localOperationWorldClock;
struct LocalOperationCounters {
    uint64_t layer = 0, extra = 0, local = 0, world = 0, worldMs = 0;
    uint64_t zero = 0, fallback = 0, localMs = 0;
};
static LocalOperationCounters localOperationCounters;
static qqt_local_operation_diagnostics::Recorder localOperationTiming;
static qqt_local_operation_rate::RateWindow localOperationHUDRate;
// Actual keyboard-state acquisitions per wall second, shown as the only value on
// the HUD. Kept separate from localOperationHUDRate, which still feeds
// local_operation_measured_hz with completed local-player updates.
static qqt_local_operation_rate::RateWindow localOperationHUDReadRate;
// Lobby/room/out-of-game display only. Never read as a measurement.
[[maybe_unused]] static qqt_local_operation_rate::CosmeticRate localOperationHUDCosmetic;
// Wall time of the previous HUD read. A long gap means the HUD stopped being
// presented, so the next sample rebuilds its window instead of averaging the
// whole absence.
static uint32_t localOperationHUDReadWall = 0;
static uint64_t localOperationHUDCompleted = 0, localOperationHUDCalls = 0;
static bool localOperationHUDInstalled = false;
static unsigned localOperationHUDValue = 0;
static char localOperationHUDText[32] = "FPS:0";
static void* localOperationFullGame = nullptr;
static void* localOperationFullActor = nullptr;
static int localOperationLocalElapsed = 0;
static void* localOperationLightBudgetGame = nullptr;
static uint64_t localOperationLightBudgetGeneration = 0;
static bool practiceMp4EditFocusNative();

static bool localOperationScope(void* game) {
    if (!localOperationEnabled || !game || !localOperationSceneGeneration ||
        game != localOperationConstructedGame || currentGame() != game) return false;
    void* rule = field<void*>(game, 0x4ea4);
    if (!rule || field<int>(rule, 8) != 12) return false;
    const int state = field<int>(game, 8);
    if (state != 1 && state != 2) return false;
    void* actor = field<void*>(game, 0x4b34);
    return actor && (qqt_local_operation_actors::player(field<uintptr_t>(actor, 0)) &&
        field<void*>(actor, 0x3fc) == static_cast<unsigned char*>(game) + 0x1310);
}
// 0x615E6D is a whole-scene contact-damage listener, not a per-actor
// operation. Its non-null argument enables the pass; it then copies both
// scene actor vectors and compares every eligible victim/attacker cell.
// Native 5F43B1 invokes this same listener for each actor context, including
// the high-rate own-player context. Limit this pass alone to the existing
// NPC world phase; input, movement, pickups and explosion events keep their
// own native paths. The original function retains the spawn-immunity hook
// at 615EEB and every normal HP/authority/invulnerability check.
static qqt_world_damage_cadence::Gate worldDamageGate;
static bool worldDamageInstalled = false;
static void* worldDamageFrameGame = nullptr;
static uint64_t worldDamageFrameGeneration = 0;
static DWORD worldDamageFrameThread = 0;
struct WorldDamageCounters {
    uint64_t calls = 0, scans = 0, skipped = 0, passthrough = 0;
};
static WorldDamageCounters worldDamageCounters;
static unsigned activeFrameCap();
static bool beginWorldDamageFrame(void* game, int elapsed) {
    if (!worldDamageInstalled || worldDamageFrameGame || !game ||
        !localOperationSceneGeneration || game != localOperationConstructedGame ||
        currentGame() != game) return false;
    void* rule = field<void*>(game, 0x4ea4);
    const int state = field<int>(game, 8);
    if (!rule || field<int>(rule, 8) != 12 || (state != 1 && state != 2)) return false;
    const uint32_t before = field<uint32_t>(game, 0x4b48);
    const auto plan = qqt_npc_tick_rate::planForActiveCadence(before, elapsed, activeFrameCap());
    // Capture dt before a scheduler callback temporarily substitutes its
    // accumulated NPC dt. Every actor context in this frame sees one phase.
    worldDamageGate.begin(reinterpret_cast<uintptr_t>(game), localOperationSceneGeneration,
        before, elapsed, plan.count != 0, practice_checkpoint::legacyDamageCadence());
    worldDamageFrameGame = game;
    worldDamageFrameGeneration = localOperationSceneGeneration;
    worldDamageFrameThread = GetCurrentThreadId();
    return true;
}
static void endWorldDamageFrame(bool owner) {
    if (!owner) return;
    worldDamageFrameGame = nullptr;
    worldDamageFrameGeneration = 0;
    worldDamageFrameThread = 0;
}
static void __fastcall worldContactDamage(void* listener, void*, void* actor) {
    using Scan = void (__thiscall*)(void*, void*);
    ++worldDamageCounters.calls;
    void* game = listener ? field<void*>(listener, 4) : nullptr;
    if (!actor || !game || game != worldDamageFrameGame || currentGame() != game ||
        localOperationConstructedGame != game ||
        worldDamageFrameGeneration != localOperationSceneGeneration ||
        worldDamageFrameThread != GetCurrentThreadId()) {
        ++worldDamageCounters.passthrough;
        native<Scan>(0x615e6d)(listener, actor);
        return;
    }
    if (!worldDamageGate.allow(0)) { ++worldDamageCounters.skipped; return; }
    ++worldDamageCounters.scans;
    native<Scan>(0x615e6d)(listener, actor);
}
static bool installWorldDamageCadence() {
    if (worldDamageInstalled) return true;
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (!supported || reinterpret_cast<uintptr_t>(base) != 0x400000) return false;
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC)
        return false;
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    qqt_practice_latency::Transaction tx(image);
    if (!tx.pointer(0x7a4d60, 0x615e6d, reinterpret_cast<uintptr_t>(&worldContactDamage)) || !tx.commit())
        return false;
    worldDamageInstalled = true;
    return true;
}
static bool localOperationLiveClock();
static bool localOperationTimingScope(void* game, uint64_t generation) {
    return GetCurrentThreadId() == qqt_practice_frame_timing::state.uiThread &&
        currentGame() == game && generation == localOperationSceneGeneration &&
        localOperationScope(game) && localOperationLiveClock() &&
        practice_checkpoint::phase() == practice_checkpoint::Phase::Idle &&
        !practice_checkpoint::g_watchOnly;
}
static void localOperationTimingCompleted(qqt_local_operation_diagnostics::Channel channel,
                                          void* game, uint64_t generation) {
    if (!localOperationTiming.activeFor(reinterpret_cast<uintptr_t>(game), generation)) return;
    if (!localOperationTimingScope(game, generation)) { localOperationTiming.stop(); return; }
    LARGE_INTEGER counter{};
    const int64_t now = QueryPerformanceCounter(&counter) ? counter.QuadPart : -1;
    localOperationTiming.observeCompletion(channel, reinterpret_cast<uintptr_t>(game), generation, now);
}

static bool localOperationWorldDue(void* game, int elapsed) {
    if (!localOperationScope(game) || elapsed < 0 || elapsed > 150) return true;
    const uint32_t before = field<uint32_t>(game, 0x4b48);
    const uint64_t after = static_cast<uint64_t>(before) + static_cast<unsigned>(elapsed);
    return after > 0xffffffffull || qqt_local_operation_rate::worldOrdinal(before) !=
        qqt_local_operation_rate::worldOrdinal(static_cast<uint32_t>(after));
}

static void localOperationPlayerTickWithNative(void* actor, int elapsed, uintptr_t original) {
    if (localOperationFullGame && actor == localOperationFullActor) {
        elapsed = localOperationLocalElapsed;
        void* game = localOperationFullGame;
        const uint64_t generation = localOperationSceneGeneration;
        const int savedElapsed = field<int>(game, 4);
        field<int>(game, 4) = elapsed;
        ++localOperationCounters.local;
        if (elapsed > 0) localOperationCounters.localMs += static_cast<unsigned>(elapsed);
        native<OneArg>(original)(actor, elapsed);
        if (elapsed > 0) ++localOperationHUDCompleted;
        localOperationTimingCompleted(qqt_local_operation_diagnostics::Channel::Player, game, generation);
        if (currentGame() == game && localOperationConstructedGame == game && localOperationSceneGeneration == generation)
            field<int>(game, 4) = savedElapsed;
        return;
    }
    void* game = currentGame();
    const uint64_t generation = localOperationSceneGeneration;
    const bool ownActor = actor && game && actor == field<void*>(game, 0x4b34);
    if (localOperationEnabled && ownActor) {
        ++localOperationCounters.local;
        if (elapsed > 0) localOperationCounters.localMs += static_cast<unsigned>(elapsed);
    }
    native<OneArg>(original)(actor, elapsed);
    if (ownActor && elapsed > 0) ++localOperationHUDCompleted;
    if (localOperationEnabled && ownActor)
        localOperationTimingCompleted(qqt_local_operation_diagnostics::Channel::Player, game, generation);
}

static void __fastcall localOperationPlayerTick(void* actor, void*, int elapsed) {
    localOperationPlayerTickWithNative(actor, elapsed, qqt_local_operation_actors::kAdventure.tick);
}
static void __fastcall localOperationCompetitivePlayerTick(void* actor, void*, int elapsed) {
    localOperationPlayerTickWithNative(actor, elapsed, qqt_local_operation_actors::kCompetitive.tick);
}

static void __fastcall localOperationSceneTick(void* scene, void*, int elapsed) {
    void* game = currentGame();
    if (!localOperationScope(game) || scene != static_cast<unsigned char*>(game) + 0x1310) {
        native<OneArg>(0x5b8009)(scene, elapsed);
        return;
    }
    const uint64_t generation = localOperationSceneGeneration;
    const auto step = localOperationWorldClock.step(reinterpret_cast<uintptr_t>(game), generation,
        field<uint32_t>(game, 0x4b48), elapsed);
    void* actor = field<void*>(game, 0x4b34);
    if (!step.full) {
        // Scene time remains continuous even between 64 Hz world updates.
        field<uint32_t>(game, 0x4b48) = step.after;
        if (actor) localOperationPlayerTickWithNative(actor, elapsed,
            qqt_local_operation_actors::tickFor(field<uintptr_t>(actor, 0)));
        return;
    }
    ++localOperationCounters.world;
    localOperationCounters.worldMs += step.elapsed;
    if (step.fallback) {
        ++localOperationCounters.fallback;
        native<OneArg>(0x5b8009)(scene, elapsed);
        localOperationTimingCompleted(qqt_local_operation_diagnostics::Channel::World, game, generation);
        return;
    }
    const int savedElapsed = field<int>(game, 4);
    field<int>(game, 4) = static_cast<int>(step.elapsed);
    // The native first instruction adds dt before invoking any actor or
    // world callback. All callbacks therefore observe the current clock,
    // never the brief adjustment made here to account for accumulated dt.
    field<uint32_t>(game, 0x4b48) = step.after - step.elapsed;
    localOperationFullGame = game;
    localOperationFullActor = actor;
    localOperationLocalElapsed = elapsed;
    native<OneArg>(0x5b8009)(scene, static_cast<int>(step.elapsed));
    localOperationFullGame = nullptr;
    localOperationFullActor = nullptr;
    localOperationTimingCompleted(qqt_local_operation_diagnostics::Channel::World, game, generation);
    if (currentGame() == game && localOperationConstructedGame == game && localOperationSceneGeneration == generation)
        field<int>(game, 4) = savedElapsed;
}

static bool localOperationLiveClock() {
    return qqt_practice_frame_timing::state.enabled &&
        *reinterpret_cast<qqt_practice_frame_timing::Tick*>(qqt_practice_frame_timing::kTickSlot) ==
            &qqt_practice_frame_timing::clientTick;
}

static void __fastcall localOperationLayerTick(void* layer, void*, int elapsed) {
    void* game = currentGame();
    if (layer != clientLayer() || !localOperationScope(game) || !localOperationLiveClock() ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle || practice_checkpoint::g_watchOnly) {
        localOperationTiming.stop();
        localOperationDeadline.reset();
        localOperationLayerClock.reset();
        native<OneArg>(0x5a3dd9)(layer, elapsed);
        return;
    }
    LARGE_INTEGER counter{};
    if (!QueryPerformanceCounter(&counter)) {
        native<OneArg>(0x5a3dd9)(layer, elapsed);
        return;
    }
    if (!localOperationDeadline.due(counter.QuadPart)) return;
    localOperationDeadline.consumed(counter.QuadPart);
    const DWORD now = qqt_practice_frame_timing::clientTick();
    const int dt = localOperationLayerClock.consume(reinterpret_cast<uintptr_t>(game),
        localOperationSceneGeneration, now, elapsed);
    ++localOperationCounters.layer;
    if (!dt) ++localOperationCounters.zero;
    qqt_local_operation_diagnostics::Stamp timingStamp{};
    const uint64_t generation = localOperationSceneGeneration;
    const bool classify = qqt_practice_frame_timing::state.operationLightThrough &&
                          qqt_practice_frame_timing::state.operationPumping;
    const uint64_t worldBefore = classify ? localOperationCounters.world : 0;
    const uint64_t localBefore = classify ? localOperationCounters.local : 0;
    if (localOperationTiming.activeFor(reinterpret_cast<uintptr_t>(game), generation)) {
        LARGE_INTEGER began{};
        timingStamp = localOperationTiming.beginLayer(reinterpret_cast<uintptr_t>(game), generation,
            QueryPerformanceCounter(&began) ? began.QuadPart : -1);
    }
    native<OneArg>(0x5a3dd9)(layer, dt);
    if (classify && localOperationCounters.world == worldBefore &&
        localOperationCounters.local == localBefore + 1 && currentGame() == game &&
        localOperationConstructedGame == game && localOperationSceneGeneration == generation &&
        localOperationLiveClock()) {
        qqt_practice_frame_timing::state.operationCompletedLight = true;
        localOperationLightBudgetGame = game;
        localOperationLightBudgetGeneration = generation;
    }
    if (timingStamp.session) {
        if (!localOperationTimingScope(game, generation)) { localOperationTiming.stop(); return; }
        LARGE_INTEGER ended{};
        localOperationTiming.endLayer(timingStamp, reinterpret_cast<uintptr_t>(game), generation,
            QueryPerformanceCounter(&ended) ? ended.QuadPart : -1);
    }
}

static bool localOperationMayPump() {
    void* game = currentGame();
    if (!localOperationScope(game) || !localOperationLiveClock() ||
        GetCurrentThreadId() != qqt_practice_frame_timing::state.uiThread ||
        field<int>(clientLayer(), 0x56ee4) != 2 || field<int>(clientLayer(), 0x56ee0) != 1 ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle || practice_checkpoint::g_watchOnly ||
        practiceMp4EditFocusNative()) return false;
    void* actor = field<void*>(game, 0x4b34);
    if (!actor || field<void*>(actor, 0x400) == nullptr) return false;
    DWORD foregroundPid = 0;
    GetWindowThreadProcessId(GetForegroundWindow(), &foregroundPid);
    return foregroundPid == GetCurrentProcessId();
}

static int64_t localOperationNext(int64_t now) {
    // A future deadline authorizes only waiting. The due query and actual
    // pump still recheck every scene/replay/thread/edit/foreground guard.
    if (!localOperationEnabled) return 0;
    if (localOperationDeadline.next > now) return localOperationDeadline.next;
    if (!localOperationMayPump()) { localOperationDeadline.reset(); return 0; }
    return localOperationDeadline.next ? localOperationDeadline.next : now;
}

[[maybe_unused]] static bool localOperationLightThrough(int64_t deadline) {
    const auto& clock = qqt_practice_frame_timing::state;
    void* game = currentGame();
    if (!localOperationScope(game) || !localOperationLiveClock() ||
        GetCurrentThreadId() != clock.uiThread || clock.frequency <= 0 || deadline < clock.origin ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle || practice_checkpoint::g_watchOnly ||
        game != localOperationLightBudgetGame || localOperationSceneGeneration != localOperationLightBudgetGeneration)
        return false;
    void* actor = field<void*>(game, 0x4b34);
    if (!actor || !field<void*>(actor, 0x400)) return false;
    const uint32_t through = clock.originMs + static_cast<uint32_t>(
        qqt_practice_frame_timing::counterMs(static_cast<uint64_t>(deadline - clock.origin)));
    return qqt_local_operation_rate::remainsLocalThrough(localOperationLayerClock, localOperationWorldClock,
        reinterpret_cast<uintptr_t>(game), localOperationSceneGeneration,
        field<uint32_t>(game, 0x4b48), through);
}

static void localOperationPump() {
    if (!localOperationEnabled || !localOperationMayPump()) return;
    // A draw/native callback may already have consumed this millisecond after
    // Next was queried. Keep the original render-driven callback intact and
    // coalesce only redundant extra operation work.
    ++localOperationCounters.extra;
    localOperationLayerTick(clientLayer(), nullptr, localOperationLayerClock.bound ? 150 : 0);
}

// Keep the original FPS renderer: its font, white color, size 12 and native
// position (600,0) in the 800x600 logical canvas. The visibility reads are
// forced on so the native counter is visible by default; the two sprintf
// callsites are forwarded with the native format, then replaced by the single
// value this build reports.
// Exact current-client ABI (Client.exe 99b43e54): 412738 -> 432BF0 is
// thiscall(app), ret 0; each sprintf call FF15[86219C] receives
// (char* buffer, const char* format, const char* value), followed by caller
// add esp,12. The format at 0x797EB4 is "%s"; value comes from 0x409C28 and
// already contains the complete native "FPS:<count>" string.
static int __fastcall localOperationHUDVisible(void*, void*) { return 1; }
static int __cdecl localOperationHUDFormat(char* output, const char* format, const char* value) {
    void* game = currentGame();
    const int state = game ? field<int>(game, 8) : 0;
    const bool inMatch = state == 1 || state == 2;
    const bool replaying = practice_checkpoint::phase() != practice_checkpoint::Phase::Idle ||
        practice_checkpoint::g_watchOnly;
    const bool boundScene = inMatch && game == localOperationConstructedGame && localOperationSceneGeneration;
    void* actor = boundScene ? field<void*>(game, 0x4b34) : nullptr;
    const uintptr_t actorTable = actor ? field<uintptr_t>(actor, 0) : 0;
    const bool active = actorTable == qqt_local_operation_actors::kAdventure.table && !replaying;
    const uint32_t now = qqt_practice_frame_timing::wallMs();
    localOperationHUDRate.observe(active ? reinterpret_cast<uintptr_t>(game) : 0,
        active ? localOperationSceneGeneration : 0, now, localOperationHUDCompleted);
    ++localOperationHUDCalls;
    if (!output || !format || !value) return 0;
    const int count = std::snprintf(output, 32, format, value);
    if (count <= 0) return count;
    std::snprintf(localOperationHUDText, sizeof(localOperationHUDText), "%s", output);
    const char* number = std::strrchr(output, ':');
    localOperationHUDValue = static_cast<unsigned>(std::strtoul(number ? number + 1 : output, nullptr, 10));
    // Everything above still fills the diagnostic buffer exactly as before.
    // The visible HUD gets one value only: a measured keyboard acquisition
    // rate in a live local game, otherwise the effective presentation cap.
    if (!localOperationScope(game) && !replaying) {
        // Lobby, room, login or a finished scene: no measurement window may
        // survive, and the switch value is display-only, never a measurement.
        localOperationHUDReadRate = {};
        const unsigned cap = std::min(qqt_practice_frame_timing::state.fps, 128u);
        return std::snprintf(output, 32, "%u Hz", cap);
    }
    DWORD foregroundPid = 0;
    GetWindowThreadProcessId(GetForegroundWindow(), &foregroundPid);
    if (replaying || !qqt_local_operation_actors::player(actorTable) ||
        field<void*>(actor, 0x3fc) != static_cast<unsigned char*>(game) + 0x1310 ||
        foregroundPid != GetCurrentProcessId() || !g_inputPollInstalled) {
        localOperationHUDReadRate = {};
        return std::snprintf(output, 32, "-- Hz");
    }
    if (localOperationHUDReadRate.bound && now - localOperationHUDReadWall > 2000u)
        localOperationHUDReadRate = {};
    localOperationHUDReadWall = now;
    localOperationHUDReadRate.observe(reinterpret_cast<uintptr_t>(game),
        localOperationSceneGeneration, now, localOperationSuccessfulReads);
    if (!localOperationHUDReadRate.ready) return std::snprintf(output, 32, "-- Hz");
    return std::snprintf(output, 32, "%u Hz", localOperationHUDReadRate.hz);
}
static bool installLocalOperationHUD() {
    if (localOperationHUDInstalled) return true;
    const uintptr_t visible[] = {0x43259b, 0x4325ab};
    const uintptr_t format[] = {0x4325c7, 0x4325e4};
    const unsigned char expected[] = {0xff,0x15,0x9c,0x21,0x86,0x00};
    unsigned char saved[2][4]{};
    for (unsigned i = 0; i < 2; ++i) {
        auto* p = reinterpret_cast<unsigned char*>(visible[i]);
        if (p[0] != 0xe8 || visible[i] + 5 + field<int32_t>(p, 1) != 0x412738 ||
            std::memcmp(reinterpret_cast<void*>(format[i]), expected, sizeof(expected))) return false;
        std::memcpy(saved[i], p + 1, 4);
    }
    unsigned reads = 0, formats = 0;
    for (; reads < 2; ++reads)
        if (!redirect(visible[reads], 0x412738, reinterpret_cast<void*>(&localOperationHUDVisible), 0xe8)) break;
    if (reads == 2) for (; formats < 2; ++formats) {
        unsigned char replacement[] = {0xe8,0,0,0,0,0x90};
        const uint32_t delta = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(&localOperationHUDFormat) - format[formats] - 5);
        std::memcpy(replacement + 1, &delta, 4);
        if (!writeCode(reinterpret_cast<void*>(format[formats]), replacement, sizeof(replacement))) break;
    }
    if (reads != 2 || formats != 2) {
        while (formats) { --formats; writeCode(reinterpret_cast<void*>(format[formats]), expected, sizeof(expected)); }
        while (reads) { --reads; writeCode(reinterpret_cast<void*>(visible[reads] + 1), saved[reads], 4); }
        return false;
    }
    localOperationHUDInstalled = true;
    return true;
}

// Product call site: the reviewed layer/scene/player/sleep redirects are the
// same for both modes. The independent 1024 Hz pump is installed only when the
// explicit switch is on; with it off, player movement and bubble input follow
// the selected 64/128/256/512 presentation cap exactly as before.
static bool installLocalOperation() {
    if (localOperationInstalled) return true;
    const uintptr_t calls[] = {0x5a293f, 0x5c8bad, 0x5c8bf0};
    const uintptr_t originals[] = {0x5a3dd9, 0x5b8009, 0x5b8009};
    void* targets[] = {reinterpret_cast<void*>(&localOperationLayerTick),
        reinterpret_cast<void*>(&localOperationSceneTick), reinterpret_cast<void*>(&localOperationSceneTick)};
    unsigned char backups[3][4]{};
    for (unsigned i = 0; i < 3; ++i) {
        auto* p = reinterpret_cast<unsigned char*>(calls[i]);
        if (p[0] != 0xe8 || calls[i] + 5 + field<int32_t>(p, 1) != originals[i]) return false;
        std::memcpy(backups[i], p + 1, 4);
    }
    for (const auto& entry : qqt_local_operation_actors::kPlayers)
        if (*reinterpret_cast<uintptr_t*>(entry.table + 0x30) != entry.tick) return false;
    // Client import table identifies 861F20 as kernel32!Sleep. The wrapper
    // retains stdcall(DWORD), UI-thread ownership and the original deadline.
    const auto originalSleep = reinterpret_cast<qqt_practice_frame_timing::SleepCall>(
        GetProcAddress(GetModuleHandleW(L"kernel32.dll"), "Sleep"));
    if (!originalSleep || *reinterpret_cast<qqt_practice_frame_timing::SleepCall*>(0x861f20) != originalSleep)
        return false;
    unsigned installed = 0;
    for (; installed < 3; ++installed)
        if (!redirect(calls[installed], originals[installed], targets[installed], 0xe8)) break;
    void* playerTargets[] = {reinterpret_cast<void*>(&localOperationPlayerTick),
                            reinterpret_cast<void*>(&localOperationCompetitivePlayerTick)};
    unsigned players = 0;
    if (installed == 3) for (; players < 2; ++players) {
        const auto& entry = qqt_local_operation_actors::kPlayers[players];
        if (!replacePointer(entry.table + 0x30, entry.tick, playerTargets[players])) break;
    }
    const bool sleepReplaced = players == 2 && replacePointer(0x861f20,
        reinterpret_cast<uintptr_t>(originalSleep), reinterpret_cast<void*>(&qqt_practice_frame_timing::operationSleep));
    if (!sleepReplaced) {
        while (players) {
            --players;
            const auto& entry = qqt_local_operation_actors::kPlayers[players];
            replacePointer(entry.table + 0x30, reinterpret_cast<uintptr_t>(playerTargets[players]),
                reinterpret_cast<void*>(entry.tick));
        }
        while (installed) { --installed; writeCode(reinterpret_cast<void*>(calls[installed] + 1), backups[installed], 4); }
        return false;
    }
    localOperationInstalled = true;
    qqt_practice_frame_timing::state.originalSleep = originalSleep;
    wchar_t path[MAX_PATH]{};
    // One saved switch, applied on restart. Missing/legacy values stay off, so
    // the selected display cap also owns the ordinary input cadence.
    localOperationMode = clientPath(path, L"config\\GameCFG.ini") ?
        qqt_practice_frame_timing::configuredOperationMode(path) : 0u;
    localOperationEnabled = localOperationLiveClock() && localOperationMode == 1;
    localOperationDeadline.frequency = qqt_practice_frame_timing::state.frequency;
    if (localOperationEnabled) {
        // Independent scheduling only during a proven local scene. Every due
        // query and pump still rechecks scene/replay/thread/focus guards, and
        // the world clock stays at 64 Hz. Presentation reservation uses the
        // measured peak callback cost only; no unproven "light" shortcut is
        // installed, matching the reviewed release behaviour.
        qqt_practice_frame_timing::state.operationNext = &localOperationNext;
        qqt_practice_frame_timing::state.operationPump = &localOperationPump;
    }
    practiceTracef("local-operation installed=%u enabled=%u mode=%u world_target=64 display_cap=%u\n",
        localOperationInstalled ? 1u : 0u, localOperationEnabled ? 1u : 0u, localOperationMode,
        qqt_practice_frame_timing::state.fps);
    return true;
}

static uint64_t pseudoSimulationNow() {
    void* game = currentGame();
    return game ? field<uint32_t>(game, 0x4b48) : 0;
}
// Player target history for the pseudo-secondary monster chase. It is keyed
// to the real construction generation, sampled before the native 0x5C8703
// tick on the game clock, and never touches the live actor or its collision.
static void resetPracticeTargetHistory() {
    practiceTargetHistory.reset();
    practiceTargetHistoryGeneration = 0;
    practiceTargetHistoryGame = nullptr;
}
static void syncPracticeTargetHistory() {
    if (practiceSceneGeneration && practiceTargetHistoryGeneration == practiceSceneGeneration &&
        practiceTargetHistoryGame == activeConstructedGame)
        return;
    resetPracticeTargetHistory();
}
static void samplePracticeTargetHistory(void* game, int elapsed) {
    // A zero-delta tail tick (replay tail, clock unchanged) must not insert a
    // history point the live save never had: only ticks that advance the
    // simulation clock contribute.
    if (elapsed <= 0) return;
    if (!practiceLatencyInstalled || practiceLatencyMs <= 0) return;
    if (!inPractice() || !practiceAdventure || !practiceSceneGeneration) return;
    // Establish the same construction session here so the scene tick's later
    // pseudoSceneCurrent does not clear the first sample through reset.
    if (!pseudoSceneCurrent(game)) return;
    syncPracticeTargetHistory();
    practiceTargetHistoryGeneration = practiceSceneGeneration;
    practiceTargetHistoryGame = activeConstructedGame;
    void* player = field<void*>(game, 0x4b34);
    if (!player) return;
    const float x = field<float>(player, 0x338);
    const float y = field<float>(player, 0x33c);
    if (!std::isfinite(x) || !std::isfinite(y) || x < 0 || y < 0 || x >= 10240 || y >= 10240)
        return;
    const int col = qqt_practice_target::cellOf(x);
    const int row = qqt_practice_target::cellOf(y);
    if (practiceTargetHistory.observe(field<uint32_t>(game, 0x4b48), row, col, x, y))
        ++pseudoTargetSamples;
}
static uint64_t hashPracticeTargetHistory(uint64_t h) {
    using namespace practice_checkpoint;
    syncPracticeTargetHistory();
    mixU32(h, practiceTargetHistory.count());
    for (unsigned i = 0; i < practiceTargetHistory.count(); ++i) {
        const auto& sample = practiceTargetHistory.at(i);
        mixU32(h, sample.tick);
        mixU32(h, static_cast<uint32_t>(sample.row));
        mixU32(h, static_cast<uint32_t>(sample.col));
        mixF32(h, sample.x);
        mixF32(h, sample.y);
    }
    return h;
}
static bool pseudoSceneCurrent(void* game) {
    if (!game || !inPractice() || !practiceAdventure) {
        if (pseudoSession.active() || pseudoGame || pseudoHasState) resetPseudoClient();
        return false;
    }
    // Use the construction-factory generation, not game+0x10 (an unstable
    // in-game value) and not pointer equality alone (the allocator can reuse
    // the address). A new construction, including same-address reuse, gets a
    // new uint64 generation and clears all old queues.
    const uint64_t generation = practiceSceneGeneration;
    if (!generation || game != activeConstructedGame) {
        if (pseudoSession.active() || pseudoGame || pseudoHasState) resetPseudoClient();
        return false;
    }
    if (!pseudoSession.matches(game, generation)) {
        resetPseudoClient();
        pseudoSession.observe(game, generation);
    }
    pseudoGame = game;
    pseudoHasState = true;
    return true;
}
// The zero-latency idle path runs every tick. Only tear the pseudo client
// down when it actually owns state; its reset stops the buffered keyboard,
// which would otherwise renegotiate the DirectInput buffer on every frame.
// Scene, latency, checkpoint and exit boundaries keep their own reset.
static bool pseudoClientHasState() {
    return pseudoSession.active() || pseudoGame || pseudoHasState;
}
static void resetPseudoClient() {
    // The preview visual belongs to the scene that created it; drop it at the
    // construction/reset boundary instead of leaving it across scenes.
    releasePendingPreview();
    QqtAdventureFlameLate::Reset();
    qqt_practice_bubble_sound::reset();
    qqt_practice_space_input::keyboard.stop();
    pseudoDelayedSpace.reset();
    resetPracticeTargetHistory();
    memset(pseudoNPCs, 0, sizeof(pseudoNPCs));
    pseudoNPCCapture = {};
    memset(pseudoMessages, 0, sizeof(pseudoMessages));
    memset(pseudoBubbleAcks, 0, sizeof(pseudoBubbleAcks));
    memset(pseudoExplosionKeys, 0, sizeof(pseudoExplosionKeys));
    memset(pseudoBubbleUploadQueue, 0, sizeof(pseudoBubbleUploadQueue));
    pseudoSession.clear();
    pseudoGame = nullptr;
    pseudoHasState = false;
    pseudoDelivering = false;
    pseudoLocalBubbleCreating = false;
    pseudoLocalBubbleReceiver[0] = nullptr;
    pseudoLocalBubbleReceiver[1] = nullptr;
    pseudoMonsterQueryDepth = 0;
}
static PseudoNPC* pseudoTrack(void* entity, void* sprite, unsigned short id, uint64_t now) {
    PseudoNPC* free = nullptr;
    for (auto& track : pseudoNPCs) {
        if (track.entity == entity && track.sprite == sprite && track.id == id) return &track;
        // A recycled sprite address must not keep another entity's history.
        if (track.sprite == sprite) memset(&track, 0, sizeof(track));
        if (!track.entity || now - track.seen > 1000) free = &track;
    }
    if (!free) return nullptr;
    memset(free, 0, sizeof(*free));
    free->entity = entity;
    free->sprite = sprite;
    free->id = id;
    return free;
}
static void capturePseudoNPCs(void* game) {
    if (!pseudoSceneCurrent(game)) return;
    const uint32_t tick = field<uint32_t>(game, 0x4b48);
    const uint64_t now = pseudoSimulationNow();
    auto** begin = field<void**>(game, 0x264c);
    auto** end = field<void**>(game, 0x2650);
    if (!begin || end < begin || end - begin > 256) return;
    // Unchanged rosters need no lookup until the existing 16 ms sample is
    // due. Keep this guard outside the actor/track searches: the local input
    // pump can enter this function every millisecond even while NPCs stand.
    // A resized/reallocated roster or a rewound clock is sampled immediately.
    const int32_t sinceCapture = static_cast<int32_t>(tick - pseudoNPCCapture.tick);
    if (pseudoNPCCapture.ready && pseudoNPCCapture.begin == begin &&
        pseudoNPCCapture.end == end && sinceCapture >= 0 && sinceCapture < 16)
        return;
    pseudoNPCCapture = {begin, end, tick, true};
#ifdef QQT_NPC_PREDICTION_TEST
    ++predictorTestCaptureScans;
#endif
    for (auto** at = begin; at != end; ++at) {
        void* entity = *at;
        if (!entity) continue;
        const unsigned short id = field<unsigned short>(entity, 0x328);
        if (id < 20000) continue;
        void* sprite = field<void*>(entity, 0x31c);
        if (!sprite) continue;
        PseudoNPC* track = pseudoTrack(entity, sprite, id, now);
        if (!track) continue;
        track->seen = now;
        if (track->count && static_cast<int32_t>(tick - track->lastSample) < 0) {
            track->count = track->next = 0;
            track->prediction = {};
        }
        if (track->count && tick - track->lastSample < 16) continue;
        track->samples[track->next] = {tick, field<int>(sprite, 0x260), field<int>(sprite, 0x264)};
        track->next = static_cast<unsigned short>((track->next + 1) % pseudoSampleCount);
        track->count = static_cast<unsigned short>(std::min<unsigned>(track->count + 1, pseudoSampleCount));
        track->lastSample = tick;
        ++pseudoNPCSamples;
    }
}
static bool delayedNPCPosition(void* sprite, int& x, int& y) {
    if (!pseudoClientActive()) return false;
    void* game = currentGame();
    if (!pseudoSceneCurrent(game)) return false;
    PseudoNPC* track = nullptr;
    for (auto& candidate : pseudoNPCs) {
        if (candidate.sprite == sprite && candidate.count) { track = &candidate; break; }
    }
    if (!track) return false;
    const bool predicted = qqt_npc_prediction::position(
        track->samples, track->count, track->next, track->prediction,
        field<uint32_t>(pseudoGame, 0x4b48), static_cast<uint32_t>(practiceLatencyMs), x, y);
    if (predicted) ++pseudoNPCDraws;
    return predicted;
}
static bool queuePseudoMessage(void* receiver, uintptr_t handler, int schema, void* data, unsigned size) {
    if (!data || size > sizeof(pseudoMessages[0].data)) return false;
    void* game = currentGame();
    // Callers prepare the scene before recording duplicate/ack state. Never
    // reset queues here: that would erase the just-recorded explosion keys.
    if (!game || !pseudoSession.matches(game, practiceSceneGeneration)) return false;
    if (schema == 0x0fa3 && size >= 6) {
        // The local receiver and the normal action path can both reach a
        // sender call for the same placement. Upload it only once.
        for (auto& entry : pseudoMessages) {
            if (entry.receiver && entry.schema == schema && entry.size >= 6 &&
                !memcmp(data, entry.data, 6)) return true;
        }
    }
    // Delaying the local 0x0FA4 consumer leaves the host-side bomb present
    // until delivery. Its expiry loop can therefore compose the same event on
    // several consecutive frames. A real secondary client receives only the
    // host's first notification, so coalesce by the originating bomb identity
    // (owner, ClientTime and cell) instead of replaying every local retry.
    if (schema == 0x0fa4 && size >= 20 && static_cast<unsigned char*>(data)[6]) {
        auto* incoming = static_cast<unsigned char*>(data) + 7;
        for (auto& entry : pseudoMessages) {
            if (!entry.receiver || entry.schema != schema || entry.size < 20 || !entry.data[6]) continue;
            auto* queued = entry.data + 7;
            if (!memcmp(incoming, queued, 6) && incoming[7] == queued[7] && incoming[8] == queued[8])
                return true;
        }
    } else if (schema == 0x0fa5 && size >= 10) {
        for (auto& entry : pseudoMessages) {
            if (entry.receiver && entry.schema == schema && entry.size >= 10 && !memcmp(data, entry.data, 10))
                return true;
        }
    }
    PseudoMessage* slot = nullptr;
    for (auto& entry : pseudoMessages) if (!entry.receiver) { slot = &entry; break; }
    if (!slot) return false;
    slot->receiver = receiver;
    slot->game = game;
    slot->handler = handler;
    slot->schema = schema;
    slot->size = size;
    const uint64_t now = pseudoSimulationNow();
    slot->due = qqt_practice_peer::deadline(now, practiceLatencyMs);
    slot->sequence = ++pseudoSequence;
    memcpy(slot->data, data, size);
    pseudoGame = slot->game;
    pseudoHasState = true;
    ++pseudoEventsQueued;
    return true;
}
static void processPseudoClientQueues() {
    const uint64_t now = pseudoSimulationNow();
    void* game = currentGame();
    if (!pseudoSceneCurrent(game)) return;
    // Upload and host-event queues are processed here. The bubble itself is
    // inserted into the local render/grid structure immediately so the
    // secondary sees it on the placement frame; monster-side lookup wrappers
    // below hide its unacknowledged entry until the host upload is due.
    for (auto& upload : pseudoBubbleUploadQueue) {
        if (!upload.bubble || !qqt_practice_peer::reached(now, upload.due)) continue;
        PseudoBubbleUpload ready = upload;
        memset(&upload, 0, sizeof(upload));
        if (ready.game != game || !inPractice() || !practiceAdventure) continue;
        native<BubbleInsert>(0x5d388a)(ready.container, ready.bubble, ready.row, ready.column);
        ++pseudoBubbleUploadsDelivered;
    }
    for (;;) {
        PseudoMessage* ready = nullptr;
        for (auto& entry : pseudoMessages) {
            if (!entry.receiver || !qqt_practice_peer::reached(now, entry.due)) continue;
            if (!ready || entry.sequence < ready->sequence) ready = &entry;
        }
        if (!ready) break;
        PseudoMessage event = *ready;
        memset(ready, 0, sizeof(*ready));
        if (event.game != game || !inPractice() || !practiceAdventure) continue;
        pseudoDelivering = true;
        native<EventHandler>(event.handler)(event.receiver, event.schema, event.data);
        pseudoDelivering = false;
        if (event.schema == 0x0fa3)
            acknowledgePseudoBubble(event.data, event.size);
        ++pseudoEventsDelivered;
    }
}
static unsigned practicePseudoPending() {
    unsigned count = pseudoDelayedSpace.count;
    for (const auto& message : pseudoMessages) if (message.receiver) ++count;
    for (const auto& upload : pseudoBubbleUploadQueue) if (upload.bubble) ++count;
    return count;
}
static uint64_t practicePseudoRuntimeHash(uint64_t h) {
    using namespace practice_checkpoint;
    mixU32(h, practicePseudoPending());
    mixU8(h, pseudoDelayedSpace.held ? 1 : 0);
    for (unsigned i = 0; i < pseudoDelayedSpace.count; ++i) {
        const auto& request = pseudoDelayedSpace.requests[i];
        mixU32(h, request.due);
        h = hashMix(h, request.packet.data(), request.packet.size());
    }
    std::vector<const PseudoMessage*> messages;
    for (const auto& event : pseudoMessages) if (event.receiver) messages.push_back(&event);
    std::sort(messages.begin(), messages.end(), [](const PseudoMessage* a, const PseudoMessage* b) {
        return a->sequence < b->sequence;
    });
    for (const auto* event : messages) {
        mixU32(h, event->schema);
        mixU32(h, static_cast<uint32_t>(event->due));
        unsigned size = event->size;
        if (event->schema == 0xfa4 && size >= 7)
            size = std::min(size, 7u + 13u * event->data[6]);
        mixU32(h, size);
        h = hashMix(h, event->data, size);
    }
    return hashPracticeTargetHistory(h);
}
static bool duplicatePseudoExplosion(void* data, unsigned size) {
    if (!data || size < 20) return false;
    auto* bytes = static_cast<unsigned char*>(data);
    const unsigned count = bytes[6];
    if (!count) return false;
    const unsigned records = std::min<unsigned>(count, (size - 7) / 13);
    if (!records) return false;
    const uint64_t now = pseudoSimulationNow();
    // The native client may resend a chain with a different record order.
    // Compare every bomb in the packet, so a previously handled member
    // suppresses the whole repeated wave.
    for (unsigned i = 0; i < records; ++i) {
        const unsigned char* record = bytes + 7 + i * 13;
        unsigned short owner = 0;
        uint32_t clientTime = 0;
        memcpy(&owner, record, sizeof(owner));
        memcpy(&clientTime, record + 2, sizeof(clientTime));
        for (auto& entry : pseudoExplosionKeys) {
            if (entry.seen && entry.owner == owner && entry.clientTime == clientTime &&
                now - entry.seen < 60000) return true;
        }
    }
    for (unsigned i = 0; i < records; ++i) {
        const unsigned char* record = bytes + 7 + i * 13;
        PseudoExplosionKey key;
        memcpy(&key.owner, record, sizeof(key.owner));
        memcpy(&key.clientTime, record + 2, sizeof(key.clientTime));
        key.row = record[7];
        key.column = record[8];
        key.seen = now;
        PseudoExplosionKey* slot = &pseudoExplosionKeys[0];
        for (auto& entry : pseudoExplosionKeys) {
            if (!entry.seen || now - entry.seen >= 60000) { slot = &entry; break; }
            if (now - entry.seen > now - slot->seen) slot = &entry;
        }
        *slot = key;
    }
    return false;
}
static void flushPseudoClientQueues() {
    for (auto& entry : pseudoMessages) if (entry.receiver) entry.due = 0;
    for (auto& entry : pseudoBubbleUploadQueue) if (entry.bubble) entry.due = 0;
    processPseudoClientQueues();
}
static void* pseudoLocalReceiver() {
    // 6084D4 loads receiver+4 then addresses its scene at +1310 and rule
    // at +4EA4: this is the game object itself, not game+37F8's member.
    void* game = currentGame();
    if (!game) return nullptr;
    pseudoLocalBubbleReceiver[1] = game;
    return pseudoLocalBubbleReceiver;
}
static bool pseudoBubbleCellOccupied(void* game, unsigned row, unsigned col) {
    void* grid = static_cast<unsigned char*>(game) + 0x1310 + 0xf40;
    void* cell = native<BubbleLookup>(0x5d3bd3)(grid, row, col);
    if (!cell) return false;
    void** begin = field<void**>(cell, 4);
    void** end = field<void**>(cell, 8);
    return begin && end && end > begin;
}
struct PseudoSpaceCell {
    bool valid = false;
    float x = 0, y = 0;
    int row = -1, col = -1;
};
static PseudoSpaceCell pseudoPressCell(void* game) {
    PseudoSpaceCell cell;
    void* player = game ? field<void*>(game, 0x4b34) : nullptr;
    if (!player) return cell;
    cell.x = field<float>(player, 0x338);
    cell.y = field<float>(player, 0x33c);
    if (!std::isfinite(cell.x) || !std::isfinite(cell.y) || cell.x < 0 || cell.y < 0 ||
        cell.x >= 10240 || cell.y >= 10240) return cell;
    // Native 610CA5..610CD8 truncates the float and divides by 40. Never
    // add movement, round toward the next cell or re-read after simulation.
    cell.row = static_cast<int>(cell.y) / 40;
    cell.col = static_cast<int>(cell.x) / 40;
    cell.valid = true;
    return cell;
}
static const char* pseudoPrepareSpace(void* game, const PseudoSpaceCell& cell,
                                     std::array<unsigned char,15>& packet, int& available) {
    void* player = game ? field<void*>(game, 0x4b34) : nullptr;
    void* stats = player ? field<void*>(player, 0x400) : nullptr;
    if (!player || !stats || field<int>(game, 8) != 1) return "scene-or-player";
    if (!cell.valid) return "invalid-press-position";
    const int row = cell.row, col = cell.col;
    using Allowed = unsigned char(__thiscall*)(void*);
    using CellAllowed = unsigned char(__thiscall*)(void*, int, int);
    using Count = int(__thiscall*)(void*);
    // 5A4BF7 reads Poll's *previous* decoded Space flag, not a gameplay
    // permission. We run before Poll translates the acquired device sample,
    // and intentionally suppress that native flag to prevent early creation.
    // Requiring it here would reject every fresh press, especially after
    // restore, whose replay leaves the decoded flag released.
    if (pseudoDelayedSpace.pendingAt(row, col)) return "same-cell-pending";
    if (pseudoBubbleCellOccupied(game, row, col)) return "existing-bubble-at-press-cell";
    available = native<Count>(field<uintptr_t>(field<void*>(player, 0), 0x2c))(player);
    if (available <= 0) return "native-state-or-capacity";
    if (!practiceBubbles && static_cast<unsigned>(available) <= pseudoDelayedSpace.count)
        return "reserved-capacity";
    if (!native<CellAllowed>(0x5b792d)(static_cast<unsigned char*>(game) + 0x1310, row, col))
        return "native-cell-rule";
    // Same decoded 15-byte FA3 layout consumed at 6084f7..6085ee. Capture the
    // press cell and original power; do not create any native bubble yet.
    packet = {};
    const uint16_t owner = field<uint16_t>(player, 0x328);
    const uint32_t timestamp = field<uint32_t>(game, 0x4b48) + static_cast<uint32_t>(practiceLatencyMs);
    const uint32_t mode = 9;
    const uint16_t power = static_cast<uint16_t>(native<Count>(field<uintptr_t>(field<void*>(stats, 0), 0x20))(stats));
    std::memcpy(packet.data(), &owner, 2);
    std::memcpy(packet.data() + 2, &timestamp, 4);
    std::memcpy(packet.data() + 6, &mode, 4);
    packet[10] = static_cast<unsigned char>(row);
    packet[11] = static_cast<unsigned char>(col);
    std::memcpy(packet.data() + 12, &power, 2);
    packet[14] = native<Allowed>(0x5cc8f3)(static_cast<unsigned char*>(player) + 0x3ec) ? 1 : 0;
    return nullptr;
}
// Playback/rebuild consumes recorded gameplay only; immediate audio belongs
// to an accepted live local pseudo-client press in this construction session.
static bool pseudoBubbleSoundScope(const void* game, uint64_t generation, const void* actor) {
    return pseudoClientActive() && practice_checkpoint::phase() == practice_checkpoint::Phase::Idle &&
        generation && generation == practiceSceneGeneration && game == activeConstructedGame &&
        game == currentGame() && field<void*>(const_cast<void*>(game), 0x4b34) == actor;
}
static uint32_t pseudoSpaceInput(void* game, uint32_t mask, uint32_t presses) {
    if (!game || !pseudoClientActive()) return mask;
    if (!pseudoSceneCurrent(game)) return mask & ~(1u << 4);
    const uint32_t now = field<uint32_t>(game, 0x4b48);
    const bool down = (mask & (1u << 4)) != 0;
    // Keep decoded held state synchronized for ordinary and explicit
    // correction pulses; the next fallback edge must not invent a press.
    const bool edge = pseudoDelayedSpace.newPress(down);
    if (presses == qqt_practice_space_input::kLegacyEdge) presses = edge ? 1u : 0u;
    if (presses > 64) presses = 0;
    // Freeze one cell at input acquisition, before an old due request can
    // invoke native creation callbacks. Lock, preview and placement all use
    // these packet bytes, not a later actor position.
    const PseudoSpaceCell cell = presses
        ? pseudoPressCell(game) : PseudoSpaceCell{};
    std::array<unsigned char,15> ready{};
    uint32_t observedWall = 0;
    while (pseudoDelayedSpace.takeDue(now, ready, &observedWall)) {
        void* player = field<void*>(game, 0x4b34);
        // Retire this exact sound credit even if its old cell is now blocked
        // or native creation aborts. No suppression debt survives this scope.
        qqt_practice_bubble_sound::Delivery soundDelivery(
            {game, practiceSceneGeneration, player}, ready);
        void* receiver = pseudoLocalReceiver();
        if (receiver && player && !pseudoBubbleCellOccupied(game, ready[10], ready[11])) {
            pseudoLocalBubbleCreating = true;
            native<EventHandler>(0x6084bf)(receiver, 0x0fa3, ready.data());
            pseudoLocalBubbleCreating = false;
            if (pseudoBubbleCellOccupied(game, ready[10], ready[11])) {
                using Spend = void(__thiscall*)(void*, int);
                native<Spend>(field<uintptr_t>(field<void*>(player, 0), 0x1c))(player, 1);
                ++pseudoBubbleUploadsDelivered;
                practiceTracef("space-delivered tick=%u row=%u col=%u due=%u delay_wall_ms=%u wall_measured=%u\n", now,
                    unsigned(ready[10]), unsigned(ready[11]),
                    practice_checkpoint::detail::get32(ready.data() + 2),
                    observedWall ? practice_checkpoint::realTick() - observedWall : 0u, observedWall ? 1u : 0u);
            }
        }
    }
    for (uint32_t index = 0; index < presses; ++index) {
        const PseudoSpaceCell requestCell = cell;
        std::array<unsigned char,15> request{};
        int available = -1;
        const char* reason = pseudoPrepareSpace(game, requestCell, request, available);
        if (!reason && !pseudoDelayedSpace.submit(now, practiceLatencyMs, true, request,
                practice_checkpoint::phase() == practice_checkpoint::Phase::Idle ? practice_checkpoint::realTick() : 0u))
            reason = "request-queue-full-or-disabled";
        if (!reason) {
            // Same acquired press/cell as the pending preview, before the
            // delayed FA3 is delivered. Original game volume/mute path stays.
            qqt_practice_bubble_sound::accepted(
                {game, practiceSceneGeneration, field<void*>(game, 0x4b34)}, request);
            ++pseudoBubbleUploads;
            practiceTracef("space-queued tick=%u due=%u row=%u col=%u press_x=%.4f press_y=%.4f\n", now,
                          now + static_cast<uint32_t>(practiceLatencyMs),
                          unsigned(request[10]), unsigned(request[11]), requestCell.x, requestCell.y);
        } else {
            practiceTracef("space-rejected tick=%u row=%d col=%d press_x=%.4f press_y=%.4f reason=%s available=%d pending=%u\n",
                              now, requestCell.row, requestCell.col, requestCell.x, requestCell.y, reason, available, pseudoDelayedSpace.count);
        }
    }
    return mask & ~(1u << 4);
}

static void practiceRecordCapture(unsigned, const void*, unsigned);
static void __fastcall pseudoExplosion(void* receiver, void*, int schema, void* data) {
    if (schema == 0x0fa4 && data) {
        ++practiceChannels[3];
        // data[6] is the number of 13-byte explosion records after the 7-byte
        // header (see duplicatePseudoExplosion and the 7 + 13 * count packet
        // size), not a count of flame cells. A five-cell cross was observed
        // with this count still at 1, so never read it as blast geometry.
        const unsigned records = std::max<unsigned>(1, static_cast<unsigned char*>(data)[6]);
        if (practiceExplosionTraces < 24) {
            ++practiceExplosionTraces;
            practiceTracef("explosion-records count=%u owner=%u\n", records,
                           unsigned(*reinterpret_cast<const uint16_t*>(data)));
        }
        practiceRecordCapture(schema, data, static_cast<unsigned short>(7 + 13 * records));
    }
    if (schema == 0x0fa4 && pseudoClientActive() && !pseudoDelivering) {
        pseudoSceneCurrent(currentGame());
        if (duplicatePseudoExplosion(data, 0x489)) return;
        if (queuePseudoMessage(receiver, 0x606f28, schema, data, 0x489)) return;
    }
    if (schema==0x0fa4 && QqtGoldenPrinceNative::scope(receiver ? field<void*>(receiver, 4) : nullptr))
        QqtGoldenPrinceNative::explode(receiver, nullptr, schema, data);
    else if (qqt_bubble_fallback::seenCount || qqt_bubble_fallback::pendingCount)
        qqt_bubble_fallback::authoritative(receiver, schema, data);
    else native<EventHandler>(0x606f28)(receiver, schema, data);
    if (schema == 0x0fa4 && receiver)
        real_turn::topologyChanged(reinterpret_cast<uintptr_t>(field<void*>(receiver, 4)));
}
static void __fastcall pseudoExplosionHit(void* receiver, void*, int schema, void* data) {
    if (schema == 0x0fa5 && data) {
        ++practiceChannels[4];
        practiceRecordCapture(schema, data, 16);
    }
    if (schema == 0x0fa5 && pseudoClientActive() && !pseudoDelivering) {
        pseudoSceneCurrent(currentGame());
        if (queuePseudoMessage(receiver, 0x606df8, schema, data, 16)) return;
    }
    native<EventHandler>(0x606df8)(receiver, schema, data);
}
static void __fastcall pseudoSendUseBubble(void* sender, void*, int schema, void* data) {
    if (schema == 0x0fa3 && data) practiceCheckpointRecordLocalAction(0x0fa3, data, 15);
    if (schema == 0x0fa3 && pseudoLocalBubbleCreating) return;
    native<EventHandler>(0x5a2f4c)(sender, schema, data);
}
static void __fastcall pseudoImmediateBubbleSend(void* sender, void*, int schema, void* data) {
    if (schema == 0x0fa3 && data) practiceCheckpointRecordLocalAction(0x0fa3, data, 15);
    if (schema == 0x0fa3 && pseudoLocalBubbleCreating) return;
    native<EventHandler>(0x87960b)(sender, schema, data);
}
static void __fastcall pseudoPlaceBubble(void* bubble, void*, int row, int column) {
    // Input latency is already resolved before creation. Place once, at the
    // original press cell; a second host-upload delay would violate n ms.
    native<TwoArgs>(0x5df590)(bubble, row, column);
    real_turn::topologyChanged(reinterpret_cast<uintptr_t>(currentGame()));
}
static void* filterYoungBubbles(void* result, bool monsterQuery) {
    if (!result || !pseudoClientActive()) return result;
    void** begin = field<void**>(result, 4);
    void** end = field<void**>(result, 8);
    if (!begin || !end || end < begin || end - begin > 32) return result;
    bool found = false;
    for (void** at = begin; at != end; ++at) {
        void* bubble = *at;
        if (!bubble) continue;
        found = true;
        bool pendingHostUpload = false;
        for (auto& entry : pseudoBubbleAcks) {
            if (entry.bubble == bubble && !entry.hostAccepted) {
                pendingHostUpload = true;
                break;
            }
        }
        if (!pendingHostUpload) return result;
    }
    if (!found) return result;
    if (monsterQuery) ++pseudoMonsterBubbleExclusions;
    else ++pseudoBubbleExclusions;
    return &emptyBubbleLookup;
}
static void* __fastcall pseudoBubbleAt(void* container, void*, int row, int column) {
    // This lookup feeds the local scene renderer. The secondary must see its
    // bubble immediately; only monster/host queries use the delayed filter.
    return native<BubbleLookup>(0x5d3bd3)(container, row, column);
}
static void* __fastcall pseudoMonsterBubbleAt(void* container, void*, int row, int column) {
    void* result = native<BubbleLookup>(0x5d3bd3)(container, row, column);
    // These native callsites are shared by the monster controller and scene
    // presentation. Filtering every lookup also hides the local bubble sprite
    // while its explosion remains queued. Only the host monster calculation
    // is allowed to see the delayed-upload view; rendering reads the real grid.
    // The separate blocked-cell wrapper still covers the PVE stop path.
    if (!pseudoMonsterQueryDepth) return result;
    return filterYoungBubbles(result, true);
}
static unsigned char __fastcall pseudoMonsterBubbleBlocked(void* container, void*, int row, int column) {
    const unsigned char blocked = native<BubbleBlocked>(0x5d37c4)(container, row, column);
    if (!blocked || !pseudoClientActive()) return blocked;
    void* bubbles = native<BubbleLookup>(0x5d3bd3)(container, row, column);
    return filterYoungBubbles(bubbles, true) == &emptyBubbleLookup ? 0 : blocked;
}
static void __fastcall pseudoSingleMonsterController(void* controller, void*, int elapsed) {
    if (pseudoClientActive()) ++pseudoMonsterQueryDepth;
    native<OneArg>(0x5f3810)(controller, elapsed);
    if (pseudoMonsterQueryDepth) --pseudoMonsterQueryDepth;
}
static void __thiscall pseudoAllMonsterNative(void* controller, int elapsed) {
    native<OneArg>(0x5f3d0a)(controller, elapsed);
}
static void __fastcall pseudoAllMonsterController(void* controller, void*, int elapsed) {
    if (pseudoClientActive()) ++pseudoMonsterQueryDepth;
    // Same 64 Hz plan as the NPC actor tick. Only a list that is entirely NPC
    // actors is stepped; mixed/unsupported state is passed to 0x5F3D0A once
    // per frame inside runAll. The single (player id 1) controller stays
    // native and is never routed here.
    qqt_npc_tick_rate::runAll(controller, elapsed, &pseudoAllMonsterNative);
    if (pseudoMonsterQueryDepth) --pseudoMonsterQueryDepth;
}
// 0x5B1704 is the native AI path query: __thiscall, 10 dword stack args and
// ret 0x28. The argument head is (startCol, startRow, targetCol, targetRow);
// arg5 is the caller-owned cost/length output (the callee stores -1 first and
// accepts a result no larger than 195). The two 0x5B190A call sites
// (0x5B1A52 candidate scan and 0x5B1AED selected target) are the native
// player-chase acquisition path, so only those calls are redirected here.
using MonsterPath = int (__thiscall*)(void*, int, int, int, int, int, int*, int, int, int, int);
static int __thiscall pseudoMonsterPathTarget(void* self, int startCol, int startRow,
    int targetCol, int targetRow, int flag, int* out, int arg6, int arg7, int arg8, int arg9) {
    if (pseudoClientActive() && out) {
        void* game = currentGame();
        if (game && game == activeConstructedGame) {
            syncPracticeTargetHistory();
            void* player = field<void*>(game, 0x4b34);
            if (player) {
                const float x = field<float>(player, 0x338);
                const float y = field<float>(player, 0x33c);
                if (std::isfinite(x) && std::isfinite(y) && x >= 0 && y >= 0 &&
                    x < 10240 && y < 10240 &&
                    qqt_practice_target::cellOf(x) == targetCol &&
                    qqt_practice_target::cellOf(y) == targetRow) {
                    int row = 0, col = 0;
                    // Use the clock at this AI decision, not the pre-tick
                    // sample tick: the native tick may already have advanced
                    // it, and subtracting from the older value would add one
                    // sampling gap to the requested delay.
                    const uint32_t now = field<uint32_t>(game, 0x4b48);
                    if (practiceTargetHistory.select(now,
                            practiceMonsterTargetDelayMs(), row, col) &&
                        col >= 0 && col < 40 && row >= 0 && row < 40) {
                        targetCol = col;
                        targetRow = row;
                        ++pseudoTargetDelays;
                    }
                }
            }
        }
    }
    return native<MonsterPath>(0x5b1704)(self, startCol, startRow, targetCol, targetRow,
                                         flag, out, arg6, arg7, arg8, arg9);
}
// 0x5B1650 is CNPCActor::SetTargetCell(row, col), the vtable entry stored at
// 0x7A1F54 + 0x74 == 0x7A1FC8. Empirical result for map 1650's 303xx class
// (Root read vtable 0x7A1FC8 == the installed pyd hook while the NPC was
// moving and chasing): this slot is never entered, and neither is the
// 0x5B190A path. The ordinary chase of that class commits its goal inline in
// the state-4 body 0x5BB33A (see the pseudoChase* block below), so the two
// patches driven by this comment cover only the older CPlayerAI/command
// commit path and are deliberately kept inert where it is not called. A
// commit here is accepted only when the actor also passes the same real
// chase gate as the state-4 path (same scene/generation, actor container,
// class, +0x8A8 == 1, target == the local player) and the original cell is
// that player's live cell, so a waypoint or other-actor commit is never
// rewritten into a chase.
static constexpr int pseudoChaseMaxCell = 63;
static bool pseudoChaseApplies(void* actor, void*& game, void*& player);
using MonsterSetTarget = int (__thiscall*)(void*, int, int);
struct PseudoNpcTargetEvent {
    uintptr_t caller;
    uintptr_t actor;
    unsigned short id;
    unsigned short aiClass;
    short row;
    short col;
    short newRow;
    short newCol;
    uint32_t clock;
    uint32_t sampleTick;
    unsigned char result;
};
static PseudoNpcTargetEvent pseudoNpcTargetEvents[8] = {};
static unsigned pseudoNpcTargetEventCount = 0;
static unsigned pseudoNpcTargetCalls = 0;
static unsigned pseudoNpcTargetChaseCalls = 0;
static unsigned pseudoNpcTargetDelays = 0;
static unsigned pseudoNpcTargetCellMiss = 0;
static unsigned pseudoNpcTargetNoSample = 0;
static unsigned pseudoNpcTargetOtherCallers = 0;
static unsigned pseudoNpcTargetRepeats = 0;
struct PseudoNpcLastCommit {
    void* actor;
    int row;
    int col;
};
static PseudoNpcLastCommit pseudoNpcLastCommits[8] = {};
static unsigned pseudoNpcLastCommitNext = 0;
static bool notePseudoNpcCommit(void* actor, int row, int col) {
    for (auto& commit : pseudoNpcLastCommits) {
        if (commit.actor == actor) {
            const bool repeat = commit.row == row && commit.col == col;
            commit.row = row;
            commit.col = col;
            return repeat;
        }
    }
    auto& commit = pseudoNpcLastCommits[pseudoNpcLastCommitNext++ % 8];
    commit.actor = actor;
    commit.row = row;
    commit.col = col;
    return false;
}
static int __thiscall pseudoMonsterSetTarget(void* self, int row, int col) {
    PseudoNpcTargetEvent event = {};
    ++pseudoNpcTargetCalls;
    // Read the caller directly in the hooked body. A separate helper may not
    // be inlined and would then report the helper's return address instead of
    // the native commit site.
#if defined(_MSC_VER)
    event.caller = reinterpret_cast<uintptr_t>(_ReturnAddress());
#else
    event.caller = reinterpret_cast<uintptr_t>(__builtin_return_address(0));
#endif
    event.actor = reinterpret_cast<uintptr_t>(self);
    if (self) {
        event.id = field<unsigned short>(self, 0x328);
        event.aiClass = static_cast<unsigned short>(field<uint32_t>(self, 0x7f0));
    }
    event.row = static_cast<short>(row);
    event.col = static_cast<short>(col);
    const bool chase = event.caller == 0x5c6682 || event.caller == 0x5c6b88;
    if (!chase) {
        ++pseudoNpcTargetOtherCallers;
        event.result = 1;
    } else {
        ++pseudoNpcTargetChaseCalls;
        event.result = 2;
        if (self && pseudoClientActive()) {
            void* game = nullptr;
            void* player = nullptr;
            // Compatibility path only: measured zero calls for map 1650's
            // 303xx chase, so 0x7A1FC8 stays patched but inert there. The
            // shared real-chase gate keeps waypoint/other-target commits and
            // other classes native, and the original cell must still be the
            // live player cell.
            if (pseudoChaseApplies(self, game, player)) {
                event.clock = field<uint32_t>(game, 0x4b48);
                const float x = field<float>(player, 0x338);
                const float y = field<float>(player, 0x33c);
                event.result = 3;
                if (std::isfinite(x) && std::isfinite(y) &&
                    qqt_practice_target::cellOf(x) == col &&
                    qqt_practice_target::cellOf(y) == row) {
                    event.result = 4;
                    syncPracticeTargetHistory();
                    const auto* sample = practiceTargetHistory.pick(
                        event.clock, practiceMonsterTargetDelayMs());
                    // The native commit accepts row 0..12 and col 0..14.
                    const auto goal = qqt_practice_target::delayedGoal(
                        sample, pseudoChaseMaxCell);
                    event.result = 5;
                    if (goal.replace && goal.row < 13 && goal.col < 15) {
                        event.sampleTick = sample->tick;
                        if (goal.row == row && goal.col == col) {
                            event.result = 6;
                        } else {
                            event.newRow = static_cast<short>(goal.row);
                            event.newCol = static_cast<short>(goal.col);
                            row = goal.row;
                            col = goal.col;
                            ++pseudoNpcTargetDelays;
                            if (notePseudoNpcCommit(self, row, col))
                                ++pseudoNpcTargetRepeats;
                            event.result = 0;
                        }
                    } else {
                        ++pseudoNpcTargetNoSample;
                    }
                } else {
                    ++pseudoNpcTargetCellMiss;
                }
            } else if (currentGame()) {
                event.result = 7;
            }
        }
    }
    pseudoNpcTargetEvents[pseudoNpcTargetEventCount++ % 8] = event;
    return native<MonsterSetTarget>(0x5b1650)(self, row, col);
}
// ---- Real adventure-NPC chase target (CNPCActor, vtable 0x7A1F54) ----
// 0x7A1F54+0x70 is 0x5BAE70 (AI state dispatcher, state = actor+0x8A0) and
// 0x7A1F54+0x74 is 0x5B1650 (SetTargetCell). Map 1650's ordinary chase never
// calls SetTargetCell nor the 0x5B190A path: the state-4 body 0x5BB33A
// acquires the target actor with 0x5BC134 into actor+0x8E4, copies that
// actor's *live* cell into the committed goal cell actor+0x8EC (column) and
// actor+0x8ED (row), then calls 0x5F0C8A(&actor+0x91C) at 0x5BB4B3 and the
// member path finder at 0x5BB4C8 with (&ownCell, &goalCell, &actor+0x8FC).
// The walk branch re-validates that goal against the same live cell through
// 0x5BB7F6; 0x5BB365 is its state-4 call site. Both call sites below are the
// real target parameters, so the n-ms-old player cell enters the native
// decision there. The live player actor, its coordinates, its collision and
// the fixed patrol paths of other states are never written.
using ChaseGoalValid = unsigned char (__thiscall*)(void*);
using ChasePathPrepare = void (__thiscall*)(void*, void*);
struct PseudoChaseEvent {
    uintptr_t actor;
    uintptr_t target;
    uintptr_t vt;
    unsigned short id;
    unsigned short state;
    unsigned short chase;
    unsigned char goalCol;
    unsigned char goalRow;
    unsigned char liveCol;
    unsigned char liveRow;
    unsigned char sampleCol;
    unsigned char sampleRow;
    unsigned char result;
    uint32_t clock;
    uint32_t sampleTick;
    float sampleX;
    float sampleY;
};
static PseudoChaseEvent pseudoChaseEvents[8] = {};
static unsigned pseudoChaseEventCount = 0;
static unsigned pseudoChaseGoalCalls = 0;
static unsigned pseudoChaseGoalApplied = 0;
static unsigned pseudoChaseGoalSame = 0;
static unsigned pseudoChaseValidCalls = 0;
static unsigned pseudoChaseValidForced = 0;
static unsigned pseudoChaseValidPassed = 0;
static unsigned pseudoChaseRejects = 0;
static unsigned pseudoChaseNoSample = 0;
static bool pseudoChaseApplies(void* actor, void*& game, void*& player) {
    game = nullptr;
    player = nullptr;
    if (!actor) return false;
    qqt_practice_target::ChaseGate gate;
    gate.pseudoMode = pseudoClientActive();
    if (!gate.pseudoMode) return false;
    void* current = currentGame();
    game = current;
    // Same game pointer and the same construction generation (the factory
    // generation, not the mutable game+0x10 value).
    gate.scene = current && current == activeConstructedGame && pseudoSceneCurrent(current);
    if (!gate.scene) { game = nullptr; return false; }
    // Actor container ownership: CNPCActor+0x3FC is game+0x1310.
    gate.owner = field<void*>(actor, 0x3fc) == static_cast<unsigned char*>(game) + 0x1310;
    // Exact reviewed class; a derived/different vtable could use another
    // layout for +0x8A0/+0x8A8/+0x8E4, so it stays native.
    gate.actorClass = field<uintptr_t>(actor, 0) == 0x7a1f54;
    // 0x5BB7F6 itself gates the target-cell comparison on +0x8A8 == 1.
    gate.chaseFlag = field<int>(actor, 0x8a8) == 1;
    player = field<void*>(game, 0x4b34);
    // Only a real chase of the local player: the target actor acquired by
    // 0x5BC134 must be that same live player actor.
    gate.targetIsPlayer = player && player != actor && field<void*>(actor, 0x8e4) == player;
    gate.history = practiceTargetHistory.hasTick() && practiceTargetHistory.count() != 0;
    if (!qqt_practice_target::chaseEligible(gate)) {
        game = nullptr;
        player = nullptr;
        return false;
    }
    return true;
}
static const qqt_practice_target::Sample* pseudoChaseSample(void* game, uint32_t& clock) {
    if (!practiceLatencyInstalled || practiceLatencyMs <= 0) return nullptr;
    syncPracticeTargetHistory();
    clock = field<uint32_t>(game, 0x4b48);
    return practiceTargetHistory.pick(clock, practiceMonsterTargetDelayMs());
}
static void pseudoChaseRecord(const PseudoChaseEvent& event) {
    pseudoChaseEvents[pseudoChaseEventCount++ % 8] = event;
}
// 0x5BB4B3: immediately before the path finder reads actor+0x8EC as its goal
// cell. The single stack argument is &actor+0x91C, which identifies the actor.
static void __thiscall pseudoChasePathPrepare(void* pathObject, void* actorCell) {
    PseudoChaseEvent event = {};
    ++pseudoChaseGoalCalls;
    void* actor = static_cast<unsigned char*>(actorCell) - 0x91c;
    if (actor) {
        event.actor = reinterpret_cast<uintptr_t>(actor);
        event.target = reinterpret_cast<uintptr_t>(field<void*>(actor, 0x8e4));
        event.vt = field<uintptr_t>(actor, 0);
        event.id = field<unsigned short>(actor, 0x328);
        event.state = static_cast<unsigned short>(field<int>(actor, 0x8a0));
        event.chase = static_cast<unsigned short>(field<int>(actor, 0x8a8));
        event.goalCol = field<unsigned char>(actor, 0x8ec);
        event.goalRow = field<unsigned char>(actor, 0x8ed);
    }
    void* game = nullptr;
    void* player = nullptr;
    if (!actor || !pseudoChaseApplies(actor, game, player)) {
        event.result = 2;
        ++pseudoChaseRejects;
    } else {
        uint32_t clock = 0;
        const auto* sample = pseudoChaseSample(game, clock);
        event.clock = clock;
        if (!sample) {
            event.result = 3;
            ++pseudoChaseNoSample;
        } else {
            const auto goal = qqt_practice_target::delayedGoal(sample, pseudoChaseMaxCell);
            if (!goal.replace) {
                event.result = 4;
                ++pseudoChaseRejects;
            } else {
                event.sampleTick = sample->tick;
                event.sampleX = sample->x;
                event.sampleY = sample->y;
                event.sampleCol = static_cast<unsigned char>(goal.col);
                event.sampleRow = static_cast<unsigned char>(goal.row);
                const float x = field<float>(player, 0x338);
                const float y = field<float>(player, 0x33c);
                if (std::isfinite(x) && std::isfinite(y)) {
                    event.liveCol = static_cast<unsigned char>(qqt_practice_target::cellOf(x));
                    event.liveRow = static_cast<unsigned char>(qqt_practice_target::cellOf(y));
                }
                const bool same = event.goalCol == event.sampleCol &&
                                  event.goalRow == event.sampleRow;
                field<unsigned char>(actor, 0x8ec) = event.sampleCol;
                field<unsigned char>(actor, 0x8ed) = event.sampleRow;
                ++pseudoChaseGoalApplied;
                if (same) ++pseudoChaseGoalSame;
                event.result = same ? 1 : 0;
            }
        }
    }
    pseudoChaseRecord(event);
    native<ChasePathPrepare>(0x5f0c8a)(pathObject, actorCell);
}
// 0x5BB365: state-4 goal validity. Native 0x5BB7F6 compares the committed
// goal cell with the target actor's live cell. While the delayed cell is
// unchanged the committed goal already holds it, so expose the live cell for
// that one predicate and let the remaining native checks (path step and
// bubble lookups) decide. When the delayed cell moved, report invalid so the
// state body re-acquires and re-paths through 0x5BB4B3 with the new cell.
static unsigned char __thiscall pseudoChaseGoalValid(void* actor) {
    ++pseudoChaseValidCalls;
    void* game = nullptr;
    void* player = nullptr;
    if (!pseudoChaseApplies(actor, game, player)) return native<ChaseGoalValid>(0x5bb7f6)(actor);
    uint32_t clock = 0;
    const auto* sample = pseudoChaseSample(game, clock);
    const auto goal = qqt_practice_target::delayedGoal(sample, pseudoChaseMaxCell);
    if (!goal.replace) {
        ++pseudoChaseNoSample;
        return native<ChaseGoalValid>(0x5bb7f6)(actor);
    }
    if (field<unsigned char>(actor, 0x8ec) != static_cast<unsigned char>(goal.col) ||
        field<unsigned char>(actor, 0x8ed) != static_cast<unsigned char>(goal.row)) {
        ++pseudoChaseValidForced;
        return 0;
    }
    void* target = field<void*>(actor, 0x8e4);
    if (!target) return 0;
    const float x = field<float>(target, 0x338);
    const float y = field<float>(target, 0x33c);
    if (!std::isfinite(x) || !std::isfinite(y)) return 0;
    const unsigned char savedCol = field<unsigned char>(actor, 0x8ec);
    const unsigned char savedRow = field<unsigned char>(actor, 0x8ed);
    field<unsigned char>(actor, 0x8ec) = static_cast<unsigned char>(qqt_practice_target::cellOf(x));
    field<unsigned char>(actor, 0x8ed) = static_cast<unsigned char>(qqt_practice_target::cellOf(y));
    const unsigned char valid = native<ChaseGoalValid>(0x5bb7f6)(actor);
    field<unsigned char>(actor, 0x8ec) = savedCol;
    field<unsigned char>(actor, 0x8ed) = savedRow;
    if (valid) ++pseudoChaseValidPassed;
    return valid;
}
static bool installPseudoLatency() {
    if (practiceLatencyInstalled) return true;
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(base) != qqt_practice_latency::imageBase) return false;
    const auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    const auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE ||
        nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    const qqt_practice_latency::Targets targets{
        reinterpret_cast<uintptr_t>(&pseudoExplosion),
        reinterpret_cast<uintptr_t>(&pseudoExplosionHit),
        reinterpret_cast<uintptr_t>(&pseudoPlaceBubble),
        reinterpret_cast<uintptr_t>(&pseudoSendUseBubble),
        reinterpret_cast<uintptr_t>(&pseudoImmediateBubbleSend),
        reinterpret_cast<uintptr_t>(&pseudoSingleMonsterController),
        reinterpret_cast<uintptr_t>(&pseudoAllMonsterController),
        reinterpret_cast<uintptr_t>(&pseudoMonsterBubbleAt),
        reinterpret_cast<uintptr_t>(&pseudoMonsterBubbleBlocked),
        reinterpret_cast<uintptr_t>(&pseudoBubbleAt),
        reinterpret_cast<uintptr_t>(&qqt_bubble_fallback::fallback),
        reinterpret_cast<uintptr_t>(&qqt_bubble_fallback::placementExists)
    };
    qqt_practice_latency::Transaction transaction(image);
    qqt_practice_latency::SendSites sends;
    if (!qqt_practice_latency::plan(image, targets, transaction, sends)) return false;
    // Player-chase target delay is part of the same preflighted transaction:
    // either all native player-target entry points are owned with the rest of
    // the pseudo-client ABI, or nothing is written. These three older sites
    // (the 0x5B190A factory AI path and the 0x7A1FC8 SetTargetCell slot) are
    // kept only as a guarded compatibility path: map 1650's 303xx chase does
    // not use them (Root read the live slot during a real chase: it holds this
    // pyd's hook and the call counter stays 0), so they cannot carry the
    // delay for that class. The real chase is patched separately below at
    // 0x5BB4B3/0x5BB365.
    if (!transaction.branch(0x5b1a52, 0x5b1704,
                            reinterpret_cast<uintptr_t>(&pseudoMonsterPathTarget)) ||
        !transaction.branch(0x5b1aed, 0x5b1704,
                            reinterpret_cast<uintptr_t>(&pseudoMonsterPathTarget)) ||
        !transaction.pointer(0x7a1fc8, 0x5b1650,
                             reinterpret_cast<uintptr_t>(&pseudoMonsterSetTarget)))
        return false;
    // Real map-1650 chase: the goal cell handed to the member path finder and
    // the state-4 goal validity check are retargeted together with the rest of
    // the pseudo-client ABI. Both are 5-byte E8 sites; their original targets
    // are verified before anything is written.
    if (!transaction.branch(0x5bb4b3, 0x5f0c8a,
                            reinterpret_cast<uintptr_t>(&pseudoChasePathPrepare)) ||
        !transaction.branch(0x5bb365, 0x5bb7f6,
                            reinterpret_cast<uintptr_t>(&pseudoChaseGoalValid)))
        return false;
    if (!transaction.commit()) return false;
    return true;
}
#include "adventure_difficulty_native.h"

static bool contestDamageStats(void* stats, uint32_t& tick) {
    if (!supported || QqtContest::Get().mode.load()!=2) return false;
    void* layer=clientLayer();
    if (!layer || field<int>(layer,0x12)!=1900 || field<unsigned char>(layer,0x56f04)) return false;
    void* game=field<void*>(layer,0x7d4);
    if (!game) return false;
    auto** begin=field<void**>(game,0x264c);auto** end=field<void**>(game,0x2650);
    if (!begin || end<begin || end-begin>256) return false;
    for(auto** at=begin;at!=end;++at) if(*at && field<uint16_t>(*at,0x328)==30104 && field<void*>(*at,0x400)==stats) {
        tick=field<uint32_t>(game,0x4b48);return true;
    }
    return false;
}
static void __fastcall practiceSetHealth(void* stats, void*, int value) {
    uint32_t contestTick=0;
    if (contestDamageStats(stats,contestTick)) {
        const int current=readStat(stats,0xe0)^0x1234;
        if (current>0 && value<current) {QqtContest::Record(contestTick,uint32_t(current)-uint32_t(value));return;}
    }
    // Keep the real HP intact. Disabling protection immediately restores
    // ordinary damage, rather than leaving an inflated HP value behind.
    if (practiceInfinite && practiceStats(stats, false)) {
        const int current = readStat(stats, 0xe0) ^ 0x1234;
        using Maximum = int (__thiscall*)(void*);
        const int maximum = native<Maximum>(field<uintptr_t>(field<void*>(stats, 0), 0x18))(stats);
        if (qqt_practice_health::blocksSet(current, value, maximum)) return;
    }
    native<OneArg>(0x5aac41)(stats, value);
}
static void __fastcall practiceAddHealth(void* stats, void*, int value) {
    uint32_t contestTick=0;
    if (value<0 && contestDamageStats(stats,contestTick)) {QqtContest::Record(contestTick,uint32_t(-int64_t(value)));return;}
    if (practiceInfinite && practiceStats(stats, false)) {
        const int current = readStat(stats, 0xe0) ^ 0x1234;
        using Maximum = int (__thiscall*)(void*);
        const int maximum = native<Maximum>(field<uintptr_t>(field<void*>(stats, 0), 0x18))(stats);
        if (qqt_practice_health::blocksAdd(current, value, maximum)) return;
    }
    native<OneArg>(0x5aac9e)(stats, value);
}
static void __fastcall practiceSubtractHealth(void* stats, void*, int value) {
    uint32_t contestTick=0;
    if (value>0 && contestDamageStats(stats,contestTick)) {QqtContest::Record(contestTick,uint32_t(value));return;}
    if (practiceInfinite && practiceStats(stats, false)) {
        const int current = readStat(stats, 0xe0) ^ 0x1234;
        using Maximum = int (__thiscall*)(void*);
        const int maximum = native<Maximum>(field<uintptr_t>(field<void*>(stats, 0), 0x18))(stats);
        if (qqt_practice_health::blocksSubtract(current, value, maximum)) return;
    }
    native<OneArg>(0x5aad4e)(stats, value);
}
static int __fastcall practiceBubbleCapacity(void* stats, void*) {
    using Capacity = int (__thiscall*)(void*);
    const int remaining = native<Capacity>(0x5aab3b)(stats);
    // Preserve the native temporary placement lock and the outer controller's
    // death/petrification checks. Active bubble accounting remains unchanged.
    if (practiceBubbles && practiceStats(stats, true) && readStat(stats, 0x28c) <= 0)
        return std::max(remaining, 1);
    return remaining;
}
static int __fastcall practiceBubblePower(void* stats, void*) {
    // 0x6085D8 stores this WORD into bubble+0x1E and 5D476F returns radius-1
    // for a full ray, so the value that yields a one-cell cross is 2.
    if (practiceOneCross && practiceStats(stats, true)) return 2;
    using Power = int(__thiscall*)(void*);
    return native<Power>(0x5aa309)(stats);
}
// Bounded diagnostic: proves on a real pop whether the one-cross radius clamp
// reached the bubble and what the native field held before it.
static unsigned practiceCrossTraces = 0;
static unsigned practiceCrossSkips = 0;
static void __fastcall practiceBuildExplosion(void* container, void*, void* bubble, int mode) {
    using Build = void(__thiscall*)(void*, void*, int);
    void* game = currentGame();
    void* player = practiceExtraScene(game) ? field<void*>(game, 0x4b34) : nullptr;
    // Only ordinary player bubbles are governed by the one-cell option.
    // Native map weapons 13/14 and NPC skills retain their own geometry.
    const bool clamp = practiceOneCross && player && bubble &&
        field<uint16_t>(bubble, 0x1c) == field<uint16_t>(player, 0x328) &&
        qqt_bubble_fallback::ordinaryStyle(field<uint32_t>(bubble, 4));
    if (clamp) {
        // 5D476F tail (Root-measured, matches this image):
        //   5D491B mov ax,[ebp-4] / 5D4920 cmp ax,[ebp-18] / 5D4924 jb 5D492D
        //   5D4926 mov eax,[ebp-18] / 5D4929 dec eax / 5D492A mov [ebp-4],eax
        //   5D492D mov ax,[ebp-4]; ret 8
        // A ray that walks every cell returns radius-1, so the word at +1E is
        // "arm cells + 1": radius 1 = centre only (the v10/v11 behaviour the
        // user saw), radius 2 = centre + one cell per direction = 5 cells.
        // Damage DWORD+20 and the native 13/14 paths stay untouched.
        const uint16_t before = field<uint16_t>(bubble, 0x1e);
        // Read-only context for the retest; no ABI write on the scene object.
        void* scene = container ? field<void*>(container, 0x44) : nullptr;
        const uint32_t boundRows = scene ? field<uint32_t>(scene, 0x3b7c) : 0;
        const uint32_t boundCols = scene ? field<uint32_t>(scene, 0x3b78) : 0;
        const uint32_t mapCols = *reinterpret_cast<const uint32_t*>(0x7f4938);
        const uint32_t mapRows = *reinterpret_cast<const uint32_t*>(0x7f493c);
        // Log every hit (bounded), including an already-correct radius: the
        // power getter also returns the one-cross value, so a log gated on
        // "radius changed" would never prove the clamp ran on a real pop.
        if (practiceCrossTraces < 24) {
            ++practiceCrossTraces;
            practiceTracef("one-cross hit radius=%u owner=%u style=%08x cell=%u,%u "
                           "cellb=%u,%u bounds=%u,%u map=%u,%u mode=%d\n",
                           unsigned(before), unsigned(field<uint16_t>(bubble, 0x1c)),
                           field<uint32_t>(bubble, 4), unsigned(field<uint16_t>(bubble, 0x28)),
                           unsigned(field<uint16_t>(bubble, 0x2a)),
                           unsigned(field<unsigned char>(bubble, 0x28)),
                           unsigned(field<unsigned char>(bubble, 0x2a)),
                           boundRows, boundCols, mapRows, mapCols, mode);
        }
        if (before != 2) field<uint16_t>(bubble, 0x1e) = 2;
        native<Build>(0x5d434c)(container, bubble, mode);
        field<uint16_t>(bubble, 0x1e) = before;
        return;
    }
    // Bounded: distinguish "clamp never reached this bubble" from "geometry is
    // not driven by +1E" when the option is on and a real pop happens.
    if (practiceOneCross && bubble && player && practiceCrossSkips < 8) {
        ++practiceCrossSkips;
        practiceTracef("one-cross skip owner=%u player=%u style=%08x\n",
                       unsigned(field<uint16_t>(bubble, 0x1c)),
                       unsigned(field<uint16_t>(player, 0x328)), field<uint32_t>(bubble, 4));
    }
    native<Build>(0x5d434c)(container, bubble, mode);
}
static void __thiscall practiceBrickHit(void* brick, int type, int) {
    // Exact mirror of Client.exe 5EF322 (real brick class 7A369C vtable+0x48),
    // the hit entry reached from the explosion cell damage pass (5D8D93 ->
    // 5D8E00/5D8ED5 and the direct calls at 6140CE..61AC4F):
    //   if (type != 1) return;                    // 1 = bubble explosion
    //   if (brick+0x0C == 2) return;              // already collapsing
    //   if (descriptor+0x0C < 0) return;          // hard/indestructible wall
    //   vtable[0x40]();                           // 5EF2CF collapse
    // 5EF2CF sets brick+0x0C = 2 and brick+0x28 = 500 and builds the native
    // collapse object; tick 5EEE71 state 2 removes the object from the real
    // grid through 5D855A when the timer expires. No texture is hidden here.
    if (type != 1 || !brick) return;
    if (field<int>(brick, 0x0c) == 2) return;
    void* descriptor = field<void*>(brick, 0x14);
    if (!descriptor) return;
    const int32_t durability = field<int32_t>(descriptor, 0x0c);
    const bool hardBreak = durability < 0 && practiceHardChain && practiceBreakHard &&
        practiceExtraScene(currentGame());
    if (durability < 0 && !hardBreak) return;
    using Collapse = void(__thiscall*)(void*);
    native<Collapse>(field<uintptr_t>(field<void*>(brick, 0), 0x40))(brick);
    if (hardBreak)
        practiceTracef("hard-brick-collapse durability=%d row=%d col=%d\n",
                       static_cast<int>(durability), static_cast<int>(field<int16_t>(brick, 0x08)),
                       static_cast<int>(field<int16_t>(brick, 0x0a)));
}
static unsigned char __fastcall practiceBrickDestroyable(void* brick, void*) {
    // Original 5EF264 is exactly descriptor+0C >= 0. The ray walker uses
    // this predicate to INCLUDE a blocking cell once, then stop the ray;
    // changing the pass-through predicate (+30) would incorrectly pierce it.
    void* descriptor = brick ? field<void*>(brick, 0x14) : nullptr;
    if (!descriptor) return 0;
    if (field<int32_t>(descriptor, 0x0c) >= 0) return 1;
    return practiceBreakHard && practiceExtraScene(currentGame()) ? 1 : 0;
}
static void installPracticeExtras() {
    const unsigned char getters[] = {0xa1,0x38,0x49,0x7f,0,0xc3,0xa1,0x3c,0x49,0x7f,0,0xc3};
    if (!std::memcmp(reinterpret_cast<const void*>(0x5e801b), QqtAdventureRegions::advanceSignature,
                     sizeof(QqtAdventureRegions::advanceSignature)) &&
        !std::memcmp(reinterpret_cast<const void*>(0x5c378f), getters, sizeof(getters)))
        practiceExtraInstalled |= 1u;
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    qqt_practice_latency::Transaction transaction(image);
    bool valid = transaction.pointer(0x7a1b7c + 0x20, 0x5aa309,
                                     reinterpret_cast<uintptr_t>(&practiceBubblePower));
    for (uintptr_t call : {0x5d411bu, 0x5d4224u, 0x5d4327u})
        valid = transaction.branch(call, 0x5d434c, reinterpret_cast<uintptr_t>(&practiceBuildExplosion)) && valid;
    if (valid && transaction.commit()) practiceExtraInstalled |= 2u;
    const unsigned char destroyable[] = {0x8b,0x41,0x14,0x33,0xc9,0x39,0x48,0x0c,
                                        0x0f,0x9d,0xc1,0x8a,0xc1,0xc3};
    bool rayIncludesHard = false;
    const auto* original = image.at(0x5ef264, sizeof(destroyable));
    if (original && !std::memcmp(original, destroyable, sizeof(destroyable))) {
        unsigned char branch[5] = {0xe9};
        const uint32_t relative = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(&practiceBrickDestroyable) -
                                                       0x5ef264 - 5);
        std::memcpy(branch + 1, &relative, 4);
        qqt_practice_latency::Transaction hardTransaction(image);
        if (hardTransaction.bytes(0x5ef264, destroyable, branch, sizeof(branch)) && hardTransaction.commit())
            rayIncludesHard = true;
    }
    // The real hit entry is separate from the predicate: 5EF322 carries its own
    // inline `descriptor+0x0C < 0` guard and is also called directly, so the
    // function body is redirected instead of the vtable slot. Validate the
    // whole 30-byte body before replacing its first five bytes.
    const unsigned char hitEntry[] = {0x83,0x7c,0x24,0x04,0x01,0x75,0x14,0x83,0x79,0x0c,0x02,0x74,0x0e,
                                      0x8b,0x41,0x14,0x83,0x78,0x0c,0x00,0x7c,0x05,0x8b,0x01,0xff,
                                      0x50,0x40,0xc2,0x08,0x00};
    const auto* hitOriginal = image.at(0x5ef322, sizeof(hitEntry));
    if (rayIncludesHard && hitOriginal &&
        !std::memcmp(hitOriginal, hitEntry, sizeof(hitEntry))) {
        unsigned char branch[5] = {0xe9};
        const uint32_t relative = static_cast<uint32_t>(reinterpret_cast<uintptr_t>(&practiceBrickHit) -
                                                       0x5ef322 - 5);
        std::memcpy(branch + 1, &relative, 4);
        qqt_practice_latency::Transaction hitTransaction(image);
        if (hitTransaction.bytes(0x5ef322, hitEntry, branch, sizeof(branch)) && hitTransaction.commit()) {
            practiceHardChain = true;
            practiceExtraInstalled |= 4u;
        }
    }
}
static void __fastcall practiceActivation(void* state, void*) {
    if (inPractice() && practiceAdventure) {
        native<NoArgs>(0x5d341a)(state);
        return;
    }
    native<NoArgs>(0x5d33ab)(state);
}
static void __fastcall practiceTutorialHUD(void* hud, void*) {
    // The legacy free-practice task card is drawn after the Python UI. Its
    // fixed "defeat 20 monsters" objective does not apply to open practice.
    if (!inPractice()) native<NoArgs>(0x5eeb8e)(hud);
}
struct PlainCharacter {
    void* source = nullptr;
    void* sprite = nullptr;
    unsigned role = 0;
    DWORD drawn = 0;
};
static PlainCharacter plain[8];
struct PendingPetrification {
    void* state = nullptr;
    void* player = nullptr;
    DWORD due = 0;
    int map = 0;
};
static PendingPetrification pendingPetrification[8];
static void* bossDeathDispatchGame = nullptr;
static DWORD bossDeathDispatchEpoch = 0;

static bool bossDeathDispatchActive(void* game) {
    return game && game == bossDeathDispatchGame &&
        field<void*>(clientLayer(), 0x7d4) == game &&
        field<DWORD>(game, 0x10) == bossDeathDispatchEpoch;
}

static void clear(PlainCharacter& entry) {
    if (entry.sprite) {
        native<NoArgs>(0x4247b0)(entry.sprite);
        HeapFree(GetProcessHeap(), 0, entry.sprite);
    }
    entry = {};
}
#include "../qqt-features/plain_character_cache.h"
static void* playerForSprite(void* sprite, int mode) {
    auto* layer = static_cast<unsigned char*>(clientLayer());
    void* game = field<void*>(layer, 0x7d4);
    if (!game) return nullptr;
    void* local = field<void*>(game, 0x4b34);
    if (mode == 1) return local && field<void*>(local, 0x31c) == sprite ? local : nullptr;
    if (mode == 3 && !local) return nullptr;
    auto** begin = field<void**>(game, 0x264c);
    auto** end = field<void**>(game, 0x2650);
    if (!begin || end < begin || end - begin > 256) return nullptr;
    for (auto** at = begin; at != end; ++at) {
        void* player = *at;
        if (!player || field<void*>(player, 0x31c) != sprite) continue;
        // Free-practice dummies use IDs around 1000, so an ID threshold would
        // incorrectly classify them as people. Match the actual start roster.
        if (isRoomPlayer(layer, player) && qqt_appearance::hidesPlayer(mode, player == local))
            return player;
    }
    return nullptr;
}

static void* playerForPetrifyState(void* state) {
    void* game = field<void*>(clientLayer(), 0x7d4);
    if (!game) return nullptr;
    auto** begin = field<void**>(game, 0x264c);
    auto** end = field<void**>(game, 0x2650);
    if (!begin || end < begin || end - begin > 256) return nullptr;
    for (auto** at = begin; at != end; ++at) {
        void* player = *at;
        if (player && field<void*>(player, 0x36c) == state) return player;
    }
    return nullptr;
}

static bool shelterCell(int map, int row, int col) {
    // These are the cells whose installed map elements declare canHide=1.
    // Town 11 has the central pavilion. Pig 10 has the four outer shelters
    // and the five-cell central shelter. Town 12 contains no hiding element.
    if (map == 211) return row == 6 && col == 7;
    if (map != 910) return false;
    return (row == 1 && (col == 1 || col == 13)) ||
           (row == 6 && col >= 6 && col <= 8) ||
           (row == 7 && col == 7) ||
           (row == 11 && (col == 1 || col == 13));
}

static int gridCell(int pixel) {
    return pixel >= 0 ? pixel / 40 : -1;
}

static bool shelteredHalfBody(void* player, int map) {
    void* sprite = player ? field<void*>(player, 0x31c) : nullptr;
    if (!sprite) return false;
    const int x = field<int>(sprite, 0x260);
    const int y = field<int>(sprite, 0x264);
    // The native character shadow is narrower than one 40px collision cell.
    // Immunity requires that it actually straddle a cell edge and overlap a
    // canHide shelter cell; being wholly inside either cell is not enough.
    const int left = gridCell(x - 9), right = gridCell(x + 9);
    const int top = gridCell(y - 7), bottom = gridCell(y + 7);
    if (left == right && top == bottom) return false;
    bool shelter = false, outside = false;
    for (int row = top; row <= bottom; ++row) {
        for (int col = left; col <= right; ++col) {
            if (shelterCell(map, row, col)) shelter = true;
            else outside = true;
        }
    }
    return shelter && outside;
}

static void __fastcall queuePetrification(void* state, void*) {
    void* current=field<void*>(clientLayer(),0x7d4);
    if(QqtPetrificationNative::Current(clientLayer(),current))return;
    void* player = playerForPetrifyState(state);
    if (!player) {
        native<PetrifyState>(0x5c0a9f)(state);
        return;
    }
    DWORD due = GetTickCount() + 3000;
    int map = field<int>(clientLayer(), 0x12);
    for (auto& entry : pendingPetrification) {
        if (entry.state == state) {
            entry.player = player;
            entry.due = due;
            entry.map = map;
            return;
        }
    }
    for (auto& entry : pendingPetrification) {
        if (!entry.state) {
            entry = {state, player, due, map};
            ++petrificationDelayed;
            return;
        }
    }
    // A room has at most eight players, so this is only a corruption guard.
    native<PetrifyState>(0x5c0a9f)(state);
}

static void processPetrification() {
    if (!petrificationInstalled) return;
    void* current=field<void*>(clientLayer(),0x7d4);
    if(QqtPetrificationNative::Current(clientLayer(),current)) {
        for(auto& pending:pendingPetrification)pending={};
        return;
    }
    DWORD now = GetTickCount();
    int map = field<int>(clientLayer(), 0x12);
    for (auto& entry : pendingPetrification) {
        if (!entry.state || static_cast<LONG>(now - entry.due) < 0) continue;
        PendingPetrification ready = entry;
        entry = {};
        void* player = playerForPetrifyState(ready.state);
        if (!player || player != ready.player || map != ready.map) continue;
        if (shelteredHalfBody(player, map)) {
            ++petrificationImmune;
            continue;
        }
        native<PetrifyState>(0x5c0a9f)(ready.state);
    }
}

static void clearBossPetrification(void* game) {
    QqtPetrificationNative::Cancel(clientLayer(),game,supported&&petrificationInstalled);
    for (auto& pending : pendingPetrification) pending = {};
    void* layer = clientLayer();
    auto** begin = field<void**>(game, 0x264c);
    auto** end = field<void**>(game, 0x2650);
    if (!begin || end < begin || end - begin > 256) return;
    for (auto** at = begin; at != end; ++at) {
        void* player = *at;
        if (!player || !isRoomPlayer(layer, player)) continue;
        void* sprite = field<void*>(player, 0x31c);
        void* state = field<void*>(player, 0x36c);
        if (sprite && state && field<int>(sprite, 0x268) == 3)
            if(QqtPetrificationNative::Status(player)==11)native<NoArgs>(0x5acc39)(player);
    }
}
#include "../qqt-features/boss_presentation.h"
#include "../qqt-features/jie_prince_ai.h"
#include "../qqt-features/little_shrimp_role.h"

static void __fastcall competitiveBossDeath(void* receiver, void*, int schema, short* body) {
    QqtBossPresentation::rememberDeath(receiver, schema, body, clientLayer());
    // Freeze the same (NPC type, original ClientTime) before native removal;
    // duplicates retain the first immutable cut. Original dispatch stays intact.
    if (supported && QqtTeamSteps::installed && receiver)
        QqtTeamStepsNative::Death(clientLayer(),field<void*>(receiver,4),true,schema,body,
            native<QqtTeamStepsNative::Lookup>(0x5a287f));
    void* game = nullptr;
    if (isCompetitiveBossDeath(receiver, schema, body, &game)) {
        QqtGoldenPrinceNative::prepareDeath(game, body);
        if (QqtJiePrinceNative::scope(game)) {
            if (QqtJiePrinceNative::round.dead) return;
            QqtJiePrinceNative::round.deathCell = QqtJiePrinceNative::cellAt(
                game, QqtJiePrinceNative::read<int16_t>(body, 6), QqtJiePrinceNative::read<int16_t>(body, 8));
        }
        qqt_workbook_dispatch::cancel(game);
        bossDeathDispatchGame = game;
        bossDeathDispatchEpoch = field<DWORD>(game, 0x10);
        clearBossSceneItems(game);
        clearBossPetrification(game);
    }
    const auto boss = game ? static_cast<uint16_t>(body[0]) : uint16_t(0);
    native<BossDeathHandler>(0x606606)(receiver, schema, body);
    if (game) QqtJiePrinceNative::afterDeath(game, boss);
    if (game) QqtGoldenPrinceNative::afterDeath(game, boss);
}

#include "../qqt-features/workbook_dispatch_boundaries.h"

static bool activityVisible(uint32_t id,uint8_t row,uint8_t col) {
    void* game=field<void*>(clientLayer(),0x7d4);
    if(!game)return false;
    using Lookup=void* (__thiscall*)(void*,int,int);
    void* cell=native<Lookup>(0x5d9b59)(static_cast<unsigned char*>(game)+0x2220,int(row),int(col));
    if(!cell)return false;
    auto** begin=field<void**>(cell,4);auto** end=field<void**>(cell,8);
    if(!begin||!end||end<begin||end-begin>64)return false;
    for(auto** p=begin;p!=end;++p)if(*p&&field<uint32_t>(*p,0xc)==id&&field<uint8_t>(*p,0x18)==1)return true;
    return false;
}
#include "../qqt-features/activity_carrier.h"
static DWORD activityCarrierClock=0;
static bool activityCarrierCreate(void* game,const qqt_activity_pickups::Item& item) {
    // Use the established large-map permanent-pickup ABI, not the 15x13 bird.
    // Failed creation may retry the same authorized item, never re-roll it.
    auto* world=static_cast<unsigned char*>(game)+0x1310;
    using CellValue=unsigned (__thiscall*)(void*,int,int);
    using CellList=void* (__thiscall*)(void*,int,int);
    const auto tile=native<CellValue>(0x5d865c);
    if(tile(world+0xe78,item.row,item.col)||tile(world+0xe2c,item.row,item.col))return false;
    if(void* bombs=native<CellList>(0x5d3bd3)(world+0xf40,item.row,item.col)) {
        if(field<void**>(bombs,4)!=field<void**>(bombs,8))return false;
    }
    auto* manager=world+0xf10;
    if(void* cell=native<CellList>(0x5d9b59)(manager,item.row,item.col)) {
        if(!qqt_activity_pickups::allowsActivityLanding(field<void**>(cell,4),field<void**>(cell,8)))return false;
    }
    void* object=activitySceneFactory(nullptr,nullptr,item.id,12);
    if(!object)return false;
    native<void (__thiscall*)(void*,short,short)>(0x5cce0a)(object,short(item.row),short(item.col));
    native<void (__thiscall*)(void*,void*)>(0x5d9a79)(manager,object);
    native<void (__thiscall*)(void*,void*,short,short,int,int)>(0x5d9bbf)(manager,object,short(item.row),short(item.col),400,0);
    return true;
}
static void activitySceneTick(void* game) {
    QqtPickupDiagnostics::flush(GetTickCount());
    auto& state=qqt_activity_carrier::state;
    qqt_activity_pickups::carrierReservation=[](uint32_t id,unsigned row,unsigned col) {
        const auto& current=qqt_activity_carrier::state;return current.game==id&&current.reserved(row,col);
    };
    if(!supported||!activityFactoryInstalled||!activityRecycleInstalled||inPractice()||!game||game!=field<void*>(clientLayer(),0x7d4)||field<int>(game,8)!=1) {
        state.reset();activityCarrierClock=0;return;
    }
    const uint32_t id=field<uint32_t>(game,0x14);
    const DWORD now=GetTickCount();
    if(state.game!=id){state.reset(id);activityCarrierClock=now;}
    const DWORD delta=DWORD(now-activityCarrierClock);activityCarrierClock=now;
    state.advance(delta,[game](const qqt_activity_pickups::Item& item){return activityCarrierCreate(game,item);});
    qqt_activity_pickups::Batch batch;
    const int columns=field<int>(static_cast<unsigned char*>(game)+0x2220,0x14);
    const int worldWidth=columns>0&&columns<=256?columns*40:600;
    for(unsigned priority:{0U,1U,2U})
        for(bool ground:{true,false})
            while(qqt_activity_pickups::take(id,batch,ground,priority))state.enqueue(batch,worldWidth);
    void* local=field<void*>(game,0x4b34);
    if(local) {
        const auto player=field<uint16_t>(local,0x328);
        qqt_activity_pickups::reportLandings(id,player,now,&activityVisible,activitySendCommand);
        // Walking can stop while the first request is still inside the
        // server's landing delay. Retry through the same native action and
        // collision checks while the player remains on that physical item.
        const int row=int(field<float>(local,0x33c))/40,col=int(field<float>(local,0x338))/40;
        for(const auto& attempt:qqt_activity_pickups::attempts) {
            if(attempt.game==id&&attempt.player==player&&attempt.y/40==row&&attempt.x/40==col&&
               DWORD(now-attempt.sent)>=qqt_activity_pickups::pickupRetryMS&&activityVisible(attempt.id,uint8_t(row),uint8_t(col))) {
                // A delayed activity acknowledgement is another synthetic
                // retry, so placed slow fields retain their grid-entry rule.
                QqtCompetitiveContacts::retryPickup(game,local,&bossPickupOnWalk);
                break;
            }
        }
        // A first walk callback can stop at an unlanded/blocked head before
        // it creates any Attempt. Keep real activity objects eligible for a
        // later native check even while their collector remains stationary.
        using Cell=void* (__thiscall*)(void*,int,int);
        void* cell=native<Cell>(0x5d9b59)(static_cast<unsigned char*>(game)+0x2220,row,col);
        auto** begin=cell?field<void**>(cell,4):nullptr;
        auto** end=cell?field<void**>(cell,8):nullptr;
        if(begin&&end&&end>=begin&&end-begin<=64)
            for(auto** at=begin;at!=end;++at)if(*at&&field<uint8_t>(*at,0x18)==1&&
                (qqt_activity_pickups::material(field<uint32_t>(*at,0xc))||
                 qqt_activity_pickups::managedPetCard(id,field<uint32_t>(*at,0xc)))) {
                QqtCompetitiveContacts::standingPickup(game,local,&bossPickupOnWalk);
                break;
            }
    }
}
static std::string activityCarrierViewText() {
    void* layer=clientLayer();void* game=supported?field<void*>(layer,0x7d4):nullptr;
    const auto& state=qqt_activity_carrier::state;
    if(!game||field<int>(game,8)!=1||field<uint32_t>(game,0x14)!=state.game)return {};
    // The same camera offsets used by the native name/object renderer.
    const int cameraX=field<int>(layer,0x56fec),cameraY=field<int>(layer,0x56ff0);
    std::string text;unsigned slot=0;
    for(const auto& f:state.flights) {
        if(f.batch.ground||f.age>=f.duration())continue;
        const int x=f.x()-cameraX-81,y=f.y()-cameraY-53;
        if(x>=600||x+163<=0||y>=520||y+106<=0)continue;
        if(!text.empty())text+='|';
        text+=std::to_string(slot++)+","+std::to_string(f.frame())+","+std::to_string(x)+","+std::to_string(y);
    }
    return text;
}
static PyObject* activityCarrierView(PyObject*,PyObject*) {
    const auto text=activityCarrierViewText();return buildValue("s",text.c_str());
}

static unsigned char __fastcall bossPeriodicItemDispatch(void* dispatcher, void*) {
    // This exact call site passes the scene dispatcher at game+0x4418.
    // Once the Boss dies, the native 30-second queue must not launch a new bird.
    void* game = static_cast<unsigned char*>(dispatcher) - 0x4418;
    if (qqt_workbook_dispatch::current(game)) return qqt_workbook_dispatch::ready(dispatcher);
    if (qqt_workbook_dispatch::missingRequiredBoundary(game)) return 0;
    if (bossDeathDispatchActive(game)) return 0;
    return qqt_workbook_dispatch::ready(dispatcher);
}

static unsigned char __fastcall footballDispatchReady(void* timer, void*) {
    // Rule 2 calls this timer before its local 0x10E1 producer builds a wave.
    // The timer is embedded at game+0x2668; stop new local waves after Boss death.
    void* game = static_cast<unsigned char*>(timer) - 0x2668;
    if (bossDeathDispatchActive(game)) {
        void* rule = field<void*>(game, 0x4ea4);
        if (rule && qqt_football::isFootballMap(field<unsigned>(game, 0x18), field<int>(rule, 8)))
            return 0;
    }
    return native<unsigned char (__thiscall*)(void*)>(0x5e17c5)(timer);
}

#include "../qqt-features/pickup_caps_native.h"
static void __fastcall bossPeriodicItemReceived(void* receiver, void*, int schema, short* body) {
    void* activityGame=receiver ? field<void*>(receiver,4) : nullptr;
    if (schema==0x0fae && activityGame && activityGame==field<void*>(clientLayer(),0x7d4) &&
        qqt_activity_pickups::dispatch(field<uint32_t>(activityGame,0x14),body)) return;
    if (qqt_workbook_dispatch::receive(receiver, schema, body)) return;
    void* game = receiver ? field<void*>(receiver, 4) : nullptr;
    if (schema == 0x0fae && qqt_workbook_dispatch::missingRequiredBoundary(game)) return;
    if (schema == 0x0fae && bossDeathDispatchActive(game)) return;
    native<ItemDispatchHandler>(0x603f01)(receiver, schema, body);
}

static void __fastcall footballDispatchReceived(void* receiver, void*, int schema, short* body) {
    void* game = receiver ? field<void*>(receiver, 4) : nullptr;
    // 0x10E1 creates each falling football wave; discard waves dispatched after Boss death.
    if (schema == 0x10e1 && bossDeathDispatchActive(game)) {
        void* rule = field<void*>(game, 0x4ea4);
        if (rule && qqt_football::isFootballMap(field<unsigned>(game, 0x18), field<int>(rule, 8)))
            return;
    }
    native<ItemDispatchHandler>(0x6018a7)(receiver, schema, body);
}

static void drawStoneCloth(void* sprite) {
    // Part 13 action 3 is a complete stone figure. Draw that live component
    // alone so the base body's sit/cry action and equipped parts cannot leak
    // through. The real sprite's state machine resets the component on every
    // normal -> stone transition. The shared adapter provides a resource-only
    // fallback when that live component is unavailable.
    QqtPetrificationNative::DrawStone(sprite);
}

#define QQT_APPEARANCE_LAYER clientLayer()
#include "../qqt-features/appearance_matrix_render.h"
#undef QQT_APPEARANCE_LAYER
#include "turn_draw_position.h"
static void __fastcall drawCharacter(void* sprite, void*) {
    processPetrification();
    if (QqtGoldenPrinceNative::hideSprite(sprite)) return;
    if (QqtBossPresentation::drawActor(sprite)) return;
    if(QqtPetrificationNative::Frozen(sprite)) {drawStoneCloth(sprite);return;}
    const int originalX = field<int>(sprite, 0x260);
    const int originalY = field<int>(sprite, 0x264);
    int delayedX = originalX, delayedY = originalY;
    const bool cornerScene = realSecondaryCornerInstalled && real_turn::state().scene &&
        realAdventureRetryGame(real_turn::field<void*>(0x80724c));
    const bool routeDelayed = (realSecondaryRoutesInstalled || cornerScene) &&
        real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite), &delayedX, &delayedY, cornerScene);
    bool delayed = routeDelayed;
    if (!delayed) delayed = delayedNPCPosition(sprite, delayedX, delayedY);
    qqt_remote_draw::ScopedPosition routePosition(sprite,
        native<qqt_remote_draw::SetPosition>(0x424990), routeDelayed,
        originalX,originalY,delayedX,delayedY);
    if (delayed) {
        field<int>(sprite, 0x260) = delayedX;
        field<int>(sprite, 0x264) = delayedY;
    }
    const bool stone = field<int>(sprite, 0x268) == 3;
    if (stone) {
        drawStoneCloth(sprite);
        if (delayed) {
            field<int>(sprite, 0x260) = originalX;
            field<int>(sprite, 0x264) = originalY;
        }
        return;
    }
    if(drawMatrixCharacter(sprite)){
        if(delayed){field<int>(sprite,0x260)=originalX;field<int>(sprite,0x264)=originalY;}
        return;
    }
    if (appearanceMatrixEnabled || !appearance) {
        native<NoArgs>(originalDrawAddress())(sprite);
        if (delayed) {
            field<int>(sprite, 0x260) = originalX;
            field<int>(sprite, 0x264) = originalY;
        }
        return;
    }
    void* player = playerForSprite(sprite, appearance);
    if (!player) {
        native<NoArgs>(originalDrawAddress())(sprite);
        if (delayed) {
            field<int>(sprite, 0x260) = originalX;
            field<int>(sprite, 0x264) = originalY;
        }
        return;
    }
    const unsigned role = field<unsigned>(sprite, 0x258);
    PlainCharacter* entry = findPlainCharacter(sprite, role);
    DWORD now = GetTickCount();
    if (!entry) {
        entry = &plain[0];
        for (auto& item : plain) {
            if (!item.sprite) { entry = &item; break; }
            if (now - item.drawn > now - entry->drawn) entry = &item;
        }
        clear(*entry);
        void* copy = HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, 0x330);
        if (!copy) {
            native<NoArgs>(originalDrawAddress())(sprite);
            if (delayed) {
                field<int>(sprite, 0x260) = originalX;
                field<int>(sprite, 0x264) = originalY;
            }
            return;
        }
        native<Constructor>(0x424460)(copy, role, field<unsigned>(sprite, 0x25c));
        *entry = {sprite, copy, role, now};
    }
    void* copy = entry->sprite;
    native<TwoArgs>(0x424a60)(copy, field<int>(sprite, 0x268), -1);
    native<OneArg>(0x424eb0)(copy, field<int>(sprite, 0x26c));
    native<TwoArgs>(0x424990)(copy, field<int>(sprite, 0x260), field<int>(sprite, 0x264));
    native<TwoArgs>(0x424f80)(copy, field<int>(sprite, 0x324), field<int>(sprite, 0x328));
    native<OneArg>(0x425020)(copy, static_cast<int>(std::min<DWORD>(now - entry->drawn, 100)));
    entry->drawn = now;
    ++hiddenDraws;

    // Competitive objectives replace part 0 through CPlayerData::SetCarry
    // (0x5aa4ec); 0xff means that no objective is carried. Borrow only that
    // live component for this draw. The clone keeps every other base part, so
    // hats, clothes, wings and other cosmetic equipment remain hidden.
    void*& cloneObjective = field<void*>(copy, 0x278);
    void* baseObjective = cloneObjective;
    void* stats = field<void*>(player, 0x400);
    void* liveObjective = field<void*>(sprite, 0x278);
    if (stats && field<unsigned char>(stats, 0x2b0) != 0xff && liveObjective)
        cloneObjective = liveObjective;
    native<NoArgs>(originalDrawAddress())(copy);
    cloneObjective = baseObjective;
    if (delayed) {
        field<int>(sprite, 0x260) = originalX;
        field<int>(sprite, 0x264) = originalY;
    }
}
static PyObject* setAppearance(PyObject*, PyObject* args) {
    int mode = 0;
    if (!parse(args, "i", &mode)) return nullptr;
    if (!supported || !drawInstalled || !bubbleAppearanceInstalled || mode < 0 || mode > qqt_appearance::lastMode)
        return integer(0);
    appearance = mode;
    if(appearanceMatrixEnabled){appearanceMatrix.migrate(mode);saveAppearanceMatrix();}
    if (settingsPath[0]) {
        wchar_t value[] = {static_cast<wchar_t>(L'0' + mode), 0};
        WritePrivateProfileStringW(L"appearance", L"hide", value, settingsPath);
    }
    return integer(1);
}
static PyObject* appearanceMode(PyObject*, PyObject*) { return integer(appearance); }
static int loadAppearancePreference() {
    return qqt_appearance::savedMode(GetPrivateProfileIntW(L"appearance", L"hide", 0, settingsPath));
}
static bool selectPracticeMap(int map) {
    auto* section = reinterpret_cast<unsigned char*>(GetModuleHandleW(L"QQTSection.dll"));
    if (!section) return false;
    const unsigned char instruction[] = {0xc7,0x85,0x40,0xfa,0xff,0xff};
    if (memcmp(section + 0x1c7c5, instruction, sizeof(instruction))) return false;
    return writeCode(section + 0x1c7cb, &map, 4);
}
static PyObject* practiceMap(PyObject*, PyObject* args) {
    int map = 0;
    if (!parse(args, "i", &map)) return nullptr;
    if (!supported || !practiceInstalled || map < 1 || map > 65535) return integer(0);
    qqt_practice::Recipe recipe;
    if (!qqt_practice::loadRecipe(static_cast<uint32_t>(map), recipe) || !selectPracticeMap(map)) return integer(0);
    practiceAdventure = false;
    practiceUnlockRegions = practiceOneCross = practiceBreakHard = false;
    practiceMonsterFrozen = practiceMonsterNoSkills = false;
    practiceBubblePositionCorrection = false;
    practiceBubbleCorrectionReset();
    practiceNativeRule = static_cast<int>(recipe.rule);
    practiceRecipe = recipe;
    practiceInfinite = false;
    practiceBubbles = false;
    practiceLatencyMs = 0;
    practiceLevel = 20;
    practiceDeathPlayer = nullptr;
    practiceItemPlayer = nullptr;
    practiceItemSyncedPlayer = nullptr;

    resetPseudoClient();
    resetPracticeStage();
    return integer(1);
}
static PyObject* practiceGenerationStatus(PyObject*, PyObject*) {
    const uint64_t generation = practiceSceneGeneration;
    const uint64_t session = pseudoSession.generation;
    // Keep this tuple separate from practice_scene_status(): low/high halves
    // avoid relying on Python 2.3 Py_BuildValue long-long support.
    return buildValue("(iiiiii)", static_cast<int>(generation & 0xffffffffU),
                      static_cast<int>(generation >> 32),
                      activeConstructedGame ? 1 : 0,
                      static_cast<int>(session & 0xffffffffU),
                      static_cast<int>(session >> 32),
                      static_cast<int>(pseudoSession.resets));
}
static PyObject* practiceCharacter(PyObject*, PyObject* args) {
    int role = 0;
    if (!parse(args, "i", &role)) return nullptr;
    if (!supported || !practiceInstalled || !qqt_practice::playableCharacter(role)) return integer(0);
    practiceRole = role;
    return integer(1);
}
static PyObject* practiceSetup(PyObject*, PyObject* args) {
    int map = 0, adventure = 0, level = 0, nativeRule = 0, objectiveCount = 0;
    int firstRow = 0, firstCol = 0, secondRow = 0, secondCol = 0;
    if (!parse(args, "iiii|iiiii", &map, &adventure, &level, &nativeRule,
        &objectiveCount, &firstRow, &firstCol, &secondRow, &secondCol)) return nullptr;
    if (!supported || !practiceInstalled || map < 1 || map > 65535 ||
        adventure < 0 || adventure > 1 || level < 1 || level > 40 ||
        (adventure && level > 30 && !QqtAdventureProgress::installed) ||
        (objectiveCount != 0 && objectiveCount != 2) ||
        firstRow < 0 || firstRow > 255 || firstCol < 0 || firstCol > 255 ||
        secondRow < 0 || secondRow > 255 || secondCol < 0 || secondCol > 255 ||
        (adventure && !practiceControlsInstalled) ||
        (adventure && nativeRule != 0) ||
        (!adventure && nativeRule != 0 &&
         (nativeRule < 1 || (nativeRule > 8 && nativeRule != 13)))) return integer(0);
    qqt_practice::Recipe recipe;
    if (!adventure && (!qqt_practice::loadRecipe(static_cast<uint32_t>(map), recipe) ||
        (nativeRule && recipe.rule != static_cast<unsigned>(nativeRule)))) return integer(0);
    if (!adventure && objectiveCount == 2 &&
        (recipe.objectiveCount != 2 || recipe.objectives[0] != firstRow || recipe.objectives[1] != firstCol ||
         recipe.objectives[2] != secondRow || recipe.objectives[3] != secondCol)) return integer(0);
    if (!selectPracticeMap(map)) return integer(0);
    practiceSectionRoleCapture();
    practicePositionNewSetup();
    practice_checkpoint::stopWatching();
    practiceAdventure = adventure != 0;
    practiceNativeRule = adventure ? 1 : static_cast<int>(recipe.rule);
    practiceRecipe = recipe;
    practiceLevel = level;
    practiceDeathPlayer = nullptr;
    practiceItemPlayer = nullptr;
    practiceItemSyncedPlayer = nullptr;
    // Options are enabled explicitly inside each adventure practice session.
    practiceUnlockRegions = practiceOneCross = practiceBreakHard = false;
    practiceMonsterFrozen = practiceMonsterNoSkills = false;
    practiceBubblePositionCorrection = false;
    practiceBubbleCorrectionReset();
    practiceInfinite = false;
    practiceBubbles = false;
    practiceLatencyMs = 0;

    resetPseudoClient();
    resetPracticeStage();
    return integer(1);
}
static PyObject* practiceStageStatus(PyObject*, PyObject*) {
    const bool active = inPractice() && practiceAdventure && practiceStageGame &&
        field<void*>(clientLayer(), 0x7d4) == practiceStageGame;
    return buildValue("(iiii)", active && practiceStageReady,
                      active ? practiceStageRemaining : 0,
                      active && practiceStageSawMonsters,
                      active && practiceStageEndSignalled);
}
static PyObject* practiceStatus(PyObject*, PyObject*) {
    const bool active = inPractice();
    practiceSectionRolePoll(active);
    if (!active) {
        practiceUnlockRegions = practiceOneCross = practiceBreakHard = false;
        practiceMonsterFrozen = practiceMonsterNoSkills = false;
        practiceBubblePositionCorrection = false;
        practiceBubbleCorrectionReset();
    }
    if (!active) practice_checkpoint::stopWatching();
    if (!active) activeConstructedGame = nullptr;
    if ((!active || !practiceAdventure) && practiceLatencyMs) {
        practiceLatencyMs = 0;
        resetPseudoClient();
    } else if (!active && (pseudoSession.active() || pseudoGame || pseudoHasState)) {
        resetPseudoClient();
    }
    return buildValue("(iiiiii)", active, active && practiceAdventure,
                      active && practiceInfinite, active && practiceBubbles,
                      active && practiceAdventure ? practiceLatencyMs : 0,
                      practiceLatencyInstalled);
}
static PyObject* practiceControl(PyObject*, PyObject* args) {
    int option = 0, enabled = 0;
    if (!parse(args, "ii", &option, &enabled)) return nullptr;
    if (!practiceControlsInstalled || !inPractice() || !practiceAdventure || practice_checkpoint::g_watchOnly ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle ||
        option < 0 || option > 1 || enabled < 0 || enabled > 1) return integer(0);
    const bool previous = option == 0 ? practiceInfinite : practiceBubbles;
    if (option == 0) practiceInfinite = enabled != 0;
    else practiceBubbles = enabled != 0;
    if (previous != (enabled != 0))
        practice_checkpoint::recordControl(field<void*>(clientLayer(), 0x7d4), option,
                                          static_cast<uint32_t>(enabled));
    return integer(1);
}
static PyObject* practiceLatency(PyObject*, PyObject* args) {
    int milliseconds = 0;
    if (!parse(args, "i", &milliseconds)) return nullptr;
    if (!practiceLatencyInstalled || !inPractice() || !practiceAdventure || practice_checkpoint::g_watchOnly ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle ||
        !qqt_practice_peer::validLatency(milliseconds)) return integer(0);
    if (milliseconds == practiceLatencyMs) return integer(1);
    // Deliver already-due host events before rebasing the delay, then clear
    // every object reference. A later latency never replays the old queue.

    flushPseudoClientQueues();
    resetPseudoClient();
    practiceLatencyMs = milliseconds;
    practice_checkpoint::recordControl(field<void*>(clientLayer(), 0x7d4), 2,
                                      static_cast<uint32_t>(milliseconds));
    return integer(1);
}
static PyObject* practiceExtraStatus(PyObject*, PyObject*) {
    const bool active = supported && inPractice() && practiceAdventure;
    return buildValue("(iiii)", active && practiceUnlockRegions, 0, 0,
                      static_cast<int>(practiceExtraInstalled & 1u));
}
static PyObject* practiceExtraControl(PyObject*, PyObject* args) {
    int option = 0, enabled = 0;
    if (!parse(args, "ii", &option, &enabled)) return nullptr;
    if (option != 0 || enabled < 0 || enabled > 1 ||
        !supported || !inPractice() || !practiceAdventure || practice_checkpoint::g_watchOnly ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle ||
        !(practiceExtraInstalled & (1u << option)) ||
        !practice_checkpoint::validGameForRecord(currentGame())) return integer(0);
    const bool previous = option == 0 ? practiceUnlockRegions : option == 1 ? practiceOneCross : practiceBreakHard;
    if (previous != (enabled != 0)) {
        practiceCheckpointApplyControl(static_cast<unsigned>(option + 3), static_cast<uint32_t>(enabled));
        practice_checkpoint::recordControl(currentGame(), static_cast<unsigned>(option + 3),
                                          static_cast<uint32_t>(enabled));
    }
    return integer(1);
}
static PyObject* practiceMonsterStatus(PyObject*, PyObject*) {
    const bool active = supported && practiceInstalled && inPractice() && practiceAdventure;
    const int available = qqt_practice_monster::state.installed ? 3 : 0;
    return buildValue("(iii)", active && practiceMonsterFrozen,
        active && practiceMonsterNoSkills, available);
}
static PyObject* practiceMonsterControl(PyObject*, PyObject* args) {
    int option = 0, enabled = 0;
    if (!parse(args, "ii", &option, &enabled)) return nullptr;
    if (option < 0 || option > 1 || enabled < 0 || enabled > 1 || !supported ||
        !qqt_practice_monster::state.installed || !practiceInstalled || !inPractice() ||
        !practiceAdventure || practice_checkpoint::g_watchOnly ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle ||
        !practice_checkpoint::validGameForRecord(currentGame())) return integer(0);
    const bool previous = option == 0 ? practiceMonsterFrozen : practiceMonsterNoSkills;
    if (previous != (enabled != 0)) {
        const unsigned journalControl = static_cast<unsigned>(option + 6);
        practiceCheckpointApplyControl(journalControl, static_cast<uint32_t>(enabled));
        practice_checkpoint::recordControl(currentGame(), journalControl, static_cast<uint32_t>(enabled));
    }
    return integer(1);
}
static PyObject* practiceBubbleCorrectionStatus(PyObject*, PyObject*) {
    const bool active = supported && practiceInstalled && inPractice() && practiceAdventure;
    const uint32_t now = qqt_practice_frame_timing::wallMs();
    return buildValue("(iiiii)", active && practiceBubblePositionCorrection,
        (practiceInstalled && g_inputPollInstalled == 1) ? 1 : 0,
        practiceBubbleCorrectionState.active(now) ? 1 : 0,
        int(practiceBubbleCorrectionState.remaining(now)), int(practiceBubbleCorrectionState.pendingMs(now)));
}
static PyObject* practiceBubbleCorrectionControl(PyObject*, PyObject* args) {
    int enabled = 0;
    if (!parse(args, "i", &enabled)) return nullptr;
    if (enabled < 0 || enabled > 1 || !supported || !practiceInstalled ||
        g_inputPollInstalled != 1 || !inPractice() || !practiceAdventure || practice_checkpoint::g_watchOnly ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle ||
        !practice_checkpoint::validGameForRecord(currentGame())) return integer(0);
    if (practiceBubblePositionCorrection != (enabled != 0)) {
        practiceCheckpointApplyControl(8, static_cast<uint32_t>(enabled));
        practice_checkpoint::recordControl(currentGame(), 8, static_cast<uint32_t>(enabled));
    }
    return integer(1);
}
static PyObject* practicePendingBubbles(PyObject*, PyObject*) {
    // Read-only screen markers; no native object, collision or ownership is
    // created until the original request reaches its simulation deadline.
    void* game = supported ? currentGame() : nullptr;
    if (!game || !pseudoClientActive() || game != pseudoGame ||
        !pseudoSession.matches(game, practiceSceneGeneration) || field<int>(game, 8) != 1)
        return buildValue("s", "");
    void* layer = clientLayer();
    const int cameraX = field<int>(layer, 0x56fec), cameraY = field<int>(layer, 0x56ff0);
    std::string text;
    for (unsigned i = 0; i < pseudoDelayedSpace.count; ++i) {
        const auto& packet = pseudoDelayedSpace.requests[i].packet;
        const int x = unsigned(packet[11]) * 40 + 20 - cameraX;
        const int y = unsigned(packet[10]) * 40 + 20 - cameraY;
        if (x < -18 || x > 818 || y < -18 || y > 538) continue;
        if (!text.empty()) text += '|';
        text += std::to_string(x) + "," + std::to_string(y);
    }
    return buildValue("s", text.c_str());
}

// Display-only delayed-bubble preview in the native world pass.
//
// A game-screen HUD marker runs after the native scene and therefore covers
// the player. This preview owns one standalone retail visual sprite (see
// practice_pending_visual.h) and is drawn once per outer frame immediately
// before the first world character draw, so the retail avatar/monster draws
// paint over it exactly as they paint over a native bubble. It is not a
// Bubble: no manager entry, no grid cell, no capacity, no fuse, no collision.
static unsigned long long practicePendingPreviewDrawn = ~0ull;
static void* practicePendingPreviewSprite = nullptr;
static void* practicePendingPreviewGame = nullptr;
static uint64_t practicePendingPreviewGeneration = 0;
static unsigned practicePendingPreviewStyle = qqt_practice_pending_visual::kDefaultStyle;
static bool practicePendingPreviewInstalled = false;
static unsigned practicePendingPreviewFrames = 0;
static unsigned practicePendingPreviewSprites = 0;
static unsigned practicePendingPreviewFailures = 0;
static unsigned practicePendingPreviewCreates = 0;

static void releasePendingPreview() {
    if (practicePendingPreviewSprite) {
        qqt_practice_pending_visual::Release(practicePendingPreviewSprite);
        practicePendingPreviewSprite = nullptr;
    }
    practicePendingPreviewGame = nullptr;
    practicePendingPreviewGeneration = 0;
    practicePendingPreviewStyle = qqt_practice_pending_visual::kDefaultStyle;
}

static bool pendingPreviewActive(void*& game) {
    game = supported ? currentGame() : nullptr;
    return game && inPractice() && pseudoClientActive() && game == pseudoGame &&
        pseudoSession.matches(game, practiceSceneGeneration) && field<int>(game, 8) == 1;
}

static void drawPendingPreview() {
    void* game = nullptr;
    if (!pendingPreviewActive(game)) { releasePendingPreview(); return; }
    if (practicePendingPreviewSprite &&
        (game != practicePendingPreviewGame || practiceSceneGeneration != practicePendingPreviewGeneration))
        releasePendingPreview();
    if (!pseudoDelayedSpace.count) return;
    const unsigned style = qqt_practice_pending_visual::PlayerStyle(field<void*>(game, 0x4b34));
    if (practicePendingPreviewSprite && style != practicePendingPreviewStyle)
        releasePendingPreview();
    if (!practicePendingPreviewSprite) {
        practicePendingPreviewSprite = qqt_practice_pending_visual::Create(style);
        if (!practicePendingPreviewSprite) { ++practicePendingPreviewFailures; return; }
        practicePendingPreviewGame = game;
        practicePendingPreviewGeneration = practiceSceneGeneration;
        practicePendingPreviewStyle = style;
        ++practicePendingPreviewCreates;
    }
    void* actors = static_cast<unsigned char*>(game) + 0x1310;
    qqt_practice_pending_visual::Update(practicePendingPreviewSprite, 16);
    for (unsigned i = 0; i < pseudoDelayedSpace.count; ++i) {
        const auto& packet = pseudoDelayedSpace.requests[i].packet;
        const int row = packet[10], column = packet[11];
        // 0x5DF55C: the retail bubble draw skips cells hidden by canopy.
        if (qqt_practice_pending_visual::Canopy(actors, row, column)) continue;
        qqt_practice_pending_visual::SetWorld(practicePendingPreviewSprite,
            column * 40 + 20, row * 40 + 20);
        qqt_practice_pending_visual::Draw(practicePendingPreviewSprite);
        ++practicePendingPreviewSprites;
    }
}

using PendingPreviewActorDraw = void (__thiscall*)(void*);
static PendingPreviewActorDraw practicePendingPreviewOriginal[4] = {};

template <int Slot>
static void __fastcall pendingPreviewActorDraw(void* actor, void*) {
    if (practicePendingPreviewDrawn != practicePendingPreviewFrame) {
        practicePendingPreviewDrawn = practicePendingPreviewFrame;
        ++practicePendingPreviewFrames;
        drawPendingPreview();
    }
    const auto original = practicePendingPreviewOriginal[Slot];
    if (original) original(actor);
}

static bool installPendingPreview() {
    if (practicePendingPreviewInstalled) return true;
    // The three retail player draw slots plus the alternate avatar draw. The
    // grass-visibility feature may already own these slots; install on top of
    // it and call its wrapper through the captured pointer.
    const uintptr_t slots[4] = {0x7a1bc0, 0x7a1d20, 0x7a1f48, 0x7a1e54};
    const uintptr_t natives[4] = {0x5ac4c8, 0x5ac4c8, 0x5ac4c8, 0x5b9fa1};
    void* const forest[4] = {
        reinterpret_cast<void*>(&QqtForestGrassVisibility::DrawAvatar),
        reinterpret_cast<void*>(&QqtForestGrassVisibility::DrawAvatar),
        reinterpret_cast<void*>(&QqtForestGrassVisibility::DrawAvatar),
        reinterpret_cast<void*>(&QqtForestGrassVisibility::DrawAlternateAvatar)};
    void* const hooks[4] = {
        reinterpret_cast<void*>(&pendingPreviewActorDraw<0>),
        reinterpret_cast<void*>(&pendingPreviewActorDraw<1>),
        reinterpret_cast<void*>(&pendingPreviewActorDraw<2>),
        reinterpret_cast<void*>(&pendingPreviewActorDraw<3>)};
    for (unsigned i = 0; i != 4; ++i) {
        const uintptr_t current = *reinterpret_cast<uintptr_t*>(slots[i]);
        if (current != natives[i] && current != reinterpret_cast<uintptr_t>(forest[i])) return false;
        practicePendingPreviewOriginal[i] = reinterpret_cast<PendingPreviewActorDraw>(current);
    }
    for (unsigned i = 0; i != 4; ++i) {
        if (writeCode(reinterpret_cast<void*>(slots[i]), &hooks[i], sizeof(void*))) continue;
        while (i) {
            --i;
            writeCode(reinterpret_cast<void*>(slots[i]), &practicePendingPreviewOriginal[i], sizeof(void*));
        }
        for (unsigned j = 0; j != 4; ++j) practicePendingPreviewOriginal[j] = nullptr;
        return false;
    }
    practicePendingPreviewInstalled = true;
    return true;
}

static PyObject* practicePendingVisualStatus(PyObject*, PyObject*) {
    return buildValue("(iiiiii)", practicePendingPreviewInstalled ? 1 : 0,
        static_cast<int>(practicePendingPreviewFrames),
        static_cast<int>(practicePendingPreviewSprites),
        static_cast<int>(practicePendingPreviewFailures),
        static_cast<int>(practicePendingPreviewCreates),
        practicePendingPreviewSprite ? 1 : 0);
}
// Called by the UI when the game screen is left; the preview must not outlive
// the scene that owns the retail animation resources.
static PyObject* practicePendingVisualRelease(PyObject*, PyObject*) {
    releasePendingPreview();
    return integer(1);
}
static QqtPracticeNativeRecord::Gate practiceNativeRecordGate() {
    QqtPracticeNativeRecord::Gate gate;
    void* layer = supported ? clientLayer() : nullptr;
    void* game = layer ? field<void*>(layer, 0x7d4) : nullptr;
    gate.supported = supported && practiceNativeRecordImage;
    gate.practice = inPractice();
    gate.adventure = practiceAdventure;
    gate.inGame = game && field<int>(game, 8) == 1;
    gate.playing = layer ? field<unsigned char>(layer, 0x56eef) : 0;
    return gate;
}
static PyObject* practiceNativeRecord(PyObject*, PyObject* args) {
    int action = -1;
    if (!parse(args, "i", &action)) return nullptr;
    if (action != 0 && action != 1) return integer(0);
    if (action && !practicePositionCanRecord()) return integer(0);
    if (!supported || !practiceInstalled || !practiceAdventure || !inPractice()) return integer(0);
    void* layer = clientLayer();
    if (!layer) return integer(0);
    QqtPracticeNativeRecord::Snapshot after;
    const auto gate = practiceNativeRecordGate();
    const auto result = action ? QqtPracticeNativeRecord::Begin(layer, gate, after)
                               : QqtPracticeNativeRecord::Stop(layer, gate, after);
    if (result != QqtPracticeNativeRecord::Result::Ok) return integer(0);
    if (action) {
        // A begin request starts a new segment: the complete log and the
        // duplicate window belong to this recording only. The scene generation
        // is unchanged, so the envelope stays valid.
        practiceQbvLog.Reset();
        practiceChannels[5] = 0;
        practiceChannels[6] = 0;
        practiceRecorder.Reset(practiceSceneGeneration);
    }
    // This is a delivered request (readback of 0x56eec), never proof of a file.
    return integer(action ? 1 : 2);
}
static PyObject* practiceNativeStatus(PyObject*, PyObject*) {
    void* layer = supported ? clientLayer() : nullptr;
    const auto snapshot = QqtPracticeNativeRecord::Read(layer);
    return buildValue("(iiiiii)", practiceNativeRecordImage ? 1 : 0,
                      snapshot.recording, snapshot.unknownA, snapshot.practice,
                      static_cast<int>(snapshot.mode), snapshot.game ? 1 : 0);
}
static PyObject* nativeRecordSaveFailed(PyObject*, PyObject*) {
    return integer(QqtRecording::ConsumeSaveNotice());
}
static PyObject* nativeReplayOpenFailed(PyObject*, PyObject*) {
    return integer(QqtReplay::ConsumeOpenFailure());
}
static PyObject* available(PyObject*, PyObject*) { return integer(supported && drawInstalled); }

static bool clientPath(wchar_t* path, const wchar_t* relative) {
    DWORD length = GetModuleFileNameW(nullptr, path, MAX_PATH);
    wchar_t* slash = length && length < MAX_PATH ? wcsrchr(path, L'\\') : nullptr;
    if (!slash || size_t(slash - path) + 1 + wcslen(relative) >= MAX_PATH) return false;
    wcscpy_s(slash + 1, MAX_PATH - (slash + 1 - path), relative);
    return true;
}
static PyObject* runtimeAdmission(PyObject*, PyObject* args) {
    int fresh = 0;
    if (!parse(args, "|i", &fresh)) return nullptr;
    return integer(QqtRuntimeAdmission::Status(fresh != 0));
}
static PyObject* runtimeAdmissionNotice(PyObject*, PyObject* args) {
    int state = 4;
    if (!parse(args, "i", &state)) return nullptr;
    if (state != 3 && state != 4) return integer(0);
    QqtRuntimeAdmission::Notice(state);
    return integer(1);
}
static PyObject* loginFPS(PyObject*, PyObject* args) {
    int value = 0;
    if (!parse(args, "|i", &value)) return nullptr;
    wchar_t path[MAX_PATH] = {};
    if (!clientPath(path, L"config\\GameCFG.ini")) return integer(0);
    if (value == 0) {
        int saved = GetPrivateProfileIntW(L"options", L"limitfps", 256, path);
        const int migrated = static_cast<int>(qqt_practice_frame_timing::migrateFramesPerSecond(saved));
        if (migrated != saved) {
            // Retired values use the compatible fixed 256 fallback, keeping
            // the launcher ABI and never selecting a follow-display mode.
            wchar_t number[16] = {};
            _snwprintf_s(number, 16, _TRUNCATE, L"%d", migrated);
            WritePrivateProfileStringW(L"options", L"limitfps", number, path);
        }
        return integer(migrated);
    }
    if (static_cast<int>(qqt_practice_frame_timing::migrateFramesPerSecond(value)) != value) return integer(0);
    wchar_t number[16] = {};
    _snwprintf_s(number, 16, _TRUNCATE, L"%d", value);
    // Persist the fixed target for restart: 64, 128, 256 or 512.
    return integer(WritePrivateProfileStringW(L"options", L"limitfps", number, path) ? value : 0);
}
static PyObject* loginOperationMode(PyObject*, PyObject* args) {
    int value = -1;
    if (!parse(args, "|i", &value)) return nullptr;
    wchar_t path[MAX_PATH]{};
    if (!localOperationInstalled || !clientPath(path, L"config\\GameCFG.ini")) return integer(-1);
    if (value == -1) return integer(qqt_practice_frame_timing::configuredOperationMode(path));
    if (value < 0 || value > 1 || (value && !localOperationLiveClock())) return integer(-1);
    // A single saved value, applied on restart. Never switch a live scene's
    // timing mode or change drawing/world rates from the login callback.
    const wchar_t* text[] = {L"0", L"1"};
    return integer(WritePrivateProfileStringW(L"Timing", L"local1024Enabled", text[value], path) ? value : -1);
}
static PyObject* loginOperationHz(PyObject*, PyObject* args) {
    int value = -1;
    if (!parse(args, "|i", &value)) return nullptr;
    wchar_t path[MAX_PATH]{};
    if (!localOperationInstalled || !clientPath(path, L"config\\GameCFG.ini")) return integer(-1);
    if (value == -1)
        return integer(qqt_practice_frame_timing::configuredOperationMode(path) ? 1024 : 0);
    if (value != 0 && value != 1024) return integer(-1);
    if (value == 1024 && !localOperationLiveClock()) return integer(-1);
    // Compatibility API for older UI: enabling selects the bounded mode.
    return integer(WritePrivateProfileStringW(L"Timing", L"local1024Enabled",
        value ? L"1" : L"0", path) ? value : -1);
}
static PyObject* loginOperationPolicy(PyObject*, PyObject* args) {
    int value = -1;
    if (!parse(args, "|i", &value)) return nullptr;
    wchar_t path[MAX_PATH]{};
    if (!localOperationInstalled || !clientPath(path, L"config\\GameCFG.ini")) return integer(-1);
    const int policy = static_cast<int>(qqt_practice_frame_timing::configuredOperationMode(path));
    return integer(value == -1 || value == policy ? policy : -1);
}
static PyObject* localOperationStatus(PyObject*, PyObject*) {
    const auto& s = localOperationCounters;
    return buildValue("(iiiiiiiiii)", localOperationInstalled ? 1 : 0, localOperationEnabled ? 1 : 0,
        static_cast<int>(s.layer), static_cast<int>(s.extra), static_cast<int>(s.local),
        static_cast<int>(s.world), static_cast<int>(s.worldMs), static_cast<int>(s.zero),
        static_cast<int>(s.fallback), static_cast<int>(s.localMs));
}
static PyObject* worldDamageStatus(PyObject*, PyObject*) {
    const auto& s = worldDamageCounters;
    return buildValue("(iiiii)", worldDamageInstalled ? 1 : 0,
        static_cast<int>(s.calls), static_cast<int>(s.scans),
        static_cast<int>(s.skipped), static_cast<int>(s.passthrough));
}
static PyObject* localOperationTimingControl(PyObject*, PyObject* args) {
    int enabled = 0;
    if (!parse(args, "i", &enabled)) return nullptr;
    if ((enabled != 0 && enabled != 1) ||
        GetCurrentThreadId() != qqt_practice_frame_timing::state.uiThread) return integer(0);
    if (!enabled) { localOperationTiming.stop(); return integer(1); }
    void* game = currentGame();
    const uint64_t generation = localOperationSceneGeneration;
    if (!localOperationTimingScope(game, generation)) return integer(0);
    return integer(localOperationTiming.start(qqt_practice_frame_timing::state.frequency,
        reinterpret_cast<uintptr_t>(game), generation) ? 1 : 0);
}
static PyObject* localOperationTimingStatus(PyObject*, PyObject* args) {
    int channel = 0;
    if (!parse(args, "|i", &channel)) return nullptr;
    if (channel < 0 || channel >= int(qqt_local_operation_diagnostics::kChannelCount) ||
        GetCurrentThreadId() != qqt_practice_frame_timing::state.uiThread) return integer(-1);
    void* game = currentGame();
    if (!localOperationTimingScope(game, localOperationSceneGeneration) ||
        !localOperationTiming.activeFor(reinterpret_cast<uintptr_t>(game), localOperationSceneGeneration))
        localOperationTiming.stop();
    const auto s = localOperationTiming.snapshot();
    const auto& m = s.metrics[channel];
    const auto& v = m.values;
    using U = unsigned long long;
    return buildValue("(KKKKKKKiKKKKK(KKKKKKKKKKKKKKKK)K)",
        U(s.schema), U(s.session), U(s.active), U(s.frequency), U(s.clockErrors), U(s.scopeDrops), U(s.staleReturns), channel,
        U(m.completed), U(v.count), U(v.totalTicks), U(v.minTicks), U(v.maxTicks),
        U(v.bins[0]), U(v.bins[1]), U(v.bins[2]), U(v.bins[3]), U(v.bins[4]), U(v.bins[5]), U(v.bins[6]), U(v.bins[7]),
        U(v.bins[8]), U(v.bins[9]), U(v.bins[10]), U(v.bins[11]), U(v.bins[12]), U(v.bins[13]), U(v.bins[14]), U(v.bins[15]), U(v.saturated));
}
static PyObject* explosionWindowStatus(PyObject*, PyObject*) {
    if (!supported || GetCurrentThreadId() != qqt_practice_frame_timing::state.uiThread)
        return integer(-1);
    // Evaluate the production rule on a stack-only timer. This never creates
    // a game object, scans damage, mutates an existing flame or sends input.
    unsigned char timer[0x20]{};
    const uint32_t initial = QqtAdventureFlameRearm::DefaultLifeMs;
    std::memcpy(timer + QqtAdventureFlameRearm::FlameLife, &initial, sizeof(initial));
    void* game = currentGame();
    QqtAdventureFlameRearm::RearmAt(timer, game);
    return buildValue("(iiii)", QqtAdventureFlameRearm::installed ? 1 : 0,
        int(QqtAdventureFlameRearm::Read<uint32_t>(timer, QqtAdventureFlameRearm::FlameLife)),
        practicePseudoFlameWindowScene(game) ? 1 : 0,
        practiceLegacyFlameWindowScene(game) ? 1 : 0);
}
static PyObject* localOperationHUDStatus(PyObject*, PyObject*) {
    return buildValue("(iiiis)", localOperationHUDInstalled ? 1 : 0,
        static_cast<int>(localOperationHUDValue), static_cast<int>(localOperationHUDCompleted),
        static_cast<int>(localOperationHUDCalls), localOperationHUDText);
}
static PyObject* localOperationMeasuredHz(PyObject*, PyObject*) {
    return integer(localOperationHUDRate.ready ? static_cast<int>(localOperationHUDRate.hz) : -1);
}
static PyObject* loginAction(PyObject*, PyObject* args) {
    int action = 0;
    if (!parse(args, "i", &action)) return nullptr;
    if (action == 1) {
        wchar_t path[MAX_PATH] = {}, resolved[MAX_PATH] = {}, command[MAX_PATH + 32] = {};
        if (!clientPath(path, L"..\\..\\QQTang-Client.exe") ||
            !GetFullPathNameW(path, MAX_PATH, resolved, nullptr)) return integer(0);
        _snwprintf_s(command, MAX_PATH + 32, _TRUNCATE, L"\"%s\" --register", resolved);
        STARTUPINFOW startup = {}; startup.cb = sizeof(startup);
        PROCESS_INFORMATION process = {};
        if (!CreateProcessW(resolved, command, nullptr, nullptr, FALSE, 0, nullptr, nullptr, &startup, &process))
            return integer(0);
        CloseHandle(process.hThread); CloseHandle(process.hProcess);
        return integer(1);
    }
    if (action == 2) {
        HWND window = GetActiveWindow();
        DWORD pid = 0;
        if (window && GetWindowThreadProcessId(window, &pid) && pid == GetCurrentProcessId()) {
            ShowWindow(window, SW_MINIMIZE);
            return integer(1);
        }
    }
    return integer(0);
}

// Windows Credential Manager encrypts passwords for the current Windows user.
// Scope entries to both the installation and server; builds contain no secrets.
static bool loginCredentialTarget(wchar_t* target, size_t count) {
    wchar_t executable[MAX_PATH] = {}, config[MAX_PATH] = {}, server[256] = {};
    DWORD length = GetModuleFileNameW(nullptr, executable, MAX_PATH);
    if (!length || length >= MAX_PATH || !clientPath(config, L"DirCfg.ini")) return false;
    GetPrivateProfileStringW(L"Dir0", L"DirIP", L"", server, 256, config);
    if (!server[0]) return false;
    CharLowerBuffW(executable, length);
    return _snwprintf_s(target, count, _TRUNCATE, L"QQTang:%s:%s", executable, server) > 0;
}
static bool validSavedLogin(const char* account, const char* password) {
    size_t length = strlen(account), passwordLength = strlen(password);
    if (length < 5 || length > 10 || passwordLength < 6 || passwordLength > 16) return false;
    for (size_t i = 0; i < length; ++i) if (account[i] < '0' || account[i] > '9') return false;
    unsigned long long number = strtoull(account, nullptr, 10);
    if (number < 10001 || number > 0xffffffffULL) return false;
    for (size_t i = 0; i < passwordLength; ++i)
        if (password[i] < 33 || password[i] > 126) return false;
    return true;
}
static PyObject* savedLogin(PyObject*, PyObject*) {
    wchar_t target[600] = {};
    PCREDENTIALW credential = nullptr;
    if (!loginCredentialTarget(target, 600) || !CredReadW(target, CRED_TYPE_GENERIC, 0, &credential))
        return buildValue("(ss)", "", "");
    char account[11] = {}, password[17] = {};
    bool valid = credential->UserName && wcslen(credential->UserName) <= 10 &&
                 credential->CredentialBlobSize <= 16;
    if (valid) {
        for (size_t i = 0; credential->UserName[i]; ++i) {
            if (credential->UserName[i] < L'0' || credential->UserName[i] > L'9') { valid = false; break; }
            account[i] = static_cast<char>(credential->UserName[i]);
        }
        memcpy(password, credential->CredentialBlob, credential->CredentialBlobSize);
        valid = valid && validSavedLogin(account, password);
    }
    PyObject* result = buildValue("(ss)", valid ? account : "", valid ? password : "");
    SecureZeroMemory(password, sizeof(password));
    if (credential->CredentialBlob) SecureZeroMemory(credential->CredentialBlob, credential->CredentialBlobSize);
    CredFree(credential);
    return result;
}
static PyObject* rememberLogin(PyObject*, PyObject* args) {
    const char* account = nullptr;
    const char* password = nullptr;
    if (!parse(args, "ss", &account, &password)) return nullptr;
    wchar_t target[600] = {};
    if (!loginCredentialTarget(target, 600)) return integer(0);
    if (!*account && !*password)
        return integer(CredDeleteW(target, CRED_TYPE_GENERIC, 0) || GetLastError() == ERROR_NOT_FOUND);
    if (!validSavedLogin(account, password)) return integer(0);
    wchar_t username[11] = {};
    for (size_t i = 0; account[i]; ++i) username[i] = static_cast<unsigned char>(account[i]);
    CREDENTIALW credential = {};
    credential.Type = CRED_TYPE_GENERIC;
    credential.TargetName = target;
    credential.UserName = username;
    credential.CredentialBlob = reinterpret_cast<LPBYTE>(const_cast<char*>(password));
    credential.CredentialBlobSize = static_cast<DWORD>(strlen(password));
    credential.Persist = CRED_PERSIST_LOCAL_MACHINE;
    return integer(CredWriteW(&credential, 0) != FALSE);
}
// Shared read-only ABI with the optional D3D8 overlay. Coordinates are native
// collision-grid row/column; progress and the active flag come from the game.
extern "C" __declspec(dllexport) int __cdecl QqtPracticeHint(int* values) {
    if (!values || !inPractice() || practiceAdventure) return 0;
    void* game = field<void*>(clientLayer(), 0x7d4);
    if (!game) return 0;
    void* player = field<void*>(game, 0x4b34);
    if (!player) return 0;
    const unsigned now = field<unsigned>(game, 0x4b48);
    const unsigned started = field<unsigned>(player, 0x35c);
    const unsigned age = now - started;
    const unsigned sinceInput = now - field<unsigned>(player, 0x360);
    const bool active = field<unsigned char>(player, 0x350) &&
        now - field<unsigned>(player, 0x364) < field<unsigned>(player, 0x368);
    // The native flag is committed by the Space/placement path. Show the
    // eligible 500-600ms input window before that press as well, without
    // changing the movement or collision rules.
    const bool ready = started && age > 500 && age < 600 && sinceInput < 100;
    values[0] = active || ready ? 2 : started && age <= 500 && sinceInput < 100 ? 1 : 0;
    values[1] = static_cast<int>(std::min<unsigned>(age, 500));
    // The original setter stores its second argument (column) first.
    values[2] = field<int>(player, 0x358);
    values[3] = field<int>(player, 0x354);
    return 1;
}
static PyObject* phaseStatus(PyObject*, PyObject*) {
    int values[4] = {};
    int practice = QqtPracticeHint(values);
    return buildValue("(iiiii)", practice, values[0], values[1], values[2], values[3]);
}
static PyObject* petrificationStatus(PyObject*, PyObject*) {
    int pending = 0;
    for (auto& entry : pendingPetrification) if (entry.state) ++pending;
    return buildValue("(iiii)", petrificationInstalled, pending,
                      petrificationDelayed, petrificationImmune);
}
static PyObject* diagnostics(PyObject*, PyObject*) {
    int practice = 0, map = 0, players = 0, npcs = 0, elapsed = 0, clones = 0;
    if (supported) {
        auto* layer = static_cast<unsigned char*>(clientLayer());
        practice = field<unsigned char>(layer, 0x56f04);
        map = field<int>(layer, 0x12);
        void* game = field<void*>(layer, 0x7d4);
        if (game) {
            elapsed = field<int>(game, 0x4b48);
            auto** begin = field<void**>(game, 0x264c);
            auto** end = field<void**>(game, 0x2650);
            if (begin && end >= begin && end - begin < 256) {
                for (auto** at = begin; at != end; ++at) {
                    if (*at && field<unsigned short>(*at, 0x328) < 20000) ++players;
                    else if (*at) ++npcs;
                }
            }
        }
        for (auto& item : plain) if (item.sprite) ++clones;
    }
    return buildValue("(iiiiiiii)", practice, map, players, npcs, elapsed, appearance, clones, hiddenDraws);
}
static PyObject* practiceLatencyDiagnostics(PyObject*, PyObject*) {
    int pendingMessages = 0;
    for (auto& entry : pseudoMessages) if (entry.receiver) ++pendingMessages;
    return buildValue("(iiiiiiiiii)", practiceLatencyInstalled, practiceLatencyMs,
                      pseudoNPCSamples, pseudoNPCDraws, pseudoEventsQueued,
                      pseudoEventsDelivered, pseudoBubbleUploads,
                      pseudoBubbleExclusions, pseudoMonsterBubbleExclusions,
                      pendingMessages);
}
static PyObject* practiceTargetDelayStatus(PyObject*, PyObject*) {
    syncPracticeTargetHistory();
    return buildValue("(iiiii)", practiceLatencyInstalled,
                      static_cast<int>(practiceTargetHistory.count()),
                      static_cast<int>(pseudoTargetSamples),
                      static_cast<int>(pseudoTargetDelays),
                      practiceTargetHistory.hasTick()
                          ? static_cast<int>(practiceTargetHistory.lastTick()) : 0);
}
// Counters for the retained CPlayerAI/command SetTargetCell hook. Map 1650's
// 303xx chase never enters it (see the install note), so zeros here are the
// expected result. Diagnostics only; not mixed into the checkpoint hash.
static PyObject* practiceTargetDelayCounters(PyObject*, PyObject*) {
    syncPracticeTargetHistory();
    return buildValue("(iiiiiiiii)", practiceLatencyInstalled,
                      static_cast<int>(pseudoNpcTargetCalls),
                      static_cast<int>(pseudoNpcTargetChaseCalls),
                      static_cast<int>(pseudoNpcTargetDelays),
                      static_cast<int>(pseudoNpcTargetCellMiss),
                      static_cast<int>(pseudoNpcTargetNoSample),
                      static_cast<int>(pseudoNpcTargetOtherCallers),
                      static_cast<int>(pseudoNpcTargetRepeats),
                      static_cast<int>(practiceTargetHistory.count()));
}
// Readable last-eight commit events of the retained CPlayerAI/command path:
// caller, actor/id/ai class, original and replaced cell, decision clock and
// the selected history clock. This path is never entered by map 1650's 303xx
// chase, so its counters staying 0 is expected; result: 0 replaced, 1 other
// caller, 2 chase caller outside the active gate, 3 gate/percondition
// rejected, 4 cell is not the live player cell, 5 no usable history sample,
// 6 sample equals the current cell, 7 no game object.
static PyObject* practiceTargetDelayTrace(PyObject*, PyObject*) {
    char text[1200] = {};
    size_t at = 0;
    const unsigned total = pseudoNpcTargetEventCount;
    const unsigned shown = total < 8 ? total : 8;
    for (unsigned i = 0; i < shown; ++i) {
        const auto& event = pseudoNpcTargetEvents[(total - 1 - i) % 8];
        const int written = std::snprintf(text + at, sizeof(text) - at,
            "%s%08x actor=%08x id=%u ai=%u cell=%d,%d->%d,%d clock=%u sample=%u result=%u",
            at ? "\n" : "", static_cast<unsigned>(event.caller),
            static_cast<unsigned>(event.actor), static_cast<unsigned>(event.id),
            static_cast<unsigned>(event.aiClass), static_cast<int>(event.row),
            static_cast<int>(event.col), static_cast<int>(event.newRow),
            static_cast<int>(event.newCol), event.clock, event.sampleTick,
            static_cast<unsigned>(event.result));
        if (written <= 0 || static_cast<size_t>(written) >= sizeof(text) - at) break;
        at += static_cast<size_t>(written);
    }
    return buildValue("s", text);
}
// Counters for the real state-4 chase interception (goal cell at 0x5BB4B3,
// goal validity at 0x5BB365). Diagnostics only; never mixed into the practice
// checkpoint hash.
static PyObject* practiceTargetChaseStatus(PyObject*, PyObject*) {
    syncPracticeTargetHistory();
    return buildValue("(iiiiiiiiii)", practiceLatencyInstalled,
                      static_cast<int>(pseudoChaseGoalCalls),
                      static_cast<int>(pseudoChaseGoalApplied),
                      static_cast<int>(pseudoChaseGoalSame),
                      static_cast<int>(pseudoChaseValidCalls),
                      static_cast<int>(pseudoChaseValidForced),
                      static_cast<int>(pseudoChaseValidPassed),
                      static_cast<int>(pseudoChaseRejects),
                      static_cast<int>(pseudoChaseNoSample),
                      static_cast<int>(practiceTargetHistory.count()));
}
// Last-eight real chase decisions: actor class/identity, target source,
// current and delayed cells with both clocks, and the rejection reason.
// result: 0 delayed goal applied, 1 delayed goal equals the previous goal,
// 2 mode/scene/class/flag/target gate rejected, 3 no history sample.
static PyObject* practiceTargetChaseTrace(PyObject*, PyObject*) {
    char text[1600] = {};
    size_t at = 0;
    const unsigned total = pseudoChaseEventCount;
    const unsigned shown = total < 8 ? total : 8;
    for (unsigned i = 0; i < shown; ++i) {
        const auto& event = pseudoChaseEvents[(total - 1 - i) % 8];
        const int written = std::snprintf(text + at, sizeof(text) - at,
            "%s%08x vt=%08x id=%u state=%u chase=%u target=%08x "
            "goal=%u,%u delayed=%u,%u@%u live=%u,%u clock=%u xy=%.1f,%.1f result=%u",
            at ? "\n" : "", static_cast<unsigned>(event.actor),
            static_cast<unsigned>(event.vt), static_cast<unsigned>(event.id),
            static_cast<unsigned>(event.state), static_cast<unsigned>(event.chase),
            static_cast<unsigned>(event.target),
            static_cast<unsigned>(event.goalCol), static_cast<unsigned>(event.goalRow),
            static_cast<unsigned>(event.sampleCol), static_cast<unsigned>(event.sampleRow),
            event.sampleTick, static_cast<unsigned>(event.liveCol),
            static_cast<unsigned>(event.liveRow), event.clock,
            static_cast<double>(event.sampleX), static_cast<double>(event.sampleY),
            static_cast<unsigned>(event.result));
        if (written <= 0 || static_cast<size_t>(written) >= sizeof(text) - at) break;
        at += static_cast<size_t>(written);
    }
    return buildValue("s", text);
}
static PyObject* practicePeerDiagnostics(PyObject*, PyObject*) {
    unsigned pendingMessages = 0, pendingUploads = 0;
    for (auto& entry : pseudoMessages) if (entry.receiver) ++pendingMessages;
    for (auto& entry : pseudoBubbleUploadQueue) if (entry.bubble) ++pendingUploads;
    return buildValue("(iiiiii)", practiceLatencyInstalled, practiceLatencyMs,
                      static_cast<int>(pseudoSession.resets),
                      static_cast<int>(pendingMessages), static_cast<int>(pendingUploads),
                      static_cast<int>(pseudoBubbleUploadsDelivered));
}
static PyObject* practiceSceneStatus(PyObject*, PyObject*) {
    void* layer = supported ? clientLayer() : nullptr;
    void* game = layer ? field<void*>(layer, 0x7d4) : nullptr;
    int players = 0, npcs = 0;
    if (game) {
        auto** begin = field<void**>(game, 0x264c);
        auto** end = field<void**>(game, 0x2650);
        if (begin && end >= begin && end - begin <= 256) {
            for (auto** at = begin; at != end; ++at) {
                if (!*at) continue;
                if (field<unsigned short>(*at, 0x328) < 20000) ++players;
                else ++npcs;
            }
        }
    }
    void* manager = supported ? *reinterpret_cast<void**>(0x7faf04) : nullptr;
    // Position 2 is the raw game+0x10 value, not a scene epoch. It is kept
    // for the old ABI only; use practice_generation_status() for identity.
    return buildValue("(iiiiiiii)", inPractice() ? 1 : 0, game ? 1 : 0,
                      game ? static_cast<int>(field<uint32_t>(game, 0x10)) : 0,
                      game ? field<int>(game, 0x18) : 0, players, npcs,
                      GetModuleHandleW(L"QQTSection.dll") ? 1 : 0,
                      manager ? 1 : 0);
}
static PyObject* realSecondaryStatus(PyObject*, PyObject*) {
    const auto& state = real_turn::state();
    return buildValue("(iiiiiiii)", realSecondaryRoutesInstalled,
        realSecondaryRoutesInstalled && real_turn::eligible(), state.accepted,
        state.bypassed, state.predicted, state.corrected, state.pathFailures, state.draws);
}
static PyObject* realBossSecondaryStatus(PyObject*, PyObject*) {
    const auto& d = real_turn::bossDiag;
    return buildValue("(iiiiiiiiiiiii)",
        static_cast<int>(d.receiveAccepted), static_cast<int>(d.receiveBypassed),
        static_cast<int>(d.tickCalls), static_cast<int>(d.drawCalls),
        static_cast<int>(d.drawNative), static_cast<int>(d.lastId),
        d.lastNativeX, d.lastNativeY, d.lastDrawX, d.lastDrawY,
        d.lastOffsetX, d.lastOffsetY, static_cast<int>(d.lastClock));
}

static PyObject* roomPetAppearanceReady(PyObject*, PyObject*) {
    return integer(supported && QqtRoomPetAppearance::Ready() && QqtAdventureNotices::Install());
}
static PyObject* roomPetAppearance(PyObject*, PyObject* args) {
    int seat=0,type=0,level=0;
    if (!parse(args,"iii",&seat,&type,&level)) return nullptr;
    return integer(supported && seat>=0 && type>=0 && level>=0 && QqtRoomPetAppearance::Refresh(seat,type,level));
}
static PyObject* adventureDifficultyReady(PyObject*, PyObject*) {
    return integer(supported && QqtDifficultyNative::Install() && QqtAdventureNotices::Install());
}
static PyObject* adventureNoticeReady(PyObject*, PyObject*) {
    return integer(QqtMemoryRuntime::ExistingNoticeReady(supported));
}
static PyObject* petEggsReady(PyObject*, PyObject*) {
    return integer(supported && activityFactoryInstalled && activityRecycleInstalled && activityPickupBridgeInstalled &&
                   QqtMemoryRuntime::ExistingNoticeReady(supported));
}
static PyObject* blastWaveShop(PyObject*, PyObject* args) {
    int color = 0;
    if (!parse(args, "i", &color)) return nullptr;
#if defined(__i386__)
    if (supported && color >= 0 && color <= 2 && QqtBlastWave::InstallPreviewHooks()) {
        QqtBlastWave::shopPalette = static_cast<unsigned>(color);
        return integer(1);
    }
#endif
    return integer(0);
}
static PyObject* blastWaveRoom(PyObject*, PyObject* args) {
    int roomID = 0, packed = 0;
    if (!parse(args, "ii", &roomID, &packed)) return nullptr;
#if defined(__i386__)
    if (supported && roomID >= 0 && roomID <= 65535 && packed >= 0 && packed <= 65535 &&
        QqtBlastWave::InstallPreviewHooks() && QqtAdventureNotices::Install()) {
        QqtBlastWave::roomPalettes = roomID ? static_cast<unsigned>(packed) : 0;
        return integer(1);
    }
#endif
    return integer(0);
}
static PyObject* blastWaveReady(PyObject*, PyObject*) {
    return integer(supported && QqtAdventureDamage::installed && QqtAdventureNotices::Install());
}
static PyObject* adventureNotice(PyObject*, PyObject*) {
    const auto message=QqtMemoryRuntime::ExistingNotice(supported);
    return buildValue("s",message.c_str());
}
static PyObject* featureCommand(PyObject*, PyObject* args) {
    int inRoom = 0;
    const char* command = nullptr;
    if (!parse(args, "is", &inRoom, &command)) return nullptr;
    return integer(supported && QqtFeatureCommands::Send(inRoom, command));
}
static PyObject* teamStepsReady(PyObject*, PyObject*) {
    return integer(supported && QqtTeamSteps::installed && QqtAdventureNotices::Install());
}
static PyObject* teamStepsReset(PyObject*, PyObject*) {
    QqtTeamSteps::Reset();return integer(1);
}
static PyObject* teamStepsReport(PyObject*, PyObject* args) {
    const char* nonce=nullptr;const char* timeText=nullptr;int boss=0;
    if (!parse(args,"sis",&nonce,&boss,&timeText)) return nullptr;
    uint32_t at=0;std::string report;
    if (supported && QqtTeamSteps::installed && nonce && timeText && boss>=20000 && boss<=65535 &&
        QqtTeamSteps::Number(timeText,at)) report=QqtTeamSteps::Report(nonce,uint16_t(boss),at);
    return buildValue("s",report.c_str());
}
#include "../qqt-features/adventure_damage_python.h"
#include "../qqt-features/npc_damage_trace.h"
// Runtime health is a bounded local diagnostic: no UIN, key, nonce,
// address, sampled bytes, arbitrary reader or Python-controlled scope.
static PyObject* memoryMonitorHealth(PyObject*, PyObject*) {
    const auto value=QqtMemoryRuntime::DiagnosticJSON();
    return buildValue("s",value.c_str());
}
static PyObject* memoryMonitorRetryOwner(PyObject*, PyObject*) {
    return integer(supported && QqtMemoryRuntime::RetryOnOwner());
}
#include "../qqt-features/petrification_python.h"
#include "../qqt-features/jie_prince_python.h"
#include "../qqt-features/match_start_python.h"
static PyObject* inventoryIDs(PyObject*, PyObject*) { return integer(supported && QqtInventoryIDs::install()); }
static PyObject* practiceCheckpointLoadingPy(PyObject*, PyObject*) {
    using namespace practice_checkpoint;
    const bool active = !g_watchOnly && (g_phase == Phase::Rebuild || g_phase == Phase::Replay || g_phase == Phase::Verify);
    const uint32_t total = g_package.savedTick - g_package.startTick;
    const uint32_t done = g_phase == Phase::Rebuild ? 0 : std::min(total, g_replayClock - g_package.startTick);
    const uint32_t wall = active && g_replayInstallReal ? realTick() - g_replayInstallReal : 0;
    const uint64_t estimate = done ? uint64_t(total - done) * std::max(1u, wall) / done : 1000;
    return buildValue("(iiiii)", active ? 1 : 0, int(done), int(total),
        int(std::min<uint64_t>(estimate, 3600000)), int(wall));
}
static PyObject* practiceCheckpointStatusPy(PyObject*, PyObject*) {
    practiceCheckpointInit();
    const auto& state = practice_checkpoint::status();
    return buildValue("(iiiiiiiiKKs)",
                      state.installed ? 1 : 0,
                      static_cast<int>(practice_checkpoint::phase()),
                      state.recording ? 1 : 0,
                      state.invalid ? 1 : 0,
                      static_cast<int>(state.entries),
                      static_cast<int>(state.firstTick),
                      static_cast<int>(state.savedTick),
                      static_cast<int>(state.lastResult),
                      static_cast<unsigned long long>(state.generation),
                      static_cast<unsigned long long>(state.lastHash),
                      state.message);
}
static PyObject* practiceCheckpointSavePy(PyObject*, PyObject* args) {
    int slot = 1;
    if (!parse || !parse(args, "|i", &slot)) return nullptr;
    practiceCheckpointSave(static_cast<unsigned>(slot));
    return integer(static_cast<int>(practice_checkpoint::status().lastResult));
}
static PyObject* practiceReplaySave(PyObject*, PyObject* args) {
    if (!practicePositionCanRecord())
        return integer(static_cast<int>(practice_checkpoint::Refusal::ReplayOrder));
    int slot = 1;
    if (!parse(args, "|i", &slot)) return nullptr;
    practiceCheckpointInit();
    if (!inPractice() || !practiceAdventure ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle)
        return integer(static_cast<int>(practice_checkpoint::Refusal::NotPractice));
    auto* game = field<void*>(clientLayer(), 0x7d4);
    if (!game || field<int>(game, 8) != 1) return integer(static_cast<int>(practice_checkpoint::Refusal::NotLive));
    practice_checkpoint::CaptureOptions options;
    options.rule = static_cast<uint16_t>(practiceNativeRule);
    options.level = static_cast<uint8_t>(practiceLevel);
    options.role = static_cast<uint8_t>(practiceRole);
    options.infinite = practiceInfinite ? 1 : 0;
    options.bubbles = practiceBubbles ? 1 : 0;
    options.unlockRegions = practiceUnlockRegions ? 1 : 0;
    options.oneCross = practiceOneCross ? 1 : 0;
    options.breakHard = practiceBreakHard ? 1 : 0;
    options.monsterFrozen = practiceMonsterFrozen ? 1 : 0;
    options.monsterNoSkills = practiceMonsterNoSkills ? 1 : 0;
    options.bubblePositionCorrection = practiceBubblePositionCorrection ? 1 : 0;
    options.grantItems = practiceGrantedScene ? 1 : 0;
    options.latencyMs = static_cast<uint16_t>(practiceLatencyMs);
    qqt_practice_checkpoint_v2::Package package;
    auto code = practice_checkpoint::makePackage(options, field<uint32_t>(game, 0x4b48), package);
    if (code == practice_checkpoint::Refusal::Ok)
        code = QqtPracticeDataReplay::Save(static_cast<unsigned>(slot), package);
    practice_checkpoint::setResult(code, code == practice_checkpoint::Refusal::Ok ?
        "compact native input replay saved" : "native input replay save refused");
    return integer(static_cast<int>(code));
}
static PyObject* practiceReplayInfo(PyObject*, PyObject* args) {
    int slot = 1;
    if (!parse(args, "|i", &slot)) return nullptr;
    qqt_practice_checkpoint_v2::Package package;
    uint32_t bytes = 0;
    const auto code = QqtPracticeDataReplay::Load(static_cast<unsigned>(slot), package, &bytes);
    return buildValue("(iiiiiiii)", code == practice_checkpoint::Refusal::Ok ? 1 : 0,
        int(package.mapId), int(package.practiceLevel), int(package.practiceRole),
        int(package.savedTick - package.startTick), int(bytes), int(package.savedAtUnix), slot);
}
static PyObject* practiceReplayPlay(PyObject*, PyObject* args) {
    int slot = 1;
    if (!parse(args, "|i", &slot)) return nullptr;
    if (!inPractice() || !practiceAdventure) return integer(static_cast<int>(practice_checkpoint::Refusal::NotPractice));
    qqt_practice_checkpoint_v2::Package package;
    const auto code = QqtPracticeDataReplay::Load(static_cast<unsigned>(slot), package);
    if (code != practice_checkpoint::Refusal::Ok) return integer(static_cast<int>(code));
    practice_checkpoint::stopWatching();
    practiceLevel = package.practiceLevel;
    practiceRole = package.practiceRole;
    practiceUnlockRegions = practiceOneCross = practiceBreakHard = false;
    practiceMonsterFrozen = practiceMonsterNoSkills = false;
    practiceBubblePositionCorrection = false;
    practiceBubbleCorrectionReset();
    practiceInfinite = false;
    practiceBubbles = false;
    practiceLatencyMs = 0;
    if (!practice_checkpoint::beginRestore(std::move(package), true))
        return integer(static_cast<int>(practice_checkpoint::Refusal::ReplayOrder));
    return integer(0);
}
static PyObject* practiceReplayStatus(PyObject*, PyObject*) {
    using namespace practice_checkpoint;
    const uint32_t duration = g_package.savedTick - g_package.startTick;
    return buildValue("(iiiiiiii)", g_watchOnly ? 1 : 0, int(phase()),
        int(g_watchOnly ? g_replayClock - g_package.startTick : 0), int(duration),
        int(g_watchSpeed), g_watchPaused ? 1 : 0, int(status().lastResult),
        phase() == Phase::PlaybackHold ? 1 : 0);
}
static PyObject* practiceReplayControl(PyObject*, PyObject* args) {
    int speed = 1, paused = 0;
    if (!parse(args, "ii", &speed, &paused)) return nullptr;
    if (!practice_checkpoint::g_watchOnly || (speed != 1 && speed != 2 && speed != 4) ||
        (paused != 0 && paused != 1)) return integer(0);
    practice_checkpoint::watchControl(static_cast<unsigned>(speed), paused != 0);
    return integer(1);
}
static PyObject* practiceReplayStop(PyObject*, PyObject*) {
    practice_checkpoint::stopWatching();
    return integer(1);
}
static PyObject* practiceCheckpointRestorePy(PyObject*, PyObject* args) {
    int slot = 1;
    if (!parse || !parse(args, "|i", &slot)) return nullptr;
    practiceCheckpointRestore(static_cast<unsigned>(slot));
    return integer(static_cast<int>(practice_checkpoint::status().lastResult));
}
static PyObject* practiceCheckpointSchemasPy(PyObject*, PyObject*) {
    practiceCheckpointInit();
    unsigned moves = 0, bubble = 0, pickup = 0, active = 0, frames = 0;
    for (const auto& entry : practice_checkpoint::g_entries) {
        if (entry.kind == qqt_practice_checkpoint_v2::Kind::LocalMove) ++moves;
        else if (entry.kind == qqt_practice_checkpoint_v2::Kind::Frame) ++frames;
        else if (entry.kind == qqt_practice_checkpoint_v2::Kind::LocalAction) {
            if (entry.schema == qqt_practice_checkpoint_v2::kSchemaBubblePlace) ++bubble;
            else if (entry.schema == qqt_practice_checkpoint_v2::kSchemaPickupContact) ++pickup;
            else if (entry.schema == qqt_practice_checkpoint_v2::kSchemaActiveItem ||
                     entry.schema == qqt_practice_checkpoint_v2::kSchemaActiveItem2) ++active;
        }
    }
    return buildValue("(iiiii)", static_cast<int>(moves), static_cast<int>(bubble),
                      static_cast<int>(pickup), static_cast<int>(active),
                      static_cast<int>(frames));
}
static PyObject* practiceCheckpointDiagPy(PyObject*, PyObject*) {
    practiceCheckpointInit();
    const auto& state = practice_checkpoint::status();
    return buildValue("(iiiiKK)",
                      static_cast<int>(state.firstTick),
                      static_cast<int>(practice_checkpoint::g_constructClock),
                      static_cast<int>(practice_checkpoint::g_startWallMs),
                      static_cast<int>(practice_checkpoint::g_startRng),
                      static_cast<unsigned long long>(practice_checkpoint::g_initialHash),
                      static_cast<unsigned long long>(practice_checkpoint::g_startElapsed));
}
static PyObject* practiceCheckpointHashPy(PyObject*, PyObject*) {
    practiceCheckpointInit();
    qqt_practice_checkpoint_native::HashReport report;
    if (!practice_checkpoint::hashScene(report)) return integer(0);
    return buildValue("(KKiii)", static_cast<unsigned long long>(report.value),
                      static_cast<unsigned long long>(practiceCheckpointRuntimeHash()),
                      static_cast<int>(report.actors), static_cast<int>(report.bubbles),
                      static_cast<int>(report.items));
}
static PyObject* practiceCheckpointInventoryPy(PyObject*, PyObject*) {
    practiceCheckpointInit();
    qqt_practice_checkpoint_native::SceneView v;
    if (!qqt_practice_checkpoint_native::view(v)) return buildValue("(ii)", 0, 0);
    qqt_practice_checkpoint_native::InventoryView inv;
    const bool ok = qqt_practice_checkpoint_native::readInventory(
        qqt_practice_checkpoint_native::statsOf(v.player), inv);
    return buildValue("(iiiiiiiiiiiiiiiii)",
        static_cast<int>(ok ? 1 : 0), static_cast<int>(inv.base), static_cast<int>(inv.total), static_cast<int>(inv.slots[0].item), static_cast<int>(inv.slots[0].count), static_cast<int>(inv.slots[1].item), static_cast<int>(inv.slots[1].count), static_cast<int>(inv.slots[2].item), static_cast<int>(inv.slots[2].count), static_cast<int>(inv.slots[3].item), static_cast<int>(inv.slots[3].count), static_cast<int>(inv.slots[4].item), static_cast<int>(inv.slots[4].count), static_cast<int>(inv.slots[5].item), static_cast<int>(inv.slots[5].count), static_cast<int>(inv.slots[6].item), static_cast<int>(inv.slots[6].count));
}
static PyObject* practiceCheckpointItemsPy(PyObject*, PyObject*) {
    practiceCheckpointInit();
    static char text[32768];
    std::vector<qqt_practice_checkpoint_native::ItemCell> items;
    if (!qqt_practice_checkpoint_native::collectItemCells(items)) return buildValue("s", "");
    size_t at = 0;
    text[0] = 0;
    for (size_t i = 0; i < items.size(); ++i) {
        const int written = std::snprintf(text + at, sizeof(text) - at, "%s%d:%d:%u",
            i ? ";" : "", items[i].row, items[i].col,
            static_cast<unsigned>(items[i].id));
        if (written <= 0 || static_cast<size_t>(written) >= sizeof(text) - at) break;
        at += static_cast<size_t>(written);
    }
    return buildValue("s", text);
}
#ifdef QQT_PRACTICE_QA
static PyObject* practiceQaRestoreBudget(PyObject*, PyObject* args) {
    int budget = 0;
    if (!parse(args, "i", &budget)) return nullptr;
    if (!supported || budget < 1 || budget > 2048 ||
        practice_checkpoint::phase() != practice_checkpoint::Phase::Idle) return integer(0);
    practice_checkpoint::g_qaReplayStepBudget = static_cast<unsigned>(budget);
    return integer(1);
}
static PyObject* newbieHeadStubStats(PyObject*, PyObject*) {
    const auto value = QqtNewbieHeadNameProbe::StubStatsJSON();
    return buildValue("s", value.c_str());
}
static PyObject* newbieHeadStubReset(PyObject*, PyObject*) {
    QqtNewbieHeadNameProbe::ResetStubStats();
    return integer(1);
}
// Isolated acceptance only. The capture export belongs to the test D3D DLL;
// regular player builds have neither this method nor that DLL export.
static PyObject* practiceQaCapture(PyObject*, PyObject* args) {
    int slot = 0;
    if (!parse(args, "i", &slot)) return nullptr;
    if (!supported || slot < 0 || slot > 99) return integer(-1);
    HMODULE renderer = GetModuleHandleW(L"d3d8.dll");
    using Capture = HRESULT(__cdecl*)(const wchar_t*);
    const auto capture = renderer ? reinterpret_cast<Capture>(
        GetProcAddress(renderer, "CaptureCurrentGfxAssetPng")) : nullptr;
    if (!capture) return integer(-2);
    wchar_t path[MAX_PATH] = {};
    if (!clientPath(path, L"practice-saves")) return integer(-3);
    CreateDirectoryW(path, nullptr);
    wchar_t relative[80] = {};
    std::swprintf(relative, 80, L"practice-saves\\qa-frame-%02d.png", slot);
    if (!clientPath(path, relative)) return integer(-3);
    const HRESULT initialized = CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);
    const HRESULT result = capture(path);
    if (SUCCEEDED(initialized)) CoUninitialize();
    return integer(static_cast<int>(result));
}
#endif
#include "section_role_native_bindings.h"
#include "position_native_bindings.h"
#include "mp4_native_bindings.h"
#include "practice_training_keys_native.h"

static PyObject* npcSpawnImmunityStatus(PyObject*, PyObject*) {
    const auto& s = QqtNpcSpawnImmunity::QQT_NpcSpawnImmunityV1;
    return buildValue("(iiiiiiiiii)", int(s.installedFlag), int(s.layoutPass), int(s.planPass),
        int(s.failedPin), int(s.records), int(s.recorded), int(s.blocked), int(s.applied),
        int(s.stale), int(s.overflow));
}
static PyObject* npcRateStatus(PyObject*, PyObject*) {
    const auto snapshot = qqt_npc_tick_rate::snapshot();
    const auto& scene = snapshot.scene;
    const auto& ai = snapshot.aiAll;
    char actors[8192] = {};
    size_t length = 0;
    for (uint32_t i = 0; i < snapshot.actorCount && length + 96 < sizeof(actors); ++i) {
        const auto& actor = snapshot.actors[i];
        const int written = std::snprintf(actors + length, sizeof(actors) - length,
            "%u:%llu:%llu;", actor.id, static_cast<unsigned long long>(actor.ticks),
            static_cast<unsigned long long>(actor.passedMs));
        if (written < 0 || static_cast<size_t>(written) >= sizeof(actors) - length) break;
        length += static_cast<size_t>(written);
    }
    return buildValue("(iiiKKKKKKKKis)", int(snapshot.installed), int(snapshot.installCode),
        int(snapshot.actorCount), static_cast<unsigned long long>(scene.calls),
        static_cast<unsigned long long>(scene.steps), static_cast<unsigned long long>(scene.skipped),
        static_cast<unsigned long long>(scene.passedMs), static_cast<unsigned long long>(ai.frames),
        static_cast<unsigned long long>(ai.steps), static_cast<unsigned long long>(ai.passedMs),
        static_cast<unsigned long long>(ai.refusedFrames), int(ai.listActors), actors);
}

// Read-only diagnostics for the shared NPC scheduler gate.  Counters never
// feed the scheduling decision; the tuple is stable for Root's live checks.
static PyObject* npcSchedulerRateStatus(PyObject*, PyObject*) {
    const auto snapshot = qqt_npc_tick_rate::snapshot();
    const auto& sched = snapshot.scheduler;
    return buildValue("(iiKKKKKiii)", int(snapshot.schedulerInstalled),
        int(snapshot.schedulerInstallCode),
        static_cast<unsigned long long>(sched.calls),
        static_cast<unsigned long long>(sched.passed),
        static_cast<unsigned long long>(sched.skipped),
        static_cast<unsigned long long>(sched.passthrough),
        static_cast<unsigned long long>(sched.unsupported),
        int(sched.lastFps), int(sched.lastClock), int(sched.lastElapsed));
}

static PyObject* competitiveContactState(PyObject*,PyObject*) {
    AcquireSRWLockShared(&qqt_activity_pickups::lock);
    const auto notices=qqt_activity_pickups::batchNotices,dispatches=qqt_activity_pickups::batchDispatches,
        preserved=qqt_activity_pickups::preservedDuringClear;
    ReleaseSRWLockShared(&qqt_activity_pickups::lock);
    return buildValue("(iiiiiii)",int(QqtCompetitiveContacts::encounter.wire),
        int(QqtCompetitiveContacts::encounter.role),int(qqt_competitive_boss_contact::diagnostics().calls),int(QqtCompetitiveContacts::pickupChecks),
        int(notices),int(dispatches),int(preserved));
}
static PyObject* disconnectBegin(PyObject*, PyObject* args) {
    unsigned long uin=0;if(!parse(args,"k",&uin))return nullptr;
    return integer(supported && QqtDisconnectConfirmation::Begin(static_cast<uint32_t>(uin)));
}
static PyObject* disconnectCancel(PyObject*, PyObject*) { QqtDisconnectConfirmation::Cancel();return integer(1); }
static PyObject* disconnectReady(PyObject*, PyObject*) {
    const auto command=QqtDisconnectConfirmation::Ready();return buildValue("s",command.c_str());
}
static PyMethodDef methods[] = {
    {"disconnect_cancel",disconnectCancel,1,"Cancel confirmation before explicit section logout."},
    {"disconnect_begin",disconnectBegin,1,"Start a new local section confirmation challenge."},
    {"disconnect_ready",disconnectReady,1,"Poll the authenticated section registration command."},
    {"competitive_contacts_state", competitiveContactState, 1, "Read current competitive Boss contact and stationary pickup counters."},
    {"inventory_ids", inventoryIDs, 1, "Use uint16 IDs for acknowledged inventory lookups"},
    {"practice_mp4_start", practiceMp4StartPy, 1, "Start a local 60 fps MP4 of the practice viewport."},
    {"practice_mp4_stop", practiceMp4StopPy, 1, "Pause recording and finalize this local MP4 asynchronously."},
    {"practice_mp4_status", practiceMp4StatusPy, 1, "State, frame counts, trim counts, duration, size, local path and error."},
    {"practice_mp4_open_dir", practiceMp4OpenDirPy, 1, "Open the install-local practice-videos directory on user request."},
    {"practice_role_restore_status", practiceSectionRoleStatusPy, 1, "Read the CSection role snapshot/restore result; contains no account IDs."},
    {"practice_position_restore_save", practicePositionSavePy, 1, "Save local player and living-monster positions, without a scene replay."},
    {"practice_position_restore_restore", practicePositionRestorePy, 1, "Restore positions only; bubbles, effects, timers and health continue."},
    {"practice_position_restore_status", practicePositionStatusPy, 1, "Read position slot and recording gate; final field is apply time in microseconds."},
    {"practice_position_restore_mode", practicePositionModePy, 1, "F5/F9 mode: 1 positions, 0 complete checkpoint (default). A real change needs one F5 before F9."},
    {"practice_restore_mode_status", practiceRestoreModeStatusPy, 1, "(needs_save, last_saved_mode, current_mode); read-only, mode -1/0/1."},
    {"practice_restore_mode_reset", practiceRestoreModeResetPy, 1, "Restart flow: require a fresh F5 and clear the position snapshot; disk saves are kept."},
    {"practice_restart_context", practiceRestartContextPy, 1, "Read-only active practice (active, map_id, level, role) for the restart flow; no account data."},
    {"practice_mp4_keys_permit", practiceMp4KeysPermitPy, 1, "UI lease for the 1/2 MP4 digit hotkeys: 1 = game screen and no edit focus, 0 = revoke."},
    {"practice_mp4_keys_status", practiceMp4KeysStatusPy, 1, "(permitted, presses, starts, stops, blocked, failed, lease_age_ms) read-only."},
    {"practice_training_keys_permit", practiceTrainingPermitPy, 1, "UI lease for the 3/4 training digits: 1 = practice game screen, no edit focus, no message box, no replay."},
    {"practice_training_hotkey", practiceTrainingHotkeyPy, 1, "Consumptive read of an accepted 3 (infinite health + bubbles) or 4 (restart) press; 0 when none."},
    {"practice_training_keys_status", practiceTrainingStatusPy, 1, "(permitted, presses, accepted, blocked, pending, lease_age_ms, last_accepted_ms) read-only."},
    {"practice_bubble_buffer_permit", practiceBubbleBufferPermitPy, 1, "Removed buffer compatibility call; always 0, no state or input hooks."},
    {"practice_bubble_buffer_status", practiceBubbleBufferStatusPy, 1, "Removed buffer compatibility status: sixteen constant zeroes."},
    {"npc_rate_status", npcRateStatus, 1, "Read-only NPC64 actor and AI counters; player input remains at the selected frame rate."},
    {"npc_spawn_immunity_status", npcSpawnImmunityStatus, 1, "Read installed/layout/plan flags, failed pin, NPC records, HP writes blocked/applied, stale scene drops and overflow; no account or HP values."},
    {"npc_scheduler_rate_status", npcSchedulerRateStatus, 1, "Read-only shared NPC scheduler gate: installed/code, calls, NPC pass/skip, non-NPC pass, fps, clock, elapsed."},
    {"practice_replay_save", practiceReplaySave, 1, "Save compact native input data (0 means success), without overwriting F5 checkpoint."},
    {"practice_replay_info", practiceReplayInfo, 1, "Read bounded local replay-slot metadata."},
    {"practice_replay_play", practiceReplayPlay, 1, "Watch data through the native engine, read-only with final state verification."},
    {"practice_replay_status", practiceReplayStatus, 1, "Read playback progress, pause, speed and verified completion."},
    {"practice_replay_control", practiceReplayControl, 1, "Set local data playback speed 1/2/4 and pause 0/1."},
    {"practice_replay_stop", practiceReplayStop, 1, "Release the local read-only replay and restore the real clock."},
#ifdef QQT_PRACTICE_QA
    {"practice_qa_restore_budget", practiceQaRestoreBudget, 1, "Isolated same-file restore benchmark budget; QA only."},
    {"newbie_head_stub_stats", newbieHeadStubStats, 1, "Actual native colour push execution evidence; QA only."},
    {"newbie_head_stub_reset", newbieHeadStubReset, 1, "Reset bounded native colour push evidence; QA only."},
    {"practice_qa_capture", practiceQaCapture, 1, "Test D3D frame capture into a fixed local QA slot."},
#endif
    QQT_PETRIFICATION_METHODS
    {"jie_prince_view", jiePrinceView, 1, "Read current Jie Prince labels and cast notices on the scene thread."},
    {"memory_monitor_health",memoryMonitorHealth,1,"Local memory monitor registration, real callback and sampling health counters."},
    {"memory_monitor_retry_owner",memoryMonitorRetryOwner,1,"Retry unavailable memory-monitor registration on its existing owner thread."},
    QQT_ADVENTURE_DAMAGE_METHODS
    {"adventure_difficulty_ready",adventureDifficultyReady,1,"Server-owned stage difficulty; verified combat hooks and authenticated control."},
    {"team_steps_ready",teamStepsReady,1,"Install stage-scoped local movement policy collection."},
    {"team_steps_reset",teamStepsReset,1,"Discard the previous account movement scope."},
    {"team_steps_report",teamStepsReport,1,"Read an immutable death-cut movement report; empty is Unknown/pending."},
    {"workbook_delivery_status", qqt_workbook_dispatch::deliveryStatus, 1, "Read C7-C10 round journal and physical delivery counters on the UI thread."},
    {"pet_sale_notice_ready", adventureNoticeReady, 1, "Opt in to authenticated private pet card sale receipts."},
    {"room_signup_ready", adventureNoticeReady, 1, "Opt in to authenticated room signup snapshots."},
    {"room_pet_operation_ready", adventureNoticeReady, 1, "Receive durable tokenized room pet operation receipts."},
    {"room_pet_appearance_ready", roomPetAppearanceReady, 1, "Install waiting-room pet appearance synchronization."},
    {"room_pet_appearance", roomPetAppearance, 1, "Refresh an existing waiting-room seat's pet on the UI thread."},
    {"feature_command", featureCommand, 1, "Send an allowlisted UI control on the authenticated connection without consuming human chat quota."},
    {"feature_command_preserve_chat", featureCommand, 1, "Send an allowlisted UI control while preserving the player's chat route and input."},
    QQT_ITEM_KEYS_METHODS
    {"pet_codex_notice_ready", adventureNoticeReady, 1, "Opt in to authenticated private codex records, independent of native chat callbacks."},
    {"today_adventure_ready", adventureNoticeReady, 1, "Install the receiver supporting the server's daily adventure route."},
    {"today_competitive_ready", adventureNoticeReady, 1, "Receive the server's current GM-selected competitive mode."},
    {"room_preview_ready", adventureNoticeReady, 1, "Receive read-only map difficulty for visible lobby rooms."},
    {"friend_track_ready", adventureNoticeReady, 1, "Install the receiver supporting private friend tracking replies."},
    {"combine_batch_ready", adventureNoticeReady, 1, "Install the receiver supporting atomic batch crafting receipts."},
    {"contest_configure", QqtContest::Configure, 1, "Enable a server-armed event, without changing ordinary practice."},
    {"contest_status", QqtContest::Status, 1, "Individual damage report sequence, total and pending acknowledgements."},
    {"pet_eggs_ready", petEggsReady, 1, "Require the native egg and private notice hooks before opting in."},
    {"blast_wave_shop", blastWaveShop, 1, "Set the equipped shop actor's flame palette."},
    {"blast_wave_room", blastWaveRoom, 1, "Set the current room's verified seat palettes."},
    {"blast_wave_ready", blastWaveReady, 1, "Advertise the installed owner-specific flame renderer."},
    {"adventure_notice_ready", adventureNoticeReady, 1, "Install the private state receiver before enabling server notifications."},
    {"screen_start", QqtScreen::Start, 1, "Open a server-authorized, read-only battle viewport channel."},
    {"screen_stop", QqtScreen::Halt, 1, "Close this client's battle viewport channel."},
    {"screen_tick", QqtScreen::Tick, 1, "Authorize capture only while the battle UI is drawing."},
    {"screen_status", QqtScreen::Status, 1, "View mode, connection state, received frames and frame age."},
    {"screen_replay_status", QqtScreen::ReplayStatus, 1, "Verified replay state, format, elapsed time, duration and acknowledged last frame."},
    {"screen_set_roster", QqtScreen::SetRoster, 1, "Attach the current match's seat, account and nickname list to viewport JPEGs."},
    {"screen_roster", QqtScreen::Roster, 1, "Read the roster from this authorized view, with its change counter."},
    {"adventure_notice", adventureNotice, 1, "Drain one authenticated private adventure state record on the UI thread."},
    {"login_fps", loginFPS, 1, "Read/save native startup FPS; changes take effect after restart."},
    {"login_operation_hz", loginOperationHz, 1, "Read/save the [Timing] local1024Enabled switch as 0/1024; changes take effect after restart and never touch a live scene."},
    {"login_operation_mode", loginOperationMode, 1, "Read/save the same [Timing] local1024Enabled switch as 0/1; retired smooth and unlimited modes are rejected."},
    {"login_operation_policy", loginOperationPolicy, 1, "Read the independent-switch value; operation-priority scheduling is not selectable and writes other than that value are rejected."},
    {"local_operation_status", localOperationStatus, 1, "Read operation installer/enablement state and this session's call counters; enablement is the saved local1024Enabled value."},
    {"world_damage_status", worldDamageStatus, 1, "Read contact-damage cadence installation and passive call/scan/skip/fallback counters."},
    {"local_operation_timing_control", localOperationTimingControl, 1, "Start/stop bounded UI-thread operation timing aggregation for this scene; off by default, no file writes."},
    {"local_operation_timing_status", localOperationTimingStatus, 1, "Read channel 0 player intervals, 1 world intervals, 2 inclusive layer duration; fixed QPC histogram, not Present FPS."},
    {"explosion_window_status", explosionWindowStatus, 1, "Read installed hook and desired fresh-default lifetime, pseudo scope, historical replay scope; not proof of a hit or an existing flame lifetime."},
    {"local_operation_hud_status", localOperationHUDStatus, 1, "Read native FPS HUD: installed visibility/format hooks, the native value/text and completed calls; the visible string is the measured input rate in a scene."},
    {"local_operation_measured_hz", localOperationMeasuredHz, 1, "Read completed local-player updates per second for this scene, or -1 before a live sample; independent of the visible HUD value."},
    {"login_action", loginAction, 1, "1 opens account registration on request; 2 minimizes this client."},
    {"runtime_admission", runtimeAdmission, 1, "Fresh local runtime admission: 1 pending, 2 clear, 3 denied, 4 incomplete."},
    {"native_record_save_failed", nativeRecordSaveFailed, 1, "Consume a local native replay save failure."},
    {"native_replay_open_failed", nativeReplayOpenFailed, 1, "Consume a native replay open failure."},
    {"runtime_admission_notice", runtimeAdmissionNotice, 1, "Explain a local admission denial before this game exits."},
    {"saved_login", savedLogin, 1, "Read this Windows user's saved account for this installation/server."},
    {"remember_login", rememberLogin, 1, "Save after successful login; two empty strings remove the credential."},
    {"appearance", setAppearance, 1, "0 shows outfits; 1 hides self; 2 hides all humans; 3 shows only self."},
    {"appearance_mode", appearanceMode, 1, "Saved local appearance preference."},
    {"appearance_matrix", getAppearanceMatrix, 1, "Local display columns."},
    {"appearance_matrix_set", setAppearanceMatrix, 1, "Save local display columns."},
    {"practice_map", practiceMap, 1, "Select the next local free-practice map."},
    {"practice_setup", practiceSetup, 1, "Map, competitive/PVE mode, level, native rule and optional two objective cells."},
    {"practice_character", practiceCharacter, 1, "Select a supported character for the next local free-practice scene."},
    {"practice_native_record", practiceNativeRecord, 1, "Local adventure practice recording request: 1 begin, 2 stop, 0 refused; request only."},
    {"practice_native_save_safe", practiceNativeSaveSafe, 1, "Save a complete verified native data recording."},
    {"practice_record_diagnostics", practiceRecordDiagnostics, 1, "Native recording counters."},
    {"practice_record_channels", practiceRecordChannels, 1, "Native recording capture and file status."},
    {"practice_native_status", practiceNativeStatus, 1, "Verified image, 0x56eec request flag, blockers, mode and game presence; no file claim."},
    {"practice_generation_status", practiceGenerationStatus, 1, "Construction generation low/high, active-game presence, session generation low/high and resets."},
    {"adventure_progress_ready", adventureProgressReady, 1, "Install verified 0..40 courage level and percentage readers."},
    {"practice_status", practiceStatus, 1, "Practice, adventure, health protection, bubbles, pseudo-client latency and support."},
    {"practice_stage_status", practiceStageStatus, 1, "Adventure practice: next-stage ready, living monsters, roster seen, native round-end signal."},
    {"practice_checkpoint_status", practiceCheckpointStatusPy, 1, "Full-scene checkpoint: installed, phase, recording, entries, ticks, result, generation and last hash."},
    {"practice_checkpoint_loading", practiceCheckpointLoadingPy, 1, "Restore-only progress and estimated remaining milliseconds, using real elapsed time."},
    {"practice_checkpoint_save", practiceCheckpointSavePy, 1, "Save the current practice adventure scene to a journal slot (default 1)."},
    {"practice_checkpoint_restore", practiceCheckpointRestorePy, 1, "Rebuild and replay a checkpoint slot, then verify the state hash before returning control."},
    {"practice_checkpoint_hash", practiceCheckpointHashPy, 1, "Read-only current scene hash, practice runtime hash, actor/bubble/item counts."},
    {"practice_checkpoint_inventory", practiceCheckpointInventoryPy, 1, "Read-only player inventory container (base/total and 7 id/count slots); no native getter."},
    {"practice_checkpoint_items", practiceCheckpointItemsPy, 1, "Diagnostic scene item cells as row:col:id; read-only lookup."},
    {"practice_checkpoint_input_status", practiceCheckpointInputStatusPy, 1, "Native input poll install/calls/failures and pending recorded mask."},
    {"practice_checkpoint_diag", practiceCheckpointDiagPy, 1, "Journal start tick, construction clock, construction wall time, start RNG, initial hash and start elapsed."},
    {"practice_checkpoint_schemas", practiceCheckpointSchemasPy, 1, "Captured journal counts: moves, 0x0FA3, 0x0FAC, 0x0FAF/0x0FB0 and frames."},
    {"practice_control", practiceControl, 1, "In adventure practice only: option 0 health, 1 bubbles; enabled 0/1."},
    {"practice_bubble_correction_status", practiceBubbleCorrectionStatus, 1, "Local practice correction: enabled, available, active, remaining, pending ms."},
    {"practice_bubble_correction_control", practiceBubbleCorrectionControl, 1, "Explicit local practice correction switch; disabled by default."},
    {"practice_monster_status", practiceMonsterStatus, 1, "Adventure practice: frozen, no skills, installed capability bits."},
    {"practice_monster_control", practiceMonsterControl, 1, "Adventure practice only: option 0 freeze movement, option 1 forbid new monster skills; independent 0/1 controls."},
    {"practice_extra_status", practiceExtraStatus, 1, "Local adventure region unlock. Retired action fields always 0; old replay decoding is separate."},
    {"practice_extra_control", practiceExtraControl, 1, "Local adventure only: option 0 region unlock; replaced options 1/2 are refused."},
    {"practice_latency", practiceLatency, 1, "Adventure practice pseudo-client latency in milliseconds; 0 disables."},
    {"practice_pending_bubbles", practicePendingBubbles, 1, "Read-only screen positions for pending local bubble previews."},
    {"practice_pending_visual_status", practicePendingVisualStatus, 1, "Native world-pass delayed-bubble preview: installed, frames, sprites, failures, creates, live."},
    {"practice_pending_visual_release", practicePendingVisualRelease, 1, "Release the display-only delayed-bubble visual when leaving the game screen."},
    {"practice_latency_diagnostics", practiceLatencyDiagnostics, 1, "Local pseudo-client counters; contains no accounts or names."},
    {"practice_target_delay_status", practiceTargetDelayStatus, 1, "Pseudo-client player-chase target history: installed, live samples, total samples, substituted calls, last tick."},
    {"practice_target_delay_counters", practiceTargetDelayCounters, 1, "Retained legacy CPlayerAI/command SetTargetCell path (not used by map 1650 303xx chase): installed, calls, chase calls, replaced, live-cell misses, no samples, other callers, repeated same-cell commits, history samples."},
    {"practice_target_delay_trace", practiceTargetDelayTrace, 1, "Readable last-eight legacy CPlayerAI/command commits: caller, actor/id/ai class, original/replaced cell, clocks and result."},
    {"practice_target_chase_status", practiceTargetChaseStatus, 1, "Real state-4 chase interception: installed, goal calls/applied/same, validity calls/forced/passed, gate rejects, missing samples, history size."},
    {"practice_target_chase_trace", practiceTargetChaseTrace, 1, "Readable last-eight real chase decisions: actor class/id, target source, goal/delayed/live cell, clocks and result."},
    {"practice_peer_diagnostics", practicePeerDiagnostics, 1, "Pseudo-peer scene resets, pending messages, pending uploads and delivered uploads."},
    {"practice_scene_status", practiceSceneStatus, 1, "Practice flag, real game/epoch/map, roster counts, Section and Core manager presence."},
    {"available", available, 1, "Whether this exact native client is supported."},
    {"real_secondary_status", realSecondaryStatus, 1, "Real multiplayer NPC route hooks, eligibility, turns, route draws, corrections, path failures and fallback draws."},
    {"real_boss_secondary_status", realBossSecondaryStatus, 1, "Read-only competitive Boss branch counters; lastNativeX/Y are sprite coords before the cut and lastDrawX/Y are values returned at the Boss-specific display cut (not sampled after drawCharacter); lastOffset is Q10."},
    {"diagnostics", diagnostics, 1, "Local map/render counters; contains no accounts or names."},
    {"phase_status", phaseStatus, 1, "Practice, activation state, progress ms, native row and column."},
    {"activity_carrier_view",activityCarrierView,1,"Read independent activity carrier sprites in camera coordinates."},
    {"petrification_status", petrificationStatus, 1, "Installed, pending, delayed and shelter-immunity counters."},
    QQT_MATCH_START_METHODS
    {nullptr, nullptr, 0, nullptr}
};
extern "C" __declspec(dllexport) int __cdecl QqtShopFrame(const void* st,void* output,uint32_t* outputLength,const unsigned char* body,uint32_t length,
        uint32_t command,uint32_t unknown,uint32_t sequence,uint32_t routeHi,uint32_t routeLo,uint32_t marker,uint32_t section) {
    return QqtShopAuth::Frame(st,output,outputLength,body,length,command,unknown,sequence,routeHi,routeLo,marker,section);
}
namespace {
struct ShopSessionBinding {
    uint64_t Now() const { return GetTickCount64(); }
    bool Prepare() const { return QqtShopAuth::Prepare(&QqtShopFrame); }
    bool Finish(bool accepted) const { return QqtShopAuth::Finish(accepted); }
};
QqtShopAuth::SessionTransactions<ShopSessionBinding>& shopTransactions() {
    static QqtShopAuth::SessionTransactions<ShopSessionBinding> value(QqtShopAuth::Adapter::Instance());
    return value;
}
}
// A fresh password-verified login installs this transient key before native
// SSO success. It is never exposed to Python, a file, or diagnostic output.
extern "C" __declspec(dllexport) DWORD __stdcall QqtInstallAdventureSession(void* material) {
    if (!material) { shopTransactions().BeginLogin(0,nullptr); QqtMemoryRuntime::CloseMaterial(); return 0; }
    auto copy = *static_cast<QqtAdventureSecurity::SessionMaterial*>(material);
    SecureZeroMemory(material, sizeof(copy));
    const auto generation=shopTransactions().BeginLogin(copy.uin,copy.identity);
    if (!identifyClient()) { shopTransactions().EndLogin(generation,false); QqtMemoryRuntime::CloseMaterial(); SecureZeroMemory(&copy, sizeof(copy)); return 0; }
    auto& hooks = QqtAdventureSecurity::NativeHooks::Instance();
#ifdef QQT_ADVENTURE_SECURITY_TEST
    const DWORD result = hooks.Install(adventureFixtureClient) && hooks.adapter.SetSession(copy) ? 1 : 0;
#else
    const DWORD result = hooks.Install() && hooks.adapter.SetSession(copy) &&
        QqtUDPRecovery::Hooks::Instance().Install() && QqtUDPRecovery::Hooks::Instance().SetSession(copy) ? 1 : 0;
    if (result) QqtUDPRecovery::Retransmit::Instance().Install();
#endif
    QqtMemoryRuntime::InstallSession(copy,result!=0);
    shopTransactions().EndLogin(generation,result!=0);
    SecureZeroMemory(&copy, sizeof(copy));
    return result;
}

extern "C" __declspec(dllexport) DWORD __stdcall QqtFinalizeShopSession(void* material) {
    if(!material)return 0;
    auto copy=*static_cast<QqtShopAuth::FinishMaterial*>(material);
    SecureZeroMemory(material,sizeof(copy));
    DWORD result=0;
    try { result=shopTransactions().Finalize(copy)?1:0; } catch (...) {}
    SecureZeroMemory(&copy,sizeof(copy));
    return result;
}
extern "C" __declspec(dllexport) DWORD __stdcall QqtInstallShopSession(void* material) {
    if(!material)return 0;
    auto copy=*static_cast<QqtShopAuth::SessionMaterial*>(material);
    SecureZeroMemory(material,sizeof(copy));
    DWORD result=0;
    try { result=identifyClient() && shopTransactions().Stage(copy)?1:0; } catch (...) {}
    SecureZeroMemory(&copy,sizeof(copy));
    return result;
}

static qqt_practice_frame_timing::FrameScope gameplayFrameScope() {
    using Scope = qqt_practice_frame_timing::FrameScope;
    if (!supported) return Scope::Interface;
    void* game = currentGame();
    if (!game || (field<int>(game, 8) != 1 && field<int>(game, 8) != 2)) return Scope::Interface;
    void* rule = field<void*>(game, 0x4ea4);
    if (!rule) return Scope::Interface;
    const int mode = field<int>(rule, 8);
    if (mode == 12) {
        void* actor = field<void*>(game, 0x4b34);
        if (localOperationSceneGeneration && game == localOperationConstructedGame && actor &&
            qqt_local_operation_actors::player(field<uintptr_t>(actor, 0)) &&
            field<void*>(actor, 0x3fc) == static_cast<unsigned char*>(game) + 0x1310)
            return Scope::Adventure;
        return Scope::Interface;
    }
    return mode >= 0 && mode <= 13 ? Scope::Competitive : Scope::Interface;
}

// Active startup frame cap for the NPC scheduler gate.  Root's live private
// 256 run (operator-list-current-256/RESULT.json) proved the app singleton
// 0x85F3E0 fields: +0x004 is the module handle (0x400000 in that run) and
// +0x2CC is the real startup cap (256, matching NATIVE-SAMPLES for 64/256).
// Only the three menu caps are trusted; anything else (not yet initialised or
// unknown value) returns 0 so the scheduler keeps its native cadence.
static unsigned activeFrameCap() {
    if (reinterpret_cast<uintptr_t>(GetModuleHandleW(nullptr)) != 0x400000) return 0;
    const auto scope = gameplayFrameScope();
    if (localOperationScope(currentGame())) return 1024;
    const unsigned value = *reinterpret_cast<const unsigned*>(0x85f3e0 + 0x2cc);
    return value == 64 || value == 128 || value == 256 ?
        qqt_practice_frame_timing::effectiveFrameCap(value, scope) : 0;
}

static bool npcLegacy1024ReplayCadence() {
    return inPractice() && practiceAdventure && practiceSceneGeneration &&
        currentGame() == activeConstructedGame && practice_checkpoint::legacyReplayCadence();
}
extern "C" __declspec(dllexport) void __cdecl initqqtfeatures() {
    HMODULE python = GetModuleHandleW(L"python23.dll");
    if (!python) return;
    parse = reinterpret_cast<decltype(parse)>(GetProcAddress(python, "PyArg_ParseTuple"));
    integer = reinterpret_cast<decltype(integer)>(GetProcAddress(python, "PyInt_FromLong"));
    buildValue = reinterpret_cast<decltype(buildValue)>(GetProcAddress(python, "Py_BuildValue"));
    initModule = reinterpret_cast<decltype(initModule)>(GetProcAddress(python, "Py_InitModule4"));
    if (!parse || !integer || !initModule || !buildValue) return;
    supported = identifyClient();
    if (supported) QqtRecording::observeEvent = &observeSelfPlacement;
    if (supported && !QqtRecording::Install()) OutputDebugStringA("QQT QBV: recorder guards unavailable for this client\n");
    if (supported && QqtRecording::installed && !QqtReplay::Install()) OutputDebugStringA("QQT QBV: replay guards unavailable for this client\n");
    if (supported) {
        wchar_t timingPath[MAX_PATH]{};
        if (clientPath(timingPath, L"config\\GameCFG.ini")) {
            if (GetPrivateProfileIntW(L"Timing", L"highResolutionClock", 1, timingPath) == 0)
                WritePrivateProfileStringW(L"Timing", L"highResolutionClock", L"1", timingPath);
            if (GetPrivateProfileIntW(L"options", L"limitfps", 128, timingPath) == 512)
                WritePrivateProfileStringW(L"options", L"limitfps", L"128", timingPath);
        }
        qqt_practice_frame_timing::install(&practiceTraceText);
        qqt_practice_frame_timing::runtimeFrameScope = &gameplayFrameScope;
    }

    // Fixed 64 Hz NPC logic: the display/input cap stays on the 64/128/256
    // menu while the single NPC vtable tick slot is budgeted from the
    // scene clock. The same slot is used by the live frame, the F9
    // replayOneFrame path (0x5C8703) and QBV, so no caller scope is needed.
    if (supported) {
        real_turn::readRouteIntent=&native_npc_intent::read;
        real_turn::invalidateRouteIntent=&native_npc_intent::invalidate;
    }
    if (supported) qqt_npc_tick_rate::install({&practiceTraceText, &activeFrameCap, &npcLegacy1024ReplayCadence});
    // Shared NPC scheduler: gate the two 0x5F43B1 callsites of the scene action
    // registry (game+0x4EC0).  Only NPC actors of the active scene are gated,
    // and only when the active cap is 128/256; players and 64 fps stay native.
    // A failed install leaves the native frame-count behaviour in place.
    if (supported) qqt_npc_tick_rate::installScheduler({&practiceTraceText, &activeFrameCap, &npcLegacy1024ReplayCadence});
    if (supported) QqtAdventureNotices::BindReceiver();
    if (supported) QqtSeatSpawn::Install(redirect);
    if (supported) {
        redirect(0x5df62b, 0x40c900, reinterpret_cast<void*>(&QqtBubbleForge::SetBattleEffectPosition), 0xe8);
        redirect(0x5df6c1, 0x40c900, reinterpret_cast<void*>(&QqtBubbleForge::SetBattleEffectPosition), 0xe8);
    }
    if (supported) QqtForestGrassVisibility::Install();
    if (supported) QqtTrapSpeedBalance::Install();
    if (supported) qqt_banana_slide::install();
    if (supported) QqtHeroBarrelChain::Install();
    if (supported) QqtObjectiveDeparture::Install();
    if (supported) QqtAdventureInvincibility::Install();
    if (supported) QqtAvatarRecoveryProtection::Install();
    if (supported) QqtAdventureReviveProtection::Install(&practiceReviveProtectionScene);
    if (supported) QqtAdventurePeerHitPosition::Install(&adventurePeerHitScene);
    if (supported) QqtAdventureDropRange::Install();
    if (supported) QqtItemKeys::Install();
    if (supported) QqtScreenNameCapture::Install();
    if (supported) QqtPetFollow::Install();
    if (supported) QqtFelineAnimation::Install();
    if (supported) QqtAdventureMaps::Install();
    if (supported) QqtAdventureDamage::Install();
    if (supported) QqtNPCDamageTrace::Install(&practiceInfinite);
    // Record two-second NPC spawn protection at creation. An adventure with
    // one player in GAME_BEGIN skips both the damage gate and the aura.
    if (supported) {
        // Real lifecycle binding: localOperationSceneConstructed() bumps this
        // counter only after the native rule factory (0x5F47A9) succeeded, for
        // online and practice alike (see practice_scene.h). Records from an older
        // construction are discarded instead of trusting an unchanged pointer.
        QqtNpcSpawnImmunity::BindGeneration([]() -> std::uint64_t {
            return localOperationSceneGeneration;
        });
        QqtNpcSpawnImmunity::Install();
    }
    if (supported) installWorldDamageCadence();
    if (supported) {
        QqtAdventureFlameRearm::BindLegacyScene(&practiceLegacyFlameWindowScene);
        QqtAdventureFlameRearm::BindPseudoWindow(&practicePseudoFlameWindowMs);
        QqtAdventureFlameRearm::BindPseudoStart(&practicePseudoFlameStarted);
        QqtAdventureFlameRearm::Install(&practicePseudoFlameWindowScene);
        QqtAdventureFlameLate::Install(&practicePseudoLateFlameScene,
            &practicePseudoLateFlamePlayer, &practicePseudoLateFlameGeneration);
    }
    if (supported) QqtAdventureNotices::Install();
    if (supported) QqtLittleShrimp::install();
    if (supported) (void)QqtMemoryRuntime::InstallOnUI();
    if (supported) QqtMatchPets::Install();
    if (supported) QqtAdventureRegions::Install();
    if (supported) QqtAdventurePlayerRegions::Install(redirect);
    if (supported) QqtAdventureChat::Install();
    // Soccer clocks are independent of optional free-practice installation.
    if (supported) installFootballClock();
    if (supported && !drawInstalled) {
        // Both rule vtables must match the shipped client before changing
        // either one. A partial install would produce different drop plans
        // between ordinary and kick-bomb Boss maps.
        if (*reinterpret_cast<uintptr_t*>(0x7a37f0 + 0x1c) == 0x5f4a7a &&
            *reinterpret_cast<uintptr_t*>(0x7a44fc + 0x1c) == 0x5f4a7a) {
            bossScoreDropsInstalled = replacePointer(0x7a37f0 + 0x1c, 0x5f4a7a,
                reinterpret_cast<void*>(&bossRewardOnHit)) &&
                replacePointer(0x7a44fc + 0x1c, 0x5f4a7a,
                reinterpret_cast<void*>(&bossRewardOnHit));
        }
        if (bossScoreDropsInstalled && *reinterpret_cast<uintptr_t*>(0x7a3ebc) == 0x5fd837) {
            bossDropSyncInstalled = replacePointer(0x7a3ebc, 0x5fd837,
                reinterpret_cast<void*>(&bossDropObserved));
        }
        if (*reinterpret_cast<uintptr_t*>(0x7a37f0 + 0x18) == 0x5f4b16 &&
            *reinterpret_cast<uintptr_t*>(0x7a44fc + 0x18) == 0x5f4b16) {
            bossDeathLimitInstalled = replacePointer(0x7a37f0 + 0x18, 0x5f4b16,
                reinterpret_cast<void*>(&bossDeathWithinWireLimit)) &&
                replacePointer(0x7a44fc + 0x18, 0x5f4b16,
                reinterpret_cast<void*>(&bossDeathWithinWireLimit));
        }
        if (*reinterpret_cast<uintptr_t*>(0x7a4558 + 8) == 0x60c357 &&
            *reinterpret_cast<unsigned char*>(0x60c3a7) == 0xe8 &&
            0x60c3a7 + 5 + field<int32_t>(reinterpret_cast<void*>(0x60c3a7), 1) == 0x60c518) {
            bossPickupInstalled = replacePointer(0x7a4558 + 8, 0x60c357,
                reinterpret_cast<void*>(&bossPickupOnWalk)) &&
                redirect(0x60c3a7, 0x60c518, reinterpret_cast<void*>(&bossMapPickup), 0xe8);
        }
        if (bossPickupInstalled) {
            activityPickupBridgeInstalled=installActivityPickupBridge();
            activityRecycleInstalled=installActivityRecycle();
            activityFactoryInstalled=installActivityFactory();
            const uintptr_t targetCalls[] = {0x5b14af, 0x5b14f3, 0x5b1537, 0x5b1572, 0x5b41d8};
            bool verified = true;
            for (uintptr_t call : targetCalls) {
                auto* code = reinterpret_cast<unsigned char*>(call);
                if (code[0] != 0xe8 || call + 5 + field<int32_t>(code, 1) != 0x5b275e)
                    verified = false;
            }
            if (verified) {
                bossItemTargetInstalled = true;
                for (uintptr_t call : targetCalls)
                    bossItemTargetInstalled = redirect(call, 0x5b275e,
                        reinterpret_cast<void*>(&bossItemTargetCell), 0xe8) && bossItemTargetInstalled;
            }
        }
        QqtPracticeRecordCandidate::LogHook() = &practiceQbvAppend;
        practiceControlsInstalled = replacePointer(0x7a1b7c + 0x0c, 0x5aac41, reinterpret_cast<void*>(&practiceSetHealth))
            && replacePointer(0x7a1b7c + 0x10, 0x5aac9e, reinterpret_cast<void*>(&practiceAddHealth))
            && replacePointer(0x7a1b7c + 0x14, 0x5aad4e, reinterpret_cast<void*>(&practiceSubtractHealth))
            && replacePointer(0x7a1b7c + 0x2c, 0x5aab3b, reinterpret_cast<void*>(&practiceBubbleCapacity))
            && redirect(0x5ae049, 0x5d33ab, reinterpret_cast<void*>(&practiceActivation), 0xe8);
        installRemoteNPCSpeed();
        practiceLatencyInstalled = installPseudoLatency();
        if (practiceLatencyInstalled)
            qqt_practice_bubble_sound::installLoaded(&pseudoBubbleSoundScope);
        installPracticeExtras();
        installPracticeMonsterControls();
        unsigned recordEntryCallers = 0, recordSaveCallers = 0;
        practiceNativeRecordImage = QqtPracticeNativeRecord::VerifyLoadedImage(
            recordEntryCallers, recordSaveCallers);
        // Limit appearance replacement to ordinary 0x0FA3 player placement.
        // 0x10E1 football dispatch, 0x115D mechanical bubbles and 0x1169 NPC
        // skills retain their native styles and never enter these factories.
        bubbleAppearanceInstalled = replaceFunctionReferences(
                0x6084bf, reinterpret_cast<void*>(&receivePlayerBubble))
            && redirect(0x610d07, 0x5cc58f, reinterpret_cast<void*>(&createLocalPlayerBubble), 0xe8)
            && redirect(0x6085b1, 0x5cc58f, reinterpret_cast<void*>(&createRemotePlayerBubble), 0xe8);
        replacePointer(0x7a3680 + 0x14, 0x5eeb8e, reinterpret_cast<void*>(&practiceTutorialHUD));
        DWORD length = GetModuleFileNameW(nullptr, settingsPath, MAX_PATH);
        wchar_t* slash = length && length < MAX_PATH ? wcsrchr(settingsPath, L'\\') : nullptr;
        if (slash && size_t(slash - settingsPath) + 18 < MAX_PATH) {
            wcscpy_s(slash + 1, MAX_PATH - (slash + 1 - settingsPath), L"qqt-features.ini");
            appearance = loadAppearancePreference();
            loadAppearanceMatrix(appearance);
            QqtNameplatePreference::Bind();
        } else settingsPath[0] = 0;
        const bool stoneResourceInstalled = redirect(
            0x40beb5, 0x453a60, reinterpret_cast<void*>(&stoneResource));
        drawInstalled = stoneResourceInstalled &&
            redirect(0x4063a2, 0x425220, reinterpret_cast<void*>(&drawCharacter));
        QqtMatchStart::installed = replacePointer(0x7a1a80, 0x5a2089, reinterpret_cast<void*>(&QqtMatchStart::Begin));
        // A display-scope hook must never gate multiplayer movement recovery.
        appearanceScopesInstalled =
            *reinterpret_cast<uintptr_t*>(0x797058+8*4)==0x4109ec &&
            redirect(0x412990,0x4575d0,reinterpret_cast<void*>(&drawAppearanceRoom)) &&
            redirect(0x407f4f,0x54eb00,reinterpret_cast<void*>(&drawAppearanceLobby)) &&
            replacePointer(0x7a3600+3*4,0x5e1e46,reinterpret_cast<void*>(&drawAppearanceHud));
        // C16 live testing rejected the independent display route: its local
        // target can differ from the host's live target and drift away from
        // the actor coordinates used for collision. Keep ALL four native
        // movement call sites intact until a host-goal owner is validated.
        // Short-circuiting here also excludes the old trajectory/endpoint
        // repair paths; disabling only the draw setter would hide the error.
        constexpr bool enableIndependentSecondaryRoute = false;
        realSecondaryRoutesInstalled = enableIndependentSecondaryRoute &&
            drawInstalled && installRealSecondaryRoutes();
        // Observe the native tick for the bounded out-of-region continuation.
        // The engine still owns receive, advance, alignment and all collisions.
        realSecondaryCornerInstalled = drawInstalled && !realSecondaryRoutesInstalled &&
            redirect(0x5abfb7,0x5d09d6,reinterpret_cast<void*>(&realSecondaryCornerTick),0xe8);
        if (!drawInstalled || !bubbleAppearanceInstalled) appearance=0;
        if (!drawInstalled || !bubbleAppearanceInstalled || !appearanceScopesInstalled) appearanceMatrixEnabled=false;
        QqtFoxTail::install();
        const unsigned char stoneTimer[] = {0xc7,0x86,0xd0,0x03,0x00,0x00,0x10,0x27,0x00,0x00};
        const unsigned char stoneDuration[] = {0xb8,0x10,0x27,0x00,0x00,0xc3};
        const uint32_t fiveSeconds = 5000;
        if (!memcmp(reinterpret_cast<void*>(0x5acc1a), stoneTimer, sizeof(stoneTimer)) &&
            !memcmp(reinterpret_cast<void*>(0x5c0e2e), stoneDuration, sizeof(stoneDuration)) &&
            writeCode(reinterpret_cast<void*>(0x5acc20), &fiveSeconds, sizeof(fiveSeconds)) &&
            writeCode(reinterpret_cast<void*>(0x5c0e2f), &fiveSeconds, sizeof(fiveSeconds)) &&
            redirect(0x5fdc4d, 0x5c0a9f, reinterpret_cast<void*>(&queuePetrification), 0xe8)) {
            petrificationInstalled = true;
            QqtPetrificationEvents::installed = replaceFunctionReferences(0x5fdb18,reinterpret_cast<void*>(&practiceMonsterSkillEvent)) && replaceFunctionReferences(0x5fda38,reinterpret_cast<void*>(&QqtPetrificationEvents::Talk));
        }
        // Preserve map 01's original secondary explosion. These are the
        // three satellite-only dispatch calls, never player kicks or fuses.
        redirect(0x601a50, 0x5d3c1d, reinterpret_cast<void*>(&footballSatelliteMove), 0xe8);
        redirect(0x601af5, 0x5d3c1d, reinterpret_cast<void*>(&footballSatelliteMove), 0xe8);
        redirect(0x601b80, 0x5d3c1d, reinterpret_cast<void*>(&footballSatelliteMove), 0xe8);
        // Return an explosion candidate in this update instead of rearming
        // the legacy 10 ms fuse on every update that lands on the nail.
        constexpr uintptr_t nailFuse = 0x5df863;
        const unsigned char oldNailFuse[] = {0xc7, 0x46, 0x30, 0x0a, 0, 0, 0};
        auto* nailCode = reinterpret_cast<unsigned char*>(nailFuse);
        if (!memcmp(nailCode, oldNailFuse, sizeof(oldNailFuse))) {
            unsigned char branch[] = {0xe9, 0, 0, 0, 0, 0x90, 0x90};
            const auto displacement = static_cast<int32_t>(
                reinterpret_cast<uintptr_t>(&mechanicalNailDetonation) - nailFuse - 5);
            memcpy(branch + 1, &displacement, sizeof(displacement));
            writeCode(nailCode, branch, sizeof(branch));
        }
        practiceInstalled = redirect(0x5c84c2, 0x87c386, reinterpret_cast<void*>(&practiceDecodeMap), 0xe8)
            && redirect(0x5c852c, 0x5f47a9, reinterpret_cast<void*>(&practiceRule), 0xe8)
            && redirect(0x608b2d, 0x5b68d3, reinterpret_cast<void*>(&practiceTeamSpawn), 0xe8)
            && redirect(0x609d3a, 0x5b68d3, reinterpret_cast<void*>(&practiceTeamSpawn), 0xe8)
            && redirect(0x60a645, 0x5b68d3, reinterpret_cast<void*>(&practiceTeamSpawn), 0xe8)
            && redirect(0x60a794, 0x5b68d3, reinterpret_cast<void*>(&practiceTeamSpawn), 0xe8)
            && redirect(0x60b80e, 0x5b68d3, reinterpret_cast<void*>(&practiceTeamSpawn), 0xe8)
            && redirect(0x608b81, 0x5b748f, reinterpret_cast<void*>(&practiceTankBases), 0xe8)
            && redirect(0x60b84c, 0x5b720c, reinterpret_cast<void*>(&practiceBunBases), 0xe8)
            && redirect(0x60a7e8, 0x5b7355, reinterpret_cast<void*>(&practiceSculptureBases), 0xe8)
            && redirect(0x60a683, 0x5b75c9, reinterpret_cast<void*>(&practiceMechanicalBases), 0xe8)
            && redirect(0x5b64b5, 0x5c2ce7, reinterpret_cast<void*>(&practiceSceneItems), 0xe8)
            && redirect(0x5b8046, 0x5d8a77, reinterpret_cast<void*>(&practiceGridTick), 0xe8)
            && redirect(0x5b8052, 0x5d8a77, reinterpret_cast<void*>(&practiceGridTick), 0xe8)
            && redirect(0x5b805e, 0x5d8a77, reinterpret_cast<void*>(&practiceGridTick), 0xe8)
            && replacePointer(0x7a4ac4 + 0x0c, 0x6121ae, reinterpret_cast<void*>(&practiceDeathOverlay))
            && replacePointer(0x7a237c + 4, 0x5c8703, reinterpret_cast<void*>(&practiceTick))
            && replacePointer(0x7a23a0, 0x5c8cef, reinterpret_cast<void*>(&practiceWaves))
            && installPracticeLimits()
            && replacePointer(0x7a37f0 + 0x20, 0x5f4d1f, reinterpret_cast<void*>(&practiceRoundEnd))
            && replacePointer(0x7a429c + 0x20, 0x5f4d1f, reinterpret_cast<void*>(&practiceRoundEnd));
        if (practiceInstalled) installPendingPreview();
        const bool bossDeathInstalled = replaceFunctionReferences(0x606606, reinterpret_cast<void*>(&competitiveBossDeath));
        QqtJiePrinceNative::installed = bossDeathInstalled && practiceInstalled &&
            QqtPetrificationEvents::installed &&
            redirect(0x611485, 0x61151d, reinterpret_cast<void*>(&QqtJiePrinceNative::moveDirection), 0xe8) &&
            replacePointer(0x7a404c, 0x601fec, reinterpret_cast<void*>(&QqtGoldenPrinceNative::harm));
        QqtJiePrinceNative::pursuitInstalled = QqtJiePrinceNative::installed &&
            redirect(0x5df133, 0x5b08e0, reinterpret_cast<void*>(&QqtJiePrinceNative::plantWithEscape), 0xe8) &&
            replacePointer(0x7a359c, 0x5df058, reinterpret_cast<void*>(&QqtJiePrinceNative::choosePursuit));
        if (QqtJiePrinceNative::installed) {
            redirect(0x5b52ca, 0x4053a8, reinterpret_cast<void*>(&QqtGoldenPrinceNative::drawGuard), 0xe8);
            replacePointer(0x7a3390, 0x5d2835, reinterpret_cast<void*>(&QqtGoldenPrinceNative::drawHealthBar));
            if (!practiceLatencyInstalled)
                replacePointer(0x7a41f8, 0x606f28, reinterpret_cast<void*>(&QqtGoldenPrinceNative::explode));
            QqtSceneLanding::bossReserved = &QqtGoldenPrinceNative::reservedCell;
            QqtSceneLanding::birdReserved = &qqt_workbook_dispatch::birdReserved;
            QqtSceneLanding::bossFlight = &QqtGoldenPrinceNative::routeFlight;
            QqtSceneLanding::bossCellFree = &QqtGoldenPrinceNative::freeCell;
            QqtSceneLanding::finishBossFlight = &QqtGoldenPrinceNative::finishFlight;
            QqtSceneLanding::waiting = &QqtGoldenPrinceNative::waiting;
            QqtSceneLanding::retire = &QqtGoldenPrinceNative::retire;
            QqtSceneLanding::desertBird = &qqt_workbook_dispatch::desertBird;
            QqtSceneLanding::excludeBossDropFromBird = &qqt_workbook_dispatch::excludeBossDropFromBird;
            replaceFunctionReferences(0x5ccc77,reinterpret_cast<void*>(&QqtGoldenPrinceNative::nativeDraw));
            activityNativeDraw=reinterpret_cast<uintptr_t>(&QqtGoldenPrinceNative::nativeDraw);
            for(uintptr_t site:{0x487686u,0x4876a9u})
                redirect(site,0x4020ea,reinterpret_cast<void*>(&QqtGoldenPrinceNative::drawNativeFrame),0xe8);
            for(uintptr_t site:{0x5fd9b9u,0x5fdc2du,0x5fdd61u,0x601c10u,0x60430eu,0x604834u,0x605b98u,0x6068b9u})
                redirect(site,0x5d9bbf,reinterpret_cast<void*>(&QqtGoldenPrinceNative::nativeFlight),0xe8);
            for(uintptr_t site:{0x5cf61du,0x5ff261u,0x604711u})
                redirect(site,0x5d9a79,reinterpret_cast<void*>(&QqtGoldenPrinceNative::nativeDrop),0xe8);
            for(uintptr_t site:{0x607848u,0x608418u})
                redirect(site,0x5e2b40,reinterpret_cast<void*>(&QqtGoldenPrinceNative::nativeRecycle),0xe8);
            for(uintptr_t site:{0x607874u,0x6083fau})
                redirect(site,0x5d9a97,reinterpret_cast<void*>(&QqtGoldenPrinceNative::removeExploded),0xe8);
        }
        QqtTeamSteps::installed = bossDeathInstalled && practiceInstalled;
        QqtBossPresentation::installed = drawInstalled && bossDeathInstalled &&
            replacePointer(0x7a237c, 0x5c82bd, reinterpret_cast<void*>(&QqtBossPresentation::destroyScene)) &&
            replacePointer(0x7a237c + 8, 0x5c871c, reinterpret_cast<void*>(&QqtBossPresentation::drawScene));
        replaceFunctionReferences(0x603f01, reinterpret_cast<void*>(&bossPeriodicItemReceived));
        replaceFunctionReferences(0x60546b, reinterpret_cast<void*>(&QqtPickupCapsNative::Request));
        replaceFunctionReferences(0x604db0, reinterpret_cast<void*>(&QqtPickupCapsNative::Notify));
        replaceFunctionReferences(0x6018a7, reinterpret_cast<void*>(&footballDispatchReceived));
        if (!qqt_workbook_dispatch::install(reinterpret_cast<void*>(&bossPeriodicItemDispatch), activityFactoryInstalled?reinterpret_cast<void*>(&activitySceneFactory):nullptr, activityRecycleInstalled?reinterpret_cast<void*>(&activityRecycle):nullptr))
            redirect(0x60e2ea, 0x5e280c, reinterpret_cast<void*>(&bossPeriodicItemDispatch), 0xe8);
        redirect(0x6198c8, 0x5e17c5, reinterpret_cast<void*>(&footballDispatchReady), 0xe8);
    }
    if (supported) {
        // The native FPS text is always visible. The two visibility reads and
        // both sprintf callsites are redirected, and the visible string is
        // replaced by the measured keyboard-acquisition rate in a live scene
        // and by the selected/display-only cap outside one.
        practiceTracef("local-operation native-fps-hud=%u\n", installLocalOperationHUD() ? 1u : 0u);
    }
    // Layer/scene/player input redirects are always reviewed wiring; the extra
    // 1024 Hz pump is installed only when [Timing] local1024Enabled=1. The
    // installer reads that switch itself, so no other path can enable it.
    // Direction releases also need the ordinary Poll when NPC pacing is disabled.
    const bool inputPollReady = supported && practiceInstalled && installPracticeInputPoll();
    if (inputPollReady && qqt_npc_tick_rate::state.enabled && qqt_npc_tick_rate::state.schedulerEnabled) {
        installLocalOperation();
    }
    initModule("qqtfeatures", methods, "QQTang local presentation and practice controls", nullptr, 1012);
    if(supported) QqtInventoryIDs::install();
    qqt_display_build::apply();
}
