#pragma once
// Opt-in, bounded ordinary transport counters. Never contains packet payloads,
// login keys, session identities, MACs, or pointers into game objects.
#ifdef QQT_UDP_RECOVERY_DIAGNOSTICS
#include <windows.h>
#include <cstdint>
namespace QqtUDPRecovery {
struct DiagnosticCounters {
    uint32_t magic = 0x31444751; // QGD1
    uint32_t size = sizeof(DiagnosticCounters);
    volatile LONG sends = 0, connectedSends = 0, probes = 0;
    volatile LONG badArguments = 0, badFamily = 0, badLength = 0, badType = 0;
    volatile LONG badPresenceLength = 0, badIdentity = 0, roomSeen = 0;
    volatile LONG badRoomShape = 0, badRoomPeer = 0, badRoomChecksum = 0;
    volatile LONG learnedServer = 0, emittedProbe = 0;
    volatile LONG lastLength = 0, lastDeclared = 0, lastType = 0;
    volatile LONG lastFamily = 0, lastAddressLength = 0;
};
static_assert(sizeof(DiagnosticCounters) == 88, "Keep the diagnostic reader ABI bounded");
inline DiagnosticCounters diagnosticCounters;
}
#define QQT_RECOVERY_DIAG_INC(field) InterlockedIncrement(&QqtUDPRecovery::diagnosticCounters.field)
#define QQT_RECOVERY_DIAG_SET(field, value) InterlockedExchange(&QqtUDPRecovery::diagnosticCounters.field, static_cast<LONG>(value))
#else
#define QQT_RECOVERY_DIAG_INC(field) ((void)0)
#define QQT_RECOVERY_DIAG_SET(field, value) ((void)0)
#endif
