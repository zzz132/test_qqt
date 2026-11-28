// Pure self-owned memory tests. No Windows headers, sockets, DLLs, or game code.
#include "socket_registration_facts.h"
#include <atomic>
#include <cstdio>
#include <stdexcept>
#include <thread>

namespace QqtSocketRegistration {
struct TestAccess {
    static bool Lock(Core& core) { return !core.lock_.test_and_set(std::memory_order_acquire); }
    static void Unlock(Core& core) { core.lock_.clear(std::memory_order_release); }
    static void Serial(Core& core) { core.serial_ = kCompletedBit - 1; }
    static void Generation(Core& core) { core.generation_ = UINT32_MAX; }
    static void Scope(Core& core) { core.scope_ = UINT32_MAX; }
    static void LostCounterWithoutFlag(Core& core) {
        core.contention_.store(1); core.fault_.store(0);
    }
    static void SaturateContention(Core& core) {
        core.contention_.store(UINT32_MAX); core.fault_.store(0);
    }
    static void SaturateRow(Core& core, const Token& token) {
        auto& row = core.sockets_[token.slot];
        row.attempts = row.succeeded = row.successfulCancels = row.failedClose = UINT32_MAX;
    }
};
} // namespace QqtSocketRegistration
using namespace QqtSocketRegistration;

static void Require(bool ok, const char* message) { if (!ok) throw std::runtime_error(message); }
static Parameters Params(int32_t mask = 33, Source source = Source::TenQQt, uint32_t thread = 77) {
    return {UINT64_C(0x12345678abcdef01), 0x8123u, mask, thread, source};
}
static QqtSocketRegistration::Snapshot Take(Core& core, uint64_t tick = 10000) {
    QqtSocketRegistration::Snapshot result{};
    Require(core.Snapshot(result, tick), "uncontended snapshot failed"); return result;
}
static const SocketFacts& Row(const QqtSocketRegistration::Snapshot& snapshot, uint64_t socket) {
    for (const auto& row : snapshot.sockets)
        if (row.generation && row.socket == socket) return row;
    throw std::runtime_error("socket row absent");
}
static uint32_t Count(const QqtSocketRegistration::Snapshot& snapshot, bool activeOnly = false) {
    uint32_t count = 0;
    for (const auto& row : snapshot.sockets) count += activeOnly ? row.active != 0 : row.generation != 0;
    return count;
}
static void Enable(Core& core) { Require(core.SetEnabled(true, 0), "enable failed"); }
static Token Register(Core& core, uint64_t socket, const Parameters& p, uint64_t tick = 10,
                      int32_t result = 0) {
    auto token = core.Begin(socket, p, tick); Require(bool(token), "registration Begin failed");
    core.End(token, result, 12345, 0xfedcba98u, tick + 1); return token;
}

