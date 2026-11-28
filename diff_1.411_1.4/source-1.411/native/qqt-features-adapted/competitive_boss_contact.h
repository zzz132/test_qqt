#pragma once
// Competitive Boss contact compensation for the 99b43 Client (sha256
// 99b43e54de3ec1914f782bbcb555b44f5dc20ac76369ac31ff08e23cc5152c1a).
//
// Evidence (Root's read-only disassembly in this task's audit, plus the same
// version's existing module evidence):
//   * 0x60C148 is the type-3 cell-entry contact rule:
//     __thiscall(listener, actor*), ret 4. It takes the game only from
//     listener+4, scans the whole actor table at game+0x264C..+0x2650, and for
//     every other actor with both |dx| < 41.0 and |dy| < 41.0 (double constant
//     0x7A41A8) whose real state id 0x5AD1D9 is 5 sends 0x0FA8 for a different
//     +0x395 team and 0x0FAA for the same team. Its local handler at 0x87960B
//     runs only when game+0x4B34 equals game+0x4B40.
//   * The rule object (vtable 0x7A4548; base listener vtable 0x7A383C and game
//     bound at listener+4 by 0x5F527D) is registered by 0x5F5164 through
//     0x5F4350 into the action registry at game+0x4EC0. The native type-3
//     trigger is a cell crossing, evaluated by 0x5F43B1 before movement.
//   * npc_tick_rate.h gates the two 0x5F43B1 entries on a pure 64 Hz scene
//     clock plan and returns with steps.count == 0 on sub-boundary frames,
//     while the world keeps moving. A Boss that crosses a trapped player only
//     on such a frame therefore loses its unique type-3 notification; the
//     pickup analog (0x60C357/0x60C518) already uses the same listener+4
//     stack shim in features.cpp.
//   * Real NPC actors use vtable 0x7A1F54. The independent competitive Boss
//     class is vtable 0x7A1D2C (Root R7 native replay: npcs[0] is that class,
//     actor 30001; local_operation_actors.h kCompetitiveBoss). Both are Boss
//     candidates here; the native rule 1/2 gate keeps non-competitive PVE out.
//   * Real players use 0x7A1E60 or the competitive base 0x7A1BCC. Player ids
//     are not limited to the room size: existing activity validation allows
//     1..19999 and a real id 18117 has been observed, so membership is decided
//     by the actual room roster plus the same scene world, with id < 20000.
//
// This header only re-runs that original callback for real Boss actors at most
// once per Boss per new 64 Hz engine-clock boundary, and only after all of:
// supported, non-practice, the really constructed current scene, primary
// authority (local == arbitrator), native rule 1 or 2, positive frame elapsed,
// a new game+0x4B48 64 Hz boundary, and a live hostile real player that is
// really trapped (state id 5) inside the original two-axis 41 px window.
// It never fabricates a death packet, never edits status/HP, never extends
// PVE, and never changes AI cadence, monster speed or pathfinding.
//
// Like the existing features.cpp actor loops, this reads the current owned
// scene vector directly on the UI thread. Only null pointers and the vector
// count/order are checked; there is no per-field ReadProcessMemory/VirtualQuery
// traffic that would add kernel calls to every frame.
#include <cmath>
#include <cstdint>

