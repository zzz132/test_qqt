#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include "../qqt-features-adapted/practice_latency_install.h"

// Two-second spawn protection for multiplayer adventure and competitive NPCs.
//
// Evidence for this candidate comes only from the reviewed x86 image:
//   * 0x5FD04A builds the map spawn record, 0x5FD051 calls the only CNPCActor
//     creation site 0x5CB43C (its only caller). The actor comes back in EAX;
//     the world pointer is the first stack argument and the scene clock is
//     world+0x3838 (game+0x4B48, the same millisecond clock the damage code
//     and the flame windows read).
//   * 0x6020F9..0x60211F is the adventure 10F4 (damage) handler: it loads the
//     packet's remaining-HP word and calls NPC vtable+0x58 with it, which is
//     slot 0x7A1FAC -> 0x87C8FD. Every bubble/special-flame/trap/contact/
//     script hit reaches this absolute-HP write on the client that applies the
//     hit. Authoritative producer gates also refuse protected victims before
//     packets and damage-contribution entries are produced.
//   * CNPCActor is 0x7A1F54; +0x3FC is the world, +0x400 the stat object,
//     +0x328 the uint16 NPC id. The pinned 0x5AA8E8 HP getter goes through the
//     active provider; a raw stat+0xE0 XOR is not a valid live HP decoder.
//     Players, pets and buildings are different
//     classes and are never in this table.
//
// The gate only blocks a DECREASE during the window, so the initial maximum-HP
// sync, respawn heal and any positive recovery still reach the original code.
// The original body Protect setter supplies the visible aura. AI, hate, skill
// timers and positions are unchanged; no synthetic damage packet is sent.
namespace QqtNpcSpawnImmunity {
using Byte = unsigned char;
constexpr std::uint32_t ImmunityMs = 2000;
constexpr std::uintptr_t NpcVtable = 0x7a1f54;       // adventure CNPCActor
// Competitive boss spawns instantiate the base actor class directly: the
// 0x1389 handler calls 0x5CB3B3, which runs the 0x5AFC8B ctor and leaves
// vtable 0x7A1D2C (0x88C bytes). Both classes keep world at +0x3FC, the stat
// pointer at +0x400 and the uint16 actor id at +0x328.
constexpr std::uintptr_t BossVtable = 0x7a1d2c;
constexpr std::uintptr_t BossCreateCallVa = 0x5fcc13; // call 0x5cb3b3
constexpr std::uintptr_t BossCreateOriginal = 0x5cb3b3;
constexpr std::uintptr_t BossCreateCtor = 0x5afc8b;
constexpr std::uint16_t FirstNonPlayerId = 20000;     // players are 1..8
constexpr std::uintptr_t HpSetSlot = 0x7a1fac;      // vtable+0x58
constexpr std::uintptr_t HpSetOriginal = 0x87c8fd;  // pinned slot value
constexpr std::uintptr_t CreateCallVa = 0x5fd051;   // call 0x5cb43c
constexpr std::uintptr_t CreateOriginal = 0x5cb43c;
constexpr std::uintptr_t GameGlobal = 0x80724c;
constexpr std::uintptr_t SceneTickOffset = 0x4b48;
constexpr std::uintptr_t WorldOffset = 0x1310;
constexpr std::uintptr_t WorldTickOffset = SceneTickOffset - WorldOffset; // 0x3838
constexpr std::uintptr_t ActorWorld = 0x3fc;
constexpr std::uintptr_t ActorStats = 0x400;
constexpr std::uintptr_t ActorNpcId = 0x328;
constexpr std::uintptr_t StatsHp = 0xe0;
// Provider-backed __thiscall(stats, int) HP accessors. SUB, SET and a negative
// ADD can lower HP; all three are gated below, including their direct calls.
constexpr std::uintptr_t HpSubVa = 0x5aa989;        // push ebp; ... mov eax,[ecx+0xe0]
constexpr std::uintptr_t HpSubNext = 0x5aa993;      // push esi
constexpr std::uintptr_t HpSetVa = 0x5aa910;        // movsx eax,[esp+4]; add ecx,0xe0
constexpr std::uintptr_t HpSetNext = 0x5aa91b;      // xor eax,0x1234
constexpr std::uintptr_t HpAddVa = 0x5aa92d;        // add eax,[ebp+8]: negative = loss
constexpr std::uintptr_t HpAddNext = 0x5aa937;
constexpr std::uintptr_t HpGetVa = 0x5aa8e8;        // provider-backed getter
// Non-bubble authoritative producers: script/skill damage. 0x5B57DB is cdecl
// (actor, damage) with a plain ret (caller cleans); 0x5FA926 is its direct
// caller. Trap 0x60C9D8 / contact 0x615FE0 are GET_HP call sites inside larger
// functions whose entry ABI is still unproven, so they are NOT hooked here.
// Trap damage: 0x60C63A is the real function (SEH prologue), __thiscall with
// the single stack argument = victim actor and ret 4 (0x60CA75). It processes
// exactly one victim, so an entry skip is a true per-victim "no hit".
// Contact scanner: real entry 0x615E6D (ECX=processor, one zero-value master
// switch argument), victim ESI loaded at 0x615ED7, next-victim target 0x61605F,
// attacker advance 0x616053, cleanup 0x616072. The scanner must keep running;
// only this victim is skipped. The scanned membership test 0x40A66E is a
// bool __thiscall(world, uint16 id) ret 4 thunk to 0x534AD0; forcing its true
// result makes the existing 0x615EF2 branch take the next-victim path.
constexpr std::uintptr_t ContactProbeVa = 0x615eeb;
constexpr std::uintptr_t ContactProbeOriginal = 0x40a66e;
constexpr std::uintptr_t TrapScanVa = 0x60c63a;
constexpr std::uintptr_t TrapScanNext = 0x60c63f;
// Native spawn aura: the retail Protect(body, durationMs) setter used by the
// audited revive feature. It writes the body harm flag (+0x18), the millisecond
// countdown (+0x1C), and creates effect\flash2.eff when slot +0x30 is empty.
// 0x5B5244 (body tick, called from the generic actor update 0x5ABF03) consumes
// elapsed milliseconds; 0x5B528F is the shared body draw (0x5BA09F). The same
// body object at actor+0x318 is constructed by 0x5B4D22 for every actor class,
// including the adventure NPC and the competitive base actor.
constexpr std::uintptr_t ProtectVa = 0x5b5202;
constexpr std::uintptr_t BodyOffset = 0x318;
constexpr std::uintptr_t BodyFlag = 0x18, BodyCountdown = 0x1c, BodyEffect = 0x30;
constexpr std::uintptr_t ScriptDamageVa = 0x5b57db;
constexpr std::uintptr_t ScriptDamageNext = 0x5b57e1;
constexpr std::uint32_t StatsHpKey = 0x1234;
// Start with 512 records and grow at real births. The native actor vector is
// dynamic; a live in-window record is never evicted to enforce a fixed limit.
// No heap allocation occurs in the damage path.
constexpr unsigned InitialCapacity = 512;

template<class T> inline T Read(const void* p, std::ptrdiff_t offset) {
    T value{};
    std::memcpy(&value, static_cast<const Byte*>(p) + offset, sizeof(value));
    return value;
}
inline bool IsNpcActor(const void* actor) {
    const auto table = Read<std::uintptr_t>(actor, 0);
    if (table != NpcVtable && table != BossVtable) return false;
    return Read<std::uint16_t>(actor, ActorNpcId) >= FirstNonPlayerId;
}
inline bool Readable(const void* address, std::size_t size) {
    if (!address || !size || reinterpret_cast<std::uintptr_t>(address) + size <
        reinterpret_cast<std::uintptr_t>(address)) return false;
    const auto end = reinterpret_cast<std::uintptr_t>(address) + size;
    for (auto at = reinterpret_cast<std::uintptr_t>(address); at < end;) {
        MEMORY_BASIC_INFORMATION info{};
        if (!VirtualQuery(reinterpret_cast<void*>(at), &info, sizeof(info)) ||
            info.State != MEM_COMMIT || (info.Protect & (PAGE_NOACCESS | PAGE_GUARD)))
            return false;
        const auto next = reinterpret_cast<std::uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (next <= at) return false;
        at = next;
    }
    return true;
}

// Wrap-safe boundary shared by the fixture and the live hook. The engine clock
// is milliseconds and may wrap; stall or pause simply keeps the same value.
inline bool WithinWindow(std::uint32_t now, std::uint32_t spawn) {
    return std::uint32_t(now - spawn) < ImmunityMs;
}
// A hit is the only case we suppress: the proposed absolute HP is lower than
// the current one. Equal/higher values are initialization, healing or a reset.
inline bool Blocks(std::uint16_t currentHp, int proposedHp,
                   std::uint32_t now, std::uint32_t spawn) {
    return proposedHp >= 0 && std::uint32_t(proposedHp) < std::uint32_t(currentHp) &&
        WithinWindow(now, spawn);
}

struct Entry {
    void* actor = nullptr;
    void* stats = nullptr;
    void* world = nullptr;
    void* game = nullptr;
    std::uint32_t tick = 0;
    std::uint16_t id = 0;
    std::uint64_t generation = 0;
    bool auraOwned = false;
};
struct Snapshot {
    std::uint32_t schema = 2, records = 0, blocked = 0, applied = 0;
    std::uint32_t recorded = 0, rejected = 0, stale = 0, blockedLast = 0;
    std::uint32_t actorLast = 0, idLast = 0, ageLast = 0, hpLast = 0, proposedLast = 0;
    // Install diagnostics for the existing Python status path. 0/1/2/3/4 are
    // module/PE header/Layout/Plan failures; 5 is a committed install.
    std::uint32_t installedFlag = 0, layoutPass = 0, planPass = 0, failedPin = 0;
    std::uint32_t overflow = 0;
    std::uint32_t auraApplied = 0, auraSkipped = 0, allocFailed = 0, guestAllowed = 0;
};

// Dynamically growing, pointer-keyed lifetime table. A construction at the same
// address replaces the record with a fresh tick, so memory reuse or a revived
// slot cannot extend or inherit an old window. The table grows only while a
// spawn is being recorded (the native actor vector is dynamic), so a live,
// in-window record is never evicted and damage queries never allocate.
class Table {
    Entry* entries = nullptr;
    unsigned count = 0, capacity = 0, allocFailures = 0;
    bool reserve(unsigned wanted) {
        if (wanted <= capacity) return true;
        unsigned next = capacity ? capacity : InitialCapacity;
        while (next < wanted) {
            if (next > (1u << 20) / 2) { next = wanted; break; }
            next *= 2;
        }
        auto* grown = static_cast<Entry*>(HeapAlloc(GetProcessHeap(), 0, next * sizeof(Entry)));
        if (!grown) { ++allocFailures; return false; }
        if (count) std::memcpy(grown, entries, count * sizeof(Entry));
        if (entries) HeapFree(GetProcessHeap(), 0, entries);
        entries = grown;
        capacity = next;
        return true;
    }
public:
    unsigned Count() const { return count; }
    unsigned CapacityNow() const { return capacity; }
    unsigned AllocFailures() const { return allocFailures; }
    const Entry* At(unsigned i) const { return i < count ? &entries[i] : nullptr; }
    void Clear() { count = 0; }
    Entry* Find(void* actor, void* stats) {
        for (unsigned i = 0; i < count; ++i)
            if (entries[i].actor == actor || (stats && entries[i].stats == stats))
                return &entries[i];
        return nullptr;
    }
    // Grows on demand; allocation failure is reported and the new record is
    // not stored (that spawn keeps native damage). No global immunity, no
    // eviction of a live in-window record.
    bool Insert(const Entry& entry) {
        Entry* slot = Find(entry.actor, entry.stats);
        if (!slot) {
            if (!reserve(count + 1)) return false;
            slot = &entries[count++];
        }
        *slot = entry;
        return true;
    }
    void DropAt(unsigned index) {
        if (index >= count) return;
        entries[index] = entries[count - 1];
        --count;
    }
    void Drop(Entry* entry) {
        if (!entry) return;
        for (unsigned i = 0; i < count; ++i) {
            if (&entries[i] != entry) continue;
            entries[i] = entries[count - 1];
            --count;
            return;
        }
    }
};

// A real lifecycle counter can be bound from features.cpp (the existing
// localOperationSceneGeneration, bumped after a successful native scene
// construction). Records from an older
// revision are discarded instead of trusting an unchanged game pointer.
using GenerationQuery = std::uint64_t (*)();
inline GenerationQuery generationQuery = nullptr;
inline std::uint64_t tableGeneration = 0;
inline void BindGeneration(GenerationQuery query) { generationQuery = query; }
inline std::uint64_t CurrentGeneration() { return generationQuery ? generationQuery() : 0; }

inline Table table;
// The spawn call runs on the game thread and the 10F4 HP write can arrive from
// the transport path, so table access is serialized. The gate itself never
// holds the lock across the original HP writer.
inline SRWLOCK tableLock = SRWLOCK_INIT;
extern "C" __declspec(dllexport) inline Snapshot QQT_NpcSpawnImmunityV1{};
inline bool installed = false;

inline void* CurrentGame() {
    if (!Readable(reinterpret_cast<void*>(GameGlobal), sizeof(void*))) return nullptr;
    return Read<void*>(reinterpret_cast<void*>(GameGlobal), 0);
}
using HpGet = int (__thiscall*)(void*);
// Keep the retail provider-backed getter as the only HP reader; the raw
// XOR field is never decoded here (the installed TerSafe provider owns it).
// Authority is the same local/host identity the audited damage attribution
// uses (game+0x4B34 local, game+0x4B40 host). Immunity is an AUTHORITATIVE
// decision: only the client that owns the simulation refuses damage. Guests
// must apply the host's already-produced 10F4 values, otherwise a local birth
// time difference would drop legitimate damage and desynchronise HP.
inline bool IsArbitrator(void* game) {
    if (!game || !Readable(static_cast<Byte*>(game) + 0x4b34, 16)) return false;
    void* local = Read<void*>(game, 0x4b34);
    void* host = Read<void*>(game, 0x4b40);
    return local && host && local == host;
}
inline bool IsGuest(void* game) {
    if (!game || !Readable(static_cast<Byte*>(game) + 0x4b34, 16)) return false;
    void* local = Read<void*>(game, 0x4b34);
    void* host = Read<void*>(game, 0x4b40);
    return local && host && local != host;
}

inline bool IsSoloAdventure(const void* game) {
    // The original GAME_BEGIN copy at 0x5C8253 provides PlayerNum and the
    // first member. Deaths and departures do not change this start roster.
    if (!Readable(game, 0x29) || Read<Byte>(game, 0x26) != 1 ||
        Read<int>(game, 8) != 1 || !Read<std::uint32_t>(game, 0x14) ||
        !Read<std::uint32_t>(game, 0x18)) return false;
    const auto playerId = Read<std::uint16_t>(game, 0x27);
    if (!playerId || playerId >= FirstNonPlayerId) return false;
    const auto* ruleSlot = static_cast<const Byte*>(game) + 0x4ea4;
    if (!Readable(ruleSlot, sizeof(void*))) return false;
    const void* rule = Read<void*>(ruleSlot, 0);
    return Readable(rule, 12) && Read<std::uintptr_t>(rule, 0) == 0x7a429c &&
        Read<void*>(rule, 4) == game && Read<int>(rule, 8) == 12;
}

inline int CurrentHp(void* stats) {
    return reinterpret_cast<HpGet>(HpGetVa)(stats);
}

// The engine's live scene actor roster (game+0x264C..0x2650) drops destroyed
// actors instead of trusting a reused game pointer. Do not import diagnostic
// observers' 256-entry sampling limits into the gameplay gate.
constexpr std::uintptr_t RosterBegin = 0x264c, RosterEnd = 0x2650;
inline bool LiveInScene(void* game, void* actor) {
    if (!game || !actor || !Readable(static_cast<Byte*>(game) + RosterBegin, 8)) return false;
    const auto begin = Read<std::uintptr_t>(game, RosterBegin);
    const auto end = Read<std::uintptr_t>(game, RosterEnd);
    // world+0x133C/+0x1340 is a dynamically growing native vector; 0x5FCE22
    // inserts through 0x5BD44E/0x5BF16A with no 256 clamp. Only reject clearly
    // impossible spans (runaway guard), never a legitimately grown list.
    if (!begin || end < begin || (end - begin) % 4 || end - begin > 0x100000) return false;
    if (!Readable(reinterpret_cast<void*>(begin), end - begin)) return false;
    for (auto at = begin; at < end; at += 4)
        if (Read<std::uintptr_t>(reinterpret_cast<void*>(at), 0) ==
            reinterpret_cast<std::uintptr_t>(actor)) return true;
    return false;
}

// Called by the create-call thunk after the retail CNPCActor constructor ran.
inline void Record(void* actor, void* world) {
    auto& state = QQT_NpcSpawnImmunityV1;
    if (!actor || !world || !Readable(actor, ActorStats + 4) ||
        !IsNpcActor(actor)) {
        ++state.rejected;
        return;
    }
    if (reinterpret_cast<std::uintptr_t>(world) < WorldOffset) { ++state.rejected; return; }
    auto* game = static_cast<Byte*>(world) - WorldOffset;
    void* stats = Read<void*>(actor, ActorStats);
    if (!stats || !Readable(stats, StatsHp + 4) ||
        Read<void*>(actor, ActorWorld) != world ||
        !Readable(static_cast<Byte*>(world) + WorldTickOffset, 4)) {
        ++state.rejected;
        return;
    }
    // The 0x80724C global can still name the previous scene while the next one
    // is being constructed, so it is NOT a recording precondition. The world
    // pointer stored on the actor and this world's own scene clock are the
    // identity; queries re-check the global to drop stale scenes.
    if (IsSoloAdventure(game)) {
        AcquireSRWLockExclusive(&tableLock);
        table.Drop(table.Find(actor, stats));
        state.records = table.Count();
        ReleaseSRWLockExclusive(&tableLock);
        return;
    }
    const std::uint32_t tick = Read<std::uint32_t>(static_cast<Byte*>(world) + WorldTickOffset, 0);
    const std::uint64_t generation = CurrentGeneration();
    Entry entry{};
    entry.generation = generation; entry.actor = actor; entry.stats = stats;
    entry.world = world; entry.game = game; entry.tick = tick;
    entry.id = Read<std::uint16_t>(actor, ActorNpcId);
    AcquireSRWLockExclusive(&tableLock);
    if (generation != tableGeneration) { table.Clear(); tableGeneration = generation; }
    // Housekeeping only at a real birth: drop destroyed actors and expired
    // windows of this scene. A live record still inside its 2 s window and its
    // aura are kept, and the table grows instead of evicting it.
    for (unsigned i = 0; i < table.Count();) {
        const Entry* current = table.At(i);
        const bool sameScene = current && current->game == game;
        const bool expired = current && std::int32_t(tick - current->tick) >= int(ImmunityMs);
        if (current && sameScene && (expired || !LiveInScene(game, current->actor))) table.DropAt(i);
        else ++i;
    }
    if (!table.Insert(entry)) ++state.allocFailed;
    ReleaseSRWLockExclusive(&tableLock);
    ++state.recorded;
    state.records = table.Count();
    state.overflow = table.CapacityNow();
    // Same 2 s window, same actor, native visual/timer. The setter is only
    // extended, never shortened, when a longer shield is already active.
    void* body = static_cast<Byte*>(actor) + BodyOffset;
    // Guests run the native shield too: rule 12 skips the harm check and the
    // non-12 inner bridge above lets exactly these protected records through.
    // Every other actor keeps the original harm semantics.
    const bool auraAllowed = true;
    bool auraOwned = false;
    if (auraAllowed && Readable(body, BodyEffect + 4) &&
        Readable(Read<void*>(body, 4), 0x32c)) {
        const bool active = Read<Byte>(body, BodyFlag) != 0;
        const int remaining = Read<int>(body, BodyCountdown);
        if (!active || remaining < int(ImmunityMs)) {
            auraOwned = reinterpret_cast<bool (__thiscall*)(void*, int)>(ProtectVa)(body, int(ImmunityMs));
            ++state.auraApplied;
        }
    } else {
        // An incomplete native body/sprite cannot accept Protect yet.
        ++state.auraSkipped;
    }
    // Publish ownership only after this construction actually applied Protect.
    // An existing longer native shield keeps its original receive semantics.
    // Do not mark a replacement record if the native call re-entered a birth.
    if (auraOwned) {
        AcquireSRWLockExclusive(&tableLock);
        Entry* current = table.Find(actor, stats);
        if (current && current->actor == actor && current->stats == stats &&
            current->world == world && current->game == game && current->id == entry.id &&
            current->generation == generation && current->tick == tick)
            current->auraOwned = true;
        ReleaseSRWLockExclusive(&tableLock);
    }
}

// Live gate for the sole NPC HP writer (vtable+0x58). Any unreadable or
// mismatched identity fails open: the native damage is preserved.
// Single validation path shared by every gate: table hit, current generation,
// authoritative client, live roster, unchanged actor identity and current NPC
// id. Nothing here allocates, so damage queries never grow the table.
inline bool SpawnRecord(void* stats, Entry& entry) {
    auto& state = QQT_NpcSpawnImmunityV1;
    if (!stats || !Readable(stats, StatsHp + 4)) return false;
    bool found = false;
    AcquireSRWLockShared(&tableLock);
    if (const Entry* current = table.Find(nullptr, stats)) { entry = *current; found = true; }
    ReleaseSRWLockShared(&tableLock);
    if (!found) return false;
    if (entry.generation != CurrentGeneration()) {
        AcquireSRWLockExclusive(&tableLock);
        table.Drop(table.Find(nullptr, stats));
        ReleaseSRWLockExclusive(&tableLock);
        ++state.stale;
        return false;
    }
    void* actor = entry.actor;
    void* game = CurrentGame();
    if (!actor || !game || game != entry.game || !Readable(actor, ActorStats + 4) ||
        !IsNpcActor(actor) || Read<std::uint16_t>(actor, ActorNpcId) != entry.id ||
        Read<void*>(actor, ActorStats) != stats || Read<void*>(actor, ActorWorld) != entry.world) {
        AcquireSRWLockExclusive(&tableLock);
        table.Drop(table.Find(nullptr, stats));
        ReleaseSRWLockExclusive(&tableLock);
        ++state.stale;
        return false;
    }
    if (!LiveInScene(game, actor)) {
        AcquireSRWLockExclusive(&tableLock);
        table.Drop(table.Find(nullptr, stats));
        ReleaseSRWLockExclusive(&tableLock);
        ++state.stale;
        return false;
    }
    if (!Readable(static_cast<Byte*>(game) + SceneTickOffset, 4)) return false;
    const std::uint32_t now = Read<std::uint32_t>(game, SceneTickOffset);
    state.ageLast = now - entry.tick;
    return WithinWindow(now, entry.tick);
}

// Authority gate used by every damage refusal: only the simulation owner may
// refuse. Guests apply host values unchanged.
inline bool WindowActive(void* stats, Entry& entry) {
    if (!SpawnRecord(stats, entry)) return false;
    return IsArbitrator(CurrentGame());
}

// Read-only query used by the guest harm bridge: this actor is a current,
// live, in-window record with an aura actually applied by this feature.
inline bool SpawnProtected(void* actor) {
    if (!actor || !Readable(actor, ActorStats + 4) || !IsNpcActor(actor)) return false;
    void* stats = Read<void*>(actor, ActorStats);
    Entry entry{};
    return stats && SpawnRecord(stats, entry) && entry.auraOwned &&
        Read<void*>(actor, ActorStats) == stats;
}

struct Registers { std::uint32_t edi, esi, ebp, esp, ebx, edx, ecx, eax; };

inline bool BlocksActor(void* actor, int proposedHp) {
    auto& state = QQT_NpcSpawnImmunityV1;
    if (!actor || !Readable(actor, ActorStats + 4) || !IsNpcActor(actor)) return false;
    void* stats = Read<void*>(actor, ActorStats);
    if (!stats || !Readable(stats, StatsHp + 4)) return false;
    Entry entry{};
    if (!WindowActive(stats, entry)) return false;
    void* game = CurrentGame();
    if (!game) return false;
    if (!Readable(static_cast<Byte*>(game) + SceneTickOffset, 4)) return false;
    const std::uint32_t now = Read<std::uint32_t>(game, SceneTickOffset);
    const int hp = CurrentHp(stats);
    const bool blocked = Blocks(std::uint16_t(hp & 0xffff), proposedHp, now, entry.tick);
    state.ageLast = now - entry.tick;
    state.hpLast = hp;
    state.proposedLast = std::uint32_t(proposedHp);
    if (blocked) {
        ++state.blocked;
        state.blockedLast = state.ageLast;
        state.actorLast = std::uint32_t(reinterpret_cast<std::uintptr_t>(actor));
        state.idLast = entry.id;
    } else {
        ++state.applied;
    }
    return blocked;
}

// 0x5AA92D adds the raw 32-bit parameter (eax += [ebp+8]) and stores the keyed
// value. A negative operand is a real HP loss (the competitive actor+0x40 path
// forwards a sign-extended word into stats.vt+0x10). Only those are gated.
extern "C" __attribute__((used)) int __cdecl qqtNpcSpawnAddHp(Registers* saved) {
    if (!saved) return 0;
    const int value = Read<int>(reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->esp)), 8);
    if (value >= 0) return 0;
    Entry entry{};
    if (!WindowActive(reinterpret_cast<void*>(saved->ecx), entry)) return 0;
    auto& state = QQT_NpcSpawnImmunityV1;
    ++state.blocked;
    state.blockedLast = state.ageLast;
    state.actorLast = std::uint32_t(reinterpret_cast<std::uintptr_t>(entry.actor));
    state.idLast = entry.id;
    return 1;
}

