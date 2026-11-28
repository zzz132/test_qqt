// Optional Python 2.3 extension for the resource-verified legacy client.
// All native calls run on the client's UI/render thread. No account or
// gameplay equipment data is modified by the appearance switch.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include "inventory_ids.h"
#include "bubble_forge.h"
#include "memory_patch_observer_win32_v2.h"
#include "memory_patch_observer_descriptors_v2.h"

extern "C" __declspec(dllexport) const QqtMemoryPatchObserverV2::Api* __cdecl QQT_MemoryPatchObserverV2() noexcept {
    static const auto api=QqtMemoryPatchObservationV2::MakeApi(QqtMemoryPatchObserverV2::FeaturesDefaultCoverageSHA256,
        QqtMemoryPatchObserverV2::FeaturesDefaultWriters.data(),QqtMemoryPatchObserverV2::FeaturesDefaultWriters.size());
    return &api;
}
#include "display_build.h"
#include "pet_follow.h"
#include "feline_pet_animation.h"
#include "room_pet_appearance.h"
#include "runtime_admission_gate.h"
#include "native_recording.h"
#include "adventure_chat.h"
#include "forest_grass_visibility.h"
#include "trap_speed_balance.h"
#include "hero_barrel_chain.h"
#include "objective_departure.h"
#include "adventure_invincibility.h"
#include "avatar_recovery_protection.h"
#include "adventure_revive_protection.h"
#include "adventure_peer_hit_position.h"
#include "adventure_drop_range.h"
#include "adventure_player_regions.h"
#include "competitive_contacts.h"
#include <wincred.h>
#include <cstdlib>
#include <cstdint>
#include <cstring>
#include <algorithm>
#include "appearance_rules.h"
#include "adventure_maps.h"
#include "practice_health_guard.h"
#include "adventure_notices.h"
#include "petrification_native.h"
#include "petrification_events.h"
#include "team_steps_native.h"
#include "../qqt-features-adapted/practice_recipe_io.h"
#include "../qqt-features-adapted/football_rules.h"

#include "feature_commands.h"
#include "tab_sample_test_native.h"

struct PyObject;
using PyMethod = PyObject* (__cdecl*)(PyObject*, PyObject*);
struct PyMethodDef { const char* name; PyMethod call; int flags; const char* doc; };
static int (__cdecl* parse)(PyObject*, const char*, ...);
static PyObject* (__cdecl* integer)(long);
static PyObject* (__cdecl* buildValue)(const char*, ...);
static PyObject* (__cdecl* initModule)(const char*, PyMethodDef*, const char*, PyObject*, int);
#include "spectator_screen.h"
#include "item_hotkeys_python.h"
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
static bool practiceControlsInstalled = false;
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
static float practiceDeathFirst = 0, practiceDeathSecond = 0;
static bool petrificationInstalled = false;
static unsigned petrificationDelayed = 0;
static unsigned petrificationImmune = 0;
static wchar_t settingsPath[MAX_PATH] = {};

template<class T> static T& field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
template<class T> static T native(uintptr_t address) { return reinterpret_cast<T>(address); }
static void* clientLayer() { return reinterpret_cast<void*>(0x806a78); }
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
static bool identifyClient() {
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<uintptr_t>(base) != 0x400000) return false;
    auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC ||
        nt->OptionalHeader.SizeOfImage < 0x406a80) return false;
    const unsigned char draw[] = {0x55,0x8b,0xec,0x83,0xec,0x4c,0x53,0x56,0x57};
    // Constructor is checked separately by its call thunk; this pattern also
    // protects the game singleton layout used for owner matching.
    const unsigned char singleton[] = {0xb8,0x78,0x6a,0x80,0x00,0xc3};
    return !memcmp(reinterpret_cast<void*>(0x425220), draw, sizeof(draw)) &&
           !memcmp(reinterpret_cast<void*>(0x5a1e06), singleton, sizeof(singleton));
}

