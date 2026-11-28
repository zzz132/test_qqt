// Self-owned facade/control tests only. No import installation, game DLL,
// protected stage/provider/oracle, foreign process memory, or player socket.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_SOCKET_REGISTRATION_TEST
#define QQT_SNAPSHOT_CHANNEL_TEST
#include "hooks.h"
#include <array>
#include <atomic>
#include <cstdio>
#include <cstring>
#include <memory>
#include <stdexcept>
#include <string>
#include <thread>

namespace QqtSocketRegistrationObservation {
struct TestAccess {
    static void Force(Observer& observer) { observer.nextPublication_.store(0); }
    static void HoldDeadline(Observer& observer) { observer.nextPublication_.store(UINT64_MAX); }
    static bool LockCoverage(Observer& observer) {
        return !observer.coverageGate_.test_and_set(std::memory_order_acquire);
    }
    static void UnlockCoverage(Observer& observer) { observer.coverageGate_.clear(std::memory_order_release); }
};
}
namespace QqtSocketRegistration {
struct TestAccess {
    static bool Lock(Core& core) { return !core.lock_.test_and_set(std::memory_order_acquire); }
    static void Unlock(Core& core) { core.lock_.clear(std::memory_order_release); }
};
}
namespace O = QqtSocketRegistrationObservation;
namespace F = QqtSocketRegistration;
namespace C = qqt_snapshot_channel;
using QqtUDPRecovery::Hooks;
using AsyncFn = Hooks::AsyncSelectFn;

static void Need(bool ok, const char* text) { if (!ok) throw std::runtime_error(std::string("PRECONDITION: ") + text); }
static void Check(bool ok, const char* text) { if (!ok) throw std::runtime_error(std::string("BUSINESS: ") + text); }
static bool SameErrors(const O::Errors& a, const O::Errors& b) { return a.winsock == b.winsock && a.win32 == b.win32; }
static O::Errors SeedErrors(DWORD value) {
    // Capture the actual pair: Winsock/Win32 last-error storage can alias.
    SetLastError(value); WSASetLastError(static_cast<int>(value)); return O::Errors::Capture();
}
static C::Identity Self() {
    C::Identity identity{}; Need(C::ProcessIdentity(GetCurrentProcess(), GetCurrentProcessId(), identity), "self identity"); return identity;
}
static const F::SocketFacts& Row(const F::Snapshot& snapshot, SOCKET socket) {
    for (const auto& row : snapshot.sockets)
        if (row.generation && row.socket == static_cast<uint64_t>(socket)) return row;
    throw std::runtime_error("BUSINESS: expected socket facts absent");
}
static uint32_t Rows(const F::Snapshot& snapshot) {
    uint32_t result = 0; for (const auto& row : snapshot.sockets) result += row.generation != 0; return result;
}
struct Handle {
    HANDLE value = nullptr;
    ~Handle() { if (value) CloseHandle(value); }
    Handle() = default;
    Handle(const Handle&) = delete;
};
struct Read {
    C::Result result;
    C::Snapshot wire;
    C::ReadState state;
    O::Snapshot facts{};
};
struct Fixture {
    O::Observer observer;
    C::Reader reader;
    O::Observer* previous = nullptr;
    bool bound = false;
    Fixture() {
        Need(observer.Open(), "self registration observer Open");
        wchar_t image[32768]{}; DWORD count = 32768;
        Need(QueryFullProcessImageNameW(GetCurrentProcess(), 0, image, &count) != FALSE, "self image");
        const auto opened = reader.Open(Self(), O::kSchema, image, C::Channel::Registration);
        if (!opened.ok()) std::printf("READER_OPEN code=%s error=%lu\n", C::Name(opened.code), static_cast<unsigned long>(opened.error));
        Need(opened.ok(), "self read-only registration reader");
        auto first = ReadNow(); Need(first.result.ok(), "initial registration publication");
        previous = O::active.exchange(&observer); bound = true;
    }
    ~Fixture() {
        if (bound) O::active.store(previous);
        reader.Close(); observer.Retire();
    }
    F::Snapshot CoreCopy() {
        F::Snapshot snapshot{}; Need(observer.core.Snapshot(snapshot, GetTickCount64()), "core snapshot"); return snapshot;
    }
    void Publish() { O::TestAccess::Force(observer); observer.MaybePublish(); }
    Read ReadNow() {
        Read value{}; value.result = reader.Read(value.wire, value.state, 10, 15000);
        if (value.state.snapshotValid && value.wire.size == sizeof(value.facts))
            std::memcpy(&value.facts, value.wire.bytes.data(), sizeof(value.facts));
        return value;
    }
    C::SharedBlock Bank() {
        Handle mutex; mutex.value = OpenMutexW(SYNCHRONIZE | MUTEX_MODIFY_STATE, FALSE,
            C::ObjectNames(Self(), C::Channel::Registration).mutex.c_str());
        Need(mutex.value != nullptr, "self mapping mutex");
        Need(WaitForSingleObject(mutex.value, 50) == WAIT_OBJECT_0, "self mapping lock");
        C::SharedBlock block{}; std::memcpy(&block, reader.TestView(), sizeof(block));
        ReleaseMutex(mutex.value); return block;
    }
};

