// Ordinary diagnostic integration only. Reuse the existing strictly bounded
// own-image/own-reader child helper. Its original entry point is not invoked.
// No Install, game, native Stage/provider, VM, remote server or player DB.
#define wmain UnusedImageIdentityFixtureEntry
#include "process_image_identity_test.cpp"
#undef wmain
#define QQT_TABLE_CAPACITY_TEST
#include "hooks.h"
#include <atomic>
#include <thread>

namespace QqtUDPRecovery {
struct TableCapacityTestAccess {
    static SRWLOCK* Lock(Adapter& adapter) { return &adapter.lock_; }
};
}
static unsigned createdSockets = 0, closedSockets = 0;
struct CapacitySockets {
    std::array<SOCKET, 257> values{};
    size_t count = 0;
    CapacitySockets() { values.fill(INVALID_SOCKET); }
    SOCKET Add() {
        Require(count < values.size(), "fixture socket budget exceeded");
        const SOCKET value = QqtUDPRecovery::Hooks::CreateUsing(AF_INET, SOCK_DGRAM, IPPROTO_UDP, &::socket);
        Require(value != INVALID_SOCKET, "create own ordinary UDP socket failed");
        values[count++] = value; ++createdSockets;
        return value;
    }
    void Close(size_t index) {
        Require(index < count && values[index] != INVALID_SOCKET, "invalid fixture close index");
        Require(QqtUDPRecovery::Hooks::CloseUsing(values[index], &::closesocket) == 0, "close own ordinary UDP socket failed");
        values[index] = INVALID_SOCKET; ++closedSockets;
    }
    ~CapacitySockets() {
        for (SOCKET& value : values) if (value != INVALID_SOCKET) {
            if (QqtUDPRecovery::Hooks::CloseUsing(value, &::closesocket) == 0) ++closedSockets;
            else ++cleanupFailures;
            value = INVALID_SOCKET;
        }
    }
};
static QqtSocketObservation::CapacitySource ActualSource() {
    return {&QqtUDPRecovery::Hooks::Instance(), &QqtUDPRecovery::Hooks::TryRecoveryCapacity,
            &QqtUDPRecovery::Hooks::TryGenerationCapacity};
}
static void InitializeQUR() {
    QqtAdventureSecurity::SessionMaterial material{};
    material.magic = 0x31415351; material.uin = 1000001; material.identity[0] = 1;
    for (unsigned n = 0; n < 32; ++n) material.key[n] = static_cast<unsigned char>(n + 3);
    Require(QqtUDPRecovery::Hooks::Instance().adapter.SetSession(material), "synthetic ordinary QUR session failed");
}
static bool ObserveQUR(SOCKET socket, bool* veto = nullptr) {
    std::array<unsigned char, 24> presence{};
    presence[1] = 24; presence[8] = 1; presence[14] = 1; presence[17] = 6;
    QqtUDPRecovery::Put(presence.data() + 9, 1000001, 4);
    sockaddr_in destination{}; destination.sin_family = AF_INET;
    destination.sin_addr.s_addr = htonl(INADDR_LOOPBACK); destination.sin_port = htons(9199);
    QqtUDPRecovery::Packet output{};
    // Observe only. The generated control is never sent to this destination.
    return QqtUDPRecovery::Hooks::Instance().adapter.Probe(socket, presence.data(), int(presence.size()),
        reinterpret_cast<const sockaddr*>(&destination), sizeof(destination), GetTickCount64(), output, 0, veto);
}
static facts::Snapshot EmptyReceive() {
    facts::Core core;
    Require(core.SetEnabled(true, GetTickCount64()), "synthetic receive core enable failed");
    facts::Snapshot sample{};
    Require(core.Snapshot(sample, GetTickCount64()), "synthetic receive core snapshot failed");
    return sample;
}
static ChildResult Capture(const char* name, const std::wstring& reader, const std::wstring& directory,
                           channel::Identity self, const std::wstring& image) {
    std::cout << "CAPACITY_CASE " << name << '\n' << std::flush;
    return InvokeReader(reader, directory, self, image);
}
static void Republish(QqtSocketObservation::Observer& observer) {
    // Exercise the existing real one-second activity gate, not a test reset.
    Sleep(1010);
    observer.MaybePublish();
}
static void Legacy(const std::wstring& reader, const std::wstring& directory,
                   channel::Identity self, const std::wstring& image) {
    channel::Publisher publisher;
    const auto sample = EmptyReceive();
    Require(publisher.Open(true, facts::kSchema).ok(), "legacy publisher open failed");
    Require(publisher.Publish(&sample, sizeof(sample), sample.sampledAt).ok(), "legacy publication failed");
    const auto result = Capture("legacy", reader, directory, self, image);
    Check(result.exit == 0 && result.text.find("\"payloadValidation\":\"ValidRSV1\"") != std::string::npos &&
          result.text.find("\"capacityTables\":[]") != std::string::npos,
          "actual new reader strictly falls back to old RSV1 with capacity unavailable");
}
static void Counts(const std::wstring& reader, const std::wstring& directory,
                   channel::Identity self, const std::wstring& image) {
    CapacitySockets sockets;
    InitializeQUR();
    for (unsigned n = 0; n < 12; ++n) Require(ObserveQUR(sockets.Add()), "first 12 ordinary QUR observations failed");
    QqtSocketObservation::Observer observer;
    Require(observer.Open(ActualSource()), "extended observer open failed");
    auto result = Capture("twelve", reader, directory, self, image);
    Check(result.exit == 0 && result.text.find("\"payloadValidation\":\"ValidRSV2\"") != std::string::npos,
          "actual hooks getters and observer publish RSV2 to a separate reader");
    for (unsigned n = 12; n < 257; ++n) {
        const SOCKET socket = sockets.Add();
        if (n < 64) Require(ObserveQUR(socket), "ordinary QUR fill before capacity failed");
    }
    bool veto = false;
    Check(!ObserveQUR(sockets.values[64], &veto) && veto, "full QUR preserves rejection and companion-role veto");
    const auto spare = QqtUDPRecovery::Hooks::Instance().generations.Enter(sockets.values[256]);
    Check(!spare.generation, "full generation registry refuses distinct live spare");
    Republish(observer);
    result = Capture("full", reader, directory, self, image);
    Check(result.exit == 0, "reader accepts actual independent full-table samples");
    sockets.Close(0);
    Republish(observer);
    result = Capture("released", reader, directory, self, image);
    Check(result.exit == 0, "reader observes actual ordinary close through production close cleanup");
}
struct CapacityHeldLock {
    Handle ready, release;
    std::thread worker;
    std::atomic<bool> timedOut{false};
    explicit CapacityHeldLock(SRWLOCK* lock) {
        ready.Reset(CreateEventW(nullptr, TRUE, FALSE, nullptr));
        release.Reset(CreateEventW(nullptr, TRUE, FALSE, nullptr));
        Require(ready.value && release.value, "own lock events failed");
        worker = std::thread([this, lock] {
            AcquireSRWLockExclusive(lock);
            SetEvent(ready.value);
            if (WaitForSingleObject(release.value, 5000) != WAIT_OBJECT_0) timedOut.store(true);
            ReleaseSRWLockExclusive(lock);
        });
        if (WaitForSingleObject(ready.value, 2000) != WAIT_OBJECT_0) {
            Finish(); throw std::runtime_error("own lock holder not ready");
        }
    }
    void Finish() { SetEvent(release.value); if (worker.joinable()) worker.join(); }
    ~CapacityHeldLock() { Finish(); }
};
static void Busy(const std::wstring& reader, const std::wstring& directory,
                 channel::Identity self, const std::wstring& image) {
    QqtSocketObservation::Observer observer;
    const auto begin = GetTickCount64();
    {
        CapacityHeldLock held(QqtUDPRecovery::TableCapacityTestAccess::Lock(QqtUDPRecovery::Hooks::Instance().adapter));
        Require(observer.Open(ActualSource()), "observer with one busy table failed");
        Check(GetTickCount64() - begin < 1000 && !held.timedOut.load(), "publication does not wait on busy production table");
    }
    auto result = Capture("busy", reader, directory, self, image);
    Check(result.exit == 0 && result.text.find("\"known\":false") != std::string::npos,
          "busy table remains Unknown after lock releases until another source sample");
}
static bool PoisonFailure(void*, uint64_t, QqtTableCapacity::Snapshot& out) noexcept {
    std::memset(&out, 0xA5, sizeof(out));
    return false;
}
static void FailedSource(const std::wstring& reader, const std::wstring& directory,
                         channel::Identity self, const std::wstring& image) {
    QqtSocketObservation::Observer observer;
    auto source = ActualSource(); source.recoveryHistory = &PoisonFailure;
    Require(observer.Open(source), "observer with failed source failed");
    const auto result = Capture("failed-source", reader, directory, self, image);
    Check(result.exit == 0 && result.text.find("\"known\":false") != std::string::npos,
          "failed callback stale bytes are erased before publication");
}
static void TailExample(const std::wstring& reader, const std::wstring& directory,
                        channel::Identity self, const std::wstring& image, const char* name,
                        QqtTableCapacity::Snapshot table, const char* validation, bool valid) {
    channel::Publisher publisher;
    auto sample = facts::ExtendCapacitySnapshot(EmptyReceive());
    table.sampledAt = sample.receive.sampledAt;
    sample.recoveryHistory = table;
    Require(publisher.Open(true, facts::kCapacitySchema).ok(), "tail-control own publisher open failed");
    Require(publisher.Publish(&sample, sizeof(sample), sample.receive.sampledAt).ok(), "tail-control own publication failed");
    const auto result = Capture(name, reader, directory, self, image);
    const auto expected = std::string("\"payloadValidation\":\"") + validation + "\"";
    Check(result.exit == (valid ? 0 : 4) && result.text.find(expected) != std::string::npos &&
          (result.text.find("\"countersPresented\":true") != std::string::npos) == valid,
          name);
}
static void TailControls(const std::wstring& reader, const std::wstring& directory,
                         channel::Identity self, const std::wstring& image) {
    using namespace QqtTableCapacity;
    TailExample(reader, directory, self, image, "invalid-tail", {0, 0, 0, 0, 65, 65, 64, Known},
                "BadTableCapacityBounds", false);
    TailExample(reader, directory, self, image, "missing-first-full", {0, 0, 0, 0, 64, 64, 64, Known},
                "BadTableCapacityFirstFull", false);
    TailExample(reader, directory, self, image, "refusal-without-full", {0, 0, 0, 1, 1, 1, 64, Known},
                "BadTableCapacityFirstFull", false);
    // Tick zero is a valid event time; its explicit flag distinguishes it from
    // never full. Do not reject this valid control while hardening malformed tails.
    TailExample(reader, directory, self, image, "zero-first-full-tick", {0, 0, 0, 1, 64, 64, 64, Known | FirstFullSeen},
                "ValidRSV2", true);
}
int wmain(int argc, wchar_t** argv) {
    unsigned fixtures = 0;
    WSADATA wsa{};
    if (WSAStartup(MAKEWORD(2, 2), &wsa) != 0) return 2;
    try {
        Require(argc == 3 && std::wcscmp(argv[1], L"--reader") == 0, "explicit own reader path required");
        std::array<wchar_t, 32768> path{}; DWORD size = static_cast<DWORD>(path.size());
        Require(QueryFullProcessImageNameW(GetCurrentProcess(), 0, path.data(), &size) != FALSE, "own image query failed");
        const std::wstring image(path.data(), size), directory = Parent(image), reader = FullPath(argv[2]);
        const auto resolved = FinalDirectory(directory);
        RequireOwnPath(image, FixturePrefix, resolved); RequireReader(reader, resolved);
        channel::Identity self{};
        Require(channel::ProcessIdentity(GetCurrentProcess(), GetCurrentProcessId(), self), "own creation query failed");
        Legacy(reader, directory, self, image);
        Counts(reader, directory, self, image);
        Busy(reader, directory, self, image);
        FailedSource(reader, directory, self, image);
        TailControls(reader, directory, self, image);
    } catch (const std::exception& error) {
        ++fixtures; std::cout << "FIXTURE_FAILURE " << error.what() << '\n';
    }
    Check(createdSockets == closedSockets && cleanupFailures == 0, "all self-owned sockets and helper handles closed");
    Check(WSACleanup() == 0, "ordinary fixture Winsock cleanup succeeds");
    std::cout << "CAPACITY_SUMMARY pass=" << passed << " fail=" << failed << " fixture_fail=" << fixtures
              << " skip=0 cleanup_fail=" << cleanupFailures << " sockets_created=" << createdSockets
              << " sockets_closed=" << closedSockets << " real_game_matches=0\n";
    return fixtures || cleanupFailures ? 2 : failed ? 1 : 0;
}
