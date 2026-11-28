#pragma once
// Native side of the practice checkpoint: capture the live journal, rebuild
// the scene through the real 0x5a2089 live-start path, replay the recorded
// frame deltas and local inputs with the native tick, and verify the result
// with a state hash before handing control back.
//
// This file is header-only so features.cpp remains the only translation unit
// that knows the client's addresses. It is deliberately fail-closed: any
// unreadable container, clock mismatch, unconsumed move or hash difference
// aborts the restore instead of reporting success.
#include "practice_checkpoint_package.h"
#include "practice_frame_timing.h"

#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <windows.h>
#include <algorithm>
#include <cstdio>
#include <cstring>
#include <string>
#include <utility>
#include <vector>

namespace qqt_practice_checkpoint_native {

using namespace qqt_practice_checkpoint_v2;

constexpr uintptr_t kImageBase = 0x400000;
#ifdef QQT_CHECKPOINT_OWNED_FIXTURE_LAYER
constexpr uintptr_t kLayer = QQT_CHECKPOINT_OWNED_FIXTURE_LAYER;
#else
constexpr uintptr_t kLayer = 0x806a78;          // literal client layer object
#endif
constexpr size_t kOffGame = 0x7d4;
constexpr size_t kOffLiveStartInterface = 0x7d0;
constexpr size_t kOffMode = 0x56ee0;            // 1 = live, 3 = playback
constexpr size_t kOffPractice = 0x56f04;        // inPractice()
constexpr size_t kOffReplayObject = 0x56ed8;
constexpr size_t kOffScene = 0x1310;
constexpr size_t kOffClock = 0x4b48;            // scene+0x3838
constexpr size_t kOffGameElapsed = 0x0c;
constexpr size_t kOffRng = 0x10;                // game+0x10 LCG state
constexpr size_t kOffPlayer = 0x4b34;
constexpr size_t kOffPendingMove = 0x478;  // read+cleared by the 0x0FA2 sender at 0x5f3ada
constexpr size_t kOffRule = 0x4ea4;
constexpr size_t kOffActorVector = 0x1338;      // scene + 0x1338
constexpr size_t kOffBubbleGrid = 0xf40;        // scene + 0xf40
constexpr size_t kOffItemGrid = 0xf10;          // scene + 0xf10
constexpr size_t kOffBegin = 0x14;              // game + 0x14 = 0x5ae block
constexpr size_t kOffGameTime = 0x5be;          // begin + 0x5aa
constexpr size_t kOffMap = 0x18;
constexpr size_t kOffState = 0x08;
constexpr size_t kOffAiSingle = 0x4ef8;
constexpr size_t kOffAiAll = 0x4f80;

constexpr uintptr_t kFnHostHandler = 0x87960b;  // __thiscall(receiver, schema, data)
constexpr uintptr_t kFnEventDispatch = 0x5c874f; // __thiscall(game, id, data, out)
#ifdef QQT_CHECKPOINT_OWNED_FIXTURE_POLL
constexpr uintptr_t kFnInputPoll = QQT_CHECKPOINT_OWNED_FIXTURE_POLL;
#else
constexpr uintptr_t kFnInputPoll = 0x5a4c52;        // __thiscall(InputManager*)
#endif
constexpr size_t kOffInputManager = 0x5c8;          // layer + 0x5C8
constexpr size_t kOffInputKeyboard = 0x7c;
constexpr size_t kOffInputCodeLeft = 0x4f;
constexpr size_t kOffInputCodeRight = 0x50;
constexpr size_t kOffInputCodeUp = 0x51;
constexpr size_t kOffInputCodeDown = 0x52;

// Input poll handoff: FillBuffer records the current frame mask here; replay
// supplies one mask per frame through the patched native Poll.
inline uint32_t g_pendingInputMask = 0;
inline uint32_t g_pendingSpacePresses = 0xffffffffu;
inline uint32_t g_pendingInputTick = 0;
inline bool g_pendingInputValid = false;
inline uint32_t g_supplyInputMask = 0;
inline uint32_t g_supplySpacePresses = 0xffffffffu;
inline bool g_supplyInputValid = false;
inline uint32_t g_frameInputMask = 0;
inline uint8_t g_inputCodes[32] = {};
inline bool g_inputCodesRecorded = false;
constexpr uintptr_t kFnSceneTick = 0x5b8009;    // __thiscall(scene, elapsed)
constexpr uintptr_t kFnLiveStart = 0x5a2089;    // __thiscall(layer, begin)
constexpr uintptr_t kFnRecorderAppend = 0x5a2f4c;
constexpr uintptr_t kFnPracticeFlag = 0x490c80; // __thiscall(layer, int)
constexpr uintptr_t kFnBubbleLookup = 0x5d3bd3;
constexpr uintptr_t kFnItemLookup = 0x5d9b59;
constexpr uintptr_t kFnHpSetter = 0x5aac41;
constexpr uintptr_t kFnSeedCallSite = 0x5c8434;
constexpr uintptr_t kFnGameTick = 0x5c8703;

using HostHandler = void(__thiscall*)(void*, int, void*);
using SceneTick = void(__thiscall*)(void*, int);
using LiveStart = void(__thiscall*)(void*, void*);
using RecorderAppend = void(__thiscall*)(void*, int, void*);
using PracticeFlag = void(__thiscall*)(void*, int);
using BubbleLookup = void*(__thiscall*)(void*, int, int);
using ItemLookup = void*(__thiscall*)(void*, int, int);
using HpSetter = void(__thiscall*)(void*, int);

inline uint8_t* layerBytes() { return reinterpret_cast<uint8_t*>(kLayer); }
inline void* layer() { return reinterpret_cast<void*>(kLayer); }
inline void* currentGame() {
    void* game = nullptr;
    std::memcpy(&game, layerBytes() + kOffGame, sizeof(game));
    return game;
}
inline void* sceneOf(void* game) {
    return game ? static_cast<uint8_t*>(game) + kOffScene : nullptr;
}
inline bool inPractice() { return layerBytes()[kOffPractice] != 0; }
inline uint32_t sceneMode() {
    uint32_t mode = 0;
    std::memcpy(&mode, layerBytes() + kOffMode, sizeof(mode));
    return mode;
}
inline const void* liveStartInterface() {
    const void* value = nullptr;
    std::memcpy(&value, layerBytes() + kOffLiveStartInterface, sizeof(value));
    return value;
}
inline uint32_t readU32(const void* at) {
    uint32_t value = 0;
    if (at) std::memcpy(&value, at, sizeof(value));
    return value;
}
inline int32_t readI32(const void* at) {
    int32_t value = 0;
    if (at) std::memcpy(&value, at, sizeof(value));
    return value;
}
inline uint16_t readU16(const void* at) {
    uint16_t value = 0;
    if (at) std::memcpy(&value, at, sizeof(value));
    return value;
}
inline float readF32(const void* at) {
    float value = 0;
    if (at) std::memcpy(&value, at, sizeof(value));
    return value;
}
inline void writeU32(void* at, uint32_t value) {
    if (at) std::memcpy(at, &value, sizeof(value));
}
inline void* fieldPtr(const void* base, size_t offset) {
    return base ? const_cast<uint8_t*>(static_cast<const uint8_t*>(base)) + offset : nullptr;
}

// Native encoder contract, copied from the replay tree's proven shape
// (practice_record_candidate.h, 0x5a301f..0x5a304f):
//   push 1; push input; push &outLength; push out; push schema; push encoder;
//   call [encoderVtable+0x10]   ; six stack arguments, callee cleans (stdcall)
// The encoder object is layer+0x7cc; its first dword is the vtable. The raw
// 0x0fa2 sender buffer is not the host payload: the host handler expects the
// encoded blob, which is exactly what native PlayRecord dispatches.
using EncoderInvoke = unsigned(__stdcall*)(void* encoder, unsigned schema, void* out,
                                           uint32_t* outLength, const void* input, int flag);
// The native source packet is 0x336 bytes: tick/schema/len/sequence at 0..0xd,
// payload at +0xe, tails at +0x32e. 0x5a2f4c writes the encoder output at
// [ebp-0x32e], i.e. the payload field, so the proven maximum output span is
// 0x32e - 0xe = 0x320. This is the buffer size; the encoder ABI has no
// capacity argument, so a smaller caller buffer cannot be made safe by
// checking the returned length after the call.
constexpr unsigned kMaxEncodedPayload = 0x320;

inline unsigned rawBytesForSchema(unsigned schema) {
    if (schema == kSchemaMove) return kMoveBytes;
    return rawActionBytes(schema);
}

inline bool encodeForHost(unsigned schema, const void* raw, unsigned rawSize,
                          unsigned char* out, unsigned outCap, unsigned& outLength) {
    if (!raw || !out) return false;
    const unsigned expected = rawBytesForSchema(schema);
    if (!expected || rawSize != expected) return false;
    if (outCap < kMaxEncodedPayload) return false;
    const void* layer = reinterpret_cast<const void*>(kLayer);
    const uint32_t encoder = readU32(fieldPtr(layer, 0x7cc));
    if (!encoder) return false;
    const uint32_t vtable = readU32(reinterpret_cast<const void*>(uintptr_t(encoder)));
    if (!vtable) return false;
    const uint32_t function = readU32(reinterpret_cast<const void*>(uintptr_t(vtable) + 0x10));
    if (!function) return false;
    uint32_t length = 0;
    reinterpret_cast<EncoderInvoke>(uintptr_t(function))(
        reinterpret_cast<void*>(uintptr_t(encoder)), schema, out, &length, raw, 1);
    if (!length || length > outCap) return false;
    outLength = length;
    return true;
}

struct Identity {
    uint64_t (*generation)() = nullptr;
    void* (*activeGame)() = nullptr;
};
inline Identity g_identity;
inline void bindIdentity(Identity identity) { g_identity = identity; }

struct RuntimeCallbacks {
    void (*control)(unsigned, uint32_t) = nullptr;
    void (*capture)(RuntimeState&) = nullptr;
    void (*apply)(const RuntimeState&, uint32_t referenceNow) = nullptr;
    uint64_t (*hash)() = nullptr;
    void (*tick)(void*, int) = nullptr;
    void (*afterReplay)(uint32_t replayWallMs) = nullptr;
    bool (*grant)(void*) = nullptr;
};
inline bool g_restoreGrant = false;
inline RuntimeCallbacks g_runtime;
inline void bindRuntime(RuntimeCallbacks callbacks) { g_runtime = callbacks; }
inline void (*g_traceText)(const char*) = nullptr;
inline void traceStep(const char* text) { if (g_traceText) g_traceText(text); }
inline bool traceVerbose() {
    static int enabled = -1;
    if (enabled < 0) {
        wchar_t value[8] = {};
        enabled = GetEnvironmentVariableW(L"QQT_CHECKPOINT_TRACE_VERBOSE", value, 8) ? 1 : 0;
    }
    return enabled != 0;
}
inline uint64_t generation() { return g_identity.generation ? g_identity.generation() : 0; }
inline void* activeGame() { return g_identity.activeGame ? g_identity.activeGame() : nullptr; }

struct HashReport {
    uint64_t value = 0;
    uint32_t actors = 0;
    uint32_t bubbles = 0;
    uint32_t items = 0;
    bool complete = false;
};
inline void mixU32(uint64_t& h, uint32_t value) { h = hashValue(h, value); }
inline void mixU16(uint64_t& h, uint16_t value) { h = hashValue(h, value); }
inline void mixU8(uint64_t& h, uint8_t value) { h = hashValue(h, value); }
inline void mixF32(uint64_t& h, float value) {
    uint32_t bits = 0;
    std::memcpy(&bits, &value, sizeof(bits));
    mixU32(h, bits);
}

inline void* statsOf(void* actor) {
    void* stats = nullptr;
    if (actor) std::memcpy(&stats, fieldPtr(actor, 0x400), sizeof(stats));
    return stats;
}

inline int maxHpOf(void* stats) {
    if (!stats) return 0;
    const uintptr_t table = readU32(stats);
    if (!table) return 0;
    const uintptr_t getter = readU32(reinterpret_cast<const void*>(table + 0x18));
    if (!getter) return 0;
    char text[96];
    std::snprintf(text, sizeof(text), "maxHp stats=%08x table=%08x getter=%08x",
                  static_cast<unsigned>(reinterpret_cast<uintptr_t>(stats)),
                  static_cast<unsigned>(table), static_cast<unsigned>(getter));
    if (traceVerbose()) traceStep(text);
    using Get = int(__thiscall*)(void*);
    const int value = reinterpret_cast<Get>(getter)(stats);
    std::snprintf(text, sizeof(text), "maxHp getter returned %d", value);
    if (traceVerbose()) traceStep(text);
    return value;
}
inline int hpOf(void* actor) {
    void* stats = statsOf(actor);
    char text[96];
    std::snprintf(text, sizeof(text), "hp actor=%08x stats=%08x",
                  static_cast<unsigned>(reinterpret_cast<uintptr_t>(actor)),
                  static_cast<unsigned>(reinterpret_cast<uintptr_t>(stats)));
    if (traceVerbose()) traceStep(text);
    if (!stats) return 0;
    return readI32(fieldPtr(stats, 0xe0)) ^ 0x1234;
}

// Bounded read of the player's embedded inventory container (stats+0x19c).
// Live probe evidence (competitive scene, 2026-10-31): base=+4, begin=+0xc,
// end=+0x10, element stride 0x3c, item id at +0, count at +0x14. The
// container owns pointer fields; only id/count are hashed. No native getter
// or UI refresh is called from here.
struct InventorySlotView {
    uint32_t item = 0;
    uint32_t count = 0;
};
constexpr unsigned kInventoryMaxEntries = 64;
struct InventoryView {
    bool valid = false;
    uint32_t base = 0;
    uint32_t total = 0;
    InventorySlotView slots[kInventoryMaxEntries];
};
constexpr size_t kInventoryOffset = 0x19c;
constexpr unsigned kInventoryStride = 0x3c;

inline bool readableRange(const void* address, size_t size) {
    if (!address || !size) return false;
    MEMORY_BASIC_INFORMATION info{};
    if (!VirtualQuery(address, &info, sizeof(info))) return false;
    if (info.State != MEM_COMMIT || (info.Protect & (PAGE_NOACCESS | PAGE_GUARD))) return false;
    const uintptr_t start = reinterpret_cast<uintptr_t>(info.BaseAddress);
    const uintptr_t end = start + info.RegionSize;
    const uintptr_t target = reinterpret_cast<uintptr_t>(address);
    return target >= start && target <= end && size <= end - target;
}

inline bool readInventory(void* stats, InventoryView& out) {
    out = InventoryView{};
    if (!stats) return false;
    const void* container = fieldPtr(stats, kInventoryOffset);
    const uint32_t base = readU32(fieldPtr(container, 0x4));
    const uint32_t begin = readU32(fieldPtr(container, 0xc));
    const uint32_t end = readU32(fieldPtr(container, 0x10));
    out.base = base;
    if (!begin && !end) {
        if (base != 0) return false;
        out.valid = true;
        out.total = 0;
        return true;
    }
    if (!begin || !end || end < begin) return false;
    const uint32_t span = end - begin;
    if (span % kInventoryStride) return false;
    const uint32_t total = span / kInventoryStride;
    if (total > kInventoryMaxEntries || base > total) return false;
    out.total = total;
    // Include entries beyond the seven visible hotbar slots. They still
    // affect later item use and must participate in checkpoint verification.
    for (uint32_t slot = 0; slot < total; ++slot) {
        const uint32_t index = slot;
        const uintptr_t element = static_cast<uintptr_t>(begin) + static_cast<uintptr_t>(index) * kInventoryStride;
        const void* address = reinterpret_cast<const void*>(element);
        if (!readableRange(address, 0x18)) return false;
        out.slots[slot].item = readU32(address);
        out.slots[slot].count = readU32(fieldPtr(address, 0x14));
    }
    out.valid = true;
    return true;
}

inline void mixInventory(uint64_t& h, const InventoryView& inventory) {
    mixU8(h, inventory.valid ? 1 : 0);
    mixU32(h, inventory.base);
    mixU32(h, inventory.total);
    for (uint32_t slot = 0; slot < inventory.total; ++slot) {
        mixU32(h, inventory.slots[slot].item);
        mixU32(h, inventory.slots[slot].count);
    }
}

inline uint32_t inventoryCountForTrace(void* game, uint32_t item) {
    if (!game) return 0;
    void* player = nullptr;
    std::memcpy(&player, fieldPtr(game, kOffPlayer), sizeof(player));
    InventoryView view;
    if (!player || !readInventory(statsOf(player), view)) return 0xffffffffu;
    for (uint32_t i = 0; i < view.total; ++i)
        if (view.slots[i].item == item) return view.slots[i].count;
    return 0;
}

// The player death state object (player+0x36c, vtable 0x7a2198) carries the
// native death elapsed time at +8; the practice respawn waits for 5000 ms.
// Hash the elapsed time instead of the object pointer so a save during the
// death overlay verifies the real death/respawn phase.
constexpr uintptr_t kDeathStateVtable = 0x7a2198;
inline uint32_t playerDeathAgeMs(void* player) {
    if (!player) return 0;
    void* state = nullptr;
    std::memcpy(&state, fieldPtr(player, 0x36c), sizeof(state));
    if (!state) return 0;
    void* active = nullptr;
    std::memcpy(&active, fieldPtr(state, 4), sizeof(active));
    if (!active || readU32(active) != kDeathStateVtable) return 0;
    return readU32(fieldPtr(state, 8));
}

// Player backpack: the native inventory container is stats+0x19c. The HUD
// refresh loop 0x5ac492..0x5ac4b1 calls these two getters for slots 0..6, so
// the same thiscall/argument order is used here for a bounded readback.
// 0x5c9ffc(inventory, slot, 0, -1) returns the item id; 0x5c9ef1(inventory,
// slot, item) returns the slot count.
inline int inventoryItem(void* stats, int slot) {
    if (!stats) return 0;
    using Lookup = int(__thiscall*)(void*, int, int, int);
    return reinterpret_cast<Lookup>(0x5c9ffc)(fieldPtr(stats, 0x19c), 0, slot, -1);
}
inline int inventoryCount(void* stats, int slot, int item) {
    if (!stats || !item) return 0;
    using Lookup = int(__thiscall*)(void*, int, int);
    return reinterpret_cast<Lookup>(0x5c9ef1)(fieldPtr(stats, 0x19c), slot, item);
}

struct SceneView {
    void* game = nullptr;
    void* scene = nullptr;
    void* player = nullptr;
    uint16_t playerId = 0;
    uint64_t generation = 0;
};

inline bool view(SceneView& out) {
    out = SceneView{};
    void* game = currentGame();
    if (!game) return false;
    if (sceneMode() != 1) return false;
    if (!inPractice()) return false;
    if (readI32(fieldPtr(game, kOffState)) != 1) return false;
    void* player = nullptr;
    std::memcpy(&player, fieldPtr(game, kOffPlayer), sizeof(player));
    if (!player) return false;
    const uint64_t currentGeneration = generation();
    if (!currentGeneration) return false;
    if (activeGame() && activeGame() != game) return false;
    out.game = game;
    out.scene = sceneOf(game);
    out.player = player;
    out.playerId = readU16(fieldPtr(player, 0x328));
    out.generation = currentGeneration;
    return out.playerId != 0 && out.playerId < 20000;
}

inline bool g_hashIncludeRuntime = true;

inline bool hashScene(HashReport& out) {
    out = HashReport{};
    traceStep("hash begin");
    SceneView v;
    if (!view(v)) return false;
    traceStep("hash view");
    uint64_t h = hashBegin();
    mixU32(h, 0x48534148u);  // 'HASH'
    mixU32(h, readU32(fieldPtr(v.game, kOffState)));
    mixU32(h, readU32(fieldPtr(v.game, kOffMap)));
    mixU32(h, readU32(fieldPtr(v.game, kOffGameElapsed)));
    mixU32(h, readU32(fieldPtr(v.game, kOffClock)));
    mixU32(h, readU32(fieldPtr(v.game, kOffGameTime)));
    mixU32(h, readU32(fieldPtr(v.game, kOffRng)));
    mixU32(h, sceneMode());
    mixU8(h, inPractice() ? 1 : 0);
    traceStep("hash base");

    // Local player (also present in the actor vector; hashed once explicitly
    // so a missing player is visible even if the vector is malformed).
    mixU16(h, v.playerId);
    traceStep("hash player id done");
    mixU32(h, static_cast<uint32_t>(hpOf(v.player)));
    traceStep("hash player hp done");
    // maxHpOf takes the stats object, not player+0x400. The earlier crash was
    // a caller bug (it passed the pointer slot); 0x5aac41 uses the same
    // vtable+0x18 getter, so this is a real native contract.
    void* playerStats = statsOf(v.player);
    traceStep("hash maxhp begin");
    mixU32(h, static_cast<uint32_t>(maxHpOf(playerStats)));
    traceStep("hash maxhp end");
    // Backpack: read the player container through proven layout fields only
    // (id at element+0, count at element+0x14). Pointer fields are not hashed.
    bool complete = true;
    InventoryView inventory;
    if (!readInventory(playerStats, inventory)) {
        complete = false;
        mixU8(h, 0);
    } else {
        mixInventory(h, inventory);
    }
    mixU32(h, playerDeathAgeMs(v.player));
    traceStep("hash inventory");
    mixF32(h, readF32(fieldPtr(v.player, 0x338)));
    mixF32(h, readF32(fieldPtr(v.player, 0x33c)));
    mixU8(h, *reinterpret_cast<uint8_t*>(fieldPtr(v.player, 0x394)));
    mixU8(h, *reinterpret_cast<uint8_t*>(fieldPtr(v.player, 0x396)));
    traceStep("hash player");
    {
        char text[192];
        std::snprintf(text, sizeof(text), "hash player state=%016llx x=%.4f y=%.4f hp=%d death=%u",
            static_cast<unsigned long long>(h), readF32(fieldPtr(v.player, 0x338)),
            readF32(fieldPtr(v.player, 0x33c)), hpOf(v.player), playerDeathAgeMs(v.player));
        traceStep(text);
    }

    traceStep("hash actors begin");
    // Actor vector scene+0x1338: byte flag at +0, begin +4, end +8.
    void** actorBegin = nullptr;
    void** actorEnd = nullptr;
    std::memcpy(&actorBegin, fieldPtr(v.scene, kOffActorVector + 4), sizeof(actorBegin));
    std::memcpy(&actorEnd, fieldPtr(v.scene, kOffActorVector + 8), sizeof(actorEnd));
    if (!actorBegin || !actorEnd || actorEnd < actorBegin) {
        complete = false;
    } else {
        const ptrdiff_t count = actorEnd - actorBegin;
        if (count < 0 || count > 256) {
            complete = false;
        } else {
            mixU32(h, static_cast<uint32_t>(count));
            {
                char countText[64];
                std::snprintf(countText, sizeof(countText), "hash actors count=%u", static_cast<unsigned>(count));
                traceStep(countText);
            }
            for (ptrdiff_t i = 0; i < count; ++i) {
                void* actor = actorBegin[i];
                if (!actor) { complete = false; continue; }
                ++out.actors;
                {
                    char beginText[64];
                    std::snprintf(beginText, sizeof(beginText), "hash actor begin i=%u", static_cast<unsigned>(i));
                    traceStep(beginText);
                }
                char actorText[128];
                std::snprintf(actorText, sizeof(actorText),
                              "hash actor id=%u x=%.4f y=%.4f hp=%d f=%u,%u,%u,%u",
                              static_cast<unsigned>(readU16(fieldPtr(actor, 0x328))),
                              readF32(fieldPtr(actor, 0x338)), readF32(fieldPtr(actor, 0x33c)), hpOf(actor),
                              static_cast<unsigned>(*reinterpret_cast<uint8_t*>(fieldPtr(actor, 0x394))),
                              static_cast<unsigned>(*reinterpret_cast<uint8_t*>(fieldPtr(actor, 0x396))),
                              static_cast<unsigned>(*reinterpret_cast<uint8_t*>(fieldPtr(actor, 0x474))),
                              static_cast<unsigned>(*reinterpret_cast<uint8_t*>(fieldPtr(actor, 0x475))));
                if (traceVerbose()) traceStep(actorText);
                mixU16(h, readU16(fieldPtr(actor, 0x328)));
                mixF32(h, readF32(fieldPtr(actor, 0x338)));
                mixF32(h, readF32(fieldPtr(actor, 0x33c)));
                mixU32(h, static_cast<uint32_t>(hpOf(actor)));
                traceStep("hash actor hp done");
                // stats+0x2fc is a separate max only for the player stats
                // (player e0=7726, 2fc=3100). Monster e0 and 2fc are both
                // 0x1318 (=4888), and 4888 ^ 0x1234 = 300 (current HP), so
                // this field is not a decoded monster max. Do not hash it.
                mixU8(h, *reinterpret_cast<uint8_t*>(fieldPtr(actor, 0x394)));
                mixU8(h, *reinterpret_cast<uint8_t*>(fieldPtr(actor, 0x396)));
                // +0x474 is a pending UI notification flag, not simulation
                // state: the scene loop checks it and calls the actor's
                // vtable+0x54, which builds "ui_NotifyShowLevelIcon( %d, %d, 0)"
                // and writes UI fields +0x3b7/+0x3b8. It is excluded from the
                // logic hash; positions, HP, 0x394/0x396 and 0x475 stay in.
                mixU8(h, *reinterpret_cast<uint8_t*>(fieldPtr(actor, 0x475)));
            }
        }
    }

    traceStep("hash actors end");
    // Bubble grid scene+0xf40. grid+0x44 -> map, map+0x3b7c rows,
    // map+0x3b78 columns. 0x5d3bd3 returns the cell vector {begin,end} at +4/+8.
    void* bubbleGrid = fieldPtr(v.scene, kOffBubbleGrid);
    void* bubbleMap = nullptr;
    std::memcpy(&bubbleMap, fieldPtr(bubbleGrid, 0x44), sizeof(bubbleMap));
    int rows = bubbleMap ? readI32(fieldPtr(bubbleMap, 0x3b7c)) : 0;
    int cols = bubbleMap ? readI32(fieldPtr(bubbleMap, 0x3b78)) : 0;
    if (!bubbleMap || rows <= 0 || cols <= 0 || rows > 256 || cols > 256) {
        complete = false;
    } else {
        mixU32(h, static_cast<uint32_t>(rows));
        mixU32(h, static_cast<uint32_t>(cols));
        std::vector<void*> seen;
        seen.reserve(64);
        for (int row = 0; row < rows; ++row) {
            for (int col = 0; col < cols; ++col) {
                void* cell = reinterpret_cast<BubbleLookup>(kFnBubbleLookup)(bubbleGrid, row, col);
                if (!cell) continue;
                void** begin = nullptr;
                void** end = nullptr;
                std::memcpy(&begin, fieldPtr(cell, 4), sizeof(begin));
                std::memcpy(&end, fieldPtr(cell, 8), sizeof(end));
                if (!begin && !end) continue;
                if (!begin || !end || end < begin) { complete = false; continue; }
                const ptrdiff_t count = end - begin;
                if (count < 0 || count > 64) { complete = false; continue; }
                for (ptrdiff_t i = 0; i < count; ++i) {
                    void* bubble = begin[i];
                    if (!bubble) { complete = false; continue; }
                    if (std::find(seen.begin(), seen.end(), bubble) != seen.end()) continue;
                    if (seen.size() >= 2048) { complete = false; break; }
                    seen.push_back(bubble);
                    ++out.bubbles;
                    mixU16(h, static_cast<uint16_t>(row));
                    mixU16(h, static_cast<uint16_t>(col));
                    mixU16(h, readU16(fieldPtr(bubble, 0x1c)));
                    mixU16(h, readU16(fieldPtr(bubble, 0x1e)));
                    mixU32(h, readU32(fieldPtr(bubble, 0x20)));
                    mixU32(h, readU32(fieldPtr(bubble, 0x24)));
                    mixU32(h, readU32(fieldPtr(bubble, 0x04)));
                    mixU32(h, readU32(fieldPtr(bubble, 0x08)));
                    mixU32(h, readU32(fieldPtr(bubble, 0x0c)));
                }
            }
        }
        mixU32(h, static_cast<uint32_t>(seen.size()));
    }

    traceStep("hash bubbles end");
    // Both real brick layers participate in practice destruction. Hash cell
    // membership, kind and destruction state, never object/resource pointers.
    // A replay that only hides an obstacle cannot pass this native grid check.
    if (rows > 0 && cols > 0 && rows <= 256 && cols <= 256) {
        using BrickLookup = void*(__thiscall*)(void*, int, int);
        const auto lookup = reinterpret_cast<BrickLookup>(0x5d865c);
        for (unsigned offset : {0xe2cu, 0xe78u}) {
            void* grid = fieldPtr(v.scene, offset);
            mixU32(h, offset);
            for (int row = 0; row < rows; ++row) {
                for (int col = 0; col < cols; ++col) {
                    void* brick = lookup(grid, row, col);
                    mixU8(h, brick ? 1 : 0);
                    if (!brick) continue;
                    mixU32(h, readU32(fieldPtr(brick, 4)));
                    mixU32(h, readU32(fieldPtr(brick, 0x0c)));
                }
            }
        }
    } else complete = false;
    traceStep("hash items begin");
    // Field item grid scene+0xf10. 0x5d9b59 returns the cell vector; the
    // shared scene-item callback reads item+0x0c as the scene item id.
    void* itemGrid = fieldPtr(v.scene, kOffItemGrid);
    if (bubbleMap && rows > 0 && cols > 0 && rows <= 256 && cols <= 256) {
        std::vector<void*> seen;
        seen.reserve(64);
        for (int row = 0; row < rows; ++row) {
            for (int col = 0; col < cols; ++col) {
                void* cell = reinterpret_cast<ItemLookup>(kFnItemLookup)(itemGrid, row, col);
                if (!cell) continue;
                void** begin = nullptr;
                void** end = nullptr;
                std::memcpy(&begin, fieldPtr(cell, 4), sizeof(begin));
                std::memcpy(&end, fieldPtr(cell, 8), sizeof(end));
                if (!begin && !end) continue;
                if (!begin || !end || end < begin) { complete = false; continue; }
                const ptrdiff_t count = end - begin;
                if (count < 0 || count > 64) { complete = false; continue; }
                for (ptrdiff_t i = 0; i < count; ++i) {
                    void* item = begin[i];
                    if (!item) { complete = false; continue; }
                    if (std::find(seen.begin(), seen.end(), item) != seen.end()) continue;
                    if (seen.size() >= 2048) { complete = false; break; }
                    seen.push_back(item);
                    ++out.items;
                    mixU16(h, static_cast<uint16_t>(row));
                    mixU16(h, static_cast<uint16_t>(col));
                    mixU32(h, readU32(fieldPtr(item, 0x0c)));
                }
            }
        }
        mixU32(h, static_cast<uint32_t>(seen.size()));
    } else {
        complete = false;
    }

    traceStep("hash items end");
    traceStep("hash rule begin");
    // Rule object: vtable plus its scalar tail (game pointer at +4 is
    // excluded, so a rebuilt scene does not fail the hash on that pointer).
    void* rule = nullptr;
    std::memcpy(&rule, fieldPtr(v.game, kOffRule), sizeof(rule));
    if (rule) {
        char ruleText[160];
        std::snprintf(ruleText, sizeof(ruleText), "hash rule=%08x v=%08x t=%08x,%08x,%08x,%08x",
                      static_cast<unsigned>(reinterpret_cast<uintptr_t>(rule)), readU32(fieldPtr(rule, 0)),
                      readU32(fieldPtr(rule, 8)), readU32(fieldPtr(rule, 0x0c)),
                      readU32(fieldPtr(rule, 0x10)), readU32(fieldPtr(rule, 0x14)));
        if (traceVerbose()) traceStep(ruleText);
        mixU32(h, readU32(fieldPtr(rule, 0)));
        for (size_t off = 8; off < 0x18; off += 4)
            mixU32(h, readU32(fieldPtr(rule, off)));
    } else {
        complete = false;
    }

    traceStep("hash rule end");
    if (g_hashIncludeRuntime && g_runtime.hash) h = hashValue(h, g_runtime.hash());
    {
        char summary[320];
        std::snprintf(summary, sizeof(summary),
                      "hash summary value=%016llx actors=%u bubbles=%u items=%u clock=%u rng=%08x "
                      "state=%u map=%u elapsed=%u gametime=%u mode=%u practice=%u player=%08x,%u,%u",
                      static_cast<unsigned long long>(h), out.actors,
                      out.bubbles, out.items, readU32(fieldPtr(v.game, kOffClock)),
                      readU32(fieldPtr(v.game, kOffRng)), readU32(fieldPtr(v.game, kOffState)),
                      readU32(fieldPtr(v.game, kOffMap)), readU32(fieldPtr(v.game, kOffGameElapsed)),
                      readU32(fieldPtr(v.game, kOffGameTime)), static_cast<unsigned>(sceneMode()),
                      inPractice() ? 1u : 0u,
                      static_cast<unsigned>(reinterpret_cast<uintptr_t>(v.player)),
                      static_cast<unsigned>(*reinterpret_cast<uint8_t*>(fieldPtr(v.player, 0x394))),
                      static_cast<unsigned>(*reinterpret_cast<uint8_t*>(fieldPtr(v.player, 0x396))));
        traceStep(summary);
    }
    out.value = h;
    out.complete = complete;
    return true;
}

// Diagnostic-only list of the current scene item cells (same lookup as the
// hash). Returns row:col:id entries; never used by save/restore decisions.
struct ItemCell {
    int row = 0;
    int col = 0;
    uint32_t id = 0;
};
inline bool collectItemCells(std::vector<ItemCell>& out) {
    out.clear();
    SceneView v;
    if (!view(v)) return false;
    void* bubbleGrid = fieldPtr(v.scene, kOffBubbleGrid);
    void* bubbleMap = nullptr;
    std::memcpy(&bubbleMap, fieldPtr(bubbleGrid, 0x44), sizeof(bubbleMap));
    const int rows = bubbleMap ? readI32(fieldPtr(bubbleMap, 0x3b7c)) : 0;
    const int cols = bubbleMap ? readI32(fieldPtr(bubbleMap, 0x3b78)) : 0;
    if (!bubbleMap || rows <= 0 || cols <= 0 || rows > 256 || cols > 256) return false;
    void* itemGrid = fieldPtr(v.scene, kOffItemGrid);
    for (int row = 0; row < rows; ++row) {
        for (int col = 0; col < cols; ++col) {
            void* cell = reinterpret_cast<ItemLookup>(kFnItemLookup)(itemGrid, row, col);
            if (!cell) continue;
            void** begin = nullptr;
            void** end = nullptr;
            std::memcpy(&begin, fieldPtr(cell, 4), sizeof(begin));
            std::memcpy(&end, fieldPtr(cell, 8), sizeof(end));
            if (!begin || !end || end < begin) continue;
            const ptrdiff_t count = end - begin;
            if (count < 0 || count > 64) continue;
            for (ptrdiff_t i = 0; i < count; ++i) {
                void* item = begin[i];
                if (!item) continue;
                ItemCell entry;
                entry.row = row;
                entry.col = col;
                entry.id = readU32(fieldPtr(item, 0x0c));
                out.push_back(entry);
                if (out.size() >= 2048) return true;
            }
        }
    }
    return true;
}

inline bool hashSceneBase(HashReport& out) {
    const bool previous = g_hashIncludeRuntime;
    g_hashIncludeRuntime = false;
    const bool ok = hashScene(out);
    g_hashIncludeRuntime = previous;
    return ok;
}

// ---------- journal state ----------

enum class Phase { Idle, Rebuild, Replay, Verify, Failed, PlaybackHold };
inline Phase g_phase = Phase::Idle;
inline bool g_watchOnly = false;
inline bool g_watchPaused = false;
inline unsigned g_watchSpeed = 1;
inline uint32_t g_watchAnchorReal = 0;
inline uint64_t g_watchElapsed = 0;

struct Status {
    bool installed = false;
    bool recording = false;
    bool invalid = false;
    bool replayActive = false;
    bool restoreFailed = false;
    uint32_t firstTick = 0;
    uint32_t savedTick = 0;
    uint32_t entries = 0;
    uint32_t payloadBytes = 0;
    uint32_t pendingMoves = 0;
    uint64_t generation = 0;
    uint64_t lastHash = 0;
    Refusal lastResult = Refusal::Ok;
    char message[192] = {};
};

inline Status g_status;
inline std::vector<Entry> g_entries;
inline uint32_t g_firstTick = 0xffffffffu;
inline uint32_t g_seed = 0;
inline uint64_t g_initialHash = 0;
inline uint32_t g_startRng = 0;
inline uint32_t g_startElapsed = 0;
inline uint32_t g_startWallMs = 0;
inline uint32_t g_constructClock = 0;

// Called from the practice rule factory before the real factory runs. The
// game constructor has already set game+0x10 to GetTickCount; this is the
// seed that scene/rule init consumes.
inline bool g_needInitialHash = true;
inline bool g_recording = false;
inline bool g_invalid = false;
inline bool g_restoringRebuild = false;
inline bool g_inFrame = false;
inline uint32_t g_frameTick = 0;
inline uint32_t g_frameAfter = 0;
inline size_t g_frameStart = 0;
inline size_t g_payloadBytes = 0;
inline uint16_t g_localPlayerId = 0;
inline bool g_journalLegacyCadence = false;
// The package flag describes the original scene-start policy. The current
// policy can change later at a recorded Control9 without rewriting history.
inline bool g_journalLegacyFlameWindow = false;
inline bool g_currentLegacyFlameWindow = false;
inline bool g_preRestoreLegacyFlameWindow = false;
inline bool g_journalLegacyPseudoTiming = false;
inline bool g_currentLegacyPseudoTiming = false;
inline bool g_preRestoreLegacyPseudoTiming = false;
inline bool g_journalLegacyPracticeRules = false;
inline bool g_journalLegacyDamageCadence = false;
inline bool g_currentLegacyPracticeRules = false;
inline bool g_currentLegacyDamageCadence = false;
inline bool g_preRestoreLegacyPracticeRules = false;
inline bool g_preRestoreLegacyDamageCadence = false;
inline void* g_journalGame = nullptr;
inline uint64_t g_journalGeneration = 0;
inline uint32_t g_pendingSeed = 0;
inline bool g_seedActive = false;
inline std::wstring g_saveRoot;
inline std::wstring g_lastFile;

inline void setMessage(const char* text) {
    if (!text) { g_status.message[0] = 0; return; }
    std::snprintf(g_status.message, sizeof(g_status.message), "%s", text);
}
inline void setResult(Refusal code, const char* text = nullptr) {
    g_status.lastResult = code;
    if (text) setMessage(text);
    else setMessage(describe(code));
}
inline void refreshStatus() {
    g_status.recording = g_recording;
    g_status.invalid = g_invalid;
    g_status.firstTick = g_firstTick == 0xffffffffu ? 0 : g_firstTick;
    g_status.entries = static_cast<uint32_t>(g_entries.size());
    g_status.payloadBytes = static_cast<uint32_t>(g_payloadBytes);
    g_status.generation = generation();
}
inline const Status& status() { refreshStatus(); return g_status; }

inline bool validGameForRecord(void* game) {
    return game && currentGame() == game && sceneMode() == 1 && inPractice() &&
        readI32(fieldPtr(game, kOffState)) == 1;
}
inline uint16_t localPlayerIdOf(void* game) {
    void* player = nullptr;
    std::memcpy(&player, fieldPtr(game, kOffPlayer), sizeof(player));
    return player ? readU16(fieldPtr(player, 0x328)) : 0;
}

inline void resetJournal(uint32_t startTick, uint32_t seed) {
    g_journalLegacyCadence = false;
    g_journalLegacyFlameWindow = false;
    g_currentLegacyFlameWindow = false;
    g_preRestoreLegacyFlameWindow = false;
    g_journalLegacyPseudoTiming = false;
    g_currentLegacyPseudoTiming = false;
    g_preRestoreLegacyPseudoTiming = false;
    g_journalLegacyPracticeRules = false;
    g_journalLegacyDamageCadence = false;
    g_currentLegacyPracticeRules = false;
    g_currentLegacyDamageCadence = false;
    g_preRestoreLegacyPracticeRules = false;
    g_preRestoreLegacyDamageCadence = false;
    g_journalGame = nullptr;
    g_journalGeneration = 0;
    g_entries.clear();
    g_payloadBytes = 0;
    g_firstTick = startTick;
    g_initialHash = 0;
    g_startRng = 0;
    g_startElapsed = 0;
    g_startWallMs = 0;
    g_constructClock = 0;
    g_needInitialHash = true;
    g_seed = seed;
    g_invalid = false;
    g_inFrame = false;
    g_recording = true;
    g_frameInputMask = 0;
    g_pendingInputValid = false;
    g_pendingSpacePresses = 0xffffffffu;
    g_inputCodesRecorded = false;
    g_status.savedTick = 0;
    setResult(Refusal::Ok, "journal reset");
}


// After a verified restore the original prefix remains the authoritative
// journal. New frames append to it, so a later save can rebuild from the
// original GAME_BEGIN/seed instead of pretending the restored tick is a new
// scene start.
inline void continueJournal(const Package& pkg) {
    g_journalLegacyCadence = pkg.formatVersion == kLegacyVersion || pkg.legacyCadence;
    g_journalLegacyFlameWindow = initialLegacyFlameWindow(pkg);
    g_journalLegacyPseudoTiming = initialLegacyPseudoTiming(pkg);
    g_journalLegacyPracticeRules = initialLegacyPracticeRules(pkg);
    g_journalLegacyDamageCadence = initialLegacyDamageCadence(pkg);
    // Do not reset g_currentLegacyFlameWindow here: the exact replayed
    // Control9 sequence, including a saved-clock tail, already determined it.
    g_journalGame = currentGame();
    g_journalGeneration = generation();
    g_entries = pkg.entries;
    g_payloadBytes = 0;
    for (const Entry& entry : g_entries) g_payloadBytes += entry.payload.size();
    g_firstTick = pkg.startTick;
    g_seed = pkg.seed;
    g_initialHash = pkg.initialHash;
    g_startRng = pkg.startRng;
    g_startElapsed = pkg.startElapsed;
    g_startWallMs = pkg.startWallMs;
    g_constructClock = pkg.constructClock;
    g_needInitialHash = false;
    g_invalid = false;
    g_inFrame = false;
    g_recording = true;
    std::memcpy(g_inputCodes, pkg.inputCodes, sizeof(g_inputCodes));
    g_inputCodesRecorded = true;
    g_status.savedTick = 0;
    setResult(Refusal::Ok, "journal continues from verified restore");
}

inline void noteSceneSeed(uint32_t seed) {
    if (!inPractice()) return;
    if (g_restoringRebuild) return;
    // A new construction is a new journal even when the previous restore
    // failed; otherwise a failed replay would suppress every later scene.
    if (g_phase != Phase::Idle && g_phase != Phase::Failed) return;
    g_phase = Phase::Idle;
    g_status.restoreFailed = false;
    resetJournal(0xffffffffu, seed);
    g_startWallMs = qqt_practice_frame_timing::clientTick();
    void* game = currentGame();
    g_constructClock = game ? readU32(fieldPtr(game, kOffClock)) : 0;
}

inline bool appendEntry(uint32_t tick, Kind kind, uint32_t schema,
                        const void* payload, unsigned size) {
    if (!g_recording || g_invalid || !g_inFrame) return false;
    if (size > kMaxPayload) { g_invalid = true; setResult(Refusal::BadPayload, "journal payload overflow"); return false; }
    if (!payload && size) { g_invalid = true; setResult(Refusal::BadPayload, "journal null payload"); return false; }
    if (tick > g_frameAfter) { g_invalid = true; setResult(Refusal::BadOrder, "event beyond frame clock"); return false; }
    if (g_entries.size() >= kMaxEntries) { g_invalid = true; setResult(Refusal::TooManyEntries, "journal entry limit"); return false; }
    if (g_payloadBytes + size > 48u * 1024u * 1024u) {
        g_invalid = true; setResult(Refusal::Overflow, "journal size limit"); return false;
    }
    Entry entry;
    entry.tick = tick;
    entry.kind = kind;
    entry.schema = schema;
    if (size) entry.payload.assign(static_cast<const uint8_t*>(payload),
                                   static_cast<const uint8_t*>(payload) + size);
    g_entries.push_back(std::move(entry));
    g_payloadBytes += size;
    return true;
}

inline void noteInputMask(uint32_t tick, uint32_t mask, uint32_t presses = 0xffffffffu) {
    if (g_supplyInputValid) return;
    g_pendingInputTick = tick;
    g_pendingInputMask = mask;
    g_pendingSpacePresses = presses;
    g_pendingInputValid = true;
}

inline bool pollReplayInput(uint32_t mask, uint32_t presses = 0xffffffffu) {
    void* manager = reinterpret_cast<void*>(kLayer + kOffInputManager);
    g_supplyInputMask = mask;
    g_supplySpacePresses = presses;
    g_supplyInputValid = true;
    using Poll = void(__thiscall*)(void*);
    reinterpret_cast<Poll>(kFnInputPoll)(manager);
    const bool consumed = !g_supplyInputValid;
    g_supplyInputValid = false;
    return consumed;
}

inline void beginFrame(void* game, int elapsed) {
    if (traceVerbose()) traceStep("beginFrame enter");
    if (!g_recording || g_invalid || g_inFrame || !validGameForRecord(game)) return;
    if (elapsed < 0 || static_cast<uint32_t>(elapsed) > kMaxTickDelta) {
        g_invalid = true; setResult(Refusal::BadTick, "frame delta out of range"); return;
    }
    const uint32_t tick = readU32(fieldPtr(game, kOffClock));
    const bool firstFrame = g_firstTick == 0xffffffffu;
    if (firstFrame) {
        g_journalGame = game;
        g_journalGeneration = generation();
        g_firstTick = tick;
        // Anchor the replay wall timeline at the first simulated frame, not
        // at construction. Animation/AI frame counters read GetTickCount
        // during that frame; mapping tick 0 to the construction start shifts
        // them by the construction duration.
        g_constructClock = tick;
        g_startWallMs = qqt_practice_frame_timing::clientTick();
        g_needInitialHash = true;
    }
    if (g_needInitialHash && tick == g_firstTick) {
        traceStep("beginFrame initial hash");
        HashReport initial;
        if (hashSceneBase(initial) && initial.complete) g_initialHash = initial.value;
        traceStep("beginFrame initial hash done");
        g_startRng = readU32(fieldPtr(game, kOffRng));
        g_startElapsed = readU32(fieldPtr(game, kOffGameElapsed));
        g_needInitialHash = false;
    }
    g_frameTick = tick;
    g_frameAfter = tick + static_cast<uint32_t>(elapsed);
    if (g_frameAfter < tick) { g_invalid = true; setResult(Refusal::Overflow, "frame clock overflow"); return; }
    g_frameStart = g_entries.size();
    g_localPlayerId = localPlayerIdOf(game);
    g_inFrame = true;
    uint32_t inputMask = 0;
    uint32_t spacePresses = 0xffffffffu;
    if (!g_pendingInputValid || g_pendingInputTick != tick) {
        // The constructor's zero tick can run before the first native Poll
        // (observed 2026-10-31 as "missing native input for frame" on
        // frame 1). That tick had no poll mask to consume; record the
        // explicit idle mask instead of poisoning the whole journal. A
        // missing mask on any later frame still fails closed.
        if (!(firstFrame && elapsed == 0)) {
            g_invalid = true;
            setResult(Refusal::BadJournal, "missing native input for frame");
            return;
        }
        g_pendingInputValid = false;
    } else {
        inputMask = g_pendingInputMask;
        spacePresses = g_pendingSpacePresses;
        g_pendingInputValid = false;
    }
    g_frameInputMask = inputMask;
    if (spacePresses == 0xffffffffu) {
        if (!appendEntry(tick, Kind::Input, 0, &inputMask, sizeof(inputMask))) return;
    } else {
        const uint32_t sample[] = {inputMask, spacePresses};
        if (!appendEntry(tick, Kind::Input, 1, sample, sizeof(sample))) return;
    }
}

// The frame is inserted at the exact point where the scene clock advanced:
// events captured before the advance stay before it, events captured after
// the advance stay after it.
inline void endFrame(void* game, int elapsed) {
    if (!g_inFrame) return;
    g_inFrame = false;
    if (!g_recording || g_invalid) return;
    if (!validGameForRecord(game)) { g_invalid = true; setResult(Refusal::SceneLost, "scene left during frame"); return; }
    const uint32_t after = readU32(fieldPtr(game, kOffClock));
    if (static_cast<uint32_t>(elapsed) > kMaxTickDelta || after != g_frameAfter) {
        char text[160];
        std::snprintf(text, sizeof(text), "clock jump %u -> %u, elapsed %d", g_frameTick, after, elapsed);
        g_invalid = true; setResult(Refusal::BadTick, text);
        return;
    }
    // Only an input-only frame can join a storage block. Eventful frames
    // retain their original input/event/frame ordering verbatim.
    if (g_frameStart + 1 == g_entries.size() &&
        g_entries[g_frameStart].kind == Kind::Input) {
        uint32_t mask = 0, presses = 0;
        if (decodeInput(g_entries[g_frameStart], mask, presses)) {
            const size_t inputBytes = g_entries[g_frameStart].payload.size();
            if (g_frameStart && g_entries[g_frameStart - 1].kind == Kind::FrameBlock &&
                appendBlockSample(g_entries[g_frameStart - 1], g_frameTick,
                    static_cast<uint32_t>(elapsed), mask, presses)) {
                g_entries.pop_back();
                g_payloadBytes = g_payloadBytes - inputBytes + kBlockSampleBytes;
                return;
            }
            Entry block;
            if (appendBlockSample(block, g_frameTick, static_cast<uint32_t>(elapsed), mask, presses)) {
                g_entries[g_frameStart] = std::move(block);
                g_payloadBytes = g_payloadBytes - inputBytes + kBlockSampleBytes;
                return;
            }
        }
    }
    size_t split = g_frameStart;
    while (split < g_entries.size() && g_entries[split].tick <= g_frameTick) ++split;
    if (split < g_entries.size() && g_entries[split].tick > g_frameAfter) {
        g_invalid = true; setResult(Refusal::BadOrder, "event after frame clock");
        return;
    }
    Entry frame;
    frame.tick = g_frameTick;
    frame.kind = Kind::Frame;
    frame.schema = static_cast<uint32_t>(elapsed);
    g_entries.insert(g_entries.begin() + static_cast<ptrdiff_t>(split), std::move(frame));
    if (g_entries.size() > kMaxEntries) {
        g_invalid = true; setResult(Refusal::TooManyEntries, "journal entry limit");
    }
}

inline void recordMove(uint32_t tick, const void* data, unsigned size) {
    if (size != kMoveBytes) return;
    // The two native senders can emit distinct same-tick packets (single
    // actor and all-actor). Keep each distinct verbatim packet; only suppress
    // an identical duplicate. Native playback dispatches every record.
    for (auto it = g_entries.rbegin(); it != g_entries.rend(); ++it) {
        if (it->tick != tick) break;
        if (it->kind != Kind::LocalMove) continue;
        if (it->payload.size() == size && !std::memcmp(it->payload.data(), data, size))
            return;
    }
    appendEntry(tick, Kind::LocalMove, kSchemaMove, data, size);
}
inline unsigned actionBytes(uint32_t schema) {
    return schema == kSchemaBubblePlace ? 15u : 32u;
}

inline unsigned g_nativeActionDepth = 0;
inline void (*g_eventCapture)(unsigned, const void*, unsigned) = nullptr;

inline void recordAction(uint32_t tick, uint32_t schema, const void* data, unsigned size) {
    // Native application of a root action emits its own child events. For
    // example FAF invokes FB0 to consume one item. Recording both makes a
    // restore consume the same item twice (observed with banana item 42).
    if (g_nativeActionDepth || schema == kSchemaPickupContact) return;
    // Native keyboard commands run inside the game's tick. Replaying their
    // derived host event before the tick advances collision by one frame.
    // Let the recorded Poll regenerate those commands at the native phase.
    if ((schema == kSchemaActiveItem || schema == kSchemaActiveItem2) &&
        (g_frameInputMask & (0x3fffu << 5))) return;
    if (schema == kSchemaBubblePlace && (g_frameInputMask & (1u << 4))) return;
    if (size > kMaxActionBytes) size = kMaxActionBytes;
    // The same local placement can reach the host receiver and the network
    // sender. Keep one action per tick/schema/prefix.
    for (auto it = g_entries.rbegin(); it != g_entries.rend(); ++it) {
        if (it->tick != tick) break;
        if (it->kind != Kind::LocalAction || it->schema != schema) continue;
        if (it->payload.size() == size && size && !std::memcmp(it->payload.data(), data, size))
            return;
    }
    appendEntry(tick, Kind::LocalAction, schema, data, size);
}

inline void recordLocalAction(void* game, uint32_t schema, const void* data, unsigned size) {
    (void)size;
    if (!g_recording || g_inFrame == false || !game || !data) return;
    const uint16_t owner = readU16(data);
    const uint16_t player = localPlayerIdOf(game);
    if (!owner || !player || owner != player) return;
    recordAction(readU32(fieldPtr(game, kOffClock)), schema, data, actionBytes(schema));
}

inline void recordControl(void* game, unsigned option, uint32_t value) {
    if (!game || !validGameForRecord(game) || g_phase != Phase::Idle) return;
    const bool inFrame = g_inFrame;
    const uint32_t after = g_frameAfter;
    const uint32_t tick = readU32(fieldPtr(game, kOffClock));
    g_inFrame = true;
    g_frameAfter = std::max(after, tick);
    appendEntry(tick, Kind::Control, option, &value, sizeof(value));
    g_inFrame = inFrame;
    g_frameAfter = after;
}

inline void truncateAt(uint32_t target) {
    if (g_entries.empty()) return;
    while (!g_entries.empty()) {
        const Entry& last = g_entries.back();
        if (last.tick > target) { g_payloadBytes -= last.payload.size(); g_entries.pop_back(); continue; }
        if ((last.kind == Kind::Frame || last.kind == Kind::FrameBlock) && last.tick + last.schema > target) {
            g_payloadBytes -= last.payload.size(); g_entries.pop_back(); continue;
        }
        break;
    }
    g_status.savedTick = target;
}

// ---------- native hooks ----------

struct Patch {
    uintptr_t site = 0;
    uint8_t original[8] = {};
    unsigned length = 0;
};
inline std::vector<Patch> g_patches;
inline bool g_hooked = false;
inline bool g_seedPatched = false;
inline HostHandler g_originalHost = nullptr;
inline RecorderAppend g_originalAppend = nullptr;
inline uint32_t g_moveCalls = 0;
inline uint32_t g_moveApplied = 0;
inline bool g_replayApplyFailed = false;
inline void* g_realGetTickCount = nullptr;
inline uint32_t g_virtualBase = 0;
inline uint32_t g_virtualFixed = 0;
inline int g_virtualMode = 0;  // 0 real, 1 scene clock, 2 fixed construction time
inline bool g_virtualClockInstalled = false;
inline uint32_t g_replayInstallReal = 0;
inline uint32_t g_replayWallMs = 0;
inline bool takeReplayMove(void*& payload);

inline LiveStart liveStart() { return reinterpret_cast<LiveStart>(kFnLiveStart); }
inline SceneTick sceneTick() { return reinterpret_cast<SceneTick>(kFnSceneTick); }
inline HostHandler hostHandler() { return reinterpret_cast<HostHandler>(kFnHostHandler); }

inline bool writeCode(void* address, const void* bytes, size_t size) {
    DWORD oldProtect = 0;
    if (!VirtualProtect(address, size, PAGE_EXECUTE_READWRITE, &oldProtect)) return false;
    std::memcpy(address, bytes, size);
    VirtualProtect(address, size, oldProtect, &oldProtect);
    FlushInstructionCache(GetCurrentProcess(), address, size);
    return true;
}

inline bool fitsCall(uintptr_t site, uintptr_t target) {
    const int64_t delta = static_cast<int64_t>(target) - static_cast<int64_t>(site + 5);
    return delta >= INT32_MIN && delta <= INT32_MAX;
}

// Allocate a small executable thunk within +/-1.5GB of the client so a 5-byte
// relative call can reach it even when the DLL itself is far away.
inline void* nearThunk(uintptr_t site, void* destination) {
    if (fitsCall(site, reinterpret_cast<uintptr_t>(destination))) return destination;
    for (uintptr_t base = 0x10000000u; base >= 0x01000000u; base -= 0x01000000u) {
        void* memory = VirtualAlloc(reinterpret_cast<void*>(base), 0x1000,
                                    MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
        if (!memory) continue;
        uint8_t code[8] = {0xb8, 0, 0, 0, 0, 0xff, 0xe0, 0x90};
        const uintptr_t target = reinterpret_cast<uintptr_t>(destination);
        std::memcpy(code + 1, &target, sizeof(target));
        std::memcpy(memory, code, sizeof(code));
        FlushInstructionCache(GetCurrentProcess(), memory, sizeof(code));
        return memory;
    }
    return nullptr;
}

inline bool patchCall(uintptr_t site, void* hook, unsigned length) {
    if (length < 5) return false;
    for (const Patch& patch : g_patches) if (patch.site == site) return true;
    void* target = nearThunk(site, hook);
    if (!target) return false;
    Patch patch;
    patch.site = site;
    patch.length = length;
    std::memcpy(patch.original, reinterpret_cast<const void*>(site), length);
    uint8_t bytes[6] = {0xe8, 0, 0, 0, 0, 0x90};
    const int32_t delta = static_cast<int32_t>(reinterpret_cast<uintptr_t>(target) - (site + 5));
    std::memcpy(bytes + 1, &delta, sizeof(delta));
    if (!writeCode(reinterpret_cast<void*>(site), bytes, length)) return false;
    g_patches.push_back(patch);
    return true;
}

inline void rollbackPatches() {
    for (auto it = g_patches.rbegin(); it != g_patches.rend(); ++it)
        writeCode(reinterpret_cast<void*>(it->site), it->original, it->length);
    g_patches.clear();
}

// The host handler is called with receiver in ECX, schema and payload on the
// stack, and cleans 8 bytes (the same contract as 0x87960b). __fastcall maps
// ECX/EDX and leaves the two stack arguments to the callee cleanup.
extern "C" inline void __fastcall hostHook(void* receiver, void*, int schema, void* payload) {
    void* game = receiver ? static_cast<uint8_t*>(receiver) - 0x4ea8 : nullptr;
    const bool itemTrace = inPractice() && game == currentGame() && payload &&
        (schema == kSchemaActiveItem || schema == kSchemaActiveItem2 || schema == kSchemaPickupContact);
    const uint32_t item = itemTrace ? readU32(fieldPtr(payload, 6)) : 0;
    const uint32_t beforeCount = itemTrace ? inventoryCountForTrace(game, item) : 0;
    if (g_recording && g_inFrame && game && validGameForRecord(game) && payload) {
        const uint32_t tick = readU32(fieldPtr(game, kOffClock));
        const uint16_t owner = readU16(payload);
        const uint16_t player = localPlayerIdOf(game);
        bool capture = false;
        unsigned size = 0;
        if (schema == kSchemaBubblePlace && owner == player) { capture = true; size = 15; }
        else if ((schema == kSchemaPickupContact || schema == kSchemaActiveItem ||
                  schema == kSchemaActiveItem2) && owner == player) { capture = true; size = 32; }
        if (capture) recordAction(tick, static_cast<uint32_t>(schema), payload, size);
    }
    if (g_originalHost) {
        ++g_nativeActionDepth;
        g_originalHost(receiver, schema, payload);
        --g_nativeActionDepth;
    }
    if (itemTrace && game == currentGame()) {
        char text[160];
        std::snprintf(text, sizeof(text), "item-dispatch schema=%x item=%u count=%u->%u replay=%u tick=%u",
            schema, item, beforeCount, inventoryCountForTrace(game, item),
            g_status.replayActive ? 1u : 0u, readU32(fieldPtr(game, kOffClock)));
        traceStep(text);
    }
}

// 0x0FA2 payload layout (read from the sender that builds it): byte count at
// +2, u16 actor ids at +7, 20-byte movement records at +0x27. The single-player
// sender and the all-actor sender both mention the local player; extract that
// actor's 20-byte record into the canonical 0x167-byte single packet.
inline bool extractLocalMove(const void* data, unsigned size, uint16_t playerId,
                             uint8_t out[kMoveBytes]) {
    if (!data || size < 0x27 || !playerId) return false;
    const auto* bytes = static_cast<const uint8_t*>(data);
    const unsigned count = bytes[2];
    if (!count || count > 8) return false;
    if (size < 0x27 + count * 20) return false;
    for (unsigned i = 0; i < count; ++i) {
        uint16_t id = 0;
        std::memcpy(&id, bytes + 7 + i * 2, sizeof(id));
        if (id != playerId) continue;
        if (count == 1 && size >= kMoveBytes) {
            std::memcpy(out, bytes, kMoveBytes);
        } else {
            std::memset(out, 0, kMoveBytes);
            out[0] = bytes[0];
            out[1] = bytes[1];
            out[2] = 1;
            std::memcpy(out + 7, &playerId, sizeof(playerId));
            std::memcpy(out + 0x27, bytes + 0x27 + i * 20, 20);
        }
        return true;
    }
    return false;
}

inline bool payloadMentionsPlayer(const void* data, unsigned size, uint16_t playerId) {
    if (!data || size < 9 || !playerId) return false;
    const auto* bytes = static_cast<const uint8_t*>(data);
    const unsigned count = bytes[2];
    if (!count || count > 8 || size < 7 + count * 2) return false;
    for (unsigned i = 0; i < count; ++i) {
        uint16_t id = 0;
        std::memcpy(&id, bytes + 7 + i * 2, sizeof(id));
        if (id == playerId) return true;
    }
    return false;
}

// Local action senders (0x0FA3 placement, 0x0FAC pickup contact and
// 0x0FAF/0x0FB0 held-item actions) also append through 0x5a2f4c. Capture the
// bounded local prefix at those call sites; the host handler hook is a second,
// deduplicated capture path for actions delivered directly to 0x87960b.
extern "C" inline void __fastcall actionSendHook(void* layerObject, void*, int schema, void* data) {
    if (g_eventCapture && schema == kSchemaBubblePlace && data)
        g_eventCapture(schema, data, 15);
    const bool action = schema == static_cast<int>(kSchemaBubblePlace) ||
        schema == static_cast<int>(kSchemaPickupContact) ||
        schema == static_cast<int>(kSchemaActiveItem) ||
        schema == static_cast<int>(kSchemaActiveItem2);
    if (action && data && g_recording && g_inFrame) {
        void* game = currentGame();
        if (validGameForRecord(game))
            recordAction(readU32(fieldPtr(game, kOffClock)), static_cast<uint32_t>(schema),
                         data, actionBytes(schema));
    }
    if (g_originalAppend) g_originalAppend(layerObject, schema, data);
}

// 0x0FA2 sender sites call 0x5a2f4c(layer, schema, data) and clean 8 bytes.
// Native PlayRecord reads/decodes each event into a 0x168-byte buffer
// (0x5a3b5f/0x5a3b7c/0x5c50d7) and calls 0x5c874f with that raw buffer. The
// dispatcher then calls 0x87960b and the second local handler 0x5dd974.
// Dispatch the journal's raw buffer, not its encoded network form; the
// encoder path was only needed for the writer/append, not this dispatcher.
// Native PlayRecord chain (same client, replay handoff 2026-10-31):
//   raw 0x167 -> codec->vtable[0x10] encode -> wire
//   wire -> codec->vtable[0x14] decode -> struct (native buffer 0x2360)
//   dispatch 0x5c874f(game, schema, struct, &applied)
// The tick runs after all records at the current clock. decoded is the only
// form 0x87960b accepts; wire/raw must not be passed to the sink.
using DecodeInvoke = int(__stdcall*)(void* codec, unsigned schema, void* out,
                                     const void* in, unsigned inLen, int flag);
using DispatchInvoke = void(__thiscall*)(void* game, unsigned schema, void* decoded,
                                         unsigned char* applied);

inline Refusal dispatchDecoded(void* game, unsigned schema, const void* raw, unsigned rawSize) {
    if (!game || !raw || !g_hooked) return Refusal::ReplayApply;
    if (rawSize != rawBytesForSchema(schema)) return Refusal::ReplayApply;
    if (readI32(fieldPtr(game, kOffState)) == 2) return Refusal::ReplayApply;
    void* layer = reinterpret_cast<void*>(kLayer);
    const uint32_t codec = readU32(fieldPtr(layer, 0x7cc));
    if (!codec) return Refusal::ReplayApply;
    const uint32_t vtable = readU32(reinterpret_cast<const void*>(uintptr_t(codec)));
    if (!vtable) return Refusal::ReplayApply;
    const uint32_t decodeFunction = readU32(reinterpret_cast<const void*>(uintptr_t(vtable) + 0x14));
    if (!decodeFunction) return Refusal::ReplayApply;
    void* player = nullptr;
    std::memcpy(&player, fieldPtr(game, kOffPlayer), sizeof(player));
    const float x1 = player ? readF32(fieldPtr(player, 0x338)) : 0.0f;
    const int state = readI32(fieldPtr(game, kOffState));
    const uint32_t seat = readU32(fieldPtr(layer, 0x56ee8));
    unsigned char wire[kMaxEncodedPayload] = {};
    unsigned wireLength = 0;
    if (!encodeForHost(schema, raw, rawSize, wire, sizeof(wire), wireLength))
        return Refusal::ReplayApply;
    static unsigned char decoded[0x2360];
    std::memset(decoded, 0, sizeof(decoded));
    const int decodeResult = reinterpret_cast<DecodeInvoke>(uintptr_t(decodeFunction))(
        reinterpret_cast<void*>(uintptr_t(codec)), schema, decoded, wire, wireLength, 1);
    if (decodeResult < 0) return Refusal::ReplayApply;
    const float xDecode = player ? readF32(fieldPtr(player, 0x338)) : 0.0f;
    const bool same = rawSize <= sizeof(decoded) && !std::memcmp(raw, decoded, rawSize);
    unsigned char applied = 0;
    if (schema == kSchemaActiveItem || schema == kSchemaActiveItem2) {
        // These commands were captured at the host entry, not at the full
        // network dispatcher. Re-enter that same boundary: the dispatcher
        // also invokes the client leg and can generate a second collision.
        if (!g_originalHost) return Refusal::ReplayApply;
        ++g_nativeActionDepth;
        g_originalHost(static_cast<uint8_t*>(game) + 0x4ea8, schema, decoded);
        --g_nativeActionDepth;
    } else {
        reinterpret_cast<DispatchInvoke>(kFnEventDispatch)(
            game, schema, decoded, &applied);
    }
    const float x2 = player ? readF32(fieldPtr(player, 0x338)) : 0.0f;
    {
        char text[224];
        std::snprintf(text, sizeof(text),
                      "probe0 schema=%x raw=%u wire=%u decode=%d same=%d",
                      schema, rawSize, wireLength, decodeResult, same ? 1 : 0);
        traceStep(text);
        std::snprintf(text, sizeof(text),
                      "probe1 x1=%.4f xDecode=%.4f x2=%.4f state=%d seat=%08x applied=%u",
                      x1, xDecode, x2, state, seat, static_cast<unsigned>(applied));
        traceStep(text);
    }
    return Refusal::Ok;
}

extern "C" inline void __fastcall moveHook(void* layerObject, void*, int schema, void* data) {
    if (g_eventCapture && schema == kSchemaMove && data)
        g_eventCapture(schema, data, kMoveBytes);
    if (schema == kSchemaMove && data) {
        void* game = currentGame();
        const uint16_t player = game ? localPlayerIdOf(game) : 0;
        // Verbatim 0x167 only: native encode->decode->dispatch needs the full
        // multi-actor sender struct. Never normalize it to one actor here.
        if (g_recording && g_inFrame && validGameForRecord(game) &&
            payloadMentionsPlayer(data, kMoveBytes, player))
            recordMove(readU32(fieldPtr(game, kOffClock)), data, kMoveBytes);
    }
    if (g_originalAppend) g_originalAppend(layerObject, schema, data);
}

extern "C" inline uint32_t __cdecl seedHook() {
    return g_seedActive ? g_pendingSeed : qqt_practice_frame_timing::clientTick();
}

// Scan only the client's executable pages for `E8 rel32` targeting a known
// native function. The encrypted code region is decrypted by the time a
// practice scene is live; scanning then sees the real call sites.
inline unsigned patchCallsTo(uintptr_t target, void* hook, bool requirePushSchema) {
    auto* base = reinterpret_cast<uint8_t*>(GetModuleHandleW(nullptr));
    if (!base || reinterpret_cast<uintptr_t>(base) != kImageBase) return 0;
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return 0;
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE) return 0;
    const uintptr_t begin = kImageBase;
    const uintptr_t end = begin + nt->OptionalHeader.SizeOfImage;
    unsigned patched = 0;
    uintptr_t address = begin;
    while (address + 6 < end) {
        MEMORY_BASIC_INFORMATION info{};
        if (!VirtualQuery(reinterpret_cast<void*>(address), &info, sizeof(info))) break;
        const uintptr_t regionEnd = reinterpret_cast<uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (info.State == MEM_COMMIT && !(info.Protect & (PAGE_NOACCESS | PAGE_GUARD)) &&
            (info.Protect & (PAGE_EXECUTE | PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY))) {
            for (uintptr_t at = address; at + 6 <= regionEnd; ++at) {
                const uint8_t opcode = *reinterpret_cast<const uint8_t*>(at);
                if (opcode != 0xe8) continue;
                int32_t relative = 0;
                std::memcpy(&relative, reinterpret_cast<const void*>(at + 1), sizeof(relative));
                if (static_cast<uint32_t>(at + 5) + static_cast<uint32_t>(relative) != target) continue;
                if (requirePushSchema) {
                    const uint8_t expected[5] = {0x68, 0xa2, 0x0f, 0x00, 0x00};
                    if (at < 5 || std::memcmp(reinterpret_cast<const void*>(at - 5), expected, 5)) continue;
                }
                if (patchCall(at, hook, 5)) ++patched;
            }
            address = regionEnd;
        } else {
            address = regionEnd;
        }
    }
    return patched;
}

inline uint32_t WINAPI virtualGetTickCount() {
    static uint32_t calls = 0;
    ++calls;
    if (calls == 1 || calls == 10000 || calls == 100000) {
        char text[96];
        std::snprintf(text, sizeof(text), "vclock call=%u mode=%d fixed=%u base=%u", calls,
                      g_virtualMode, g_virtualFixed, g_virtualBase);
        traceStep(text);
    }
    if (g_virtualMode == 2) return g_virtualFixed;
    if (g_virtualMode == 1) {
        void* game = currentGame();
        return game ? g_virtualBase + readU32(fieldPtr(game, kOffClock)) : g_virtualBase;
    }
    using Real = DWORD(WINAPI*)();
    return g_realGetTickCount ? reinterpret_cast<Real>(g_realGetTickCount)() : GetTickCount();
}

inline bool installVirtualClock(uint32_t base) {
    if (g_virtualClockInstalled) return true;
    {
        char text[96];
        std::snprintf(text, sizeof(text), "vclock install base=%u", base);
        traceStep(text);
    }
    auto* slot = reinterpret_cast<void**>(0x861f04);
    g_realGetTickCount = *slot;
    if (!g_realGetTickCount || g_realGetTickCount == reinterpret_cast<void*>(&virtualGetTickCount))
        return false;
    void* hook = reinterpret_cast<void*>(&virtualGetTickCount);
    if (!writeCode(slot, &hook, sizeof(hook))) {
        g_realGetTickCount = nullptr;
        return false;
    }
    g_virtualBase = base;
    g_virtualMode = 1;
    g_virtualClockInstalled = true;
    return true;
}

inline void setVirtualFixed(uint32_t value) {
    g_virtualFixed = value;
    g_virtualMode = 2;
}
inline void setVirtualScene(uint32_t base) {
    g_virtualBase = base;
    g_virtualMode = 1;
}
// Wall time on the replay timeline, derived from the scene clock. Used by
// practice timers during replay so they advance with the recorded frames
// instead of real time. Returns false when no virtual clock is active.
inline bool sceneWallTime(uint32_t& out) {
    if (!g_virtualClockInstalled) return false;
    void* game = currentGame();
    if (!game) return false;
    out = g_virtualBase + readU32(fieldPtr(game, kOffClock));
    return true;
}
inline uint32_t realTick() {
    if (qqt_practice_frame_timing::state.enabled) return qqt_practice_frame_timing::wallMs();
    using Real = DWORD(WINAPI*)();
    return g_realGetTickCount ? reinterpret_cast<Real>(g_realGetTickCount)() : GetTickCount();
}

inline void uninstallVirtualClock() {
    if (!g_virtualClockInstalled) return;
    auto* slot = reinterpret_cast<void**>(0x861f04);
    writeCode(slot, &g_realGetTickCount, sizeof(void*));
    g_virtualClockInstalled = false;
    g_virtualMode = 0;
}

inline unsigned patchMoveSites() {
    auto* base = reinterpret_cast<uint8_t*>(GetModuleHandleW(nullptr));
    if (!base || reinterpret_cast<uintptr_t>(base) != kImageBase) return 0;
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return 0;
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE) return 0;
    const uintptr_t end = kImageBase + nt->OptionalHeader.SizeOfImage;
    unsigned patched = 0;
    uintptr_t address = kImageBase;
    while (address + 6 < end) {
        MEMORY_BASIC_INFORMATION info{};
        if (!VirtualQuery(reinterpret_cast<void*>(address), &info, sizeof(info))) break;
        const uintptr_t regionEnd = reinterpret_cast<uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (info.State == MEM_COMMIT && !(info.Protect & (PAGE_NOACCESS | PAGE_GUARD)) &&
            (info.Protect & (PAGE_EXECUTE | PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY))) {
            for (uintptr_t at = address; at + 6 <= regionEnd; ++at) {
                if (*reinterpret_cast<const uint8_t*>(at) != 0xe8) continue;
                int32_t relative = 0;
                std::memcpy(&relative, reinterpret_cast<const void*>(at + 1), sizeof(relative));
                if (static_cast<uint32_t>(at + 5) + static_cast<uint32_t>(relative) != kFnRecorderAppend)
                    continue;
                bool already = false;
                for (const Patch& patch : g_patches) if (patch.site == at) { already = true; break; }
                if (already) continue;
                bool move = false;
                for (unsigned back = 5; back <= 24 && at >= back; ++back) {
                    const uintptr_t candidate = at - back;
                    if (*reinterpret_cast<const uint8_t*>(candidate) == 0x68 &&
                        *reinterpret_cast<const uint32_t*>(candidate + 1) == kSchemaMove) {
                        move = true;
                        break;
                    }
                }
                if (move && patchCall(at, reinterpret_cast<void*>(&moveHook), 5)) ++patched;
            }
            address = regionEnd;
        } else {
            address = regionEnd;
        }
    }
    return patched;
}

