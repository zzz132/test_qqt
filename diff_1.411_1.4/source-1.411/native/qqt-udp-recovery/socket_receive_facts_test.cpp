#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <winsock2.h>
#include <windows.h>
#define QQT_RECEIVE_OBSERVER_TEST
#include "socket_receive_facts.h"
#include <algorithm>
#include <array>
#include <atomic>
#include <cstddef>
#include <cstdio>
#include <cstring>
#include <stdexcept>
#include <string>
#include <thread>
#include <vector>

namespace QqtSocketObservation {
struct TestAccess {
    static bool Lock(Core& core) { return !core.lock_.test_and_set(std::memory_order_acquire); }
    static void Unlock(Core& core) { core.lock_.clear(std::memory_order_release); }
    static void Saturate(Core& core, const Token& token) {
        auto& row = core.sockets_[token.slot];
        row.api[token.api].entered = UINT32_MAX;
        row.api[token.api].succeeded = UINT32_MAX;
        row.rawSucceeded = UINT32_MAX; row.controlSeen[0] = UINT32_MAX;
        row.controlConsumed = UINT32_MAX; row.decompressed = UINT32_MAX;
        row.rejected = UINT32_MAX; row.type2Returned = UINT32_MAX;
        row.failedClose = UINT32_MAX;
    }
    static void SaturateContention(Core& core) { core.contention_.store(UINT32_MAX); }
    static void ExhaustSerial(Core& core) { core.serial_ = kCompletedBit - 1; }
    static void ExhaustScope(Core& core) { core.scope_ = UINT32_MAX; }
};
}
using QqtSocketObservation::Api;
using QqtSocketObservation::ControlKind;
using QqtSocketObservation::Core;
using QqtSocketObservation::Metadata;
using QqtSocketObservation::Snapshot;
using QqtSocketObservation::SocketFacts;
using QqtSocketObservation::TestAccess;
using QqtSocketObservation::Token;
using namespace QqtSocketObservation;

