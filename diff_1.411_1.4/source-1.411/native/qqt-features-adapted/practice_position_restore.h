#pragma once
// Local-adventure practice "position restore" (new mode, next to the full F9
// checkpoint). Only positions are written: the local player plus every monster
// that is *still alive*. Bubbles, skills/cooldowns, ground effects, HP/stats,
// AI timers, stage counters and RNG are never read back and never rewritten.
// The new mode cannot re-simulate anything, so a branch that used it must not
// export a data recording: recordingAllowed() is the backend gate, the UI may
// only mirror it.
//
// ABI parity (Root's 2026-11-05 static read of the same Client.exe):
//   0x5ad5e1 SetCell(this actor, short row, short col), __thiscall ret 8:
//       validates row/col against scene+0x3b7c / scene+0x3b78 and writes only
//       actor+0x470 / actor+0x472. It does NOT update the occupancy grid.
//   0x5ad322 SetPosition(this actor, float first, float second), __thiscall ret 8:
//       writes actor+0x338/+0x33c, preserves the previous coords at
//       actor+0x3a8/+0x3ac, and syncs the +0x404 / +0x318 sprites. It also
//       calls scene 0x40a66e -> 0x534ad0; Root's current read is a dead-actor
//       ID lookup, not an occupancy/index update. The real occupancy source is
//       still under Root verification, so this header does not assume that
//       SetPosition updates the scene grid.
// The order below is kept the same as the existing native auto-revive:
// SetCell first (target cell fields, bounds), then SetPosition (floats+sprite).
// Writing actor+0x338/+0x33c directly is still forbidden because it would skip
// the native sprite/pose path.
// Consequence: cellState() is a pre-check. Post-write grid consistency can only
// be verified through the optional gridIndexed() callback when Root has proven
// a real index/occupancy source. When that callback is absent the result reports
// gridVerified = 0 ("unproven"), never "verified".
//
// Fixed-size, bounded, no scan: one player record and at most kMaxMonsters
// monster records. Missing/dead/replaced actors are skipped, never recreated.
// The monster capacity equals the audited native actor-container bound (256),
// not the 64 Hz NPC tick rate. A larger living population is refused with
// MonsterOverflow instead of being silently truncated.
#include <cstdint>
#include <cstring>
#include <cstdio>