inline unsigned patchActionSites() {
    auto* base = reinterpret_cast<uint8_t*>(GetModuleHandleW(nullptr));
    if (!base || reinterpret_cast<uintptr_t>(base) != kImageBase) return 0;
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return 0;
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE) return 0;
    const uintptr_t end = kImageBase + nt->OptionalHeader.SizeOfImage;
    unsigned patched = 0;
    uintptr_t address = kImageBase;
    while (address + 6 < end) {
        MEMORY_BASIC_INFORMATION info{};
        if (!VirtualQuery(reinterpret_cast<void*>(address), &info, sizeof(info))) break;
        const uintptr_t regionEnd = reinterpret_cast<uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (info.State == MEM_COMMIT && !(info.Protect & (PAGE_NOACCESS | PAGE_GUARD)) &&
            (info.Protect & (PAGE_EXECUTE | PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY))) {
            for (uintptr_t at = address; at + 6 <= regionEnd; ++at) {
                if (*reinterpret_cast<const uint8_t*>(at) != 0xe8) continue;
                int32_t relative = 0;
                std::memcpy(&relative, reinterpret_cast<const void*>(at + 1), sizeof(relative));
                if (static_cast<uint32_t>(at + 5) + static_cast<uint32_t>(relative) != kFnRecorderAppend)
                    continue;
                bool already = false;
                for (const Patch& patch : g_patches) if (patch.site == at) { already = true; break; }
                if (already) continue;
                // Find a nearby `push imm32` naming one of the local action schemas.
                bool action = false;
                for (unsigned back = 5; back <= 24 && at >= back; ++back) {
                    const uintptr_t candidate = at - back;
                    if (*reinterpret_cast<const uint8_t*>(candidate) != 0x68) continue;
                    uint32_t schema = 0;
                    std::memcpy(&schema, reinterpret_cast<const void*>(candidate + 1), sizeof(schema));
                    if (schema == kSchemaBubblePlace || schema == kSchemaPickupContact ||
                        schema == kSchemaActiveItem || schema == kSchemaActiveItem2) {
                        action = true;
                        break;
                    }
                }
                if (action && patchCall(at, reinterpret_cast<void*>(&actionSendHook), 5)) ++patched;
            }
            address = regionEnd;
        } else {
            address = regionEnd;
        }
    }
    return patched;
}

