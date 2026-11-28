#pragma once
// Practice adventure checkpoint package: a self-contained, bounded file that
// stores the scene's GAME_BEGIN block, the RNG seed, the live input journal
// from scene start to the saved tick, and a state hash of the live scene.
//
// Restore is not a heap copy. The adapter rebuilds the scene through the real
// native live-start factory with the same 0x5ae GAME_BEGIN, forces the same
// game+0x10 RNG seed, then replays the recorded frame deltas and local inputs
// with the native tick. Player, monsters, bubbles, field items, clock, stage
// and RNG therefore evolve through the engine's own code; the hash at the end
// is the acceptance oracle, not a claim.
//
// Evidence for the fields and addresses lives in
// docs/qa/practice-checkpoint-complete-20261031.md. This header is OS
// independent and contains no pointer, address or STL-only serialization.
#include <cstdint>
#include <cstring>
#include <vector>

namespace qqt_practice_checkpoint_v2 {

constexpr uint32_t kMagic = 0x32505150u;  // 'P','Q','P','2'
// v13 adds real adventure NPC target commits to the v12 history model.
// v12 added the pseudo-secondary player-chase target history to the runtime
// state hash (monsters path to the player's n-ms-old cell). Replay rebuilds
// that history by sampling the same game clock before each native tick, so
// v11 files (which never hashed it) are refused instead of silently failing
// the state hash after a full replay.
// v15 groups exact input/native substeps into 32 Hz journal blocks and adds
// independent monster controls. v14 remains readable with its old cadence.
// v16 records the initial flame-window policy and exact Control9 transitions.
// v14/v15 implicitly start with the previously released flame-window policy.
// v17 records the initial pseudo timing policy and exact Control10 changes.
// Older prefixes retain fixed520 and n-ms targets until verified resume.
// v18 preserves old region-close/late-flame damage semantics until a verified
// resume, then records the exact switch to the corrected rules as Control11.
constexpr uint16_t kPracticeRulesVersion = 18;
// v19 keeps the previous whole-scene contact-damage cadence for old
// journals. Fresh scenes use the shared 64 Hz world phase.
constexpr uint16_t kDamageCadenceVersion = 19;
constexpr uint16_t kVersion = kDamageCadenceVersion;
constexpr uint16_t kPseudoTimingVersion = 17;
constexpr uint16_t kFlamePolicyVersion = 16;
constexpr uint16_t kBlockVersion = 15;
constexpr uint16_t kLegacyVersion = 14;
inline bool supportedVersion(uint16_t version) {
    return version == kLegacyVersion || version == kBlockVersion ||
        version == kFlamePolicyVersion || version == kPseudoTimingVersion || version == kPracticeRulesVersion || version == kVersion;
}
constexpr unsigned kHeaderBytes = 0x660;
constexpr unsigned kBeginBytes = 0x5ae;
constexpr unsigned kMaxPayload = 0x489;       // 0x0FA4 upper bound
constexpr unsigned kMoveBytes = 0x167;        // 0x0FA2 sender buffer
constexpr unsigned kMaxActionBytes = 0x100;   // bounded local action prefix
constexpr unsigned kMaxEntries = 262144;
constexpr uint32_t kMaxFileBytes = 64u * 1024u * 1024u;
constexpr uint32_t kMaxTickDelta = 60000;
constexpr unsigned kEntryHeaderBytes = 12;
constexpr uint32_t kSchemaMove = 0x0fa2;
constexpr uint32_t kSchemaBubblePlace = 0x0fa3;
constexpr uint32_t kSchemaPickupContact = 0x0fac;
constexpr uint32_t kSchemaActiveItem = 0x0faf;
constexpr uint32_t kSchemaActiveItem2 = 0x0fb0;

// Raw input sizes at the local sender sites. These are the buffers the
// native encoder reads; a checkpoint file cannot supply a different length.
inline unsigned rawActionBytes(uint32_t schema) {
    if (schema == kSchemaBubblePlace) return 15;
    if (schema == kSchemaPickupContact || schema == kSchemaActiveItem ||
        schema == kSchemaActiveItem2) return 32;
    return 0;
}

enum class Kind : uint16_t {
    Frame = 1,        // schema = elapsed milliseconds
    LocalMove = 2,    // schema = 0x0FA2, payload = 0x167-byte sender buffer
    LocalAction = 3,  // schema = local host action, payload <= kMaxActionBytes
    Input = 4,        // 0: mask; 1: mask + buffered Space press count (two u32s)
    Control = 5,      // 6 frozen, 7 no skills, 8 bubble correction; v16 9 flame; v17 10 pseudo timing
    FrameBlock = 6,   // v15: exact {elapsed,mask,presses} triples, <=32 Hz window
};

enum class Refusal : uint16_t {
    Ok = 0,
    BadMagic, BadVersion, BadHeader, BadSize, BadCrc, BadPadding,
    BadAnchor, BadBegin, BadJournal, BadEntry, BadOrder, BadPayload,
    BadKind, BadSchema, BadTick, BadTarget, BadFlags,
    Overflow, TooManyEntries, Io, Path, HashMismatch, NotLive,
    NotPractice, GenerationMissing, OldGameReleased, FactoryNotEntered,
    ReplayClock, ReplayApply, ReplayHash, ReplayOrder, ReplayTimeout,
    PendingMoveMissing, SceneLost, UnsupportedLatency, StateUnconfirmed,
};

inline const char* describe(Refusal value) {
    switch (value) {
    case Refusal::Ok: return "ok";
    case Refusal::BadMagic: return "bad magic";
    case Refusal::BadVersion: return "bad version";
    case Refusal::BadHeader: return "bad header";
    case Refusal::BadSize: return "bad size";
    case Refusal::BadCrc: return "bad crc";
    case Refusal::BadPadding: return "non-zero padding";
    case Refusal::BadAnchor: return "bad anchor";
    case Refusal::BadBegin: return "bad GAME_BEGIN";
    case Refusal::BadJournal: return "bad journal";
    case Refusal::BadEntry: return "bad journal entry";
    case Refusal::BadOrder: return "journal order";
    case Refusal::BadPayload: return "bad payload";
    case Refusal::BadKind: return "bad entry kind";
    case Refusal::BadSchema: return "bad schema";
    case Refusal::BadTick: return "bad tick";
    case Refusal::BadTarget: return "bad target tick";
    case Refusal::BadFlags: return "bad practice flags";
    case Refusal::Overflow: return "size overflow";
    case Refusal::TooManyEntries: return "entry limit";
    case Refusal::Io: return "file io";
    case Refusal::Path: return "save root";
    case Refusal::HashMismatch: return "state hash mismatch";
    case Refusal::NotLive: return "not live";
    case Refusal::NotPractice: return "not practice";
    case Refusal::GenerationMissing: return "factory generation missing";
    case Refusal::OldGameReleased: return "old game released";
    case Refusal::FactoryNotEntered: return "factory was not entered";
    case Refusal::ReplayClock: return "replay clock mismatch";
    case Refusal::ReplayApply: return "replay apply failed";
    case Refusal::ReplayHash: return "replay hash mismatch";
    case Refusal::ReplayOrder: return "replay order mismatch";
    case Refusal::ReplayTimeout: return "replay step limit";
    case Refusal::PendingMoveMissing: return "recorded move not consumed";
    case Refusal::SceneLost: return "scene lost during restore";
    case Refusal::UnsupportedLatency: return "pseudo latency is not checkpointable";
    case Refusal::StateUnconfirmed: return "state could not be read back";
    }
    return "unknown";
}

struct Entry {
    uint32_t tick = 0;
    Kind kind = Kind::Frame;
    uint32_t schema = 0;  // Frame: elapsed ms
    std::vector<uint8_t> payload;
};

// Legacy synthetic fixtures may still supply masks. Live v10 journals also
// retain short Space transitions, so restore cannot merge them into a hold.
inline bool decodeInput(const Entry& entry, uint32_t& mask, uint32_t& presses) {
    if (entry.kind != Kind::Input) return false;
    if (entry.schema == 0 && entry.payload.size() == 4) {
        std::memcpy(&mask, entry.payload.data(), 4);
        presses = 0xffffffffu;
        return true;
    }
    if (entry.schema != 1 || entry.payload.size() != 8) return false;
    std::memcpy(&mask, entry.payload.data(), 4);
    std::memcpy(&presses, entry.payload.data() + 4, 4);
    return presses <= 64;
}

struct RuntimeState {
    // Practice post-tick state that is not part of the game object: the
    // next-stage clear timer, the cached death position and the feature flags
    // that change the native practice wrappers.
    uint32_t stageClearAgeMs = 0;
    uint16_t stageRemaining = 0;
    uint8_t stageSawMonsters = 0;
    uint8_t stageEndSignalled = 0;
    uint8_t stageReady = 0;
    uint8_t deathCached = 0;
    float deathFirst = 0;
    float deathSecond = 0;
};

struct Package {
    uint16_t formatVersion = kVersion;
    uint64_t generation = 0;
    uint32_t mapId = 0;
    uint16_t level = 0;
    uint16_t rule = 0;
    uint16_t role = 0;
    uint16_t playerId = 0;
    uint32_t startTick = 0;
    uint32_t savedTick = 0;
    uint32_t seed = 0;
    uint32_t startRng = 0;
    uint32_t startElapsed = 0;
    uint32_t startWallMs = 0;
    uint32_t constructClock = 0;
    uint32_t savedAtUnix = 0;
    uint32_t beginHash = 0;
    uint64_t stateHash = 0;
    uint64_t initialHash = 0;
    uint16_t playerHp = 0;
    uint16_t playerMaxHp = 0;
    float playerX = 0, playerY = 0;
    uint8_t practiceLevel = 20;
    uint8_t practiceRole = 0;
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
    uint8_t legacyCadence = 0; // an old prefix keeps its original NPC cadence
    uint8_t legacyFlameWindow = 0; // initial policy, not the final Control9 value
    uint8_t legacyPseudoTiming = 0; // initial policy, not the final Control10 value
    uint8_t legacyDamageCadence = 0;
    uint8_t legacyPracticeRules = 0; // initial policy, not the final Control11 value
    uint16_t latencyMs = 0;
    uint8_t inputCodes[32] = {};  // InputManager+0x4f..0x6e, no pointers
    RuntimeState runtime;
    uint8_t begin[kBeginBytes] = {};
    std::vector<Entry> entries;
};

inline bool initialLegacyFlameWindow(const Package& package) {
    return package.formatVersion == kLegacyVersion || package.formatVersion == kBlockVersion ||
        package.legacyFlameWindow != 0;
}
inline bool initialLegacyPseudoTiming(const Package& package) {
    return package.formatVersion < kPseudoTimingVersion || package.legacyPseudoTiming != 0;
}
inline bool initialLegacyDamageCadence(const Package& package) {
    return package.formatVersion < kDamageCadenceVersion || package.legacyDamageCadence != 0;
}
inline bool initialLegacyPracticeRules(const Package& package) {
    return package.formatVersion < kPracticeRulesVersion || package.legacyPracticeRules != 0;
}

inline uint32_t crc32Update(uint32_t state, const void* data, unsigned size) {
    const auto* bytes = static_cast<const unsigned char*>(data);
    for (unsigned i = 0; i < size; ++i) {
        state ^= bytes[i];
        for (int bit = 0; bit < 8; ++bit)
            state = (state & 1) ? (0xedb88320u ^ (state >> 1)) : (state >> 1);
    }
    return state;
}
inline uint32_t crc32Of(const void* data, unsigned size) {
    return crc32Update(0xffffffffu, data, size) ^ 0xffffffffu;
}

inline uint64_t hashMix(uint64_t h, const void* data, unsigned size) {
    const auto* bytes = static_cast<const unsigned char*>(data);
    for (unsigned i = 0; i < size; ++i) h = (h ^ bytes[i]) * 0x100000001b3ull;
    return h;
}
template <typename T>
inline uint64_t hashValue(uint64_t h, const T& value) {
    return hashMix(h, &value, sizeof(value));
}

// The storage cadence is independent of the native simulation cadence. Every
// original input poll, elapsed value and short Space transition survives.
// Blocks end at a 1/32-second window or an intervening recorded event; they
// are never simulated as one larger native tick.
constexpr uint32_t kJournalBlockHz = 32;
constexpr unsigned kBlockSampleBytes = 12;
constexpr unsigned kBlockMaxSamples = kMaxPayload / kBlockSampleBytes;
inline uint64_t blockOrdinal(uint32_t tick) {
    return static_cast<uint64_t>(tick) * kJournalBlockHz / 1000u;
}
inline bool blockSample(const Entry& block, size_t sample, uint32_t& elapsed,
                         uint32_t& mask, uint32_t& presses) {
    if (block.kind != Kind::FrameBlock || block.payload.empty() ||
        block.payload.size() % kBlockSampleBytes ||
        sample >= block.payload.size() / kBlockSampleBytes) return false;
    const uint8_t* at = block.payload.data() + sample * kBlockSampleBytes;
    std::memcpy(&elapsed, at, 4);
    std::memcpy(&mask, at + 4, 4);
    std::memcpy(&presses, at + 8, 4);
    return presses == 0xffffffffu || presses <= 64;
}
inline bool appendBlockSample(Entry& block, uint32_t tick, uint32_t elapsed,
                              uint32_t mask, uint32_t presses) {
    if (elapsed > 32 || tick + elapsed < tick ||
        (presses != 0xffffffffu && presses > 64)) return false;
    if (elapsed && blockOrdinal(tick) != blockOrdinal(tick + elapsed - 1)) return false;
    const bool empty = block.payload.empty();
    if (!empty && (block.kind != Kind::FrameBlock ||
        block.payload.size() % kBlockSampleBytes ||
        block.payload.size() / kBlockSampleBytes >= kBlockMaxSamples ||
        block.tick + block.schema != tick || blockOrdinal(tick) != blockOrdinal(block.tick))) return false;
    if (empty) { block.kind = Kind::FrameBlock; block.tick = tick; block.schema = 0; }
    const size_t at = block.payload.size();
    block.payload.resize(at + kBlockSampleBytes);
    std::memcpy(block.payload.data() + at, &elapsed, 4);
    std::memcpy(block.payload.data() + at + 4, &mask, 4);
    std::memcpy(block.payload.data() + at + 8, &presses, 4);
    block.schema += elapsed;
    return true;
}
inline bool validBlock(const Entry& block) {
    if (block.kind != Kind::FrameBlock || block.payload.empty() ||
        block.payload.size() % kBlockSampleBytes ||
        block.payload.size() > kMaxPayload) return false;
    uint32_t clock = block.tick;
    for (size_t n = 0; n < block.payload.size() / kBlockSampleBytes; ++n) {
        uint32_t elapsed = 0, mask = 0, presses = 0;
        if (!blockSample(block, n, elapsed, mask, presses) || elapsed > 32 ||
            clock + elapsed < clock || blockOrdinal(clock) != blockOrdinal(block.tick) ||
            (elapsed && blockOrdinal(clock + elapsed - 1) != blockOrdinal(block.tick))) return false;
        clock += elapsed;
    }
    return clock - block.tick == block.schema;
}

inline uint32_t nativeFrameCount(const Package& package) {
    uint32_t count = 0;
    for (const Entry& entry : package.entries) {
        if (entry.kind == Kind::Frame) ++count;
        else if (entry.kind == Kind::FrameBlock)
            count += static_cast<uint32_t>(entry.payload.size() / kBlockSampleBytes);
    }
    return count;
}
inline uint64_t hashBegin() { return 0xcbf29ce484222325ull; }

inline bool boundedFloat(float value) {
    return value == value && value >= -100000.0f && value <= 100000.0f;
}

// The GAME_BEGIN layout used by the client: map at +4, SpawnSeed at +8,
// ItemSeed at +0x0c, player count at +0x12, rows at +0x13 stride 0x49.
// The fields below are the ones this package validates; they are not a
// reinterpretation of the whole block.
inline Refusal validateBegin(const uint8_t begin[kBeginBytes], uint32_t mapId,
                             uint16_t playerId) {
    if (!begin || !mapId) return Refusal::BadBegin;
    uint32_t map = 0;
    std::memcpy(&map, begin + 4, 4);
    if (map != mapId) return Refusal::BadBegin;
    const unsigned count = begin[0x12];
    if (!count || count > 8) return Refusal::BadBegin;
    bool found = false;
    for (unsigned i = 0; i < count; ++i) {
        const unsigned row = 0x13 + i * 0x49;
        if (row + 0x49 > kBeginBytes) return Refusal::BadBegin;
        uint16_t id = 0;
        std::memcpy(&id, begin + row, 2);
        if (id == playerId) found = true;
    }
    return found ? Refusal::Ok : Refusal::BadBegin;
}

inline Refusal validate(const Package& pkg, bool requireSavedTickBoundary = true) {
    if (!supportedVersion(pkg.formatVersion)) return Refusal::BadVersion;
    if (!pkg.mapId || pkg.mapId > 65535) return Refusal::BadAnchor;
    if (pkg.level < 1 || pkg.level > 40) return Refusal::BadAnchor;
    if (pkg.rule > 13) return Refusal::BadAnchor;
    if (!pkg.playerId || pkg.playerId >= 20000) return Refusal::BadAnchor;
    if (!pkg.generation || !pkg.initialHash) return Refusal::BadAnchor;
    if (pkg.startTick > pkg.savedTick) return Refusal::BadTick;
    if (pkg.latencyMs > 2000) return Refusal::BadFlags;
    if (pkg.practiceLevel < 1 || pkg.practiceLevel > 40) return Refusal::BadFlags;
    if (pkg.grantItems > 1) return Refusal::BadFlags;
    if (pkg.unlockRegions > 1 || pkg.oneCross > 1 || pkg.breakHard > 1) return Refusal::BadFlags;
    if (pkg.monsterFrozen > 1 || pkg.monsterNoSkills > 1 || pkg.bubblePositionCorrection > 1 ||
        pkg.legacyCadence > 1 || pkg.legacyFlameWindow > 1 || pkg.legacyPseudoTiming > 1 ||
        pkg.legacyPracticeRules > 1 || pkg.legacyDamageCadence > 1) return Refusal::BadFlags;
    if (pkg.formatVersion == kLegacyVersion && (pkg.monsterFrozen || pkg.monsterNoSkills || pkg.bubblePositionCorrection || pkg.legacyCadence)) return Refusal::BadFlags;
    if (pkg.playerMaxHp && pkg.playerHp > pkg.playerMaxHp) return Refusal::BadAnchor;
    if (!boundedFloat(pkg.playerX) || !boundedFloat(pkg.playerY)) return Refusal::BadAnchor;
    if (pkg.runtime.stageClearAgeMs > 3600000u) return Refusal::BadFlags;
    if (pkg.runtime.stageRemaining > 256) return Refusal::BadFlags;
    if (pkg.runtime.stageSawMonsters > 1 || pkg.runtime.stageEndSignalled > 1 ||
        pkg.runtime.stageReady > 1 || pkg.runtime.deathCached > 1) return Refusal::BadFlags;
    if (!boundedFloat(pkg.runtime.deathFirst) || !boundedFloat(pkg.runtime.deathSecond))
        return Refusal::BadFlags;
    const Refusal beginCode = validateBegin(pkg.begin, pkg.mapId, pkg.playerId);
    if (beginCode != Refusal::Ok) return beginCode;
    if (pkg.beginHash != crc32Of(pkg.begin, kBeginBytes)) return Refusal::BadBegin;
    if (pkg.entries.empty()) return Refusal::BadJournal;
    if (pkg.entries.size() > kMaxEntries) return Refusal::TooManyEntries;

    uint32_t clock = pkg.startTick;
    uint32_t zeroRun = 0;
    bool anyFrame = false;
    for (size_t i = 0; i < pkg.entries.size(); ++i) {
        const Entry& entry = pkg.entries[i];
        if (entry.tick != clock) return Refusal::BadOrder;
        switch (entry.kind) {
        case Kind::Frame:
            if (!entry.payload.empty()) return Refusal::BadPayload;
            if (entry.schema > kMaxTickDelta) return Refusal::BadTick;
            if (entry.schema == 0) {
                zeroRun = zeroRun + 1;
                if (zeroRun > 8) return Refusal::BadTick;
            } else {
                zeroRun = 0;
            }
            if (clock + entry.schema < clock) return Refusal::Overflow;
            clock += entry.schema;
            anyFrame = true;
            break;
        case Kind::LocalMove:
            if (entry.schema != kSchemaMove) return Refusal::BadSchema;
            if (entry.payload.size() != kMoveBytes) return Refusal::BadPayload;
            zeroRun = 0;
            break;
        case Kind::LocalAction:
            if (entry.schema != kSchemaBubblePlace &&
                entry.schema != kSchemaPickupContact &&
                entry.schema != kSchemaActiveItem &&
                entry.schema != kSchemaActiveItem2)
                return Refusal::BadSchema;
            if (entry.payload.size() != rawActionBytes(entry.schema))
                return Refusal::BadPayload;
            zeroRun = 0;
            break;
        case Kind::Input: {
            uint32_t mask = 0, presses = 0;
            if (!decodeInput(entry, mask, presses)) return Refusal::BadPayload;
            zeroRun = 0;
            break;
        }
        case Kind::Control: {
            const unsigned maxControl = pkg.formatVersion == kLegacyVersion ? 5u :
                (pkg.formatVersion == kBlockVersion ? 8u :
                 (pkg.formatVersion == kFlamePolicyVersion ? 9u :
                  (pkg.formatVersion == kPseudoTimingVersion ? 10u : 11u)));
            if (entry.schema > maxControl || entry.payload.size() != 4) return Refusal::BadPayload;
            uint32_t value = 0;
            std::memcpy(&value, entry.payload.data(), 4);
            if (value > (entry.schema == 2 ? 2000u : 1u)) return Refusal::BadFlags;
            break;
        }
        case Kind::FrameBlock:
            if (pkg.formatVersion == kLegacyVersion || !validBlock(entry)) return Refusal::BadPayload;
            if (clock + entry.schema < clock) return Refusal::Overflow;
            clock += entry.schema;
            zeroRun = 0;
            anyFrame = true;
            break;
        default:
            return Refusal::BadKind;
        }
        if (clock > pkg.savedTick) return Refusal::BadTarget;
    }
    if (!anyFrame) return Refusal::BadJournal;
    if (requireSavedTickBoundary && clock != pkg.savedTick) return Refusal::BadTarget;
    return Refusal::Ok;
}

namespace detail {
inline void put16(unsigned char* at, uint16_t v) { std::memcpy(at, &v, 2); }
inline void put32(unsigned char* at, uint32_t v) { std::memcpy(at, &v, 4); }
inline void put64(unsigned char* at, uint64_t v) { std::memcpy(at, &v, 8); }
inline void putFloat(unsigned char* at, float v) { std::memcpy(at, &v, 4); }
inline uint16_t get16(const unsigned char* at) { uint16_t v; std::memcpy(&v, at, 2); return v; }
inline uint32_t get32(const unsigned char* at) { uint32_t v; std::memcpy(&v, at, 4); return v; }
inline uint64_t get64(const unsigned char* at) { uint64_t v; std::memcpy(&v, at, 8); return v; }
inline float getFloat(const unsigned char* at) { float v; std::memcpy(&v, at, 4); return v; }
}  // namespace detail

// One clock boundary: all same-tick local actions/moves, then the frame that
// advances the scene clock. Production replay and the offline test both use
// this walker, so the ordering contract is exercised without the game.
struct FrameStep {
    const Entry* frame = nullptr;
    const Entry* input = nullptr;
    std::vector<const Entry*> moves;
    std::vector<const Entry*> actions;
    // Journal order of all local events at this clock. Native PlayRecord
    // dispatches records in file order; moves/actions must not be reordered.
    std::vector<const Entry*> events;
    size_t eventsBeforeInput = 0;
    size_t blockIndex = static_cast<size_t>(-1);
    size_t blockOffset = 0;
    Entry blockInput;
    Entry blockFrame;
    void clearStep() {
        frame = input = nullptr; eventsBeforeInput = 0;
        moves.clear(); actions.clear(); events.clear();
    }
};

inline bool nextFrame(const Package& pkg, size_t& index, uint32_t clock, FrameStep& step) {
    step.clearStep();
    while (index < pkg.entries.size()) {
        const Entry& entry = pkg.entries[index];
        if (entry.kind == Kind::FrameBlock) {
            if (step.input) return false;
            if (step.blockIndex != index) {
                if (entry.tick != clock || !validBlock(entry)) return false;
                step.blockIndex = index; step.blockOffset = 0;
            }
            uint32_t elapsed = 0, mask = 0, presses = 0;
            if (!blockSample(entry, step.blockOffset, elapsed, mask, presses)) return false;
            step.blockInput.tick = clock;
            step.blockInput.kind = Kind::Input;
            step.blockInput.schema = presses == 0xffffffffu ? 0 : 1;
            step.blockInput.payload.resize(presses == 0xffffffffu ? 4 : 8);
            std::memcpy(step.blockInput.payload.data(), &mask, 4);
            if (presses != 0xffffffffu) std::memcpy(step.blockInput.payload.data() + 4, &presses, 4);
            step.blockFrame.tick = clock;
            step.blockFrame.kind = Kind::Frame;
            step.blockFrame.schema = elapsed;
            step.input = &step.blockInput; step.frame = &step.blockFrame;
            step.eventsBeforeInput = step.events.size();
            if (++step.blockOffset == entry.payload.size() / kBlockSampleBytes) {
                ++index; step.blockIndex = static_cast<size_t>(-1); step.blockOffset = 0;
            }
            return true;
        }
        if (entry.tick != clock) return false;
        if (entry.kind == Kind::Frame) {
            step.frame = &entry;
            ++index;
            return true;
        }
        if (entry.kind == Kind::Input) {
            if (step.input) return false;  // exactly one input mask per frame
            step.input = &entry;
            step.eventsBeforeInput = step.events.size();
        } else if (entry.kind == Kind::LocalMove) {
            step.moves.push_back(&entry);
            step.events.push_back(&entry);
        } else if (entry.kind == Kind::LocalAction || entry.kind == Kind::Control) {
            step.actions.push_back(&entry);
            step.events.push_back(&entry);
        } else return false;
        ++index;
    }
    return false;
}

inline Refusal validateReplayInputs(const Package& package) {
    bool input = false;
    for (const Entry& entry : package.entries) {
        if (entry.kind == Kind::Input) {
            if (input) return Refusal::BadJournal;
            input = true;
        } else if (entry.kind == Kind::Frame) {
            if (!input) return Refusal::BadJournal;
            input = false;
        } else if (entry.kind == Kind::FrameBlock) {
            if (input || !validBlock(entry)) return Refusal::BadJournal;
        }
    }
    return input ? Refusal::BadJournal : Refusal::Ok;
}

inline uint64_t entryBytes(const Package& pkg) {
    uint64_t total = 0;
    for (const Entry& entry : pkg.entries)
        total += kEntryHeaderBytes + entry.payload.size();
    return total;
}

// Encodes header and entries. The CRC covers the header with the CRC field
// zeroed plus every entry in order. Callers can bound the output with
// kMaxFileBytes before allocating.
inline Refusal encode(const Package& pkg, std::vector<uint8_t>& out) {
    const Refusal code = validate(pkg);
    if (code != Refusal::Ok) return code;
    const uint64_t body = entryBytes(pkg);
    const uint64_t total = kHeaderBytes + body;
    if (total > kMaxFileBytes) return Refusal::Overflow;
    out.assign(static_cast<size_t>(total), 0);
    unsigned char* h = out.data();
    detail::put32(h + 0x000, kMagic);
    detail::put16(h + 0x004, pkg.formatVersion);
    detail::put16(h + 0x006, kHeaderBytes);
    detail::put32(h + 0x008, static_cast<uint32_t>(total));
    // crc at 0x00c stays zero while hashing
    detail::put32(h + 0x010, (pkg.adventure ? 1u : 0u) | (pkg.infinite ? 2u : 0u) |
                              (pkg.bubbles ? 4u : 0u) | (pkg.grantItems ? 8u : 0u) |
                              (pkg.unlockRegions ? 16u : 0u) | (pkg.oneCross ? 32u : 0u) |
                              (pkg.breakHard ? 64u : 0u) | (pkg.monsterFrozen ? 128u : 0u) |
                              (pkg.monsterNoSkills ? 256u : 0u) | (pkg.legacyCadence ? 512u : 0u) |
                              (pkg.bubblePositionCorrection ? 1024u : 0u) |
                              (pkg.formatVersion >= kFlamePolicyVersion && pkg.legacyFlameWindow ? 2048u : 0u) |
                              (pkg.formatVersion >= kPseudoTimingVersion && pkg.legacyPseudoTiming ? 4096u : 0u) |
                              (pkg.formatVersion >= kPracticeRulesVersion && pkg.legacyPracticeRules ? 8192u : 0u) |
                              (pkg.formatVersion >= kDamageCadenceVersion && pkg.legacyDamageCadence ? 16384u : 0u));
    detail::put32(h + 0x014, pkg.mapId);
    detail::put16(h + 0x018, pkg.level);
    detail::put16(h + 0x01a, pkg.rule);
    detail::put16(h + 0x01c, pkg.role);
    detail::put16(h + 0x01e, pkg.playerId);
    detail::put64(h + 0x020, pkg.generation);
    detail::put32(h + 0x028, pkg.startTick);
    detail::put32(h + 0x02c, pkg.savedTick);
    detail::put32(h + 0x030, pkg.seed);
    detail::put32(h + 0x034, pkg.savedAtUnix);
    detail::put32(h + 0x038, pkg.beginHash);
    detail::put32(h + 0x03c, static_cast<uint32_t>(pkg.stateHash));
    detail::put32(h + 0x040, static_cast<uint32_t>(pkg.stateHash >> 32));
    detail::put32(h + 0x044, static_cast<uint32_t>(pkg.entries.size()));
    detail::put32(h + 0x048, static_cast<uint32_t>(body));
    detail::put16(h + 0x04c, pkg.playerHp);
    detail::put16(h + 0x04e, pkg.playerMaxHp);
    detail::putFloat(h + 0x050, pkg.playerX);
    detail::putFloat(h + 0x054, pkg.playerY);
    h[0x058] = pkg.practiceLevel;
    h[0x059] = pkg.practiceRole;
    h[0x05a] = pkg.adventure;
    h[0x05b] = pkg.infinite;
    h[0x05c] = pkg.bubbles;
    h[0x05d] = pkg.grantItems;
    detail::put16(h + 0x05e, pkg.latencyMs);
    std::memcpy(h + 0x060, pkg.begin, kBeginBytes);
    detail::put32(h + 0x610, pkg.runtime.stageClearAgeMs);
    detail::put16(h + 0x614, pkg.runtime.stageRemaining);
    h[0x616] = pkg.runtime.stageSawMonsters;
    h[0x617] = pkg.runtime.stageEndSignalled;
    h[0x618] = pkg.runtime.stageReady;
    h[0x619] = pkg.runtime.deathCached;
    detail::putFloat(h + 0x61c, pkg.runtime.deathFirst);
    detail::putFloat(h + 0x620, pkg.runtime.deathSecond);
    detail::put64(h + 0x628, pkg.initialHash);
    detail::put32(h + 0x630, pkg.startRng);
    detail::put32(h + 0x634, pkg.startElapsed);
    detail::put32(h + 0x638, pkg.startWallMs);
    detail::put32(h + 0x63c, pkg.constructClock);
    std::memcpy(h + 0x640, pkg.inputCodes, sizeof(pkg.inputCodes));

    size_t at = kHeaderBytes;
    for (const Entry& entry : pkg.entries) {
        detail::put32(out.data() + at + 0, entry.tick);
        detail::put16(out.data() + at + 4, static_cast<uint16_t>(entry.kind));
        detail::put16(out.data() + at + 6, static_cast<uint16_t>(entry.payload.size()));
        detail::put32(out.data() + at + 8, entry.schema);
        if (!entry.payload.empty())
            std::memcpy(out.data() + at + kEntryHeaderBytes, entry.payload.data(), entry.payload.size());
        at += kEntryHeaderBytes + entry.payload.size();
    }
    detail::put32(h + 0x00c, crc32Of(out.data(), static_cast<unsigned>(total)));
    return Refusal::Ok;
}

inline Refusal decode(const uint8_t* data, size_t size, Package& out) {
    out = Package{};
    if (!data || size < kHeaderBytes) return Refusal::BadSize;
    if (detail::get32(data + 0) != kMagic) return Refusal::BadMagic;
    const uint16_t version = detail::get16(data + 4);
    if (!supportedVersion(version)) return Refusal::BadVersion;
    out.formatVersion = version;
    if (detail::get16(data + 6) != kHeaderBytes) return Refusal::BadHeader;
    if (detail::get32(data + 8) != size) return Refusal::BadSize;
    const uint32_t storedCrc = detail::get32(data + 0x00c);
    std::vector<uint8_t> copy(data, data + size);
    detail::put32(copy.data() + 0x00c, 0);
    if (crc32Of(copy.data(), static_cast<unsigned>(size)) != storedCrc) return Refusal::BadCrc;
    const uint32_t flags = detail::get32(data + 0x010);
    const uint32_t allowedFlags = version == kLegacyVersion ? 0x7fu :
        (version == kBlockVersion ? 0x7ffu : (version == kFlamePolicyVersion ? 0xfffu :
         (version == kPseudoTimingVersion ? 0x1fffu : (version == kPracticeRulesVersion ? 0x3fffu : 0x7fffu))));
    if (flags & ~allowedFlags) return Refusal::BadFlags;
    if (data[0x05a] != ((flags & 1u) ? 1u : 0u) ||
        data[0x05b] != ((flags & 2u) ? 1u : 0u) ||
        data[0x05c] != ((flags & 4u) ? 1u : 0u) ||
        data[0x05d] != ((flags & 8u) ? 1u : 0u)) return Refusal::BadFlags;
    out.adventure = (flags & 1) ? 1 : 0;
    out.infinite = (flags & 2) ? 1 : 0;
    out.bubbles = (flags & 4) ? 1 : 0;
    out.grantItems = (flags & 8) ? 1 : 0;
    out.unlockRegions = (flags & 16) ? 1 : 0;
    out.oneCross = (flags & 32) ? 1 : 0;
    out.breakHard = (flags & 64) ? 1 : 0;
    out.monsterFrozen = (flags & 128) ? 1 : 0;
    out.monsterNoSkills = (flags & 256) ? 1 : 0;
    out.legacyCadence = (flags & 512) ? 1 : 0;
    out.bubblePositionCorrection = (flags & 1024) ? 1 : 0;
    out.legacyFlameWindow = version < kFlamePolicyVersion || (flags & 2048u) ? 1 : 0;
    out.legacyPseudoTiming = version < kPseudoTimingVersion || (flags & 4096u) ? 1 : 0;
    out.legacyDamageCadence = version < kDamageCadenceVersion || (flags & 16384u) ? 1 : 0;
    out.legacyPracticeRules = version < kPracticeRulesVersion || (flags & 8192u) ? 1 : 0;
    out.mapId = detail::get32(data + 0x014);
    out.level = detail::get16(data + 0x018);
    out.rule = detail::get16(data + 0x01a);
    out.role = detail::get16(data + 0x01c);
    out.playerId = detail::get16(data + 0x01e);
    out.generation = detail::get64(data + 0x020);
    out.startTick = detail::get32(data + 0x028);
    out.savedTick = detail::get32(data + 0x02c);
    out.seed = detail::get32(data + 0x030);
    out.savedAtUnix = detail::get32(data + 0x034);
    out.beginHash = detail::get32(data + 0x038);
    out.stateHash = (static_cast<uint64_t>(detail::get32(data + 0x040)) << 32) |
                    detail::get32(data + 0x03c);
    const uint32_t count = detail::get32(data + 0x044);
    const uint32_t body = detail::get32(data + 0x048);
    out.playerHp = detail::get16(data + 0x04c);
    out.playerMaxHp = detail::get16(data + 0x04e);
    out.playerX = detail::getFloat(data + 0x050);
    out.playerY = detail::getFloat(data + 0x054);
    out.practiceLevel = data[0x058];
    out.practiceRole = data[0x059];
    out.grantItems = data[0x05d];
    out.latencyMs = detail::get16(data + 0x05e);
    std::memcpy(out.begin, data + 0x060, kBeginBytes);
    out.runtime.stageClearAgeMs = detail::get32(data + 0x610);
    out.runtime.stageRemaining = detail::get16(data + 0x614);
    out.runtime.stageSawMonsters = data[0x616];
    out.runtime.stageEndSignalled = data[0x617];
    out.runtime.stageReady = data[0x618];
    out.runtime.deathCached = data[0x619];
    out.runtime.deathFirst = detail::getFloat(data + 0x61c);
    out.runtime.deathSecond = detail::getFloat(data + 0x620);
    out.initialHash = detail::get64(data + 0x628);
    out.startRng = detail::get32(data + 0x630);
    out.startElapsed = detail::get32(data + 0x634);
    out.startWallMs = detail::get32(data + 0x638);
    out.constructClock = detail::get32(data + 0x63c);
    std::memcpy(out.inputCodes, data + 0x640, sizeof(out.inputCodes));
    if (!count || count > kMaxEntries) return Refusal::TooManyEntries;
    if (static_cast<uint64_t>(kHeaderBytes) + body != size) return Refusal::BadSize;
    size_t at = kHeaderBytes;
    out.entries.reserve(count);
    for (uint32_t i = 0; i < count; ++i) {
        if (at + kEntryHeaderBytes > size) return Refusal::BadEntry;
        Entry entry;
        entry.tick = detail::get32(data + at + 0);
        const uint16_t kind = detail::get16(data + at + 4);
        const uint16_t length = detail::get16(data + at + 6);
        entry.schema = detail::get32(data + at + 8);
        if (kind < 1 || kind > (version == kLegacyVersion ? 5u : 6u)) return Refusal::BadKind;
        entry.kind = static_cast<Kind>(kind);
        if (length > kMaxPayload) return Refusal::BadPayload;
        at += kEntryHeaderBytes;
        if (at + length > size) return Refusal::BadPayload;
        entry.payload.assign(data + at, data + at + length);
        at += length;
        out.entries.push_back(std::move(entry));
    }
    if (at != size) return Refusal::BadSize;
    return validate(out);
}

}  // namespace qqt_practice_checkpoint_v2
