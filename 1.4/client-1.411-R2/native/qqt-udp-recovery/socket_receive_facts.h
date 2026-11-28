#pragma once
// Candidate-only receive facts. This core has no OS/socket/module/file/environment
// access and never interprets payloads, game stages, identities, or anti-cheat policy.
#include <array>
#include <atomic>
#include <cstdint>
#include <cstring>
#include <type_traits>

namespace QqtSocketObservation {
constexpr uint32_t kSchema = 0x31565352; // RSV1, candidate receive-only schema.
constexpr uint32_t kSocketCapacity = 16;
constexpr uint32_t kCallCapacity = 64;
constexpr uint32_t kCompletedBit = 0x80000000u;
constexpr uint64_t kMetadataIntervalMs = 5000;
constexpr int32_t kPeekFlag = 2; // Caller-supplied Winsock MSG_PEEK bit; no Winsock dependency.
enum class Api : uint8_t { RecvFrom, Recv, MfcRecvFrom, MfcRecv };
enum class ControlKind : uint8_t { QUR, QRV, QRC, QDP };
enum : uint32_t { KnownLocalPort = 1, KnownPeerPort = 2, KnownType = 4 };
struct Metadata {
    uint16_t localPort = 0, peerPort = 0;
    int32_t socketType = 0;
    uint32_t knownMask = 0;
};
struct Token {
    uint32_t scope = 0, generation = 0, serial = 0;
    uint16_t slot = 0, call = 0;
    uint8_t api = 0, kind = 0; // 1 receive, 2 close. Zero is an invalid/no-observation token.
    uint16_t reserved = 0;
    int32_t length = 0, flags = 0;
    uint64_t socket = 0;
    explicit operator bool() const { return kind != 0 && serial != 0; }
};
struct ApiFacts {
    uint32_t entered, succeeded, failed;
    uint32_t lastEnterSerial, lastCompleteSerial;
    // These four fields ALWAYS belong to lastCompleteSerial, copied from that
    // call's token. They are never paired with the latest entering call.
    int32_t completedLength, completedFlags, completedResult, completedError;
};
static_assert(sizeof(ApiFacts) == 36, "fixed facts ABI");
struct alignas(8) SocketFacts {
    uint64_t socket;
    uint32_t generation, active;
    ApiFacts api[4];
    uint32_t rawSucceeded, rawFailed;
    int32_t rawLastResult, rawLastError;
    uint32_t rawLastSerial;
    uint32_t controlSeen[4], controlConsumed;
    uint32_t decompressed, rejected, type2Returned, failedClose;
    uint32_t latestBeginApi, latestBeginSerial;
    int32_t latestBeginLength, latestBeginFlags;
    Metadata metadata;
    // Age of the last accepted ordinary OS query, never a liveness/consumer proof.
    // UINT32_MAX means no known fields, unknown clock order, or unrepresentable age.
    uint32_t metadataAgeMs;
};
static_assert(sizeof(SocketFacts) == 248, "fixed 32/64-bit socket facts ABI");
struct alignas(8) Snapshot {
    uint32_t schema, version, bytes, capacity;
    uint32_t enabled, incomplete, overflow, scope;
    uint32_t droppedContention, droppedFull, staleTokens, invalidInputs;
    uint64_t sampledAt;
    uint32_t lastCallSerial, lastSlotGeneration;
    SocketFacts sockets[kSocketCapacity];
};
static_assert(sizeof(Snapshot) == 4032, "fits the 4096-byte QOS1 transport payload");
static_assert(std::is_trivially_copyable<Snapshot>::value, "POD snapshot only");
static_assert(std::atomic<uint32_t>::is_always_lock_free, "no hidden atomic locks on supported builds");

class Core {
  public:
    Core() { for (auto& state : callState_) state.store(0, std::memory_order_relaxed); }
#ifdef QQT_RECEIVE_OBSERVER_TEST
    void (*afterContentionMarkForTest)(void*) = nullptr;
    void* afterContentionContextForTest = nullptr;
    void (*afterSnapshotFlagForTest)(void*) = nullptr;
    void* afterSnapshotFlagContextForTest = nullptr;
#endif
    Core(const Core&) = delete;
    Core& operator=(const Core&) = delete;
    // Each successful configuration/reset establishes a NEW local observation
    // scope. Failure disables observation, leaves the old scope marked incomplete,
    // and returns false; callers must not claim the reset completed.
    bool SetEnabled(bool enabled, uint64_t now) {
        enabled_.store(0, std::memory_order_release);
        Guard guard(*this);
        if (!guard) return false;
        if (!ResetLocked(now)) return false;
        enabled_.store(enabled ? 1u : 0u, std::memory_order_release);
        return true;
    }
    bool Reset(uint64_t now) {
        const bool enabled = enabled_.exchange(0, std::memory_order_acq_rel) != 0;
        Guard guard(*this);
        if (!guard) return false;
        if (!ResetLocked(now)) return false;
        enabled_.store(enabled ? 1u : 0u, std::memory_order_release);
        return true;
    }
    Token Begin(Api api, uint64_t socket, int32_t length, int32_t flags, uint64_t now) {
        if (!enabled_.load(std::memory_order_acquire)) return {};
        Guard guard(*this); if (!guard || !enabled_.load(std::memory_order_relaxed)) return {};
        const auto kind = static_cast<uint32_t>(api);
        if (kind >= 4) { InvalidLocked(); return {}; }
        uint32_t call = kCallCapacity;
        for (uint32_t n = 0; n < kCallCapacity; ++n) {
            if (calls_[n].active && callState_[n].load(std::memory_order_acquire) ==
                (calls_[n].token.serial | kCompletedBit)) calls_[n].active = false;
            if (!calls_[n].active) { call = n; break; }
        }
        if (call == kCallCapacity) { FullLocked(); return {}; }
        uint32_t slot = kSocketCapacity;
        for (uint32_t n = 0; n < kSocketCapacity; ++n)
            if (sockets_[n].active && sockets_[n].socket == socket) { slot = n; break; }
        if (slot == kSocketCapacity) {
            for (uint32_t n = 0; n < kSocketCapacity; ++n)
                if (!sockets_[n].active && sockets_[n].generation && sockets_[n].socket == socket) { slot = n; break; }
            if (slot == kSocketCapacity)
                for (uint32_t n = 0; n < kSocketCapacity; ++n) if (!sockets_[n].active) { slot = n; break; }
            if (slot == kSocketCapacity) { FullLocked(); return {}; }
            if (slotGeneration_ == UINT32_MAX) { ExhaustedLocked(); return {}; }
            sockets_[slot] = {}; extra_[slot] = {};
            sockets_[slot].socket = socket; sockets_[slot].generation = ++slotGeneration_;
            sockets_[slot].active = 1;
        }
        const uint32_t serial = NewSerialLocked(); if (!serial) return {};
        Token token{};
        token.scope = scope_; token.generation = sockets_[slot].generation; token.serial = serial;
        token.slot = static_cast<uint16_t>(slot); token.call = static_cast<uint16_t>(call);
        token.api = static_cast<uint8_t>(api); token.kind = 1;
        token.length = length; token.flags = flags; token.socket = socket;
        calls_[call] = {token, true};
        callState_[call].store(serial, std::memory_order_release);
        auto& row = sockets_[slot];
        IncrementLocked(row.api[kind].entered); row.api[kind].lastEnterSerial = serial;
        row.latestBeginApi = kind; row.latestBeginSerial = serial;
        row.latestBeginLength = length; row.latestBeginFlags = flags;
        extra_[slot].lastActivity = now;
        return token;
    }
    void End(const Token& token, int32_t result, int32_t observedWSAError, bool type2Returned, uint64_t now) {
        // Even a dropped End releases its fixed call slot through a single CAS.
        // This prevents contention from permanently filling the in-flight table.
        struct Finish { Core& core; const Token& token; ~Finish() { core.MarkEnded(token); } } finish{*this, token};
        if (!Observe(token)) return;
        Guard guard(*this); if (!guard || !ActiveCallLocked(token)) return;
        auto& row = sockets_[token.slot]; auto& api = row.api[token.api];
        IncrementLocked(result >= 0 ? api.succeeded : api.failed);
        api.lastCompleteSerial = token.serial;
        api.completedLength = token.length; api.completedFlags = token.flags;
        api.completedResult = result; api.completedError = observedWSAError;
        if (type2Returned && result > 0 && !(token.flags & kPeekFlag)) IncrementLocked(row.type2Returned);
        else if (type2Returned && result <= 0) InvalidLocked();
        extra_[token.slot].lastActivity = now;
        calls_[token.call].active = false;
    }
    void RawResult(const Token& token, int32_t result, int32_t error) {
        if (!Observe(token)) return;
        Guard guard(*this); if (!guard || !ActiveCallLocked(token)) return;
        auto& row = sockets_[token.slot];
        IncrementLocked(result >= 0 ? row.rawSucceeded : row.rawFailed);
        row.rawLastResult = result; row.rawLastError = error; row.rawLastSerial = token.serial;
    }
    void Control(const Token& token, ControlKind kind, bool consumed) {
        if (!Observe(token)) return;
        Guard guard(*this); if (!guard || !ActiveCallLocked(token)) return;
        const auto index = static_cast<uint32_t>(kind);
        if (index >= 4) { InvalidLocked(); return; }
        auto& row = sockets_[token.slot]; IncrementLocked(row.controlSeen[index]);
        if (consumed && !(token.flags & kPeekFlag)) IncrementLocked(row.controlConsumed);
    }
    void Decompressed(const Token& token) { CountCall(token, &SocketFacts::decompressed); }
    void Rejected(const Token& token) { CountCall(token, &SocketFacts::rejected); }
    // Called only after a successful observed OS socket creation. Retire an
    // old numeric handle's facts without allocating a slot for an unused socket.
    // Failure means the creation fact was NOT recorded; the facade stops the
    // optional diagnostic channel rather than mixing old and new instances.
    bool ObservedCreation(uint64_t socket, uint64_t now) {
        if (!enabled_.load(std::memory_order_acquire)) return true;
        Guard guard(*this); if (!guard) return false;
        if (!enabled_.load(std::memory_order_relaxed)) return true;
        for (uint32_t n = 0; n < kSocketCapacity; ++n) {
            auto& row = sockets_[n];
            if (!row.active || row.socket != socket) continue;
            row.active = 0;
            extra_[n].lastActivity = now;
            extra_[n].metadataClaim = 0;
            for (auto& call : calls_) if (call.active && call.token.scope == scope_ &&
                call.token.slot == n && call.token.generation == row.generation) call.active = false;
        }
        return true;
    }
    Token FindForClose(uint64_t socket) {
        if (!enabled_.load(std::memory_order_acquire)) return {};
        Guard guard(*this); if (!guard || !enabled_.load(std::memory_order_relaxed)) return {};
        for (uint32_t n = 0; n < kSocketCapacity; ++n) if (sockets_[n].active && sockets_[n].socket == socket) {
            const uint32_t serial = NewSerialLocked(); if (!serial) return {};
            Token token{}; token.scope = scope_; token.generation = sockets_[n].generation;
            token.serial = serial; token.slot = static_cast<uint16_t>(n); token.kind = 2; token.socket = socket;
            return token;
        }
        return {};
    }
    void Closed(const Token& token, bool success, uint64_t now) {
        if (!Observe(token)) return;
        Guard guard(*this); if (!guard || !SlotLocked(token)) return;
        if (token.kind != 2) { InvalidLocked(); return; }
        auto& row = sockets_[token.slot]; extra_[token.slot].lastActivity = now;
        if (!success) { IncrementLocked(row.failedClose); return; }
        row.active = 0;
        for (auto& call : calls_) if (call.active && call.token.scope == scope_ &&
            call.token.slot == token.slot && call.token.generation == token.generation) call.active = false;
        extra_[token.slot].metadataClaim = 0;
    }
    // Metadata is supplied by the owner, from ordinary getsockname/getpeername /
    // SO_TYPE results. Unknown fields stay zero. No IPs are accepted or retained.
    bool MetadataDue(const Token& token, uint64_t now) {
        if (!Observe(token)) return false;
        Guard guard(*this); if (!guard || !SlotLocked(token)) return false;
        auto& extra = extra_[token.slot];
        if (extra.metadataClaim == token.serial || (extra.metadataClaim && now < extra.metadataDue)) return false;
        extra.metadataClaim = token.serial; extra.metadataClaimAt = now;
        extra.metadataApplied = false;
        extra.metadataDue = now > UINT64_MAX - kMetadataIntervalMs ? UINT64_MAX : now + kMetadataIntervalMs;
        return true;
    }
    void SetMetadata(const Token& token, const Metadata& metadata, uint64_t now) {
        if (!Observe(token)) return;
        Guard guard(*this); if (!guard || !SlotLocked(token)) return;
        if (metadata.knownMask & ~(KnownLocalPort | KnownPeerPort | KnownType)) { InvalidLocked(); return; }
        auto& extra = extra_[token.slot];
        if (extra.metadataClaim != token.serial || extra.metadataApplied || now < extra.metadataClaimAt) { StaleLocked(); return; }
        auto& row = sockets_[token.slot];
        row.metadata = metadata;
        if (!(metadata.knownMask & KnownLocalPort)) row.metadata.localPort = 0;
        if (!(metadata.knownMask & KnownPeerPort)) row.metadata.peerPort = 0;
        if (!(metadata.knownMask & KnownType)) row.metadata.socketType = 0;
        extra.metadataApplied = true;
        extra.metadataSampleAt = now;
        extra.metadataKnown = metadata.knownMask != 0;
    }
    bool Snapshot(QqtSocketObservation::Snapshot& out, uint64_t now) {
        out = {}; // Failure never leaves a previous apparently fresh snapshot.
        Guard guard(*this); if (!guard) return false;
        out.schema = kSchema; out.version = 1; out.bytes = sizeof(out); out.capacity = kSocketCapacity;
        out.enabled = enabled_.load(std::memory_order_relaxed);
        out.incomplete = incomplete_.load(std::memory_order_relaxed);
#ifdef QQT_RECEIVE_OBSERVER_TEST
        if (afterSnapshotFlagForTest) afterSnapshotFlagForTest(afterSnapshotFlagContextForTest);
#endif
        out.overflow = overflow_.load(std::memory_order_relaxed); out.scope = scope_;
        out.droppedContention = contention_.load(std::memory_order_relaxed);
        out.droppedFull = full_; out.staleTokens = stale_; out.invalidInputs = invalid_;
        // Contention may finish after Reset cleared its initial mark. Derive
        // completeness from the copied evidence too; attribution across Reset
        // is conservative, never a claim that the fresh scope lost no events.
        if (out.droppedContention || out.overflow || out.droppedFull || out.staleTokens || out.invalidInputs)
            out.incomplete = 1;
        out.sampledAt = now; out.lastCallSerial = serial_; out.lastSlotGeneration = slotGeneration_;
        for (uint32_t n = 0; n < kSocketCapacity; ++n) {
            out.sockets[n] = sockets_[n];
            const auto& extra = extra_[n];
            out.sockets[n].metadataAgeMs = UINT32_MAX;
            if (extra.metadataKnown && now >= extra.metadataSampleAt &&
                now - extra.metadataSampleAt < UINT32_MAX)
                out.sockets[n].metadataAgeMs = static_cast<uint32_t>(now - extra.metadataSampleAt);
        }
        return true;
    }
  private:
    struct Guard {
        Core& core; bool held;
        explicit Guard(Core& value) : core(value), held(!value.lock_.test_and_set(std::memory_order_acquire)) {
            if (!held) core.Contention();
        }
        ~Guard() { if (held) core.lock_.clear(std::memory_order_release); }
        explicit operator bool() const { return held; }
    };
    struct Call { Token token{}; bool active = false; };
    struct Extra {
        uint64_t lastActivity = 0, metadataDue = 0, metadataClaimAt = 0, metadataSampleAt = 0;
        uint32_t metadataClaim = 0;
        bool metadataApplied = false, metadataKnown = false;
    };
    std::atomic_flag lock_ = ATOMIC_FLAG_INIT;
    std::atomic<uint32_t> enabled_{0}, incomplete_{0}, overflow_{0}, contention_{0};
    uint32_t scope_ = 1, serial_ = 0, slotGeneration_ = 0, full_ = 0, stale_ = 0, invalid_ = 0;
    std::array<SocketFacts, kSocketCapacity> sockets_{};
    std::array<Extra, kSocketCapacity> extra_{};
    std::array<Call, kCallCapacity> calls_{};
    std::array<std::atomic<uint32_t>, kCallCapacity> callState_{};
    bool Observe(const Token& token) const {
        return token.kind != 0 && token.serial != 0 && enabled_.load(std::memory_order_acquire) != 0;
    }
    void Contention() {
        incomplete_.store(1, std::memory_order_relaxed);
#ifdef QQT_RECEIVE_OBSERVER_TEST
        if (afterContentionMarkForTest) afterContentionMarkForTest(afterContentionContextForTest);
#endif
        // Bounded attempts, never a spin-until-success loop. Under contention
        // this counter is a lower bound. Snapshot also derives incomplete from
        // copied evidence if a concurrent Reset cleared this initial mark.
        uint32_t value = contention_.load(std::memory_order_relaxed);
        for (unsigned n = 0; n != 3; ++n) {
            if (value == UINT32_MAX) { overflow_.store(1, std::memory_order_relaxed); return; }
            if (contention_.compare_exchange_weak(value, value + 1, std::memory_order_relaxed)) return;
        }
    }
    void IncrementLocked(uint32_t& value) {
        if (value == UINT32_MAX) { overflow_.store(1, std::memory_order_relaxed); incomplete_.store(1, std::memory_order_relaxed); }
        else ++value;
    }
    void FullLocked() { IncrementLocked(full_); incomplete_.store(1, std::memory_order_relaxed); }
    void StaleLocked() { IncrementLocked(stale_); incomplete_.store(1, std::memory_order_relaxed); }
    void InvalidLocked() { IncrementLocked(invalid_); incomplete_.store(1, std::memory_order_relaxed); }
    void ExhaustedLocked() {
        overflow_.store(1, std::memory_order_relaxed); incomplete_.store(1, std::memory_order_relaxed);
        enabled_.store(0, std::memory_order_release);
    }
    uint32_t NewSerialLocked() {
        // Serial values are never reused during this Core lifetime, even after
        // Reset; the high bit is the lock-free completion marker, not a counter.
        if (serial_ >= kCompletedBit - 1) { ExhaustedLocked(); return 0; }
        return ++serial_;
    }
    void MarkEnded(const Token& token) {
        if (token.kind != 1 || !token.serial || token.serial >= kCompletedBit || token.call >= kCallCapacity) return;
        uint32_t expected = token.serial;
        callState_[token.call].compare_exchange_strong(expected, token.serial | kCompletedBit,
                                                       std::memory_order_release, std::memory_order_relaxed);
    }
    bool ResetLocked(uint64_t now) {
        (void)now; // A caller clock is not a game/room generation oracle.
        if (scope_ == UINT32_MAX) { ExhaustedLocked(); return false; }
        ++scope_; slotGeneration_ = 0; full_ = stale_ = invalid_ = 0;
        sockets_ = {}; extra_ = {}; calls_ = {};
        for (auto& state : callState_) state.store(0, std::memory_order_relaxed);
        contention_.store(0, std::memory_order_relaxed); incomplete_.store(0, std::memory_order_relaxed);
        overflow_.store(0, std::memory_order_relaxed);
        return true;
    }
    bool SlotLocked(const Token& token) {
        if (!enabled_.load(std::memory_order_relaxed)) return false;
        if (token.slot >= kSocketCapacity || token.scope != scope_ || !sockets_[token.slot].active ||
            sockets_[token.slot].generation != token.generation || sockets_[token.slot].socket != token.socket) {
            StaleLocked(); return false;
        }
        return true;
    }
    bool ActiveCallLocked(const Token& token) {
        if (!SlotLocked(token)) return false;
        if (token.kind != 1 || token.api >= 4 || token.call >= kCallCapacity) { InvalidLocked(); return false; }
        const auto& call = calls_[token.call];
        if (!call.active || callState_[token.call].load(std::memory_order_acquire) != token.serial ||
            call.token.serial != token.serial || call.token.scope != token.scope ||
            call.token.generation != token.generation || call.token.slot != token.slot || call.token.api != token.api ||
            call.token.socket != token.socket || call.token.length != token.length || call.token.flags != token.flags) {
            StaleLocked(); return false;
        }
        return true;
    }
    void CountCall(const Token& token, uint32_t SocketFacts::*counter) {
        if (!Observe(token)) return;
        Guard guard(*this); if (!guard || !ActiveCallLocked(token)) return;
        IncrementLocked(sockets_[token.slot].*counter);
    }
#ifdef QQT_RECEIVE_OBSERVER_TEST
    friend struct TestAccess;
#endif
};
} // namespace QqtSocketObservation