inline bool installHooks() {
    if (g_hooked) return true;
    traceStep("installHooks enter");
    auto* base = reinterpret_cast<uint8_t*>(GetModuleHandleW(nullptr));
    if (!base || reinterpret_cast<uintptr_t>(base) != kImageBase) {
        setResult(Refusal::NotLive, "client image base is not 0x400000");
        return false;
    }
    g_originalHost = hostHandler();
    g_originalAppend = reinterpret_cast<RecorderAppend>(kFnRecorderAppend);
    unsigned hostSites = patchCallsTo(kFnHostHandler, reinterpret_cast<void*>(&hostHook), false);
    traceStep("installHooks host patched");
    unsigned moveSites = patchMoveSites();
    traceStep("installHooks move patched");
    unsigned actionSites = patchActionSites();
    traceStep("installHooks action patched");
    // Seed call site: ff 15 04 1f 86 00 89 46 10 (call *0x861f04; mov [esi+0x10],eax)
    const uint8_t seedPattern[10] = {0xff, 0x15, 0x04, 0x1f, 0x86, 0x00, 0x89, 0x46, 0x10, 0x00};
    const uint8_t* code = reinterpret_cast<const uint8_t*>(kFnSeedCallSite);
    if (std::memcmp(code, seedPattern, 9) == 0)
        g_seedPatched = patchCall(kFnSeedCallSite, reinterpret_cast<void*>(&seedHook), 6);
    else
        g_seedPatched = false;
    traceStep(g_seedPatched ? "installHooks seed patched" : "installHooks seed missing");
    if (!hostSites || moveSites < 1 || !g_seedPatched) {
        rollbackPatches();
        traceStep("installHooks rollback");
        char text[160];
        std::snprintf(text, sizeof(text), "hook scan failed host=%u move=%u action=%u seed=%d", hostSites, moveSites, actionSites, g_seedPatched ? 1 : 0);
        setResult(Refusal::NotLive, text);
        return false;
    }
    g_hooked = true;
    g_status.installed = true;
    traceStep("installHooks done");
    char text[160];
    std::snprintf(text, sizeof(text), "hooks installed host=%u move=%u action=%u", hostSites, moveSites, actionSites);
    setResult(Refusal::Ok, text);
    return true;
}

