#pragma once
// Practice restore-mode needs-save gate (pure state machine, no OS/engine).
//
// Two restore modes share F5/F9 and the two UI buttons:
//   Full     = legacy complete checkpoint (F5 writes a journal+package, F9
//              rebuilds the scene and replays it)
//   Position = position-only snapshot in memory (position module)
//
// They must never read each other's save. The invariant enforced here:
// after the mode actually changes, every restore entry point (native F9 and
// both Python APIs) is refused until an F5 succeeds in the *new* mode.
//
// States:
//   fresh entry      needs_save=0, last_saved=-1  -> old full-checkpoint
//                                                     semantics stay allowed
//   mode changed     needs_save=1, last_saved keeps its value
//   F5 ok            needs_save=0, last_saved=current
//   reset (restart)  needs_save=1, last_saved=-1  -> the new run must F5 first
//
// Only needs_save/last_saved/current are exposed to Python; the counters are
// diagnostics for evidence and tests.
namespace qqt_practice_restore_mode {

enum Mode : int { kFull = 0, kPosition = 1, kNone = -1 };

struct State {
    int current = kFull;
    int lastSaved = kNone;
    bool needsSave = false;
    unsigned saves = 0;      // successful F5 in the current mode
    unsigned resets = 0;     // restart resets
    unsigned refusals = 0;   // restore attempts refused by this gate
};

inline bool valid(int mode) { return mode == kFull || mode == kPosition; }

// UI mode setter. Returns 1 when accepted. Only a real change arms the gate;
// re-selecting the current mode is idempotent (the 50 ms UI pump re-pushes it).
inline int select(State& s, int mode) {
    if (!valid(mode)) return 0;
    if (mode != s.current) {
        s.current = mode;
        s.needsSave = true;
    }
    return 1;
}

// Called once per successful F5 (full save or position save).
inline void noteSave(State& s, int savedMode) {
    s.lastSaved = savedMode;
    if (savedMode == s.current) s.needsSave = false;
    ++s.saves;
}

// Restart flow: a new practice setup must not inherit the previous run's save,
// and the position snapshot is dropped by the caller. Disk files are untouched.
inline void reset(State& s) {
    s.lastSaved = kNone;
    s.needsSave = true;
    ++s.resets;
}

// Read-only gate for F9 / both restore APIs.
inline bool restoreAllowed(const State& s) { return !s.needsSave; }

}  // namespace qqt_practice_restore_mode