// 0x615EEB: membership probe for the current victim (ESI). Keep the original
// result for unprotected actors; force true for a protected NPC so the native
// 0x615EF2 branch continues at 0x61605F with the next victim. The scanner's
// local vectors and later cleanup are untouched.
extern "C" __attribute__((used)) void __cdecl qqtNpcSpawnContactProbe(Registers* saved) {
    if (!saved) return;
    auto* world = reinterpret_cast<void*>(static_cast<std::uintptr_t>(saved->ecx));
    const auto id = Read<std::uint16_t>(
        reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->esp)), 8);
    using Probe = bool (__thiscall*)(void*, std::uint16_t);
    const bool original = reinterpret_cast<Probe>(ContactProbeOriginal)(world, id);
    saved->eax = original ? 1u : 0u;
    auto* victim = reinterpret_cast<void*>(static_cast<std::uintptr_t>(saved->esi));
    if (!victim || !Readable(victim, ActorStats + 4) || !IsNpcActor(victim)) return;
    void* stats = Read<void*>(victim, ActorStats);
    if (!stats) return;
    Entry entry{};
    if (!WindowActive(stats, entry)) return;
    saved->eax = 1;
    auto& state = QQT_NpcSpawnImmunityV1;
    ++state.blocked;
    state.blockedLast = state.ageLast;
    state.actorLast = std::uint32_t(reinterpret_cast<std::uintptr_t>(victim));
    state.idLast = entry.id;
}

