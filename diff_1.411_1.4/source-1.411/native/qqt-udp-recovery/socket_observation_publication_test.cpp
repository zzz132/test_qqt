// Only the ordinary observer facade, its pure core, and self-process QOS1 map.
// No Hooks::Install, Stage, provider, game modules, or actual player sockets.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_SOCKET_OBSERVATION_TEST
#define QQT_SNAPSHOT_CHANNEL_TEST
#define QQT_RECEIVE_OBSERVER_TEST
#include <winsock2.h>
#include <ws2tcpip.h>
#include "socket_observation.h"
#include <atomic>
#include <cstdio>
#include <cstring>
#include <stdexcept>
#include <string>
#include <thread>

namespace QqtSocketObservation {
struct TestAccess {
    static bool Lock(Core& value) { return !value.lock_.test_and_set(std::memory_order_acquire); }
    static void Unlock(Core& value) { value.lock_.clear(std::memory_order_release); }
};
}
namespace facts = QqtSocketObservation;
namespace channel = qqt_snapshot_channel;
static unsigned passed = 0, businessFailed = 0, fixtureFailed = 0;
static void Require(bool ok, const char* text) { if (!ok) throw std::runtime_error(text); }
static void Assert(bool ok, const char* id) {
    std::printf("%s %s\n", ok ? "PASS" : "BUSINESS_FAIL", id);
    if (ok) ++passed; else ++businessFailed;
}
struct Event {
    HANDLE handle = CreateEventW(nullptr, TRUE, FALSE, nullptr);
    Event() { Require(handle != nullptr, "own unnamed event creation"); }
    ~Event() { if (handle) CloseHandle(handle); }
    Event(const Event&) = delete;
    void Set() { Require(SetEvent(handle) != FALSE, "set own event"); }
    bool Wait(DWORD ms) const { return WaitForSingleObject(handle, ms) == WAIT_OBJECT_0; }
};
struct Barrier {
    Event entered, release;
    std::atomic<bool> first{true}, timedOut{false};
    uint64_t enteredTick = 0;
    static void Pause(void* value) {
        auto& barrier = *static_cast<Barrier*>(value);
        if (!barrier.first.exchange(false, std::memory_order_acq_rel)) return;
        barrier.enteredTick = GetTickCount64();
        SetEvent(barrier.entered.handle);
        if (WaitForSingleObject(barrier.release.handle, 5000) != WAIT_OBJECT_0)
            barrier.timedOut.store(true, std::memory_order_release);
    }
};
struct PausedPublication {
    facts::Observer& observer;
    Barrier barrier;
    std::thread thread;
    explicit PausedPublication(facts::Observer& owner, bool lifetime) : observer(owner) {
        if (lifetime) {
            observer.publisher.afterLifetimeAcquireForTest = &Barrier::Pause;
            observer.publisher.afterLifetimeContextForTest = &barrier;
        } else {
            observer.afterSnapshotForTest = &Barrier::Pause;
            observer.afterSnapshotContextForTest = &barrier;
        }
        observer.nextPublication.store(0, std::memory_order_relaxed);
        thread = std::thread([&] { observer.MaybePublish(); });
        if (!barrier.entered.Wait(3000)) {
            barrier.release.Set(); thread.join(); ClearCallbacks();
            throw std::runtime_error("publication did not reach selected test seam");
        }
    }
    void ClearCallbacks() {
        observer.afterSnapshotForTest = nullptr; observer.afterSnapshotContextForTest = nullptr;
        observer.publisher.afterLifetimeAcquireForTest = nullptr;
        observer.publisher.afterLifetimeContextForTest = nullptr;
    }
    void Resume() {
        if (thread.joinable()) { barrier.release.Set(); thread.join(); ClearCallbacks(); }
    }
    ~PausedPublication() { Resume(); }
};
struct Read {
    channel::Result result;
    channel::Snapshot wire;
    channel::ReadState state;
    facts::Snapshot facts{};
};
struct Fixture {
    facts::Observer observer;
    channel::Reader reader;
    Fixture() {
        Require(observer.Open(), "Observer Open with process-owned names");
        wchar_t image[32768]{}; DWORD count = 32768;
        Require(QueryFullProcessImageNameW(GetCurrentProcess(), 0, image, &count) != FALSE, "self image identity");
        auto opened = reader.Open(observer.publisher.identity(), facts::kSchema, image);
        if (!opened.ok()) std::printf("OPEN code=%s error=%lu\n", channel::Name(opened.code), static_cast<unsigned long>(opened.error));
        Require(opened.ok(), "self-process read-only reader Open");
        auto first = ReadNow(); Require(first.result.ok(), "initial published snapshot");
        Require(first.facts.bytes == sizeof(facts::Snapshot), "initial facts ABI");
    }
    ~Fixture() { reader.Close(); observer.publisher.Close(); }
    Read ReadNow() {
        Read read{};
        read.result = reader.Read(read.wire, read.state, 0, 15000);
        if (read.state.snapshotValid) {
            Require(read.wire.schema == facts::kSchema && read.wire.size == sizeof(read.facts), "QOS1 snapshot schema/size");
            std::memcpy(&read.facts, read.wire.bytes.data(), sizeof(read.facts));
            Require(read.facts.schema == facts::kSchema && read.facts.bytes == sizeof(read.facts), "payload schema/size");
        }
        return read;
    }
    void Add() {
        auto token = observer.core.Begin(facts::Api::RecvFrom, 701, 24, 0, GetTickCount64());
        Require(bool(token), "uncontended own facts Begin");
        observer.core.RawResult(token, 24, 0);
        observer.core.End(token, 24, 0, true, GetTickCount64());
    }
    void Publish() { observer.nextPublication.store(0, std::memory_order_relaxed); observer.MaybePublish(); }
};
static uint32_t Entries(const Read& read) {
    uint32_t entries = 0;
    for (const auto& row : read.facts.sockets) if (row.active) entries += row.api[0].entered;
    return entries;
}
static void Describe(const char* stage, const Read& read) {
    std::printf("READ %s code=%s valid=%u alive=%u stopped=%u sequence=%llu scope=%u entries=%u sample=%llu published=%llu\n",
        stage, channel::Name(read.result.code), unsigned(read.state.snapshotValid), unsigned(read.state.processAlive),
        unsigned(read.state.producerClosed), static_cast<unsigned long long>(read.wire.sequence), read.facts.scope,
        Entries(read), static_cast<unsigned long long>(read.wire.sourceSampleTick), static_cast<unsigned long long>(read.wire.publishedTick));
}
static void OrderCase() {
    Fixture fixture;
    const auto initial = fixture.ReadNow();
    fixture.Add();
    PausedPublication a(fixture.observer, false);
    fixture.Add(); fixture.Publish();
    const auto whileA = fixture.ReadNow(); Describe("while-A-sampled", whileA);
    Assert(whileA.result.ok() && whileA.wire.sequence == initial.wire.sequence && Entries(whileA) == 0,
           "order_B_cannot_overtake_paused_A");
    a.Resume();
    const auto afterA = fixture.ReadNow(); Describe("after-A-resumed", afterA);
    Assert(afterA.result.ok() && afterA.wire.sequence == initial.wire.sequence + 1 && Entries(afterA) == 1,
           "order_single_serial_publication_after_A");
    Assert(Entries(afterA) >= Entries(whileA), "order_reader_never_observes_new_then_old_table");
    fixture.Publish(); const auto latest = fixture.ReadNow(); Describe("next-fresh-publication", latest);
    Assert(latest.result.ok() && Entries(latest) == 2 && latest.wire.sequence > afterA.wire.sequence,
           "order_fresh_B_table_publishes_after_A_releases_gate");
    Require(!a.barrier.timedOut.load(), "order callback timed out instead of explicit release");
}
static void TimestampCase() {
    Fixture fixture; fixture.Add();
    const auto before = GetTickCount64();
    PausedPublication a(fixture.observer, false);
    const auto paused = a.barrier.enteredTick;
    Sleep(80); // Deterministic own-fixture delay, no game or network work.
    const auto resumed = GetTickCount64();
    Require(resumed > paused, "test delay did not advance monotonic clock");
    a.Resume();
    const auto final = fixture.ReadNow(); Describe("delayed-publication", final);
    std::printf("TIMES before=%llu paused=%llu resumed=%llu\n", static_cast<unsigned long long>(before),
                static_cast<unsigned long long>(paused), static_cast<unsigned long long>(resumed));
    Assert(final.result.ok() && final.wire.sourceSampleTick >= before && final.wire.sourceSampleTick <= paused,
           "time_source_sample_stays_before_pause");
    Assert(final.facts.sampledAt == final.wire.sourceSampleTick && final.wire.publishedTick >= resumed &&
           final.wire.sourceSampleTick < final.wire.publishedTick,
           "time_delayed_publication_does_not_refresh_old_sample");
    Assert(Entries(final) == 1, "time_same_acquired_table_reaches_reader");
    Require(!a.barrier.timedOut.load(), "timestamp callback timed out");
}
struct HeldCore {
    facts::Core* core = nullptr;
    explicit HeldCore(facts::Core& value, bool hold) {
        if (hold) { Require(facts::TestAccess::Lock(value), "test acquire pure-core guard"); core = &value; }
    }
    void Release() { if (core) { facts::TestAccess::Unlock(*core); core = nullptr; } }
    ~HeldCore() { Release(); }
};
struct ResetThread {
    PausedPublication& publication;
    Event done;
    std::thread thread;
    ResetThread(facts::Observer& observer, PausedPublication& value) : publication(value),
        thread([this, &observer] { observer.ResetScope(); SetEvent(done.handle); }) {}
    void Join() { publication.Resume(); if (thread.joinable()) thread.join(); }
    ~ResetThread() { Join(); }
};
static void ResetCase(bool lifetime, bool failCoreReset) {
    Fixture fixture; fixture.Add(); fixture.Publish();
    const auto before = fixture.ReadNow();
    PausedPublication a(fixture.observer, lifetime);
    HeldCore held(fixture.observer.core, failCoreReset);
    ResetThread reset(fixture.observer, a);
    const bool resetReturnedBeforeRelease = reset.done.Wait(250);
    const auto whileA = fixture.ReadNow(); Describe("reset-while-A-paused", whileA);
    Assert(resetReturnedBeforeRelease, "reset_returns_without_waiting_for_paused_publisher");
    Assert(whileA.result.code == channel::Code::Stopped && whileA.state.processAlive && whileA.state.producerClosed,
           "reset_reader_is_immediately_Stopped_while_A_is_paused");
    // The retire path leaves the table untouched but stopped; the diagnostic
    // caller can still produce pure facts without resurrecting publication.
    held.Release();
    if (resetReturnedBeforeRelease) {
        fixture.Add(); fixture.Publish();
        const auto afterB = fixture.ReadNow(); Describe("reset-B-attempt", afterB);
        Assert(afterB.result.code == channel::Code::Stopped,
               "reset_B_cannot_publish_after_retirement_or_cross_scope");
    } else {
        // Same business assertion, without issuing a new shared lock while the
        // legacy reset waits exclusively. Cleanup must never hang the fixture.
        Assert(false, "reset_B_cannot_publish_after_retirement_or_cross_scope");
    }
    reset.Join();
    const auto afterA = fixture.ReadNow(); Describe("reset-after-A-returned", afterA);
    Assert(afterA.result.code == channel::Code::Stopped && fixture.observer.retired.load(),
           "reset_old_A_cannot_republish_after_stop");
    facts::Snapshot probe{};
    auto released = fixture.observer.publisher.Publish(&probe, sizeof(probe), GetTickCount64());
    Assert(released.code == channel::Code::Disabled,
           "reset_gate_owner_releases_publisher_resources_after_return");
    std::printf("RESET seam=%s core_lock_forced=%u original_scope=%u returned_before_release=%u\n",
        lifetime ? "shared-lifetime-held" : "after-snapshot", unsigned(failCoreReset), before.facts.scope,
        unsigned(resetReturnedBeforeRelease));
    Require(!a.barrier.timedOut.load(), "reset callback timed out instead of explicit release");
}
static void StableResetControl() {
    Fixture fixture; fixture.Add(); fixture.Publish();
    const auto before = fixture.ReadNow();
    SetLastError(19931); WSASetLastError(19932);
    const auto saved = facts::SocketErrors::Capture();
    fixture.observer.ResetScope();
    const auto afterErrors = facts::SocketErrors::Capture();
    const auto after = fixture.ReadNow(); Describe("uncontended-reset", after);
    Assert(after.result.ok() && !fixture.observer.retired.load() && after.facts.scope == before.facts.scope + 1 &&
           Entries(after) == 0 && after.wire.sequence > before.wire.sequence,
           "control_uncontended_reset_publishes_new_empty_scope");
    Assert(saved.winsock == afterErrors.winsock && saved.win32 == afterErrors.win32,
           "control_uncontended_reset_preserves_API_error_state");
    fixture.Add(); fixture.Publish();
    const auto next = fixture.ReadNow();
    Assert(next.result.ok() && Entries(next) == 1 && next.facts.scope == after.facts.scope,
           "control_new_scope_accepts_new_ordinary_facts");
}
int main(int argc, char** argv) {
    WSADATA data{};
    if (WSAStartup(MAKEWORD(2, 2), &data)) { std::puts("FIXTURE_FAIL WSAStartup"); return 2; }
    std::printf("ARCH pointer_bits=%u facts_bytes=%u\n", unsigned(sizeof(void*) * 8), unsigned(sizeof(facts::Snapshot)));
    try {
        Require(argc == 2, "one isolated case argument required");
        std::string which(argv[1]);
        if (which == "order") OrderCase();
        else if (which == "timestamp") TimestampCase();
        else if (which == "reset-snapshot") ResetCase(false, false);
        else if (which == "reset-lifetime") ResetCase(true, false);
        else if (which == "reset-lifetime-core-busy") ResetCase(true, true);
        else if (which == "control") StableResetControl();
        else throw std::runtime_error("unknown isolated case");
    } catch (const std::exception& error) { ++fixtureFailed; std::printf("FIXTURE_FAIL %s\n", error.what()); }
    WSACleanup();
    std::printf("RESULT: pass=%u business_fail=%u fixture_fail=%u skip=0\n", passed, businessFailed, fixtureFailed);
    return fixtureFailed ? 2 : businessFailed ? 1 : 0;
}
