#pragma once
// Caller-supplied registration facts only. No OS, socket, clock, payload,
// process, or module access. None of these fields describes an effective OS mask.
#include <array>
#include <atomic>
#include <cstddef>
#include <cstdint>
#include <type_traits>

namespace QqtSocketRegistration {
constexpr uint32_t kSchema = 0x32475352u; // RSG2, independent from RSV1/2/routing.
constexpr uint32_t kVersion = 2;
constexpr uint32_t kSocketCapacity = 16;
constexpr uint32_t kCallCapacity = 64;
constexpr uint32_t kCompletedBit = 0x80000000u;

enum class Source : uint32_t { Unknown = 0, TenQQt = 1, MFC = 2, WS2_32 = 3, WSOCK32 = 4, Other = 5 };
struct alignas(8) Parameters {
    uint64_t hwnd;
    uint32_t msg;
    int32_t mask;
    uint32_t threadId;
    Source source;
};
static_assert(sizeof(Parameters) == 24, "fixed registration parameters ABI");

// Historical caller-supplied window query only. No HWND lifetime identity,
// effective registration, current owner, message dispatch or policy inference.
struct alignas(8) WindowOwnerSample {
    uint32_t threadId, processId;
    uint64_t sampledAt; // Caller clock before query; zero with known=0 may be unavailable.
    uint32_t known, queryError;
};
static_assert(sizeof(WindowOwnerSample) == 24, "fixed RSG2 owner sample ABI");

struct alignas(8) RegistrationFacts {
    Parameters parameters;
    uint64_t enteredAt, completedAt;
    uint32_t serial, known, completionKnown;
    int32_t result, wsaError;
    uint32_t win32Error;
    WindowOwnerSample windowOwner;
};
static_assert(sizeof(RegistrationFacts) == 88 && offsetof(RegistrationFacts, windowOwner) == 64, "fixed RSG2 fact ABI");

struct alignas(8) SocketFacts {
    uint64_t socket, lifetimeStartedAt;
    // active is a retained observation row, not proof that an OS socket is open.
    // lifetimeKnown requires an observed successful Created in this local scope.
    uint32_t generation, active, lifetimeKnown, closeSucceededKnown;
    uint32_t orderUnknown, incomplete;
    uint32_t attempts, succeeded, failed, successfulCancels, failedClose, inFlight;
    // lastAttempt is the latest observed Begin, with its own paired completion.
    // The successful record is historical; overlap/loss clears its 'known' flag
    // without replacing its bytes with a failed call, cancellation, or guess.
    RegistrationFacts lastAttempt, lastObservedSuccessfulRegistration;
};
static_assert(sizeof(SocketFacts) == 240, "fixed RSG2 socket ABI");

struct alignas(8) Snapshot {
    uint32_t schema, version, bytes, capacity;
    uint32_t enabled, incomplete, overflow, scope;
    uint32_t droppedContention, droppedFull, staleTokens, invalidInputs;
    uint64_t sampledAt;
    uint32_t lastCallSerial, lastSlotGeneration;
    SocketFacts sockets[kSocketCapacity];
};
static_assert(sizeof(Snapshot) == 3904, "RSG2 fits a 4096-byte transport payload");
static_assert(offsetof(Snapshot, sockets) == 64, "fixed RSG2 header");
static_assert(std::is_standard_layout<Snapshot>::value &&
              std::is_trivially_copyable<Snapshot>::value, "POD snapshot only");
static_assert(std::atomic<uint32_t>::is_always_lock_free, "no hidden atomic locks");

struct Token {
    uint64_t socket = 0, enteredAt = 0;
    Parameters parameters{};
    uint32_t scope = 0, generation = 0, serial = 0;
    uint16_t slot = 0, call = 0;
    uint32_t kind = 0, reserved = 0; // 1 registration, 2 close; zero is inert.
    WindowOwnerSample windowOwner{};
    explicit operator bool() const {
        return scope && generation && serial && (kind == 1 || kind == 2);
    }
};
static_assert(sizeof(Token) == 88, "fixed RSG2 local token ABI");

class Core {
  public:
    Core() { for (auto& state : callState_) state.store(0, std::memory_order_relaxed); }
    Core(const Core&) = delete;
    Core& operator=(const Core&) = delete;