// Non-12 guest bridge at the inner tail of 0x5AD175. The whole function can
// return false for several reasons (actor+0x3B7 state, a transformed +0x404
// object, an F4 attribute > 0). Overriding the outer caller would erase those.
// Instead this hook sits at 0x5AD1C6, immediately before the last body query:
//   0x5AD1C6 lea ecx,[esi+0x318] ; 0x5AD1CC mov eax,[ecx]
//   0x5AD1CE call [eax+0x14]       ; body protection getter (0x5B514A)
//   0x5AD1D1 neg al / sbb eax,eax / inc eax  -> !protected
// Only when every earlier branch already allowed damage and this actor is a
// current, live, in-window record of this feature on a guest does the thunk
// skip the getter and fall into the native tail with AL=0 (allowed). All other
// cases replay the original `lea` and call the original getter unchanged.
constexpr std::uintptr_t HarmTailVa = 0x5ad1c6;   // 6-byte lea ecx,[esi+0x318]
constexpr std::uintptr_t HarmTailTailByte = 0x5ad1cb; // 6th byte -> NOP
constexpr std::uintptr_t HarmTailNext = 0x5ad1cc; // mov eax,[ecx]
constexpr std::uintptr_t HarmTailAllow = 0x5ad1d1;// neg al tail
constexpr std::uint32_t HarmCallerReturn = 0x60205e; // [EBP+4] of the 5AD175 frame
constexpr std::uintptr_t HarmCheckVa = 0x5ad175;

