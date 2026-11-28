#pragma once
// Practice MP4 digit hotkeys (1 = start, 2 = stop) — pure decision logic.
//
// The key state itself is sampled by the caller with GetAsyncKeyState (the
// same non-consuming read the F5/F9 router already uses), so the engine still
// receives every keystroke. Digits are only *acted on* while the Python UI
// holds a short permission lease; that lease is the edit-focus gate:
//   * Python calls permit(allowed=1) on every ~50 ms UI tick while the practice
//     game screen is visible and Win_IsEditFocus() reports no text edit box.
//   * Any edit focus (chat, latency, level), screen leave or a stopped UI pump
//     revokes the lease; a revoked or stale lease refuses every digit.
//   * The lease must be continuously allowed for `stableMs` before a press is
//     accepted, so a digit typed immediately after focusing a chat box cannot
//     ride a lease that is about to be revoked.
// F5/F9 never consult this state; they keep their own untouched branch.
//
// Rules: press edge only (holding repeats nothing), 1 only starts, 2 only
// stops, and 1+2 in one sample stops (stop wins).
namespace qqt_practice_record_keys {

struct Lease {
    bool allowed = false;
    unsigned stableMs = 180;
    unsigned ttlMs = 350;
    unsigned since = 0;   // tick when allowed became true
    unsigned refresh = 0; // tick of the last allowed refresh
};

struct Press {
    unsigned previous = 0;   // bits: 1 = '1' down, 2 = '2' down
    unsigned lastAction = 0;
    unsigned quietMs = 0;  // minimum spacing between accepted actions
    unsigned presses = 0;    // accepted press edges
    unsigned starts = 0;
    unsigned stops = 0;
    unsigned blocked = 0;    // refused by the lease/quiet gate
    unsigned failed = 0;     // accepted but the native call refused
};

enum class Action : int { None = 0, Start = 1, Stop = 2 };

inline bool fresh(const Lease& l, unsigned now) {
    return l.allowed && now - l.since >= l.stableMs && now - l.refresh <= l.ttlMs;
}

inline void permit(Lease& l, unsigned now, bool allowed) {
    if (!allowed) {
        l.allowed = false;
        return;
    }
    if (!l.allowed) {
        l.allowed = true;
        l.since = now;
    }
    l.refresh = now;
}

// down: bits from GetAsyncKeyState, 1 = '1', 2 = '2'. Returns the action the
// caller may execute now. `previous` is updated on every sample, so a key that
// was already held while the lease was revoked can never fire later.
inline Action decide(Lease& l, Press& p, unsigned now, unsigned down) {
    const unsigned pressed = (down & ~p.previous) & 3u;
    p.previous = down & 3u;
    Action action = Action::None;
    if (pressed && (down & 2u)) action = Action::Stop;
    else if (pressed & 1u) action = Action::Start;
    if (action == Action::None) return action;
    ++p.presses;
    if (!fresh(l, now)) { ++p.blocked; return Action::None; }
    if (p.lastAction && now - p.lastAction < p.quietMs) { ++p.blocked; return Action::None; }
    p.lastAction = now;
    if (action == Action::Stop) ++p.stops; else ++p.starts;
    return action;
}

}  // namespace qqt_practice_record_keys
