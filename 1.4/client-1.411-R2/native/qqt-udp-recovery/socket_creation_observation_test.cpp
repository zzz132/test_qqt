#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_RECEIVE_OBSERVER_TEST
#define QQT_SOCKET_GENERATION_TEST
#include "hooks.h"
#include <cstdio>
#include <stdexcept>
#include <thread>
#include <vector>

namespace QqtSocketObservation {
struct TestAccess {
    static bool Lock(Core& core) { return !core.lock_.test_and_set(std::memory_order_acquire); }
    static void Unlock(Core& core) { core.lock_.clear(std::memory_order_release); }
};
}
using QqtUDPRecovery::Hooks;
using namespace QqtSocketObservation;
static unsigned passed = 0, failed = 0;
static void Check(bool ok, const char* text) {
    std::printf("%s %s\n", ok ? "PASS" : "FAIL", text);
    ok ? ++passed : ++failed;
}
static void Require(bool ok, const char* text) { if (!ok) throw std::runtime_error(text); }
static Snapshot Take(Observer* observer) {
    Snapshot s{}; Require(observer->core.Snapshot(s, GetTickCount64()), "Snapshot"); return s;
}
static const SocketFacts& Row(const Snapshot& s, SOCKET socket) {
    for (const auto& r : s.sockets) if (r.generation && r.socket == static_cast<uint64_t>(socket)) return r;
    throw std::runtime_error("row absent");
}
static sockaddr_in Local(SOCKET socket) {
    sockaddr_in a{}; int n = sizeof(a);
    Require(::getsockname(socket, reinterpret_cast<sockaddr*>(&a), &n) == 0, "getsockname"); return a;
}
static void Bind(SOCKET socket, sockaddr_in a = {}) {
    a.sin_family = AF_INET; a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    Require(::bind(socket, reinterpret_cast<const sockaddr*>(&a), sizeof(a)) == 0, "bind");
    DWORD timeout = 2000;
    Require(::setsockopt(socket, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char*>(&timeout), sizeof(timeout)) == 0, "recv timeout");
}
static void Deliver(SOCKET sender, SOCKET receiver) {
    const auto address = Local(receiver);
    char data[18]{}; data[1] = sizeof(data); data[14] = 2;
    Require(::sendto(sender, data, sizeof(data), 0, reinterpret_cast<const sockaddr*>(&address), sizeof(address)) == sizeof(data), "native send");
    char result[64]{};
    Require(Hooks::Receive(receiver, result, sizeof(result), 0, nullptr, nullptr) == sizeof(data), "shim receive");
    Require(std::memcmp(data, result, sizeof(data)) == 0, "native payload preserved");
}
static HANDLE closedNative = nullptr, releaseClose = nullptr;
static bool closeTimedOut = false;
struct ReleaseAndJoin {
    std::thread& thread;
    HANDLE release;
    ~ReleaseAndJoin() { if (thread.joinable()) { SetEvent(release); thread.join(); } }
};
static void PauseClose(SOCKET) {
    SetEvent(closedNative);
    closeTimedOut = WaitForSingleObject(releaseClose, 5000) != WAIT_OBJECT_0;
}
static SOCKET WSAAPI TaggedCreate(int af, int type, int protocol) {
    const SOCKET value = ::socket(af, type, protocol);
    WSASetLastError(19771);
    return value;
}