inline bool ensureHooksForPractice() {
    if (g_hooked) return true;
    if (!inPractice()) return false;
    static uint32_t retryAt = 0;
    const uint32_t now = GetTickCount();
    if (retryAt && static_cast<int32_t>(now - retryAt) < 0) return false;
    const bool ok = installHooks();
    if (!ok) retryAt = now + 5000;
    return ok;
}

inline void uninstallHooks() {
    rollbackPatches();
    g_hooked = false;
    g_seedPatched = false;
    g_status.installed = false;
    g_originalHost = nullptr;
    g_originalAppend = nullptr;
}

// ---------- rebuild and replay ----------

inline Package g_package;
inline FrameStep g_replayStep;
inline bool legacyReplayHash() {
    return g_package.formatVersion == kLegacyVersion &&
        (g_phase == Phase::Rebuild || g_phase == Phase::Replay ||
         g_phase == Phase::Verify || g_phase == Phase::PlaybackHold);
}
inline bool legacyReplayCadence() {
    if (!inPractice()) return false;
    if (g_phase == Phase::Rebuild || g_phase == Phase::Replay ||
        g_phase == Phase::Verify || g_phase == Phase::PlaybackHold)
        return g_package.formatVersion == kLegacyVersion || g_package.legacyCadence;
    void* game = currentGame();
    return g_recording && g_journalLegacyCadence && game == g_journalGame &&
        g_journalGeneration && generation() == g_journalGeneration && validGameForRecord(game);
}
inline void setLegacyFlameWindow(bool legacy) { g_currentLegacyFlameWindow = legacy; }
inline bool legacyFlameWindow() {
    if (!inPractice()) return false;
    if (g_phase == Phase::Rebuild || g_phase == Phase::Replay ||
        g_phase == Phase::Verify || g_phase == Phase::PlaybackHold)
        return g_currentLegacyFlameWindow;
    void* game = currentGame();
    return g_currentLegacyFlameWindow && g_recording && game == g_journalGame &&
        g_journalGeneration && generation() == g_journalGeneration && validGameForRecord(game);
}
inline void setLegacyPseudoTiming(bool legacy) { g_currentLegacyPseudoTiming = legacy; }
inline bool legacyPseudoTiming() {
    if (!inPractice()) return false;
    if (g_phase == Phase::Rebuild || g_phase == Phase::Replay ||
        g_phase == Phase::Verify || g_phase == Phase::PlaybackHold)
        return g_currentLegacyPseudoTiming;
    void* game = currentGame();
    return g_currentLegacyPseudoTiming && g_recording && game == g_journalGame &&
        g_journalGeneration && generation() == g_journalGeneration && validGameForRecord(game);
}
inline void setLegacyPracticeRules(bool legacy) { g_currentLegacyPracticeRules = legacy; }
inline bool legacyPracticeRules() {
    if (!inPractice()) return false;
    if (g_phase == Phase::Rebuild || g_phase == Phase::Replay ||
        g_phase == Phase::Verify || g_phase == Phase::PlaybackHold)
        return g_currentLegacyPracticeRules;
    void* game = currentGame();
    return g_currentLegacyPracticeRules && g_recording && game == g_journalGame &&
        g_journalGeneration && generation() == g_journalGeneration && validGameForRecord(game);
}
inline void setLegacyDamageCadence(bool legacy) { g_currentLegacyDamageCadence = legacy; }
inline bool legacyDamageCadence() {
    if (!inPractice()) return false;
    if (g_phase == Phase::Rebuild || g_phase == Phase::Replay ||
        g_phase == Phase::Verify || g_phase == Phase::PlaybackHold)
        return g_currentLegacyDamageCadence;
    void* game = currentGame();
    return g_currentLegacyDamageCadence && g_recording && game == g_journalGame &&
        g_journalGeneration && generation() == g_journalGeneration && validGameForRecord(game);
}
inline size_t g_replayIndex = 0;
inline uint32_t g_replayClock = 0;
inline std::vector<const Entry*> g_pendingMoves;
inline size_t g_pendingMoveIndex = 0;
inline uint32_t g_replayMoveCalls = 0;
inline uint32_t g_replayMoveApplied = 0;
inline uint32_t g_replayFrames = 0;
inline uint32_t g_replayMaxFrames = 0;
inline bool g_replayDone = false;
inline bool g_sceneDestroyed = false;