extern "C" __attribute__((used)) int __cdecl qqtNpcSpawnHarmTail(Registers* saved) {
    if (!saved) return 0;
    // Only the receive handler's own call (return address 0x60205E) may be
    // overridden; any other caller of 0x5AD175 keeps the original answer.
    auto* frame = reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->ebp));
    if (!frame || !Readable(frame, 8) || Read<std::uint32_t>(frame, 4) != HarmCallerReturn)
        return 0;
    auto* actor = reinterpret_cast<void*>(static_cast<std::uintptr_t>(saved->esi));
    if (!actor || !IsGuest(CurrentGame())) return 0;
    if (!SpawnProtected(actor)) return 0;
    ++QQT_NpcSpawnImmunityV1.guestAllowed;
    return 1;
}

// 0x60C63A(receiver, victim): skip this victim entirely while protected.
extern "C" __attribute__((used)) int __cdecl qqtNpcSpawnTrapScan(Registers* saved) {
    if (!saved) return 0;
    void* actor = Read<void*>(reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->esp)), 8);
    if (!actor || !Readable(actor, ActorStats + 4) || !IsNpcActor(actor)) return 0;
    void* stats = Read<void*>(actor, ActorStats);
    if (!stats) return 0;
    Entry entry{};
    if (!WindowActive(stats, entry)) return 0;
    auto& state = QQT_NpcSpawnImmunityV1;
    ++state.blocked;
    state.blockedLast = state.ageLast;
    state.actorLast = std::uint32_t(reinterpret_cast<std::uintptr_t>(actor));
    state.idLast = entry.id;
    return 1;
}

