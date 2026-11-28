// Only own threads and a pure fact core. No sockets, game, providers or modules.
#define QQT_RECEIVE_OBSERVER_TEST
#include "socket_receive_facts.h"
#include <condition_variable>
#include <cstdio>
#include <mutex>
#include <stdexcept>
#include <thread>
#include <chrono>

namespace QqtSocketObservation {
struct TestAccess {
    static bool Lock(Core& value) { return !value.lock_.test_and_set(std::memory_order_acquire); }
    static void Unlock(Core& value) { value.lock_.clear(std::memory_order_release); }
    static uint32_t IncompleteFlag(Core& value) { return value.incomplete_.load(std::memory_order_relaxed); }
};
}
namespace q = QqtSocketObservation;
static unsigned pass = 0, businessFail = 0, fixtureFail = 0;
static void Require(bool condition, const char* description) { if (!condition) throw std::runtime_error(description); }
static void Assert(bool condition, const char* description, unsigned iteration) {
    std::printf("%s iteration=%u %s\n", condition ? "PASS" : "BUSINESS_FAIL", iteration, description);
    if (condition) ++pass; else ++businessFail;
}
struct Pause {
    std::mutex mutex;
    std::condition_variable event;
    bool entered = false, released = false, timedOut = false;
    static void Callback(void* context) {
        auto& pause = *static_cast<Pause*>(context);
        std::unique_lock<std::mutex> lock(pause.mutex);
        pause.entered = true; pause.event.notify_all();
        if (!pause.event.wait_for(lock, std::chrono::seconds(3), [&] { return pause.released; })) pause.timedOut = true;
    }
    bool WaitEntered() {
        std::unique_lock<std::mutex> lock(mutex);
        return event.wait_for(lock, std::chrono::seconds(2), [&] { return entered; });
    }
    void Release() { std::lock_guard<std::mutex> lock(mutex); released = true; event.notify_all(); }
};
struct Worker {
    Pause& pause;
    std::thread thread;
    template<class F> Worker(Pause& value, F&& function) : pause(value), thread(std::forward<F>(function)) {}
    void Join() { pause.Release(); if (thread.joinable()) thread.join(); }
    ~Worker() { Join(); }
};
static q::Snapshot Snapshot(q::Core& core, uint64_t now) {
    q::Snapshot snapshot{}; Require(core.Snapshot(snapshot, now), "uncontended snapshot failed"); return snapshot;
}
static void Race(unsigned iteration) {
    q::Core core; Require(core.SetEnabled(true, 1), "enable");
    const auto initial = Snapshot(core, 2);
    Pause pause;
    core.afterContentionMarkForTest = &Pause::Callback;
    core.afterContentionContextForTest = &pause;
    Require(q::TestAccess::Lock(core), "test hold pure-core lock");
    q::Token rejected{};
    Worker worker(pause, [&] { rejected = core.Begin(q::Api::RecvFrom, 10, 64, 0, 3); });
    const bool paused = pause.WaitEntered();
    q::TestAccess::Unlock(core);
    Require(paused, "did not reach actual Contention mark-before-count seam");
    Require(q::TestAccess::IncompleteFlag(core) == 1, "old contention must mark incomplete before reset");
    Require(core.Reset(4), "uncontended reset while contender paused");
    const auto resetBeforeCounter = Snapshot(core, 5);
    Assert(resetBeforeCounter.scope == initial.scope + 1 && resetBeforeCounter.incomplete == 0 &&
           resetBeforeCounter.droppedContention == 0, "reset_clears_old_mark_before_counter_resumes", iteration);
    worker.Join();
    core.afterContentionMarkForTest = nullptr; core.afterContentionContextForTest = nullptr;
    Require(!pause.timedOut, "callback timeout is not the intended interleaving");
    const auto after = Snapshot(core, 6);
    Assert(!rejected && after.scope == resetBeforeCounter.scope && after.droppedContention == 1,
           "real_contender_finishes_counter_in_new_scope", iteration);
    Assert(q::TestAccess::IncompleteFlag(core) == 0,
           "fixture_confirms_reset_erased_original_atomic_mark", iteration);
    Assert(after.incomplete == 1,
           "snapshot_with_copied_drop_evidence_cannot_claim_complete", iteration);
    Require(core.Reset(7), "stable follow-up reset");
    const auto clean = Snapshot(core, 8);
    Assert(clean.scope == after.scope + 1 && clean.incomplete == 0 && clean.droppedContention == 0 &&
           clean.overflow == 0 && clean.droppedFull == 0 && clean.staleTokens == 0 && clean.invalidInputs == 0,
           "normal_reset_without_pending_writers_remains_complete", iteration);
}
static void SnapshotRace(unsigned iteration) {
    q::Core core; Require(core.SetEnabled(true, 1), "snapshot race enable");
    const auto initial = Snapshot(core, 2);
    Pause pause;
    core.afterSnapshotFlagForTest = &Pause::Callback;
    core.afterSnapshotFlagContextForTest = &pause;
    q::Snapshot result{}; bool snapshotOk = false;
    Worker worker(pause, [&] { snapshotOk = core.Snapshot(result, 3); });
    Require(pause.WaitEntered(), "did not reach Snapshot flag-before-counter seam");
    auto rejected = core.Begin(q::Api::RecvFrom, 10, 64, 0, 4);
    Require(q::TestAccess::IncompleteFlag(core) == 1, "contender must mark actual current scope");
    worker.Join();
    core.afterSnapshotFlagForTest = nullptr; core.afterSnapshotFlagContextForTest = nullptr;
    Require(!pause.timedOut, "snapshot seam timed out");
    Assert(snapshotOk && !rejected && result.scope == initial.scope && result.droppedContention == 1,
           "same_scope_contender_updates_counter_during_snapshot", iteration);
    Assert(result.incomplete == 1,
           "same_scope_snapshot_copied_drop_cannot_claim_complete", iteration);
    const auto next = Snapshot(core, 5);
    Assert(next.incomplete == 1 && next.droppedContention == 1 && next.scope == initial.scope,
           "subsequent_snapshot_keeps_existing_incomplete_mark", iteration);
}
int main() {
    try {
        Assert(sizeof(q::Snapshot) == 4032 && sizeof(q::SocketFacts) == 248 && q::kSchema == 0x31565352,
               "fixed_schema_and_x86_x64_ABI", 0);
        for (unsigned n = 1; n <= 20; ++n) { Race(n); SnapshotRace(n); }
    } catch (const std::exception& error) { ++fixtureFail; std::printf("FIXTURE_FAIL %s\n", error.what()); }
    std::printf("ARCH pointer_bits=%u\n", unsigned(sizeof(void*) * 8));
    std::printf("RESULT: pass=%u business_fail=%u fixture_fail=%u skip=0\n", pass, businessFail, fixtureFail);
    return fixtureFail ? 2 : businessFail ? 1 : 0;
}
