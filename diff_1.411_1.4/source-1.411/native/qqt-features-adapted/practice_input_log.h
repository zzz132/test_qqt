#pragma once
// Deterministic input log for the "rebuild the initial scene, replay inputs to
// the saved tick, then hand control back" route. Pure data plus a driver that
// trusts nothing it cannot read back.
//
// Rules (version 1, explicit):
//   * one entry carries an input change at the current tick, then advances the
//     game clock by tickDelta. tickDelta may be 0 for a further change at the
//     same tick, but no more than kMaxSameTick consecutive zero-delta entries.
//   * direction bits 0..3 are mutually exclusive; mask bit 4 = use item and
//     bit 5 = place bubble are mutually exclusive as well.
//   * param is 0 for direction-only changes, 1..8 for an item slot and 1..16
//     for bubble power.
//   * CRC is a single running CRC-32 (IEEE polynomial, init/final xor as usual)
//     over the concatenation of bytes [0,12) and [16,total). That domain is
//     defined by this format, not by any external "standard frame".
//   * fastForward never assumes the engine advanced: it reads the clock after
//     every apply and rejects a clock that does not equal the expected boundary.
//   * the target tick must land exactly on an entry boundary, checked before
//     the first apply; otherwise the call refuses with zero writes.
#include <cstdint>
#include <cstring>

