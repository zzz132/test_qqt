#pragma once
#include <array>
#include <atomic>
#include <cstdint>
#include <memory>
#include <mutex>
#include <utility>

// Pure revocation only. No login key, account database, file IO or native
// provider is stored here. A late measurement can never reactivate an epoch.
namespace QqtMemoryCold {
class Epoch {
public:
    explicit Epoch(void(*wake)()=nullptr):wake_(wake){}
    bool Live() const noexcept { return live_.load(std::memory_order_acquire); }
    void Cancel() noexcept {
        live_.store(false,std::memory_order_release);
        {
            std::lock_guard<std::mutex> held(lock_);
            for(auto& weak:witnesses_)if(auto alive=weak.lock())alive->store(false,std::memory_order_release);
            witnesses_={};
        }
        // Waking the existing worker consumes no queue slot. Stop must still
        // retire resources when the normal queue is full and no tick follows.
        if(wake_)wake_();
    }
    bool Attach(const std::weak_ptr<std::atomic<bool>>& weak) noexcept {
        const auto alive=weak.lock();if(!alive)return false;
        std::lock_guard<std::mutex> held(lock_);
        if(!Live()){alive->store(false,std::memory_order_release);return false;}
        for(auto& old:witnesses_){
            const auto value=old.lock();
            if(value==alive)return true;
            if(!value||!value->load(std::memory_order_acquire)){old=weak;return true;}
        }
        alive->store(false,std::memory_order_release);return false;
    }
private:
    std::atomic<bool> live_{true};std::mutex lock_;
    void(*wake_)()=nullptr;
    std::array<std::weak_ptr<std::atomic<bool>>,64> witnesses_{};
};

// Results have one producer. Release/acquire publishes the immutable payload;
// neither the owner nor Stop/Close waits for a worker to finish.
template<class T> struct Result {
    std::atomic<bool> done{false};bool succeeded=false;T value{};
    void Publish(T&& result,bool ok=true){value=std::move(result);succeeded=ok;done.store(true,std::memory_order_release);}
    bool Ready() const noexcept {return done.load(std::memory_order_acquire);}
};
inline bool Current(const std::shared_ptr<Epoch>& epoch){return epoch&&epoch->Live();}
template<class T>inline bool Retired(const std::weak_ptr<T>& request){const auto live=request.lock();return !live||!Current(live->epoch);}
} // namespace QqtMemoryCold