inline bool takeReplayMove(void*& payload) {
    if (g_pendingMoveIndex >= g_pendingMoves.size()) return false;
    const Entry* entry = g_pendingMoves[g_pendingMoveIndex++];
    if (!entry || entry->payload.size() != kMoveBytes) return false;
    payload = const_cast<uint8_t*>(entry->payload.data());
    return true;
}

inline bool replayActive() { return g_phase == Phase::Replay || g_phase == Phase::Verify; }

inline Refusal rebuildScene(const Package& pkg) {
    g_sceneDestroyed = false;
    if (!inPractice() || sceneMode() != 1) return Refusal::NotPractice;
    if (!liveStartInterface()) return Refusal::OldGameReleased;
    // The native mapper still reads the live installation's control config.
    // Refuse a changed layout before destroying the current scene.
    if (std::memcmp(reinterpret_cast<const void*>(kLayer + kOffInputManager + 0x4f),
                    pkg.inputCodes, sizeof(pkg.inputCodes))) return Refusal::BadFlags;
    std::memcpy(g_inputCodes, pkg.inputCodes, sizeof(g_inputCodes));
    void* oldGame = currentGame();
    if (!oldGame || validGameForRecord(oldGame) == false) return Refusal::NotLive;
    if (activeGame() && activeGame() != oldGame) return Refusal::NotLive;
    // Save refuses non-empty pseudo queues. Replay regenerates their native
    // messages on the recorded scene clock rather than serializing pointers.
    const uint64_t oldGeneration = generation();
    if (!oldGeneration) return Refusal::GenerationMissing;
    const Refusal beginCode = validateBegin(pkg.begin, pkg.mapId, pkg.playerId);
    if (beginCode != Refusal::Ok) return beginCode;
    uint8_t beginCopy[kBeginBytes];
    std::memcpy(beginCopy, pkg.begin, kBeginBytes);
    if (!g_seedPatched) return Refusal::NotLive;
    g_pendingSeed = pkg.seed;
    g_seedActive = true;
    g_restoringRebuild = true;
    g_sceneDestroyed = true;
    liveStart()(layer(), beginCopy);
    g_restoringRebuild = false;
    g_seedActive = false;
    void* newGame = currentGame();
    if (!newGame) return Refusal::OldGameReleased;
    if (readU32(fieldPtr(newGame, kOffMap)) != pkg.mapId) return Refusal::FactoryNotEntered;
    if (sceneMode() != 1) return Refusal::NotPractice;
    if (readI32(fieldPtr(newGame, kOffState)) != 1 && readI32(fieldPtr(newGame, kOffState)) != 0)
        return Refusal::NotLive;
    if (!inPractice()) {
        reinterpret_cast<PracticeFlag>(kFnPracticeFlag)(layer(), 1);
        if (!inPractice()) return Refusal::NotPractice;
    }
    const uint64_t newGeneration = generation();
    if (newGeneration <= oldGeneration) return Refusal::FactoryNotEntered;
    if (activeGame() && activeGame() != newGame) return Refusal::NotLive;
    writeU32(fieldPtr(newGame, kOffClock), pkg.startTick);
    writeU32(fieldPtr(newGame, kOffGameElapsed), pkg.startElapsed);
    if (g_restoreGrant) {
        g_restoreGrant = false;
        if (!g_runtime.grant || !g_runtime.grant(newGame)) {
            setResult(Refusal::StateUnconfirmed, "inventory grant rebuild failed");
            return Refusal::StateUnconfirmed;
        }
    }
    const uint32_t rebuiltRng = readU32(fieldPtr(newGame, kOffRng));
    if (rebuiltRng != pkg.startRng) {
        char text[160];
        std::snprintf(text, sizeof(text), "start RNG %08x != %08x", rebuiltRng, pkg.startRng);
        setResult(Refusal::ReplayHash, text);
        return Refusal::ReplayHash;
    }
    HashReport baseline;
    if (!hashSceneBase(baseline) || !baseline.complete) return Refusal::StateUnconfirmed;
    if (baseline.value != pkg.initialHash) {
        char text[192];
        std::snprintf(text, sizeof(text), "initial hash %016llx != %016llx",
                      static_cast<unsigned long long>(baseline.value),
                      static_cast<unsigned long long>(pkg.initialHash));
        setResult(Refusal::ReplayHash, text);
        return Refusal::ReplayHash;
    }
    g_localPlayerId = pkg.playerId;
    g_status.generation = newGeneration;
    return Refusal::Ok;
}

