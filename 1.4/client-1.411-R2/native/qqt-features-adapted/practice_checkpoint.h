#pragma once
// Practice adventure checkpoint: one fixed 128-byte record, bounded decode,
// atomic replace, and a single-object restore transaction (local player only).
//
// Why this is not a heap snapshot: the legacy WIP copied whole heap blocks with
// memcpy, which wrote stale internal pointers and container contents back into
// live objects. Here every byte is a named scalar that the engine adapter
// writes through a value setter, so no address, container or string is stored.
//
// Scope (see docs/qa/practice-checkpoint-20261030.md):
//   restores  : local player x/y/vx/vy, hit points (through the native setter)
//   anchors   : map, level, rule, session, epoch, player handle, game tick
//   refuses   : any scene/session/level/map mismatch, dead<->alive transitions,
//               mismatched player id, expired or future-dated files
//   not covered: monsters, bubbles, items, stage/wave counters, RNG, engine
//               object lifecycle and container rebuild. A complete checkpoint
//               is NOT implemented here: the native record/replay interfaces
//               are a static finding only, not a verified substitute.
//
// Transaction rule: the adapter may write before it reports failure, and a
// post-write read may fail. Both cases attempt a rollback and verify it; a
// report never assumes "returned false" means "zero writes".
#include <cstdint>
#include <cstring>