#include "spectator_name_capture.h"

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
    return supported && field<unsigned char>(reinterpret_cast<void*>(0x806a78), 0x56f04) != 0;
}
static bool adventurePeerHitScene(void* game) {
    return supported && !inPractice() && game &&
        game == field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4);
}
static constexpr auto& adventurePoints = QqtAdventureProgress::points;
using Lookup = int (__thiscall*)(void*, int, int);
static int __fastcall stoneResource(void* config, void*, int part, int action) {
    // The provider already maps cloth action 3 to the full-character _sit.img
    // stone sprite. The old seven-action table only prevents part 13 from
    // being constructed, so borrow its action-1 presence entry here.
    return native<Lookup>(0x453a60)(config, part, action == 3 && part == 13 ? 1 : action);
}
#include "../qqt-features-adapted/practice_scene.h"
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
static void sampleTeamSteps(void* game) {
    QqtTabSampleTestNative::Sample(clientLayer(),game,supported);
    QqtTeamStepsNative::Sample(reinterpret_cast<void*>(0x806a78),game,supported && QqtTeamSteps::installed);
}
static void competitiveContactTick(void* game);
static void __fastcall practiceTick(void* game, void*, int elapsed) {
    if(supported&&!inPractice()&&QqtMatchStart::Hold(game))return;
    QqtPetrificationNative::Tick(clientLayer(),game,supported&&petrificationInstalled);
    QqtPetrificationEvents::Tick(clientLayer(),game);
    sampleTeamSteps(game);
    native<OneArg>(0x5c8703)(game, elapsed);
    QqtJiePrinceNative::tick(game);
    QqtGoldenPrinceNative::tick(game);
    QqtPetrificationNative::Tick(clientLayer(),game,supported&&petrificationInstalled);
    QqtPetrificationEvents::Tick(clientLayer(),game);
    QqtAdventureRegions::Tick(clientLayer(),game,supported && QqtAdventureRegions::installed,GetTickCount());
    sampleTeamSteps(game);
    qqt_workbook_dispatch::sceneTick(game);
    competitiveContactTick(game);
    if (!inPractice() || field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4) != game) {
        resetPracticeStage();
        return;
    }
    if (practiceStageGame != game) {
        resetPracticeStage();
        practiceStageGame = game;
    }
    if (practiceAdventure) {
        practiceStageRemaining = countLivingPracticeMonsters(game);
        if (practiceStageRemaining) {
            practiceStageSawMonsters = true;
            practiceStageClearSince = 0;
            practiceStageReady = false;
        } else if (practiceStageSawMonsters && !practiceStageReady) {
            const DWORD now = GetTickCount();
            if (!practiceStageClearSince) practiceStageClearSince = now;
            // A short empty interval can occur between spawn waves. Do not
            // unlock the next stage until the roster stays clear.
            const DWORD stable = practiceStageEndSignalled ? 1500 : 3000;
            if (now - practiceStageClearSince >= stable) practiceStageReady = true;
        }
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
    auto* layer = reinterpret_cast<unsigned char*>(0x806a78);
    if (!game || field<void*>(layer, 0x7d4) != game) return false;
    void* rule = field<void*>(game, 0x4ea4);
    if (!rule || field<int>(rule, 8) != 1) return false;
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
using BubbleEventHandler = void (__thiscall*)(void*, int, void*);
using BubbleFactory = void* (__thiscall*)(void*, unsigned, unsigned, unsigned);
static constexpr unsigned defaultBubbleAppearance = 0xf20c7fffU;
#include "appearance_matrix.h"
#include "nameplate_preference.h"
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

static void* __fastcall createLocalPlayerBubble(void* factory, void*, unsigned style,
                                                unsigned effect, unsigned color) {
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
    if (!player || !isRoomPlayer(reinterpret_cast<void*>(0x806a78), player)) return false;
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

static void __fastcall receivePlayerBubble(void* receiver, void*, int schema, void* data) {
    if(receiver&&QqtPetrificationNative::BlockBubble(field<void*>(receiver,4),data))return;
    const bool previous = hideReceivedPlayerBubble;
    const bool previousForge=hideReceivedBubbleForge;hideReceivedBubbleForge=false;
    hideReceivedPlayerBubble = shouldHideReceivedPlayerBubble(receiver, schema, data);
    native<BubbleEventHandler>(0x6084bf)(receiver, schema, data);
    hideReceivedPlayerBubble = previous;hideReceivedBubbleForge=previousForge;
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
    void* game = field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4);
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

static bool contestDamageStats(void* stats, uint32_t& tick) {
    if (!supported || QqtContest::Get().mode.load()!=2) return false;
    void* layer=reinterpret_cast<void*>(0x806a78);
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

static void clear(PlainCharacter& entry) {
    if (entry.sprite) {
        native<NoArgs>(0x4247b0)(entry.sprite);
        HeapFree(GetProcessHeap(), 0, entry.sprite);
    }
    entry = {};
}
#include "plain_character_cache.h"
static void* playerForSprite(void* sprite, int mode) {
    auto* layer = reinterpret_cast<unsigned char*>(0x806a78);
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
    void* game = field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4);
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
    int map = field<int>(reinterpret_cast<void*>(0x806a78), 0x12);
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
    int map = field<int>(reinterpret_cast<void*>(0x806a78), 0x12);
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
    auto* layer = reinterpret_cast<unsigned char*>(0x806a78);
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
#include "boss_presentation.h"
#include "jie_prince_ai.h"
#include "little_shrimp_role.h"

static void __fastcall competitiveBossDeath(void* receiver, void*, int schema, short* body) {
    QqtBossPresentation::rememberDeath(receiver, schema, body, reinterpret_cast<void*>(0x806a78));
    // Freeze the same (NPC type, original ClientTime) before native removal;
    // duplicates retain the first immutable cut. Original dispatch stays intact.
    if (supported && QqtTeamSteps::installed && receiver)
        QqtTeamStepsNative::Death(reinterpret_cast<void*>(0x806a78),field<void*>(receiver,4),true,schema,body,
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

#include "workbook_dispatch_boundaries.h"

static unsigned char __fastcall bossPeriodicItemDispatch(void* dispatcher, void*) {
    // This exact call site passes the scene dispatcher at game+0x4418.
    // Once the Boss dies, the native 30-second queue must not launch a new bird.
    void* game = static_cast<unsigned char*>(dispatcher) - 0x4418;
    if (qqt_workbook_dispatch::current(game)) return qqt_workbook_dispatch::ready(dispatcher);
    if (qqt_workbook_dispatch::missingRequiredBoundary(game)) return 0;
    if (game == bossDeathDispatchGame &&
        field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4) == game &&
        field<DWORD>(game, 0x10) == bossDeathDispatchEpoch) return 0;
    return qqt_workbook_dispatch::ready(dispatcher);
}

#include "pickup_caps_native.h"
static void competitiveContactTick(void* game) {
    QqtCompetitiveContacts::tick(clientLayer(),game,supported&&practiceInstalled&&!inPractice()&&
        !field<uint8_t>(clientLayer(),0x56f04),&QqtPickupCapsNative::Walk);
}
static void __fastcall bossPeriodicItemReceived(void* receiver, void*, int schema, short* body) {
    if (qqt_workbook_dispatch::receive(receiver, schema, body)) return;
    void* game = receiver ? field<void*>(receiver, 4) : nullptr;
    if (schema == 0x0fae && qqt_workbook_dispatch::missingRequiredBoundary(game)) return;
    if (schema == 0x0fae && game && game == bossDeathDispatchGame &&
        field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4) == game &&
        field<DWORD>(game, 0x10) == bossDeathDispatchEpoch) return;
    native<ItemDispatchHandler>(0x603f01)(receiver, schema, body);
}

static void drawStoneCloth(void* sprite) {
    // Part 13 action 3 is a complete stone figure. Draw that live component
    // alone so the base body's sit/cry action and equipped parts cannot leak
    // through. The real sprite's state machine resets the component on every
    // normal -> stone transition. The shared adapter provides a resource-only
    // fallback when that live component is unavailable.
    QqtPetrificationNative::DrawStone(sprite);
}

#define QQT_APPEARANCE_LAYER reinterpret_cast<void*>(0x806a78)
#include "appearance_matrix_render.h"
#undef QQT_APPEARANCE_LAYER
static void __fastcall drawCharacter(void* sprite, void*) {
    processPetrification();
    if (QqtGoldenPrinceNative::hideSprite(sprite)) return;
    if (QqtBossPresentation::drawActor(sprite)) return;
    if(QqtPetrificationNative::Frozen(sprite)) {drawStoneCloth(sprite);return;}
    const bool stone = field<int>(sprite, 0x268) == 3;
    if (stone) {
        drawStoneCloth(sprite);
        return;
    }
    if(drawMatrixCharacter(sprite)){
        return;
    }
    if (appearanceMatrixEnabled || !appearance) {
        native<NoArgs>(0x425220)(sprite);
        return;
    }
    void* player = playerForSprite(sprite, appearance);
    if (!player) {
        native<NoArgs>(0x425220)(sprite);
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
            native<NoArgs>(0x425220)(sprite);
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
    native<NoArgs>(0x425220)(copy);
    cloneObjective = baseObjective;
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
    practiceNativeRule = static_cast<int>(recipe.rule);
    practiceRecipe = recipe;
    practiceInfinite = false;
    practiceBubbles = false;
    practiceLevel = 20;
    practiceDeathPlayer = nullptr;
    practiceItemPlayer = nullptr;
    practiceItemSyncedPlayer = nullptr;
    resetPracticeStage();
    return integer(1);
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
    practiceAdventure = adventure != 0;
    practiceNativeRule = adventure ? 1 : static_cast<int>(recipe.rule);
    practiceRecipe = recipe;
    practiceLevel = level;
    practiceDeathPlayer = nullptr;
    practiceItemPlayer = nullptr;
    practiceItemSyncedPlayer = nullptr;
    // Options are enabled explicitly inside each adventure practice session.
    practiceInfinite = false;
    practiceBubbles = false;
    resetPracticeStage();
    return integer(1);
}
static PyObject* practiceStageStatus(PyObject*, PyObject*) {
    const bool active = inPractice() && practiceAdventure && practiceStageGame &&
        field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4) == practiceStageGame;
    return buildValue("(iiii)", active && practiceStageReady,
                      active ? practiceStageRemaining : 0,
                      active && practiceStageSawMonsters,
                      active && practiceStageEndSignalled);
}
static PyObject* practiceStatus(PyObject*, PyObject*) {
    const bool active = inPractice();
    return buildValue("(iiii)", active, active && practiceAdventure,
                      active && practiceInfinite, active && practiceBubbles);
}
static PyObject* practiceControl(PyObject*, PyObject* args) {
    int option = 0, enabled = 0;
    if (!parse(args, "ii", &option, &enabled)) return nullptr;
    if (!practiceControlsInstalled || !inPractice() || !practiceAdventure ||
        option < 0 || option > 1 || enabled < 0 || enabled > 1) return integer(0);
    if (option == 0) practiceInfinite = enabled != 0;
    else practiceBubbles = enabled != 0;
    return integer(1);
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
        const int migrated = saved == 64 || saved == 128 || saved == 256 ? saved : 256;
        if (migrated != saved) {
            // Retired options (45/60/144/300) and unknown values fall back to
            // the 256 default once, so the native startup limiter and this UI
            // agree on the next launch. No retired value is preserved.
            wchar_t number[16] = {};
            _snwprintf_s(number, 16, _TRUNCATE, L"%d", migrated);
            WritePrivateProfileStringW(L"options", L"limitfps", number, path);
        }
        return integer(migrated);
    }
    if (value != 64 && value != 128 && value != 256) return integer(0);
    wchar_t number[16] = {};
    _snwprintf_s(number, 16, _TRUNCATE, L"%d", value);
    // Only persist the native startup setting; do not alter this session's
    // timing or physics. A newly installed client defaults to 256 FPS.
    return integer(WritePrivateProfileStringW(L"options", L"limitfps", number, path) ? value : 0);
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
    void* game = field<void*>(reinterpret_cast<void*>(0x806a78), 0x7d4);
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
        auto* layer = reinterpret_cast<unsigned char*>(0x806a78);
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
static PyObject* roomPetAppearanceReady(PyObject*, PyObject*) {
    return integer(supported && QqtRoomPetAppearance::Ready() && QqtAdventureNotices::Install());
}
static PyObject* roomPetAppearance(PyObject*, PyObject* args) {
    int seat=0,type=0,level=0;
    if (!parse(args,"iii",&seat,&type,&level)) return nullptr;
    return integer(supported && seat>=0 && type>=0 && level>=0 && QqtRoomPetAppearance::Refresh(seat,type,level));
}
static PyObject* adventureNoticeReady(PyObject*, PyObject*) {
    return integer(supported && QqtAdventureNotices::Install());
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
    if (supported) QqtAdventureNotices::Install();
    const auto message=QqtAdventureNotices::Pop();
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
#include "adventure_damage_python.h"
#include "npc_damage_trace.h"
#include "petrification_python.h"
#include "jie_prince_python.h"
#include "match_start_python.h"
static PyObject* inventoryIDs(PyObject*, PyObject*) { return integer(supported && QqtInventoryIDs::install()); }
static PyObject* competitiveContactState(PyObject*,PyObject*) {
    AcquireSRWLockShared(&qqt_activity_pickups::lock);
    const auto notices=qqt_activity_pickups::batchNotices,dispatches=qqt_activity_pickups::batchDispatches,
        preserved=qqt_activity_pickups::preservedDuringClear;
    ReleaseSRWLockShared(&qqt_activity_pickups::lock);
    return buildValue("(iiiiiii)",int(QqtCompetitiveContacts::encounter.wire),
        int(QqtCompetitiveContacts::encounter.role),int(QqtCompetitiveContacts::contactChecks),int(QqtCompetitiveContacts::pickupChecks),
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
    QQT_MATCH_START_METHODS
    QQT_PETRIFICATION_METHODS
    {"jie_prince_view", jiePrinceView, 1, "Read current Jie Prince labels and cast notices on the scene thread."},
    QQT_ADVENTURE_DAMAGE_METHODS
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
    {"adventure_progress_ready", adventureProgressReady, 1, "Install verified 0..40 courage level and percentage readers."},
    {"practice_status", practiceStatus, 1, "Practice, adventure, health protection and bubbles."},
    {"practice_stage_status", practiceStageStatus, 1, "Adventure practice: next-stage ready, living monsters, roster seen, native round-end signal."},
    {"practice_control", practiceControl, 1, "In adventure practice only: option 0 health, 1 bubbles; enabled 0/1."},
    {"available", available, 1, "Whether this exact native client is supported."},
    {"diagnostics", diagnostics, 1, "Local map/render counters; contains no accounts or names."},
    {"phase_status", phaseStatus, 1, "Practice, activation state, progress ms, native row and column."},
    {"petrification_status", petrificationStatus, 1, "Installed, pending, delayed and shelter-immunity counters."},
    {nullptr, nullptr, 0, nullptr}
};
extern "C" __declspec(dllexport) void __cdecl initqqtfeatures() {
    HMODULE python = GetModuleHandleW(L"python23.dll");
    if (!python) return;
    parse = reinterpret_cast<decltype(parse)>(GetProcAddress(python, "PyArg_ParseTuple"));
    integer = reinterpret_cast<decltype(integer)>(GetProcAddress(python, "PyInt_FromLong"));
    buildValue = reinterpret_cast<decltype(buildValue)>(GetProcAddress(python, "Py_BuildValue"));
    initModule = reinterpret_cast<decltype(initModule)>(GetProcAddress(python, "Py_InitModule4"));
    if (!parse || !integer || !initModule || !buildValue) return;
    supported = identifyClient();
    if (supported && !QqtRecording::Install()) OutputDebugStringA("QQT QBV: recorder guards unavailable for this client\n");
    if (supported && QqtRecording::installed && !QqtReplay::Install()) OutputDebugStringA("QQT QBV: replay guards unavailable for this client\n");
    if (supported) QqtAdventureNotices::BindReceiver();
    if (supported) QqtSeatSpawn::Install(redirect);
    if (supported) {
        redirect(0x5df62b, 0x40c900, reinterpret_cast<void*>(&QqtBubbleForge::SetBattleEffectPosition), 0xe8);
        redirect(0x5df6c1, 0x40c900, reinterpret_cast<void*>(&QqtBubbleForge::SetBattleEffectPosition), 0xe8);
    }
    if (supported) QqtForestGrassVisibility::Install();
    if (supported) QqtTrapSpeedBalance::Install();
    if (supported) QqtHeroBarrelChain::Install();
    if (supported) QqtObjectiveDeparture::Install();
    if (supported) QqtAdventureInvincibility::Install();
    if (supported) QqtAvatarRecoveryProtection::Install();
    if (supported) QqtAdventureReviveProtection::Install();
    if (supported) QqtAdventurePeerHitPosition::Install(&adventurePeerHitScene);
    if (supported) QqtAdventureDropRange::Install();
    if (supported) QqtItemKeys::Install();
    if (supported) QqtScreenNameCapture::Install();
    if (supported) QqtPetFollow::Install();
    if (supported) QqtFelineAnimation::Install();
    if (supported) QqtAdventureMaps::Install();
    if (supported) QqtAdventureDamage::Install();
    if (supported) QqtNPCDamageTrace::Install(&practiceInfinite);
    if (supported) QqtAdventureNotices::Install();
    if (supported) QqtMatchPets::Install();
    if (supported) QqtAdventureRegions::Install();
    if (supported) QqtAdventurePlayerRegions::Install(redirect);
    if (supported) QqtAdventureChat::Install();
    // Soccer clocks are independent of optional free-practice installation.
    if (supported) installFootballClock();
    if (supported) QqtLittleShrimp::install();
    if (supported && !drawInstalled) {
        if (*reinterpret_cast<uintptr_t*>(0x7a4558+8)==0x60c357 &&
            *reinterpret_cast<unsigned char*>(0x60c3a7)==0xe8 &&
            0x60c3a7+5+field<int32_t>(reinterpret_cast<void*>(0x60c3a7),1)==0x60c518) {
            replacePointer(0x7a4558+8,0x60c357,reinterpret_cast<void*>(&QqtPickupCapsNative::Walk));
            redirect(0x60c3a7,0x60c518,reinterpret_cast<void*>(&QqtPickupCapsNative::MapPickup),0xe8);
        }
        practiceControlsInstalled = replacePointer(0x7a1b7c + 0x0c, 0x5aac41, reinterpret_cast<void*>(&practiceSetHealth))
            && replacePointer(0x7a1b7c + 0x10, 0x5aac9e, reinterpret_cast<void*>(&practiceAddHealth))
            && replacePointer(0x7a1b7c + 0x14, 0x5aad4e, reinterpret_cast<void*>(&practiceSubtractHealth))
            && replacePointer(0x7a1b7c + 0x2c, 0x5aab3b, reinterpret_cast<void*>(&practiceBubbleCapacity))
            && redirect(0x5ae049, 0x5d33ab, reinterpret_cast<void*>(&practiceActivation), 0xe8);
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
            QqtPetrificationEvents::installed = replaceFunctionReferences(0x5fdb18,reinterpret_cast<void*>(&QqtPetrificationEvents::Skill)) && replaceFunctionReferences(0x5fda38,reinterpret_cast<void*>(&QqtPetrificationEvents::Talk));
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
        if (!qqt_workbook_dispatch::install(reinterpret_cast<void*>(&bossPeriodicItemDispatch)))
            redirect(0x60e2ea, 0x5e280c, reinterpret_cast<void*>(&bossPeriodicItemDispatch), 0xe8);
    }
    initModule("qqtfeatures", methods, "QQTang local presentation and practice controls", nullptr, 1012);
    if(supported) QqtInventoryIDs::install();
    qqt_display_build::apply();
}