    // A failed configuration/reset leaves observation disabled and incomplete.
    // Serial/generation numbers never restart, including across scope resets.
    bool SetEnabled(bool enabled, uint64_t tick) {
        enabled_.store(0, std::memory_order_release);
        Guard guard(*this); if (!guard || !ResetLocked(tick)) return false;
        enabled_.store(enabled ? 1u : 0u, std::memory_order_release);
        return true;
    }
    bool Reset(uint64_t tick) {
        const bool enabled = enabled_.exchange(0, std::memory_order_acq_rel) != 0;
        Guard guard(*this); if (!guard || !ResetLocked(tick)) return false;
        enabled_.store(enabled ? 1u : 0u, std::memory_order_release);
        return true;
    }
    Token Begin(uint64_t socket, const Parameters& parameters, uint64_t tick,
                const WindowOwnerSample& windowOwner = {}) {
        if (!enabled_.load(std::memory_order_acquire)) return {};
        Guard guard(*this); if (!guard || !enabled_.load(std::memory_order_relaxed)) return {};
        if (static_cast<uint32_t>(parameters.source) > static_cast<uint32_t>(Source::Other)) {
            InvalidLocked(); return {};
        }
        ReapLocked();
        const uint32_t call = FreeCallLocked(); if (call == kCallCapacity) return {};
        uint32_t slot = FindActiveLocked(socket);
        if (slot == kSocketCapacity) slot = AllocateLocked(socket, false, tick);
        if (slot == kSocketCapacity) return {};
        Token token = StartLocked(slot, call, 1, parameters, tick, windowOwner);
        if (!token) return {};
        auto& row = sockets_[slot];
        IncrementLocked(row.attempts);
        row.lastAttempt = {};
        row.lastAttempt.parameters = parameters; row.lastAttempt.windowOwner = windowOwner; row.lastAttempt.enteredAt = tick;
        row.lastAttempt.serial = token.serial; row.lastAttempt.known = 1;
        return token;
    }
    void End(const Token& token, int32_t result, int32_t wsaError, uint32_t win32Error, uint64_t tick) {
        // A contended completion must not permanently occupy the fixed call table.
        // The atomic serial only releases storage; it never commits result facts.
        Finish finish{*this, token};
        if (!token || !enabled_.load(std::memory_order_acquire)) return;
        Guard guard(*this); if (!guard || !ActiveCallLocked(token, 1)) return;
        auto& row = sockets_[token.slot];
        RegistrationFacts completed{};
        completed.parameters = token.parameters; completed.windowOwner = token.windowOwner; completed.enteredAt = token.enteredAt;
        completed.completedAt = tick; completed.serial = token.serial;
        completed.known = 1; completed.completionKnown = 1;
        completed.result = result; completed.wsaError = wsaError; completed.win32Error = win32Error;
        if (tick < token.enteredAt) { row.incomplete = 1; InvalidLocked(); }
        if (row.lastAttempt.serial == token.serial) row.lastAttempt = completed;
        if (result == 0) {
            IncrementLocked(row.succeeded);
            if (token.parameters.mask == 0) IncrementLocked(row.successfulCancels);
            if (!row.orderUnknown && !row.incomplete) row.lastObservedSuccessfulRegistration = completed;
        } else if (result == -1) {
            IncrementLocked(row.failed);
        } else {
            // WSAAsyncSelect has only success zero or SOCKET_ERROR minus one.
            row.incomplete = 1; InvalidLocked();
        }
        ReleaseLocked(token.call);
    }
    // This lookup never creates a socket row or queries a socket. A missing
    // history returns an inert token; it is not evidence of close or mask zero.
    Token BeforeClose(uint64_t socket) {
        if (!enabled_.load(std::memory_order_acquire)) return {};
        Guard guard(*this); if (!guard || !enabled_.load(std::memory_order_relaxed)) return {};
        ReapLocked();
        const uint32_t slot = FindActiveLocked(socket); if (slot == kSocketCapacity) return {};
        const uint32_t call = FreeCallLocked(); if (call == kCallCapacity) return {};
        return StartLocked(slot, call, 2, Parameters{}, 0);
    }
    void AfterClose(const Token& token, int32_t result, uint64_t tick) {
        (void)tick; // Caller time is accepted without querying any clock.
        Finish finish{*this, token};
        if (!token || !enabled_.load(std::memory_order_acquire)) return;
        Guard guard(*this); if (!guard || !ActiveCallLocked(token, 2)) return;
        auto& row = sockets_[token.slot];
        if (result == 0) {
            row.active = 0; row.closeSucceededKnown = 1;
            RetireCallsLocked(token.slot);
        } else {
            if (result == -1) IncrementLocked(row.failedClose);
            else { row.incomplete = 1; InvalidLocked(); }
            ReleaseLocked(token.call);
        }
    }
    // The owner may call this ONLY for an observed successful native creation.
    // It deliberately allocates no routing/receive generation and performs no IO.
    bool Created(uint64_t socket, uint64_t tick) {
        if (!enabled_.load(std::memory_order_acquire)) return true;
        Guard guard(*this); if (!guard) return false;
        if (!enabled_.load(std::memory_order_relaxed)) return true;
        ReapLocked();
        return AllocateLocked(socket, true, tick) != kSocketCapacity;
    }
    bool Snapshot(QqtSocketRegistration::Snapshot& output, uint64_t tick) {
        output = {};
        Guard guard(*this); if (!guard) return false;
        ReapLocked();
        output.schema = kSchema; output.version = kVersion; output.bytes = sizeof(output);
        output.capacity = kSocketCapacity; output.enabled = enabled_.load(std::memory_order_acquire);
        output.scope = scope_; output.sampledAt = tick;
        output.droppedContention = contention_.load(std::memory_order_acquire);
        output.droppedFull = full_; output.staleTokens = stale_; output.invalidInputs = invalid_;
        output.overflow = overflow_ || atomicOverflow_.load(std::memory_order_acquire);
        // A reset/contention interleaving may publish the counter after the flag.
        // Never use the flag alone to promote a lossy history to complete.
        output.incomplete = fault_.load(std::memory_order_acquire) || output.overflow ||
            output.droppedContention || output.droppedFull || output.staleTokens || output.invalidInputs;
        output.lastCallSerial = serial_; output.lastSlotGeneration = generation_;
        for (uint32_t n = 0; n < kSocketCapacity; ++n) {
            output.sockets[n] = sockets_[n];
            auto& row = output.sockets[n];
            if (!row.generation) continue;
            if (output.incomplete) {
                row.incomplete = 1; row.lifetimeKnown = 0; row.lastAttempt.known = 0;
            }
            if (row.orderUnknown || row.incomplete)
                row.lastObservedSuccessfulRegistration.known = 0;
        }
        return true;
    }

