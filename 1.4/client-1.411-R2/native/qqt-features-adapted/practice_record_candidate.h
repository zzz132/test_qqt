#pragma once
#include <cstddef>
#include <cstdint>
#include <cstring>
#include "practice_event_record.h"

// Candidate wiring for real local practice recording.
//
// Facts this file depends on (all verified byte-level earlier in this task):
//   * 0x5c8bf8 (game vtable+0x14) returns 1 in practice, so 0x5a2f4c returns at
//     0x5a2f65 before appending or sending. Practice therefore needs its own
//     append, which this module performs directly.
//   * 0x5c54f4(container, sourcePacket*) appends one 0x20 ring entry; the deep
//     copy 0x5f2de2 reads a 0x336 source packet (tick@0, schema@4, len@8,
//     sequence@a, payload@e <= 0x320, tails@32e/332).
//   * Encoder call shape at 0x5a3037..0x5a304f:
//       mov eax,[layer+0x7cc]; mov ecx,[eax];
//       push &lenOut; push payloadBuf; push schema; push eax(this);
//       call [ecx+0x10]
//     i.e. a COM-style stdcall with the encoder `this` pushed explicitly last.
//
// Only schemas 0x0fa2..0x0fa5 are recorded. Nothing here calls a network
// sender, clears the practice byte, or writes the layer.
namespace QqtPracticeRecordCandidate {

using QqtPracticeEventRecord::Packet;
using QqtPracticeEventRecord::Snapshot;

inline constexpr size_t OffPlayback = 0x56eef;
inline constexpr size_t OffPractice = 0x56f04;
inline constexpr size_t OffGame = 0x7d4;
inline constexpr size_t OffGameState = 0x56ee0;
inline constexpr size_t OffClock = 0x4b48;
inline constexpr size_t OffEncoder = 0x7cc;
inline constexpr unsigned SchemaFirst = 0xfa2;
inline constexpr unsigned SchemaLast = 0xfa5;
// 0x0FA3 carries the bubble placement. The pseudo-client queue already treats
// its first six bytes (owner + ClientTime) as the placement identity; the same
// placement can reach the two sender wrappers on different clock values, so
// that identity must not depend on the capture clock.
inline constexpr unsigned PlacementSchema = 0x0fa3;
inline constexpr size_t PlacementKeyBytes = 6;
// Same 60 s retry window the host-side explosion de-duplication uses.
inline constexpr uint32_t PlacementWindow = 60000;

// Verified shape at 0x5a301f..0x5a3052: six stack arguments, callee cleans.
//   5a301f push 1                -> flag (last argument)
//   5a3021 push [ebp+0xc]        -> input  (caller data, separate buffer)
//   5a303d push &lenLocal        -> 4-byte length output
//   5a304c push outbuf           -> encoded output buffer
//   5a304d push schema
//   5a304e push encoder          -> explicit this
//   5a304f call [ecx+0x10]
// A four-argument form would return with the wrong stack cleanup and would also
// copy decoded data into the output buffer instead of encoding it.
using EncoderInvoke = unsigned(__stdcall*)(void* encoder, unsigned schema, void* out,
                                           uint32_t* outLength, const void* input, int flag);
using AppendInvoke = QqtPracticeEventRecord::AppendInvoke;

// Optional complete-log hook. The native container is a 0x400-slot ring, so the
// only way to keep a long session is to log every accepted event outside the
// ring. The hook receives the already encoded blob and its native sequence.
using LogInvoke = void (*)(uint32_t tick, unsigned schema, const void* payload,
                           uint16_t size, uint32_t sequence);
inline LogInvoke& LogHook() noexcept {
    static LogInvoke hook = nullptr;
    return hook;
}

struct State {
    unsigned char playback = 0;
    unsigned char practice = 0;
    unsigned char recording = 0;
    unsigned char reserved = 0;
    uint32_t game = 0;
    uint32_t gameState = 0;
    uint32_t clock = 0;
    uint32_t encoder = 0;
    uint64_t generation = 0;
};
inline State Read(const void* layer, uint32_t generation) {
    State s;
    s.generation = generation;
    if (!layer) return s;
    const auto* p = static_cast<const unsigned char*>(layer);
    s.playback = p[OffPlayback];
    s.practice = p[OffPractice];
    s.recording = p[0x56eec];   // begin-request flag
    std::memcpy(&s.game, p + OffGame, 4);
    std::memcpy(&s.gameState, p + OffGameState, 4);
    std::memcpy(&s.encoder, p + OffEncoder, 4);
    if (s.game) std::memcpy(&s.clock, reinterpret_cast<const void*>(uintptr_t(s.game) + OffClock), 4);
    return s;
}

enum class Result {
    Recorded = 0,
    NotRequested,
    NotPractice,
    NotAdventure,
    Playback,
    NotInGame,
    NoEncoder,
    UnsupportedSchema,
    Duplicate,
    EncodeFailed,
    AppendFailed,
    NoGeneration,
};
inline const char* ResultName(Result r) {
    switch (r) {
        case Result::Recorded: return "recorded";
        case Result::NotRequested: return "not-requested";
        case Result::NotPractice: return "not-practice";
        case Result::NotAdventure: return "not-adventure";
        case Result::Playback: return "playback";
        case Result::NotInGame: return "not-in-game";
        case Result::NoEncoder: return "no-encoder";
        case Result::UnsupportedSchema: return "unsupported-schema";
        case Result::Duplicate: return "duplicate";
        case Result::EncodeFailed: return "encode-failed";
        case Result::AppendFailed: return "append-failed";
        case Result::NoGeneration: return "no-generation";
    }
    return "unknown";
}

struct Diagnostics {
    uint64_t accepted = 0;
    uint64_t refused = 0;
    uint64_t duplicates = 0;
    uint64_t encodeFailed = 0;
    uint64_t appendFailed = 0;
    uint32_t lastSchema = 0;
    uint32_t lastTick = 0;
    uint32_t lastLength = 0;
    uint32_t lastResult = 0;
    uint32_t lastEncodedLength = 0;
    uint32_t lastEncoderReturn = 0;
    uint32_t fa2CallsiteFound = 0;   // installed FA2 detour mask (0,1,2,3)
    uint64_t generation = 0;
    uint32_t recorded[4] = {};   // 0x0fa2..0x0fa5
};

inline bool SupportedSchema(unsigned schema) {
    return schema >= SchemaFirst && schema <= SchemaLast;
}

// Delay/capture de-duplication: the pseudo latency path can deliver the same
// event twice (capture once, delayed delivery once). A repeated identical
// (schema, length, payload, clock) inside the same generation is dropped.
class Recorder {
public:
    // The FA2 detour mask is an install-time property, not a per-scene counter.
    void SetFa2CallsiteMask(uint32_t mask) { diag_.fa2CallsiteFound = mask; }
    // Generation comes from practice_scene (uint64) and must be non-zero.
    void Reset(uint64_t generation) {
        const uint32_t fa2Mask = diag_.fa2CallsiteFound;
        generation_ = generation;
        diag_ = Diagnostics{};
        diag_.generation = generation;
        diag_.fa2CallsiteFound = fa2Mask;
        for (auto& s : seen_) s = Seen{};
    }
    Diagnostics& diag() { return diag_; }
    const Diagnostics& diag() const { return diag_; }

