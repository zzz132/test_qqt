#pragma once
#ifndef QQT_POSITION_WRITER_WITNESS
#define QQT_POSITION_WRITER_WITNESS 0
#endif
#include <windows.h>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include "../qqt-features-adapted/practice_latency_install.h"
#if QQT_POSITION_WRITER_WITNESS
#include "../qqt-features-adapted/native_position_observer.h"
#endif

// Adventure auxiliary's own FA5 hit must never re-seat the player. HP and the
// cancel/hurt-state paths stay native; the host and all other actors retain
// the native position setter. This adds no position claim or wire message.
//
// Schema 0x10F7 is NotifyPropTrigger (internal/protocol/game/game_event.go;
// ParsePropTriggerEvent in prepared_prop.go). It is the generic scene prop or
// trap trigger sync, not a bubble-only message: body = PropGUID u32, GameTime
// u32, UserID u16, PosX u32, PosY u32, Dir u8, count u8 at +0x13 and up to ten
// 11-byte affected rows at +0x14 (PlayerID u16, PosX u32, PosY u32, Dir u8).
// The native handler writes each row's authoritative PosX/PosY into the target
// actor, which re-seats this auxiliary mid-move. Its only coordinate write is
// the 0x601D59 CALL 0x5AD322 inside the per-row loop; the pending flag 0x601D40
// and the Dir/state tail 0x3B4 stay native. One additional call redirection
// makes that setter fall through for this auxiliary's own actor only, in the
// same install transaction as the FA5 site. No trigger side effect is removed.
#define QQT_ADVENTURE_PEER_HIT_10F7 1
namespace QqtAdventurePeerHitPosition {
constexpr std::uintptr_t ImageBase = 0x400000;
constexpr std::uintptr_t Fa5PlaceCall = 0x606eb9, NativePlace = 0x5ad322;
// Prop-trigger handler 0x601C7B, its coordinate call 0x601D59, the existing
// v7 trigger cave 0x6235A0 and the per-trigger setup 0x623580 (all pinned).
constexpr std::uintptr_t PropTriggerEntry = 0x601c7b, PropTriggerPlaceCall = 0x601d59;
constexpr std::uintptr_t PropTriggerCave = 0x6235a0, PropTriggerSetup = 0x623580;
constexpr std::uintptr_t Fa5Cave = 0x622770, Fa5Gate = 0x606e6a;
constexpr std::uintptr_t Fa5CaveWorldLoad = 0x62278f, Fa5WorldLea = 0x606e2b;
constexpr unsigned ActorX = 0x338, ActorY = 0x33c, ActorPrevX = 0x3a8, ActorPrevY = 0x3ac;
constexpr unsigned ActorId = 0x328, ActorScene = 0x3fc, ActorState = 0x36c, StateOwner = 0x0c;
constexpr unsigned ActorStats = 0x400, ActorPending = 0x478;
constexpr unsigned ActorStateB7 = 0x3b7, ActorStateB8 = 0x3b8;
constexpr unsigned GameClock = 0x4b48;
constexpr unsigned WorldInline = 0x1310, SceneGame = 0x37f8;
constexpr unsigned LocalPlayer = 0x3824, HostPlayer = 0x3830, RulePointer = 0x4ea4;
using ScopeQuery = bool (*)(void* game);
inline ScopeQuery scopeQuery = nullptr;
inline bool installed = false;

template<class T> inline T Read(const void* object, unsigned offset) {
    T value{};
    std::memcpy(&value, static_cast<const unsigned char*>(object) + offset, sizeof(value));
    return value;
}
inline bool Readable(const void* p, std::size_t size) {
    if (!p || !size) return false;
    const auto first = reinterpret_cast<std::uintptr_t>(p), end = first + size;
    if (end < first) return false;
    for (auto at = first; at < end;) {
        MEMORY_BASIC_INFORMATION info{};
        if (!VirtualQuery(reinterpret_cast<void*>(at), &info, sizeof(info)) ||
            info.State != MEM_COMMIT || (info.Protect & (PAGE_NOACCESS | PAGE_GUARD))) return false;
        const auto next = reinterpret_cast<std::uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (next <= at) return false;
        at = next;
    }
    return true;
}
inline void* WorldAddress(void* game) { return static_cast<unsigned char*>(game) + WorldInline; }
inline bool KeepWith(void* actor, void* body) {
    if (!Readable(actor, ActorScene + 4) || !Readable(body, 2)) return false;
    const auto id = Read<std::uint16_t>(actor, ActorId);
    // 0x328 is the session-wide player identity read by the native lookup
    // 0x5A287F and the FA5 handler 0x606E85, not a room seat. Existing player
    // policy (BasicIdentity, activity_pickups, petrification) is 1..19999;
    // 20000+ is the monster/NPC identity domain. Live 300/264 must be kept.
    if (id == 0 || id >= 20000 || Read<std::uint16_t>(body, 0) != id) return false;
    void* scene = Read<void*>(actor, ActorScene);
    if (!Readable(scene, SceneGame + 4)) return false;
    void* game = Read<void*>(scene, SceneGame);
    if (!Readable(game, RulePointer + 4) || scene != WorldAddress(game) ||
        !scopeQuery || !scopeQuery(game)) return false;
    void* rule = Read<void*>(game, RulePointer);
    if (!Readable(rule, 12) || Read<unsigned>(rule, 8) != 12) return false;
    void* local = Read<void*>(scene, LocalPlayer);
    void* host = Read<void*>(scene, HostPlayer);
    // Latest user scope: the host never takes this branch, including its view
    // of remote players. Only this auxiliary's own actor ignores FA5 pixels.
    if (local != actor || !host || host == local) return false;
    void* state = Read<void*>(actor, ActorState);
    return Readable(state, StateOwner + 4) && Read<void*>(state, StateOwner) == actor;
}
extern "C" {
// Read-only observation at the real FA5 call boundary: total entries and how
// many returned Keep. Root resolves these named scalars; no file, UI, network,
// account or packet output is added, and the x86 call contract is unchanged.
__attribute__((used)) inline volatile unsigned qqt_aphp_keep_calls = 0;
__attribute__((used)) inline volatile unsigned qqt_aphp_keep_accepted = 0;
}
extern "C" __attribute__((used, noinline)) inline int __cdecl qqt_aphp_keep_hit(void* actor, void* body) {
    ++qqt_aphp_keep_calls;
    const bool keep = KeepWith(actor, body);
    if (keep) ++qqt_aphp_keep_accepted;
    return keep ? 1 : 0;
}
extern "C" {
// Separate source counters for the 0x10F7 prop-trigger coordinate call. They
// are not the FA5 keep counters above; Root resolves all four named scalars.
__attribute__((used)) inline volatile unsigned qqt_aphp_10f7_calls = 0;
__attribute__((used)) inline volatile unsigned qqt_aphp_10f7_accepted = 0;
}
// ECX is the thiscall target (the handler loads it from EBX at 0x601D54) and
// ESI points at row+2, so ESI-2 is this row's rowID word. The scope predicate
// is the already reviewed KeepWith: 1..19999 player identity, rowID match,
// scene==game+0x1310, online adventure rule 12, this auxiliary only, own state.
extern "C" __attribute__((used, noinline)) inline int __cdecl qqt_aphp_10f7_hit(void* actor, void* row) {
    ++qqt_aphp_10f7_calls;
    const bool keep = KeepWith(actor, row);
    if (keep) ++qqt_aphp_10f7_accepted;
    return keep ? 1 : 0;
}

#if QQT_POSITION_WRITER_WITNESS
// ---- bounded position-writer witness ---------------------------------------
// The practice setter detour hands every real 5AD322 call here before its own
// freeze gate. Only this auxiliary's active player actor in the current online
// adventure scene is recorded; host, remote, NPC, competitive and practice
// calls are counted and skipped. The ring is fixed-size and published with an
// even/odd version so an external reader can double-read it. No account id,
// packet body, file, UI, network, allocation or blocking path is added.
namespace QqtPositionWitness {
constexpr unsigned Capacity = 512;
enum Flag : std::uint32_t { StatsRead = 1 };
struct Record {
    std::uint32_t sequence = 0, clock = 0, caller = 0, actorId = 0;
    float x = 0.0f, y = 0.0f, requestX = 0.0f, requestY = 0.0f;
    float previousX = 0.0f, previousY = 0.0f;
    std::uint32_t hp = 0xffffffffU; // audited stats+E0 XOR 1234; flag says valid
    std::uint32_t pending = 0;     // actor+478 raw value before this write
    std::uint8_t stateB7 = 0, stateB8 = 0;
    std::uint16_t reserved = 0;
    std::uint32_t flags = 0;
};
static_assert(sizeof(Record) == 56, "position witness record ABI");
static_assert(offsetof(Record, sequence) == 0, "position witness record ABI");
static_assert(offsetof(Record, clock) == 4, "position witness record ABI");
static_assert(offsetof(Record, caller) == 8, "position witness record ABI");
static_assert(offsetof(Record, actorId) == 12, "position witness record ABI");
static_assert(offsetof(Record, x) == 16, "position witness record ABI");
static_assert(offsetof(Record, y) == 20, "position witness record ABI");
static_assert(offsetof(Record, requestX) == 24, "position witness record ABI");
static_assert(offsetof(Record, requestY) == 28, "position witness record ABI");
static_assert(offsetof(Record, previousX) == 32, "position witness record ABI");
static_assert(offsetof(Record, previousY) == 36, "position witness record ABI");
static_assert(offsetof(Record, hp) == 40, "position witness record ABI");
static_assert(offsetof(Record, pending) == 44, "position witness record ABI");
static_assert(offsetof(Record, stateB7) == 48, "position witness record ABI");
static_assert(offsetof(Record, stateB8) == 49, "position witness record ABI");
static_assert(offsetof(Record, reserved) == 50, "position witness record ABI");
static_assert(offsetof(Record, flags) == 52, "position witness record ABI");
struct Data {
    char magic[8] = {'Q','Q','T','P','W','I','T','1'};
    std::uint32_t schema = 1, recordBytes = sizeof(Record), capacity = Capacity;
    volatile LONG version = 0;
    std::uint32_t lastSequence = 0, overwritten = 0;
    volatile LONG publish = 0;
    Record records[Capacity]{};
};
static_assert(offsetof(Data, version) == 20, "position witness data ABI");
static_assert(offsetof(Data, lastSequence) == 24, "position witness data ABI");
static_assert(offsetof(Data, overwritten) == 28, "position witness data ABI");
static_assert(offsetof(Data, publish) == 32, "position witness data ABI");
static_assert(offsetof(Data, records) == 36, "position witness data ABI");
static_assert(sizeof(Data) == 36 + sizeof(Record) * Capacity, "position witness data ABI");
} // namespace QqtPositionWitness
extern "C" {
// Root resolves these named scalars and QQT_PositionWitnessV1 from the pyd.
// No file, UI or network receiver is involved.
__attribute__((used)) inline QqtPositionWitness::Data QQT_PositionWitnessV1{};
__attribute__((used)) inline volatile LONG qqt_aphp_position_calls = 0;
__attribute__((used)) inline volatile LONG qqt_aphp_position_records = 0;
__attribute__((used)) inline volatile LONG qqt_aphp_position_lost = 0;
}
inline void PublishPosition(QqtPositionWitness::Record row) {
    auto& data = QQT_PositionWitnessV1;
    if (InterlockedCompareExchange(&data.publish, 1, 0) != 0) {
        InterlockedIncrement(&qqt_aphp_position_lost);
        return;
    }
    InterlockedIncrement(&data.version); // odd: writer owns the slot
    const std::uint32_t sequence = data.lastSequence + 1;
    if (data.lastSequence >= QqtPositionWitness::Capacity &&
        data.overwritten != 0xffffffffU) ++data.overwritten;
    row.sequence = sequence ? sequence : 1;
    data.records[(row.sequence - 1) % QqtPositionWitness::Capacity] = row;
    data.lastSequence = row.sequence;
    InterlockedIncrement(&data.version); // even: complete record is readable
    InterlockedExchange(&data.publish, 0);
    InterlockedIncrement(&qqt_aphp_position_records);
}
inline void Observe(void* actor, float x, float y, std::uintptr_t caller) {
    InterlockedIncrement(&qqt_aphp_position_calls);
    if (!installed || !scopeQuery || !actor) return;
    // applyPosition only runs from the native setter's own call bridge, so the
    // actor is the engine's live target. Keep the rejection path to fixed
    // offsets: no roster walk, allocation or expensive global scan.
    const auto id = Read<std::uint16_t>(actor, ActorId);
    if (id == 0 || id >= 20000) return;
    void* scene = Read<void*>(actor, ActorScene);
    if (!scene) return;
    void* game = Read<void*>(scene, SceneGame);
    if (!game || !scopeQuery(game)) return;
    if (scene != WorldAddress(game)) return; // same game must expose its own inline world
    void* local = Read<void*>(scene, LocalPlayer);
    if (local != actor) return; // host's view of a remote or any NPC/remote actor
    void* host = Read<void*>(scene, HostPlayer);
    if (!host || host == local) return; // only this auxiliary, never the host
    // Only this actor's own record pays for span validation. Host/remote/NPC
    // calls above stay at fixed-offset reads; no roster walk or allocation.
    if (!Readable(scene, HostPlayer + 4) || !Readable(game, RulePointer + 4) ||
        !Readable(actor, ActorPending + 4)) return;
    void* rule = Read<void*>(game, RulePointer);
    if (!Readable(rule, 12) || Read<unsigned>(rule, 8) != 12) return; // adventure only
    void* state = Read<void*>(actor, ActorState);
    if (!Readable(state, StateOwner + 4) || Read<void*>(state, StateOwner) != actor) return;
    // Selected local auxiliary actor. The native setter still receives the
    // original actor, x and y unchanged.
    void* stats = Read<void*>(actor, ActorStats); // actor+400 is the stats object
    const bool statsRead = Readable(stats, 0x300); // never the FA5 packet body
    QqtPositionWitness::Record row{};
    row.clock = Read<std::uint32_t>(game, GameClock);
    row.caller = static_cast<std::uint32_t>(caller);
    row.actorId = id;
    row.x = Read<float>(actor, ActorX);
    row.y = Read<float>(actor, ActorY);
    row.requestX = x;
    row.requestY = y;
    row.previousX = Read<float>(actor, ActorPrevX);
    row.previousY = Read<float>(actor, ActorPrevY);
    row.pending = Read<std::uint32_t>(actor, ActorPending);
    row.stateB7 = Read<std::uint8_t>(actor, ActorStateB7);
    row.stateB8 = Read<std::uint8_t>(actor, ActorStateB8);
    if (statsRead) {
        row.hp = Read<std::uint32_t>(stats, 0xe0) ^ 0x1234U;
        row.flags |= QqtPositionWitness::StatsRead;
    }
    PublishPosition(row);
}
#endif // QQT_POSITION_WRITER_WITNESS
using PlaceFn = void (__thiscall*)(void*, float, float);
extern "C" {
// The shipping default is the audited native setter. Owned instruction tests
// redirect this private slot into their copied image; no product UI/API writes it.
__attribute__((used)) inline PlaceFn qqt_aphp_native_place = reinterpret_cast<PlaceFn>(NativePlace);
}
extern "C" __attribute__((naked, used)) inline void qqt_aphp_place_hook() {
    __asm__ volatile(
        "pushfl\n\t"
        "pushal\n\t"
        "pushl %ebx\n\t" // second arg: actual FA5 body
        "pushl %esi\n\t" // first arg: actual target actor
        "call _qqt_aphp_keep_hit\n\t"
        "addl $8, %esp\n\t"
        "testl %eax, %eax\n\t"
        "jz 1f\n\t"
        "popal\n\t"
        "popfl\n\t"
        "ret $8\n\t"
        "1:\n\t"
        "popal\n\t"
        "popfl\n\t"
        "jmp *_qqt_aphp_native_place\n\t");
}
inline void* Thunk() { return reinterpret_cast<void*>(&qqt_aphp_place_hook); }
extern "C" __attribute__((naked, used)) inline void qqt_aphp_10f7_place_hook() {
    // The copied handler pushes y then x and loads this=actor (EBX) into ECX;
    // 0x5AD322 is a thiscall that returns with RET 8. KeepWith must see ESI
    // unchanged, so only EAX is used to form the rowID pointer and POPAL
    // restores every register afterwards. The keep path performs the exact
    // callee cleanup and returns to 0x601D5E without touching current or
    // previous coordinates. The native path tail-jumps the audited setter.
    __asm__ volatile(
        "pushfl\n\t"
        "pushal\n\t"
        "leal -2(%esi), %eax\n\t"
        "pushl %eax\n\t" // second arg: this row's rowID word
        "pushl %ecx\n\t" // first arg: thiscall target actor
        "call _qqt_aphp_10f7_hit\n\t"
        "addl $8, %esp\n\t"
        "testl %eax, %eax\n\t"
        "jz 1f\n\t"
        "popal\n\t"
        "popfl\n\t"
        "ret $8\n\t"
        "1:\n\t"
        "popal\n\t"
        "popfl\n\t"
        "jmp *_qqt_aphp_native_place\n\t");
}
inline void* TenF7Thunk() { return reinterpret_cast<void*>(&qqt_aphp_10f7_place_hook); }

// ---- same-version byte contracts -------------------------------------------
inline bool Bytes(const qqt_practice_latency::Image& image, std::uintptr_t va,
                  const unsigned char* expected, std::size_t size) {
    const auto* code = image.at(va, size);
    return code && !std::memcmp(code, expected, size);
}
// 0x606E9B..0x606EBD: message y then x converted to floats and pushed, target
// actor in ECX, call 0x5AD322. Proves the argument order the thunk inherits.
inline bool Fa5Site(const qqt_practice_latency::Image& image) {
    constexpr unsigned char site[] = {
        0x0f,0xbf,0x43,0x08,0x89,0x45,0x08,0x51,0xdb,0x45,0x08,
        0x0f,0xbf,0x43,0x06,0xd9,0x1c,0x24,0x89,0x45,0x08,0x51,
        0xdb,0x45,0x08,0x8b,0xce,0xd9,0x1c,0x24,0xe8};
    return Bytes(image, 0x606e9b, site, sizeof(site)) &&
        image.branch(Fa5PlaceCall, NativePlace, 0xe8);
}
// 0x5AD322 saves prev x/y then writes current x/y from the two float arguments.
inline bool PlaceBody(const qqt_practice_latency::Image& image) {
    constexpr unsigned char head[] = {
        0x55,0x8b,0xec,0x51,0x51,0x53,0x56,0x8b,0xf1,0x33,0xdb,0x3b,0xf3,0x57,
        0x8b,0x86,0x38,0x03,0x00,0x00,0x8b,0x8e,0xfc,0x03,0x00,0x00,
        0x89,0x86,0xa8,0x03,0x00,0x00,
        0x8b,0x86,0x3c,0x03,0x00,0x00,
        0x89,0x86,0xac,0x03,0x00,0x00,
        0x8b,0x45,0x08,0x89,0x86,0x38,0x03,0x00,0x00,
        0x8b,0x45,0x0c,0x89,0x86,0x3c,0x03,0x00,0x00};
    return Bytes(image, NativePlace, head, sizeof(head));
}
// 0x601C7B..0x601D86: the complete 0x10F7 prop-trigger handler, including the
// single coordinate CALL 0x601D59 (E8 C4 B5 FA FF), the pending write at
// 0x601D40, the jmp 0x6235A0 cave entry at 0x601D33 and the Dir/0x3B4 tail.
// The v7 trigger cave 0x6235A0 and setup 0x623580 are verified from their own
// bytes so the duplicate gate and the first-trigger path cannot drift unnoticed.
inline bool PropTriggerSite(const qqt_practice_latency::Image& image) {
    constexpr unsigned char handler[] = {
        0x55,0x8b,0xec,0x51,0x51,0x53,0x8b,0x59,0x04,0x56,0x57,0x85,0xdb,0x0f,0x84,0xf2,
        0x00,0x00,0x00,0x81,0x7d,0x08,0xf7,0x10,0x00,0x00,0x0f,0x85,0xe5,0x00,0x00,0x00,
        0x8b,0x7d,0x0c,0x85,0xff,0x0f,0x84,0xda,0x00,0x00,0x00,0xff,0x37,0x81,0xc3,0x10,
        0x13,0x00,0x00,0x89,0x5d,0xfc,0x8d,0xb3,0x20,0x3b,0x00,0x00,0x8b,0xce,0xe8,0x47,
        0xa2,0xfd,0xff,0x85,0xc0,0x89,0x45,0x08,0x75,0x2f,0xff,0xb7,0x82,0x00,0x00,0x00,
        0x66,0x8b,0x47,0x08,0x8b,0xce,0x50,0xe8,0x1d,0x9e,0xfd,0xff,0x85,0xc0,0x89,0x45,
        0x08,0x75,0x16,0x68,0xac,0x6e,0x7f,0x00,0x68,0x74,0x30,0x7f,0x00,0xe8,0xa3,0x06,
        0x02,0x00,0x59,0x59,0xe9,0x8c,0x00,0x00,0x00,0x8b,0x4d,0x08,0xe8,0x84,0x18,0x02,
        0x00,0x83,0x65,0x0c,0x00,0x80,0x7f,0x13,0x00,0x7e,0x70,0x8d,0x77,0x16,0xeb,0x03,
        0x8b,0x5d,0xfc,0x66,0x8b,0x46,0xfe,0x8b,0xcb,0x50,0x89,0x45,0xf8,0xe8,0x62,0x0b,
        0xfa,0xff,0x85,0xc0,0x75,0x0c,0x0f,0xbf,0x45,0xf8,0x50,0x8b,0xcb,0xe8,0x0b,0x54,
        0xfc,0xff,0x8b,0xd8,0x85,0xdb,0x74,0x34,0xe9,0x68,0x18,0x02,0x00,0x90,0x90,0x90,
        0x90,0x90,0x90,0x90,0x90,0xc7,0x83,0x78,0x04,0x00,0x00,0x01,0x00,0x00,0x00,0x51,
        0xdb,0x46,0x04,0xd9,0x1c,0x24,0xdb,0x06,0x51,0x8b,0xcb,0xd9,0x1c,0x24,0xe8,0xc4,
        0xb5,0xfa,0xff,0x8a,0x46,0x08,0x88,0x83,0xb4,0x03,0x00,0x00,0x0f,0xbe,0x47,0x13,
        0xff,0x45,0x0c,0x83,0xc6,0x0b,0x39,0x45,0x0c,0x7c,0x95,0x8b,0x45,0x08,0xc6,0x80,
        0x8a,0x00,0x00,0x00,0x01,0x5f,0x5e,0x5b,0xc9,0xc2,0x08,0x00};
    constexpr unsigned char setup[] = {
        0x8b,0x83,0x24,0x38,0x00,0x00,0x3b,0x83,0x30,0x38,0x00,0x00,0x74,0x09,0x80,0xb9,
        0x8a,0x00,0x00,0x00,0x01,0x74,0x05,0xe8,0x2d,0x63,0xfd,0xff,0xc3};
    constexpr unsigned char cave[] = {
        0x60,0x8b,0x4d,0x08,0x80,0xb9,0x8a,0x00,0x00,0x00,0x01,0x75,0x33,0x8b,0x55,0xfc,
        0x85,0xd2,0x74,0x2c,0x8b,0x82,0x24,0x38,0x00,0x00,0x85,0xc0,0x74,0x22,0x3b,0x82,
        0x30,0x38,0x00,0x00,0x74,0x1a,0x39,0xd8,0x75,0x16,0x8b,0x8a,0x94,0x3b,0x00,0x00,
        0x85,0xc9,0x74,0x0c,0x83,0x79,0x08,0x0c,0x75,0x06,0x61,0xe9,0x87,0xe7,0xfd,0xff,
        0x61,0x0f,0xbf,0x46,0xfe,0x8b,0x4d,0x08,0x50,0xe8,0x6b,0xcf,0xfc,0xff,0xe9,0x4d,
        0xe7,0xfd,0xff};
    return Bytes(image, PropTriggerEntry, handler, sizeof(handler)) &&
        Bytes(image, PropTriggerSetup, setup, sizeof(setup)) &&
        Bytes(image, PropTriggerCave, cave, sizeof(cave)) &&
        image.branch(PropTriggerPlaceCall, NativePlace, 0xe8);
}
// The native handler derives world with LEA/ADD (game+1310 is an inline object
// whose +3824/+3830 fields 0x534B70 reads directly). The shipped v7 cave instead
// loads a dword from game+1310 and treats it as the world pointer. 0x62278F is
// the only dword load of [reg+0x1310] in the whole image; the same handler uses
// lea at 0x606E2B.
inline bool WorldIsInline(const qqt_practice_latency::Image& image) {
    constexpr unsigned char leaEdi[] = {0x8d,0xb8,0x10,0x13,0x00,0x00};   // 0x602025
    constexpr unsigned char addEax[] = {0x05,0x10,0x13,0x00,0x00};        // 0x60216d
    constexpr unsigned char addEcx[] = {0x8b,0x48,0x04,0x66,0x8b,0x86,0x28,0x03,
                                        0x00,0x00,0x03,0xcf,0x50}; // 0x606e85
    constexpr unsigned char worldField[] = {0x8b,0x90,0x24,0x38,0x00,0x00}; // 0x534b82
    constexpr unsigned char worldLea[] = {0x8d,0x88,0x10,0x13,0x00,0x00};   // 0x606e2b
    return Bytes(image, 0x602025, leaEdi, sizeof(leaEdi)) &&
        Bytes(image, 0x60216d, addEax, sizeof(addEax)) &&
        Bytes(image, 0x606e85, addEcx, sizeof(addEcx)) &&
        Bytes(image, 0x534b82, worldField, sizeof(worldField)) &&
        Bytes(image, Fa5WorldLea, worldLea, sizeof(worldLea));
}
enum class CaveWorldAddressing { InlineLea, PointerLoadBug, Unknown };
inline CaveWorldAddressing CaveGate(const qqt_practice_latency::Image& image) {
    constexpr unsigned char bug[] = {0x8b,0x90,0x10,0x13,0x00,0x00};   // mov edx,[eax+0x1310]
    constexpr unsigned char fixed[] = {0x8d,0x90,0x10,0x13,0x00,0x00}; // lea edx,[eax+0x1310]
    if (Bytes(image, Fa5CaveWorldLoad, fixed, sizeof(fixed))) return CaveWorldAddressing::InlineLea;
    if (Bytes(image, Fa5CaveWorldLoad, bug, sizeof(bug))) return CaveWorldAddressing::PointerLoadBug;
    return CaveWorldAddressing::Unknown;
}
// v7 replaced the retail 15-byte block at 0x606E6A with jmp 0x622770 + 10 NOPs.
// Its continuation at 0x606E79 (push 0; mov ecx,esi; call 0x5ADF5A) is intact,
// so restoring those 15 bytes yields the original block again and the buggy cave
// is no longer entered. The thunk then owns the only position decision.
inline bool Fa5GatePatched(const qqt_practice_latency::Image& image) {
    constexpr unsigned char patched[] = {
        0xe9,0x01,0xb9,0x01,0x00, 0x90,0x90,0x90,0x90,0x90,0x90,0x90,0x90,0x90,0x90};
    return Bytes(image, Fa5Gate, patched, sizeof(patched)) && image.branch(Fa5Gate, Fa5Cave, 0xe9);
}
inline bool RestoreFa5Gate(const qqt_practice_latency::Image& image,
                           qqt_practice_latency::Transaction& transaction) {
    constexpr unsigned char patched[] = {
        0xe9,0x01,0xb9,0x01,0x00, 0x90,0x90,0x90,0x90,0x90,0x90,0x90,0x90,0x90,0x90};
    constexpr unsigned char native[] = {
        0x80,0x7b,0x0a,0x00,0x75, 0x12,0x83,0xbe,0x04,0x04, 0x00,0x00,0x00,0x74,0x09};
    if (!Bytes(image, Fa5Gate, patched, sizeof(patched))) return false;
    // Transaction stores at most five bytes per change; three aligned writes keep
    // the 15-byte gate restore inside the reviewed patch primitive.
    for (unsigned offset = 0; offset < sizeof(patched); offset += 5)
        if (!transaction.bytes(Fa5Gate + offset, patched + offset, native + offset, 5)) return false;
    return true;
}
inline bool Plan(const qqt_practice_latency::Image& image,
                 qqt_practice_latency::Transaction& transaction) {
    // Both CALL sites enter the same transaction: a signature mismatch or a
    // failed write leaves neither the FA5 site nor the 0x10F7 site patched.
    return Fa5Site(image) && PlaceBody(image) && WorldIsInline(image) &&
        PropTriggerSite(image) &&
        transaction.branch(Fa5PlaceCall, NativePlace, reinterpret_cast<std::uintptr_t>(Thunk())) &&
        transaction.branch(PropTriggerPlaceCall, NativePlace, reinterpret_cast<std::uintptr_t>(TenF7Thunk()));
}
// Restore all 15 original gate bytes and the position CALL in one transaction.
// The wrong v7 cave is retired, without skipping cancel, HUD or hurt-state work.
inline bool Install(ScopeQuery query) {
    if (!query) return false;
    scopeQuery = query;
    if (installed) {
#if QQT_POSITION_WRITER_WITNESS
        QqtNativePositionObserver::positionObserver = &Observe;
#endif
        return true;
    }
    auto* base = reinterpret_cast<unsigned char*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<std::uintptr_t>(base) != ImageBase) return false;
    const auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    const auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE ||
        nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    qqt_practice_latency::Transaction transaction(image);
    installed = Plan(image, transaction) && RestoreFa5Gate(image, transaction) && transaction.commit();
#if QQT_POSITION_WRITER_WITNESS
    if (installed) QqtNativePositionObserver::positionObserver = &Observe;
#endif
    return installed;
}
} // namespace QqtAdventurePeerHitPosition
