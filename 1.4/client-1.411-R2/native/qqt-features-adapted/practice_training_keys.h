#pragma once
// Practice training hotkeys 3 / 4: pure decision logic.
//
// 3 = combined infinite health + infinite bubbles toggle; 4 = restart the
// current practice stage through the existing restart flow. The key state is
// sampled by the caller with GetAsyncKeyState (the same non-consuming read the
// F5/F9 router and the MP4 1/2 digits already use), so the engine still
// receives every keystroke. Only top-row digits are sampled, exactly like the
// existing 1/2 recorder keys; the numeric keypad is not bound.
//
// A press edge is required (holding repeats nothing). The digit is acted on
// only while the Python UI holds a short lease that it refreshes every ~50 ms
// on the practice game screen with no edit box focus; foreground and edit
// focus are also checked natively by the caller. Simultaneous 3+4 in one
// sample is refused instead of guessing which disruptive action was meant.
#include "practice_record_keys.h"

namespace qqt_practice_training_keys {

struct Press {
    unsigned previous = 0;  // bits: 4 = '3' down, 8 = '4' down
    unsigned presses = 0;   // press edges observed
    unsigned accepted = 0;  // edges that passed the lease/quiet gate
    unsigned blocked = 0;   // refused by the lease, chord or quiet gate
    unsigned quietMs = 120; // minimum spacing between accepted actions
    unsigned lastAccepted = 0;
};

enum class Action : unsigned {
    None = 0,
    ToggleInfinite = 3,
    Restart = 4,
};

inline Action decide(qqt_practice_record_keys::Lease& lease, Press& press,
                     unsigned now, unsigned down) {
    const unsigned current = down & 12u;
    const unsigned pressed = current & ~press.previous;
    press.previous = current;
    if (!pressed) return Action::None;
    ++press.presses;
    // Both digits in the same sample: neither action may fire.
    if (pressed == 12u) {
        ++press.blocked;
        return Action::None;
    }
    const Action action = (pressed & 8u) ? Action::Restart : Action::ToggleInfinite;
    if (!qqt_practice_record_keys::fresh(lease, now)) {
        ++press.blocked;
        return Action::None;
    }
    if (press.lastAccepted && now - press.lastAccepted < press.quietMs) {
        ++press.blocked;
        return Action::None;
    }
    press.lastAccepted = now;
    ++press.accepted;
    return action;
}

}  // namespace qqt_practice_training_keys
