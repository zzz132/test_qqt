#pragma once
#include <windows.h>
#include <dinput.h>
#include <array>
#include <cstdint>
#include <cstdio>

// Read press/release transitions from this client's existing keyboard device.
// A release and another press between two rendered frames must not become
// one held key. This does not register a global keyboard hook or read another
// application's input. Movement keeps the original immediate device sample.
//
// Ownership of the two sources (r2):
//   * GetDeviceState snapshot = the key state NOW. It is the same sample the
//     native poll feeds into keys[], so it alone decides down/held and it can
//     supply a rising edge the buffered stream has not reported yet.
//   * GetDeviceData transitions = what happened since the last read. They are
//     counted in order. A press already taken from the snapshot is matched to
//     its own late down event by event order (first down with no release in
//     front of it) plus the event timestamp against the snapshot moment -
//     never by a timeout, and a complete new tap is never absorbed.
namespace qqt_practice_space_input {
inline constexpr uint32_t kLegacyEdge = 0xffffffffu;
struct Sample {
    // kLegacyEdge means "no trustworthy buffered count": the caller keeps its
    // own immediate rising edge and never treats the press as absent.
    uint32_t presses = kLegacyEdge;
    bool down = false;      // GetDeviceState snapshot, never an older event state
    bool buffered = false;
    bool gap = false;
};

class Keyboard {
    void* device_ = nullptr;
    void* attempted_ = nullptr;
    bool configured_ = false;
    bool legacyDataSize_ = false;
    HRESULT lastReadError_ = S_OK;
    // Freshest known key state, ordered by observation time: an event stamped
    // after the current snapshot, else the snapshot itself. A buffered event
    // older than the last snapshot must never overwrite it.
    bool lastState_ = false;
    // Tick of the snapshot lastSnapshotTick_ refers to.
    uint32_t lastSnapshotTick_ = 0;
    // Snapshot ticks of presses taken from the snapshot whose own down event
    // has not appeared in the buffered stream yet. A buffered down is the same
    // physical transition exactly when its timestamp is not later than the
    // snapshot that produced the press (wrap-safe signed compare), so an old
    // down cannot become a second bubble in a later cell, while a new down is
    // always accepted even after a release was observed.
    std::array<uint32_t, 8> pendingTicks_{};
    unsigned pendingCount_ = 0;
    // The immediate read failed: discard the next batch instead of replaying
    // presses made while the device was not readable.
    bool resync_ = false;
    void (*trace_)(const char*) = nullptr;
    using Ref = ULONG(STDMETHODCALLTYPE*)(void*);
    using Acquire = HRESULT(STDMETHODCALLTYPE*)(void*);
    using Property = HRESULT(STDMETHODCALLTYPE*)(void*, REFGUID, LPDIPROPHEADER);
    using SetProperty = HRESULT(STDMETHODCALLTYPE*)(void*, REFGUID, LPCDIPROPHEADER);
    using Data = HRESULT(STDMETHODCALLTYPE*)(void*, DWORD, void*, LPDWORD, DWORD);

