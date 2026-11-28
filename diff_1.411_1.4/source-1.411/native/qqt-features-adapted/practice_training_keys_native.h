#pragma once
#include "practice_training_keys.h"
// Native binding for the practice training hotkeys 3 / 4. Include this header
// after mp4_native_bindings.h: it reuses the verified retail Win_IsEditFocus
// wrapper (practiceMp4EditFocusNative) and the record-key lease semantics.
//
// The hook only samples keys and records a pending action; the Python UI owns
// the actual practice_control / restart calls, so a digit can never change
// state while the UI lease is revoked. Pending actions expire quickly so a
// stopped UI pump cannot replay an old press later.
static qqt_practice_record_keys::Lease practiceTrainingKeyLease;
static qqt_practice_training_keys::Press practiceTrainingKeyPress;
static unsigned practiceTrainingPendingAction = 0;
static unsigned practiceTrainingPendingAt = 0;
static constexpr unsigned practiceTrainingPendingTtlMs = 600;

static void practiceTrainingHotkeys(void* game, unsigned now) {
    if (!supported || !practiceInstalled || !game || !inPractice()) return;
    const unsigned down =
        ((GetAsyncKeyState('3') & 0x8000) ? 4u : 0u) |
        ((GetAsyncKeyState('4') & 0x8000) ? 8u : 0u);
    // Sample holds/releases at the original rate. Only a new press edge can
    // request an action and therefore needs the full foreground/edit gate.
    if (!(down & ~practiceTrainingKeyPress.previous)) {
        practiceTrainingKeyPress.previous = down;
        return;
    }
    DWORD foregroundPid = 0;
    GetWindowThreadProcessId(GetForegroundWindow(), &foregroundPid);
    if (foregroundPid != GetCurrentProcessId() || practiceMp4EditFocusNative()) {
        // Remember the held state so re-gaining focus cannot turn a key that
        // was already down into a fresh press.
        practiceTrainingKeyPress.previous = down;
        return;
    }
    const auto action = qqt_practice_training_keys::decide(
        practiceTrainingKeyLease, practiceTrainingKeyPress, now, down);
    if (action == qqt_practice_training_keys::Action::None) return;
    practiceTrainingPendingAction = static_cast<unsigned>(action);
    practiceTrainingPendingAt = now;
}

static PyObject* practiceTrainingPermitPy(PyObject*, PyObject* args) {
    int allowed = 0;
    if (!parse(args, "i", &allowed)) return nullptr;
    if (!allowed) {
        // Revoking the lease must also discard an accepted press that the UI
        // has not consumed yet (chat focus, message box, replay, screen change).
        practiceTrainingPendingAction = 0;
        practiceTrainingPendingAt = 0;
    }
    qqt_practice_record_keys::permit(practiceTrainingKeyLease, GetTickCount(),
                                     allowed != 0);
    return integer(1);
}

// A pending digit is delivered only if the same gates still hold at consume
// time: active practice, foreground window, no edit focus and a fresh lease.
static bool practiceTrainingConsumeAllowed(unsigned now) {
    if (!supported || !practiceInstalled || !inPractice()) return false;
    if (!qqt_practice_record_keys::fresh(practiceTrainingKeyLease, now)) return false;
    DWORD foregroundPid = 0;
    GetWindowThreadProcessId(GetForegroundWindow(), &foregroundPid);
    if (foregroundPid != GetCurrentProcessId()) return false;
    if (practiceMp4EditFocusNative()) return false;
    return true;
}

// Consumptive read: returns 0, 3 (toggle infinite health + bubbles) or
// 4 (restart). An expired or no-longer-permitted action is discarded rather
// than delivered late, and the pending slot is always cleared.
static PyObject* practiceTrainingHotkeyPy(PyObject*, PyObject*) {
    const unsigned now = GetTickCount();
    const unsigned action = practiceTrainingPendingAction;
    const unsigned at = practiceTrainingPendingAt;
    practiceTrainingPendingAction = 0;
    practiceTrainingPendingAt = 0;
    if (!action) return integer(0);
    if (now - at > practiceTrainingPendingTtlMs) return integer(0);
    if (!practiceTrainingConsumeAllowed(now)) return integer(0);
    return integer(static_cast<int>(action));
}

static PyObject* practiceTrainingStatusPy(PyObject*, PyObject*) {
    const unsigned now = GetTickCount();
    const bool fresh = qqt_practice_record_keys::fresh(practiceTrainingKeyLease, now);
    const unsigned age = practiceTrainingKeyLease.allowed && fresh
        ? now - practiceTrainingKeyLease.refresh : 0;
    const unsigned pending = practiceTrainingPendingAt &&
        now - practiceTrainingPendingAt <= practiceTrainingPendingTtlMs
        ? practiceTrainingPendingAction : 0;
    return buildValue("(iiiiiii)", fresh ? 1 : 0,
        static_cast<int>(practiceTrainingKeyPress.presses),
        static_cast<int>(practiceTrainingKeyPress.accepted),
        static_cast<int>(practiceTrainingKeyPress.blocked),
        static_cast<int>(pending),
        static_cast<int>(age),
        static_cast<int>(practiceTrainingKeyPress.lastAccepted));
}
