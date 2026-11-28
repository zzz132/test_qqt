#pragma once
// Optional progress facts. Successful owner is process lifetime; configure only
// on the ordinary session-export chain, never from DllMain or receive hooks.
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <winsock2.h>
#include <windows.h>
#include "receive_call_progress_core.h"
#include "socket_snapshot_channel.h"
#include <exception>
#include <utility>

namespace QqtReceiveProgress {
struct SavedErrors {
    int winsock; DWORD win32;
    static SavedErrors Capture() noexcept { return {WSAGetLastError(), GetLastError()}; }
    void Restore() const noexcept { SetLastError(win32); WSASetLastError(winsock); }
};
struct PreserveErrors {
    SavedErrors value=SavedErrors::Capture();
    ~PreserveErrors() { value.Restore(); }
};
class Observer;
inline std::atomic<Observer*> activeObserver{nullptr};
inline bool ExplicitlyEnabled(const wchar_t* value) noexcept {
    return value && value[0]==L'1' && value[1]==0;
}
inline bool CaptureForPublication(Core& core,Snapshot& snapshot,uint64_t beforeCaptureTick) noexcept {
    if (!core.TrySnapshot(snapshot,beforeCaptureTick)) return false;
    // Real acquisition-completion upper bound. A preempted pre-lock clock is
    // not the time of the copied facts. Preserve all Core uncertainty flags.
    snapshot.header.sampledTick=GetTickCount64();
    return true;
}
inline std::atomic_flag configuredOnce=ATOMIC_FLAG_INIT;
inline void ConfigureFromEnvironment() noexcept;
#ifdef QQT_RECEIVE_PROGRESS_TEST
struct LifecycleCounters { uint32_t configurations=0,pinCalls=0,allocations=0,deletedFailedOwners=0,mappings=0,threads=0; };
inline LifecycleCounters lifecycleCounters{};
inline uint32_t failLifecycleStep=0; // 1 pin,2 allocation,3 publisher,4 CreateThread; own test only.
struct LifecycleTestAccess;
#endif
class Observer {
  public:
    Observer(const Observer&)=delete;
    Observer& operator=(const Observer&)=delete;
    Core core;
  private:
    friend void ConfigureFromEnvironment() noexcept;
#ifdef QQT_RECEIVE_PROGRESS_TEST
    friend struct LifecycleTestAccess;
#endif
    Observer()=default;
    // Only a failed, not-published owner can be deleted. A successful owner is
    // process lifetime and this destructor is never registered with CRT/DllMain.
    ~Observer() {
        if (stop_) CloseHandle(stop_);
        publisher_.Close();
    }
    bool Open() {
#ifdef QQT_RECEIVE_PROGRESS_TEST
        if (failLifecycleStep==3) return false;
#endif
        if (!publisher_.Open(true,kSchema,qqt_snapshot_channel::Channel::ReceiveProgress).ok()) return false;
#ifdef QQT_RECEIVE_PROGRESS_TEST
        ++lifecycleCounters.mappings;
#endif
        stop_=CreateEventW(nullptr,TRUE,FALSE,nullptr);
        if (!stop_ || !core.SetEnabled(true,GetTickCount64())) return false;
#ifdef QQT_RECEIVE_PROGRESS_TEST
        if (failLifecycleStep==4) return false;
#endif
        thread_=CreateThread(nullptr,0,&Observer::Run,this,0,nullptr);
        if (!thread_) return false;
#ifdef QQT_RECEIVE_PROGRESS_TEST
        ++lifecycleCounters.threads;
#endif
        // No fallible setup or resource destruction is allowed after this point.
        return true;
    }
    static DWORD WINAPI Run(void* context) noexcept {
        auto& self=*static_cast<Observer*>(context);
        while (WaitForSingleObject(self.stop_,1000)==WAIT_TIMEOUT) {
            Snapshot s{};
            if (CaptureForPublication(self.core,s,GetTickCount64()))
                self.publisher_.Publish(&s,sizeof(s),s.header.sampledTick);
        }
        return 0;
    }
    qqt_snapshot_channel::Publisher publisher_;
    HANDLE stop_=nullptr,thread_=nullptr;
};
inline void ConfigureFromEnvironment() noexcept {
    PreserveErrors errors;
    if (configuredOnce.test_and_set(std::memory_order_acq_rel)) return;
#ifdef QQT_RECEIVE_PROGRESS_TEST
    ++lifecycleCounters.configurations;
#endif
    wchar_t flag[3]{};
    const DWORD length=GetEnvironmentVariableW(L"QQT_RECEIVE_CALL_PROGRESS_OBSERVE",flag,3);
    if (length!=1 || !ExplicitlyEnabled(flag)) return;
    // This ordinary configuration is called by the session export, outside
    // Hooks::Install's lock. Never call it from DllMain or a receive callback.
    HMODULE pinned=nullptr;
#ifdef QQT_RECEIVE_PROGRESS_TEST
    ++lifecycleCounters.pinCalls;
    if (failLifecycleStep==1) return;
#endif
    if (!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS|GET_MODULE_HANDLE_EX_FLAG_PIN,
            reinterpret_cast<LPCWSTR>(&ConfigureFromEnvironment),&pinned)) return;
    // PIN is process lifetime, including a later resource failure. It is never
    // attempted with default/unknown config; no unsafe attempt to unpin exists.
    Observer* observer=nullptr;
    try {
#ifdef QQT_RECEIVE_PROGRESS_TEST
        ++lifecycleCounters.allocations;
        if (failLifecycleStep==2) return;
#endif
        observer=new(std::nothrow) Observer;
        if (!observer) return;
        if (!observer->Open()) {
#ifdef QQT_RECEIVE_PROGRESS_TEST
            ++lifecycleCounters.deletedFailedOwners;
#endif
            delete observer; return;
        }
        activeObserver.store(observer,std::memory_order_release);
        // Intentionally never delete/Stop a successfully published owner.
        // The pinned module and OS process teardown cover its complete lifetime.
    } catch (...) {
        // Open never throws after successful thread creation.
        if (observer) {
#ifdef QQT_RECEIVE_PROGRESS_TEST
            ++lifecycleCounters.deletedFailedOwners;
#endif
            delete observer;
        }
    }
}
#ifdef QQT_RECEIVE_PROGRESS_TEST
struct LifecycleTestAccess {
    static Observer* Owner() { return activeObserver.load(std::memory_order_acquire); }
    static bool StopWithoutDelete(Observer* owner,DWORD wait=5000) {
        if (!owner) return false;
        activeObserver.store(nullptr,std::memory_order_release);
        owner->core.SetEnabled(false,GetTickCount64());
        SetEvent(owner->stop_);
        const bool exited=WaitForSingleObject(owner->thread_,wait)==WAIT_OBJECT_0;
        if (exited) { CloseHandle(owner->thread_); owner->thread_=nullptr; }
        // Test-only stop signals closure but intentionally retains the owner.
        if (exited) owner->publisher_.Close();
        return exited;
    }
};
#endif

