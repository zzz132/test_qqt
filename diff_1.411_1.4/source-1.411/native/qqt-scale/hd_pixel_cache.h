#pragma once
// CPU/file-only preparation. No game, Python, GFX or D3D object reaches a
// callback. Uploads still consume immutable, verified bytes on their caller.
#include <windows.h>
#include <algorithm>
#include <array>
#include <atomic>
#include <cstdint>
#include <list>
#include <map>
#include <memory>
#include <mutex>
#include <new>
#include <string>
#include <vector>

namespace QqtHDPixels {
using Bytes=std::vector<unsigned char>;
struct Key {
    std::array<unsigned char,32> digest;
    uint32_t width,height;
    bool operator<(const Key& other) const {
        if(digest!=other.digest)return digest<other.digest;
        return width!=other.width?width<other.width:height<other.height;
    }
    uint64_t Length() const {return 16+uint64_t(width)*height*4;}
};
using Loader=bool(*)(const std::wstring&,const Key&,Bytes&);

class Cache {
public:
    static constexpr size_t kBudget=32*1024*1024;
    static constexpr size_t kEntries=4096;
    using Plane=std::shared_ptr<const Bytes>;
    struct Counters {
        uint64_t hits=0,misses=0,prepared=0,rejected=0;
        size_t residentBytes=0,residentEntries=0;
        bool working=false;
    };
private:
    struct Entry {Plane plane;std::list<Key>::iterator order;};
    struct State {
        std::wstring root;
        Loader loader;
        std::vector<Key> jobs;
        std::mutex mutex;
        std::map<Key,Entry> entries;
        std::list<Key> order;
        std::atomic<bool> cancelled{false};
        Counters counters;
        State(const std::wstring& folder,Loader read):root(folder),loader(read) {}
    };
    struct Work {std::shared_ptr<State> state;HMODULE module;};
    std::mutex stateMutex_;
    std::shared_ptr<State> state_;