static void Abi() {
    Require(sizeof(Parameters) == 24 && sizeof(RegistrationFacts) == 88 && sizeof(Token) == 88 &&
            sizeof(SocketFacts) == 240 && sizeof(QqtSocketRegistration::Snapshot) == 3904, "ABI sizes");
    Require(offsetof(Parameters, source) == 20 && offsetof(SocketFacts, lastAttempt) == 64 &&
            offsetof(SocketFacts, lastObservedSuccessfulRegistration) == 152 &&
            offsetof(QqtSocketRegistration::Snapshot, sampledAt) == 48 &&
            offsetof(QqtSocketRegistration::Snapshot, sockets) == 64, "ABI offsets");
    Require(std::is_pod<QqtSocketRegistration::Snapshot>::value, "snapshot must be POD");
}
static void Disabled() {
    Core core; Require(core.Created(1, 1), "disabled creation inert");
    Require(!core.Begin(1, Params(), 1) && !core.BeforeClose(1), "disabled tokens");
    core.End({}, 0, 1, 2, 3); core.AfterClose({}, 0, 3);
    auto s = Take(core);
    Require(s.schema == kSchema && s.bytes == 3904 && s.capacity == 16 && !s.enabled &&
            !s.incomplete && !s.overflow && !Count(s) && !s.lastCallSerial, "disabled facts");
}
static void UnknownCreation() {
    Core core; Enable(core); auto token = Register(core, 2, Params());
    auto s = Take(core); const auto& row = Row(s, 2);
    Require(!s.incomplete && !row.lifetimeKnown && !row.lifetimeStartedAt && row.active &&
            row.attempts == 1 && row.succeeded == 1 && !row.closeSucceededKnown, "unknown lifetime");
    Require(row.lastAttempt.known && row.lastAttempt.completionKnown &&
            row.lastObservedSuccessfulRegistration.known &&
            row.lastObservedSuccessfulRegistration.serial == token.serial, "known call, unknown lifetime");
}
static void CreationOnly() {
    Core core; Enable(core); Require(core.Created(3, 99), "creation");
    auto s = Take(core); const auto& row = Row(s, 3);
    Require(row.lifetimeKnown && row.lifetimeStartedAt == 99 && row.active && !row.attempts &&
            !row.lastAttempt.known && !row.lastAttempt.completionKnown &&
            !row.lastObservedSuccessfulRegistration.known && !row.closeSucceededKnown, "creation is not registration");
}
static void ParametersAndSources() {
    Core core; Enable(core);
    for (uint32_t n = 0; n <= 5; ++n) {
        auto p = Params(static_cast<int32_t>(n * 17), static_cast<Source>(n), 100 + n);
        p.hwnd += n; p.msg += n; Register(core, 10 + n, p, 20 + n * 2);
        auto s = Take(core); const auto& a = Row(s, 10 + n).lastAttempt;
        Require(a.parameters.hwnd == p.hwnd && a.parameters.msg == p.msg && a.parameters.mask == p.mask &&
                a.parameters.threadId == p.threadId && a.parameters.source == p.source &&
                a.enteredAt == 20 + n * 2 && a.completedAt == 21 + n * 2 &&
                a.result == 0 && a.wsaError == 12345 && a.win32Error == 0xfedcba98u, "paired caller fields");
    }
    Require(!Take(core).incomplete && Count(Take(core)) == 6, "all sources exact");
}
static void FailurePreservesSuccess() {
    Core core; Enable(core); Require(core.Created(20, 1), "creation");
    auto good = Register(core, 20, Params(33), 10);
    auto bad = Register(core, 20, Params(0, Source::MFC, 88), 20, -1);
    auto s = Take(core); const auto& r = Row(s, 20);
    Require(!s.incomplete && r.succeeded == 1 && r.failed == 1 && !r.successfulCancels &&
            r.lastAttempt.serial == bad.serial && r.lastAttempt.parameters.mask == 0 &&
            r.lastAttempt.result == -1 && r.lastObservedSuccessfulRegistration.known &&
            r.lastObservedSuccessfulRegistration.serial == good.serial &&
            r.lastObservedSuccessfulRegistration.parameters.mask == 33, "failed cancel overwrote success");
}
static void SuccessfulCancel() {
    Core core; Enable(core); Register(core, 21, Params()); auto cancel = Register(core, 21, Params(0), 20);
    auto s = Take(core); const auto& r = Row(s, 21);
    Require(r.active && !r.closeSucceededKnown && r.succeeded == 2 && r.successfulCancels == 1 &&
            r.lastObservedSuccessfulRegistration.known &&
            r.lastObservedSuccessfulRegistration.serial == cancel.serial &&
            r.lastObservedSuccessfulRegistration.parameters.mask == 0, "cancel must be observed result0/mask0 only");
}
static void OverlapPairing() {
    Core core; Enable(core);
    auto a = core.Begin(30, Params(1, Source::TenQQt, 1), 10);
    auto b = core.Begin(30, Params(32, Source::MFC, 2), 20);
    Require(bool(a) && bool(b), "overlap Begin"); core.End(a, -1, 10022, 9, 30);
    auto first = Take(core); const auto& pending = Row(first, 30);
    Require(pending.orderUnknown && pending.lastAttempt.serial == b.serial &&
            !pending.lastAttempt.completionKnown && pending.lastAttempt.parameters.threadId == 2,
            "older completion paired with newer attempt");
    core.End(b, 0, 456, 789, 40); auto s = Take(core); const auto& r = Row(s, 30);
    Require(r.orderUnknown && !r.inFlight && r.succeeded == 1 && r.failed == 1 &&
            r.lastAttempt.completionKnown && r.lastAttempt.parameters.mask == 32 &&
            r.lastAttempt.wsaError == 456 && r.lastAttempt.win32Error == 789 &&
            !r.lastObservedSuccessfulRegistration.known, "overlap inferred OS order");
}
static void StickyOverlap() {
    for (unsigned reverse = 0; reverse < 2; ++reverse) {
        Core core; Enable(core); auto prior = Register(core, 31, Params(7));
        auto a = core.Begin(31, Params(1), 20), b = core.Begin(31, Params(2), 21);
        Require(bool(a) && bool(b), "overlap");
        core.End(reverse ? b : a, 0, 0, 0, 30); core.End(reverse ? a : b, 0, 0, 0, 31);
        Register(core, 31, Params(4), 40);
        auto s = Take(core); const auto& r = Row(s, 31);
        Require(r.orderUnknown && r.succeeded == 4 && !r.inFlight &&
                !r.lastObservedSuccessfulRegistration.known &&
                r.lastObservedSuccessfulRegistration.serial == prior.serial &&
                r.lastObservedSuccessfulRegistration.parameters.mask == 7, "overlap changed historical candidate");
    }
}
static void DuplicateAndReusedCallSlot() {
    Core core; Enable(core); auto a = Register(core, 32, Params(1));
    auto b = core.Begin(32, Params(2), 30); Require(bool(b) && b.call == a.call, "call slot reuse");
    core.End(a, 0, 0, 0, 31); core.End(b, 0, 0, 0, 32);
    auto s = Take(core); const auto& r = Row(s, 32);
    Require(s.staleTokens == 1 && s.incomplete && r.succeeded == 2 && !r.inFlight &&
            r.lastAttempt.serial == b.serial && r.lastAttempt.completionKnown, "old completion stole new slot");
}
static void TokenParametersMustMatch() {
    for (unsigned variant = 0; variant < 14; ++variant) {
        Core core; Enable(core); auto prior = Register(core, 40, Params(5));
        auto original = core.Begin(40, Params(9), 20); Require(bool(original), "token Begin");
        auto bad = original;
        switch (variant) {
        case 0: ++bad.parameters.hwnd; break; case 1: ++bad.parameters.msg; break;
        case 2: ++bad.parameters.mask; break; case 3: ++bad.parameters.threadId; break;
        case 4: bad.parameters.source = Source::MFC; break; case 5: ++bad.enteredAt; break;
        case 6: ++bad.socket; break; case 7: ++bad.scope; break; case 8: ++bad.generation; break;
        case 9: ++bad.serial; break; case 10: bad.slot = 65535; break;
        case 11: bad.call = 65535; break; case 12: bad.kind = 2; break; default: bad.reserved = 1; break;
        }
        core.End(bad, 0, 0, 0, 21); auto s = Take(core); const auto& r = Row(s, 40);
        Require(s.incomplete && (s.invalidInputs || s.staleTokens) && r.succeeded == 1 &&
                r.lastObservedSuccessfulRegistration.serial == prior.serial &&
                !r.lastAttempt.completionKnown, "mutated token committed result");
    }
}
static void InvalidSource() {
    Core core; Enable(core); auto p = Params(); p.source = static_cast<Source>(99);
    Require(!core.Begin(41, p, 1), "invalid source accepted"); auto s = Take(core);
    Require(s.incomplete && s.invalidInputs == 1 && !Count(s), "invalid source allocated row");
}
static void UnknownResult() {
    Core core; Enable(core); auto prior = Register(core, 42, Params(7));
    auto token = core.Begin(42, Params(0), 20); Require(bool(token), "Begin"); core.End(token, 1, 9, 8, 21);
    auto s = Take(core); const auto& r = Row(s, 42);
    Require(s.incomplete && s.invalidInputs == 1 && r.succeeded == 1 && !r.failed &&
            !r.successfulCancels && r.lastAttempt.result == 1 && r.lastAttempt.completionKnown &&
            r.lastObservedSuccessfulRegistration.serial == prior.serial, "unknown result became success/close");
}
static void ClockOrder() {
    Core core; Enable(core); auto token = core.Begin(43, Params(), 100); Require(bool(token), "Begin");
    core.End(token, -1, 10022, 2, 99); auto s = Take(core); const auto& r = Row(s, 43);
    Require(s.incomplete && r.incomplete && r.failed == 1 && r.lastAttempt.completedAt == 99 &&
            r.lastAttempt.wsaError == 10022 && !r.lastAttempt.known, "clock regression invented current facts");
}
static void MissingCloseHistory() {
    Core core; Enable(core); Require(!core.BeforeClose(50), "unknown close token allocated");
    core.AfterClose({}, 0, 10); auto s = Take(core);
    Require(!Count(s) && !s.lastCallSerial && !s.incomplete, "unknown close created row or cancel");
}
static void FailedClose() {
    Core core; Enable(core); Require(core.Created(51, 1), "creation"); auto prior = Register(core, 51, Params(8));
    auto close = core.BeforeClose(51); Require(bool(close), "close token"); core.AfterClose(close, -1, 20);
    auto s = Take(core); const auto& r = Row(s, 51);
    Require(!s.incomplete && r.active && r.lifetimeKnown && !r.closeSucceededKnown &&
            r.failedClose == 1 && !r.successfulCancels && !r.inFlight && r.attempts == 1 &&
            r.lastObservedSuccessfulRegistration.serial == prior.serial &&
            r.lastObservedSuccessfulRegistration.parameters.mask == 8, "failed close changed registration");
}
static void SuccessfulClose() {
    Core core; Enable(core); Require(core.Created(52, 1), "creation"); Register(core, 52, Params());
    auto close = core.BeforeClose(52); Require(bool(close), "close token"); core.AfterClose(close, 0, 20);
    auto s = Take(core); const auto& r = Row(s, 52);
    Require(!s.incomplete && !r.active && r.closeSucceededKnown && !r.inFlight && r.attempts == 1 &&
            !r.successfulCancels && !core.BeforeClose(52), "successful close did not retire exact row");
}
static void UnknownCloseResult() {
    Core core; Enable(core); Register(core, 53, Params()); auto close = core.BeforeClose(53);
    Require(bool(close), "close token"); core.AfterClose(close, 1, 30);
    auto s = Take(core); const auto& r = Row(s, 53);
    Require(s.incomplete && r.active && !r.closeSucceededKnown && !r.failedClose && !r.successfulCancels,
            "unknown close result treated as closed");
}
static void CloseThenLateRegistration() {
    Core core; Enable(core); auto pending = core.Begin(54, Params(), 10); Require(bool(pending), "Begin");
    auto close = core.BeforeClose(54); Require(bool(close), "close token"); core.AfterClose(close, 0, 20);
    core.End(pending, 0, 0, 0, 21); auto s = Take(core); const auto& r = Row(s, 54);
    Require(!r.active && r.closeSucceededKnown && !r.succeeded && !r.inFlight && s.staleTokens == 1,
            "late End revived closed row");
}
static void CreatedThenLateClose() {
    Core core; Enable(core); Require(core.Created(55, 1), "first creation"); auto old = core.BeforeClose(55);
    Require(bool(old) && core.Created(55, 3), "second creation"); auto fresh = Take(core); auto generation = Row(fresh, 55).generation;
    Require(generation != old.generation && Row(fresh, 55).lifetimeKnown, "new creation generation");
    core.AfterClose(old, 0, 4); auto s = Take(core); const auto& r = Row(s, 55);
    Require(r.generation == generation && r.active && !r.closeSucceededKnown && r.lifetimeStartedAt == 3 &&
            !r.attempts && !r.inFlight && s.staleTokens == 1, "old close retired new socket");
}
static void CreatedThenLateRegistration() {
    Core core; Enable(core); auto old = core.Begin(56, Params(1), 10); Require(bool(old), "Begin");
    Require(core.Created(56, 20), "creation"); auto fresh = Register(core, 56, Params(8), 30);
    core.End(old, 0, 0, 0, 40); auto s = Take(core); const auto& r = Row(s, 56);
    Require(r.generation == fresh.generation && r.generation != old.generation && r.active &&
            r.attempts == 1 && r.succeeded == 1 && !r.inFlight &&
            r.lastAttempt.parameters.mask == 8, "old End mixed numeric reuse generations");
}
static void UnobservedRecreation() {
    Core core; Enable(core); Require(core.Created(57, 1), "creation"); Register(core, 57, Params(1));
    auto close = core.BeforeClose(57); core.AfterClose(close, 0, 20);
    auto fresh = Register(core, 57, Params(2), 30); auto s = Take(core); const auto& r = Row(s, 57);
    Require(!s.incomplete && r.active && !r.lifetimeKnown && !r.closeSucceededKnown &&
            r.generation == fresh.generation && r.generation != close.generation &&
            r.attempts == 1 && r.lastObservedSuccessfulRegistration.parameters.mask == 2,
            "missing creation inherited old lifetime");
}
static void ScopeAndMonotonicIdentity() {
    Core core; Enable(core); auto old = core.Begin(60, Params(), 10); Require(bool(old), "Begin");
    auto oldClose = core.BeforeClose(60); Require(bool(oldClose) && core.Reset(20), "reset");
    Require(core.Created(60, 21), "creation"); auto fresh = core.Begin(60, Params(9), 22); Require(bool(fresh), "fresh Begin");
    Require(fresh.scope != old.scope && fresh.generation > old.generation && fresh.serial > oldClose.serial,
            "scope reset reused serial/generation");
    core.End(old, 0, 0, 0, 23); core.AfterClose(oldClose, 0, 24); core.End(fresh, 0, 0, 0, 25);
    auto s = Take(core); const auto& r = Row(s, 60);
    Require(r.active && !r.closeSucceededKnown && r.attempts == 1 && r.succeeded == 1 && !r.inFlight &&
            r.lastAttempt.serial == fresh.serial, "old scope modified fresh row");
}
static void FullSocketTable() {
    Core core; Enable(core);
    for (uint64_t n = 0; n < 16; ++n) Require(core.Created(100 + n, n), "fill rows");
    Require(!core.Created(999, 20) && !core.Begin(998, Params(), 21) && !core.BeforeClose(997), "full table accepted new row");
    auto s = Take(core);
    Require(Count(s) == 16 && Count(s, true) == 16 && s.droppedFull == 2 && s.incomplete, "full table facts");
    for (const auto& r : s.sockets) Require(!r.lifetimeKnown && !r.closeSucceededKnown, "loss presented known lifetime");
    auto close = core.BeforeClose(100); Require(bool(close), "close existing at capacity"); core.AfterClose(close, 0, 22);
    Require(core.Created(999, 23), "retired slot not reusable"); auto again = Take(core);
    Require(Count(again, true) == 16 && Row(again, 999).active && !Row(again, 999).closeSucceededKnown,
            "retirement became new socket close");
}
static void UnknownRowsAreNotClosed() {
    Core core; Enable(core);
    for (uint64_t n = 0; n < 16; ++n) Register(core, n, Params(), 10 + n * 2);
    Require(!core.Created(999, 100), "unknown active row evicted as closed");
    auto s = Take(core); Require(Count(s, true) == 16, "unknown row retirement");
    for (const auto& r : s.sockets) Require(!r.closeSucceededKnown, "unknown promoted to closed");
}
static void CancelDoesNotCloseOrFreeRow() {
    Core core; Enable(core);
    for (uint64_t n = 0; n < 16; ++n) Register(core, n, Params(0), 10 + n * 2);
    Require(!core.Created(999, 100), "cancel inferred close"); auto s = Take(core);
    Require(Count(s, true) == 16, "cancel retired lifetime");
    for (const auto& r : s.sockets) Require(r.successfulCancels == 1 && !r.closeSucceededKnown, "cancel/close mixed");
}
static void ClosedChurn() {
    Core core; Enable(core); uint32_t previousGeneration = 0;
    for (uint64_t round = 0; round < 32; ++round) {
        for (uint64_t n = 0; n < 16; ++n) {
            const uint64_t socket = 1000 + round * 16 + n;
            Require(core.Created(socket, round * 100 + n), "churn creation");
            auto token = Register(core, socket, Params(), round * 100 + n + 1);
            Require(token.generation > previousGeneration, "churn identity alias"); previousGeneration = token.generation;
        }
        for (uint64_t n = 0; n < 16; ++n) {
            auto close = core.BeforeClose(1000 + round * 16 + n); Require(bool(close), "churn close");
            core.AfterClose(close, 0, round * 100 + 50);
        }
    }
    auto s = Take(core);
    Require(!s.incomplete && !s.droppedFull && Count(s) == 16 && !Count(s, true) &&
            s.lastSlotGeneration == 512 && s.lastCallSerial == 1024, "bounded closed churn failed");
}
static void FullCallTable() {
    Core core; Enable(core); Token tokens[64]{};
    for (auto& token : tokens) { token = core.Begin(70, Params(), 10); Require(bool(token), "64 in-flight"); }
    Require(!core.Begin(70, Params(), 11), "65th in-flight accepted");
    for (auto& token : tokens) core.End(token, -1, 10022, 0, 20);
    auto fresh = Register(core, 70, Params(), 30); auto s = Take(core); const auto& r = Row(s, 70);
    Require(bool(fresh) && s.droppedFull == 1 && r.attempts == 65 && r.failed == 64 &&
            r.succeeded == 1 && !r.inFlight && r.orderUnknown, "call slots leaked after full table");
}
static void FullCloseCallTable() {
    Core core; Enable(core); Require(core.Created(71, 1), "creation"); Token tokens[64]{};
    for (auto& token : tokens) { token = core.BeforeClose(71); Require(bool(token), "64 close tokens"); }
    Require(!core.BeforeClose(71), "65th close accepted");
    for (auto& token : tokens) core.AfterClose(token, -1, 20);
    auto s = Take(core); const auto& r = Row(s, 71);
    Require(s.droppedFull == 1 && r.failedClose == 64 && !r.inFlight && r.active && !r.attempts &&
            !r.successfulCancels && !r.lastAttempt.known, "close slots leaked or fabricated mask0");
}
static void ContendedBegin() {
    Core core; Enable(core); Register(core, 80, Params());
    Require(TestAccess::Lock(core), "test lock"); auto token = core.Begin(81, Params(), 20); TestAccess::Unlock(core);
    auto s = Take(core);
    Require(!token && s.droppedContention == 1 && s.incomplete && Count(s) == 1 &&
            !Row(s, 80).lastObservedSuccessfulRegistration.known, "contention fabricated current history");
}
static void ContendedEndReleasesStorage() {
    Core core; Enable(core);
    for (uint32_t n = 0; n < 128; ++n) {
        auto token = core.Begin(82, Params(), n * 2); Require(bool(token), "contended End leaked slots");
        Require(TestAccess::Lock(core), "test lock"); core.End(token, 0, 0, 0, n * 2 + 1); TestAccess::Unlock(core);
    }
    auto s = Take(core); const auto& r = Row(s, 82);
    Require(s.droppedContention == 128 && !s.droppedFull && r.attempts == 128 &&
            !r.succeeded && !r.inFlight && !r.lastAttempt.known, "dropped End committed or leaked");
}
static void ContendedCloseReleasesStorage() {
    Core core; Enable(core); Require(core.Created(83, 1), "creation");
    for (uint32_t n = 0; n < 128; ++n) {
        auto token = core.BeforeClose(83); Require(bool(token), "contended close leaked slots");
        Require(TestAccess::Lock(core), "test lock"); core.AfterClose(token, 0, n); TestAccess::Unlock(core);
    }
    auto s = Take(core); const auto& r = Row(s, 83);
    Require(s.droppedContention == 128 && !s.droppedFull && !r.inFlight && r.active &&
            !r.closeSucceededKnown && !r.successfulCancels && !r.attempts, "lost close became closed/cancel");
}
static void ContendedCreation() {
    Core core; Enable(core); Require(core.Created(84, 1), "creation"); auto before = Take(core);
    Require(TestAccess::Lock(core), "test lock"); bool recorded = core.Created(84, 20); TestAccess::Unlock(core);
    auto s = Take(core); const auto& r = Row(s, 84);
    Require(!recorded && s.incomplete && !r.lifetimeKnown && r.generation == Row(before, 84).generation &&
            !r.closeSucceededKnown, "lost creation retained trusted lifetime");
}
static void FailedSnapshotIsUnpublishable() {
    Core core; Enable(core); QqtSocketRegistration::Snapshot s{}; s.schema = kSchema; s.bytes = 3136;
    Require(TestAccess::Lock(core), "test lock"); bool ok = core.Snapshot(s, 10); TestAccess::Unlock(core);
    Require(!ok && !s.schema && !s.bytes && !s.capacity, "failed snapshot retained publishable old bytes");
    Require(Take(core).incomplete, "snapshot contention disappeared");
}
static void FailedResetIsNotReset() {
    Core core; Enable(core); Register(core, 85, Params()); auto old = Take(core);
    Require(TestAccess::Lock(core), "test lock"); bool ok = core.Reset(10); TestAccess::Unlock(core);
    auto failed = Take(core);
    Require(!ok && !failed.enabled && failed.scope == old.scope && failed.incomplete, "failed reset claimed new scope");
    Require(core.SetEnabled(true, 20), "reenable"); auto fresh = Take(core);
    Require(fresh.enabled && fresh.scope != old.scope && !fresh.incomplete && !Count(fresh), "successful reset not clean");
}
static void CounterFlagInterleaving() {
    Core core; Enable(core); Register(core, 86, Params()); TestAccess::LostCounterWithoutFlag(core);
    auto s = Take(core);
    Require(s.droppedContention == 1 && s.incomplete && !Row(s, 86).lastAttempt.known &&
            !Row(s, 86).lastObservedSuccessfulRegistration.known, "counter/flag interleaving claimed complete");
}
static void SerialExhaustion() {
    Core core; Enable(core); Register(core, 90, Params()); TestAccess::Serial(core);
    Require(!core.Begin(90, Params(), 30), "serial wrapped"); auto s = Take(core);
    Require(s.overflow && s.incomplete && !s.enabled && s.lastCallSerial == kCompletedBit - 1, "serial exhaustion facts");
    Require(core.Reset(40) && !core.Begin(90, Params(), 41), "reset reused exhausted serial");
}
static void GenerationExhaustion() {
    Core core; Enable(core); Require(core.Created(91, 1), "creation"); TestAccess::Generation(core);
    Require(!core.Created(91, 30), "generation wrapped"); auto s = Take(core);
    Require(s.overflow && s.incomplete && !s.enabled && s.lastSlotGeneration == UINT32_MAX &&
            !Row(s, 91).lifetimeKnown, "generation exhaustion facts");
}
static void ScopeExhaustion() {
    Core core; Enable(core); TestAccess::Scope(core); Require(!core.Reset(30), "scope wrapped"); auto s = Take(core);
    Require(s.scope == UINT32_MAX && s.incomplete && s.overflow && !s.enabled, "scope exhaustion facts");
}
static void Saturation() {
    Core core; Enable(core); auto token = core.Begin(92, Params(0), 1); Require(bool(token), "Begin");
    TestAccess::SaturateRow(core, token); core.End(token, 0, 0, 0, 2);
    auto close = core.BeforeClose(92); Require(bool(close), "close"); core.AfterClose(close, -1, 3);
    auto s = Take(core); const auto& r = Row(s, 92);
    Require(s.overflow && s.incomplete && r.attempts == UINT32_MAX && r.succeeded == UINT32_MAX &&
            r.successfulCancels == UINT32_MAX && r.failedClose == UINT32_MAX, "counter wrapped to zero");
}
static void AtomicSaturation() {
    Core core; Enable(core); TestAccess::SaturateContention(core);
    Require(TestAccess::Lock(core), "test lock"); auto token = core.Begin(93, Params(), 1); TestAccess::Unlock(core);
    auto s = Take(core);
    Require(!token && s.droppedContention == UINT32_MAX && s.overflow && s.incomplete, "atomic loss counter wrapped");
}
static void ConcurrentMemoryOnly() {
    Core core; Enable(core); std::atomic<uint32_t> accepted{0}; std::thread workers[8];
    for (uint32_t n = 0; n < 8; ++n) workers[n] = std::thread([&, n] {
        core.Created(200 + n, 1);
        for (uint32_t k = 0; k < 200; ++k) {
            auto token = core.Begin(200 + n, Params(33, Source::Other, n + 1), k * 2 + 10);
            if (token) { accepted.fetch_add(1); core.End(token, 0, 0, 0, k * 2 + 11); }
        }
    });
    for (auto& worker : workers) worker.join();
    auto s = Take(core); uint32_t attempts = 0, succeeded = 0;
    for (const auto& r : s.sockets) { attempts += r.attempts; succeeded += r.succeeded; Require(!r.inFlight, "concurrent storage leak"); }
    Require(attempts == accepted.load() && succeeded <= attempts && Count(s) <= 8 && !s.droppedFull,
            "concurrent storage/accounting bounds");
    if (s.droppedContention) Require(s.incomplete, "concurrent loss presented complete");
}