struct FakeContext {
    SOCKET socket = 0; HWND window = nullptr; unsigned message = 0; long mask = 0;
    int result = 0; DWORD outputError = 20881; unsigned calls = 0;
    O::Errors entering{}, returned{}; bool exact = true;
    void (*inside)(void*) = nullptr; void* context = nullptr;
};
static FakeContext* fake = nullptr;
static int WSAAPI FakeNative(SOCKET socket, HWND window, unsigned message, long mask) {
    auto& f = *fake; ++f.calls;
    f.exact &= socket == f.socket && window == f.window && message == f.message && mask == f.mask;
    f.exact &= SameErrors(O::Errors::Capture(), f.entering);
    if (f.inside) f.inside(f.context);
    f.returned = SeedErrors(f.outputError);
    return f.result;
}
static int Invoke(FakeContext& context, F::Source source = F::Source::TenQQt) {
    struct Binding { FakeContext* prior; ~Binding() { fake = prior; } } binding{fake};
    fake = &context; context.entering = SeedErrors(19091);
    const int result = Hooks::AsyncSelectUsing(context.socket, context.window, context.message, context.mask, source, &FakeNative);
    const auto returned = O::Errors::Capture();
    Check(context.calls == 1 && context.exact && result == context.result && SameErrors(returned, context.returned),
          "native once/original arguments/entering and returned errors");
    return result;
}
static FakeContext Fake(SOCKET socket, long mask, int result = 0) {
    FakeContext value; value.socket = socket; value.window = reinterpret_cast<HWND>(static_cast<uintptr_t>(0x123450));
    value.message = WM_APP + 113; value.mask = mask; value.result = result; return value;
}