static unsigned passed = 0, failed = 0;
static void Check(bool ok, const std::string& name) {
    std::printf("%s %s\n", ok ? "PASS" : "FAIL", name.c_str());
    if (ok) ++passed; else ++failed;
}
static void Require(bool ok, const char* message) {
    if (!ok) throw std::runtime_error(message);
}
static Snapshot Take(Core& core, uint64_t now = 100) {
    Snapshot snapshot{};
    Require(core.Snapshot(snapshot, now), "uncontended Snapshot failed");
    return snapshot;
}
static const SocketFacts& Row(const Snapshot& snapshot, uint64_t socket) {
    for (const auto& row : snapshot.sockets)
        if (row.generation && row.socket == socket) return row;
    throw std::runtime_error("expected socket row absent");
}
static uint32_t Active(const Snapshot& snapshot) {
    uint32_t count = 0;
    for (const auto& row : snapshot.sockets) count += row.active != 0;
    return count;
}
static void CoreTests() {
    Check(sizeof(Snapshot) == 4032 && sizeof(SocketFacts) == 248 &&
          offsetof(SocketFacts, metadataAgeMs) == 244 && offsetof(Snapshot, sockets) == 64,
          "fixed x86/x64 POD ABI: 4032 bytes, metadata age at 244");
    {
        Core core; WSASetLastError(19991);
        Token none = core.Begin(Api::RecvFrom, 11, 64, 0, 1);
        core.RawResult(none, -1, WSAEWOULDBLOCK); core.Control(none, ControlKind::QUR, true);
        core.Decompressed(none); core.Rejected(none); core.End(none, -1, WSAEWOULDBLOCK, false, 2);
        core.Closed(core.FindForClose(11), true, 3);
        const auto snapshot = Take(core, 4);
        Check(!none && !snapshot.enabled && !Active(snapshot) && !snapshot.incomplete &&
              WSAGetLastError() == 19991, "default disabled is inert and preserves WSA error");
        bool unknown = true;
        for (const auto& row : snapshot.sockets) unknown &= row.metadataAgeMs == UINT32_MAX;
        Check(unknown, "unsampled metadata is Unknown, including unused slots");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        for (unsigned n = 0; n < 4; ++n) {
            auto token = core.Begin(static_cast<Api>(n), 12 + n % 2, 80 + n, n, 10);
            Require(bool(token), "four API Begin");
            core.RawResult(token, static_cast<int>(n), 14400 + n);
            core.End(token, static_cast<int>(n), 14400 + n, false, 11);
        }
        const auto snapshot = Take(core);
        bool correct = Active(snapshot) == 2;
        for (unsigned n = 0; n < 4; ++n) {
            const auto& facts = Row(snapshot, 12 + n % 2).api[n];
            correct &= facts.entered == 1 && facts.succeeded == 1 && !facts.failed &&
                       facts.completedLength == 80 + static_cast<int>(n) && facts.completedFlags == static_cast<int>(n);
        }
        Check(correct, "four outer APIs and two sockets stay separate");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        auto a = core.Begin(Api::Recv, 20, 17, MSG_PEEK, 1);
        auto b = core.Begin(Api::Recv, 20, 29, 0, 2);
        core.RawResult(b, -1, WSAEWOULDBLOCK); core.End(b, -1, WSAEWOULDBLOCK, false, 3);
        core.RawResult(a, 8, 919); core.End(a, 8, 919, true, 4);
        auto snapshot = Take(core); const auto& row = Row(snapshot, 20); const auto& api = row.api[1];
        Check(api.entered == 2 && api.succeeded == 1 && api.failed == 1 &&
              api.lastEnterSerial == b.serial && api.lastCompleteSerial == a.serial &&
              api.completedLength == 17 && api.completedFlags == MSG_PEEK &&
              api.completedResult == 8 && api.completedError == 919 && row.rawLastSerial == a.serial,
              "out-of-order completions retain their own length/flags/result serial");
        Check(row.type2Returned == 0 && snapshot.invalidInputs == 0,
              "PEEK success records API completion but never type2 consumption");
        core.End(a, 8, 919, true, 5);
        Check(Row(Take(core), 20).api[1].succeeded == 1 && Take(core).staleTokens == 1,
              "duplicate completion cannot double count");
        auto c = core.Begin(Api::Recv, 20, 24, 0, 6);
        core.End(c, 24, 77, true, 7);
        Check(Row(Take(core), 20).type2Returned == 1,
              "non-PEEK positive type2 API return counted once, not application proof");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        auto peek = core.Begin(Api::MfcRecvFrom, 21, 64, MSG_PEEK, 1);
        for (unsigned n = 0; n < 4; ++n) core.Control(peek, static_cast<ControlKind>(n), true);
        core.RawResult(peek, 32, 0); core.Decompressed(peek); core.Rejected(peek);
        core.End(peek, 32, 0, true, 2);
        auto normal = core.Begin(Api::MfcRecvFrom, 21, 64, 0, 3);
        for (unsigned n = 0; n < 4; ++n) core.Control(normal, static_cast<ControlKind>(n), true);
        core.RawResult(normal, 8, 0); core.RawResult(normal, -1, WSAEWOULDBLOCK);
        core.End(normal, -1, WSAEWOULDBLOCK, false, 4);
        const auto snapshot = Take(core); const auto& row = Row(snapshot, 21);
        bool seen = true; for (auto value : row.controlSeen) seen &= value == 2;
        Check(seen && row.controlConsumed == 4 && row.decompressed == 1 && row.rejected == 1,
              "QUR/QRV/QRC/QDP: PEEK seen only, normal consumed aggregate");
        Check(row.rawSucceeded == 2 && row.rawFailed == 1 && row.api[2].entered == 2,
              "raw counters describe completed syscalls, including multiple raw results per outer call");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        auto old = core.Begin(Api::RecvFrom, 30, 64, 0, 1);
        auto firstClose = core.FindForClose(30); auto delayedClose = core.FindForClose(30);
        core.Closed(firstClose, false, 2);
        Check(Row(Take(core), 30).active == 1 && Row(Take(core), 30).failedClose == 1,
              "failed close leaves observed socket generation active");
        core.Closed(firstClose, true, 3);
        Check(Row(Take(core), 30).active == 0, "successful observed close retires the slot");
        auto reused = core.Begin(Api::RecvFrom, 30, 7, 0, 4);
        core.End(old, 61, 0, true, 5); core.Closed(delayedClose, true, 6);
        core.End(reused, 7, 123, false, 7);
        const auto snapshot = Take(core); const auto& row = Row(snapshot, 30);
        Check(reused.generation != old.generation && row.active && row.api[0].entered == 1 &&
              row.api[0].succeeded == 1 && row.api[0].completedLength == 7 && !row.type2Returned &&
              snapshot.staleTokens == 2,
              "observed handle reuse rejects delayed End and delayed close from old generation");
        auto noObservedClose = core.Begin(Api::RecvFrom, 30, 9, 0, 8);
        Check(noObservedClose.generation == reused.generation,
              "unobserved OS reuse remains Unknown; the core does not invent a generation");
        Require(core.Reset(9), "reset");
        auto afterReset = core.Begin(Api::RecvFrom, 30, 3, 0, 10);
        core.End(noObservedClose, 9, 0, true, 11); core.End(afterReset, 3, 0, false, 12);
        Check(afterReset.scope != noObservedClose.scope && afterReset.serial > noObservedClose.serial &&
              Row(Take(core), 30).api[0].succeeded == 1,
              "scope reset invalidates old tokens without reusing completion serials");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        auto a = core.Begin(Api::Recv, 40, 64, 0, 1);
        Require(core.MetadataDue(a, 100), "first metadata claim");
        core.SetMetadata(a, Metadata{5000, 18000, SOCK_DGRAM, KnownLocalPort | KnownPeerPort | KnownType}, 120);
        core.End(a, 1, 0, false, 121);
        Check(Row(Take(core, 150), 40).metadataAgeMs == 30 &&
              Row(Take(core, 150), 40).metadata.localPort == 5000,
              "metadata age is measured from the completed OS query supplied by caller");
        Check(Row(Take(core, 119), 40).metadataAgeMs == UINT32_MAX &&
              Row(Take(core, uint64_t(120) + UINT32_MAX), 40).metadataAgeMs == UINT32_MAX,
              "metadata reverse clock and unrepresentable age are Unknown");
        auto b = core.Begin(Api::Recv, 40, 64, 0, 122);
        Check(!core.MetadataDue(b, 5099) && core.MetadataDue(b, 5100),
              "metadata OS-query claim throttled to once per slot per five seconds");
        core.End(b, 1, 0, false, 5101);
        core.SetMetadata(b, Metadata{7000, 9999, SOCK_STREAM, KnownLocalPort}, 5102);
        auto snapshot = Take(core, 5110); const auto& row = Row(snapshot, 40);
        Check(row.metadata.localPort == 7000 && row.metadata.peerPort == 0 && row.metadata.socketType == 0 &&
              row.metadataAgeMs == 8, "metadata may complete after End; unknown fields are cleared");
        core.SetMetadata(a, Metadata{8888, 0, 0, KnownLocalPort}, 5111);
        core.SetMetadata(b, Metadata{7777, 0, 0, KnownLocalPort}, 5112);
        Check(Row(Take(core, 5120), 40).metadata.localPort == 7000 &&
              !core.MetadataDue(b, 12000), "superseded/duplicate metadata writes and repeated same-token claims rejected");
        auto c = core.Begin(Api::Recv, 40, 64, 0, 12001);
        Require(core.MetadataDue(c, 12001), "unknown metadata claim");
        core.SetMetadata(c, Metadata{1, 2, 3, 0}, 12002);
        const auto unknown = Row(Take(core, 12003), 40);
        Check(!unknown.metadata.knownMask && !unknown.metadata.localPort &&
              !unknown.metadata.peerPort && !unknown.metadata.socketType && unknown.metadataAgeMs == UINT32_MAX,
              "all failed OS queries keep metadata and age explicitly Unknown");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        for (uint64_t socket = 0; socket < 16; ++socket) {
            auto token = core.Begin(Api::Recv, 100 + socket, 1, 0, 1);
            Require(bool(token), "sixteen slots"); core.End(token, 1, 0, false, 2);
        }
        auto dropped = core.Begin(Api::Recv, 999, 1, 0, 3);
        const auto snapshot = Take(core);
        Check(!dropped && Active(snapshot) == 16 && snapshot.droppedFull == 1 && snapshot.incomplete,
              "sixteen active slots: extra observation drops with incomplete");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        std::array<Token, kCallCapacity> tokens{};
        for (auto& token : tokens) { token = core.Begin(Api::Recv, 200, 1, 0, 1); Require(bool(token), "64 in-flight calls"); }
        Check(!core.Begin(Api::Recv, 200, 1, 0, 1) && Take(core).droppedFull == 1,
              "bounded in-flight table also drops explicitly when full");
        Require(TestAccess::Lock(core), "hold test lock");
        for (auto& token : tokens) core.End(token, 1, 0, false, 2);
        Snapshot stale{}; stale.schema = 99;
        const bool result = core.Snapshot(stale, 2);
        TestAccess::Unlock(core);
        Check(!result && stale.schema == 0 && Take(core).incomplete && Take(core).droppedContention >= 65,
              "contended Snapshot fails without retaining a cached fresh payload");
        bool reused = true;
        for (auto& token : tokens) { token = core.Begin(Api::Recv, 200, 2, 0, 3); reused &= bool(token); }
        for (auto& token : tokens) core.End(token, 2, 0, false, 4);
        Check(reused && Row(Take(core), 200).api[1].succeeded == 64,
              "dropped End marks completion without waiting and cannot permanently exhaust table");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        auto token = core.Begin(Api::RecvFrom, 300, 24, 0, 1);
        TestAccess::Saturate(core, token);
        auto second = core.Begin(Api::RecvFrom, 300, 24, 0, 1);
        core.RawResult(token, 24, 0); core.Control(token, ControlKind::QUR, true);
        core.Decompressed(token); core.Rejected(token); core.End(token, 24, 0, true, 2);
        core.Closed(core.FindForClose(300), false, 3);
        auto snapshot = Take(core); const auto& row = Row(snapshot, 300);
        Check(snapshot.overflow && snapshot.incomplete && row.api[0].entered == UINT32_MAX &&
              row.api[0].succeeded == UINT32_MAX && row.rawSucceeded == UINT32_MAX &&
              row.controlSeen[0] == UINT32_MAX && row.controlConsumed == UINT32_MAX &&
              row.decompressed == UINT32_MAX && row.rejected == UINT32_MAX &&
              row.type2Returned == UINT32_MAX && row.failedClose == UINT32_MAX && bool(second),
              "uint32 event counters saturate instead of wrapping and flag overflow");
        TestAccess::SaturateContention(core); Require(TestAccess::Lock(core), "hold lock");
        auto lost = core.Begin(Api::Recv, 301, 1, 0, 1); TestAccess::Unlock(core);
        Check(!lost && Take(core).droppedContention == UINT32_MAX,
              "atomic contention counter also saturates");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        TestAccess::ExhaustSerial(core);
        Check(!core.Begin(Api::Recv, 1, 1, 0, 1) && !Take(core).enabled && Take(core).overflow,
              "identity serial exhaustion disables observation instead of reusing tokens");
        Core scopes; TestAccess::ExhaustScope(scopes);
        Check(!scopes.SetEnabled(true, 1) && !Take(scopes).enabled && Take(scopes).overflow,
              "scope exhaustion fails closed for observation only");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        Require(TestAccess::Lock(core), "hold lock");
        bool reset = core.Reset(1); TestAccess::Unlock(core);
        Check(!reset && !Take(core).enabled && Take(core).incomplete,
              "failed try-reset reports failure and leaves observation disabled");
        Require(core.SetEnabled(true, 2), "enable again");
        auto token = core.Begin(Api::Recv, 400, 1, 0, 3);
        Require(core.SetEnabled(false, 4), "disable"); core.End(token, 1, 0, true, 5);
        Check(!Take(core).enabled && Active(Take(core)) == 0,
              "explicit disable starts an empty scope and rejects previous completions");
    }
    {
        Core core; WSASetLastError(19992);
        bool enabled = core.SetEnabled(true, 0);
        auto token = core.Begin(Api::Recv, 500, 17, MSG_PEEK, 1);
        core.RawResult(token, 17, 77); core.Control(token, ControlKind::QRV, true);
        core.Decompressed(token); core.Rejected(token);
        bool due = core.MetadataDue(token, 1); core.SetMetadata(token, Metadata{2, 3, 2, 7}, 2);
        core.End(token, 17, 77, true, 3); core.Closed(core.FindForClose(500), false, 4);
        auto snapshot = Take(core); bool reset = core.Reset(5);
        Check(enabled && due && reset && snapshot.schema == kSchema && WSAGetLastError() == 19992,
              "every core API preserves caller WSA error without accessing Winsock");
    }
    {
        Core core; Require(core.SetEnabled(true, 0), "enable");
        std::atomic<bool> start{false}, done{false};
        std::atomic<uint32_t> broken{0}, snapshots{0}, completed{0};
        std::vector<std::thread> workers;
        for (unsigned worker = 0; worker < 4; ++worker) workers.emplace_back([&, worker] {
            while (!start.load(std::memory_order_acquire)) std::this_thread::yield();
            for (int n = 0; n < 12000; ++n) {
                int length = 100 + int(worker) * 17 + n % 17;
                int flags = (length & 1) ? MSG_PEEK : 0;
                auto token = core.Begin(Api::Recv, 600, length, flags, uint64_t(n));
                if (token) {
                    core.RawResult(token, length, length ^ 0x55);
                    core.End(token, length, length ^ 0x55, false, uint64_t(n));
                }
                if (!(n % 31)) std::this_thread::yield();
            }
        });
        std::thread reader([&] {
            while (!start.load(std::memory_order_acquire)) std::this_thread::yield();
            while (!done.load(std::memory_order_acquire)) {
                Snapshot snapshot{};
                if (core.Snapshot(snapshot, 12345)) {
                    snapshots.fetch_add(1);
                    for (const auto& row : snapshot.sockets) if (row.generation) {
                        const auto& api = row.api[1];
                        if (api.lastCompleteSerial) {
                            completed.fetch_add(1);
                            if (api.completedResult != api.completedLength ||
                                api.completedError != (api.completedLength ^ 0x55) ||
                                api.completedFlags != ((api.completedLength & 1) ? MSG_PEEK : 0) ||
                                api.lastCompleteSerial > api.lastEnterSerial) broken.fetch_add(1);
                        }
                    }
                }
                std::this_thread::yield();
            }
        });
        start.store(true, std::memory_order_release);
        for (auto& worker : workers) worker.join();
        done.store(true, std::memory_order_release); reader.join();
        auto token = core.Begin(Api::Recv, 600, 200, 0, 1); core.End(token, 200, 200 ^ 0x55, false, 2);
        const auto final = Take(core);
        Check(!broken.load() && snapshots.load() > 0 && completed.load() > 0 &&
              final.incomplete && final.droppedContention > 0 && Row(final, 600).api[1].succeeded > 0,
              "concurrent real threads/snapshot preserve complete-call fields under dropped observations");
        std::printf("CONCURRENCY snapshots=%u with_completion=%u contention_lower_bound=%u\n",
                    snapshots.load(), completed.load(), final.droppedContention);
    }
}