    template<class Fn> static Fn method(void* device, unsigned slot) {
        return reinterpret_cast<Fn>((*static_cast<void***>(device))[slot]);
    }
    void log(const char* action, HRESULT hr) const {
        if (!trace_) return;
        char line[128];
        std::snprintf(line, sizeof(line), "space-input %s hr=%08lx\n", action,
                      static_cast<unsigned long>(hr));
        trace_(line);
    }
    void logEdge(unsigned presses) const {
        if (!trace_) return;
        char line[160];
        std::snprintf(line, sizeof(line),
                      "space-input immediate-edge-fallback value=%u pending=%u\n",
                      presses, pendingCount_);
        trace_(line);
    }
    void logEvents(const char* action, unsigned events, unsigned presses) const {
        if (!trace_) return;
        char line[160];
        std::snprintf(line, sizeof(line), "space-input %s events=%u presses=%u\n",
                      action, events, presses);
        trace_(line);
    }
    static DIPROPDWORD bufferProperty(DWORD size) {
        DIPROPDWORD value{};
        value.diph.dwSize = sizeof(value);
        value.diph.dwHeaderSize = sizeof(value.diph);
        value.diph.dwHow = DIPH_DEVICE;
        value.dwData = size;
        return value;
    }
    bool configure(void* device) {
        if (device_ == device && configured_) return true;
        if (attempted_ == device || !device) return false;
        stop();
        attempted_ = device;
        auto previous = bufferProperty(0);
        HRESULT hr = method<Property>(device, 5)(device, DIPROP_BUFFERSIZE, &previous.diph);
        if (FAILED(hr)) { log("buffer-property-unavailable", hr); return false; }
        // An existing buffer may belong to another component. Do not drain
        // its events or replace its capacity; retain native edge sampling.
        if (previous.dwData) { log("existing-buffer-kept", S_FALSE); return false; }
        hr = method<Acquire>(device, 8)(device); // Unacquire: required for SetProperty.
        if (FAILED(hr)) { log("unacquire-refused", hr); return false; }
        auto wanted = bufferProperty(128);
        hr = method<SetProperty>(device, 6)(device, DIPROP_BUFFERSIZE, &wanted.diph);
        const HRESULT acquired = method<Acquire>(device, 7)(device);
        if (FAILED(hr)) { log("buffer-setup-refused", hr); return false; }
        method<Ref>(device, 1)(device); // Hold only this known COM object.
        device_ = device;
        configured_ = true;
        log("buffered-keyboard-enabled", acquired);
        return true;
    }
public:
    Keyboard() = default;
    Keyboard(const Keyboard&) = delete;
    Keyboard& operator=(const Keyboard&) = delete;
    ~Keyboard() { stop(); }
    void setTrace(void (*trace)(const char*)) { trace_ = trace; }
    // The immediate read failed this poll. Keep the device and its buffer,
    // but never replay what accumulated while the key state was unreadable.
    void invalidate() { resync_ = true; }
    void stop() {
        if (device_) {
            auto current = bufferProperty(0);
            const HRESULT inspected = method<Property>(device_, 5)(device_, DIPROP_BUFFERSIZE, &current.diph);
            if (SUCCEEDED(inspected) && current.dwData == 128) {
                method<Acquire>(device_, 8)(device_);
                auto original = bufferProperty(0);
                const HRESULT hr = method<SetProperty>(device_, 6)(device_, DIPROP_BUFFERSIZE, &original.diph);
                method<Acquire>(device_, 7)(device_);
                log("original-buffer-restored", hr);
            } else log("changed-buffer-left-intact", inspected);
            method<Ref>(device_, 2)(device_);
        }
        device_ = nullptr;
        attempted_ = nullptr;
        configured_ = false;
        legacyDataSize_ = false;
        lastReadError_ = S_OK;
        lastState_ = false;
        lastSnapshotTick_ = 0;
        pendingTicks_ = {};
        pendingCount_ = 0;
        resync_ = false;
    }
    // snapshotTick is GetTickCount() taken right after the GetDeviceState call
    // that produced `down`; event dwTimeStamp uses the same clock.
    Sample sample(void* device, unsigned scanCode, bool down, bool previouslyDown,
                  uint32_t snapshotTick) {
        Sample result;
        result.down = down; // Snapshot is the current state; older events never override it.
        const bool firstSample = device_ != device || !configured_;
        if (!scanCode || !configure(device)) return result; // kLegacyEdge
        std::array<DIDEVICEOBJECTDATA, 128> events{};
        std::array<DIDEVICEOBJECTDATA_DX3, 128> legacyEvents{};
        DWORD count = static_cast<DWORD>(events.size());
        const Data getData = method<Data>(device, 10);
        HRESULT hr = legacyDataSize_
            ? getData(device, sizeof(legacyEvents[0]), legacyEvents.data(), &count, 0)
            : getData(device, sizeof(events[0]), events.data(), &count, 0);
        if (hr == DIERR_INVALIDPARAM && !legacyDataSize_) {
            // The native client may own a pre-DI8 interface. A failed size
            // check consumes no records; retry its documented DX3 layout.
            legacyDataSize_ = true;
            count = static_cast<DWORD>(legacyEvents.size());
            hr = getData(device, sizeof(legacyEvents[0]), legacyEvents.data(), &count, 0);
        }
        if (FAILED(hr) || count > events.size()) {
            if (hr != lastReadError_) log("buffer-read-unavailable", hr);
            lastReadError_ = hr;
            // Events were lost for this interval. Credits that were waiting
            // for their own down event must not survive the gap, and the next
            // readable batch is discarded instead of replayed elsewhere.
            resync_ = true;
            pendingCount_ = 0;
            lastState_ = down;
            lastSnapshotTick_ = snapshotTick;
            return result; // kLegacyEdge
        }
        lastReadError_ = S_OK;
        result.buffered = true;
        if (hr == DI_BUFFEROVERFLOW) {
            // A truncated stream cannot justify an extra bubble, and replaying
            // a stale press is worse than one reconciled frame.
            result.gap = true;
            result.presses = kLegacyEdge;
            lastState_ = down;
            lastSnapshotTick_ = snapshotTick;
            pendingCount_ = 0;
            log("buffer-overflow-input-discarded", hr);
            return result;
        }
        if (firstSample) {
            lastState_ = previouslyDown;
            lastSnapshotTick_ = snapshotTick;
            pendingCount_ = 0;
        }
        if (resync_) {
            // Presses made while the immediate read was failing are dropped
            // explicitly instead of being replayed in a later cell.
            resync_ = false;
            lastState_ = down;
            lastSnapshotTick_ = snapshotTick;
            pendingCount_ = 0;
            // Still honour a clear rising edge for the frame that recovers;
            // the discarded batch cannot contribute the same press twice.
            result.presses = (down && !previouslyDown) ? 1u : 0u;
            logEvents("buffer-resync-discard", count, result.presses);
            return result;
        }
        unsigned presses = 0;
        bool sameTickDown = false;
        bool stateAfterSnapshot = false;
        bool stateAtSnapshot = lastState_;
        for (DWORD i = 0; i < count; ++i) {
            const DWORD offset = legacyDataSize_ ? legacyEvents[i].dwOfs : events[i].dwOfs;
            const DWORD value = legacyDataSize_ ? legacyEvents[i].dwData : events[i].dwData;
            if (offset != scanCode) continue;
            const uint32_t stamp = legacyDataSize_ ? legacyEvents[i].dwTimeStamp : events[i].dwTimeStamp;
            const int32_t toSnapshot = static_cast<int32_t>(stamp - snapshotTick);
            const int32_t toLastSnapshot = static_cast<int32_t>(stamp - lastSnapshotTick_);
            // Time order decides state: an event already covered by the last
            // snapshot changes nothing, an event between the two snapshots is
            // what the current snapshot reflects, and an event after the
            // current snapshot is fresher than it.
            if (toLastSnapshot > 0) {
                if (toSnapshot < 0) stateAtSnapshot = (value & 0x80u) != 0;
                else {
                    lastState_ = (value & 0x80u) != 0;
                    stateAfterSnapshot = true;
                }
            }
            if (value & 0x80u) {
                if (toSnapshot == 0) sameTickDown = true;
                // Same physical transition as a snapshot press when this event
                // is not later than that snapshot (wrap-safe signed compare).
                // Anything later is a new press, even after a known release.
                unsigned match = pendingCount_;
                for (unsigned at = 0; at < pendingCount_; ++at) {
                    if (static_cast<int32_t>(stamp - pendingTicks_[at]) <= 0) { match = at; break; }
                }
                if (match < pendingCount_) {
                    for (unsigned at = match + 1; at < pendingCount_; ++at)
                        pendingTicks_[at - 1] = pendingTicks_[at];
                    --pendingCount_;
                } else ++presses;
            }
        }
        // The snapshot is the newest observation unless an event is stamped
        // after it; an older event must never leave lastState_ behind.
        if (!stateAfterSnapshot) lastState_ = down;
        // A down the snapshot reports and no older event explains is a real
        // rising edge; a down in the same millisecond stays uncertain.
        if (down && !stateAtSnapshot && !sameTickDown) {
            ++presses;
            if (pendingCount_ == pendingTicks_.size()) {
                for (unsigned at = 1; at < pendingCount_; ++at) pendingTicks_[at - 1] = pendingTicks_[at];
                --pendingCount_;
            }
            pendingTicks_[pendingCount_++] = snapshotTick;
            lastState_ = true;
            logEdge(presses);
        }
        lastSnapshotTick_ = snapshotTick;
        result.presses = presses;
        return result;
    }
};
inline Keyboard keyboard;
} // namespace qqt_practice_space_input