static void DefaultOff() {
    wchar_t value[8]{};
    Need(GetEnvironmentVariableW(L"QQT_SOCKET_REGISTER_OBSERVE", value, 8) == 0, "test process opt-in absent");
    Check(O::active.load() == nullptr && !O::attempted.load(), "default observer active");
    auto errors = SeedErrors(19090); O::ConfigureFromEnvironment();
    Check(SameErrors(errors, O::Errors::Capture()) && !O::Active() && O::attempted.load(), "default-off configuration");
    for (auto source : {F::Source::TenQQt, F::Source::MFC}) {
        auto success = Fake(900, FD_READ | FD_CLOSE); Invoke(success, source);
        auto failure = Fake(901, 0, SOCKET_ERROR); Invoke(failure, source);
    }
    Handle mapping; mapping.value = OpenFileMappingW(FILE_MAP_READ, FALSE,
        C::ObjectNames(Self(), C::Channel::Registration).map.c_str());
    Check(mapping.value == nullptr, "default-off created a channel");
}
static void FakeSuccessAndFields() {
    Fixture f; O::Created(910);
    auto call = Fake(910, FD_READ | FD_CLOSE); Invoke(call, F::Source::MFC);
    auto snapshot = f.CoreCopy(); const auto& row = Row(snapshot, 910); const auto& a = row.lastAttempt;
    Check(row.lifetimeKnown && row.succeeded == 1 && row.attempts == 1 && !row.inFlight &&
          a.known && a.completionKnown && a.parameters.hwnd == reinterpret_cast<uintptr_t>(call.window) &&
          a.parameters.msg == call.message && a.parameters.mask == call.mask &&
          a.parameters.threadId == GetCurrentThreadId() && a.parameters.source == F::Source::MFC &&
          a.result == call.result && a.wsaError == call.returned.winsock && a.win32Error == call.returned.win32,
          "facade fields not paired with original completion");
}
static void FakeFailureKeepsSuccess() {
    Fixture f; auto good = Fake(911, FD_READ); Invoke(good); auto before = f.CoreCopy();
    auto failure = Fake(911, 0, SOCKET_ERROR); failure.outputError = 10022; Invoke(failure);
    auto snapshot = f.CoreCopy(); const auto& row = Row(snapshot, 911);
    Check(row.succeeded == 1 && row.failed == 1 && !row.successfulCancels &&
          row.lastAttempt.result == -1 && row.lastAttempt.wsaError == failure.returned.winsock &&
          row.lastObservedSuccessfulRegistration.known &&
          row.lastObservedSuccessfulRegistration.serial == Row(before, 911).lastObservedSuccessfulRegistration.serial &&
          row.lastObservedSuccessfulRegistration.parameters.mask == FD_READ, "failure overwrote successful registration");
}
static void UnknownObservationDoesNotVetoNative() {
    Fixture f; auto call = Fake(912, -7, 37); Invoke(call, static_cast<F::Source>(99));
    auto snapshot = f.CoreCopy(); Check(snapshot.incomplete && snapshot.invalidInputs && !Rows(snapshot), "invalid observation became native veto");
}
struct NativeSnapshotContext { O::Observer* observer; bool unlocked = false; };
static void SnapshotInsideNative(void* value) {
    auto& c = *static_cast<NativeSnapshotContext*>(value); F::Snapshot snapshot{};
    c.unlocked = c.observer->core.Snapshot(snapshot, GetTickCount64()) && Rows(snapshot) == 1 &&
                 Row(snapshot, 913).inFlight == 1 && !Row(snapshot, 913).lastAttempt.completionKnown;
}
static void NativeOutsideCoreLock() {
    Fixture f; NativeSnapshotContext context{&f.observer}; auto call = Fake(913, FD_READ);
    call.inside = &SnapshotInsideNative; call.context = &context; Invoke(call);
    Check(context.unlocked, "native called under observation lock");
}
struct NestedContext { FakeContext inner; };
static void NestedNative(void* value) { auto& c = *static_cast<NestedContext*>(value); Invoke(c.inner, F::Source::MFC); }
static void NestedOverlap() {
    Fixture f; NestedContext context{Fake(914, FD_CLOSE)}; context.inner.outputError = 20882;
    auto outer = Fake(914, FD_READ); outer.inside = &NestedNative; outer.context = &context; Invoke(outer);
    auto snapshot = f.CoreCopy(); const auto& row = Row(snapshot, 914);
    Check(row.attempts == 2 && row.succeeded == 2 && row.orderUnknown && !row.inFlight &&
          row.lastAttempt.parameters.mask == FD_CLOSE && row.lastAttempt.parameters.source == F::Source::MFC &&
          row.lastAttempt.wsaError == context.inner.returned.winsock &&
          !row.lastObservedSuccessfulRegistration.known, "nested completion invented registration order");
}
static void LifecycleWithoutGuessing() {
    Fixture f; auto missing = O::BeforeClose(920); O::AfterClose(missing, 0);
    Check(!missing.token && !Rows(f.CoreCopy()), "unknown close allocated history");
    O::Created(920); auto call = Fake(920, FD_READ); Invoke(call);
    auto failed = O::BeforeClose(920); O::AfterClose(failed, -1);
    auto afterFailure = f.CoreCopy();
    Check(Row(afterFailure, 920).active && Row(afterFailure, 920).failedClose == 1 &&
          !Row(afterFailure, 920).closeSucceededKnown && !Row(afterFailure, 920).successfulCancels,
          "failed close became cancel/closed");
    auto old = O::BeforeClose(920); O::Created(920); auto fresh = f.CoreCopy();
    Check(Row(fresh, 920).generation != old.token.generation && Row(fresh, 920).lifetimeKnown, "creation did not change observation generation");
    O::AfterClose(old, 0); auto snapshot = f.CoreCopy();
    Check(Row(snapshot, 920).active && !Row(snapshot, 920).closeSucceededKnown && !Row(snapshot, 920).attempts,
          "delayed old close retired new generation");
}
static void CreatedFullRetiresOnlyDiagnostics() {
    Fixture f;
    for (SOCKET n = 0; n < 16; ++n) O::Created(1000 + n);
    O::Created(2000); Check(f.observer.Retired() && !O::Active(), "full creation did not retire optional observer");
    auto call = Fake(2001, FD_READ); Invoke(call);
    auto read = f.ReadNow(); Check(read.result.code == C::Code::Stopped && read.state.processAlive &&
        read.state.producerClosed && !read.state.snapshotValid, "retired diagnostic channel reported live samples");
}
static void PublicationAndCoverage() {
    Fixture f; auto before = f.ReadNow(); O::TestAccess::HoldDeadline(f.observer);
    auto call = Fake(930, FD_READ); Invoke(call); f.observer.MaybePublish();
    auto retained = f.ReadNow();
    Check(retained.result.ok() && retained.wire.sequence == before.wire.sequence &&
          !Rows(retained.facts.registration) && Row(f.CoreCopy(), 930).attempts == 1, "repeated snapshot counted as new call");
    f.observer.Coverage(O::TenQQtCoverage, true); f.observer.Coverage(O::MfcCoverage, false);
    auto read = f.ReadNow();
    Check(read.result.ok() && read.facts.schema == O::kSchema && read.facts.bytes == sizeof(O::Snapshot) &&
          read.facts.registration.schema == F::kSchema && read.facts.registration.bytes == sizeof(F::Snapshot) &&
          read.facts.coverageKnown == 3 && read.facts.coverageInstalled == 1 && read.facts.coverageRecordedAt &&
          read.facts.registration.sampledAt == read.wire.sourceSampleTick &&
          read.wire.sourceSampleTick <= read.wire.publishedTick && read.wire.sequence > retained.wire.sequence &&
          Row(read.facts.registration, 930).attempts == 1, "RSO2 payload/coverage/acquisition pairing");
}
static void CoverageContentionIsWholeUnknown() {
    Fixture f; f.observer.Coverage(O::TenQQtCoverage, true); auto prior = f.ReadNow();
    Need(O::TestAccess::LockCoverage(f.observer), "coverage test lock");
    f.observer.Coverage(O::MfcCoverage, true); f.Publish(); auto unknown = f.ReadNow();
    O::TestAccess::UnlockCoverage(f.observer);
    Check(unknown.result.ok() && !unknown.facts.coverageKnown && !unknown.facts.coverageInstalled &&
          !unknown.facts.coverageRecordedAt, "coverage/time torn during contention");
    f.Publish(); auto restored = f.ReadNow();
    Check(restored.result.ok() && restored.facts.coverageKnown == 1 && restored.facts.coverageInstalled == 1 &&
          restored.facts.coverageRecordedAt == prior.facts.coverageRecordedAt,
          "lost coverage update fabricated known installation");
}
struct Pause {
    Handle entered, release; std::atomic<bool> timedOut{false};
    Pause() {
        entered.value = CreateEventW(nullptr, TRUE, FALSE, nullptr);
        release.value = CreateEventW(nullptr, TRUE, FALSE, nullptr);
        Need(entered.value && release.value, "own publication events");
    }
    static void AtSnapshot(void* value) {
        auto& pause = *static_cast<Pause*>(value); SetEvent(pause.entered.value);
        if (WaitForSingleObject(pause.release.value, 3000) != WAIT_OBJECT_0) pause.timedOut.store(true);
    }
};
struct PausedPublisher {
    Fixture& fixture; Pause pause; std::thread thread;
    explicit PausedPublisher(Fixture& f) : fixture(f) {
        f.observer.afterSnapshotForTest = &Pause::AtSnapshot; f.observer.afterSnapshotContextForTest = &pause;
        O::TestAccess::Force(f.observer); thread = std::thread([&] { fixture.observer.MaybePublish(); });
        if (WaitForSingleObject(pause.entered.value, 3000) != WAIT_OBJECT_0) {
            Resume(); throw std::runtime_error("PRECONDITION: publisher did not reach acquired snapshot");
        }
    }
    void Resume() {
        if (thread.joinable()) { SetEvent(pause.release.value); thread.join(); }
        fixture.observer.afterSnapshotForTest = nullptr; fixture.observer.afterSnapshotContextForTest = nullptr;
    }
    ~PausedPublisher() { Resume(); }
};
static void BusyResetCannotReviveOldSnapshot() {
    Fixture f; auto call = Fake(940, FD_READ); Invoke(call); f.Publish(); auto before = f.Bank();
    PausedPublisher paused(f); auto errors = SeedErrors(19093); f.observer.ResetScope();
    Check(SameErrors(errors, O::Errors::Capture()) && f.observer.Retired() && !O::Active(), "busy reset did not retire without clobbering errors");
    auto stopped = f.ReadNow();
    Check(stopped.result.code == C::Code::Stopped && stopped.state.processAlive && stopped.state.producerClosed,
          "busy reset exposed old table as current");
    paused.Resume(); Check(!paused.pause.timedOut.load(), "publication barrier timed out");
    auto after = f.Bank(); f.observer.MaybePublish(); auto again = f.ReadNow();
    Check(after.sequence == before.sequence && after.sourceSampleTick == before.sourceSampleTick &&
          again.result.code == C::Code::Stopped && !again.state.snapshotValid, "old acquired snapshot revived after reset");
}
static void CoreResetContentionRetiresChannel() {
    Fixture f; auto before = f.Bank(); Need(F::TestAccess::Lock(f.observer.core), "core test lock");
    f.observer.ResetScope(); F::TestAccess::Unlock(f.observer.core);
    auto stopped = f.ReadNow(); auto after = f.Bank();
    Check(f.observer.Retired() && stopped.result.code == C::Code::Stopped &&
          after.sequence == before.sequence, "failed core reset republished previous scope");
}
static void CleanResetGetsNewEmptyScope() {
    Fixture f; auto call = Fake(941, FD_READ); Invoke(call); f.Publish(); auto before = f.ReadNow();
    f.observer.ResetScope(); auto after = f.ReadNow();
    Check(!f.observer.Retired() && after.result.ok() && after.wire.sequence > before.wire.sequence &&
          after.facts.registration.scope != before.facts.registration.scope && !Rows(after.facts.registration) &&
          !after.facts.registration.incomplete, "successful reset mixed old scope facts");
}

