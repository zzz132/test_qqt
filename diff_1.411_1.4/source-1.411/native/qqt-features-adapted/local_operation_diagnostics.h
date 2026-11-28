#pragma once

#include <cstddef>
#include <cstdint>
#include <limits>
#include <type_traits>

// UI-thread-only aggregation for already-proven native update wrappers.
// There are no clock calls, allocations, locks, hooks, or file operations here.
// Callers supply QPC samples AFTER the original update has returned, and must
// keep reconstruction, a different scene, and non-local actors out of scope.
namespace qqt_local_operation_diagnostics {

constexpr unsigned kSchemaVersion = 1;
constexpr unsigned kBinCount = 16;
constexpr uint32_t kUpperMicroseconds[kBinCount - 1] = {
    250, 500, 750, 1000, 1250, 1500, 2000, 4000,
    8000, 16000, 20000, 32000, 50000, 100000, 250000
};

enum class Channel : unsigned { Player = 0, World = 1, LayerInclusive = 2 };
constexpr unsigned kChannelCount = 3;

inline bool addSaturated(uint64_t& value, uint64_t amount) {
    if (amount > (std::numeric_limits<uint64_t>::max)() - value) {
        value = (std::numeric_limits<uint64_t>::max)();
        return false;
    }
    value += amount;
    return true;
}

struct Distribution {
    uint64_t count = 0, totalTicks = 0, minTicks = 0, maxTicks = 0;
    uint64_t bins[kBinCount]{};
    // A saturated distribution must not be used to calculate means/quantiles.
    uint64_t saturated = 0;

    void add(uint64_t ticks, const uint64_t* upperTicks) {
        unsigned bin = 0;
        while (bin < kBinCount - 1 && ticks > upperTicks[bin]) ++bin;
        if (!count || ticks < minTicks) minTicks = ticks;
        if (ticks > maxTicks) maxTicks = ticks;
        const bool countOk = addSaturated(count, 1);
        const bool sumOk = addSaturated(totalTicks, ticks);
        const bool binOk = addSaturated(bins[bin], 1);
        if (!countOk || !sumOk || !binOk) saturated = 1;
    }
};

struct Metric {
    // Player/World: completed native calls, including the first anchor call.
    // Layer: completed original LayerTick calls, including invalid-time calls.
    uint64_t completed = 0;
    Distribution values;
};

struct Snapshot {
    uint64_t schema = kSchemaVersion, session = 0, active = 0, frequency = 0;
    uint64_t clockErrors = 0, scopeDrops = 0, staleReturns = 0;
    Metric metrics[kChannelCount]{};
};

struct Stamp {
    uint64_t session = 0;
    int64_t began = -1;
};

class Recorder {
public:
    // Every start is an explicit new measurement epoch, even at the same
    // address. Failed starts leave the previous result readable but inactive.
    bool start(int64_t frequency, uintptr_t game, uint64_t generation) {
        stop();
        if (frequency <= 0 || !game || !generation ||
            data_.session == (std::numeric_limits<uint64_t>::max)()) return false;
        const uint64_t next = data_.session + 1;
        data_ = Snapshot{};
        data_.session = next;
        data_.active = 1;
        data_.frequency = static_cast<uint64_t>(frequency);
        game_ = game;
        generation_ = generation;
        // floor(frequency * microseconds / 1e6), without multiplication
        // overflow. Thus exact boundary ticks belong to the lower bin.
        for (unsigned i = 0; i < kBinCount - 1; ++i) {
            const uint64_t us = kUpperMicroseconds[i];
            upperTicks_[i] = (data_.frequency / 1000000u) * us +
                (data_.frequency % 1000000u) * us / 1000000u;
        }
        return true;
    }

    void stop() {
        data_.active = 0;
        for (unsigned i = 0; i < 2; ++i) havePrevious_[i] = false;
    }

    bool activeFor(uintptr_t game, uint64_t generation) const {
        return data_.active && game_ == game && generation_ == generation;
    }

    // Player/World use consecutive completion timestamps, not requested dt,
    // input polling counts, target Hz, drawing calls, or successful Presents.
    bool observeCompletion(Channel channel, uintptr_t game, uint64_t generation, int64_t now) {
        const unsigned index = static_cast<unsigned>(channel);
        if (index >= 2 || !checkScope(game, generation)) return false;
        Metric& metric = data_.metrics[index];
        if (!addSaturated(metric.completed, 1)) metric.values.saturated = 1;
        if (now < 0) {
            addSaturated(data_.clockErrors, 1);
            havePrevious_[index] = false;
            return false;
        }
        if (havePrevious_[index]) {
            if (now < previous_[index]) addSaturated(data_.clockErrors, 1);
            else metric.values.add(static_cast<uint64_t>(now - previous_[index]), upperTicks_);
        }
        previous_[index] = now;
        havePrevious_[index] = true;
        return true;
    }

    Stamp beginLayer(uintptr_t game, uint64_t generation, int64_t now) {
        if (!checkScope(game, generation)) return {};
        return {data_.session, now};
    }

    // Inclusive duration only: it contains nested Player/World work. Never
    // add it to their durations or label it message/render/Present time.
    bool endLayer(const Stamp& stamp, uintptr_t game, uint64_t generation, int64_t now) {
        if (!stamp.session || !data_.active) return false;
        if (stamp.session != data_.session) {
            addSaturated(data_.staleReturns, 1);
            return false;
        }
        if (!checkScope(game, generation)) return false;
        Metric& metric = data_.metrics[static_cast<unsigned>(Channel::LayerInclusive)];
        if (!addSaturated(metric.completed, 1)) metric.values.saturated = 1;
        if (stamp.began < 0 || now < stamp.began) {
            addSaturated(data_.clockErrors, 1);
            return false;
        }
        metric.values.add(static_cast<uint64_t>(now - stamp.began), upperTicks_);
        return true;
    }

    // Only call on the same UI thread as updates. Polling a few times per
    // second can copy this bounded POD; no clear/reset occurs on read.
    Snapshot snapshot() const { return data_; }

private:
    bool checkScope(uintptr_t game, uint64_t generation) {
        if (!data_.active) return false;
        if (game_ == game && generation_ == generation) return true;
        addSaturated(data_.scopeDrops, 1);
        stop();
        return false;
    }

    Snapshot data_{};
    uintptr_t game_ = 0;
    uint64_t generation_ = 0;
    uint64_t upperTicks_[kBinCount - 1]{};
    int64_t previous_[2]{};
    bool havePrevious_[2]{};
};

static_assert(std::is_trivially_copyable<Snapshot>::value, "snapshot must be a bounded POD copy");
static_assert(sizeof(Snapshot) <= 768, "diagnostics snapshot must stay small");

} // namespace qqt_local_operation_diagnostics