inline Refusal startReplay(const Package& pkg) {
    g_currentLegacyFlameWindow = initialLegacyFlameWindow(pkg);
    g_currentLegacyPseudoTiming = initialLegacyPseudoTiming(pkg);
    g_currentLegacyPracticeRules = initialLegacyPracticeRules(pkg);
    g_currentLegacyDamageCadence = initialLegacyDamageCadence(pkg);
    g_replayIndex = 0;
    g_replayClock = pkg.startTick;
    g_replayFrames = 0;
    g_replayMaxFrames = nativeFrameCount(pkg);
    g_replayStep = FrameStep{};
    g_replayDone = false;
    g_pendingMoves.clear();
    g_pendingMoveIndex = 0;
    g_replayMoveCalls = 0;
    g_replayMoveApplied = 0;
    if (g_runtime.apply) {
        const uint32_t reference = g_virtualClockInstalled ? (g_virtualBase + pkg.savedTick)
                                                           : (GetTickCount() + (pkg.savedTick - pkg.startTick));
        g_runtime.apply(pkg.runtime, reference);
    }
    g_status.replayActive = true;
    g_status.savedTick = pkg.savedTick;
    return Refusal::Ok;
}

// Processes all entries at the current clock, queues recorded moves, delivers
// same-tick local actions, then performs exactly one recorded frame. Returns
// false with a refusal code when the journal or the engine diverges.
inline Refusal replayOneFrame() {
    if (g_phase != Phase::Replay) return Refusal::ReplayOrder;
    SceneView v;
    if (!view(v)) return Refusal::SceneLost;
    if (g_replayClock != readU32(fieldPtr(v.game, kOffClock))) return Refusal::ReplayClock;
    if (g_replayIndex >= g_package.entries.size()) return Refusal::ReplayTimeout;
    g_replayMoveCalls = 0;
    g_replayMoveApplied = 0;
    FrameStep& step = g_replayStep;
    if (!nextFrame(g_package, g_replayIndex, g_replayClock, step)) {
        return g_replayIndex >= g_package.entries.size() ? Refusal::ReplayTimeout
                                                         : Refusal::ReplayOrder;
    }
    // Native 0x5A3DD9 practice phase polls the InputManager before the game
    // step. Replay supplies exactly one recorded mask per frame through the
    // patched native Poll; the outer real Poll is suppressed by the hook.
    uint32_t inputMask = 0, spacePresses = 0;
    if (!step.input || !decodeInput(*step.input, inputMask, spacePresses)) return Refusal::BadPayload;
    for (size_t eventIndex = 0; eventIndex < step.eventsBeforeInput; ++eventIndex) {
        const Entry* event = step.events[eventIndex];
        if (event && event->kind == Kind::Control) {
            if (!g_runtime.control) return Refusal::ReplayApply;
            g_runtime.control(event->schema, detail::get32(event->payload.data()));
        }
    }
    if (!pollReplayInput(inputMask, spacePresses)) {
        setResult(Refusal::ReplayApply, "native input poll missing or refused");
        return Refusal::ReplayApply;
    }
    // Native 0x5A3DD9 order: decode+dispatch every record with tick<=clock in
    // journal order, then call [game->vtable+4](delta). Do not trigger the
    // sender via player+0x478 and do not reorder moves before actions.
    size_t eventIndex = 0;
    for (const Entry* event : step.events) {
        if (!event) return Refusal::BadPayload;
        if (event->kind == Kind::LocalMove) {
            if (event->payload.size() != kMoveBytes) return Refusal::BadPayload;
            if (dispatchDecoded(v.game, kSchemaMove, event->payload.data(), kMoveBytes) !=
                Refusal::Ok) {
                setResult(Refusal::ReplayApply, "native decode/dispatch refused a recorded move");
                return Refusal::ReplayApply;
            }
            ++g_replayMoveApplied;
        } else if (event->kind == Kind::LocalAction) {
            if (event->payload.size() != rawBytesForSchema(event->schema))
                return Refusal::BadPayload;
            if (dispatchDecoded(v.game, event->schema, event->payload.data(),
                                event->payload.size()) != Refusal::Ok) {
                setResult(Refusal::ReplayApply, "native decode/dispatch refused a recorded action");
                return Refusal::ReplayApply;
            }
        } else if (event->kind == Kind::Control) {
            if (eventIndex < step.eventsBeforeInput) { ++eventIndex; continue; }
            if (!g_runtime.control) return Refusal::ReplayApply;
            g_runtime.control(event->schema, detail::get32(event->payload.data()));
        } else {
            return Refusal::BadPayload;
        }
        ++eventIndex;
    }
    const Entry frame = *step.frame;
    const uint32_t before = g_replayClock;
    const uint32_t expected = before + frame.schema;
    if (expected < before) return Refusal::Overflow;
    if (expected > g_package.savedTick) return Refusal::BadTarget;
    // Full native live tick: AI, scene update, bubbles and item collision all
    // run from the rebuilt seed and the recorded frame delta.
    if (g_runtime.tick) {
        g_runtime.tick(v.game, static_cast<int>(frame.schema));
    } else {
        using GameTick = void(__thiscall*)(void*, int);
        reinterpret_cast<GameTick>(kFnGameTick)(v.game, static_cast<int>(frame.schema));
    }
    const uint32_t after = readU32(fieldPtr(currentGame(), kOffClock));
    if (g_replayMoveApplied && traceVerbose()) {
        void* player = nullptr;
        std::memcpy(&player, fieldPtr(v.game, kOffPlayer), sizeof(player));
        char text[128];
        std::snprintf(text, sizeof(text), "probe1 x3=%.4f after_tick=%u moves=%u",
                      player ? readF32(fieldPtr(player, 0x338)) : 0.0f, after, g_replayMoveApplied);
        traceStep(text);
    }
    if (after != expected) {
        char text[160];
        std::snprintf(text, sizeof(text), "replay clock %u -> %u, expected %u", before, after, expected);
        setResult(Refusal::ReplayClock, text);
        return Refusal::ReplayClock;
    }
    g_replayClock = after;
    ++g_replayFrames;
    if (g_replayClock == g_package.savedTick) {
        // Entries recorded after the final tick but at the saved clock are
        // captured after that tick (sender call site). Native dispatch is a
        // pre-tick rule; here there is no further tick, so delivering them
        // after the final tick preserves the capture timing. A zero-delta
        // frame still runs practice post-processing.
        uint32_t tailInputMask = 0;
        uint32_t tailSpacePresses = 0;
        bool tailInputValid = false;
        while (g_replayIndex < g_package.entries.size()) {
            const Entry& tail = g_package.entries[g_replayIndex];
            if (tail.kind == Kind::FrameBlock) {
                if (tailInputValid || !nextFrame(g_package, g_replayIndex, g_replayClock, step) ||
                    !step.frame || step.frame->schema != 0 || !step.events.empty() ||
                    !decodeInput(*step.input, tailInputMask, tailSpacePresses) ||
                    !pollReplayInput(tailInputMask, tailSpacePresses)) return Refusal::ReplayOrder;
                if (g_runtime.tick) g_runtime.tick(v.game, 0);
                else {
                    using GameTick = void(__thiscall*)(void*, int);
                    reinterpret_cast<GameTick>(kFnGameTick)(v.game, 0);
                }
                if (readU32(fieldPtr(currentGame(), kOffClock)) != g_replayClock) return Refusal::ReplayClock;
                ++g_replayFrames;
                continue;
            }
            if (tail.tick != g_package.savedTick) return Refusal::ReplayOrder;
            if (tail.kind == Kind::Input) {
                if (tailInputValid || !decodeInput(tail, tailInputMask, tailSpacePresses))
                    return Refusal::ReplayOrder;
                tailInputValid = true;
            } else if (tail.kind == Kind::LocalAction) {
                if (tail.payload.size() != rawBytesForSchema(tail.schema))
                    return Refusal::BadPayload;
                if (dispatchDecoded(v.game, tail.schema, tail.payload.data(),
                                    tail.payload.size()) != Refusal::Ok) {
                    setResult(Refusal::ReplayApply, "native decode/dispatch refused a tail action");
                    return Refusal::ReplayApply;
                }
            } else if (tail.kind == Kind::Control) {
                if (!g_runtime.control) return Refusal::ReplayApply;
                g_runtime.control(tail.schema, detail::get32(tail.payload.data()));
            } else if (tail.kind == Kind::LocalMove) {
                if (tail.payload.size() != kMoveBytes) return Refusal::BadPayload;
                if (dispatchDecoded(v.game, kSchemaMove, tail.payload.data(), kMoveBytes) !=
                    Refusal::Ok) {
                    setResult(Refusal::ReplayApply, "native decode/dispatch refused a tail move");
                    return Refusal::ReplayApply;
                }
            } else if (tail.kind == Kind::Frame && tail.schema == 0) {
                if (!tailInputValid || !pollReplayInput(tailInputMask, tailSpacePresses)) {
                    setResult(Refusal::ReplayApply, "tail input poll missing");
                    return Refusal::ReplayApply;
                }
                tailInputValid = false;
                if (g_runtime.tick) g_runtime.tick(v.game, 0);
                else {
                    using GameTick = void(__thiscall*)(void*, int);
                    reinterpret_cast<GameTick>(kFnGameTick)(v.game, 0);
                }
                if (readU32(fieldPtr(currentGame(), kOffClock)) != g_replayClock)
                    return Refusal::ReplayClock;
                ++g_replayFrames;
            } else {
                return Refusal::ReplayOrder;
            }
            ++g_replayIndex;
        }
        g_replayDone = true;
    }
    return Refusal::Ok;
}