struct Window {
    static constexpr UINT message = WM_APP + 441;
    HWND value = nullptr; ATOM klass = 0; unsigned reads = 0; int eventError = 0; SOCKET expected = INVALID_SOCKET;
    std::wstring name;
    static LRESULT CALLBACK Procedure(HWND window, UINT msg, WPARAM wp, LPARAM lp) {
        auto* self = reinterpret_cast<Window*>(GetWindowLongPtrW(window, GWLP_USERDATA));
        if (msg == WM_NCCREATE) {
            self = static_cast<Window*>(reinterpret_cast<CREATESTRUCTW*>(lp)->lpCreateParams);
            SetWindowLongPtrW(window, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(self));
        }
        if (self && msg == message && static_cast<SOCKET>(wp) == self->expected) {
            if (WSAGETSELECTEVENT(lp) == FD_READ) { ++self->reads; self->eventError = WSAGETSELECTERROR(lp); }
            return 0;
        }
        return DefWindowProcW(window, msg, wp, lp);
    }
    Window() {
        name = L"QQT.SelfRegistrationFixture." + std::to_wstring(GetCurrentProcessId());
        WNDCLASSW wc{}; wc.lpfnWndProc = &Procedure; wc.hInstance = GetModuleHandleW(nullptr); wc.lpszClassName = name.c_str();
        klass = RegisterClassW(&wc); Need(klass != 0, "own window class");
        value = CreateWindowExW(0, name.c_str(), L"Self registration fixture", 0, 0, 0, 0, 0,
            HWND_MESSAGE, nullptr, wc.hInstance, this);
        if (!value) { UnregisterClassW(name.c_str(), wc.hInstance); klass = 0; }
        Need(value != nullptr, "own message-only window");
    }
    ~Window() { if (value) DestroyWindow(value); if (klass) UnregisterClassW(name.c_str(), GetModuleHandleW(nullptr)); }
    bool WaitForRead(unsigned prior) {
        const uint64_t deadline = GetTickCount64() + 2000;
        while (GetTickCount64() < deadline) {
            MSG msg{};
            while (PeekMessageW(&msg, value, 0, 0, PM_REMOVE)) { TranslateMessage(&msg); DispatchMessageW(&msg); }
            if (reads > prior) return true;
            MsgWaitForMultipleObjects(0, nullptr, FALSE, 10, QS_ALLINPUT);
        }
        return false;
    }
};
struct SocketPair {
    SOCKET receiver = INVALID_SOCKET, sender = INVALID_SOCKET;
    sockaddr_in destination{}, source{};
    SocketPair(SOCKET input) : receiver(input) {
        Need(receiver != INVALID_SOCKET, "own UDP receiver"); sender = ::socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
        if (sender == INVALID_SOCKET) { ::closesocket(receiver); receiver = INVALID_SOCKET; }
        Need(sender != INVALID_SOCKET, "own UDP sender");
        destination.sin_family = source.sin_family = AF_INET;
        destination.sin_addr.s_addr = source.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        Need(::bind(receiver, reinterpret_cast<sockaddr*>(&destination), sizeof(destination)) == 0, "own receiver bind");
        Need(::bind(sender, reinterpret_cast<sockaddr*>(&source), sizeof(source)) == 0, "own sender bind");
        int length = sizeof(destination); Need(::getsockname(receiver, reinterpret_cast<sockaddr*>(&destination), &length) == 0, "receiver port");
        length = sizeof(source); Need(::getsockname(sender, reinterpret_cast<sockaddr*>(&source), &length) == 0, "sender port");
    }
    ~SocketPair() { if (receiver != INVALID_SOCKET) ::closesocket(receiver); if (sender != INVALID_SOCKET) ::closesocket(sender); }
    void Send(const std::string& data) {
        Need(::sendto(sender, data.data(), static_cast<int>(data.size()), 0,
            reinterpret_cast<const sockaddr*>(&destination), sizeof(destination)) == static_cast<int>(data.size()), "own UDP send");
    }
    void ReadExact(const std::string& expected, decltype(&::recvfrom) receive) {
        fd_set set; FD_ZERO(&set); FD_SET(receiver, &set); timeval timeout{1, 0};
        Need(::select(0, &set, nullptr, nullptr, &timeout) == 1, "own UDP readable");
        std::array<char, 128> buffer{}; sockaddr_in from{}; int length = sizeof(from);
        const int got = receive(receiver, buffer.data(), static_cast<int>(buffer.size()), 0,
            reinterpret_cast<sockaddr*>(&from), &length);
        Check(got == static_cast<int>(expected.size()) && std::memcmp(buffer.data(), expected.data(), expected.size()) == 0 &&
              length == sizeof(from) && from.sin_family == AF_INET && from.sin_addr.s_addr == htonl(INADDR_LOOPBACK) &&
              from.sin_port == source.sin_port, "own native receive bytes/source/length");
    }
};
struct SystemLegacy {
    HMODULE module = nullptr;
    AsyncFn asyncSelect = nullptr;
    decltype(&::recvfrom) receive = nullptr;
    decltype(&::socket) create = nullptr;
    decltype(&::WSACleanup) cleanup = nullptr;
    bool started = false;
    SystemLegacy() {
        wchar_t path[MAX_PATH]{}; const UINT n = GetSystemDirectoryW(path, MAX_PATH);
        Need(n && n + 13 < MAX_PATH, "system directory"); std::wcscat(path, L"\\WSOCK32.dll");
        module = LoadLibraryExW(path, nullptr, LOAD_LIBRARY_SEARCH_SYSTEM32); Need(module != nullptr, "ordinary system WSOCK32 only");
        asyncSelect = reinterpret_cast<AsyncFn>(GetProcAddress(module, "WSAAsyncSelect"));
        receive = reinterpret_cast<decltype(receive)>(GetProcAddress(module, "recvfrom"));
        create = reinterpret_cast<decltype(create)>(GetProcAddress(module, "socket"));
        cleanup = reinterpret_cast<decltype(cleanup)>(GetProcAddress(module, "WSACleanup"));
        auto startup = reinterpret_cast<decltype(&::WSAStartup)>(GetProcAddress(module, "WSAStartup"));
        Need(asyncSelect && receive && create && cleanup && startup, "system legacy exports");
        Need(reinterpret_cast<AsyncFn>(GetProcAddress(module, MAKEINTRESOURCEA(101))) == asyncSelect, "legacy ordinal101 matches named API");
        WSADATA data{}; Need(startup(MAKEWORD(1, 1), &data) == 0, "own legacy WSAStartup"); started = true;
    }
    ~SystemLegacy() { if (started) cleanup(); if (module) FreeLibrary(module); }
};
struct RealCall {
    AsyncFn function = nullptr; unsigned calls = 0; bool exact = true;
    SOCKET socket = INVALID_SOCKET; HWND window = nullptr; UINT message = 0; long mask = 0;
    O::Errors entering{}, returned{};
};
static RealCall* realCall = nullptr;
static int WSAAPI CountedNative(SOCKET socket, HWND window, unsigned message, long mask) {
    auto& call = *realCall; ++call.calls;
    call.exact &= call.socket == socket && call.window == window && call.message == message && call.mask == mask &&
                  SameErrors(call.entering, O::Errors::Capture());
    const int result = call.function(socket, window, message, mask); call.returned = O::Errors::Capture(); return result;
}
static int RealRegistration(RealCall& call, F::Source source) {
    call.calls = 0; call.exact = true; realCall = &call; call.entering = SeedErrors(19094);
    const int result = Hooks::AsyncSelectUsing(call.socket, call.window, call.message, call.mask, source, &CountedNative);
    const auto returned = O::Errors::Capture(); realCall = nullptr;
    Check(call.calls == 1 && call.exact && SameErrors(returned, call.returned), "real native once/args/errors"); return result;
}
static unsigned createCalls = 0, closeCalls = 0;
static O::Errors closeReturned{};
static SOCKET WSAAPI CountedCreate(int af, int type, int protocol) { ++createCalls; return ::socket(af, type, protocol); }
static int WSAAPI CountedClose(SOCKET socket) { ++closeCalls; const int result = ::closesocket(socket); closeReturned = O::Errors::Capture(); return result; }
static void OwnUdpControl(bool legacy) {
    Fixture f; Window window; SystemLegacy* system = nullptr;
    // The legacy object loads only the absolute system DLL, never an application DLL.
    std::unique_ptr<SystemLegacy> owner;
    if (legacy) { owner.reset(new SystemLegacy); system = owner.get(); }
    const unsigned previousCreates = createCalls;
    SOCKET input = legacy ? system->create(AF_INET, SOCK_DGRAM, IPPROTO_UDP) :
        Hooks::CreateUsing(AF_INET, SOCK_DGRAM, IPPROTO_UDP, &CountedCreate);
    if (legacy) O::Created(input);
    else Check(createCalls == previousCreates + 1, "create wrapper native count");
    SocketPair sockets(input); window.expected = sockets.receiver;
    const auto source = legacy ? F::Source::MFC : F::Source::TenQQt;
    RealCall call; call.function = legacy ? system->asyncSelect : &::WSAAsyncSelect;
    call.socket = sockets.receiver; call.window = window.value; call.message = Window::message; call.mask = FD_READ;
    Check(RealRegistration(call, source) == 0, "real registration result");
    const std::string first = legacy ? "self-legacy-first" : "self-ws2-first";
    sockets.Send(first); Check(window.WaitForRead(0) && window.eventError == 0, "real own FD_READ not observed");
    sockets.ReadExact(first, legacy ? system->receive : &::recvfrom);
    call.mask = 0; Check(RealRegistration(call, source) == 0, "real mask0 result");
    auto snapshot = f.CoreCopy(); const auto& row = Row(snapshot, sockets.receiver);
    Check(row.lifetimeKnown && row.attempts == 2 && row.succeeded == 2 && row.successfulCancels == 1 &&
          row.lastObservedSuccessfulRegistration.known && row.lastObservedSuccessfulRegistration.parameters.mask == 0 &&
          row.lastObservedSuccessfulRegistration.parameters.source == source && !row.closeSucceededKnown,
          "real registration/cancellation facts");
    const std::string second = legacy ? "self-legacy-after-cancel" : "self-ws2-after-cancel";
    sockets.Send(second); sockets.ReadExact(second, legacy ? system->receive : &::recvfrom);
    // Deliberately no assertion that queued pre-cancel messages disappear.
    const unsigned previousCloses = closeCalls; const SOCKET closedSocket = sockets.receiver;
    const int result = Hooks::CloseUsing(sockets.receiver, &CountedClose); const auto errors = O::Errors::Capture();
    if (result == 0) sockets.receiver = INVALID_SOCKET;
    Check(result == 0 && closeCalls == previousCloses + 1 && SameErrors(errors, closeReturned), "own close once/result/errors");
    snapshot = f.CoreCopy(); Check(!Row(snapshot, closedSocket).active && Row(snapshot, closedSocket).closeSucceededKnown,
        "own successful close not recorded");
    std::printf("CONTROL api=%s fd_read=%u packets=2 cancel_native_calls=1 create_native_calls=%u close_native_calls=1 queued_old_messages=Unknown\n",
        legacy ? "system-WSOCK32" : "WS2_32", window.reads, legacy ? 1u : createCalls - previousCreates);
}
static void Ws2Control() { OwnUdpControl(false); }
static void LegacyControl() { OwnUdpControl(true); }
static void RealFailureReturnsOriginal() {
    Fixture f; Window window; RealCall call; call.function = &::WSAAsyncSelect; call.socket = INVALID_SOCKET;
    call.window = window.value; call.message = Window::message; call.mask = FD_READ;
    Check(RealRegistration(call, F::Source::TenQQt) == SOCKET_ERROR, "real invalid socket did not fail");
    auto snapshot = f.CoreCopy(); const auto& row = Row(snapshot, INVALID_SOCKET);
    Check(!row.lifetimeKnown && row.failed == 1 && !row.succeeded && !row.lastObservedSuccessfulRegistration.known &&
          row.lastAttempt.wsaError == call.returned.winsock && row.lastAttempt.win32Error == call.returned.win32,
          "real failure became registration success");
}