// 0x5B57DB (cdecl actor,damage): skip the whole script/skill damage so no
// packet and no ledger sample is produced. The caller owns the two arguments.
extern "C" __attribute__((used)) int __cdecl qqtNpcSpawnScriptDamage(Registers* saved) {
    if (!saved) return 0;
    const auto* args = reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->esp));
    if (!Readable(args, 16)) return 0;
    void* actor = Read<void*>(args, 8);
    const int damage = Read<int>(args, 12);
    if (!actor || damage <= 0 || !Readable(actor, ActorStats + 4) || !IsNpcActor(actor)) return 0;
    void* stats = Read<void*>(actor, ActorStats);
    if (!stats) return 0;
    Entry entry{};
    if (!WindowActive(stats, entry)) return 0;
    auto& state = QQT_NpcSpawnImmunityV1;
    ++state.blocked;
    state.blockedLast = state.ageLast;
    state.actorLast = std::uint32_t(reinterpret_cast<std::uintptr_t>(actor));
    state.idLast = entry.id;
    return 1;
}

// 0x5AA989: any HP decrease on a recorded monster is refused during the
// window. The delta is positive by definition here, so no HP read is needed.
extern "C" __attribute__((used)) int __cdecl qqtNpcSpawnSubHp(Registers* saved) {
    if (!saved) return 0;
    const int value = Read<int>(reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->esp)), 8);
    if (value <= 0) return 0;
    Entry entry{};
    if (!WindowActive(reinterpret_cast<void*>(saved->ecx), entry)) return 0;
    auto& state = QQT_NpcSpawnImmunityV1;
    ++state.blocked;
    state.blockedLast = state.ageLast;
    state.actorLast = std::uint32_t(reinterpret_cast<std::uintptr_t>(entry.actor));
    state.idLast = entry.id;
    return 1;
}

// 0x5AA910: absolute HP writes are only refused when they would lower a
// recorded monster's HP (initial max-HP sync, heals and resets still run).
extern "C" __attribute__((used)) int __cdecl qqtNpcSpawnSetHp(Registers* saved) {
    if (!saved) return 0;
    const int proposed = Read<int>(reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->esp)), 8);
    auto* stats = reinterpret_cast<void*>(saved->ecx);
    Entry entry{};
    if (!WindowActive(stats, entry)) return 0;
    // 0x5AA910 begins with MOVSX EAX,WORD [ESP+4], so only the low 16 bits are
    // ever written. Compare the same width the retail setter uses; a dirty
    // upper half must not change the decision, and healing stays untouched.
    const int current = CurrentHp(stats);
    const int proposed16 = int(std::int16_t(std::uint16_t(proposed & 0xffff)));
    if (proposed16 >= current) { ++QQT_NpcSpawnImmunityV1.applied; return 0; }
    auto& state = QQT_NpcSpawnImmunityV1;
    ++state.blocked;
    state.blockedLast = state.ageLast;
    state.hpLast = std::uint32_t(current);
    state.proposedLast = std::uint32_t(proposed);
    state.actorLast = std::uint32_t(reinterpret_cast<std::uintptr_t>(entry.actor));
    state.idLast = entry.id;
    return 1;
}

using HpSet = void (__thiscall*)(void*, int);
inline void __fastcall HpSetBridge(void* actor, void* /*unused*/, int proposedHp) {
    if (BlocksActor(actor, proposedHp)) return;
    reinterpret_cast<HpSet>(HpSetOriginal)(actor, proposedHp);
}

using CreateNpc = void* (__stdcall*)(void*, void*);
// 0x607A23 is the per-victim authoritative damage producer for the 10F4 flow
// (0x607BB8/0x607BF7 compute the lower HP, 0x607C05 feeds the damage ledger and
// 0x607C1E self-dispatches to 0x60211F). Skipping it for an immune NPC yields
// the original "no hit" path instead of a forged zero-damage packet: no ledger
// entry, no peer send, no contribution. The victim actor is the single stack
// argument (__thiscall, ret 4) and ESI is loaded only after this prologue.
extern "C" __attribute__((used)) int __cdecl qqtNpcSpawnDamageProducer(Registers* saved) {
    if (!saved) return 0;
    auto* victim = Read<void*>(reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->esp)), 8);
    Entry entry{};
    if (!victim || !Readable(victim, ActorStats + 4) || !IsNpcActor(victim)) return 0;
    void* stats = Read<void*>(victim, ActorStats);
    if (!stats) return 0;
    if (!WindowActive(stats, entry)) return 0;
    auto& state = QQT_NpcSpawnImmunityV1;
    ++state.blocked;
    state.blockedLast = state.ageLast;
    state.actorLast = std::uint32_t(reinterpret_cast<std::uintptr_t>(victim));
    state.idLast = entry.id;
    return 1;
}

// The competitive 0x1389 spawn calls 0x5CB3B3 (__stdcall world,record, ret 8);
// the created base-class actor comes back in EAX. Same recording contract as
// the adventure factory hook above.
extern "C" __attribute__((used)) void __cdecl qqtNpcBossCreateCall(Registers* saved) {
    if (!saved) return;
    const auto* args = reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->esp));
    void* world = Readable(args, 16) ? Read<void*>(args, 8) : nullptr;
    void* record = Readable(args, 16) ? Read<void*>(args, 12) : nullptr;
    void* actor = reinterpret_cast<CreateNpc>(BossCreateOriginal)(world, record);
    saved->eax = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(actor));
    Record(actor, world);
}

