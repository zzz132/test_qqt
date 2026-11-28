#include "practice_training_keys.h"
#include <cstdio>
#include <cstdlib>

static void expect(bool value, const char* rule) {
    if (!value) {
        std::fprintf(stderr, "FAIL %s\n", rule);
        std::exit(1);
    }
    std::printf("PASS %s\n", rule);
}

int main() {
    using qqt_practice_record_keys::Lease;
    using qqt_practice_record_keys::permit;
    using qqt_practice_training_keys::Action;
    using qqt_practice_training_keys::Press;
    using qqt_practice_training_keys::decide;

    Lease lease;
    Press keys;

    // No UI lease: a press edge is observed but must not act.
    expect(decide(lease, keys, 1000, 4) == Action::None, "3 without UI lease is refused");
    expect(keys.presses == 1 && keys.blocked == 1, "refused 3 is counted");
    expect(decide(lease, keys, 1001, 4) == Action::None, "holding refused 3 does not repeat");
    expect(decide(lease, keys, 1100, 0) == Action::None, "released 3 resets the edge");

    // Fresh lease (180 ms stable) accepts one action per press edge.
    permit(lease, 1200, true);
    permit(lease, 1400, true);
    expect(decide(lease, keys, 1400, 4) == Action::ToggleInfinite, "3 toggles after UI ready");
    expect(decide(lease, keys, 1410, 4) == Action::None, "holding 3 fires once");
    expect(decide(lease, keys, 1420, 0) == Action::None, "releasing 3 has no action");
    expect(decide(lease, keys, 1530, 8) == Action::Restart, "4 restarts after release");
    expect(decide(lease, keys, 1540, 8) == Action::None, "holding 4 fires once");
    expect(decide(lease, keys, 1550, 0) == Action::None, "releasing 4 has no action");

    // Chord 3+4 in one sample is ambiguous and refused.
    expect(decide(lease, keys, 1560, 12) == Action::None, "simultaneous 3 and 4 is refused");
    expect(keys.blocked == 2, "chord is counted as blocked");

    // Quiet interval rejects a second edge too quickly even with a fresh lease.
    permit(lease, 1580, true);
    expect(decide(lease, keys, 1580, 4) == Action::None, "quiet interval blocks rapid 3");
    expect(decide(lease, keys, 1650, 0) == Action::None, "release resumes sampling");
    expect(decide(lease, keys, 1660, 4) == Action::ToggleInfinite, "3 accepted after quiet interval");

    // A revoked lease blocks the edge and a held key cannot fire when the
    // lease returns: the previous down state is remembered every sample.
    permit(lease, 1620, false);
    decide(lease, keys, 1620, 0);
    expect(decide(lease, keys, 1621, 8) == Action::None, "edit focus/revoked lease refuses 4");
    permit(lease, 1820, true);
    permit(lease, 2020, true);
    expect(decide(lease, keys, 2020, 8) == Action::None, "held 4 does not fire when lease returns");
    decide(lease, keys, 2021, 0);
    expect(decide(lease, keys, 2022, 8) == Action::Restart, "new 4 press restarts");

    // A stalled UI pump expires the lease and refuses actions.
    decide(lease, keys, 2023, 0);
    expect(decide(lease, keys, 2500, 4) == Action::None, "stalled UI expires the lease");

    // Press edges outside bits 3/4 never select an action.
    permit(lease, 2600, true);
    permit(lease, 2800, true);
    expect(decide(lease, keys, 2800, 1) == Action::None, "digit 1 stays owned by the recorder");
    expect(decide(lease, keys, 2801, 0) == Action::None, "release after foreign bit");
    expect(decide(lease, keys, 2810, 4) == Action::ToggleInfinite, "3 still works with the lease");

    std::puts("RESULT PASS (pure training-key rules only, not game acceptance)");
    return 0;
}