    // Encodes with the native encoder (vtable+0x10) and appends the packet.
    // Called on every scene/request lifecycle boundary. A changed generation or
    // a changed constructed game clears the de-duplication state and the
    // counters, so a new scene can never inherit the previous scene's replies.
    bool Sync(uint64_t generation, const void* game) {
        if (generation && generation == generation_ && game == game_) return false;
        game_ = game;
        Reset(generation);
        return true;
    }
    uint64_t generation() const { return generation_; }

    Result Record(void* layer, unsigned schema, const void* payload, uint16_t size,
                  EncoderInvoke encode, AppendInvoke append, void* appendContext,
                  uint64_t generation) {
        const State state = Read(layer, generation);
        const Result gate = Check(state, generation);
        diag_.lastSchema = schema;
        diag_.lastTick = state.clock;
        if (gate != Result::Recorded) return Refuse(gate);
        if (!SupportedSchema(schema)) return Refuse(Result::UnsupportedSchema);
        if (!encode || !state.encoder) return Refuse(Result::NoEncoder);
        if (IsDuplicate(schema, payload, size, state.clock)) return Refuse(Result::Duplicate);

        Packet packet;
        packet.SetTick(state.clock);
        packet.SetSchema(schema);
        packet.SetSequence(++sequence_);
        packet.SetTail(0, 0);  // tail semantics unproven; never guess a value
        static_assert(sizeof(state.encoder) == 4, "encoder is a 32-bit pointer");
        // Input and output are separate buffers: the encoder writes the encoded
        // bytes into `out` and reports a 4-byte length through `outLength`.
        unsigned char encoded[QqtPracticeEventRecord::MaxPacketPayload] = {};
        uint32_t encodedLength = 0;
        // The native caller at 0x5a304f does NOT test eax: it only reads the
        // 4-byte length the encoder wrote to [ebp-4]. COM methods commonly
        // return 0 for S_OK, so treating a falsy return as failure would drop
        // every successful encode. Ignore the return value and require the
        // length to start at 0 and become a valid non-zero value.
        const unsigned encoderReturn =
            encode(reinterpret_cast<void*>(uintptr_t(state.encoder)), schema, encoded,
                   &encodedLength, payload, 1);
        (void)encoderReturn;
        diag_.lastEncoderReturn = encoderReturn;
        diag_.lastEncodedLength = encodedLength;
        if (!encodedLength || encodedLength > QqtPracticeEventRecord::MaxPacketPayload)
            return Refuse(Result::EncodeFailed);
        if (!packet.SetPayload(encoded, encodedLength)) return Refuse(Result::EncodeFailed);

        // Keep the complete stream before the native ring: the ring wraps at
        // 0x400, the log does not. The hook never touches game memory.
        const LogInvoke logHook = LogHook();
        if (logHook) logHook(state.clock, schema, encoded, encodedLength, packet.Sequence());

        Snapshot after;
        const auto appended = QqtPracticeEventRecord::Append(layer, packet, append, appendContext, after);
        diag_.lastLength = encodedLength;
        if (appended != QqtPracticeEventRecord::Result::Appended) {
            ++diag_.appendFailed;
            diag_.lastResult = static_cast<uint32_t>(Result::AppendFailed);
            // The event is already in the complete log; remember it for the
            // duplicate window so a delayed copy is not logged twice.
            Note(schema, payload, size, state.clock);
            return Refuse(Result::AppendFailed);
        }
        ++diag_.accepted;
        diag_.recorded[schema - SchemaFirst]++;
        diag_.lastResult = static_cast<uint32_t>(Result::Recorded);
        Note(schema, payload, size, state.clock);
        return Result::Recorded;
    }

private:
    struct Seen {
        uint32_t schema = 0, clock = 0, hash = 0;
        uint16_t size = 0, valid = 0;
        unsigned char key[PlacementKeyBytes] = {};   // 0x0fa3 owner + ClientTime
    };
    static constexpr unsigned SeenSlots = 64;
    Result Check(const State& state, uint64_t generation) const {
        if (!generation || !generation_ || generation != generation_) return Result::NoGeneration;
        if (!state.recording) return Result::NotRequested;
        if (!state.practice) return Result::NotPractice;
        if (state.playback) return Result::Playback;
        if (state.gameState != 1) return Result::NotInGame;
        if (!state.game) return Result::NotInGame;
        return Result::Recorded;
    }
    Result Refuse(Result r) {
        ++diag_.refused;
        diag_.lastResult = static_cast<uint32_t>(r);
        return r;
    }
    static uint32_t Hash(const void* payload, uint16_t size) {
        const auto* p = static_cast<const unsigned char*>(payload);
        uint32_t h = 2166136261u;
        for (uint16_t i = 0; i < size; ++i) { h ^= p[i]; h *= 16777619u; }
        return h;
    }
    bool IsDuplicate(unsigned schema, const void* payload, uint16_t size, uint32_t clock) {
        const auto* bytes = static_cast<const unsigned char*>(payload);
        const bool placement = schema == PlacementSchema && size >= PlacementKeyBytes;
        const uint32_t hash = placement ? 0 : Hash(payload, size);
        for (unsigned i = 0; i < SeenSlots; ++i) {
            const Seen& s = seen_[i];
            if (!s.valid || s.schema != schema || s.size != size) continue;
            if (placement) {
                // The capture clock is not part of the placement identity: the
                // same record can reach the ordinary and the immediate sender at
                // two clock values. Only an identical owner+ClientTime inside
                // the retry window is the same placement.
                if (!std::memcmp(s.key, bytes, PlacementKeyBytes) &&
                    static_cast<uint32_t>(clock - s.clock) < PlacementWindow) {
                    ++diag_.duplicates;
                    return true;
                }
                continue;
            }
            if (s.clock == clock && s.hash == hash) {
                ++diag_.duplicates;
                return true;
            }
        }
        return false;
    }
    void Note(unsigned schema, const void* payload, uint16_t size, uint32_t clock) {
        Seen& s = seen_[seenNext_];
        s.schema = schema;
        s.clock = clock;
        s.size = size;
        const auto* bytes = static_cast<const unsigned char*>(payload);
        const bool placement = schema == PlacementSchema && size >= PlacementKeyBytes;
        s.hash = placement ? 0 : Hash(payload, size);
        if (placement)
            std::memcpy(s.key, bytes, PlacementKeyBytes);
        else
            std::memset(s.key, 0, sizeof(s.key));
        s.valid = 1;
        seenNext_ = (seenNext_ + 1) % SeenSlots;
    }

    Diagnostics diag_;
    Seen seen_[SeenSlots];
    unsigned seenNext_ = 0;
    uint32_t sequence_ = 0;
    uint64_t generation_ = 0;
    const void* game_ = nullptr;
};
}  // namespace QqtPracticeRecordCandidate
