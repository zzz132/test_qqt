// Held-direction policy for the four configured movement keys.
//
// Window messages, the native queue and the scene stay outside this file. A
// caller hands over one poll's 256 scan bytes plus the four configured
// direction scan codes (left, right, up, down) and gets that buffer back with
// at most four 0x80 bits cleared. No dependency, no hook, no global state.
#ifndef QQT_INPUT_HELD_DIRECTION_KEYS_H_
#define QQT_INPUT_HELD_DIRECTION_KEYS_H_

#include <cstdint>

namespace qqt_input {

class HeldDirections {
    enum class KeyState : unsigned char { Up, Held, TimedOut, AwaitFocusRelease };

public:
    static constexpr uint32_t kHoldLimitMs = 20000;
    static constexpr unsigned char kDownBit = 0x80;  // scan-state "key is down" bit

    void beginScene(bool limitLongHolds) {
        limitLongHolds_ = limitLongHolds;
        clearHoldTimers();
    }

    // A focus-loss message arrived and no read may happen before focus returns.
    // Every direction is invalidated, including one first pressed while away, so
    // the next real foreground read has to show it up before it counts again.
    void focusLost() {
        clearHoldTimers();
        resync_ = true;
    }

    // keys: this poll's raw 256 scan bytes, edited in place. codes: left, right,
    // up, down physical scan codes. A background or failed read is never trusted
    // to unlock a direction or to witness a release.
    void filter(unsigned char* keys, const unsigned char* codes, bool foreground,
                bool readOK, uint32_t nowMs) {
        if (keys == nullptr || codes == nullptr) return;

        if (!foreground || !readOK) {  // blind sample: mask the four bits, keep timers
            for_each_code(codes, [&](unsigned char code) {
                keys[code] = static_cast<unsigned char>(keys[code] & ~kDownBit);
            });
            if (!foreground) resync_ = true;  // a hold cannot span an unseen frame
            return;
        }

        for (int i = 0; i < 4; ++i) {
            const unsigned char code = codes[i];
            if (mapped_earlier(codes, i)) continue;  // one sample, one timer
            const bool down = (keys[code] & kDownBit) != 0;
            auto& state = states_[code];
            if (resync_ || state == KeyState::AwaitFocusRelease) {
                keys[code] = static_cast<unsigned char>(keys[code] & ~kDownBit);
                state = down ? KeyState::AwaitFocusRelease : KeyState::Up;
                continue;
            }
            if (!down || !limitLongHolds_) {
                state = KeyState::Up;
                continue;
            }
            if (state == KeyState::Up) {  // first sample of this press starts its clock
                state = KeyState::Held;
                started_ms_[code] = nowMs;
                continue;
            }
            // Repeat samples keep the original start, so auto-repeat and other
            // directions cannot renew it. Unsigned difference survives wrap.
            if (state == KeyState::TimedOut || static_cast<uint32_t>(nowMs - started_ms_[code]) >= kHoldLimitMs) {
                keys[code] = static_cast<unsigned char>(keys[code] & ~kDownBit);
                state = KeyState::TimedOut;  // needs a release and a fresh press
            }
        }
        resync_ = false;  // this foreground read is the evidence that focus is back
    }

private:
    void clearHoldTimers() {
        // Changing matches cannot stand in for a physical release after Alt-Tab.
        for (auto& state : states_)
            if (state != KeyState::AwaitFocusRelease) state = KeyState::Up;
    }

    // Zero means "unmapped" and a repeated code is the same physical key.
    static bool mapped_earlier(const unsigned char* codes, int index) {
        const unsigned char code = codes[index];
        if (code == 0) return true;
        for (int i = 0; i < index; ++i) {
            if (codes[i] == code) return true;
        }
        return false;
    }

    template <typename Fn>
    static void for_each_code(const unsigned char* codes, Fn fn) {
        for (int i = 0; i < 4; ++i) {
            if (!mapped_earlier(codes, i)) fn(codes[i]);
        }
    }

    bool resync_ = false;
    bool limitLongHolds_ = true;
    KeyState states_[256] = {};
    uint32_t started_ms_[256] = {};
};

}  // namespace qqt_input

#endif  // QQT_INPUT_HELD_DIRECTION_KEYS_H_