class Trace;
inline thread_local Trace* currentTrace=nullptr;
class Trace {
  public:
    Trace(Api api,uint64_t socket,int capacity,int flags) noexcept
        : previous_(currentTrace),owner_(activeObserver.load(std::memory_order_acquire)),
          exceptions_(std::uncaught_exceptions()) {
        currentTrace=this;
        if (!owner_) return; // Default OFF: no clock/TID/error/WinSock query.
        PreserveErrors errors;
        token_=owner_->core.Begin({socket,static_cast<uint32_t>(api),GetCurrentThreadId(),capacity,flags},GetTickCount64());
    }
    Trace(const Trace&)=delete;
    Trace& operator=(const Trace&)=delete;
    ~Trace() {
        // This is a normal-exit-boundary fact, never proof RET or caller dispatch occurred.
        if (owner_ && token_) {
            PreserveErrors errors;
            const uint64_t tick=GetTickCount64();
            if (std::uncaught_exceptions()>exceptions_) owner_->core.Unwind(token_,tick);
            else if (returned_) owner_->core.Exit(token_,{result_,errors.value.winsock,errors.value.win32,1},tick);
            else owner_->core.UnknownExit(token_,tick);
        }
        currentTrace=previous_;
    }
    int Returned(int result) noexcept { returned_=true; result_=result; return result; }
    void Mark(Phase phase) noexcept {
        if (!owner_ || !token_) return;
        PreserveErrors errors;
        owner_->core.Step(token_,phase,GetTickCount64());
    }
    void NativeResult(int result) noexcept {
        if (!owner_ || !token_) return;
        PreserveErrors errors;
        owner_->core.NativeReturned(token_,{result,errors.value.winsock,errors.value.win32,1},GetTickCount64());
    }
    Token Identity() const noexcept { return token_; }
  private:
    Trace* previous_;
    Observer* owner_;
    int exceptions_;
    Token token_{};
    bool returned_=false;
    int result_=0;
};
inline void Mark(Phase phase) noexcept { if (currentTrace) currentTrace->Mark(phase); }
struct PhaseScope {
    Phase after;
    int exceptions=std::uncaught_exceptions();
    PhaseScope(Phase before,Phase end) noexcept : after(end) { Mark(before); }
    ~PhaseScope() { if (std::uncaught_exceptions()==exceptions) Mark(after); }
};
template<class Function,class... Arguments>
int InvokeNative(Function function,Arguments&&... arguments) {
    Mark(Phase::BeforeNative);
    const int result=function(std::forward<Arguments>(arguments)...); // Exactly one existing call.
    if (currentTrace) currentTrace->NativeResult(result);
    return result;
}
} // namespace QqtReceiveProgress
