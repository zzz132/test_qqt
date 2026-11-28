#pragma once
// Optional facts about original registration calls. No extra socket IO,
// notification registration, message consumption or current-OS-state claim.
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <winsock2.h>
#include <windows.h>
#ifdef _MSC_VER
#pragma comment(lib, "User32.lib") // Owner query also links in existing ordinary CI import tests.
#endif
#include "socket_registration_facts.h"
#include "socket_registration_snapshot.h"
#include "socket_snapshot_channel.h"
#include <atomic>
#include <new>

namespace QqtSocketRegistrationObservation {
namespace facts = QqtSocketRegistration;
namespace channel = qqt_snapshot_channel;
static_assert(sizeof(Snapshot) <= channel::kCapacity, "independent registration channel bounded payload");
struct Errors {
    int winsock;
    DWORD win32;
    static Errors Capture() { return {WSAGetLastError(), GetLastError()}; }
    void Restore() const { SetLastError(win32); WSASetLastError(winsock); }
};
struct PreserveErrors {
    Errors errors = Errors::Capture();
    ~PreserveErrors() { errors.Restore(); }
};

class Observer {
  public:
    ~Observer() { if (stopSignal_) CloseHandle(stopSignal_); }
    bool Open() {
        PreserveErrors errors;
        if (!core.SetEnabled(true, GetTickCount64())) return false;
        if (!publisher_.Open(true, kSchema, channel::Channel::Registration).ok()) return false;
        stopSignal_ = OpenEventW(EVENT_MODIFY_STATE, FALSE,
            channel::ObjectNames(publisher_.identity(), channel::Channel::Registration).closed.c_str());
        if (!stopSignal_) { publisher_.Close(); return false; }
        MaybePublish();
        return true;
    }
    void Retire() {
        retired_.store(true, std::memory_order_release);
        if (stopSignal_) SetEvent(stopSignal_);
    }
    bool Retired() const { return retired_.load(std::memory_order_acquire); }
    struct PublicationOwnership {
        Observer& owner;
        ~PublicationOwnership() {
            if (owner.Retired()) owner.publisher_.Close();
            owner.publishing_.clear(std::memory_order_release);
        }
    };
    void ResetScope() {
        PreserveErrors errors;
        if (Retired()) return;
        // Sampling and publication share this gate. A busy reset stops this
        // optional channel rather than publishing a pre-reset table as fresh.
        if (publishing_.test_and_set(std::memory_order_acquire)) { Retire(); return; }
        PublicationOwnership ownership{*this};
        if (!core.Reset(GetTickCount64())) { Retire(); return; }
        nextPublication_.store(0, std::memory_order_relaxed);
        PublishLocked();
    }
    void Coverage(uint32_t bit, bool installed) {
        PreserveErrors errors;
        if (Retired()) return;
        // This metadata has its own single try gate. An omitted installation
        // observation stays Unknown; it must never delay a gameplay callback.
        if (coverageGate_.test_and_set(std::memory_order_acquire)) return;
        coverageKnown_ |= bit;
        coverageInstalled_ |= installed ? bit : 0;
        coverageRecordedAt_ = GetTickCount64();
        coverageGate_.clear(std::memory_order_release);
        nextPublication_.store(0, std::memory_order_relaxed);
        MaybePublish();
    }
    void MaybePublish() {
        PreserveErrors errors;
        if (Retired() || publishing_.test_and_set(std::memory_order_acquire)) return;
        PublicationOwnership ownership{*this};
        PublishLocked();
    }
    void PublishLocked() {
        if (Retired()) return;
        const uint64_t now = GetTickCount64();
        if (now < nextPublication_.load(std::memory_order_relaxed)) return;
        Snapshot snapshot{};
        if (!core.Snapshot(snapshot.registration, now)) return;
        snapshot.schema = kSchema;
        snapshot.version = kVersion;
        snapshot.bytes = sizeof(snapshot);
        if (!coverageGate_.test_and_set(std::memory_order_acquire)) {
            snapshot.coverageKnown = coverageKnown_;
            snapshot.coverageInstalled = coverageInstalled_;
            snapshot.coverageRecordedAt = coverageRecordedAt_;
            coverageGate_.clear(std::memory_order_release);
        } // All three stay zero/Unknown on contention, never a mixed pair.
#ifdef QQT_SOCKET_REGISTRATION_TEST
        if (afterSnapshotForTest) afterSnapshotForTest(afterSnapshotContextForTest);
#endif
        // Acquisition time is retained even if publication is delayed. These
        // records describe observed calls; they never assert an effective mask.
        if (!Retired()) publisher_.Publish(&snapshot, sizeof(snapshot), now);
        nextPublication_.store(now + 1000, std::memory_order_relaxed);
    }
    facts::Core core;
#ifdef QQT_SOCKET_REGISTRATION_TEST
    void (*afterSnapshotForTest)(void*) = nullptr;
    void* afterSnapshotContextForTest = nullptr;
#endif
  private:
#ifdef QQT_SOCKET_REGISTRATION_TEST
    friend struct TestAccess;
#endif
    channel::Publisher publisher_;
    HANDLE stopSignal_ = nullptr;
    std::atomic<bool> retired_{false};
    std::atomic_flag publishing_ = ATOMIC_FLAG_INIT;
    std::atomic<uint64_t> nextPublication_{0};
    std::atomic_flag coverageGate_ = ATOMIC_FLAG_INIT;
    uint32_t coverageKnown_ = 0, coverageInstalled_ = 0;
    uint64_t coverageRecordedAt_ = 0;
};

// Process-lifetime storage; an installed hook module is never unloaded.
inline std::atomic<Observer*> active{nullptr};
inline std::atomic<bool> attempted{false};
inline Observer* Active() {
    auto* observer = active.load(std::memory_order_acquire);
    return observer && !observer->Retired() ? observer : nullptr;
}
inline void ConfigureFromEnvironment() {
    PreserveErrors errors;
    if (attempted.exchange(true, std::memory_order_acq_rel)) return;
    wchar_t value[4]{};
    if (GetEnvironmentVariableW(L"QQT_SOCKET_REGISTER_OBSERVE", value, 4) != 1 || value[0] != L'1') return;
    auto* observer = new (std::nothrow) Observer;
    if (!observer) return;
    bool opened = false;
    try { opened = observer->Open(); } catch (...) { opened = false; }
    if (!opened) { delete observer; return; }
    active.store(observer, std::memory_order_release);
}
inline void MaybePublish() { if (auto* observer = Active()) observer->MaybePublish(); }
inline void ResetScope() { if (auto* observer = Active()) observer->ResetScope(); }
inline void Coverage(uint32_t bit, bool installed) {
    if (auto* observer = Active()) observer->Coverage(bit, installed);
}
inline void Created(SOCKET socket) {
    if (socket == INVALID_SOCKET) return;
    if (auto* observer = Active()) {
        PreserveErrors errors;
        if (!observer->core.Created(static_cast<uint64_t>(socket), GetTickCount64())) observer->Retire();
    }
}
struct CloseObservation { Observer* owner = nullptr; facts::Token token{}; };
inline CloseObservation BeforeClose(SOCKET socket) {
    if (auto* observer = Active()) {
        PreserveErrors errors;
        return {observer, observer->core.BeforeClose(static_cast<uint64_t>(socket))};
    }
    return {};
}
inline void AfterClose(const CloseObservation& observation, int result) {
    if (observation.owner && !observation.owner->Retired()) {
        PreserveErrors errors;
        observation.owner->core.AfterClose(observation.token, result, GetTickCount64());
        observation.owner->MaybePublish();
    }
}
#ifdef QQT_SOCKET_REGISTRATION_TEST
// Tests count calls while forwarding to the real system query. No production
// callback/clock replacement or owner-cache entry exists.
inline thread_local DWORD (WINAPI* windowOwnerQueryForTest)(HWND, LPDWORD) = nullptr;
#endif
inline facts::WindowOwnerSample SampleWindowOwner(HWND window) {
    PreserveErrors errors;
    facts::WindowOwnerSample sample{};
    sample.sampledAt = GetTickCount64();
    DWORD process = 0;
    SetLastError(ERROR_SUCCESS);
#ifdef QQT_SOCKET_REGISTRATION_TEST
    const auto query = windowOwnerQueryForTest ? windowOwnerQueryForTest : &GetWindowThreadProcessId;
    const DWORD thread = query(window, &process);
#else
    const DWORD thread = GetWindowThreadProcessId(window, &process);
#endif
    const DWORD error = GetLastError();
    if (thread && process) {
        sample.threadId = thread; sample.processId = process; sample.known = 1;
    } else sample.queryError = error; // Zero error still means Unknown, never owner zero.
    return sample;
}
// The query is a bounded before-call sample. HWND may be destroyed/reused
// immediately afterwards; no cache, owner lifetime or dispatch inference.
template<class Function>
int Call(facts::Source source, SOCKET socket, HWND window, unsigned message, long mask, Function function) {
    auto* observer = Active();
    facts::Token token{};
    const auto enteringErrors = Errors::Capture();
    if (observer) {
        const facts::Parameters parameters{static_cast<uint64_t>(reinterpret_cast<uintptr_t>(window)),
                                          message, static_cast<int32_t>(mask), GetCurrentThreadId(), source};
        const auto windowOwner = SampleWindowOwner(window);
        token = observer->core.Begin(static_cast<uint64_t>(socket), parameters, GetTickCount64(), windowOwner);
    }
    enteringErrors.Restore();
    // The original call is outside every observation lock and is invoked once.
    const int result = function(socket, window, message, mask);
    const auto nativeErrors = Errors::Capture();
    if (observer && !observer->Retired()) {
        observer->core.End(token, result, nativeErrors.winsock, nativeErrors.win32, GetTickCount64());
        observer->MaybePublish();
    }
    nativeErrors.Restore();
    return result;
}
} // namespace QqtSocketRegistrationObservation
