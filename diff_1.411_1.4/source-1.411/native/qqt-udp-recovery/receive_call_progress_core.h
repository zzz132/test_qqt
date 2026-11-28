#pragma once
// Candidate only. No OS, callbacks, allocation, sockets, clocks or publication.
#include <array>
#include <atomic>
#include <cstddef>
#include <cstdint>
#include <limits>
#include <type_traits>

namespace QqtReceiveProgress {
constexpr uint32_t kSchema = 0x31504352; // RCP1
constexpr uint32_t kVersion = 1;
constexpr uint32_t kSlots = 24;
enum class Api : uint32_t { RecvFrom = 1, Recv = 2, MfcRecvFrom = 3, MfcRecv = 4 };
enum class Phase : uint32_t {
    HookEntered = 1, BeforeGeneration, AfterGeneration, BeforePoll, AfterPoll,
    BeforeNative, AfterNative, BeforeCodec, AfterCodec, BeforeMetadata,
    AfterMetadata, BeforeReceivePublication, AfterReceivePublication,
    BeforeRegistrationPublication, AfterRegistrationPublication,
    WrapperExitReached, Unwound, ExitResultUnknown
};
enum class Outcome : uint32_t { Pending = 0, NormalExitBoundary = 1, Unwound = 2, ExitResultUnknown = 3 };
enum Loss : uint32_t {
    Contention = 1u, Capacity = 2u, Saturated = 4u, InvalidInput = 8u,
    ResetUncertain = 16u, ActiveInvalidated = 32u, TickOrderUnknown = 64u,
    SerialExhausted = 128u, ContentionCountUnknown = 256u, EndDetailsLost = 512u
};
struct Parameters {
    uint64_t socket;
    uint32_t api, threadId;
    int32_t capacity, flags;
};
struct ResultFacts { int32_t result, winsock; uint32_t win32, known; };
struct alignas(8) Row {
    uint64_t id, scope;
    Parameters parameters;
    uint64_t enteredTick, phaseTick, exitTick;
    uint32_t phase, active, outcome, nativeOrdinal;
    uint32_t nativeStarted, nativeReturned;
    ResultFacts lastNative, finalResult;
    uint32_t reserved[2];
};
struct alignas(8) Header {
    uint32_t schema, version, bytes, headerBytes;
    uint32_t rowBytes, capacity, rowCount, enabled;
    uint64_t scope, sampledTick, scopeStartedTick, lastCallId;
    uint64_t acceptedBegins, normalExitBoundaries, unwinds, resets;
    uint64_t retiredCompleted, staleOperations, invalidInputs, droppedFull;
    uint64_t resetInvalidatedActive, phaseUpdates, nativeStarted, nativeReturned;
    uint32_t activeObserved, lossBits, droppedContentionLowerBound, reserved;
};
struct alignas(8) Snapshot { Header header; std::array<Row, kSlots> rows; };
static_assert(sizeof(Parameters) == 24 && sizeof(ResultFacts) == 16, "fixed ABI");
static_assert(sizeof(Row) == 128 && sizeof(Header) == 176, "fixed x86/x64 ABI");
static_assert(sizeof(Snapshot) == 3248 && sizeof(Snapshot) <= 4096, "bounded third-channel ABI");
static_assert(offsetof(Row, parameters) == 16 && offsetof(Row, lastNative) == 88, "fixed offsets");
static_assert(std::is_standard_layout<Snapshot>::value && std::is_trivially_copyable<Snapshot>::value, "POD only");
static_assert(std::atomic<uint32_t>::is_always_lock_free && std::atomic<bool>::is_always_lock_free, "no hidden atomic locks");
static_assert(std::atomic<uint64_t>::is_always_lock_free, "terminal evidence is lock-free on both targets");
struct Token {
    uint64_t scope = 0, id = 0;
    uint32_t slot = kSlots;
    explicit operator bool() const noexcept { return id != 0 && slot < kSlots; }
};

class Core {
  public:
    bool Enabled() const noexcept { return enabled_.load(std::memory_order_acquire); }
    // Lifecycle only. False takes effect even if the try-lock fails. No native state reset.
    bool SetEnabled(bool value, uint64_t tick) noexcept {
        if (!value) enabled_.store(false, std::memory_order_release);
        Guard guard(*this); if (!guard) { AddLoss(ResetUncertain); return false; }
        if (value && Enabled()) return true;
        if (!NewScope(tick)) return false;
        enabled_.store(value, std::memory_order_release);
        return true;
    }
    bool Reset(uint64_t tick) noexcept {
        Guard guard(*this); if (!guard) { AddLoss(ResetUncertain); return false; }
        return NewScope(tick);
    }
    Token Begin(Parameters p, uint64_t tick) noexcept {
        if (!Enabled()) return {};
        Guard guard(*this); if (!guard || !Enabled()) return {};
        ReconcileAll();
        if (p.api < 1 || p.api > 4 || !p.threadId || !tick) {
            Increment(invalidInputs_); AddLoss(InvalidInput); return {};
        }
        if (serial_ == UINT64_MAX) { AddLoss(SerialExhausted); return {}; }
        uint32_t slot = kSlots;
        for (uint32_t i = 0; i < kSlots; ++i) if (!rows_[i].id) { slot = i; break; }
        if (slot == kSlots) {
            for (uint32_t i = 0; i < kSlots; ++i) {
                if (!rows_[i].active && (slot == kSlots || rows_[i].id < rows_[slot].id)) slot = i;
            }
        }
        if (slot == kSlots) { Increment(droppedFull_); AddLoss(Capacity); return {}; }
        if (rows_[slot].id) Increment(retiredCompleted_);
        rows_[slot] = {};
        auto& r = rows_[slot]; r.id = ++serial_; r.scope = scope_; r.parameters = p;
        r.enteredTick = r.phaseTick = tick; r.phase = static_cast<uint32_t>(Phase::HookEntered); r.active = 1;
        Increment(acceptedBegins_);
        completion_[slot].store(r.id,std::memory_order_release);
        return {scope_, r.id, slot};
    }
    bool Step(Token token, Phase phase, uint64_t tick) noexcept {
        if (!Enabled()) return false;
        Guard guard(*this); if (!guard) return false;
        Row* r = Current(token); if (!r) return false;
        const uint32_t p = static_cast<uint32_t>(phase);
        if (p < 2 || p > static_cast<uint32_t>(Phase::AfterRegistrationPublication) || phase == Phase::AfterNative) {
            Increment(invalidInputs_); AddLoss(InvalidInput); return false;
        }
        Mark(*r, phase, tick);
        if (phase == Phase::BeforeNative) {
            Increment32(r->nativeOrdinal); Increment32(r->nativeStarted); Increment(nativeStarted_);
        }
        return true;
    }
    bool NativeReturned(Token token, ResultFacts result, uint64_t tick) noexcept {
        if (!Enabled()) return false;
        Guard guard(*this); if (!guard) return false;
        Row* r = Current(token); if (!r) return false;
        result.known = 1; r->lastNative = result;
        Mark(*r, Phase::AfterNative, tick); Increment32(r->nativeReturned); Increment(nativeReturned_);
        return true;
    }
    bool Exit(Token token, ResultFacts result, uint64_t tick) noexcept {
        return Finish(token, Outcome::NormalExitBoundary, result, tick);
    }
    bool Unwind(Token token, uint64_t tick) noexcept {
        return Finish(token, Outcome::Unwound, {}, tick);
    }
    bool UnknownExit(Token token, uint64_t tick) noexcept {
        return Finish(token, Outcome::ExitResultUnknown, {}, tick);
    }
    bool TrySnapshot(Snapshot& out, uint64_t tick) noexcept {
        Guard guard(*this); if (!guard) return false;
        ReconcileAll();
        out = {};
        auto& h = out.header;
        h.schema=kSchema; h.version=kVersion; h.bytes=sizeof(Snapshot); h.headerBytes=sizeof(Header);
        h.rowBytes=sizeof(Row); h.capacity=kSlots; h.enabled=Enabled() ? 1u : 0u;
        h.scope=scope_; h.sampledTick=tick; h.scopeStartedTick=scopeStarted_; h.lastCallId=serial_;
        h.acceptedBegins=acceptedBegins_; h.normalExitBoundaries=normalExits_; h.unwinds=unwinds_; h.resets=resets_;
        h.retiredCompleted=retiredCompleted_; h.staleOperations=stale_; h.invalidInputs=invalidInputs_; h.droppedFull=droppedFull_;
        h.resetInvalidatedActive=invalidatedActive_; h.phaseUpdates=updates_; h.nativeStarted=nativeStarted_; h.nativeReturned=nativeReturned_;
        h.lossBits=loss_.load(std::memory_order_acquire);
        h.droppedContentionLowerBound=contention_.load(std::memory_order_relaxed);
        if (h.droppedContentionLowerBound) h.lossBits|=Contention;
        out.rows=rows_;
        if (!tick || tick<scopeStarted_) h.lossBits|=TickOrderUnknown;
        for (const auto& r:rows_) if (r.id) {
            ++h.rowCount; h.activeObserved+=r.active ? 1u : 0u;
            // Caller clocks can precede lock acquisition. This sample alone is
            // time-uncertain; never replace an event time with a guessed max/now.
            if (tick<r.enteredTick || tick<r.phaseTick || tick<r.exitTick) h.lossBits|=TickOrderUnknown;
        }
        return true;
    }
  private:
#ifdef QQT_RECEIVE_PROGRESS_TEST
    friend struct TestAccess;
#endif
    struct Guard {
        Core& owner; bool held;
        explicit Guard(Core& c) noexcept : owner(c), held(!c.gate_.test_and_set(std::memory_order_acquire)) {
            if (!held) c.MissedLock();
        }
        ~Guard() { if (held) owner.gate_.clear(std::memory_order_release); }
        explicit operator bool() const noexcept { return held; }
    };
    void AddLoss(uint32_t bits) noexcept { loss_.fetch_or(bits, std::memory_order_relaxed); }
    void MissedLock() noexcept {
        AddLoss(Contention);
        uint32_t before=contention_.load(std::memory_order_relaxed);
        if (before==UINT32_MAX) { AddLoss(Saturated); return; }
        // One CAS only. Concurrent misses are a lower bound, never a spin loop.
        if (!contention_.compare_exchange_strong(before,before+1,std::memory_order_relaxed)) AddLoss(ContentionCountUnknown);
    }
    void Increment(uint64_t& n) noexcept { if (n==UINT64_MAX) AddLoss(Saturated); else ++n; }
    void Increment32(uint32_t& n) noexcept { if (n==UINT32_MAX) AddLoss(Saturated); else ++n; }
    bool NewScope(uint64_t tick) noexcept {
        if (scope_==UINT64_MAX) { enabled_.store(false,std::memory_order_release); AddLoss(SerialExhausted); return false; }
        ReconcileAll();
        for (const auto& r:rows_) if (r.active) { Increment(invalidatedActive_); AddLoss(ActiveInvalidated); }
        for (auto& state:completion_) state.store(0,std::memory_order_release);
        ++scope_; rows_={}; scopeStarted_=tick; Increment(resets_);
        scopeMirror_.store(scope_,std::memory_order_release); // old completion ids were cleared first
        return true;
    }
    Row* Current(Token t) noexcept {
        if (t.slot<kSlots) ReconcileSlot(t.slot);
        if (t.slot>=kSlots || t.scope!=scope_ || !t.id || rows_[t.slot].id!=t.id || !rows_[t.slot].active) {
            Increment(stale_); return nullptr;
        }
        return &rows_[t.slot];
    }
    void Mark(Row& r,Phase p,uint64_t tick) noexcept {
        if (!tick || tick<r.phaseTick) AddLoss(TickOrderUnknown);
        r.phase=static_cast<uint32_t>(p); r.phaseTick=tick; Increment(updates_);
    }
    bool Finish(Token token,Outcome outcome,ResultFacts result,uint64_t tick) noexcept {
        if (!Enabled()) return false;
        Guard guard(*this);
        if (!guard) {
            if (token && token.slot<kSlots && token.scope==scopeMirror_.load(std::memory_order_acquire)) {
                uint64_t expected=token.id;
                // Never an arbitrary store: stale scope/id cannot clear a new owner.
                if (completion_[token.slot].compare_exchange_strong(expected,0,std::memory_order_acq_rel))
                    AddLoss(EndDetailsLost);
            }
            return false;
        }
        Row* r=Current(token); if (!r) return false;
        const Phase phase=outcome==Outcome::NormalExitBoundary ? Phase::WrapperExitReached :
            (outcome==Outcome::Unwound ? Phase::Unwound : Phase::ExitResultUnknown);
        Mark(*r,phase,tick); r->active=0; r->outcome=static_cast<uint32_t>(outcome); r->exitTick=tick;
        if (outcome==Outcome::NormalExitBoundary) { result.known=1; r->finalResult=result; Increment(normalExits_); }
        else if (outcome==Outcome::Unwound) Increment(unwinds_);
        completion_[token.slot].store(0,std::memory_order_release);
        return true;
    }
    void ReconcileSlot(uint32_t slot) noexcept {
        auto& r=rows_[slot];
        if (!r.active || completion_[slot].load(std::memory_order_acquire)!=0) return;
        // Positive terminal arrival, unknown outcome/result/time. Never invent now,
        // a normal exit or a completed native call; never reclaim a real active id.
        r.active=0; r.outcome=static_cast<uint32_t>(Outcome::ExitResultUnknown);
        r.phase=static_cast<uint32_t>(Phase::ExitResultUnknown);
        r.phaseTick=0; r.exitTick=0; r.finalResult={};
        AddLoss(EndDetailsLost); Increment(updates_);
    }
    void ReconcileAll() noexcept { for (uint32_t i=0;i<kSlots;++i) ReconcileSlot(i); }
    std::atomic<bool> enabled_{false};
    std::atomic_flag gate_=ATOMIC_FLAG_INIT;
    std::atomic<uint32_t> loss_{0},contention_{0};
    std::array<Row,kSlots> rows_{};
    std::array<std::atomic<uint64_t>,kSlots> completion_{}; // Not part of any wire ABI.
    std::atomic<uint64_t> scopeMirror_{1}; // Authenticates busy Finish without reading protected rows.
    uint64_t scope_=1,scopeStarted_=0,serial_=0;
    uint64_t acceptedBegins_=0,normalExits_=0,unwinds_=0,resets_=0,retiredCompleted_=0,stale_=0;
    uint64_t invalidInputs_=0,droppedFull_=0,invalidatedActive_=0,updates_=0,nativeStarted_=0,nativeReturned_=0;
};

inline bool Validate(const Snapshot& s) noexcept {
    const auto& h=s.header;
    if (h.schema!=kSchema || h.version!=kVersion || h.bytes!=sizeof(Snapshot) || h.headerBytes!=sizeof(Header) ||
        h.rowBytes!=sizeof(Row) || h.capacity!=kSlots || h.rowCount>kSlots || h.enabled>1 || !h.scope || h.reserved || (h.lossBits&~1023u)) return false;
    uint32_t count=0,active=0;
    for (const auto& r:s.rows) {
        if (!r.id) continue;
        ++count; active+=r.active ? 1u : 0u;
        if (r.scope!=h.scope || r.id>h.lastCallId || r.parameters.api<1 || r.parameters.api>4 || !r.parameters.threadId ||
            r.active>1 || r.phase<1 || r.phase>static_cast<uint32_t>(Phase::ExitResultUnknown) ||
            r.outcome>3 || r.lastNative.known>1 || r.finalResult.known>1 || r.reserved[0] || r.reserved[1]) return false;
        if (r.active && (r.outcome || r.exitTick || r.finalResult.known)) return false;
        if (r.outcome==static_cast<uint32_t>(Outcome::NormalExitBoundary) &&
            (!r.finalResult.known || r.phase!=static_cast<uint32_t>(Phase::WrapperExitReached))) return false;
        if (!r.active && !r.outcome) return false;
        if (r.outcome==static_cast<uint32_t>(Outcome::Unwound) &&
            (r.phase!=static_cast<uint32_t>(Phase::Unwound) || r.finalResult.known)) return false;
        if (r.outcome==static_cast<uint32_t>(Outcome::ExitResultUnknown)) {
            if (r.phase!=static_cast<uint32_t>(Phase::ExitResultUnknown) || r.finalResult.known) return false;
            if (!r.phaseTick && (!(h.lossBits&EndDetailsLost) || r.exitTick)) return false;
        }
    }
    return count==h.rowCount && active==h.activeObserved;
}
} // namespace QqtReceiveProgress