    std::shared_ptr<State> Snapshot() {
        std::lock_guard<std::mutex> lock(stateMutex_);return state_;
    }
    static Plane Find(const std::shared_ptr<State>& state,const Key& key,bool count) {
        std::lock_guard<std::mutex> lock(state->mutex);
        if(state->cancelled.load())return {};
        auto found=state->entries.find(key);
        if(found==state->entries.end()) {if(count)++state->counters.misses;return {};}
        state->order.splice(state->order.end(),state->order,found->second.order);
        if(count)++state->counters.hits;
        return found->second.plane;
    }
    static void Insert(const std::shared_ptr<State>& state,const Key& key,
                       const Plane& plane,bool demand) {
        if(!plane || plane->size()!=key.Length() || plane->size()>kBudget)return;
        // Destroy evicted buffers after releasing the cache mutex. A live
        // upload's shared plane remains valid even if its entry is evicted.
        std::vector<Plane> retired;
        std::lock_guard<std::mutex> lock(state->mutex);
        if(state->cancelled.load() || state->entries.count(key))return;
        if(!demand && (state->counters.residentBytes+plane->size()>kBudget ||
                       state->entries.size()>=kEntries))return;
        while(!state->entries.empty() && (state->counters.residentBytes+plane->size()>kBudget ||
                                          state->entries.size()>=kEntries)) {
            auto oldest=state->entries.find(state->order.front());
            retired.push_back(oldest->second.plane);
            state->counters.residentBytes-=oldest->second.plane->size();
            state->entries.erase(oldest);
            state->order.pop_front();
            state->counters.residentEntries=state->entries.size();
        }
        state->order.push_back(key);
        auto position=state->order.end();--position;
        try {state->entries.emplace(key,Entry{plane,position});}
        catch(...) {state->order.pop_back();throw;}
        state->counters.residentBytes+=plane->size();
        state->counters.residentEntries=state->entries.size();
    }
    static void CALLBACK Prepare(PTP_CALLBACK_INSTANCE instance,void* opaque) noexcept {
        std::unique_ptr<Work> work(static_cast<Work*>(opaque));
        // The callback's DLL cannot disappear while it is executing. Windows
        // drops this reference only after all C++ cleanup and callback return.
        FreeLibraryWhenCallbackReturns(instance,work->module);
        struct BackgroundMode {
            bool changed=SetThreadPriority(GetCurrentThread(),THREAD_MODE_BACKGROUND_BEGIN)!=FALSE;
            ~BackgroundMode() {if(changed)SetThreadPriority(GetCurrentThread(),THREAD_MODE_BACKGROUND_END);}
        } background;
        auto state=work->state;
        for(const auto& key:state->jobs) {
            if(state->cancelled.load())break;
            if(Find(state,key,false))continue;
            try {
                auto plane=std::make_shared<Bytes>();
                const bool valid=state->loader(state->root,key,*plane);
                if(valid && !state->cancelled.load())Insert(state,key,plane,false);
                std::lock_guard<std::mutex> lock(state->mutex);
                if(valid)++state->counters.prepared;else ++state->counters.rejected;
            } catch(const std::bad_alloc&) {
                // Memory pressure ends speculative work. The original
                // synchronous upload remains available for every cache miss.
                break;
            } catch(...) {break;}
        }
        std::lock_guard<std::mutex> lock(state->mutex);
        state->counters.working=false;
    }
public:
    ~Cache() {Stop();}
    Cache()=default;
    Cache(const Cache&)=delete;
    Cache& operator=(const Cache&)=delete;
    bool Start(const std::wstring& root,std::vector<Key> jobs,Loader loader) {
        Stop();
        if(!loader || jobs.empty())return false;
        auto state=std::make_shared<State>(root,loader);
        // Select small planes first, with both byte and entry limits. Never
        // read the whole HD collection or keep an unbounded work queue.
        std::sort(jobs.begin(),jobs.end(),[](const Key& a,const Key& b) {
            return a.Length()!=b.Length()?a.Length()<b.Length():a<b;
        });
        size_t bytes=0;
        std::map<Key,bool> seen;
        for(const auto& key:jobs) {
            if(!key.width || !key.height || key.width>8192 || key.height>8192 ||
               key.Length()>kBudget || seen.count(key))continue;
            if(state->jobs.size()>=kEntries || key.Length()>kBudget-bytes)break;
            seen.emplace(key,true);state->jobs.push_back(key);bytes+=size_t(key.Length());
        }
        if(state->jobs.empty())return false;
        HMODULE module=nullptr;
        if(!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS,
                reinterpret_cast<LPCWSTR>(&Prepare),&module))return false;
        std::unique_ptr<Work> work;
        try {work=std::make_unique<Work>(Work{state,module});}
        catch(...) {FreeLibrary(module);throw;}
        TP_CALLBACK_ENVIRON environment;
        InitializeThreadpoolEnvironment(&environment);
        SetThreadpoolCallbackPriority(&environment,TP_CALLBACK_PRIORITY_LOW);
        state->counters.working=true;
        // Publish the state before submission so concurrent uploads can reuse
        // an entry as soon as it is ready. Failure leaves a useful demand cache.
        {std::lock_guard<std::mutex> lock(stateMutex_);state_=state;}
        const BOOL submitted=TrySubmitThreadpoolCallback(Prepare,work.get(),&environment);
        DestroyThreadpoolEnvironment(&environment);
        if(!submitted) {
            {std::lock_guard<std::mutex> lock(state->mutex);state->counters.working=false;}
            FreeLibrary(module);return false;
        }
        work.release();return true;
    }
    Plane Get(const Key& key) {auto state=Snapshot();return state?Find(state,key,true):Plane{};}
    void Remember(const Key& key,const Plane& plane) {
        auto state=Snapshot();if(state)Insert(state,key,plane,true);
    }
    Counters Inspect() {
        auto state=Snapshot();if(!state)return {};
        std::lock_guard<std::mutex> lock(state->mutex);return state->counters;
    }
    void Stop() {
        std::shared_ptr<State> retired;
        {std::lock_guard<std::mutex> lock(stateMutex_);retired.swap(state_);}
        // No wait under the loader lock or the GFX lock. A callback holds its
        // own state and module until it exits; it can never publish into a new
        // cache generation, retain a native image or touch a destroyed device.
        if(retired)retired->cancelled.store(true);
    }
};
} // namespace QqtHDPixels