  private:
    friend struct TestAccess;
    struct Call { Token token{}; bool active = false; };
    struct Guard {
        Core& core; bool held;
        explicit Guard(Core& owner) : core(owner), held(!owner.lock_.test_and_set(std::memory_order_acquire)) {
            if (!held) core.Contention();
        }
        ~Guard() { if (held) core.lock_.clear(std::memory_order_release); }
        explicit operator bool() const { return held; }
    };
    struct Finish {
        Core& core; const Token& token;
        ~Finish() { core.MarkEnded(token); }
    };
    void Contention() {
        fault_.store(1, std::memory_order_release);
        uint32_t value = contention_.load(std::memory_order_relaxed);
        // Bounded CAS attempts, never a spin lock or an unbounded retry.
        for (uint32_t n = 0; n < 8; ++n) {
            if (value == UINT32_MAX) { atomicOverflow_.store(1, std::memory_order_release); return; }
            if (contention_.compare_exchange_weak(value, value + 1, std::memory_order_release,
                                                  std::memory_order_relaxed)) return;
        }
        // Even when the bounded counter update loses, the sticky fault remains.
    }
    void IncrementLocked(uint32_t& value) {
        if (value == UINT32_MAX) { overflow_ = 1; fault_.store(1, std::memory_order_release); }
        else ++value;
    }
    void InvalidLocked() { IncrementLocked(invalid_); fault_.store(1, std::memory_order_release); }
    void StaleLocked() { IncrementLocked(stale_); fault_.store(1, std::memory_order_release); }
    void FullLocked() { IncrementLocked(full_); fault_.store(1, std::memory_order_release); }
    bool ExhaustedLocked() {
        overflow_ = 1; fault_.store(1, std::memory_order_release);
        enabled_.store(0, std::memory_order_release); return false;
    }
    bool ResetLocked(uint64_t tick) {
        (void)tick;
        if (scope_ == UINT32_MAX) return ExhaustedLocked();
        ++scope_;
        for (auto& row : sockets_) row = {};
        for (uint32_t n = 0; n < kCallCapacity; ++n) {
            calls_[n] = {}; callState_[n].store(0, std::memory_order_release);
        }
        full_ = stale_ = invalid_ = overflow_ = 0;
        fault_.store(0, std::memory_order_release);
        contention_.store(0, std::memory_order_release);
        atomicOverflow_.store(0, std::memory_order_release);
        return true;
    }
    uint32_t FindActiveLocked(uint64_t socket) const {
        for (uint32_t n = 0; n < kSocketCapacity; ++n)
            if (sockets_[n].active && sockets_[n].socket == socket) return n;
        return kSocketCapacity;
    }
    uint32_t AllocateLocked(uint64_t socket, bool created, uint64_t tick) {
        uint32_t slot = kSocketCapacity;
        for (uint32_t n = 0; n < kSocketCapacity; ++n)
            if (sockets_[n].generation && sockets_[n].socket == socket) { slot = n; break; }
        if (slot == kSocketCapacity)
            for (uint32_t n = 0; n < kSocketCapacity; ++n)
                if (!sockets_[n].active) { slot = n; break; }
        if (slot == kSocketCapacity) { FullLocked(); return slot; }
        if (generation_ == UINT32_MAX) { ExhaustedLocked(); return kSocketCapacity; }
        RetireCallsLocked(slot);
        auto& row = sockets_[slot]; row = {};
        row.socket = socket; row.generation = ++generation_; row.active = 1;
        row.lifetimeKnown = created ? 1u : 0u; row.lifetimeStartedAt = created ? tick : 0;
        return slot;
    }
    uint32_t FreeCallLocked() {
        for (uint32_t n = 0; n < kCallCapacity; ++n) if (!calls_[n].active) return n;
        FullLocked(); return kCallCapacity;
    }
    Token StartLocked(uint32_t slot, uint32_t call, uint32_t kind,
                      const Parameters& parameters, uint64_t tick, const WindowOwnerSample& windowOwner = {}) {
        if (serial_ == kCompletedBit - 1) { ExhaustedLocked(); return {}; }
        auto& row = sockets_[slot];
        if (row.inFlight) { row.orderUnknown = 1; row.lastObservedSuccessfulRegistration.known = 0; }
        Token token{};
        token.socket = row.socket; token.enteredAt = tick; token.parameters = parameters; token.windowOwner = windowOwner;
        token.scope = scope_; token.generation = row.generation; token.serial = ++serial_;
        token.slot = static_cast<uint16_t>(slot); token.call = static_cast<uint16_t>(call); token.kind = kind;
        calls_[call] = {token, true}; callState_[call].store(token.serial, std::memory_order_release);
        IncrementLocked(row.inFlight);
        return token;
    }
    static bool SameParameters(const Parameters& a, const Parameters& b) {
        return a.hwnd == b.hwnd && a.msg == b.msg && a.mask == b.mask &&
               a.threadId == b.threadId && a.source == b.source;
    }
    static bool SameWindowOwner(const WindowOwnerSample& a, const WindowOwnerSample& b) {
        return a.threadId == b.threadId && a.processId == b.processId && a.sampledAt == b.sampledAt &&
               a.known == b.known && a.queryError == b.queryError;
    }
    static bool SameToken(const Token& a, const Token& b) {
        return a.socket == b.socket && a.enteredAt == b.enteredAt &&
               SameParameters(a.parameters, b.parameters) && a.scope == b.scope &&
               a.generation == b.generation && a.serial == b.serial && a.slot == b.slot &&
               a.call == b.call && a.kind == b.kind && a.reserved == b.reserved && SameWindowOwner(a.windowOwner, b.windowOwner);
    }
    bool RowLocked(const Token& token) const {
        return token.scope == scope_ && token.slot < kSocketCapacity &&
            sockets_[token.slot].active && sockets_[token.slot].socket == token.socket &&
            sockets_[token.slot].generation == token.generation;
    }
    bool ActiveCallLocked(const Token& token, uint32_t kind) {
        if (token.call >= kCallCapacity || token.slot >= kSocketCapacity || token.kind != kind) {
            InvalidLocked(); return false;
        }
        if (!RowLocked(token) || !calls_[token.call].active ||
            callState_[token.call].load(std::memory_order_acquire) != token.serial) {
            StaleLocked(); return false;
        }
        if (!SameToken(calls_[token.call].token, token)) { InvalidLocked(); return false; }
        return true;
    }
    void ReleaseLocked(uint32_t call) {
        auto& pending = calls_[call]; if (!pending.active) return;
        if (RowLocked(pending.token) && sockets_[pending.token.slot].inFlight)
            --sockets_[pending.token.slot].inFlight;
        pending.active = false; callState_[call].store(0, std::memory_order_release);
    }
    void RetireCallsLocked(uint32_t slot) {
        for (uint32_t n = 0; n < kCallCapacity; ++n)
            if (calls_[n].active && calls_[n].token.slot == slot) {
                calls_[n].active = false; callState_[n].store(0, std::memory_order_release);
            }
        sockets_[slot].inFlight = 0;
    }
    void ReapLocked() {
        for (uint32_t n = 0; n < kCallCapacity; ++n)
            if (calls_[n].active && callState_[n].load(std::memory_order_acquire) ==
                (calls_[n].token.serial | kCompletedBit)) ReleaseLocked(n);
    }
    void MarkEnded(const Token& token) {
        if (!token || token.call >= kCallCapacity || token.serial >= kCompletedBit) return;
        uint32_t expected = token.serial;
        callState_[token.call].compare_exchange_strong(expected, token.serial | kCompletedBit,
                                                      std::memory_order_acq_rel, std::memory_order_relaxed);
    }

    std::atomic_flag lock_ = ATOMIC_FLAG_INIT;
    std::atomic<uint32_t> enabled_{0}, fault_{0}, contention_{0}, atomicOverflow_{0};
    uint32_t scope_ = 0, serial_ = 0, generation_ = 0;
    uint32_t full_ = 0, stale_ = 0, invalid_ = 0, overflow_ = 0;
    std::array<SocketFacts, kSocketCapacity> sockets_{};
    std::array<Call, kCallCapacity> calls_{};
    std::array<std::atomic<uint32_t>, kCallCapacity> callState_{};
};
} // namespace QqtSocketRegistration