int main() {
    WSADATA wsa{};
    try {
        Require(::WSAStartup(MAKEWORD(2,2), &wsa) == 0, "WSAStartup");
        SetEnvironmentVariableW(L"QQT_SOCKET_OBSERVE", L"1");
        SetEnvironmentVariableW(L"QQT_RECEIVE_PREFLIGHT", L"0");
        SetEnvironmentVariableW(L"QQT_RELAY_COMPRESSION", L"0");
        SetEnvironmentVariableW(L"QQT_PEER_DIRECT_PROBE", L"0");
        Hooks::Instance().ConfigureReceivePreflightFromEnvironment();
        ConfigureFromEnvironment();
        auto* observer = Active(); Require(observer != nullptr, "own optional observer");
        Check(sizeof(Snapshot) == 4032 && sizeof(SocketFacts) == 248, "unchanged diagnostic ABI");

        SOCKET sender = ::socket(AF_INET, SOCK_DGRAM, 0);
        SOCKET old = Hooks::Create(AF_INET, SOCK_DGRAM, 0);
        Require(sender != INVALID_SOCKET && old != INVALID_SOCKET, "own sockets");
        Bind(sender); Bind(old); Deliver(sender, old);
        const auto oldAddress = Local(old);
        const auto before = Take(observer);
        const auto oldFacts = Row(before, old);
        Check(oldFacts.api[0].succeeded == 1 && oldFacts.type2Returned == 1, "old socket receive facts established");

        closedNative = CreateEventW(nullptr, TRUE, FALSE, nullptr);
        releaseClose = CreateEventW(nullptr, TRUE, FALSE, nullptr);
        Require(closedNative && releaseClose, "close latches");
        int closeResult = SOCKET_ERROR;
        std::thread closer([&] {
            Hooks::afterNativeCloseForTest = &PauseClose;
            closeResult = Hooks::Close(old);
            Hooks::afterNativeCloseForTest = nullptr;
        });
        ReleaseAndJoin closeGuard{closer, releaseClose};
        if (WaitForSingleObject(closedNative, 3000) != WAIT_OBJECT_0) {
            SetEvent(releaseClose); closer.join(); throw std::runtime_error("native close latch timeout");
        }
        SOCKET fresh = INVALID_SOCKET;
        std::vector<SOCKET> held;
        for (unsigned n = 0; n < 256; ++n) {
            SOCKET trial = Hooks::Create(AF_INET, SOCK_DGRAM, 0);
            if (trial == old) { fresh = trial; break; }
            // Retain other real handles so allocation cannot keep choosing one
            // unrelated free descriptor. Reuse is still an OS prerequisite.
            if (trial != INVALID_SOCKET) held.push_back(trial);
            if (n % 16 == 15) Sleep(1);
        }
        for (const auto trial : held) Hooks::Close(trial);
        if (fresh == INVALID_SOCKET) {
            SetEvent(releaseClose); closer.join(); throw std::runtime_error("real numeric reuse not obtained");
        }
        Bind(fresh, oldAddress); // Same numeric handle AND same local port.
        const auto retired = Take(observer);
        Check(!Row(retired, old).active && Row(retired, old).type2Returned == 1,
              "observed creation retires old facts and retains old counts before new receive");
        Deliver(sender, fresh);
        const auto current = Take(observer);
        Check(Row(current, fresh).generation != oldFacts.generation,
              "new OS instance receives a new observation generation");
        Check(Row(current, fresh).type2Returned == 1 && Row(current, fresh).api[0].succeeded == 1,
              "new same-port instance does not inherit old receive counts");
        Check(current.scope == before.scope && Local(fresh).sin_port == oldAddress.sin_port,
              "creation identity is neither a scope reset nor a port heuristic");
        SetEvent(releaseClose); closer.join();
        Require(!closeTimedOut && closeResult == 0, "delayed native close completed normally");
        const auto after = Take(observer);
        Check(Row(after, fresh).active && Row(after, fresh).generation == Row(current, fresh).generation,
              "late old AfterClose cannot retire the new instance");
        Check(after.incomplete && after.staleTokens != 0,
              "late diagnostic event is conservatively stale and incomplete");
        Deliver(sender, fresh);
        Check(Row(Take(observer), fresh).type2Returned == 2, "new instance continues receiving after old close cleanup");
        Hooks::Close(fresh); ::closesocket(sender);
        CloseHandle(closedNative); CloseHandle(releaseClose);

        const auto beforeFailure = Take(observer);
        SOCKET invalid = Hooks::Create(-1, SOCK_DGRAM, 0);
        const int createError = WSAGetLastError();
        Check(invalid == INVALID_SOCKET && createError != 0 && Active() == observer,
              "failed creation preserves native failure and leaves observer active");
        Check(Take(observer).lastSlotGeneration == beforeFailure.lastSlotGeneration,
              "failed creation does not allocate or reset observation generations");

        const auto eventName = qqt_snapshot_channel::ObjectNames(observer->publisher.identity()).closed;
        HANDLE closed = OpenEventW(SYNCHRONIZE, FALSE, eventName.c_str());
        Require(closed != nullptr, "own closed-event reader");
        Require(TestAccess::Lock(observer->core), "hold own core lock");
        const ULONGLONG start = GetTickCount64();
        SOCKET extra = Hooks::CreateUsing(AF_INET, SOCK_DGRAM, 0, &TaggedCreate);
        const int taggedError = WSAGetLastError();
        const ULONGLONG elapsed = GetTickCount64() - start;
        TestAccess::Unlock(observer->core);
        Check(extra != INVALID_SOCKET && taggedError == 19771 && elapsed < 1000,
              "contended diagnostics do not wait or change native create return/error");
        Check(observer->retired.load() && Active() == nullptr,
              "unrecorded creation stops optional observation instead of mixing instances");
        Check(WaitForSingleObject(closed, 0) == WAIT_OBJECT_0,
              "contended creation signals diagnostic reader Closed/Unknown");
        Check(Take(observer).incomplete != 0, "contention remains incomplete in the core");
        Hooks::Close(extra); CloseHandle(closed);
        observer->RetireWithoutWaiting();
        ::WSACleanup();
    } catch (const std::exception& e) {
        std::printf("FIXTURE_ERROR %s\n", e.what()); return 2;
    }
    std::printf("RESULT passed=%u failed=%u skipped=0\n", passed, failed);
    return failed ? 1 : 0;
}
