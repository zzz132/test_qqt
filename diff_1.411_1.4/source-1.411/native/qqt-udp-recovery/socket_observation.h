#pragma once
// Optional ordinary receive facts only. Never authorizes, rejects, decrypts or
// mutates a game packet. A successful API return is not gameplay application.
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <winsock2.h>
#include <ws2tcpip.h>
#include "socket_receive_facts.h"
#include "socket_capacity_snapshot.h"
#include "socket_snapshot_channel.h"
#include "socket_registration_observation.h"
#include "receive_call_progress.h"
#include <atomic>
#include <new>
#include <utility>

namespace QqtSocketObservation {
static_assert(std::atomic<uint64_t>::is_always_lock_free, "no hidden publication lock");
struct SocketErrors {
    int winsock;
    DWORD win32;
    static SocketErrors Capture() { return {WSAGetLastError(), GetLastError()}; }
    void Restore() const { SetLastError(win32); WSASetLastError(winsock); }
};
struct PreserveSocketErrors {
    SocketErrors saved = SocketErrors::Capture();
    ~PreserveSocketErrors() { saved.Restore(); }
};

class Observer {
  public:
    ~Observer() { if (stopSignal) CloseHandle(stopSignal); }
    bool Open(CapacitySource source = {}) {
        PreserveSocketErrors errors;
        capacitySource_ = source;
        const auto now = GetTickCount64();
        if (!core.SetEnabled(true, now)) return false;
        if (!publisher.Open(true, capacitySource_.Enabled() ? kCapacitySchema : kSchema).ok()) return false;
        // This extra signal handle is stable for this Observer's whole lifetime.
        // A contended reset can stop readers without waiting for Publish's
        // lifetime lock. Active observers are never destroyed from DllMain.
        stopSignal = OpenEventW(EVENT_MODIFY_STATE, FALSE,
            qqt_snapshot_channel::ObjectNames(publisher.identity()).closed.c_str());
        if (!stopSignal) { publisher.Close(); return false; }
        MaybePublish();
        return true;
    }
    struct PublicationOwnership {
        Observer& owner;
        ~PublicationOwnership() {
            // The gate is the sole entry to Publish after Open. Thus no other
            // publisher can hold lifetime_ here. Busy reset only signals stop;
            // the gate owner releases transport resources after its own call.
            if (owner.retired.load(std::memory_order_acquire)) owner.publisher.Close();
            owner.publicationGate.clear(std::memory_order_release);
        }
    };
    void RetireWithoutWaiting() {
        retired.store(true, std::memory_order_release);
        if (stopSignal) SetEvent(stopSignal);
    }
    void MaybePublish() {
        PreserveSocketErrors errors;
        if (retired.load(std::memory_order_acquire)) return;
        if (publicationGate.test_and_set(std::memory_order_acquire)) return;
        PublicationOwnership ownership{*this};
        PublishLocked();
    }
    // Requires publicationGate. The gate spans sampling AND publication, so
    // another publisher/reset cannot overtake an acquired snapshot.
    void PublishLocked() {
        if (retired.load(std::memory_order_acquire)) return;
        const auto now = GetTickCount64();
        uint64_t next = nextPublication.load(std::memory_order_relaxed);
        if (now < next || !nextPublication.compare_exchange_strong(next, now + 1000,
                std::memory_order_relaxed)) return;
        Snapshot copy{};
        if (!core.Snapshot(copy, now)) return;
#ifdef QQT_SOCKET_OBSERVATION_TEST
        if (afterSnapshotForTest) afterSnapshotForTest(afterSnapshotContextForTest);
#endif
        // Preserve the acquisition time even if this thread is delayed. A fresh
        // publication cannot make an old table fresh. This is not event time.
        if (!retired.load(std::memory_order_acquire)) {
            if (capacitySource_.Enabled()) {
                auto extended = ExtendCapacitySnapshot(copy);
                // Each callback tries one independent lock after Core.Snapshot
                // released its lock. No combined atomic table snapshot is claimed.
                if (!capacitySource_.recoveryHistory(capacitySource_.context, GetTickCount64(), extended.recoveryHistory))
                    extended.recoveryHistory = {};
                if (!capacitySource_.socketGenerations(capacitySource_.context, GetTickCount64(), extended.socketGenerations))
                    extended.socketGenerations = {};
                if (!retired.load(std::memory_order_acquire))
                    publisher.Publish(&extended, sizeof(extended), copy.sampledAt);
            } else publisher.Publish(&copy, sizeof(copy), copy.sampledAt);
        }
    }
    void ResetScope() {
        PreserveSocketErrors errors;
        if (retired.load(std::memory_order_acquire)) return;
        if (publicationGate.test_and_set(std::memory_order_acquire)) {
            RetireWithoutWaiting();
            return;
        }
        PublicationOwnership ownership{*this};
        if (!core.Reset(GetTickCount64())) {
            // Stop diagnostics on an unconfirmed reset. Gameplay proceeds.
            RetireWithoutWaiting();
            return;
        }
        nextPublication.store(0, std::memory_order_relaxed);
        PublishLocked();
    }
    void RefreshMetadata(const Token& token, SOCKET socket) {
        PreserveSocketErrors errors;
        if (retired.load(std::memory_order_acquire)) return;
        if (!core.MetadataDue(token, GetTickCount64())) return;
        const auto querySampleTick = GetTickCount64();
        Metadata metadata{};
        sockaddr_storage address{};
        int size = sizeof(address);
        if (::getsockname(socket, reinterpret_cast<sockaddr*>(&address), &size) == 0) {
            if (address.ss_family == AF_INET && size >= static_cast<int>(sizeof(sockaddr_in))) {
                metadata.localPort = ntohs(reinterpret_cast<const sockaddr_in*>(&address)->sin_port);
                metadata.knownMask |= KnownLocalPort;
            } else if (address.ss_family == AF_INET6 && size >= static_cast<int>(sizeof(sockaddr_in6))) {
                metadata.localPort = ntohs(reinterpret_cast<const sockaddr_in6*>(&address)->sin6_port);
                metadata.knownMask |= KnownLocalPort;
            }
        }
        address = {}; size = sizeof(address);
        if (::getpeername(socket, reinterpret_cast<sockaddr*>(&address), &size) == 0) {
            if (address.ss_family == AF_INET && size >= static_cast<int>(sizeof(sockaddr_in))) {
                metadata.peerPort = ntohs(reinterpret_cast<const sockaddr_in*>(&address)->sin_port);
                metadata.knownMask |= KnownPeerPort;
            } else if (address.ss_family == AF_INET6 && size >= static_cast<int>(sizeof(sockaddr_in6))) {
                metadata.peerPort = ntohs(reinterpret_cast<const sockaddr_in6*>(&address)->sin6_port);
                metadata.knownMask |= KnownPeerPort;
            }
        }
        int type = 0; size = sizeof(type);
        if (::getsockopt(socket, SOL_SOCKET, SO_TYPE, reinterpret_cast<char*>(&type), &size) == 0) {
            metadata.socketType = type; metadata.knownMask |= KnownType;
        }
        core.SetMetadata(token, metadata, querySampleTick);
    }
    Core core;
    qqt_snapshot_channel::Publisher publisher;
    std::atomic<bool> retired{false};
    std::atomic<uint64_t> nextPublication{0};
    std::atomic_flag publicationGate = ATOMIC_FLAG_INIT;
    HANDLE stopSignal = nullptr;
#ifdef QQT_SOCKET_OBSERVATION_TEST
    void (*afterSnapshotForTest)(void*) = nullptr;
    void* afterSnapshotContextForTest = nullptr;
#endif
  private:
    CapacitySource capacitySource_{}; // Immutable after Open; context outlives this observer.
};

// Process-lifetime storage, not a static/TLS RAII object. No destructor takes
// locks from DllMain. The OS reclaims this bounded allocation/handles on exit;
// readers pin the process handle and reject retained views after exit.
// Unloading an installed hook module is not supported by this interface.
inline std::atomic<Observer*> activeObserver{nullptr};
inline std::atomic<bool> configurationAttempted{false};
struct ReceiveObservation { Observer* owner = nullptr; Token token{}; };
inline Observer* Active() {
    auto* observer = activeObserver.load(std::memory_order_acquire);
    return observer && !observer->retired.load(std::memory_order_acquire) ? observer : nullptr;
}
inline void ConfigureFromEnvironment(CapacitySource source = {}) {
    PreserveSocketErrors errors;
    if (configurationAttempted.exchange(true, std::memory_order_acq_rel)) return;
    wchar_t option[4]{};
    if (GetEnvironmentVariableW(L"QQT_SOCKET_OBSERVE", option, 4) != 1 || option[0] != L'1') return;
    auto* observer = new (std::nothrow) Observer;
    if (!observer) return;
    bool ready = false;
    try { ready = observer->Open(source); } catch (...) { ready = false; }
    if (!ready) { delete observer; return; }
    activeObserver.store(observer, std::memory_order_release);
}
inline void ResetScope() {
    if (auto* observer = Active()) observer->ResetScope();
    QqtSocketRegistrationObservation::ResetScope();
}
inline void MaybePublish() {
    if (auto* observer = Active()) observer->MaybePublish();
    QqtSocketRegistrationObservation::MaybePublish();
}
inline void ObservedCreation(SOCKET socket) {
    if (socket == INVALID_SOCKET) return;
    if (auto* observer = Active()) {
        PreserveSocketErrors errors;
        if (!observer->core.ObservedCreation(static_cast<uint64_t>(socket), GetTickCount64()))
            observer->RetireWithoutWaiting();
    }
}
inline bool IsType2Return(const char* buffer, int capacity, int result, bool datagram, int flags) {
    if (!datagram || (flags & MSG_PEEK) || !buffer || result < 18 || result > capacity) return false;
    const auto* bytes = reinterpret_cast<const unsigned char*>(buffer);
    return (int(bytes[0]) * 256 + bytes[1]) == result && bytes[13] == 0 && bytes[14] == 2;
}
template<class Function>
int ReceiveCall(Api api, SOCKET socket, char* buffer, int capacity, int flags, Function&& function) {
    auto* observer = Active();
    bool datagram = false;
    if (!observer) {
        const int result = function(ReceiveObservation{}, datagram);
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::BeforeRegistrationPublication);
        QqtSocketRegistrationObservation::MaybePublish();
        QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::AfterRegistrationPublication);
        return result;
    }
    ReceiveObservation observation{observer, {}};
    {
        PreserveSocketErrors errors;
        observation.token = observer->core.Begin(api, static_cast<uint64_t>(socket), capacity, flags, GetTickCount64());
    }
    const int result = function(observation, datagram);
    PreserveSocketErrors errors;
    observer->core.End(observation.token, result, errors.saved.winsock,
        IsType2Return(buffer, capacity, result, datagram, flags), GetTickCount64());
    QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::BeforeMetadata);
    observer->RefreshMetadata(observation.token, socket);
    QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::AfterMetadata);
    QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::BeforeReceivePublication);
    observer->MaybePublish();
    QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::AfterReceivePublication);
    QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::BeforeRegistrationPublication);
    QqtSocketRegistrationObservation::MaybePublish();
    QqtReceiveProgress::Mark(QqtReceiveProgress::Phase::AfterRegistrationPublication);
    return result;
}
template<class Function, class... Arguments>
int RawCall(const ReceiveObservation& observation, Function function, Arguments&&... arguments) {
    const int result = QqtReceiveProgress::InvokeNative(function,std::forward<Arguments>(arguments)...);
    if (observation.owner && !observation.owner->retired.load(std::memory_order_acquire)) {
        PreserveSocketErrors errors;
        observation.owner->core.RawResult(observation.token, result, errors.saved.winsock);
    }
    return result;
}
inline void Control(const ReceiveObservation& observation, ControlKind kind, bool consumed) {
    if (observation.owner && !observation.owner->retired.load(std::memory_order_acquire)) {
        PreserveSocketErrors errors;
        observation.owner->core.Control(observation.token, kind, consumed);
    }
}
inline void Decompressed(const ReceiveObservation& observation) {
    if (observation.owner && !observation.owner->retired.load(std::memory_order_acquire)) {
        PreserveSocketErrors errors;
        observation.owner->core.Decompressed(observation.token);
    }
}
inline void Rejected(const ReceiveObservation& observation) {
    if (observation.owner && !observation.owner->retired.load(std::memory_order_acquire)) {
        PreserveSocketErrors errors;
        observation.owner->core.Rejected(observation.token);
    }
}
inline ReceiveObservation BeforeClose(SOCKET socket) {
    if (auto* observer = Active()) {
        PreserveSocketErrors errors;
        return {observer, observer->core.FindForClose(static_cast<uint64_t>(socket))};
    }
    return {};
}
inline void AfterClose(const ReceiveObservation& observation, int result) {
    if (observation.owner && !observation.owner->retired.load(std::memory_order_acquire)) {
        PreserveSocketErrors errors;
        observation.owner->core.Closed(observation.token, result == 0, GetTickCount64());
        observation.owner->MaybePublish();
    }
}
} // namespace QqtSocketObservation