namespace qqt_practice_position_restore {

constexpr float kCellSize = 40.0f;          // engine half-step is 20 (same as revive)
constexpr float kPositionTolerance = 0.51f; // sub-cell float must survive
constexpr unsigned kMaxMonsters = 256;      // audited native actor-container bound
constexpr unsigned kMaxListActors = 256;    // same bound for the caller's list
constexpr unsigned kMaxReason = 96;

enum class Refusal : int {
    Ok = 0,
    NotInstalled,
    NotPractice,
    OnlineOrReplay,
    FullCheckpointBusy,
    GuardRejected,
    NoSnapshot,
    SnapshotCorrupt,
    MonsterScopeMismatch,
    MonsterUnavailable,
    MonsterOverflow,
    StaleScene,
    StaleSession,
    MapChanged,
    PlayerChanged,
    PlayerDeadAtSave,
    PlayerDeadNow,
    TargetOutOfBounds,
    TargetBlocked,
    TargetOccupancyUnknown,
    ApplyRefused,
    VerifyMismatch,
    RollbackFailed,
    RecordingBlocked,
    SlotBusy,
};

inline const char* describe(Refusal value) {
    switch (value) {
    case Refusal::Ok: return "ok";
    case Refusal::NotInstalled: return "position restore not installed";
    case Refusal::NotPractice: return "not a local practice scene";
    case Refusal::OnlineOrReplay: return "online or replay is active";
    case Refusal::FullCheckpointBusy: return "full checkpoint is busy";
    case Refusal::GuardRejected: return "guard rejected";
    case Refusal::NoSnapshot: return "no position snapshot";
    case Refusal::SnapshotCorrupt: return "position snapshot corrupt";
    case Refusal::MonsterScopeMismatch: return "snapshot monster scope differs";
    case Refusal::MonsterUnavailable: return "monster callbacks missing";
    case Refusal::MonsterOverflow: return "living monster count exceeds capacity";
    case Refusal::StaleScene: return "scene generation changed";
    case Refusal::StaleSession: return "session generation changed";
    case Refusal::MapChanged: return "map changed";
    case Refusal::PlayerChanged: return "local player object changed";
    case Refusal::PlayerDeadAtSave: return "snapshot was taken while dead";
    case Refusal::PlayerDeadNow: return "player is dead now";
    case Refusal::TargetOutOfBounds: return "target cell out of bounds";
    case Refusal::TargetBlocked: return "target cell is occupied";
    case Refusal::TargetOccupancyUnknown: return "target occupancy unknown";
    case Refusal::ApplyRefused: return "native apply failed";
    case Refusal::VerifyMismatch: return "apply verification failed";
    case Refusal::RollbackFailed: return "rollback failed";
    case Refusal::RecordingBlocked: return "recording blocked by position restore";
    case Refusal::SlotBusy: return "restore already running";
    }
    return "unknown";
}

// ---------------------------------------------------------------------------
// Native surface. The caller (features.cpp) fills only what it has proven;
// every field is a function pointer so this header never hard-codes an RVA.
// ---------------------------------------------------------------------------
struct Callbacks {
    // Scene identity / lifecycle. Values must come from the real lifecycle,
    // not from stable addresses or hand-filled constants.
    void*    (*game)();
    void*    (*localPlayer)(void* game);
    uint32_t (*sceneGeneration)();
    uint32_t (*sessionGeneration)();
    uint32_t (*mapId)(void* game);
    // Guard: return Refusal::Ok only for a writable local practice scene
    // (not online, not replaying, not inside a full checkpoint restore).
    Refusal  (*guard)();
    // Reads.
    bool     (*readPosition)(void* actor, float* first, float* second);
    bool     (*actorAlive)(void* actor);
    uint32_t (*actorId)(void* actor);
    void*    (*actorById)(void* game, uint32_t id);
    int      (*actorKind)(void* actor);   // 1 = local player, 2 = monster, 0 = other
    // Occupancy of a real cell, ignoring the actor being moved. Returns
    // 0 free, 1 occupied (bubble/obstacle/other actor), 2 out of bounds,
    // -1 unknown. Unknown or occupied is always a refusal; nothing is deleted.
    int      (*cellState)(void* game, int row, int col, void* ignoreActor);
    // Apply, using the existing native call sites (0x5ad5e1 / 0x5ad322).
    // setPosition MUST be the real 0x5ad322 so the scene index update and
    // sprite sync happen; a hand-written float store is not acceptable.
    void     (*setCell)(void* actor, short row, short col);
    void     (*setPosition)(void* actor, float first, float second);
    // Optional post-write check of the real scene index/occupancy: true when
    // the actor is indexed at (row, col). Only wire it after Root proves the
    // real source; do not back it with 0x40a66e (currently read as a dead-actor
    // ID lookup) or with the floats just written.
    bool     (*gridIndexed)(void* actor, int row, int col);
    // Monster enumeration for save only. Returns the number written to out[],
    // bounded by cap; may include dead monsters (filtered here).
    unsigned (*listActors)(void* game, void** out, unsigned cap);
    // Diagnostics sink, optional. Must not contain accounts or names.
    void     (*trace)(const char* line);
};

// The actor pointer is kept as an identity token only: it must still match
// the pointer resolved from the same id inside the same scene generation.
// That rejects "id reused by a newly spawned monster at a new address" and
// also the reverse (same address, different id/kind).
struct MonsterSample {
    void* actor;
    uint32_t id;
    int kind;
    float first, second;
};

struct Snapshot {
    bool valid;
    bool includeMonsters;
    uint32_t sceneGeneration;
    uint32_t sessionGeneration;
    uint32_t map;
    uint32_t playerId;
    float first, second;
    unsigned monsters;
    MonsterSample samples[kMaxMonsters];
};

struct Result {
    Refusal code;
    int applied;        // actors actually moved (player counts as 1)
    int skipped;        // monsters skipped (missing/dead/blocked)
    int replaced;       // monsters whose id no longer maps to the captured actor
    int gridVerified;   // 1 = scene index confirmed, 0 = no callback, -1 = mismatch
    int row, col;       // player target cell when code == Ok
};

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------
namespace detail {
struct State {
    Callbacks cb{};
    bool installed = false;
    bool restoring = false;
    Snapshot snapshot{};
    bool recordingPoisoned = false;
    uint32_t poisonedGeneration = 0;
    uint32_t poisonedSession = 0;
    unsigned saves = 0, restores = 0, refusals = 0;
    int lastCode = 0;
};
inline State& state() {
    static State value;
    return value;
}
inline void trace(const char* line) {
    State& s = state();
    if (s.cb.trace && line) s.cb.trace(line);
}
inline bool monsterReady(const Callbacks& cb) {
    return cb.listActors && cb.actorById && cb.actorId && cb.actorAlive && cb.actorKind;
}
inline bool coreReady(const Callbacks& cb) {
    return cb.game && cb.localPlayer && cb.sceneGeneration && cb.sessionGeneration &&
           cb.mapId && cb.guard && cb.readPosition && cb.actorAlive && cb.actorId &&
           cb.cellState && cb.setCell && cb.setPosition;
}
inline int cellOf(float value) {
    return static_cast<int>(value / kCellSize);
}
inline int occupancy(const State& s, void* game, int row, int col, void* ignore) {
    if (!s.cb.cellState) return -1;
    return s.cb.cellState(game, row, col, ignore);
}
inline bool closeEnough(float actual, float expected) {
    const float delta = actual - expected;
    return (delta < 0 ? -delta : delta) <= kPositionTolerance;
}
inline Result fail(Refusal code, const char* why = nullptr) {
    State& s = state();
    s.refusals++;
    s.lastCode = static_cast<int>(code);
    Result result{code, 0, 0, 0, 0, 0, 0};
    if (why) {
        char line[kMaxReason];
        std::snprintf(line, sizeof(line), "position_restore refuse %d: %s\n", s.lastCode, why);
        trace(line);
    }
    return result;
}
// Roll one actor back to its previous position. Used only when the forward
// write failed verification; never used to "fix" a refusal.
inline bool rollbackActor(const State& s, void* actor, int row, int col,
                          float first, float second) {
    if (!actor) return false;
    s.cb.setCell(actor, static_cast<short>(row), static_cast<short>(col));
    s.cb.setPosition(actor, first, second);
    float backFirst = 0, backSecond = 0;
    if (!s.cb.readPosition(actor, &backFirst, &backSecond)) return false;
    return closeEnough(backFirst, first) && closeEnough(backSecond, second);
}
}  // namespace detail

// ---------------------------------------------------------------------------
// Lifecycle
// ---------------------------------------------------------------------------
inline bool install(const Callbacks& cb) {
    detail::State& s = detail::state();
    if (!detail::coreReady(cb)) {
        s.installed = false;
        s.lastCode = static_cast<int>(Refusal::NotInstalled);
        return false;
    }
    s.cb = cb;
    s.installed = true;
    s.snapshot = Snapshot{};
    // Install is a one-time module initialization at startup, before any
    // restore can poison the gate. Runtime clearing stays with
    // noteFullCheckpointRestored() / noteSceneRebuilt().
    s.recordingPoisoned = false;
    s.restoring = false;
    s.lastCode = 0;
    return true;
}

inline void uninstall() {
    detail::State& s = detail::state();
    s.installed = false;
    s.snapshot = Snapshot{};
    s.restoring = false;
    s.cb = Callbacks{};
}

inline bool installed() { return detail::state().installed; }

// Clear the position slot (scene/session/ownership change, exit to lobby).
inline void clear(const char* reason) {
    detail::State& s = detail::state();
    if (s.snapshot.valid) {
        char line[kMaxReason];
        std::snprintf(line, sizeof(line), "position_restore clear: %s\n", reason ? reason : "");
        detail::trace(line);
    }
    s.snapshot = Snapshot{};
}

inline bool hasSnapshot() {
    const detail::State& s = detail::state();
    return s.installed && s.snapshot.valid;
}

inline Snapshot info() { return detail::state().snapshot; }

// ---------------------------------------------------------------------------
// Recording gate. Set by a real position write, cleared only by a successful
// full checkpoint restore or by a genuinely new scene generation. The export
// code paths (RNP/QBV/record save) must consult this; disabling a button is
// not enough.
// ---------------------------------------------------------------------------
inline bool recordingAllowed() { return !detail::state().recordingPoisoned; }

inline bool recordingBlockedReason(char* out, unsigned size) {
    const detail::State& s = detail::state();
    if (!s.recordingPoisoned) {
        if (out && size) out[0] = 0;
        return false;
    }
    if (out && size) {
        std::snprintf(out, size,
                      "position restore used (scene %u session %u); a full restore "
                      "or a new scene is required before recording",
                      s.poisonedGeneration, s.poisonedSession);
    }
    return true;
}

inline void noteFullCheckpointRestored() {
    detail::State& s = detail::state();
    s.recordingPoisoned = false;
    s.poisonedGeneration = s.poisonedSession = 0;
    detail::trace("position_restore recording re-enabled by full checkpoint\n");
}

inline void noteSceneRebuilt(uint32_t generation, uint32_t session) {
    detail::State& s = detail::state();
    // A new scene means a new, complete history: recording may resume. A stale
    // repeat of the same generation must not clear the gate.
    if (generation == s.poisonedGeneration && session == s.poisonedSession) return;
    s.recordingPoisoned = false;
    s.poisonedGeneration = s.poisonedSession = 0;
    if (s.snapshot.valid &&
        (s.snapshot.sceneGeneration != generation || s.snapshot.sessionGeneration != session))
        s.snapshot = Snapshot{};
}

// ---------------------------------------------------------------------------
// Save
// ---------------------------------------------------------------------------
inline Result save(bool includeMonsters) {
    using namespace detail;
    State& s = state();
    if (!s.installed) return fail(Refusal::NotInstalled);
    if (s.restoring) return fail(Refusal::SlotBusy);
    const Refusal guard = s.cb.guard();
    if (guard != Refusal::Ok) return fail(guard, "save guard");
    void* game = s.cb.game();
    if (!game) return fail(Refusal::NotPractice, "no game");
    void* player = s.cb.localPlayer(game);
    if (!player) return fail(Refusal::NotPractice, "no player");
    if (s.cb.actorKind && s.cb.actorKind(player) != 1)
        return fail(Refusal::PlayerChanged, "player kind");
    if (!s.cb.actorAlive(player)) return fail(Refusal::PlayerDeadAtSave);

    Snapshot next{};
    next.valid = true;
    next.includeMonsters = includeMonsters;
    next.sceneGeneration = s.cb.sceneGeneration();
    next.sessionGeneration = s.cb.sessionGeneration();
    next.map = s.cb.mapId(game);
    next.playerId = s.cb.actorId(player);
    if (!s.cb.readPosition(player, &next.first, &next.second))
        return fail(Refusal::PlayerChanged, "read position");
    if (!(next.first > -1e6f && next.first < 1e6f && next.second > -1e6f && next.second < 1e6f))
        return fail(Refusal::TargetOutOfBounds, "position out of range");

    if (includeMonsters) {
        if (!monsterReady(s.cb)) return fail(Refusal::MonsterUnavailable);
        void* actors[kMaxListActors];
        const unsigned count = s.cb.listActors(game, actors, kMaxListActors);
        // listActors() must report the true count and fill at most cap entries.
        // A larger population is refused, never silently truncated.
        if (count > kMaxListActors) return fail(Refusal::MonsterOverflow, "actor list exceeds cap");
        const unsigned bounded = count < kMaxListActors ? count : kMaxListActors;
        for (unsigned i = 0; i < bounded; ++i) {
            void* actor = actors[i];
            if (!actor) continue;
            if (s.cb.actorKind(actor) != 2) continue;
            if (!s.cb.actorAlive(actor)) continue;
            if (next.monsters >= kMaxMonsters)
                return fail(Refusal::MonsterOverflow, "living monsters exceed capacity");
            MonsterSample& sample = next.samples[next.monsters];
            sample.actor = actor;
            sample.id = s.cb.actorId(actor);
            sample.kind = s.cb.actorKind(actor);
            if (!sample.id) continue;
            if (!s.cb.readPosition(actor, &sample.first, &sample.second)) continue;
            next.monsters++;
        }
    }

    s.snapshot = next;
    s.saves++;
    s.lastCode = 0;
    char line[kMaxReason];
    std::snprintf(line, sizeof(line), "position_restore save scene=%u session=%u map=%u monsters=%u\n",
                  next.sceneGeneration, next.sessionGeneration, next.map, next.monsters);
    trace(line);
    Result result{Refusal::Ok, 1, 0, 0, 0, cellOf(next.second), cellOf(next.first)};
    return result;
}

// ---------------------------------------------------------------------------
// Restore
// ---------------------------------------------------------------------------
inline Result restore(bool includeMonsters) {
    using namespace detail;
    State& s = state();
    if (!s.installed) return fail(Refusal::NotInstalled);
    if (s.restoring) return fail(Refusal::SlotBusy);
    if (!s.snapshot.valid) return fail(Refusal::NoSnapshot);
    if (s.snapshot.includeMonsters != includeMonsters)
        return fail(Refusal::MonsterScopeMismatch, "scope differs from snapshot");
    const Refusal guard = s.cb.guard();
    if (guard != Refusal::Ok) return fail(guard, "restore guard");
    void* game = s.cb.game();
    if (!game) return fail(Refusal::NotPractice, "no game");
    // Identity first: a changed scene/session/map/player invalidates the slot.
    if (s.cb.sceneGeneration() != s.snapshot.sceneGeneration)
        return fail(Refusal::StaleScene);
    if (s.cb.sessionGeneration() != s.snapshot.sessionGeneration)
        return fail(Refusal::StaleSession);
    if (s.cb.mapId(game) != s.snapshot.map) return fail(Refusal::MapChanged);
    void* player = s.cb.localPlayer(game);
    if (!player || s.cb.actorId(player) != s.snapshot.playerId)
        return fail(Refusal::PlayerChanged);
    if (!s.cb.actorAlive(player)) return fail(Refusal::PlayerDeadNow);
    if (includeMonsters && !monsterReady(s.cb)) return fail(Refusal::MonsterUnavailable);

    const int row = cellOf(s.snapshot.second);
    const int col = cellOf(s.snapshot.first);
    if (row < 0 || col < 0) return fail(Refusal::TargetOutOfBounds);
    float currentFirst = 0, currentSecond = 0;
    if (!s.cb.readPosition(player, &currentFirst, &currentSecond))
        return fail(Refusal::PlayerChanged, "read current");
    const int currentRow = cellOf(currentSecond), currentCol = cellOf(currentFirst);
    const int occupied = occupancy(s, game, row, col, player);
    const bool sameCell = row == currentRow && col == currentCol;
    if (occupied == 2) return fail(Refusal::TargetOutOfBounds);
    if (occupied == -1) return fail(Refusal::TargetOccupancyUnknown);
    if (occupied == 1 && !sameCell) return fail(Refusal::TargetBlocked);
    if (occupied != 0 && occupied != 1) return fail(Refusal::TargetOccupancyUnknown);

    s.restoring = true;
    s.cb.setCell(player, static_cast<short>(row), static_cast<short>(col));
    s.cb.setPosition(player, s.snapshot.first, s.snapshot.second);
    float first = 0, second = 0;
    const bool read = s.cb.readPosition(player, &first, &second);
    if (!read || !closeEnough(first, s.snapshot.first) || !closeEnough(second, s.snapshot.second)) {
        const bool rolled = rollbackActor(s, player, currentRow, currentCol,
                                          currentFirst, currentSecond);
        s.restoring = false;
        return fail(rolled ? Refusal::VerifyMismatch : Refusal::RollbackFailed);
    }
    // If Root has proven a real scene index/occupancy source, verify through
    // that source; never through the floats we just wrote.
    int gridVerified = 0;
    if (s.cb.gridIndexed) {
        gridVerified = s.cb.gridIndexed(player, row, col) ? 1 : -1;
        if (gridVerified < 0) {
            const bool rolled = rollbackActor(s, player, currentRow, currentCol,
                                              currentFirst, currentSecond);
            s.restoring = false;
            return fail(rolled ? Refusal::VerifyMismatch : Refusal::RollbackFailed,
                        "scene index not updated");
        }
    }
    // A restore that actually moved the branch makes the recording history
    // incomplete from this point on.
    s.recordingPoisoned = true;
    s.poisonedGeneration = s.snapshot.sceneGeneration;
    s.poisonedSession = s.snapshot.sessionGeneration;

    int applied = 1, skipped = 0, replaced = 0;
    if (includeMonsters) {
        for (unsigned i = 0; i < s.snapshot.monsters; ++i) {
            const MonsterSample& sample = s.snapshot.samples[i];
            void* actor = s.cb.actorById(game, sample.id);
            // Missing or dead now: skip. Never recreate, never revive.
            if (!actor) {
                skipped++;
                continue;
            }
            // Dead now: skip, never revive, and do not touch its current pose.
            if (!s.cb.actorAlive(actor) || s.cb.actorKind(actor) != 2) {
                skipped++;
                continue;
            }
            // Same id must still name the captured object: a recycled id that
            // now points at a new spawn (or the reverse) is not the old actor.
            if (actor != sample.actor || s.cb.actorId(actor) != sample.id ||
                s.cb.actorKind(actor) != sample.kind) {
                replaced++;
                skipped++;
                continue;
            }
            float actorFirst = 0, actorSecond = 0;
            if (!s.cb.readPosition(actor, &actorFirst, &actorSecond)) {
                skipped++;
                continue;
            }
            const int mRow = cellOf(sample.second), mCol = cellOf(sample.first);
            const int mOccupied = occupancy(s, game, mRow, mCol, actor);
            const bool mSame = mRow == cellOf(actorSecond) && mCol == cellOf(actorFirst);
            if (mOccupied == 2 || mOccupied == -1 || (mOccupied == 1 && !mSame)) {
                // Leave the scene untouched for this monster.
                skipped++;
                continue;
            }
            s.cb.setCell(actor, static_cast<short>(mRow), static_cast<short>(mCol));
            s.cb.setPosition(actor, sample.first, sample.second);
            float backFirst = 0, backSecond = 0;
            const bool floatsOk = s.cb.readPosition(actor, &backFirst, &backSecond) &&
                closeEnough(backFirst, sample.first) && closeEnough(backSecond, sample.second);
            const bool gridOk = !s.cb.gridIndexed || s.cb.gridIndexed(actor, mRow, mCol);
            if (!floatsOk || !gridOk) {
                rollbackActor(s, actor, cellOf(actorSecond), cellOf(actorFirst),
                              actorFirst, actorSecond);
                skipped++;
                continue;
            }
            applied++;
        }
    }
    s.restoring = false;
    s.restores++;
    s.lastCode = 0;
    char line[kMaxReason];
    std::snprintf(line, sizeof(line),
                  "position_restore apply scene=%u cell=%d,%d applied=%d skipped=%d\n",
                  s.snapshot.sceneGeneration, row, col, applied, skipped);
    if (replaced) {
        char extra[kMaxReason];
        std::snprintf(extra, sizeof(extra), "position_restore replaced ids skipped=%d\n", replaced);
        trace(extra);
    }
    Result result{Refusal::Ok, applied, skipped, replaced, gridVerified, row, col};
    return result;
}

// ---------------------------------------------------------------------------
// Status for the UI (read-only, no addresses)
// ---------------------------------------------------------------------------
struct Status {
    bool installed, snapshot, recordingBlocked, monsterScope;
    unsigned saves, restores, refusals, monsters;
    int lastCode;
    uint32_t sceneGeneration, sessionGeneration, map;
};

inline Status status() {
    const detail::State& s = detail::state();
    Status out{};
    out.installed = s.installed;
    out.snapshot = s.snapshot.valid;
    out.recordingBlocked = s.recordingPoisoned;
    out.monsterScope = s.snapshot.includeMonsters;
    out.saves = s.saves;
    out.restores = s.restores;
    out.refusals = s.refusals;
    out.monsters = s.snapshot.monsters;
    out.lastCode = s.lastCode;
    out.sceneGeneration = s.snapshot.valid ? s.snapshot.sceneGeneration : s.cb.sceneGeneration ? s.cb.sceneGeneration() : 0;
    out.sessionGeneration = s.snapshot.valid ? s.snapshot.sessionGeneration : s.cb.sessionGeneration ? s.cb.sessionGeneration() : 0;
    out.map = s.snapshot.valid ? s.snapshot.map : 0;
    return out;
}

}  // namespace qqt_practice_position_restore