int main() {
    WSADATA data{}; if (::WSAStartup(MAKEWORD(2, 2), &data) != 0) return 2;
    struct Test { const char* name; void (*run)(); };
    const Test tests[] = {
        {"default OFF native once and no channel", DefaultOff},
        {"facade exact caller/completion fields", FakeSuccessAndFields},
        {"failed registration preserves successful history", FakeFailureKeepsSuccess},
        {"unknown diagnostic input never vetoes native", UnknownObservationDoesNotVetoNative},
        {"native runs outside Core lock", NativeOutsideCoreLock},
        {"nested registration overlap stays unordered", NestedOverlap},
        {"close and Created lifecycle without guesses", LifecycleWithoutGuessing},
        {"full creation retires diagnostics only", CreatedFullRetiresOnlyDiagnostics},
        {"publication ABI/source time/coverage", PublicationAndCoverage},
        {"coverage contention is whole Unknown then coherent", CoverageContentionIsWholeUnknown},
        {"busy Reset cannot revive acquired old snapshot", BusyResetCannotReviveOldSnapshot},
        {"Core reset contention stops publication", CoreResetContentionRetiresChannel},
        {"clean Reset publishes new empty scope", CleanResetGetsNewEmptyScope},
        {"own WS2 UDP window FD_READ/read/cancel control", Ws2Control},
        {"own legacy WSOCK32 UDP window control", LegacyControl},
        {"real native failure retains original result/errors", RealFailureReturnsOriginal}
    };
    unsigned pass = 0, businessFail = 0, fixtureFail = 0;
    std::printf("RSO2 ABI=%zu RSG2=%zu pointer=%zu; self-process/window/loopback only\n", sizeof(O::Snapshot), sizeof(F::Snapshot), sizeof(void*));
    for (const auto& test : tests) {
        try { test.run(); ++pass; std::printf("PASS %s\n", test.name); }
        catch (const std::exception& error) {
            const bool fixture = std::strncmp(error.what(), "PRECONDITION:", 13) == 0;
            if (fixture) ++fixtureFail; else ++businessFail;
            std::printf("%s %s: %s\n", fixture ? "FIXTURE_FAIL" : "BUSINESS_FAIL", test.name, error.what());
        }
    }
    ::WSACleanup();
    std::printf("RESULT passed=%u business_failed=%u fixture_failed=%u skipped=0\n", pass, businessFail, fixtureFail);
    return businessFail || fixtureFail ? 1 : 0;
}
