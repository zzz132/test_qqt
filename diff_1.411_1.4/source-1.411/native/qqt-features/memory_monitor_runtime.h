#pragma once
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <string>
#include "memory_runtime_health.h"
#include "adventure_notices.h"
#include "../qqt-adventure-security/hooks.h"

// Compatibility facade for existing native/Python entry points. Qualification
// is startup-only: do not create a runtime timer, worker, sampler or session.
// Adventure notices and their original installation/result remain independent.
namespace QqtMemoryRuntime {
static_assert(sizeof(void*) == 4, "Original client requires x86 ABI");
inline bool InstallOnUI() { return false; }
inline bool RetryOnOwner() { return false; }
inline void CloseMaterial() {}
inline void InstallSession(const QqtAdventureSecurity::SessionMaterial&, bool) {}

inline bool ExistingNoticeReady(bool supported) {
    return supported && QqtAdventureNotices::Install();
}
inline std::string ExistingNotice(bool supported) {
    (void)ExistingNoticeReady(supported);
    return QqtAdventureNotices::Pop();
}
inline RuntimeHealth Health() {
    RuntimeHealth result;
    result.reason = UnavailableReason::StartupOnlyMode;
    return result;
}
inline std::string DiagnosticJSON() {
    // Explicitly disabled, never manufacture a successful memory measurement.
    return "{\"version\":1,\"startup_only\":true,\"state\":0,\"reason\":16,"
           "\"timer_registered\":false,\"session_available\":false,"
           "\"registration_attempts\":0,\"callbacks\":0,"
           "\"sampling_attempted\":0,\"sampling_completed\":0,"
           "\"sampling_channels\":0,\"native_send_attempts\":0}";
}
}