extern "C" __attribute__((used)) void __cdecl qqtNpcSpawnCreateCall(Registers* saved) {
    if (!saved) return;
    const auto* args = reinterpret_cast<const void*>(static_cast<std::uintptr_t>(saved->esp));
    void* world = Readable(args, 16) ? Read<void*>(args, 8) : nullptr;
    void* record = Readable(args, 16) ? Read<void*>(args, 12) : nullptr;
    void* actor = reinterpret_cast<CreateNpc>(CreateOriginal)(world, record);
    saved->eax = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(actor));
    Record(actor, world);
}

#if defined(__i386__)
// The create call is the retail __stdcall (ret 8); the thunk replays exactly
// that contract and hands the created actor back in the saved EAX.
// Replays the displaced retail prologue, then jumps to the first untouched
// instruction. A non-zero callback result returns to the caller instead.
extern "C" __attribute__((naked, used)) void qqtNpcSpawnSubHpHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcSpawnSubHp\n\taddl $4,%esp\n\ttestl %eax,%eax\n\tjnz 1f\n\t"
        "popal\n\tpopfl\n\t"
        "pushl %ebp\n\tmovl %esp,%ebp\n\tpushl %ecx\n\tmovl 0xe0(%ecx),%eax\n\t"
        "pushl $0x5aa993\n\tret\n\t"
        "1:\n\tpopal\n\tpopfl\n\tret $4\n\t");
}
extern "C" __attribute__((naked, used)) void qqtNpcSpawnSetHpHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcSpawnSetHp\n\taddl $4,%esp\n\ttestl %eax,%eax\n\tjnz 1f\n\t"
        "popal\n\tpopfl\n\t"
        "movswl 4(%esp),%eax\n\taddl $0xe0,%ecx\n\t"
        "pushl $0x5aa91b\n\tret\n\t"
        "1:\n\tpopal\n\tpopfl\n\tret $4\n\t");
}
extern "C" __attribute__((naked, used)) void qqtNpcSpawnCreateHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcSpawnCreateCall\n\taddl $4,%esp\n\tpopal\n\tpopfl\n\tret $8\n\t");
}
extern "C" __attribute__((naked, used)) void qqtNpcSpawnAddHpHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcSpawnAddHp\n\taddl $4,%esp\n\ttestl %eax,%eax\n\tjnz 1f\n\t"
        "popal\n\tpopfl\n\t"
        "pushl %ebp\n\tmovl %esp,%ebp\n\tpushl %ecx\n\tmovl 0xe0(%ecx),%eax\n\t"
        "pushl $0x5aa937\n\tret\n\t"
        "1:\n\tpopal\n\tpopfl\n\tret $4\n\t");
}
extern "C" __attribute__((naked, used)) void qqtNpcSpawnHarmTailHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcSpawnHarmTail\n\taddl $4,%esp\n\ttestl %eax,%eax\n\tjnz 1f\n\t"
        "popal\n\tpopfl\n\t"
        "leal 0x318(%esi),%ecx\n\tpushl $0x5ad1cc\n\tret\n\t"
        "1:\n\tpopal\n\tpopfl\n\t"
        "xorl %eax,%eax\n\tpushl $0x5ad1d1\n\tret\n\t");
}
extern "C" __attribute__((naked, used)) void qqtNpcSpawnContactHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcSpawnContactProbe\n\taddl $4,%esp\n\t"
        "popal\n\tpopfl\n\tret $4\n\t");
}
extern "C" __attribute__((naked, used)) void qqtNpcSpawnTrapHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcSpawnTrapScan\n\taddl $4,%esp\n\ttestl %eax,%eax\n\tjnz 1f\n\t"
        "popal\n\tpopfl\n\t"
        "movl $0x65d610,%eax\n\tpushl $0x60c63f\n\tret\n\t"
        "1:\n\tpopal\n\tpopfl\n\tret $4\n\t");
}
extern "C" __attribute__((naked, used)) void qqtNpcSpawnScriptHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcSpawnScriptDamage\n\taddl $4,%esp\n\ttestl %eax,%eax\n\tjnz 1f\n\t"
        "popal\n\tpopfl\n\t"
        "pushl %ebp\n\tmovl %esp,%ebp\n\tsubl $0x10,%esp\n\t"
        "pushl $0x5b57e1\n\tret\n\t"
        "1:\n\tpopal\n\tpopfl\n\tret\n\t");
}
extern "C" __attribute__((naked, used)) void qqtNpcBossCreateHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcBossCreateCall\n\taddl $4,%esp\n\tpopal\n\tpopfl\n\tret $8\n\t");
}
// 0x607A23 prologue is "mov eax,0x65CE68"; the thunk replays it before the
// original SEH check when the victim is not protected.
extern "C" __attribute__((naked, used)) void qqtNpcSpawnProducerHook() {
    __asm__ volatile(
        "pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\t"
        "call _qqtNpcSpawnDamageProducer\n\taddl $4,%esp\n\ttestl %eax,%eax\n\tjnz 1f\n\t"
        "popal\n\tpopfl\n\t"
        "movl $0x65ce68,%eax\n\tpushl $0x607a28\n\tret\n\t"
        "1:\n\tpopal\n\tpopfl\n\tret $4\n\t");
}
#endif

inline void JumpPatch(std::uintptr_t site, std::uintptr_t target, unsigned char (&out)[5]) {
    out[0] = 0xe9;
    const auto relative = static_cast<std::uint32_t>(target - site - 5);
    std::memcpy(out + 1, &relative, sizeof(relative));
}

