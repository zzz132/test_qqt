#pragma once
#include <windows.h>
#include <array>
#include <atomic>
#include <functional>
#include <memory>
#include <stdexcept>
#include "memory_cold_epoch.h"

namespace QqtMemoryCold {
// Shared references are deduplicated across the two legacy files and the
// inventory lease. Physical GetModuleHandleEx references never exceed64.
// Runtime use is measurement-worker only; no owner/Monitor path enters this.
class RetainedModules {
public:
    static RetainedModules& Instance(){static auto* value=new RetainedModules;return *value;}
    bool Retain(HMODULE module,HMODULE& out){
        out=nullptr;if(!module)return false;
        std::lock_guard<std::mutex> held(lock_);
        for(auto& slot:slots_)if(slot.module==module){if(slot.uses==UINT32_MAX)return false;++slot.uses;out=module;return true;}
        for(auto& slot:slots_)if(!slot.module){HMODULE pinned=nullptr;
            if(!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS,reinterpret_cast<LPCWSTR>(module),&pinned))return false;
            if(pinned!=module){FreeLibrary(pinned);return false;}
            slot={pinned,1};out=pinned;return true;
        }
        return false;
    }
    void Release(HMODULE module){
        std::lock_guard<std::mutex> held(lock_);
        for(auto& slot:slots_)if(slot.module==module){if(!--slot.uses){slot={};FreeLibrary(module);}return;}
    }
private:
    struct Slot {HMODULE module=nullptr;uint32_t uses=0;};
    std::mutex lock_;std::array<Slot,64> slots_{};
};
// One process-lifetime worker, started only after the existing owner adapter
// has PINned this sampler DLL. Stops retire authorization, never join IO.
// A blocked OS call can occupy this one worker indefinitely: cancellation of
// such an OS call and eventual future progress remain UNKNOWN, not promised.
class Worker {
public:
    static constexpr size_t QueueCapacity=66;
    static Worker& Instance(){static Worker* value=new Worker;return *value;}
    bool Start(HMODULE pinnedSelf) noexcept {
        if(!pinnedSelf)return false;
        AcquireSRWLockExclusive(&lock_);
        if(started_){ReleaseSRWLockExclusive(&lock_);return true;}
        HANDLE event=CreateEventW(nullptr,FALSE,FALSE,nullptr);
        if(!event){ReleaseSRWLockExclusive(&lock_);return false;}
        event_=event;
        HANDLE thread=CreateThread(nullptr,0,&Run,this,0,nullptr);
        if(!thread){event_=nullptr;CloseHandle(event);ReleaseSRWLockExclusive(&lock_);return false;}
        thread_=thread;started_=true;
        ReleaseSRWLockExclusive(&lock_);return true;
    }
    bool Submit(std::function<void()> work) noexcept {
        try{
            auto value=std::make_shared<std::function<void()>>(std::move(work));
            AcquireSRWLockExclusive(&lock_);
            if(!started_||count_==QueueCapacity){ReleaseSRWLockExclusive(&lock_);return false;}
            queue_[(head_+count_)%QueueCapacity]=std::move(value);++count_;
            if(count_>peak_)peak_=count_;
            HANDLE event=event_;ReleaseSRWLockExclusive(&lock_);
            SetEvent(event);return true;
        }catch(...){return false;}
    }
    void Wake()noexcept{
        AcquireSRWLockExclusive(&lock_);HANDLE event=event_;ReleaseSRWLockExclusive(&lock_);
        if(event)SetEvent(event);
    }
    bool RegisterRetirement(void(*sweep)())noexcept{
        if(!sweep)return false;AcquireSRWLockExclusive(&lock_);
        for(auto value:sweeps_)if(value==sweep){ReleaseSRWLockExclusive(&lock_);return true;}
        for(auto& value:sweeps_)if(!value){value=sweep;ReleaseSRWLockExclusive(&lock_);return true;}
        ReleaseSRWLockExclusive(&lock_);return false;
    }
    struct Counts {size_t queued=0,peak=0;uint64_t completed=0;DWORD workerThread=0;bool active=false,started=false;};
    Counts Inspect() noexcept {
        AcquireSRWLockExclusive(&lock_);
        Counts out{count_,peak_,completed_,threadID_,active_,started_};
        ReleaseSRWLockExclusive(&lock_);return out;
    }
private:
    Worker()=default;
    static DWORD WINAPI Run(void* context) noexcept {
        auto& self=*static_cast<Worker*>(context);
        AcquireSRWLockExclusive(&self.lock_);self.threadID_=GetCurrentThreadId();ReleaseSRWLockExclusive(&self.lock_);
        for(;;){
            self.SweepRetired();
            std::shared_ptr<std::function<void()>> work;
            AcquireSRWLockExclusive(&self.lock_);
            if(self.count_){work=std::move(self.queue_[self.head_]);self.head_=(self.head_+1)%QueueCapacity;--self.count_;self.active_=true;}
            ReleaseSRWLockExclusive(&self.lock_);
            if(!work){WaitForSingleObject(self.event_,INFINITE);continue;}
            // No scheduler/Monitor/health lock spans any user callback or IO.
            try{(*work)();}catch(...){}
            work.reset();
            // Release closures first: an abandoned request's last strong
            // reference may have been exactly this completed job.
            self.SweepRetired();
            AcquireSRWLockExclusive(&self.lock_);self.active_=false;
            if(self.completed_!=UINT64_MAX)++self.completed_;ReleaseSRWLockExclusive(&self.lock_);
        }
    }
    void SweepRetired()noexcept{
        std::array<void(*)(),2> callbacks{};
        AcquireSRWLockExclusive(&lock_);callbacks=sweeps_;ReleaseSRWLockExclusive(&lock_);
        for(auto sweep:callbacks)if(sweep)try{sweep();}catch(...){}
    }
    SRWLOCK lock_=SRWLOCK_INIT;HANDLE event_=nullptr,thread_=nullptr;
    std::array<std::shared_ptr<std::function<void()>>,QueueCapacity> queue_{};
    std::array<void(*)(),2> sweeps_{};
    size_t head_=0,count_=0,peak_=0;uint64_t completed_=0;DWORD threadID_=0;bool started_=false,active_=false;
};
inline void WakeWorker(){Worker::Instance().Wake();}
template<class T,class F> inline std::shared_ptr<Result<T>> Submit(F operation){
    auto result=std::make_shared<Result<T>>();
    if(!Worker::Instance().Submit([result,operation=std::move(operation)]()mutable{
        try{result->Publish(operation());}catch(...){result->Publish(T{},false);}
    }))return {};
    return result;
}
} // namespace QqtMemoryCold
