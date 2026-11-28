#define NOMINMAX
#define QQT_RUNTIME_ADMISSION_TEST
#include "runtime_admission_gate.h"
#include <atomic>
#include <cassert>
#include <iostream>

// Test stand-in for the out-of-process helper: no game, controller or module
// is started here. The assertions cover only the admission state machine.
using namespace QqtRuntimeAdmission;

static std::atomic<int> calls{0};
static std::atomic<int> blockedCall{0};
static std::atomic<DWORD> fakeNow{5000};
static HANDLE entered, releaseScan;
static int (*script)(int) = nullptr;
static std::atomic<int> answer{0};

static int FakeProbe() {
    const int call = ++calls;
    if (call == blockedCall.load()) {
        SetEvent(entered);
        assert(WaitForSingleObject(releaseScan, 5000) == WAIT_OBJECT_0);
    }
    return script ? script(call) : answer.load();
}
static DWORD TestNow() { return fakeNow.load(); }

static void ResetProcess() {
    std::lock_guard<std::mutex> lock(gate.mutex);
    assert(!gate.running);
    gate.request=0;gate.result=Idle;gate.completedAt=0;
    gate.startedAt=0;gate.attempts=0;gate.startupApproved=false;
}
static void NewStartup() {
    ResetProcess();
    fakeNow += 1000;
    assert(Status(true) == Pending);
}
static int WaitComplete(DWORD timeout = 10000) {
    const DWORD start = GetTickCount();
    int state = Pending;
    while ((state = Status(false)) == Pending && GetTickCount() - start < timeout) Sleep(1);
    return state;
}