int main() {
    struct Test { const char* name; void (*run)(); };
    const Test tests[] = {
        {"fixed POD ABI and offsets", Abi}, {"default disabled inert", Disabled},
        {"missing creation remains unknown", UnknownCreation}, {"creation is not registration", CreationOnly},
        {"caller parameters and all sources", ParametersAndSources}, {"failure preserves success history", FailurePreservesSuccess},
        {"success cancel requires result0 mask0", SuccessfulCancel}, {"overlap completion pairs exact attempt", OverlapPairing},
        {"overlap is sticky and unordered", StickyOverlap}, {"duplicate cannot steal reused call slot", DuplicateAndReusedCallSlot},
        {"token parameter and identity matching", TokenParametersMustMatch}, {"unknown source is bounded invalid", InvalidSource},
        {"unknown native status stays unknown", UnknownResult}, {"regressing caller clock stays unknown", ClockOrder},
        {"missing close history allocates nothing", MissingCloseHistory}, {"failed close preserves registration", FailedClose},
        {"successful close retires exact observation", SuccessfulClose}, {"unknown close is not closed", UnknownCloseResult},
        {"late End cannot revive observed close", CloseThenLateRegistration}, {"Created defeats delayed old close", CreatedThenLateClose},
        {"Created defeats delayed old End", CreatedThenLateRegistration}, {"unobserved recreation stays unknown", UnobservedRecreation},
        {"scope reset never aliases identity", ScopeAndMonotonicIdentity}, {"16-row full then observed retirement", FullSocketTable},
        {"unknown lifetime is not an eviction proof", UnknownRowsAreNotClosed}, {"cancel is not close or capacity release", CancelDoesNotCloseOrFreeRow},
        {"32 by 16 closed lifetimes stay bounded", ClosedChurn}, {"64 registration calls then storage reuse", FullCallTable},
        {"64 close calls have release paths", FullCloseCallTable}, {"contended Begin downgrades trust", ContendedBegin},
        {"128 dropped End calls release storage", ContendedEndReleasesStorage}, {"128 dropped close completions release storage", ContendedCloseReleasesStorage},
        {"lost creation downgrades lifetime", ContendedCreation}, {"failed snapshot is unpublishable", FailedSnapshotIsUnpublishable},
        {"failed reset is disabled and incomplete", FailedResetIsNotReset}, {"counter flag interleaving cannot claim complete", CounterFlagInterleaving},
        {"serial exhaustion never wraps", SerialExhaustion}, {"generation exhaustion never wraps", GenerationExhaustion},
        {"scope exhaustion never wraps", ScopeExhaustion}, {"row counter saturation", Saturation},
        {"atomic counter saturation", AtomicSaturation}, {"concurrent memory-only accounting", ConcurrentMemoryOnly}
    };
    unsigned passed = 0, failed = 0;
    std::printf("RSG2 ABI snapshot=%zu row=%zu parameters=%zu token=%zu pointer=%zu\n",
        sizeof(QqtSocketRegistration::Snapshot), sizeof(SocketFacts), sizeof(Parameters), sizeof(Token), sizeof(void*));
    for (const auto& test : tests) {
        try { test.run(); ++passed; std::printf("PASS %s\n", test.name); }
        catch (const std::exception& error) { ++failed; std::printf("FAIL %s: %s\n", test.name, error.what()); }
    }
    std::printf("RESULT passed=%u failed=%u skipped=0\n", passed, failed);
    return failed ? 1 : 0;
}