inline Refusal verifyReplay() {
    SceneView v;
    if (!view(v)) return Refusal::SceneLost;
    HashReport report;
    if (!hashScene(report)) return Refusal::StateUnconfirmed;
    g_status.lastHash = report.value;
    if (!report.complete) return Refusal::StateUnconfirmed;
    if (report.value != g_package.stateHash) {
        char text[192];
        std::snprintf(text, sizeof(text), "hash %016llx != %016llx (a%u b%u i%u)",
                      static_cast<unsigned long long>(report.value),
                      static_cast<unsigned long long>(g_package.stateHash),
                      report.actors, report.bubbles, report.items);
        setResult(Refusal::ReplayHash, text);
        return Refusal::ReplayHash;
    }
    return Refusal::Ok;
}


// ---------- package capture, file store and public driver ----------

struct CaptureOptions {
    uint16_t rule = 0;
    uint8_t level = 20;
    uint8_t role = 0;
    uint8_t adventure = 1;
    uint8_t infinite = 0;
    uint8_t bubbles = 0;
    uint8_t grantItems = 0;
    uint8_t unlockRegions = 0;
    uint8_t oneCross = 0;
    uint8_t breakHard = 0;
    uint8_t monsterFrozen = 0;
    uint8_t monsterNoSkills = 0;
    uint8_t bubblePositionCorrection = 0;
    uint16_t latencyMs = 0;
};

inline std::wstring clientDirectory() {
    wchar_t path[MAX_PATH * 4] = {};
    const DWORD length = GetModuleFileNameW(nullptr, path, static_cast<DWORD>(sizeof(path) / sizeof(path[0])));
    if (!length || length >= sizeof(path) / sizeof(path[0])) return {};
    std::wstring text(path, length);
    const size_t slash = text.find_last_of(L"\\/");
    if (slash == std::wstring::npos) return {};
    return text.substr(0, slash);
}

inline bool createDirectoryTree(const std::wstring& path) {
    if (path.empty()) return false;
    std::wstring current;
    for (size_t i = 0; i < path.size(); ++i) {
        const wchar_t c = path[i];
        current.push_back(c);
        if (c != L'\\' && c != L'/' && i + 1 != path.size()) continue;
        if (current.size() == 3 && current[1] == L':') continue;  // drive root
        if (!CreateDirectoryW(current.c_str(), nullptr) &&
            GetLastError() != ERROR_ALREADY_EXISTS) return false;
    }
    const DWORD attributes = GetFileAttributesW(path.c_str());
    return attributes != INVALID_FILE_ATTRIBUTES && (attributes & FILE_ATTRIBUTE_DIRECTORY);
}

inline bool setSaveRoot(const wchar_t* requested) {
    if (!requested || !*requested) return false;
    wchar_t full[MAX_PATH * 4] = {};
    const DWORD written = GetFullPathNameW(requested, static_cast<DWORD>(sizeof(full) / sizeof(full[0])), full, nullptr);
    if (!written || written >= sizeof(full) / sizeof(full[0])) return false;
    std::wstring text(full);
    if (text.find(L"..") != std::wstring::npos) return false;
    if (text.size() < 3 || text[1] != L':') return false;
    if (!createDirectoryTree(text)) return false;
    g_saveRoot = text;
    return true;
}

inline std::wstring saveRoot() {
    if (!g_saveRoot.empty()) return g_saveRoot;
    std::wstring dir = clientDirectory();
    if (dir.empty()) return {};
    std::wstring root = dir + L"\\practice-saves";
    CreateDirectoryW(root.c_str(), nullptr);
    g_saveRoot = root;
    return g_saveRoot;
}

inline std::wstring slotPath(unsigned slot, const wchar_t* extension) {
    if (slot < 1 || slot > 9 || !extension) return {};
    const std::wstring root = saveRoot();
    if (root.empty()) return {};
    wchar_t name[64] = {};
    std::swprintf(name, sizeof(name) / sizeof(name[0]), L"\\practice-slot%d.%ls", static_cast<int>(slot), extension);
    return root + name;
}

inline bool readWholeFile(const std::wstring& path, std::vector<uint8_t>& bytes) {
    bytes.clear();
    HANDLE file = CreateFileW(path.c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr,
                              OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE) return false;
    LARGE_INTEGER size{};
    if (!GetFileSizeEx(file, &size) || size.QuadPart <= 0 ||
        size.QuadPart > static_cast<LONGLONG>(kMaxFileBytes)) {
        CloseHandle(file);
        return false;
    }
    bytes.resize(static_cast<size_t>(size.QuadPart));
    DWORD read = 0;
    const BOOL ok = ReadFile(file, bytes.data(), static_cast<DWORD>(bytes.size()), &read, nullptr);
    CloseHandle(file);
    if (!ok || read != bytes.size()) { bytes.clear(); return false; }
    return true;
}

inline bool writeWholeFile(const std::wstring& path, const uint8_t* data, size_t size) {
    if (!data || !size || size > kMaxFileBytes) return false;
    static volatile LONG counter = 0;
    wchar_t temporary[MAX_PATH * 4] = {};
    std::swprintf(temporary, sizeof(temporary) / sizeof(temporary[0]), L"%ls.%lu.%lu.tmp",
                  path.c_str(), static_cast<unsigned long>(GetCurrentProcessId()),
                  static_cast<unsigned long>(InterlockedIncrement(&counter)));
    HANDLE file = CreateFileW(temporary, GENERIC_WRITE, 0, nullptr, CREATE_NEW,
                              FILE_ATTRIBUTE_NORMAL, nullptr);
    if (file == INVALID_HANDLE_VALUE) return false;
    bool ok = true;
    size_t offset = 0;
    while (offset < size) {
        DWORD written = 0;
        if (!WriteFile(file, data + offset, static_cast<DWORD>(size - offset), &written, nullptr) || !written) {
            ok = false;
            break;
        }
        offset += written;
    }
    if (ok) ok = FlushFileBuffers(file) != FALSE;
    CloseHandle(file);
    if (ok) ok = MoveFileExW(temporary, path.c_str(),
                             MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH) != FALSE;
    if (!ok) DeleteFileW(temporary);
    return ok;
}