namespace qqt_practice_checkpoint {

constexpr uint32_t kMagic = 0x50435150u;  // 'P','Q','C','P'
constexpr uint16_t kVersion = 1;
constexpr unsigned kFileBytes = 128;
constexpr unsigned kPayloadOffset = 16;
constexpr unsigned kMaxPath = 260;  // MAX_PATH; this header stays OS independent
constexpr uint32_t kMaxCoordinate = 100000;  // game-space units
constexpr uint32_t kMaxVelocity = 5000;

enum class Refusal : uint16_t {
    Ok = 0,
    BadMagic, BadVersion, BadSize, BadCrc, BadPadding, BadRecord,
    NotPracticeScene, ForeignSession, ForeignEpoch, PlayerChanged,
    ForeignMap, ForeignLevel, ForeignRule, PlayerIdChanged,
    StaleTick, Expired, ClockSkew, PlayerDead, UnsupportedState,
    TargetRejected, ApplyRefused, VerifyMismatch, StateUnconfirmed, RollbackFailed,
    AdapterIncomplete,
    BadName, PathRefused, IoError,
    ConfigDisabled, HotkeyInvalid, HotkeyConflict, SlotInvalid,
};

inline const char* describe(Refusal value) {
    switch (value) {
    case Refusal::Ok: return "ok";
    case Refusal::BadMagic: return "bad magic";
    case Refusal::BadVersion: return "unsupported version";
    case Refusal::BadSize: return "bad file size";
    case Refusal::BadCrc: return "crc mismatch";
    case Refusal::BadPadding: return "non-zero reserved bytes";
    case Refusal::BadRecord: return "bad record";
    case Refusal::NotPracticeScene: return "not a practice scene";
    case Refusal::ForeignSession: return "checkpoint belongs to another session";
    case Refusal::ForeignEpoch: return "checkpoint belongs to another round";
    case Refusal::PlayerChanged: return "local player object changed";
    case Refusal::ForeignMap: return "checkpoint belongs to another map";
    case Refusal::ForeignLevel: return "checkpoint belongs to another level";
    case Refusal::ForeignRule: return "checkpoint belongs to another rule";
    case Refusal::PlayerIdChanged: return "player id mismatch";
    case Refusal::StaleTick: return "checkpoint tick is not in the past";
    case Refusal::Expired: return "checkpoint expired";
    case Refusal::ClockSkew: return "checkpoint timestamp in the future";
    case Refusal::PlayerDead: return "current player is dead, revive path unknown";
    case Refusal::UnsupportedState: return "checkpoint holds a dead player";
    case Refusal::TargetRejected: return "target preflight rejected";
    case Refusal::ApplyRefused: return "write refused and state restored";
    case Refusal::VerifyMismatch: return "value did not land, previous state restored";
    case Refusal::StateUnconfirmed: return "write unreadable, previous state restored";
    case Refusal::RollbackFailed: return "rollback unverified, state may be dirty";
    case Refusal::AdapterIncomplete: return "adapter incomplete";
    case Refusal::BadName: return "bad file name";
    case Refusal::PathRefused: return "save root refused";
    case Refusal::IoError: return "file io error";
    case Refusal::ConfigDisabled: return "checkpoint disabled by config";
    case Refusal::HotkeyInvalid: return "invalid hotkey";
    case Refusal::HotkeyConflict: return "save and restore hotkeys collide";
    case Refusal::SlotInvalid: return "invalid slot";
    }
    return "unknown";
}

// Only the values the adapter can read and write through a verified path.
struct PlayerState {
    uint16_t id = 0;
    uint16_t hitPoints = 0;
    uint16_t maxHitPoints = 0;
    uint8_t alive = 0;
    uint8_t team = 0;
    float x = 0, y = 0, vx = 0, vy = 0;
};

struct Anchor {
    uint32_t mapId = 0;
    uint16_t level = 0;
    uint16_t rule = 0;
    uint64_t sessionId = 0;
    uint32_t epoch = 0;
    uint32_t gameTick = 0;
    uint32_t playerHandle = 0;
    uint32_t savedAtUnix = 0;
};

struct Record { Anchor anchor; PlayerState player; };

// Mixing helper only. It does NOT make a session unique: the caller must pass a
// scene generation that can never repeat inside the process lifetime (for
// example a counter bumped on every scene constructor). A pointer plus a
// millisecond timestamp is not sufficient evidence of uniqueness.
inline uint64_t makeSessionId(uint32_t generation, uint32_t epoch, uint32_t sceneOrdinal) {
    const uint32_t words[3] = {generation, epoch, sceneOrdinal};
    uint64_t value = 0xcbf29ce484222325ull;
    for (uint32_t word : words) {
        for (int byte = 0; byte < 4; ++byte)
            value = (value ^ ((word >> (byte * 8)) & 0xffu)) * 0x100000001b3ull;
    }
    return value ? value : 1;
}

inline uint32_t crc32(const void* data, unsigned size) {
    const auto* bytes = static_cast<const unsigned char*>(data);
    uint32_t value = 0xffffffffu;
    for (unsigned i = 0; i < size; ++i) {
        value ^= bytes[i];
        for (int bit = 0; bit < 8; ++bit) value = (value & 1) ? (0xedb88320u ^ (value >> 1)) : (value >> 1);
    }
    return value ^ 0xffffffffu;
}

inline bool boundedFloat(float value, uint32_t limit) {
    return value == value && value <= static_cast<float>(limit) && value >= -static_cast<float>(limit);
}

inline Refusal validate(const Record& record) {
    const auto& a = record.anchor;
    const auto& p = record.player;
    if (!a.mapId || a.mapId > 65535) return Refusal::BadRecord;
    if (a.level < 1 || a.level > 40) return Refusal::BadRecord;
    if (a.rule > 8 && a.rule != 13) return Refusal::BadRecord;
    if (!a.sessionId || !a.playerHandle) return Refusal::BadRecord;
    if (!p.id || p.id >= 20000) return Refusal::BadRecord;  // players are <20000
    if (p.alive > 1 || p.team > 4) return Refusal::BadRecord;
    if (p.maxHitPoints && p.hitPoints > p.maxHitPoints) return Refusal::BadRecord;
    if (!p.alive && p.hitPoints) return Refusal::BadRecord;
    if (!boundedFloat(p.x, kMaxCoordinate) || !boundedFloat(p.y, kMaxCoordinate) ||
        !boundedFloat(p.vx, kMaxVelocity) || !boundedFloat(p.vy, kMaxVelocity))
        return Refusal::BadRecord;
    return Refusal::Ok;
}

namespace detail {
inline void put16(unsigned char* at, uint16_t value) { std::memcpy(at, &value, 2); }
inline void put32(unsigned char* at, uint32_t value) { std::memcpy(at, &value, 4); }
inline void put64(unsigned char* at, uint64_t value) { std::memcpy(at, &value, 8); }
inline void putFloat(unsigned char* at, float value) { std::memcpy(at, &value, 4); }
inline uint16_t get16(const unsigned char* at) { uint16_t value; std::memcpy(&value, at, 2); return value; }
inline uint32_t get32(const unsigned char* at) { uint32_t value; std::memcpy(&value, at, 4); return value; }
inline uint64_t get64(const unsigned char* at) { uint64_t value; std::memcpy(&value, at, 8); return value; }
inline float getFloat(const unsigned char* at) { float value; std::memcpy(&value, at, 4); return value; }
inline bool allZero(const unsigned char* at, unsigned size) {
    for (unsigned i = 0; i < size; ++i) if (at[i]) return false;
    return true;
}
}  // namespace detail

inline Refusal encode(const Record& record, unsigned char (&out)[kFileBytes]) {
    Refusal code = validate(record);
    if (code != Refusal::Ok) return code;
    std::memset(out, 0, kFileBytes);
    detail::put32(out + 0, kMagic);
    detail::put16(out + 4, kVersion);
    detail::put16(out + 6, kFileBytes);
    const auto& a = record.anchor;
    const auto& p = record.player;
    detail::put32(out + 16, a.mapId);
    detail::put16(out + 20, a.level);
    detail::put16(out + 22, a.rule);
    detail::put64(out + 24, a.sessionId);
    detail::put32(out + 32, a.epoch);
    detail::put32(out + 36, a.gameTick);
    detail::put32(out + 40, a.playerHandle);
    detail::put32(out + 44, a.savedAtUnix);
    detail::put16(out + 48, p.id);
    detail::put16(out + 50, p.hitPoints);
    detail::put16(out + 52, p.maxHitPoints);
    out[54] = p.alive;
    out[55] = p.team;
    detail::putFloat(out + 56, p.x);
    detail::putFloat(out + 60, p.y);
    detail::putFloat(out + 64, p.vx);
    detail::putFloat(out + 68, p.vy);
    detail::put32(out + 8, crc32(out + kPayloadOffset, kFileBytes - kPayloadOffset));
    return Refusal::Ok;
}

inline Refusal decode(const unsigned char* data, unsigned size, Record& out) {
    out = Record{};
    if (!data || size < 4) return Refusal::BadSize;
    if (detail::get32(data) != kMagic) return Refusal::BadMagic;
    if (size != kFileBytes) return Refusal::BadSize;
    if (detail::get16(data + 4) != kVersion) return Refusal::BadVersion;
    if (detail::get16(data + 6) != kFileBytes) return Refusal::BadSize;
    if (!detail::allZero(data + 72, kFileBytes - 72)) return Refusal::BadPadding;
    if (crc32(data + kPayloadOffset, kFileBytes - kPayloadOffset) != detail::get32(data + 8))
        return Refusal::BadCrc;
    Record next;
    next.anchor.mapId = detail::get32(data + 16);
    next.anchor.level = detail::get16(data + 20);
    next.anchor.rule = detail::get16(data + 22);
    next.anchor.sessionId = detail::get64(data + 24);
    next.anchor.epoch = detail::get32(data + 32);
    next.anchor.gameTick = detail::get32(data + 36);
    next.anchor.playerHandle = detail::get32(data + 40);
    next.anchor.savedAtUnix = detail::get32(data + 44);
    next.player.id = detail::get16(data + 48);
    next.player.hitPoints = detail::get16(data + 50);
    next.player.maxHitPoints = detail::get16(data + 52);
    next.player.alive = data[54];
    next.player.team = data[55];
    next.player.x = detail::getFloat(data + 56);
    next.player.y = detail::getFloat(data + 60);
    next.player.vx = detail::getFloat(data + 64);
    next.player.vy = detail::getFloat(data + 68);
    const Refusal code = validate(next);
    if (code != Refusal::Ok) return code;
    out = next;
    return Refusal::Ok;
}

// ---------- identity and restore transaction ----------

struct RestorePolicy {
    uint32_t maxTickAge = 3600000;  // game ticks (ms) since the checkpoint
    uint32_t maxAgeSeconds = 3600;  // wall clock age of the file
};

struct RestoreReport {
    Refusal result = Refusal::Ok;
    bool applied = false;      // a write is believed to have reached the object
    bool confirmed = false;    // the post-write read succeeded
    bool rolledBack = false;   // previous values are read back and equal
    bool verified = false;     // the object reads back exactly as saved
    bool stateMayBeDirty = false;
};

inline Refusal checkIdentity(const Record& saved, const Record& current,
                             const RestorePolicy& policy, uint32_t nowUnix) {
    if (!saved.anchor.sessionId || saved.anchor.sessionId != current.anchor.sessionId)
        return Refusal::ForeignSession;
    if (saved.anchor.epoch != current.anchor.epoch) return Refusal::ForeignEpoch;
    if (saved.anchor.playerHandle != current.anchor.playerHandle) return Refusal::PlayerChanged;
    if (saved.player.id != current.player.id) return Refusal::PlayerIdChanged;
    if (saved.anchor.mapId != current.anchor.mapId) return Refusal::ForeignMap;
    if (saved.anchor.level != current.anchor.level) return Refusal::ForeignLevel;
    if (saved.anchor.rule != current.anchor.rule) return Refusal::ForeignRule;
    if (!saved.player.alive) return Refusal::UnsupportedState;
    if (!current.player.alive) return Refusal::PlayerDead;
    if (saved.anchor.gameTick > current.anchor.gameTick) return Refusal::StaleTick;
    if (current.anchor.gameTick - saved.anchor.gameTick > policy.maxTickAge) return Refusal::Expired;
    if (saved.anchor.savedAtUnix > nowUnix) {
        if (saved.anchor.savedAtUnix - nowUnix > 60) return Refusal::ClockSkew;
    } else if (nowUnix - saved.anchor.savedAtUnix > policy.maxAgeSeconds) {
        return Refusal::Expired;
    }
    return Refusal::Ok;
}

inline bool samePlayer(const PlayerState& a, const PlayerState& b) {
    return a.id == b.id && a.hitPoints == b.hitPoints && a.maxHitPoints == b.maxHitPoints &&
        a.alive == b.alive && a.team == b.team &&
        a.x == b.x && a.y == b.y && a.vx == b.vx && a.vy == b.vy;
}

// The engine side supplies these three callbacks. capture() must read the live
// values with the same offsets used by validate()/applyPlayer().
struct Adapter {
    void* context = nullptr;
    bool (*capture)(void*, Record&) = nullptr;
    // Preflight without writing: object still alive, same class, no placement
    // or skill in flight, inventory/status bar can be refreshed afterwards.
    bool (*validate)(void*, const Record&) = nullptr;
    // Value writes only. HP must go through the native setter, not a raw field
    // store, so native bookkeeping and the HUD stay consistent. A false return
    // does not promise that nothing was written.
    bool (*applyPlayer)(void*, const PlayerState&) = nullptr;
};

inline Refusal restore(const Record& saved, const Adapter& adapter, const RestorePolicy& policy,
                       uint32_t nowUnix, RestoreReport& report) {
    report = RestoreReport{};
    if (!adapter.capture || !adapter.validate || !adapter.applyPlayer)
        return report.result = Refusal::AdapterIncomplete;
    Refusal code = validate(saved);
    if (code != Refusal::Ok) return report.result = code;
    Record current;
    if (!adapter.capture(adapter.context, current)) return report.result = Refusal::NotPracticeScene;
    code = checkIdentity(saved, current, policy, nowUnix);
    if (code != Refusal::Ok) return report.result = code;
    if (!adapter.validate(adapter.context, saved)) return report.result = Refusal::TargetRejected;

    const bool reported = adapter.applyPlayer(adapter.context, saved.player);
    Record after;
    const bool captured = adapter.capture(adapter.context, after);
    report.confirmed = captured;
    // Loading an unchanged checkpoint is a valid idempotent restore.
    if (captured && reported && samePlayer(after.player, saved.player)) {
        report.applied = !samePlayer(after.player, current.player);
        report.verified = true;
        return report.result = Refusal::Ok;
    }
    if (captured && samePlayer(after.player, current.player)) {
        // Nothing changed: either the write refused cleanly or it was a no-op.
        report.applied = false;
        if (reported) return report.result = Refusal::VerifyMismatch;
        return report.result = Refusal::ApplyRefused;
    }
    // The write may have landed partially, reported success without the saved
    // values, or left the object unreadable. Roll the captured values back and
    // verify the rollback by reading again; a true return is not enough.
    report.applied = true;
    if (adapter.applyPlayer(adapter.context, current.player)) {
        Record restored;
        if (adapter.capture(adapter.context, restored) && samePlayer(restored.player, current.player)) {
            report.rolledBack = true;
            report.stateMayBeDirty = false;
            if (!captured) return report.result = Refusal::StateUnconfirmed;
            return report.result = reported ? Refusal::VerifyMismatch : Refusal::ApplyRefused;
        }
    }
    report.stateMayBeDirty = true;
    return report.result = Refusal::RollbackFailed;
}

// ---------- configuration ----------

struct Config {
    bool enabled = true;
    bool probe = false;         // optional evidence line; never writes state
    bool autoSelfTest = false;  // intrusive; must stay off unless explicitly asked
    unsigned slot = 1;
    uint32_t saveVk = 0x74;     // F5
    uint32_t restoreVk = 0x78;  // F9
};

inline bool parseHotkey(const char* text, uint32_t& vk) {
    if (!text || !*text) return false;
    if (text[0] == '0' && (text[1] == 'x' || text[1] == 'X')) {
        uint32_t value = 0;
        bool any = false;
        for (const char* at = text + 2; *at; ++at) {
            uint32_t digit = 0;
            if (*at >= '0' && *at <= '9') digit = static_cast<uint32_t>(*at - '0');
            else if (*at >= 'a' && *at <= 'f') digit = 10u + static_cast<uint32_t>(*at - 'a');
            else if (*at >= 'A' && *at <= 'F') digit = 10u + static_cast<uint32_t>(*at - 'A');
            else return false;
            value = value * 16 + digit;
            if (value > 0xff) return false;
            any = true;
        }
        if (!any || !value) return false;
        vk = value;
        return true;
    }
    char upper[8] = {};
    unsigned length = 0;
    for (const char* at = text; *at; ++at) {
        if (length + 1 >= sizeof(upper)) return false;
        upper[length++] = static_cast<char>(*at >= 'a' && *at <= 'z' ? *at - 32 : *at);
    }
    if (length == 1) {
        if ((upper[0] >= 'A' && upper[0] <= 'Z') || (upper[0] >= '0' && upper[0] <= '9')) {
            vk = static_cast<uint32_t>(upper[0]);
            return true;
        }
        return false;
    }
    if (upper[0] == 'F' && length <= 3) {
        unsigned number = 0;
        for (unsigned i = 1; i < length; ++i) {
            if (upper[i] < '0' || upper[i] > '9') return false;
            number = number * 10 + static_cast<unsigned>(upper[i] - '0');
        }
        if (number < 1 || number > 24) return false;
        vk = 0x70u + number - 1;
        return true;
    }
    static const struct { const char* name; uint32_t code; } named[] = {
        {"SPACE", 0x20}, {"ENTER", 0x0d}, {"TAB", 0x09}, {"HOME", 0x24},
        {"END", 0x23}, {"INSERT", 0x2d}, {"DELETE", 0x2e},
    };
    for (const auto& entry : named)
        if (!std::strcmp(upper, entry.name)) { vk = entry.code; return true; }
    return false;
}

inline Refusal validateConfig(const Config& config) {
    if (!config.enabled) return Refusal::ConfigDisabled;
    if (config.slot < 1 || config.slot > 9) return Refusal::SlotInvalid;
    if (!config.saveVk || !config.restoreVk || config.saveVk > 0xff || config.restoreVk > 0xff)
        return Refusal::HotkeyInvalid;
    if (config.saveVk == config.restoreVk) return Refusal::HotkeyConflict;
    return Refusal::Ok;
}

// ---------- file store ----------

// Handle based so the write, its flush and its close happen on one handle, and
// so a second process cannot share the temporary file.
struct FileOps {
    void* context = nullptr;
    void* (*createExclusive)(void*, const wchar_t* path) = nullptr;
    bool (*writeAll)(void*, void* file, const void* data, unsigned size) = nullptr;
    bool (*flush)(void*, void* file) = nullptr;
    bool (*close)(void*, void* file) = nullptr;
    bool (*replaceFile)(void*, const wchar_t* source, const wchar_t* target) = nullptr;
    bool (*deleteFile)(void*, const wchar_t* path) = nullptr;
    bool (*readFile)(void*, const wchar_t* path, void* data, unsigned capacity, unsigned& size) = nullptr;
};

bool defaultFileOps(FileOps& ops);
// The caller passes the client's own practice save root. It must be absolute,
// contain no "..", and have no reparse point in its existing prefix. Path words
// such as "account" are not used as a stand-in for the install boundary.
bool resolveSaveRoot(const wchar_t* requested, wchar_t (&resolved)[kMaxPath]);
Refusal storeBytes(const FileOps& ops, const wchar_t* root, const wchar_t* name,
                   const unsigned char* bytes, unsigned size);
Refusal store(const FileOps& ops, const wchar_t* root, const wchar_t* name, const Record& record);
Refusal load(const FileOps& ops, const wchar_t* root, const wchar_t* name, Record& record);

// No account, player or uin text ever enters a checkpoint path.
inline bool composeSlotName(unsigned slot, wchar_t (&name)[32]) {
    if (slot < 1 || slot > 9) return false;
    const wchar_t pattern[] = L"practice-slot1.qcpt";
    for (unsigned i = 0; i < sizeof(pattern) / sizeof(pattern[0]); ++i) name[i] = pattern[i];
    name[13] = static_cast<wchar_t>(L'0' + slot);
    return true;
}

}  // namespace qqt_practice_checkpoint