inline bool Layout(const qqt_practice_latency::Image& image) {
    const auto* call = image.at(CreateCallVa, 5);
    if (!call || call[0] != 0xe8) return false;
    int32_t delta = 0;
    std::memcpy(&delta, call + 1, sizeof(delta));
    if (static_cast<std::uint32_t>(CreateCallVa + 5 + delta) != CreateOriginal) return false;
    // The caller must still consume the created actor in EDI right after the
    // call and must have pushed (record, world) in that order before it.
    const auto* after = image.at(CreateCallVa + 5, 2);
    const auto* before = image.at(CreateCallVa - 9, 7);
    if (!after || after[0] != 0x8b || after[1] != 0xf8) return false; // mov edi,eax
    if (!before || before[0] != 0x50 || before[1] != 0x53 || before[2] != 0xe8)
        return false; // push eax; push ebx; call buildRecord
    // Retail HP accessor bodies. 0x5AA989 and 0x5AA910 are the only writes
    // that can lower stats+0xE0; 0x5AA8E8 is the provider-backed getter.
    const auto* sub = image.at(HpSubVa, 11);
    if (!sub || !(sub[0] == 0x55 && sub[1] == 0x8b && sub[2] == 0xec && sub[3] == 0x51 &&
                  sub[4] == 0x8b && sub[5] == 0x81 && sub[6] == 0xe0 && sub[7] == 0x00 &&
                  sub[8] == 0x00 && sub[9] == 0x00 && sub[10] == 0x56)) return false;
    const auto* set = image.at(HpSetVa, 12);
    if (!set || !(set[0] == 0x0f && set[1] == 0xbf && set[2] == 0x44 && set[3] == 0x24 &&
                  set[4] == 0x04 && set[5] == 0x81 && set[6] == 0xc1 && set[7] == 0xe0 &&
                  set[8] == 0x00 && set[9] == 0x00 && set[10] == 0x00 && set[11] == 0x35))
        return false;
    const auto* get = image.at(HpGetVa, 10);
    if (!get || !(get[0] == 0x55 && get[1] == 0x8b && get[2] == 0xec && get[3] == 0x51 &&
                  get[4] == 0x8b && get[5] == 0x81 && get[6] == 0xe0 && get[7] == 0x00 &&
                  get[8] == 0x00 && get[9] == 0x00)) return false;
    if (HpSubNext != HpSubVa + 10 || HpSetNext != HpSetVa + 11) return false;
    // Competitive boss spawn: 0x1389 handler -> 0x5CB3BD -> 0x5AFC8B base ctor.
    const auto* bossCall = image.at(BossCreateCallVa, 5);
    if (!bossCall || bossCall[0] != 0xe8) return false;
    int32_t bossDelta = 0;
    std::memcpy(&bossDelta, bossCall + 1, sizeof(bossDelta));
    if (static_cast<std::uint32_t>(BossCreateCallVa + 5 + bossDelta) != BossCreateOriginal)
        return false;
    const auto* bossAfter = image.at(BossCreateCallVa + 5, 2);
    if (!bossAfter || bossAfter[0] != 0x8b || bossAfter[1] != 0xc8) return false; // mov ecx,eax
    const auto* bossCtor = image.at(0x5cb3ee, 5);
    if (!bossCtor || bossCtor[0] != 0xe8) return false;
    int32_t ctorDelta = 0;
    std::memcpy(&ctorDelta, bossCtor + 1, sizeof(ctorDelta));
    if (static_cast<std::uint32_t>(0x5cb3ee + 5 + ctorDelta) != BossCreateCtor) return false;
    const auto* bossTable = image.at(BossVtable + 4, 4);
    std::uint32_t bossEntry = 0;
    if (!bossTable) return false;
    std::memcpy(&bossEntry, bossTable, 4);
    if (bossEntry != 0x5a85af) return false;
    // Native Protect(body,ms): mov eax,[esp+4]; push esi; mov esi,ecx;
    // mov [esi+0x1c],eax; mov eax,[esi+4]; mov byte [esi+0x18],1 ...
    const auto* protect = image.at(ProtectVa, 16);
    if (!protect || !(protect[0] == 0x8b && protect[1] == 0x44 && protect[2] == 0x24 &&
                      protect[3] == 0x04 && protect[4] == 0x56 && protect[5] == 0x8b &&
                      protect[6] == 0xf1 && protect[7] == 0x89 && protect[8] == 0x46 &&
                      protect[9] == 0x1c && protect[11] == 0x46 && protect[12] == 0x04 &&
                      protect[13] == 0xc6 && protect[14] == 0x46 && protect[15] == 0x18))
        return false;
    const auto* effect = image.at(0x5b522e, 7);
    if (!effect || !(effect[0] == 0x68 && effect[1] == 0x00 && effect[2] == 0x2f &&
                     effect[3] == 0x7f && effect[4] == 0x00 && effect[5] == 0xe8))
        return false;
    // Non-12 receive path reaches 5AD175; its last body query is pinned here.
    const auto* harmCall = image.at(0x602059, 5);
    if (!harmCall || harmCall[0] != 0xe8) return false;
    int32_t harmDelta = 0;
    std::memcpy(&harmDelta, harmCall + 1, sizeof(harmDelta));
    if (static_cast<std::uint32_t>(0x602059 + 5 + harmDelta) != HarmCheckVa) return false;
    const auto* harmAfter = image.at(0x60205e, 2);
    if (!harmAfter || !(harmAfter[0] == 0x84 && harmAfter[1] == 0xc0)) return false;
    const auto* harmTail = image.at(HarmTailVa, 6);
    static const unsigned char harmTailBytes[6] = {0x8d,0x8e,0x18,0x03,0x00,0x00};
    if (!harmTail || std::memcmp(harmTail, harmTailBytes, sizeof(harmTailBytes))) return false;
    const auto* harmTailRest = image.at(0x5ad1cc, 7);
    static const unsigned char harmTailRestBytes[7] = {0x8b,0x01,0xff,0x50,0x14,0xf6,0xd8};
    if (!harmTailRest || std::memcmp(harmTailRest, harmTailRestBytes, sizeof(harmTailRestBytes)))
        return false;
    if (!harmTail || std::memcmp(harmTail, harmTailBytes, sizeof(harmTailBytes))) return false;
    const auto* tailRet = image.at(0x5ad1d8, 1);
    if (!tailRet || *tailRet != 0xc3) return false;
    // Contact scanner: victim load, probe call, next-victim branch and cleanup.
    const auto* victimLoad = image.at(0x615ed7, 2);
    if (!victimLoad || !(victimLoad[0] == 0x8b && victimLoad[1] == 0x30)) return false;
    const auto* probeCall = image.at(ContactProbeVa, 5);
    if (!probeCall || probeCall[0] != 0xe8) return false;
    int32_t probeDelta = 0;
    std::memcpy(&probeDelta, probeCall + 1, sizeof(probeDelta));
    if (static_cast<std::uint32_t>(ContactProbeVa + 5 + probeDelta) != ContactProbeOriginal)
        return false;
    const auto* nextVictim = image.at(0x615ef2, 6);
    if (!nextVictim || !(nextVictim[0] == 0x0f && nextVictim[1] == 0x85)) return false;
    int32_t nextDelta = 0;
    std::memcpy(&nextDelta, nextVictim + 2, sizeof(nextDelta));
    if (static_cast<std::uint32_t>(0x615ef2 + 6 + nextDelta) != 0x61605f) return false;
    const auto* cleanup = image.at(0x616072, 4);
    if (!cleanup || !(cleanup[0] == 0x80 && cleanup[1] == 0x65 && cleanup[2] == 0xfc &&
                      cleanup[3] == 0x00)) return false;
    // Trap victim function: SEH prologue, single actor stack arg, ret 4.
    const auto* trap = image.at(TrapScanVa, 6);
    if (!trap || !(trap[0] == 0xb8 && trap[1] == 0x10 && trap[2] == 0xd6 && trap[3] == 0x65 &&
                   trap[4] == 0x00 && trap[5] == 0xe8)) return false;
    const auto* trapNext = image.at(TrapScanNext, 1);
    if (!trapNext || *trapNext != 0xe8) return false;
    const auto* trapArg = image.at(0x60c656, 3);
    if (!trapArg || !(trapArg[0] == 0x8b && trapArg[1] == 0x75 && trapArg[2] == 0x08)) return false;
    const auto* trapRet = image.at(0x60ca75, 3);
    if (!trapRet || !(trapRet[0] == 0xc2 && trapRet[1] == 0x04 && trapRet[2] == 0x00)) return false;
    // ADD accessor: same 10-byte prologue; negative operands are HP loss.
    const auto* add = image.at(HpAddVa, 11);
    if (!add || !(add[0] == 0x55 && add[1] == 0x8b && add[2] == 0xec && add[3] == 0x51 &&
                  add[4] == 0x8b && add[5] == 0x81 && add[6] == 0xe0 && add[7] == 0x00 &&
                  add[8] == 0x00 && add[9] == 0x00 && add[10] == 0x56)) return false;
    if (HpAddNext != HpAddVa + 10) return false;
    // Script/skill producer: cdecl (actor,damage) with a 6-byte prologue.
    const auto* script = image.at(ScriptDamageVa, 6);
    if (!script || !(script[0] == 0x55 && script[1] == 0x8b && script[2] == 0xec &&
                     script[3] == 0x83 && script[4] == 0xec && script[5] == 0x10)) return false;
    const auto* scriptNext = image.at(ScriptDamageNext, 1);
    if (!scriptNext || *scriptNext != 0x56) return false;
    // Authoritative 10F4 damage producer entry.
    const auto* producer = image.at(0x607a23, 7);
    if (!producer || !(producer[0] == 0xb8 && producer[1] == 0x68 && producer[2] == 0xce &&
                       producer[3] == 0x65 && producer[4] == 0x00 && producer[5] == 0xe8))
        return false;
    // vtable+0x58 must still be the reviewed absolute-HP writer.
    const auto* slot = image.at(HpSetSlot, 4);
    std::uint32_t target = 0;
    if (!slot) return false;
    std::memcpy(&target, slot, sizeof(target));
    if (target != HpSetOriginal) return false;
    // 10F4 handler tail: movzx ecx,[esi+0xb]; mov eax,[ebx]; push ecx; mov ecx,ebx;
    // call dword ptr [eax+0x58]  -> FF 50 58 (the 0x58 is the ModRM byte).
    const auto* site = image.at(0x602113, 15);
    static const unsigned char tail[15] = {0x0f,0xb7,0x4e,0x0b,0x8b,0x03,0x83,0xc4,
                                           0x0c,0x51,0x8b,0xcb,0xff,0x50,0x58};
    if (!site || std::memcmp(site, tail, sizeof(tail))) return false;
    // The preceding call must still build the spawn record from (world, rec).
    const auto* build = image.at(CreateCallVa - 7, 5);
    if (!build || build[0] != 0xe8) return false;
    int32_t buildDelta = 0;
    std::memcpy(&buildDelta, build + 1, sizeof(buildDelta));
    return static_cast<std::uint32_t>(CreateCallVa - 7 + 5 + buildDelta) == 0x5cb087;
}

