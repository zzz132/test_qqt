#pragma once
#include <windows.h>
#include <atomic>
#include <cstdint>
#include <cwchar>
#include <mutex>
#include <string>

// Local admission bridge for this exact game process and its loaded modules.
// It never inspects unrelated applications or alters gameplay code.
namespace QqtRuntimeAdmission {
enum State { Idle = 0, Pending = 1, Clear = 2, Denied = 3, Incomplete = 4 };

// Strict startup qualification uses the bounded helper/retry budget below.
// A genuine Clear is retained for this process lifetime. Later login polls
// and game entries never start another file/module scan. In-game memory
// monitoring is disabled separately by the compatibility facade.
// A failed startup remains failed and may be explicitly retried at login.
struct Policy {
    DWORD cleanCacheMs = 600000;
    DWORD roundBudgetMs = 60000;
    DWORD backoffFirstMs = 500;
    DWORD backoffMaxMs = 8000;
    DWORD probeWaitMs = 12000;
    uint32_t attemptCap = 10;
};
inline const Policy policy;

struct Gate {
    std::mutex mutex;
    uint32_t request = 0;
    int result = Idle;
    DWORD completedAt = 0;
    DWORD startedAt = 0;
    uint32_t attempts = 0;
    bool running = false;
    bool startupApproved = false;
};
inline Gate gate;
inline std::atomic<uint32_t> startupProbeCalls{0};

#ifdef QQT_RUNTIME_ADMISSION_TEST
// Tests drive the clock and substitute the helper process.
inline Policy testPolicy = policy;
inline const Policy& activePolicy = testPolicy;
inline DWORD (*testNow)() = nullptr;
inline int (*testProbe)() = nullptr;
inline DWORD Now() { return testNow ? testNow() : GetTickCount(); }
#else
inline const Policy& activePolicy = policy;
inline DWORD Now() { return GetTickCount(); }
#endif

// Build the real probe request from this exact game's process identity. A
// missing identity must not fall back to inspecting only the spawned helper.
inline bool ProbeCommand(const std::wstring& core, DWORD pid, uint64_t created, std::wstring& command) {
    command.clear();
    if (core.empty() || !pid || !created) return false;
    command = L"\"" + core + L"\" -action probe-client-admission -admission-pid " +
        std::to_wstring(pid) + L" -admission-created " + std::to_wstring(created);
    return true;
}

#ifdef QQT_RUNTIME_ADMISSION_TEST
inline int Probe() { return testProbe ? testProbe() : Incomplete; }
#else
inline int Probe() {
    HMODULE module = nullptr;
    if (!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
            reinterpret_cast<LPCWSTR>(&Probe), &module)) return Incomplete;
    wchar_t buffer[32768] = {};
    const DWORD length = GetModuleFileNameW(module, buffer, 32768);
    if (!length || length >= 32768) return Incomplete;
    std::wstring core(buffer, length);
    // qqtfeatures.pyd lives in runtime/client-patched, the x64 controller in
    // runtime/bin. Resolve from this module, never PATH or the current folder.
    for (int i = 0; i != 2; ++i) {
        const auto slash = core.find_last_of(L"\\/");
        if (slash == std::wstring::npos) return Incomplete;
        core.resize(slash);
    }
    core += L"\\bin\\qqt-launcher-core.exe";
    FILETIME created{}, exited{}, kernel{}, user{};
    if (!GetProcessTimes(GetCurrentProcess(), &created, &exited, &kernel, &user)) return Incomplete;
    const uint64_t creation = (static_cast<uint64_t>(created.dwHighDateTime) << 32) | created.dwLowDateTime;
    std::wstring command;
    if (!ProbeCommand(core, GetCurrentProcessId(), creation, command)) return Incomplete;
    STARTUPINFOW startup{};
    startup.cb = sizeof(startup);
    PROCESS_INFORMATION process{};
    if (!CreateProcessW(core.c_str(), &command[0], nullptr, nullptr, FALSE,
            CREATE_NO_WINDOW | BELOW_NORMAL_PRIORITY_CLASS, nullptr, nullptr, &startup, &process)) return Incomplete;
    CloseHandle(process.hThread);
    const DWORD waited = WaitForSingleObject(process.hProcess, activePolicy.probeWaitMs);
    DWORD result = 4;
    if (waited == WAIT_OBJECT_0) {
        if (!GetExitCodeProcess(process.hProcess, &result)) result = 4;
    } else {
        // Only the controller created above is stopped on timeout.
        TerminateProcess(process.hProcess, 4);
        WaitForSingleObject(process.hProcess, 1000);
    }
    CloseHandle(process.hProcess);
    return result == 0 ? Clear : (result == 3 ? Denied : Incomplete);
}
#endif