int main() {
    // Retain policy ABI and bounded startup failure/retry budgets.
    assert(policy.cleanCacheMs == 600000);
    assert(policy.roundBudgetMs == 60000);
    assert(policy.attemptCap == 10);
    assert(policy.probeWaitMs == 12000);
    assert(policy.backoffMaxMs <= policy.roundBudgetMs);

    std::wstring command = L"old";
    assert(!ProbeCommand(L"core.exe", 0, 1, command) && command.empty());
    assert(!ProbeCommand(L"core.exe", 1, 0, command) && command.empty());
    FILETIME born{}, exited{}, kernel{}, user{};
    assert(GetProcessTimes(GetCurrentProcess(), &born, &exited, &kernel, &user));
    const uint64_t creation = (static_cast<uint64_t>(born.dwHighDateTime) << 32) | born.dwLowDateTime;
    assert(ProbeCommand(L"E:\\QQ test\\runtime\\bin\\qqt-launcher-core.exe", GetCurrentProcessId(), creation, command));
    assert(command == L"\"E:\\QQ test\\runtime\\bin\\qqt-launcher-core.exe\" -action probe-client-admission -admission-pid " +
        std::to_wstring(GetCurrentProcessId()) + L" -admission-created " + std::to_wstring(creation));
    assert(ProbeCommand(L"core.exe", 4294967295u, 0xffffffffffffffffull, command));
    assert(command.find(L"4294967295") != std::wstring::npos && command.find(L"18446744073709551615") != std::wstring::npos);

    testProbe = FakeProbe;
    testNow = TestNow;
    testPolicy.backoffFirstMs = 10;
    testPolicy.backoffMaxMs = 20;
    entered = CreateEventW(nullptr, TRUE, FALSE, nullptr);
    releaseScan = CreateEventW(nullptr, TRUE, FALSE, nullptr);
    assert(entered && releaseScan);

    // An unchecked process is Pending, never Clear, even without a fresh call.
    script = [](int) { return static_cast<int>(Clear); };
    calls = 0;
    assert(Status(false) == Pending);
    assert(WaitComplete() == Clear && calls == 1);

    script = nullptr;
    for (int code : {Clear, Denied}) {
        answer = code;
        calls = 0;
        NewStartup();
        assert(WaitComplete() == code);
        assert(calls == 1);  // a definite answer is published without retry
    }

    // One temporary helper failure must not end the round: stay Pending and
    // retry until a real answer arrives.
    script = [](int call) { return call <= 2 ? static_cast<int>(Incomplete) : static_cast<int>(Clear); };
    calls = 0;
    NewStartup();
    const DWORD started = GetTickCount();
    for (;;) {
        const int state = Status(false);
        if (state == Clear) {
            assert(calls.load() == 3);  // only a completed helper may report Clear
            break;
        }
        assert(state == Pending);  // no early Incomplete during the retry window
        assert(GetTickCount() - started < 5000);
        Sleep(1);
    }

    // Repeated startup UI requests while a helper is busy join that work.
    // They cannot restart its bounded budget or launch another helper.
    blockedCall = 1;
    calls = 0;
    script = [](int call) { return call == 1 ? static_cast<int>(Clear) : static_cast<int>(Denied); };
    ResetProcess();
    assert(Status(true) == Pending);
    assert(WaitForSingleObject(entered, 5000) == WAIT_OBJECT_0);
    assert(calls.load() == 1);
    assert(Status(true) == Pending);
    assert(calls.load() == 1);  // no second helper while the first is running
    SetEvent(releaseScan);
    assert(WaitComplete() == Clear);
    assert(calls.load() == 1);
    blockedCall = 0;

    // Persistent failure ends at a bounded round budget, not on the first error.
    testPolicy.roundBudgetMs = 4000;
    script = [](int) { fakeNow += 1000; return static_cast<int>(Incomplete); };
    calls = 0;
    NewStartup();
    assert(WaitComplete() == Incomplete);
    assert(calls.load() >= 2 && calls.load() <= 5);
    const int settled = calls.load();
    fakeNow += 100000;
    assert(Status(false) == Incomplete);  // terminal, not silently Clear
    assert(calls.load() == settled);      // and no endless helper churn

    // The attempt cap is the second, independent bound.
    testPolicy.roundBudgetMs = 60000;
    testPolicy.attemptCap = 3;
    script = [](int) { return static_cast<int>(Incomplete); };
    calls = 0;
    NewStartup();
    assert(WaitComplete() == Incomplete && calls.load() == 3);
    testPolicy.attemptCap = 10;

    // Clear lasts for this process across room/game requests, old cache
    // periods, tick zero and rollover. None may launch an in-game scan.
    calls = 0;
    script = [](int) { return static_cast<int>(Clear); };
    NewStartup();
    assert(WaitComplete() == Clear && calls.load() == 1);
    for (unsigned i=0;i<8;++i) {
        fakeNow += 610000;
        assert(Status(false)==Clear && Status(true)==Clear && calls.load()==1);
    }
    ResetProcess();fakeNow=0;calls=0;
    assert(Status(true)==Pending && WaitComplete()==Clear && gate.completedAt==0);
    fakeNow=600000;
    assert(Status(true)==Clear && Status(false)==Clear && calls.load()==1);
    fakeNow=0xFFFFFF00u;
    assert(Status(true)==Clear && calls.load()==1);
    fakeNow=0xFFFFFF00u+610000u;
    assert(Status(false)==Clear && calls.load()==1);
    assert(Elapsed(0x000003E8u, 0xFFFFFF00u, 1000u));          // 1256ms across the wrap
    assert(!Elapsed(0xFFFFFF00u + 500u, 0xFFFFFF00u, 1000u));  // 500ms still waiting
    // A backoff never sleeps past the remaining round budget.
    assert(BackoffWithin(9, 5u) == 5u);
    assert(BackoffWithin(1, 100000u) == testPolicy.backoffFirstMs);

    CloseHandle(entered);
    CloseHandle(releaseScan);
    std::cout << "PASS startup admission, strict denial/retry bounds, no reinspection after Clear; stand-in helper only\n";
}