inline Refusal makePackage(const CaptureOptions& options, uint32_t targetTick, Package& out) {
    SceneView v;
    if (!view(v)) return Refusal::NotLive;
    if (g_firstTick == 0xffffffffu) return Refusal::GenerationMissing;
    if (g_invalid) return Refusal::BadJournal;
    if (!g_initialHash) return Refusal::StateUnconfirmed;
    if (g_seed == 0 && readU32(fieldPtr(v.game, kOffRng)) == 0) return Refusal::GenerationMissing;
    out = Package{};
    out.generation = v.generation;
    out.mapId = readU32(fieldPtr(v.game, kOffMap));
    out.level = options.level;
    out.rule = options.rule;
    out.role = options.role;
    out.playerId = v.playerId;
    out.startTick = g_firstTick;
    out.savedTick = targetTick;
    out.seed = g_seed;
    // Baseline captured by beginFrame and noteSceneSeed. Without these the
    // package fails anchor validation and cannot rebuild the clock or RNG.
    out.initialHash = g_initialHash;
    out.startRng = g_startRng;
    out.startElapsed = g_startElapsed;
    out.constructClock = g_constructClock;
    out.startWallMs = g_startWallMs;
    FILETIME ft{};
    GetSystemTimeAsFileTime(&ft);
    ULARGE_INTEGER ticks{};
    ticks.LowPart = ft.dwLowDateTime;
    ticks.HighPart = ft.dwHighDateTime;
    out.savedAtUnix = static_cast<uint32_t>((ticks.QuadPart / 10000000ull) - 11644473600ull);
    out.practiceLevel = options.level;
    out.practiceRole = options.role;
    out.adventure = options.adventure;
    out.infinite = options.infinite;
    out.bubbles = options.bubbles;
    out.grantItems = options.grantItems;
    out.unlockRegions = options.unlockRegions;
    out.oneCross = options.oneCross;
    out.breakHard = options.breakHard;
    out.monsterFrozen = options.monsterFrozen;
    out.monsterNoSkills = options.monsterNoSkills;
    out.bubblePositionCorrection = options.bubblePositionCorrection;
    out.legacyCadence = g_journalLegacyCadence ? 1 : 0;
    out.legacyFlameWindow = g_journalLegacyFlameWindow ? 1 : 0;
    out.legacyPseudoTiming = g_journalLegacyPseudoTiming ? 1 : 0;
    out.legacyPracticeRules = g_journalLegacyPracticeRules ? 1 : 0;
    out.legacyDamageCadence = g_journalLegacyDamageCadence ? 1 : 0;
    out.latencyMs = options.latencyMs;
    std::memcpy(out.inputCodes, g_inputCodes, sizeof(out.inputCodes));
    std::memcpy(out.begin, fieldPtr(v.game, kOffBegin), kBeginBytes);
    out.beginHash = crc32Of(out.begin, kBeginBytes);
    out.playerHp = static_cast<uint16_t>(hpOf(v.player));
    out.playerMaxHp = static_cast<uint16_t>(maxHpOf(statsOf(v.player)));
    out.playerX = readF32(fieldPtr(v.player, 0x338));
    out.playerY = readF32(fieldPtr(v.player, 0x33c));
    HashReport hash;
    if (!hashScene(hash) || !hash.complete) return Refusal::StateUnconfirmed;
    out.stateHash = hash.value;
    {
        char saved[192];
        std::snprintf(saved, sizeof(saved),
                      "package saved tick=%u hash=%016llx actors=%u bubbles=%u items=%u x=%.4f y=%.4f hp=%u",
                      out.savedTick, static_cast<unsigned long long>(out.stateHash), hash.actors,
                      hash.bubbles, hash.items, out.playerX, out.playerY, out.playerHp);
        traceStep(saved);
    }
    truncateAt(targetTick);
    out.entries = g_entries;
    // Movement packets are derived native output. As with compact recordings,
    // regenerate them from the complete input stream instead of dispatching
    // historical output a second time on every restore.
    out.entries.erase(std::remove_if(out.entries.begin(), out.entries.end(),
        [](const Entry& entry) { return entry.kind == Kind::LocalMove; }), out.entries.end());
    return validate(out);
}

inline Refusal savePackage(unsigned slot, const Package& pkg) {
    std::vector<uint8_t> bytes;
    const Refusal code = encode(pkg, bytes);
    if (code != Refusal::Ok) return code;
    const std::wstring path = slotPath(slot, L"pqcp");
    if (path.empty()) return Refusal::Path;
    if (!writeWholeFile(path, bytes.data(), bytes.size())) return Refusal::Io;
    g_lastFile = path;
    return Refusal::Ok;
}

inline Refusal loadPackage(unsigned slot, Package& pkg) {
    const std::wstring path = slotPath(slot, L"pqcp");
    if (path.empty()) return Refusal::Path;
    std::vector<uint8_t> bytes;
    if (!readWholeFile(path, bytes)) return Refusal::Io;
    g_lastFile = path;
    return decode(bytes.data(), bytes.size(), pkg);
}

inline bool beginRestore(Package&& pkg, bool watchOnly = false) {
    if (g_phase == Phase::Rebuild || g_phase == Phase::Replay || g_phase == Phase::Verify) return false;
    if (pkg.entries.empty()) return false;
    if (validate(pkg) != Refusal::Ok || validateReplayInputs(pkg) != Refusal::Ok) {
        setResult(Refusal::BadJournal, "invalid replay input boundaries");
        return false;
    }
    g_preRestoreLegacyFlameWindow = g_currentLegacyFlameWindow;
    g_preRestoreLegacyPseudoTiming = g_currentLegacyPseudoTiming;
    g_preRestoreLegacyPracticeRules = g_currentLegacyPracticeRules;
    g_preRestoreLegacyDamageCadence = g_currentLegacyDamageCadence;
    g_package = std::move(pkg);
    // Factory-time flame creation must see the package's original policy,
    // before rebuilding has entered any recorded native frame.
    g_currentLegacyFlameWindow = initialLegacyFlameWindow(g_package);
    g_currentLegacyPseudoTiming = initialLegacyPseudoTiming(g_package);
    g_currentLegacyPracticeRules = initialLegacyPracticeRules(g_package);
    g_currentLegacyDamageCadence = initialLegacyDamageCadence(g_package);
    g_watchOnly = watchOnly;
    g_watchPaused = false;
    g_watchSpeed = 1;
    g_watchElapsed = 0;
    g_restoreGrant = g_package.grantItems != 0;
    g_phase = Phase::Rebuild;
    g_status.restoreFailed = false;
    g_status.replayActive = false;
    g_status.savedTick = g_package.savedTick;
    return true;
}

#ifdef QQT_PRACTICE_QA
inline unsigned g_qaReplayStepBudget = 0;
#endif
inline unsigned replayStepBudget() {
#ifdef QQT_PRACTICE_QA
    if (g_qaReplayStepBudget) return g_qaReplayStepBudget;
    static unsigned budget = 0;
    if (!budget) {
        wchar_t value[16] = {};
        budget = 2048;
        if (GetEnvironmentVariableW(L"QQT_CHECKPOINT_STEP_BUDGET", value, 16)) {
            const unsigned requested = static_cast<unsigned>(_wtoi(value));
            if (requested >= 1 && requested <= 2048) budget = requested;
        }
    }
    return budget;
#else
    // Player builds cannot inherit an intentionally slow screenshot/debug
    // budget from a test launcher or the user's environment.
    return 2048;
#endif
}

inline bool skipVirtualClock() {
    static int skipped = -1;
    if (skipped < 0) {
        wchar_t value[8] = {};
        skipped = GetEnvironmentVariableW(L"QQT_CHECKPOINT_NO_VCLOCK", value, 8) ? 1 : 0;
    }
    return skipped != 0;
}

inline uint64_t watchElapsed() {
    return g_watchElapsed + (g_watchPaused ? 0ull :
        static_cast<uint64_t>(realTick() - g_watchAnchorReal) * g_watchSpeed);
}
inline void watchControl(unsigned speed, bool paused) {
    if (!g_watchOnly || g_phase != Phase::Replay ||
        (speed != 1 && speed != 2 && speed != 4)) return;
    g_watchElapsed = watchElapsed();
    g_watchAnchorReal = realTick();
    g_watchSpeed = speed;
    g_watchPaused = paused;
}
inline void stopWatching() {
    if (!g_watchOnly) return;
    uninstallVirtualClock();
    g_watchOnly = false;
    g_watchPaused = false;
    g_phase = Phase::Idle;
    g_recording = false;
    g_invalid = true; // a viewer cannot become a playable checkpoint branch
    g_status.replayActive = false;
}

// Called at a real boundary where the live practice flag is already 0 (the
// player left practice for an ordinary match). Drop every transient restore
// and watch cursor, and release the virtual clock, so a Failed replay from the
// practice session can never gate or freeze the next ordinary scene. The
// journal entries and the last refusal/hash message stay in memory as
// diagnostics; save files on disk are never touched. Idempotent and cheap, so
// the ordinary-game tick can call it unconditionally. Do not call this while
// a practice rebuild is still running: F9 retry and next-level transitions
// keep inPractice() set, and this function intentionally aborts replay state.
inline void leavePracticeSession() {
    if (g_phase == Phase::Idle && !g_recording && !g_watchOnly &&
        !g_virtualClockInstalled && g_firstTick == 0xffffffffu &&
        g_pendingMoves.empty() && !g_restoringRebuild && !g_inFrame &&
        !g_journalLegacyFlameWindow && !g_currentLegacyFlameWindow &&
        !g_journalLegacyPseudoTiming && !g_currentLegacyPseudoTiming &&
        !g_journalLegacyPracticeRules && !g_currentLegacyPracticeRules &&
        !g_journalLegacyDamageCadence && !g_currentLegacyDamageCadence) return;
    uninstallVirtualClock();
    g_watchOnly = false;
    g_watchPaused = false;
    g_watchSpeed = 1;
    g_watchAnchorReal = 0;
    g_watchElapsed = 0;
    g_phase = Phase::Idle;
    g_status.replayActive = false;
    g_recording = false;
    g_inFrame = false;
    g_journalGame = nullptr;
    g_journalGeneration = 0;
    g_journalLegacyCadence = false;
    g_journalLegacyFlameWindow = false;
    g_currentLegacyFlameWindow = false;
    g_preRestoreLegacyFlameWindow = false;
    g_journalLegacyPseudoTiming = false;
    g_currentLegacyPseudoTiming = false;
    g_preRestoreLegacyPseudoTiming = false;
    g_journalLegacyPracticeRules = false;
    g_journalLegacyDamageCadence = false;
    g_currentLegacyPracticeRules = false;
    g_currentLegacyDamageCadence = false;
    g_preRestoreLegacyPracticeRules = false;
    g_preRestoreLegacyDamageCadence = false;
    g_frameTick = 0;
    g_frameAfter = 0;
    g_frameStart = 0;
    g_firstTick = 0xffffffffu;
    g_pendingInputValid = false;
    g_pendingInputTick = 0;
    g_pendingSpacePresses = 0xffffffffu;
    g_supplyInputValid = false;
    g_supplyInputMask = 0;
    g_supplySpacePresses = 0xffffffffu;
    g_frameInputMask = 0;
    g_inputCodesRecorded = false;
    g_replayIndex = 0;
    g_replayClock = 0;
    g_replayFrames = 0;
    g_replayMaxFrames = 0;
    g_replayDone = false;
    g_pendingMoves.clear();
    g_pendingMoveIndex = 0;
    g_replayMoveCalls = 0;
    g_replayMoveApplied = 0;
    g_restoreGrant = false;
    g_pendingSeed = 0;
    g_seedActive = false;
    g_restoringRebuild = false;
    g_sceneDestroyed = false;
    g_localPlayerId = 0;
    g_needInitialHash = true;
}

inline Refusal stepRestore() {
    if (g_phase == Phase::Rebuild) {
        g_replayInstallReal = realTick();
        if (g_package.startWallMs && !skipVirtualClock()) {
            // constructClock maps to the wall time captured at construction,
            // not at the first recorded frame.
            installVirtualClock(g_package.startWallMs - g_package.constructClock);
            setVirtualFixed(g_package.startWallMs);
        }
        const Refusal code = rebuildScene(g_package);
        if (code != Refusal::Ok) {
            uninstallVirtualClock();
            if (!g_sceneDestroyed) g_currentLegacyFlameWindow = g_preRestoreLegacyFlameWindow;
            if (!g_sceneDestroyed) g_currentLegacyPseudoTiming = g_preRestoreLegacyPseudoTiming;
            if (!g_sceneDestroyed) g_currentLegacyPracticeRules = g_preRestoreLegacyPracticeRules;
            if (!g_sceneDestroyed) g_currentLegacyDamageCadence = g_preRestoreLegacyDamageCadence;
            g_phase = (g_sceneDestroyed || g_watchOnly) ? Phase::Failed : Phase::Idle;
            g_status.restoreFailed = true;
            g_status.replayActive = false;
            if (g_status.lastResult != code)
                setResult(code, g_sceneDestroyed ? "rebuild failed after scene release" : "rebuild preflight refused");
            return code;
        }
        if (g_virtualClockInstalled) setVirtualScene(g_package.startWallMs - g_package.constructClock);
        traceStep(skipVirtualClock() ? "rebuild without vclock" : "rebuild with vclock");
        startReplay(g_package);
        g_watchAnchorReal = realTick();
        g_phase = Phase::Replay;
        setResult(Refusal::Ok, "rebuild ok, replaying");
        return Refusal::Ok;
    }
    if (g_phase == Phase::Replay) {
        unsigned budget = replayStepBudget();
        const uint32_t sliceStart = realTick();
        while (budget--) {
            if (g_replayDone) {
                g_phase = Phase::Verify;
                break;
            }
            if (g_watchOnly && static_cast<uint64_t>(g_replayClock - g_package.startTick) >
                                   watchElapsed()) break;
            const Refusal code = replayOneFrame();
            if (code != Refusal::Ok) {
                uninstallVirtualClock();
                g_phase = Phase::Failed;
                g_status.restoreFailed = true;
                g_status.replayActive = false;
                if (g_status.lastResult != code) setResult(code, "replay failed");
                return code;
            }
            // Restore spends its slice simulating, not presenting every 64
            // historical frames. Give restore up to 16 ms of native work
            // before returning to the loading UI/message pump. Recorded
            // substeps and the paced spectator replay are unchanged.
            if (!g_watchOnly && realTick() - sliceStart >= 16) break;
        }
        if (g_phase == Phase::Replay) {
            g_status.replayActive = true;
            return Refusal::Ok;
        }
    }
    if (g_phase == Phase::Verify) {
        const Refusal code = verifyReplay();
        g_status.replayActive = false;
        if (code != Refusal::Ok) {
            uninstallVirtualClock();
            g_phase = Phase::Failed;
            g_status.restoreFailed = true;
            if (g_status.lastResult != code) setResult(code, "replay hash mismatch");
            return code;
        }
        if (g_watchOnly) {
            // Keep the verified native scene frozen for viewing. Do not
            // resume live input, AI, damage or a writable practice journal.
            g_phase = Phase::PlaybackHold;
            g_recording = false;
            g_status.restoreFailed = false;
            setResult(Refusal::Ok, "native data replay complete; state verified");
            return Refusal::Ok;
        }
        uninstallVirtualClock();
        g_replayWallMs = realTick() - g_replayInstallReal;
        g_phase = Phase::Idle;
        g_status.restoreFailed = false;
        continueJournal(g_package);
        if (g_runtime.afterReplay) g_runtime.afterReplay(g_replayWallMs);
        char restored[128];
        std::snprintf(restored, sizeof(restored), "restore verified in %u ms; control returned", g_replayWallMs);
        setResult(Refusal::Ok, restored);
        return Refusal::Ok;
    }
    if (g_phase == Phase::Failed) return g_status.lastResult;
    return Refusal::Ok;
}

inline Phase phase() { return g_phase; }
inline const Package& package() { return g_package; }
inline const std::wstring& lastFile() { return g_lastFile; }

}  // namespace qqt_practice_checkpoint_native