namespace qqt_competitive_boss_contact {

constexpr uintptr_t kContactEntry = 0x60c148u;    // rule callback, ret 4
constexpr uintptr_t kListenerVTable = 0x7a4548u;  // 0x60C10B rule object
constexpr uintptr_t kNpcVTable = 0x7a1f54u;       // CNPCActor
constexpr uintptr_t kBossVTable = 0x7a1d2cu;      // competitive Boss
constexpr uintptr_t kPlayerVTable = 0x7a1e60u;    // adventure player
constexpr uintptr_t kBasePlayerVTable = 0x7a1bccu; // competitive base player
constexpr uintptr_t kWorldOffset = 0x3fcu;        // actor -> scene
constexpr uintptr_t kGameSceneOffset = 0x1310u;   // scene == game + 0x1310
constexpr uintptr_t kGameRuleOffset = 0x4ea4u;
constexpr uintptr_t kGameClockOffset = 0x4b48u;
constexpr uintptr_t kGameEpochOffset = 0x10u;
constexpr uintptr_t kLocalActorOffset = 0x4b34u;
constexpr uintptr_t kArbitratorOffset = 0x4b40u;
constexpr uintptr_t kActorTableBegin = 0x264cu;
constexpr uintptr_t kActorTableEnd = 0x2650u;
constexpr unsigned kQuantum = 64u;                // native 64 Hz scene clock
constexpr double kContactDistance = 41.0;         // native 0x7A41A8, strict <
constexpr unsigned kTrappedStateId = 5u;          // 0x5AD1D9
constexpr unsigned kMaxActors = 256u;             // same bound as the module
constexpr unsigned kMaxRoomPlayers = 8u;
constexpr uint16_t kFirstBossId = 20000u;         // player ids are below this

struct Input {
    // Root wiring: clientLayer(), field<void*>(layer, 0x7d4),
    // localOperationConstructedGame, localOperationSceneGeneration, supported,
    // inPractice(). practiceSceneGeneration is practice-only and stays 0 online.
    void* layer = nullptr;
    void* game = nullptr;
    void* constructed = nullptr;
    uint64_t generation = 0;
    bool supported = false;
    bool practice = false;
    bool replay = false;
};

// Updated only on a real call or a scene-identity reset, never per field.
struct Diagnostics {
    unsigned calls = 0;
    unsigned scenes = 0;
};

// 0x60C148 reads the game only from listener+4; the real rule object also has
// vtable 0x7A4548 at +0 and no other field touched by this callback.
struct Listener {
    uintptr_t vtable;
    uintptr_t game;
};

using Contact = void (__thiscall*)(void*, void*);
using StateId = int (__thiscall*)(void*);

inline Diagnostics& diagnostics() {
    static Diagnostics value;
    return value;
}

struct State {
    uintptr_t game = 0;
    uintptr_t constructed = 0;
    uint32_t epoch = 0;
    uint64_t generation = 0;
    uint32_t boundary = 0;
    bool primed = false;
    bool calling = false;  // never recurse out of the original callback
};

inline State& state() {
    static State value;
    return value;
}

// The existing features.cpp field read: the caller owns the current scene and
// runs on the UI thread.
template <class T>
inline T field(uintptr_t base, unsigned offset) {
    return *reinterpret_cast<const T*>(base + offset);
}

inline bool playerActor(uintptr_t table) {
    return table == kPlayerVTable || table == kBasePlayerVTable;
}

inline bool bossActor(uintptr_t table) {
    return table == kNpcVTable || table == kBossVTable;
}
inline bool liveBoss(uintptr_t actor) {
    // Same current-HP contract as turn_predict.cpp::liveMonster.
    const uintptr_t stats = field<uintptr_t>(actor, 0x400);
    return stats && (field<int>(stats, 0xe0) ^ 0x1234) > 0;
}
inline bool registeredBoss(uintptr_t game, uintptr_t actor) {
    auto** first = reinterpret_cast<void**>(field<uintptr_t>(game, kActorTableBegin));
    auto** last = reinterpret_cast<void**>(field<uintptr_t>(game, kActorTableEnd));
    const auto start = reinterpret_cast<uintptr_t>(first), end = reinterpret_cast<uintptr_t>(last);
    if (!start || end < start || (end-start)%4 || end-start > kMaxActors*4u) return false;
    for (auto** at=first; at!=last; ++at)
        if (reinterpret_cast<uintptr_t>(*at)==actor)
            return bossActor(field<uintptr_t>(actor,0)) &&
                field<uint16_t>(actor,0x328)>=kFirstBossId &&
                field<uintptr_t>(actor,kWorldOffset)==game+kGameSceneOffset && liveBoss(actor);
    return false;
}

// Exact native predicate: actor+0x36C -> +4 current state -> vtable+0x34 getter,
// compared with 5. The getter is a pure thiscall returning int in eax.
inline bool trapped(uintptr_t actor) {
    const uintptr_t holder = field<uintptr_t>(actor, 0x36c);
    if (!holder) return false;
    const uintptr_t current = field<uintptr_t>(holder, 4);
    if (!current) return false;
    const uintptr_t table = field<uintptr_t>(current, 0);
    if (!table) return false;
    const uintptr_t getter = field<uintptr_t>(table, 0x34);
    if (!getter) return false;
    return reinterpret_cast<StateId>(getter)(reinterpret_cast<void*>(current)) == int(kTrappedStateId);
}

// Room membership, not the id bound: activity ids go up to 19999 and 18117 was
// observed natively. The room count is still at most 8.
inline bool roomPlayer(uintptr_t layer, uint16_t id) {
    unsigned count = field<unsigned char>(layer, 0x20);
    if (count > kMaxRoomPlayers) return false;
    for (unsigned index = 0; index < count; ++index)
        if (static_cast<uint16_t>(field<short>(layer, 0x21u + index * 0x49u)) == id) return true;
    return false;
}

struct TrappedPlayer {
    uintptr_t actor;
    float x, y;
    unsigned char team;
};

inline unsigned collectTrappedPlayers(void** begin, void** end, uintptr_t layer,
                                      uintptr_t game, TrappedPlayer* out) {
    unsigned found = 0;
    for (void** at = begin; at != end; ++at) {
        const uintptr_t actor = reinterpret_cast<uintptr_t>(*at);
        if (!actor) continue;
        if (!playerActor(field<uintptr_t>(actor, 0))) continue;
        const uint16_t id = field<uint16_t>(actor, 0x328);
        if (!id || id >= kFirstBossId) continue;
        if (field<uintptr_t>(actor, kWorldOffset) != game + kGameSceneOffset) continue;
        if (!roomPlayer(layer, id)) continue;
        if (!trapped(actor)) continue;
        TrappedPlayer player{actor, 0, 0, 0};
        player.x = field<float>(actor, 0x338);
        player.y = field<float>(actor, 0x33c);
        player.team = field<unsigned char>(actor, 0x395);
        if (found < kMaxRoomPlayers) out[found++] = player;
    }
    return found;
}

// Re-runs the original callback at most once per real Boss per new 64 Hz
// boundary. `contact` is a test double in unit tests; nullptr selects the
// production entry.
inline bool tick(const Input& input, Contact contact = nullptr) {
    if (!input.supported || input.practice || input.replay) return false;

    const uintptr_t layer = reinterpret_cast<uintptr_t>(input.layer);
    const uintptr_t game = reinterpret_cast<uintptr_t>(input.game);
    const uintptr_t constructed = reinterpret_cast<uintptr_t>(input.constructed);
    if (!layer || !game || constructed != game || !input.generation) return false;
    if (field<uintptr_t>(layer, 0x7d4) != game) return false;
    if (field<int>(game,8)!=1) return false;

    const int elapsed = field<int>(game, 4);
    if (elapsed <= 0) return false;
    const uint32_t clock = field<uint32_t>(game, kGameClockOffset);
    const uint32_t epoch = field<uint32_t>(game, kGameEpochOffset);

    const uintptr_t local = field<uintptr_t>(game, kLocalActorOffset);
    if (!local || local != field<uintptr_t>(game, kArbitratorOffset)) return false;

    const uintptr_t rule = field<uintptr_t>(game, kGameRuleOffset);
    if (!rule) return false;
    const int number = field<int>(rule, 8);
    if (number != 1 && number != 2) return false;

    State& scene = state();
    // A nested pass (for example from a callback the original entry invokes)
    // must not rescan, recalculate the boundary or call again.
    if (scene.calling) return false;
    if (scene.game != game || scene.constructed != constructed || scene.epoch != epoch ||
        scene.generation != input.generation) {
        // Same address after a rebuild must not inherit the old boundary.
        scene = State();
        scene.game = game;
        scene.constructed = constructed;
        scene.epoch = epoch;
        scene.generation = input.generation;
        ++diagnostics().scenes;
    }

    // Native scene clock, never a local tick sum. The observed frame elapsed
    // is game+4; a new boundary is floor(ms*64/1000) changing across it.
    const uint32_t before = clock - static_cast<uint32_t>(elapsed);
    const uint32_t boundary = static_cast<uint32_t>(static_cast<uint64_t>(clock) * kQuantum / 1000u);
    const uint32_t previous = static_cast<uint32_t>(static_cast<uint64_t>(before) * kQuantum / 1000u);
    const bool wrapped = before > clock;
    if ((!wrapped && boundary == previous) || (scene.primed && scene.boundary == boundary)) return false;
    scene.boundary = boundary;
    scene.primed = true;

    if (!contact) contact = reinterpret_cast<Contact>(kContactEntry);

    void** begin = reinterpret_cast<void**>(field<uintptr_t>(game, kActorTableBegin));
    void** end = reinterpret_cast<void**>(field<uintptr_t>(game, kActorTableEnd));
    if (!begin) return false;
    if (reinterpret_cast<uintptr_t>(end) < reinterpret_cast<uintptr_t>(begin)) return false;
    const uintptr_t bytes = reinterpret_cast<uintptr_t>(end) - reinterpret_cast<uintptr_t>(begin);
    if (!bytes || (bytes & 3u) || bytes > kMaxActors * 4u) return false;

    TrappedPlayer players[kMaxRoomPlayers];
    scene.calling = true;
    const unsigned playerCount = collectTrappedPlayers(begin, end, layer, game, players);
    // Decide every Boss before any native call. The contact handler can change
    // the actor vector, so the callback is never invoked while iterating it.
    uintptr_t bosses[kMaxActors];
    unsigned bossCount = 0;
    if (playerCount) {
        for (void** at = begin; at != end; ++at) {
            const uintptr_t actor = reinterpret_cast<uintptr_t>(*at);
            if (!actor) continue;
            if (!bossActor(field<uintptr_t>(actor, 0))) continue;
            const uint16_t id = field<uint16_t>(actor, 0x328);
            if (id < kFirstBossId) continue;
            if (field<uintptr_t>(actor, kWorldOffset) != game + kGameSceneOffset) continue;
            if (!liveBoss(actor)) continue;

            const unsigned char team = field<unsigned char>(actor, 0x395);
            const float x = field<float>(actor, 0x338);
            const float y = field<float>(actor, 0x33c);
            bool hostileNear = false;
            for (unsigned index = 0; index < playerCount; ++index) {
                const TrappedPlayer& player = players[index];
                if (player.actor == actor || player.team == team) continue;
                if (std::fabs(static_cast<double>(x) - static_cast<double>(player.x)) < kContactDistance &&
                    std::fabs(static_cast<double>(y) - static_cast<double>(player.y)) < kContactDistance) {
                    hostileNear = true;
                    break;
                }
            }
            if (!hostileNear) continue;

            bool duplicate = false;
            for (unsigned seen = 0; seen < bossCount; ++seen)
                if (bosses[seen] == actor) { duplicate = true; break; }
            if (!duplicate && bossCount < kMaxActors) bosses[bossCount++] = actor;
        }
    }
    bool called = false;
    for (unsigned index = 0; index < bossCount; ++index) {
        // A native death can remove actors or leave the scene. Snapshotting
        // the loop must not turn a removed actor into another contact call.
        if (field<uintptr_t>(layer,0x7d4)!=game ||
            field<uint32_t>(game,kGameEpochOffset)!=epoch || field<int>(game,8)!=1 ||
            field<uintptr_t>(game,kLocalActorOffset)!=local ||
            field<uintptr_t>(game,kArbitratorOffset)!=local) break;
        if (!registeredBoss(game,bosses[index])) continue;
        Listener listener{kListenerVTable, game};
        contact(&listener, reinterpret_cast<void*>(bosses[index]));
        ++diagnostics().calls;
        called = true;
    }
    scene.calling = false;
    return called;
}

}  // namespace qqt_competitive_boss_contact