// Testable plan: every byte is checked before anything is written, and the
// caller owns the image/transaction. Shared by Install() and the real-image
// regression so a pin mismatch cannot be "verified" by a parallel checker.
inline bool Plan(const qqt_practice_latency::Image& image,
                 qqt_practice_latency::Transaction& transaction) {
#if defined(__i386__)
    if (!Layout(image)) return false;
    unsigned char subPatch[5], setPatch[5];
    JumpPatch(HpSubVa, reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnSubHpHook), subPatch);
    JumpPatch(HpSetVa, reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnSetHpHook), setPatch);
    const unsigned char subExpected[5] = {0x55, 0x8b, 0xec, 0x51, 0x8b};
    const unsigned char setExpected[5] = {0x0f, 0xbf, 0x44, 0x24, 0x04};
    const unsigned char producerExpected[5] = {0xb8, 0x68, 0xce, 0x65, 0x00};
    unsigned char producerPatch[5];
    JumpPatch(0x607a23, reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnProducerHook), producerPatch);
    const unsigned char addExpected[5] = {0x55, 0x8b, 0xec, 0x51, 0x8b};
    const unsigned char scriptExpected[5] = {0x55, 0x8b, 0xec, 0x83, 0xec};
    unsigned char addPatch[5], scriptPatch[5], trapPatch[5], harmTailPatch[5];
    const unsigned char harmTailExpected[5] = {0x8d, 0x8e, 0x18, 0x03, 0x00};
    const unsigned char harmTailTailExpected = 0x00, harmTailTailPatch = 0x90;
    JumpPatch(HarmTailVa, reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnHarmTailHook), harmTailPatch);
    const unsigned char trapExpected[5] = {0xb8, 0x10, 0xd6, 0x65, 0x00};
    JumpPatch(TrapScanVa, reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnTrapHook), trapPatch);
    JumpPatch(HpAddVa, reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnAddHpHook), addPatch);
    JumpPatch(ScriptDamageVa, reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnScriptHook), scriptPatch);
    return transaction.branch(CreateCallVa, CreateOriginal,
                              reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnCreateHook)) &&
        transaction.branch(BossCreateCallVa, BossCreateOriginal,
                           reinterpret_cast<std::uintptr_t>(&qqtNpcBossCreateHook)) &&
        transaction.bytes(0x607a23, producerExpected, producerPatch, sizeof(producerPatch)) &&
        transaction.bytes(HarmTailVa, harmTailExpected, harmTailPatch, sizeof(harmTailPatch)) &&
        transaction.bytes(HarmTailTailByte, &harmTailTailExpected, &harmTailTailPatch, 1) &&
        transaction.branch(ContactProbeVa, ContactProbeOriginal,
                           reinterpret_cast<std::uintptr_t>(&qqtNpcSpawnContactHook)) &&
        transaction.bytes(TrapScanVa, trapExpected, trapPatch, sizeof(trapPatch)) &&
        transaction.bytes(HpAddVa, addExpected, addPatch, sizeof(addPatch)) &&
        transaction.bytes(ScriptDamageVa, scriptExpected, scriptPatch, sizeof(scriptPatch)) &&
        transaction.bytes(HpSubVa, subExpected, subPatch, sizeof(subPatch)) &&
        transaction.bytes(HpSetVa, setExpected, setPatch, sizeof(setPatch)) &&
        transaction.pointer(HpSetSlot, HpSetOriginal,
                            reinterpret_cast<std::uintptr_t>(&HpSetBridge));
#else
    (void)image; (void)transaction; return false;
#endif
}

inline bool Install() {
    if (installed) return true;
#if defined(__i386__)
    auto* base = reinterpret_cast<Byte*>(GetModuleHandleW(nullptr));
    auto& state = QQT_NpcSpawnImmunityV1;
    if (reinterpret_cast<std::uintptr_t>(base) != qqt_practice_latency::imageBase) {
        state.failedPin = 0u; return false;
    }
    const auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) { state.failedPin = 1u; return false; }
    const auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE ||
        nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC) {
        state.failedPin = 2u; return false;
    }
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    if (!Layout(image)) { state.failedPin = 3u; return false; }
    qqt_practice_latency::Transaction transaction(image);
    if (!Plan(image, transaction)) { state.failedPin = 4u; return false; }
    installed = transaction.commit();
    state.layoutPass = 1;
    state.planPass = installed ? 1u : 0u;
    state.installedFlag = installed ? 1u : 0u;
#endif
    return installed;
}

inline void Reset() {
    AcquireSRWLockExclusive(&tableLock);
    table.Clear();
    ReleaseSRWLockExclusive(&tableLock);
    std::memset(&QQT_NpcSpawnImmunityV1, 0, sizeof(QQT_NpcSpawnImmunityV1));
}
} // namespace QqtNpcSpawnImmunity