inline DWORD Backoff(uint32_t spent) {
    DWORD delay = activePolicy.backoffFirstMs;
    for (uint32_t i = 1; i < spent && delay < activePolicy.backoffMaxMs; ++i) delay *= 2;
    return delay > activePolicy.backoffMaxMs ? activePolicy.backoffMaxMs : delay;
}

// Unsigned elapsed comparison; DWORD ticks wrap every 49.7 days.
inline bool Elapsed(DWORD now, DWORD since, DWORD ms) { return now - since >= ms; }

// Never wait past what this round has left.
inline DWORD BackoffWithin(uint32_t spent, DWORD remaining) {
    const DWORD delay = Backoff(spent);
    return delay > remaining ? remaining : delay;
}

inline DWORD WINAPI Worker(void*) {
    for (;;) {
        uint32_t generation;
        {
            std::lock_guard<std::mutex> lock(gate.mutex);
            generation = gate.request;
            // Do not start a helper this round can no longer afford. The probe
            // already running keeps its own 12s wait + 1s termination, so the
            // real end of a round is the budget plus that one in-flight probe.
            if (Now() - gate.startedAt >= activePolicy.roundBudgetMs) {
                gate.result = Incomplete;
                gate.completedAt = Now();
                gate.running = false;
                return 0;
            }
        }
        int result = Incomplete;
        ++startupProbeCalls;
        try { result = Probe(); } catch (...) { result = Incomplete; }
        DWORD backoff = 0;
        {
            std::lock_guard<std::mutex> lock(gate.mutex);
            // A new round queued during the old scan requires a new scan. An
            // old clear or denied result cannot answer that round either.
            if (generation != gate.request) continue;
            if (result == Clear || result == Denied) {
                gate.result = result;
                gate.completedAt = Now();
                gate.running = false;
                return 0;
            }
            // Incomplete never reaches the caller while the round still has
            // budget: keep Pending and retry the helper with a bounded backoff.
            ++gate.attempts;
            const DWORD now = Now();
            const DWORD spent = now - gate.startedAt;
            const DWORD remaining = spent < activePolicy.roundBudgetMs ? activePolicy.roundBudgetMs - spent : 0;
            if (gate.attempts < activePolicy.attemptCap && remaining > 0) {
                gate.result = Pending;
                backoff = BackoffWithin(gate.attempts, remaining);
            } else {
                gate.result = Incomplete;
                gate.completedAt = now;
                gate.running = false;
                return 0;
            }
        }
        const DWORD waitStarted = GetTickCount();
        for (;;) {
            Sleep(50);
            bool next;
            {
                std::lock_guard<std::mutex> lock(gate.mutex);
                // Unsigned elapsed comparison so the 49.7-day tick wrap is safe;
                // a newer round abandons this wait so its own budget starts now.
                next = generation != gate.request || Elapsed(GetTickCount(), waitStarted, backoff);
            }
            if (next) break;
        }
    }
}

inline int Status(bool fresh) {
    std::lock_guard<std::mutex> lock(gate.mutex);
    // A successful process-start qualification lasts for this process.
    // Room/game entry must never restart file/module inspection.
    if (gate.startupApproved) return Clear;
    if (gate.result == Clear) { gate.startupApproved = true; return Clear; }
    const DWORD now = Now();
    if ((fresh && gate.result != Pending) || gate.result == Idle) {
        ++gate.request;
        gate.result = Pending;
        gate.attempts = 0;
        gate.startedAt = now;
    }
    if (gate.result == Pending && !gate.running) {
        HMODULE pinned = nullptr;
        if (!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_PIN,
                reinterpret_cast<LPCWSTR>(&Worker), &pinned)) {
            gate.result = Incomplete;
        } else {
            gate.running = true;
            HANDLE thread = CreateThread(nullptr, 0, Worker, nullptr, 0, nullptr);
            if (thread) CloseHandle(thread);
            else { gate.running = false; gate.result = Incomplete; }
        }
    }
    return gate.result;
}

inline void Notice(int state) {
    const wchar_t* message = state == Denied ?
        L"QQ堂自身或其已加载模块中检测到受限模块或运行库。请使用完整客户端并重新启动游戏。" :
        L"运行环境检查未完成，不能进入本局。请完整解压客户端后重新启动。";
    MessageBoxW(GetActiveWindow(), message, L"QQ堂 · 运行环境限制", MB_OK | MB_ICONWARNING);
}
}
