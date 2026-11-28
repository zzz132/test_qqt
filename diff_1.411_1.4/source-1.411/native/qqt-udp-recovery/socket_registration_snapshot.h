#pragma once
#include "socket_registration_facts.h"
#include <cstddef>

// Frozen legacy wire layouts: read-only compatibility, never a v2 producer.
namespace QqtSocketRegistration { namespace Legacy {
constexpr uint32_t kSchema = 0x31475352u, kVersion = 1;
struct alignas(8) RegistrationFacts {
    Parameters parameters;
    uint64_t enteredAt, completedAt;
    uint32_t serial, known, completionKnown;
    int32_t result, wsaError;
    uint32_t win32Error;
};
struct alignas(8) SocketFacts {
    uint64_t socket, lifetimeStartedAt;
    uint32_t generation, active, lifetimeKnown, closeSucceededKnown;
    uint32_t orderUnknown, incomplete;
    uint32_t attempts, succeeded, failed, successfulCancels, failedClose, inFlight;
    RegistrationFacts lastAttempt, lastObservedSuccessfulRegistration;
};
struct alignas(8) Snapshot {
    uint32_t schema, version, bytes, capacity;
    uint32_t enabled, incomplete, overflow, scope;
    uint32_t droppedContention, droppedFull, staleTokens, invalidInputs;
    uint64_t sampledAt;
    uint32_t lastCallSerial, lastSlotGeneration;
    SocketFacts sockets[kSocketCapacity];
};
static_assert(sizeof(RegistrationFacts) == 64 && sizeof(SocketFacts) == 192 && sizeof(Snapshot) == 3136, "frozen RSG1 ABI");
static_assert(offsetof(Snapshot, sockets) == 64 && offsetof(SocketFacts, lastAttempt) == 64, "frozen RSG1 offsets");
} }
namespace QqtSocketRegistrationObservation {
constexpr uint32_t kSchema = 0x324f5352, kVersion = 2; // RSO2/RSG2
enum : uint32_t { TenQQtCoverage = 1, MfcCoverage = 2 };
struct alignas(8) Snapshot {
    uint32_t schema, version, bytes, reserved;
    uint32_t coverageKnown, coverageInstalled;
    uint64_t coverageRecordedAt;
    QqtSocketRegistration::Snapshot registration;
};
namespace Legacy {
constexpr uint32_t kSchema = 0x314f5352, kVersion = 1;
struct alignas(8) Snapshot {
    uint32_t schema, version, bytes, reserved;
    uint32_t coverageKnown, coverageInstalled;
    uint64_t coverageRecordedAt;
    QqtSocketRegistration::Legacy::Snapshot registration;
};
static_assert(sizeof(Snapshot) == 3168 && offsetof(Snapshot, registration) == 32, "frozen RSO1 ABI");
}
static_assert(offsetof(Snapshot, registration) == 32, "fixed RSO2 header");
static_assert(sizeof(Snapshot) == 3936, "fixed RSO2 payload");
static_assert(std::is_pod<Snapshot>::value && std::is_trivially_copyable<Snapshot>::value, "POD only");
} // namespace QqtSocketRegistrationObservation
