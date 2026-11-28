#pragma once
#include <array>
#include <cstdint>

namespace QqtUDPRecovery {
// Allow one early retry per cached entry per three seconds. All other attempts
// retain the original delay. QQTPPP's pending queue remains the source of truth.
class RetryPolicy {
  public:
    static constexpr uint32_t OriginalDelay = 3000, FirstDelay = 250, ModeLease = 500;
    void Observe(bool adventure, uintptr_t scene, uint32_t epoch, uint32_t now) {
        if (!adventure) scene = 0;
        if (active_ != adventure || scene != scene_ || epoch != epoch_) tickets_ = {};
        scene_ = adventure ? scene : 0;
        epoch_ = epoch;
        active_ = adventure;
        observed_ = now;
    }
    bool Due(uintptr_t entry, uint32_t elapsed, uint32_t now) {
        if (elapsed >= OriginalDelay) return true;
        if (!active_ || now - observed_ >= ModeLease || elapsed < FirstDelay || !entry) return false;
        auto& ticket = tickets_[(entry >> 4) % tickets_.size()];
        // Hash collisions decline the acceleration, never evict a live ticket
        // and accidentally turn persistent loss into an unrestricted retry loop.
        if (ticket.entry && now - ticket.at < OriginalDelay) return false;
        ticket = {entry, now};
        return true;
    }
  private:
    struct Ticket { uintptr_t entry = 0; uint32_t at = 0; };
    std::array<Ticket, 256> tickets_{};
    uintptr_t scene_ = 0;
    uint32_t epoch_ = 0, observed_ = 0;
    bool active_ = false;
};
}