using RecvFromFn = int (WSAAPI*)(SOCKET, char*, int, int, sockaddr*, int*);
using RecvFn = int (WSAAPI*)(SOCKET, char*, int, int);
struct SystemAPI {
    HMODULE module = nullptr;
    RecvFromFn legacyFrom = nullptr;
    RecvFn legacyRecv = nullptr;
    SystemAPI() {
        wchar_t directory[MAX_PATH]{};
        UINT size = GetSystemDirectoryW(directory, MAX_PATH);
        Require(size && size < MAX_PATH - 16, "system directory");
        std::wstring path(directory); path += L"\\WSOCK32.dll";
        module = LoadLibraryExW(path.c_str(), nullptr, LOAD_LIBRARY_SEARCH_SYSTEM32);
        Require(module != nullptr, "system WSOCK32 load");
        legacyFrom = reinterpret_cast<RecvFromFn>(GetProcAddress(module, "recvfrom"));
        legacyRecv = reinterpret_cast<RecvFn>(GetProcAddress(module, "recv"));
        Require(legacyFrom && legacyRecv, "system WSOCK32 entrypoints");
    }
    ~SystemAPI() { if (module) FreeLibrary(module); }
    SystemAPI(const SystemAPI&) = delete;
};
struct Pair {
    SOCKET rx = INVALID_SOCKET, tx = INVALID_SOCKET, listener = INVALID_SOCKET;
    sockaddr_in rxAddress{}, txAddress{};
    explicit Pair(bool udp) {
        try {
            const int type = udp ? SOCK_DGRAM : SOCK_STREAM;
            tx = socket(AF_INET, type, 0); Require(tx != INVALID_SOCKET, "tx socket");
            if (udp) {
                rx = socket(AF_INET, type, 0); Require(rx != INVALID_SOCKET, "rx socket");
                Bind(tx, txAddress); Bind(rx, rxAddress);
                Require(connect(tx, reinterpret_cast<sockaddr*>(&rxAddress), sizeof(rxAddress)) == 0, "UDP tx connect");
                Require(connect(rx, reinterpret_cast<sockaddr*>(&txAddress), sizeof(txAddress)) == 0, "UDP rx connect");
            } else {
                listener = socket(AF_INET, type, 0); Require(listener != INVALID_SOCKET, "listener");
                Bind(listener, rxAddress); Require(listen(listener, 1) == 0, "listen");
                Require(connect(tx, reinterpret_cast<sockaddr*>(&rxAddress), sizeof(rxAddress)) == 0, "TCP connect");
                rx = accept(listener, nullptr, nullptr); Require(rx != INVALID_SOCKET, "accept");
                int size = sizeof(txAddress);
                Require(getsockname(tx, reinterpret_cast<sockaddr*>(&txAddress), &size) == 0, "TCP tx name");
            }
            u_long nonblocking = 1; Require(ioctlsocket(rx, FIONBIO, &nonblocking) == 0, "nonblocking receiver");
        } catch (...) { Close(); throw; }
    }
    static void Bind(SOCKET socket, sockaddr_in& address) {
        address = {}; address.sin_family = AF_INET; address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        Require(bind(socket, reinterpret_cast<sockaddr*>(&address), sizeof(address)) == 0, "loopback bind");
        int size = sizeof(address);
        Require(getsockname(socket, reinterpret_cast<sockaddr*>(&address), &size) == 0, "bound port");
    }
    void Send(int length) {
        std::array<char, 64> bytes{};
        for (int n = 0; n < 64; ++n) bytes[n] = static_cast<char>(0x30 + n % 40);
        Require(send(tx, bytes.data(), length, 0) == length, "self fixture send");
        fd_set readable; FD_ZERO(&readable); FD_SET(rx, &readable);
        timeval timeout{2, 0};
        Require(select(0, &readable, nullptr, nullptr, &timeout) == 1, "bounded loopback readiness");
    }
    void Close() {
        if (rx != INVALID_SOCKET) { closesocket(rx); rx = INVALID_SOCKET; }
        if (tx != INVALID_SOCKET) { closesocket(tx); tx = INVALID_SOCKET; }
        if (listener != INVALID_SOCKET) { closesocket(listener); listener = INVALID_SOCKET; }
    }
    ~Pair() { Close(); }
    Pair(const Pair&) = delete;
};
struct Received {
    int result = 0, error = 0, sourceLength = 0;
    bool errorPreserved = true, sourceValid = true;
    std::array<char, 128> bytes{};
};
static Received Receive(SystemAPI& system, Api api, Pair& pair, bool udp, Core* core, int length, int flags) {
    Received got{}; got.bytes.fill(static_cast<char>(0xa5));
    sockaddr_in source{}; int sourceLength = sizeof(source);
    WSASetLastError(19993);
    Token token{};
    if (core) token = core->Begin(api, static_cast<uint64_t>(pair.rx), length, flags, 100);
    switch (api) {
    case Api::RecvFrom: got.result = recvfrom(pair.rx, got.bytes.data(), length, flags, reinterpret_cast<sockaddr*>(&source), &sourceLength); break;
    case Api::Recv: got.result = recv(pair.rx, got.bytes.data(), length, flags); break;
    case Api::MfcRecvFrom: got.result = system.legacyFrom(pair.rx, got.bytes.data(), length, flags, reinterpret_cast<sockaddr*>(&source), &sourceLength); break;
    case Api::MfcRecv: got.result = system.legacyRecv(pair.rx, got.bytes.data(), length, flags); break;
    }
    got.error = WSAGetLastError(); got.sourceLength = sourceLength;
    if (core) {
        core->RawResult(token, got.result, got.error);
        core->End(token, got.result, got.error, false, 101);
        got.errorPreserved = WSAGetLastError() == got.error;
    }
    if (udp && got.result >= 0 && (api == Api::RecvFrom || api == Api::MfcRecvFrom))
        got.sourceValid = sourceLength == sizeof(source) && source.sin_family == AF_INET &&
            source.sin_addr.s_addr == htonl(INADDR_LOOPBACK) && source.sin_port == pair.txAddress.sin_port;
    return got;
}
static bool Same(const Received& a, const Received& b) {
    return a.result == b.result && a.error == b.error && a.sourceLength == b.sourceLength &&
           a.bytes == b.bytes && a.errorPreserved && b.errorPreserved && a.sourceValid && b.sourceValid;
}
struct Scenario { Received first, remaining; Snapshot snapshot{}; };
static Scenario RunScenario(SystemAPI& system, Api api, bool udp, int mode, unsigned scenario) {
    Pair pair(udp); Core core;
    if (mode == 2) Require(core.SetEnabled(true, 0), "scenario enable");
    Core* observer = mode ? &core : nullptr;
    // 0 normal, 1 short buffer, 2 PEEK, 3 empty nonblocking, 4 zero-byte UDP / TCP shutdown.
    if (scenario < 3) pair.Send(64);
    if (scenario == 4) {
        if (udp) pair.Send(0); else Require(shutdown(pair.tx, SD_SEND) == 0, "TCP orderly shutdown");
        if (!udp) {
            fd_set read; FD_ZERO(&read); FD_SET(pair.rx, &read); timeval timeout{2, 0};
            Require(select(0, &read, nullptr, nullptr, &timeout) == 1, "TCP FIN readiness");
        }
    }
    Scenario result{};
    result.first = Receive(system, api, pair, udp, observer, scenario == 1 || scenario == 2 ? 8 : 64, scenario == 2 ? MSG_PEEK : 0);
    result.remaining = Receive(system, api, pair, udp, observer, 128, 0);
    result.snapshot = Take(core, 102);
    return result;
}
static void SocketTests() {
    SystemAPI system;
    const char* names[] = {"WS2 recvfrom", "WS2 recv", "WSOCK32 recvfrom", "WSOCK32 recv"};
    const char* scenarios[] = {"full buffer", "short buffer", "PEEK", "WOULDBLOCK", "zero datagram / FIN"};
    for (unsigned kind = 0; kind < 2; ++kind) for (unsigned api = 0; api < 4; ++api) for (unsigned scenario = 0; scenario < 5; ++scenario) {
        const bool udp = kind == 0;
        const std::string label = std::string(udp ? "UDP " : "TCP ") + names[api] + " " + scenarios[scenario];
        try {
            const auto baseline = RunScenario(system, static_cast<Api>(api), udp, 0, scenario);
            const auto disabled = RunScenario(system, static_cast<Api>(api), udp, 1, scenario);
            const auto enabled = RunScenario(system, static_cast<Api>(api), udp, 2, scenario);
            bool shape = false;
            switch (scenario) {
            case 0: shape = baseline.first.result == 64 && baseline.remaining.result == SOCKET_ERROR && baseline.remaining.error == WSAEWOULDBLOCK; break;
            case 1: shape = udp ? baseline.first.result == SOCKET_ERROR && baseline.first.error == WSAEMSGSIZE && baseline.remaining.error == WSAEWOULDBLOCK : baseline.first.result == 8 && baseline.remaining.result == 56; break;
            case 2: shape = (udp ? baseline.first.result == SOCKET_ERROR && baseline.first.error == WSAEMSGSIZE : baseline.first.result == 8) && baseline.remaining.result == 64; break;
            case 3: shape = baseline.first.result == SOCKET_ERROR && baseline.first.error == WSAEWOULDBLOCK && baseline.remaining.error == WSAEWOULDBLOCK; break;
            case 4: shape = baseline.first.result == 0 && (udp ? baseline.remaining.result == SOCKET_ERROR && baseline.remaining.error == WSAEWOULDBLOCK : baseline.remaining.result == 0); break;
            }
            bool observed = Active(enabled.snapshot) == 1 && Active(disabled.snapshot) == 0;
            for (const auto& row : enabled.snapshot.sockets) if (row.active)
                observed &= row.api[api].entered == 2 && row.api[api].succeeded + row.api[api].failed == 2 &&
                    row.rawSucceeded + row.rawFailed == 2 && !row.type2Returned;
            Check(shape && observed && Same(baseline.first, disabled.first) && Same(baseline.first, enabled.first) &&
                  Same(baseline.remaining, disabled.remaining) && Same(baseline.remaining, enabled.remaining),
                  label + " preserves native result/error/payload/remaining data with observation off/on");
            if (!shape) std::printf("SHAPE first=%d error=%d rest=%d error=%d\n", baseline.first.result, baseline.first.error, baseline.remaining.result, baseline.remaining.error);
        } catch (const std::exception& error) { Check(false, label + " fixture: " + error.what()); }
    }
    {
        Pair udp(true), tcp(false); Core core; Require(core.SetEnabled(true, 0), "enable");
        auto a = core.Begin(Api::RecvFrom, static_cast<uint64_t>(udp.rx), 64, 0, 1);
        auto b = core.Begin(Api::Recv, static_cast<uint64_t>(tcp.rx), 64, 0, 2);
        bool queried = true;
        for (auto token : {a, b}) {
            Require(core.MetadataDue(token, 100), "OS metadata due");
            Metadata metadata{}; sockaddr_in local{}, peer{}; int size = sizeof(local);
            if (getsockname(static_cast<SOCKET>(token.socket), reinterpret_cast<sockaddr*>(&local), &size) == 0) {
                metadata.localPort = ntohs(local.sin_port); metadata.knownMask |= KnownLocalPort;
            }
            size = sizeof(peer);
            if (getpeername(static_cast<SOCKET>(token.socket), reinterpret_cast<sockaddr*>(&peer), &size) == 0) {
                metadata.peerPort = ntohs(peer.sin_port); metadata.knownMask |= KnownPeerPort;
            }
            size = sizeof(metadata.socketType);
            if (getsockopt(static_cast<SOCKET>(token.socket), SOL_SOCKET, SO_TYPE, reinterpret_cast<char*>(&metadata.socketType), &size) == 0)
                metadata.knownMask |= KnownType;
            queried &= metadata.knownMask == 7;
            core.SetMetadata(token, metadata, 102);
            core.End(token, -1, WSAEWOULDBLOCK, false, 103);
        }
        auto snapshot = Take(core, 105);
        Check(queried && Active(snapshot) == 2 && Row(snapshot, a.socket).metadata.socketType == SOCK_DGRAM &&
              Row(snapshot, b.socket).metadata.socketType == SOCK_STREAM && Row(snapshot, a.socket).metadataAgeMs == 3 &&
              Row(snapshot, a.socket).metadata.localPort == ntohs(udp.rxAddress.sin_port),
              "ordinary own UDP/TCP OS metadata is supplied outside the pure core");
        auto close = core.FindForClose(a.socket);
        int result = closesocket(udp.rx); int error = WSAGetLastError();
        core.Closed(close, result == 0, 106);
        Check(result == 0 && WSAGetLastError() == error && !Row(Take(core), a.socket).active,
              "actual successful closesocket retires observation and preserves last error");
        udp.rx = INVALID_SOCKET;
        // Observe a real closed numeric handle without inventing knowledge of its close.
        auto closedNumeric = core.Begin(Api::RecvFrom, a.socket, 64, 0, 107);
        close = core.FindForClose(a.socket);
        result = closesocket(static_cast<SOCKET>(a.socket)); error = WSAGetLastError();
        core.Closed(close, result == 0, 108);
        Check(result == SOCKET_ERROR && error == WSAENOTSOCK && WSAGetLastError() == error &&
              Row(Take(core), a.socket).active && Row(Take(core), a.socket).failedClose == 1 && bool(closedNumeric),
              "actual failed closesocket is recorded, never treated as confirmed retirement");
    }
}
int main() {
    WSADATA data{};
    if (WSAStartup(MAKEWORD(2, 2), &data) != 0) {
        std::puts("FAIL WSAStartup"); std::puts("RESULT: pass=0 fail=1 skip=0"); return 1;
    }
    std::printf("ARCH pointer_bits=%u snapshot_bytes=%u core_bytes=%u\n",
                unsigned(sizeof(void*) * 8), unsigned(sizeof(Snapshot)), unsigned(sizeof(Core)));
    try { CoreTests(); SocketTests(); }
    catch (const std::exception& error) { Check(false, std::string("fixture exception: ") + error.what()); }
    WSACleanup();
    std::printf("RESULT: pass=%u fail=%u skip=0\n", passed, failed);
    return failed ? 1 : 0;
}