namespace qqt_practice_input {

constexpr uint32_t kMagic = 0x4c495051u;  // 'P','Q','I','L'
constexpr uint16_t kVersion = 1;
constexpr unsigned kHeaderBytes = 16;
constexpr unsigned kEntryBytes = 4;
constexpr unsigned kMaxEntries = 4096;
constexpr unsigned kMaxFileBytes = kHeaderBytes + kMaxEntries * kEntryBytes;
constexpr uint8_t kDirectionMask = 0x0f;
constexpr uint8_t kItemBit = 0x10;
constexpr uint8_t kBubbleBit = 0x20;
constexpr uint8_t kKnownMask = 0x3f;
constexpr unsigned kMaxSameTick = 8;
constexpr uint16_t kMaxTickDelta = 0xffff;
constexpr unsigned kMaxItemSlot = 8;
constexpr unsigned kMaxBubblePower = 16;

enum class Result : uint16_t {
    Ok = 0,
    BadMagic, BadVersion, BadSize, BadCrc, BadCount, BadPadding,
    BadEntry, BadMask, BadParam, TooManySameTick,
    NotLive, ClockMismatch, ApplyFailed, CatchUpLimit,
    TargetNotBoundary, TargetUnreachable, Overflow,
};

inline const char* describe(Result value) {
    switch (value) {
    case Result::Ok: return "ok";
    case Result::BadMagic: return "bad magic";
    case Result::BadVersion: return "bad version";
    case Result::BadSize: return "bad size";
    case Result::BadCrc: return "crc mismatch";
    case Result::BadCount: return "bad entry count";
    case Result::BadPadding: return "non-zero reserved";
    case Result::BadEntry: return "bad entry";
    case Result::BadMask: return "conflicting input bits";
    case Result::BadParam: return "bad input parameter";
    case Result::TooManySameTick: return "too many same-tick entries";
    case Result::NotLive: return "engine not live";
    case Result::ClockMismatch: return "engine clock did not follow the input step";
    case Result::ApplyFailed: return "engine refused input";
    case Result::CatchUpLimit: return "catch-up step limit";
    case Result::TargetNotBoundary: return "target tick is not an entry boundary";
    case Result::TargetUnreachable: return "log ends before the target tick";
    case Result::Overflow: return "tick sum overflows";
    }
    return "unknown";
}

struct Entry {
    uint16_t tickDelta = 1;  // game ticks advanced after this change
    uint8_t mask = 0;
    uint8_t param = 0;
};

struct Log {
    uint32_t firstTick = 0;
    uint16_t count = 0;
    Entry entries[kMaxEntries];
};

// Single running CRC-32/IEEE; used over two ranges so the digest field itself
// stays out of the covered bytes without splitting the polynomial state.
inline uint32_t crc32Update(uint32_t state, const void* data, unsigned size) {
    const auto* bytes = static_cast<const unsigned char*>(data);
    for (unsigned i = 0; i < size; ++i) {
        state ^= bytes[i];
        for (int bit = 0; bit < 8; ++bit) state = (state & 1) ? (0xedb88320u ^ (state >> 1)) : (state >> 1);
    }
    return state;
}
inline uint32_t crc32Of(const void* data, unsigned size) {
    return crc32Update(0xffffffffu, data, size) ^ 0xffffffffu;
}
inline uint32_t crc32Log(const unsigned char* data, unsigned total) {
    uint32_t state = crc32Update(0xffffffffu, data, 12);
    state = crc32Update(state, data + 16, total - 16);
    return state ^ 0xffffffffu;
}

inline unsigned directionBits(uint8_t mask) {
    unsigned count = 0;
    for (unsigned bit = 0; bit < 4; ++bit) count += (mask >> bit) & 1u;
    return count;
}

inline Result checkEntry(const Entry& entry) {
    if (entry.mask & ~kKnownMask) return Result::BadMask;
    if (directionBits(entry.mask) > 1) return Result::BadMask;
    if ((entry.mask & kItemBit) && (entry.mask & kBubbleBit)) return Result::BadMask;
    if (entry.mask & kItemBit) {
        if (entry.param < 1 || entry.param > kMaxItemSlot) return Result::BadParam;
    } else if (entry.mask & kBubbleBit) {
        if (entry.param < 1 || entry.param > kMaxBubblePower) return Result::BadParam;
    } else if (entry.param) {
        return Result::BadParam;
    }
    return Result::Ok;
}

inline Result validate(const Log& log) {
    if (!log.firstTick) return Result::BadEntry;
    if (!log.count || log.count > kMaxEntries) return Result::BadCount;
    unsigned zeros = 0;
    for (unsigned i = 0; i < log.count; ++i) {
        const Entry& entry = log.entries[i];
        const Result code = checkEntry(entry);
        if (code != Result::Ok) return code;
        zeros = entry.tickDelta ? 0 : zeros + 1;
        if (zeros > kMaxSameTick) return Result::TooManySameTick;
    }
    return Result::Ok;
}

// Total advanced ticks and the exact boundary set implied by the log. Returns
// false on overflow of the u32 clock.
inline bool boundaries(const Log& log, uint64_t& total) {
    total = 0;
    for (unsigned i = 0; i < log.count; ++i) {
        total += log.entries[i].tickDelta;
        if (log.firstTick + total > 0xffffffffull) return false;
    }
    return true;
}

inline Result encode(const Log& log, unsigned char* out, unsigned capacity, unsigned& size) {
    size = 0;
    const Result code = validate(log);
    if (code != Result::Ok) return code;
    uint64_t total = 0;
    if (!boundaries(log, total)) return Result::Overflow;
    const unsigned bytes = kHeaderBytes + log.count * kEntryBytes;
    if (!out || capacity < bytes) return Result::BadSize;
    std::memset(out, 0, kHeaderBytes);
    out[0] = 'P'; out[1] = 'Q'; out[2] = 'I'; out[3] = 'L';
    std::memcpy(out + 4, &kVersion, 2);
    std::memcpy(out + 6, &log.count, 2);
    std::memcpy(out + 8, &log.firstTick, 4);
    for (unsigned i = 0; i < log.count; ++i) {
        unsigned char* at = out + kHeaderBytes + i * kEntryBytes;
        std::memcpy(at + 0, &log.entries[i].tickDelta, 2);
        at[2] = log.entries[i].mask;
        at[3] = log.entries[i].param;
    }
    const uint32_t digest = crc32Log(out, bytes);
    std::memcpy(out + 12, &digest, 4);
    size = bytes;
    return Result::Ok;
}

inline Result decode(const unsigned char* data, unsigned size, Log& out) {
    out = Log{};
    if (!data || size < kHeaderBytes) return Result::BadSize;
    if (std::memcmp(data, "PQIL", 4)) return Result::BadMagic;
    uint16_t version = 0, count = 0;
    std::memcpy(&version, data + 4, 2);
    if (version != kVersion) return Result::BadVersion;
    std::memcpy(&count, data + 6, 2);
    if (!count || count > kMaxEntries) return Result::BadCount;
    if (size != kHeaderBytes + count * kEntryBytes) return Result::BadSize;
    uint32_t digest = 0;
    std::memcpy(&digest, data + 12, 4);
    if (crc32Log(data, size) != digest) return Result::BadCrc;
    Log next;
    std::memcpy(&next.firstTick, data + 8, 4);
    next.count = count;
    for (unsigned i = 0; i < count; ++i) {
        const unsigned char* at = data + kHeaderBytes + i * kEntryBytes;
        std::memcpy(&next.entries[i].tickDelta, at + 0, 2);
        next.entries[i].mask = at[2];
        next.entries[i].param = at[3];
    }
    const Result code = validate(next);
    if (code != Result::Ok) return code;
    uint64_t total = 0;
    if (!boundaries(next, total)) return Result::Overflow;
    out = next;
    return Result::Ok;
}

// ---------- driver ----------

struct Engine {
    void* context = nullptr;
    // Advance the rebuilt scene by delta ticks with this input. Must return
    // false when the engine refuses (dead player, scene torn down, replay mode).
    bool (*apply)(void*, const Entry&, uint16_t delta) = nullptr;
    uint32_t (*tick)(void*) = nullptr;
    bool (*live)(void*) = nullptr;  // mode 1 and a playable player exist
};

struct StepReport {
    Result result = Result::Ok;
    uint32_t tick = 0;
    unsigned applied = 0;
    bool reachedTarget = false;
    bool controlReady = false;
    unsigned failedIndex = 0;
};

// Replays entries until the engine clock reaches targetTick. The target must be
// firstTick plus a prefix sum of deltas, verified before the first apply, so a
// long hold is never stepped past and then reported as failure. After every
// apply the engine clock is read back and must equal the expected boundary;
// a clock that stalls, jumps or rewinds is a hard failure, not "success".
inline Result fastForward(const Log& log, const Engine& engine, uint32_t targetTick,
                          unsigned maxSteps, StepReport& report) {
    report = StepReport{};
    if (!engine.apply || !engine.tick || !engine.live) return report.result = Result::NotLive;
    const Result code = validate(log);
    if (code != Result::Ok) return report.result = code;
    // Overflow is refused before anything else, then the exact boundary
    // preflight: both happen before touching the engine.
    std::uint64_t total = 0;
    if (!boundaries(log, total)) return report.result = Result::Overflow;
    if (targetTick < log.firstTick) return report.result = Result::TargetUnreachable;
    uint64_t walk = log.firstTick;
    bool onBoundary = targetTick == log.firstTick;
    for (unsigned i = 0; !onBoundary && i < log.count; ++i) {
        walk += log.entries[i].tickDelta;
        onBoundary = walk == targetTick;
        if (walk > targetTick) break;
    }
    if (!onBoundary) return report.result = Result::TargetNotBoundary;
    if (!engine.live(engine.context)) return report.result = Result::NotLive;
    uint32_t tick = engine.tick(engine.context);
    if (tick != log.firstTick) return report.result = Result::NotLive;
    for (unsigned i = 0; i < log.count; ++i) {
        if (tick == targetTick) break;
        if (report.applied >= maxSteps) {
            report.tick = tick;
            return report.result = Result::CatchUpLimit;
        }
        const Entry& entry = log.entries[i];
        const uint32_t expected = tick + entry.tickDelta;
        if (!engine.apply(engine.context, entry, entry.tickDelta)) {
            report.failedIndex = i;
            report.tick = tick;
            return report.result = Result::ApplyFailed;
        }
        const uint32_t after = engine.tick(engine.context);
        report.tick = after;
        if (after != expected) {
            report.failedIndex = i;
            return report.result = Result::ClockMismatch;
        }
        tick = after;
        ++report.applied;
        if (!engine.live(engine.context)) return report.result = Result::NotLive;
    }
    report.reachedTarget = tick == targetTick;
    report.result = report.reachedTarget ? Result::Ok : Result::TargetUnreachable;
    return report.result;
}

// Hand control back only when the rebuilt scene is exactly at the target tick
// and still live. A mode flag flipped by this layer is not evidence.
inline Result takeControl(const Engine& engine, uint32_t targetTick, StepReport& report) {
    if (!engine.tick || !engine.live) return report.result = Result::NotLive;
    if (!report.reachedTarget) return report.result = Result::TargetUnreachable;
    if (!engine.live(engine.context)) return report.result = Result::NotLive;
    if (engine.tick(engine.context) != targetTick) return report.result = Result::TargetUnreachable;
    report.controlReady = true;
    return report.result = Result::Ok;
}

}  // namespace qqt_practice_input
