// Offline checks for native/common/held_direction_keys.h. No engine, no window
// messages: the test feeds the four configured codes and a raw 256-byte poll.
#include "held_direction_keys.h"

#include <cstdint>
#include <cstdio>

namespace {

int g_checks = 0;
int g_failures = 0;

void check(bool ok, const char* what, int line) {
    ++g_checks;
    if (!ok) {
        ++g_failures;
        std::printf("FAIL line %d: %s\n", line, what);
    }
}

#define CHECK(cond) check((cond), #cond, __LINE__)

constexpr unsigned char kLeft = 0x1E;   // configured left scan
constexpr unsigned char kRight = 0x20;  // configured right scan
constexpr unsigned char kUp = 0x11;     // configured up scan
constexpr unsigned char kDown = 0x1F;   // configured down scan
constexpr uint32_t kLimit = qqt_input::HeldDirections::kHoldLimitMs;

void make_codes(unsigned char codes[4]) {
    codes[0] = kLeft;
    codes[1] = kRight;
    codes[2] = kUp;
    codes[3] = kDown;
}

bool down(const unsigned char* keys, unsigned char code) { return (keys[code] & 0x80) != 0; }

void raw(unsigned char* keys, unsigned char code, bool isDown) {
    keys[code] = isDown ? static_cast<unsigned char>(keys[code] | 0x80)
                        : static_cast<unsigned char>(keys[code] & ~0x80);
}

// Fresh press is usable at once; 19999 ms keeps it and 20000 ms drops only this key.
void test_press_and_19999_20000() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4];
    make_codes(codes);
    unsigned char keys[256] = {};

    raw(keys, kLeft, true);
    policy.filter(keys, codes, true, true, 1000);
    CHECK(down(keys, kLeft));

    raw(keys, kLeft, true);
    policy.filter(keys, codes, true, true, 1000 + 19999);
    CHECK(down(keys, kLeft));

    raw(keys, kLeft, true);
    policy.filter(keys, codes, true, true, 1000 + 20000);
    CHECK(!down(keys, kLeft));

    raw(keys, kLeft, true);
    policy.filter(keys, codes, true, true, 1000 + 25000);
    CHECK(!down(keys, kLeft));  // still held: stays cleared

    raw(keys, kLeft, false);
    policy.filter(keys, codes, true, true, 1000 + 26000);
    raw(keys, kLeft, true);
    policy.filter(keys, codes, true, true, 1000 + 26001);
    CHECK(down(keys, kLeft));  // release then press again works
}

// Unsigned elapsed survives a 32-bit wrap at both sides of the boundary.
void test_u32_wrap() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4];
    make_codes(codes);
    unsigned char keys[256] = {};
    const uint32_t start = 0xFFFFF000u;

    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, start);
    CHECK(down(keys, kUp));

    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, static_cast<uint32_t>(start + kLimit - 1));
    CHECK(down(keys, kUp));

    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, static_cast<uint32_t>(start + kLimit));
    CHECK(!down(keys, kUp));
}

// Each physical code keeps its own clock regardless of iteration order.
void test_two_keys_order() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4] = {kUp, kDown, kRight, kLeft};  // reversed order
    unsigned char keys[256] = {};

    raw(keys, kLeft, true);
    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, 100);  // left starts at 100
    raw(keys, kUp, false);
    policy.filter(keys, codes, true, true, 500);  // up seen released
    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, 600);  // up starts at 600

    raw(keys, kLeft, true);
    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, 100 + 19999);  // left at 19999, up at 19499
    CHECK(down(keys, kLeft));
    CHECK(down(keys, kUp));

    raw(keys, kLeft, true);
    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, 20000 + 100);  // left reached 20000
    CHECK(!down(keys, kLeft));
    CHECK(down(keys, kUp));  // up is younger and must not expire with it

    raw(keys, kLeft, true);
    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, 20500 + 100);
    CHECK(!down(keys, kLeft));
    CHECK(!down(keys, kUp));
}

// Two focus-loss messages with no read in between must not leak the hold.
void test_double_focus_lost() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4];
    make_codes(codes);
    unsigned char keys[256] = {};

    raw(keys, kRight, true);
    policy.filter(keys, codes, true, true, 0);
    CHECK(down(keys, kRight));

    policy.focusLost();
    policy.focusLost();
    raw(keys, kRight, true);
    policy.filter(keys, codes, true, true, 10);
    CHECK(!down(keys, kRight));

    raw(keys, kRight, true);
    policy.filter(keys, codes, true, true, 20);
    CHECK(!down(keys, kRight));  // holding across the loss never resumes

    raw(keys, kRight, false);
    policy.filter(keys, codes, true, true, 30);
    raw(keys, kRight, true);
    policy.filter(keys, codes, true, true, 40);
    CHECK(down(keys, kRight));  // a fresh press after a seen release works
}

// A background poll with successful reads is still blind: every configured
// direction is masked and needs a release even though the read itself worked.
void test_background_masks_though_read_ok() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4];
    make_codes(codes);
    unsigned char keys[256] = {};
    keys[kLeft] = 0x81;  // down plus another state bit
    keys[kRight] = 0x80;
    keys[kUp] = 0x80;
    keys[kDown] = 0x80;
    keys[0x30] = 0x80;  // unrelated key must survive

    policy.filter(keys, codes, false, true, 0);  // background, read still succeeded
    CHECK(!down(keys, kLeft));
    CHECK(!down(keys, kRight));
    CHECK(!down(keys, kUp));
    CHECK(!down(keys, kDown));
    CHECK(keys[kLeft] == 0x01);  // only 0x80 cleared
    CHECK(keys[0x30] == 0x80);

    policy.filter(keys, codes, true, true, 10);
    CHECK(!down(keys, kLeft));  // still down and unseen before: masked

    raw(keys, kLeft, false);
    raw(keys, kDown, false);
    policy.filter(keys, codes, true, true, 20);
    raw(keys, kLeft, true);
    policy.filter(keys, codes, true, true, 21);
    CHECK(down(keys, kLeft));
}

// A failed read must not unlock, and unknown bytes must never become a press.
void test_failed_read_keeps_lock() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4];
    make_codes(codes);
    unsigned char keys[256] = {};

    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, 0);
    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, kLimit);
    CHECK(!down(keys, kUp));  // timed out, now waiting for a release

    raw(keys, kUp, false);
    policy.filter(keys, codes, true, false, kLimit + 5000);  // failed read
    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, kLimit + 6000);
    CHECK(!down(keys, kUp));  // failure did not unlock

    keys[kUp] = 0xFF;  // garbage from a failed read
    policy.filter(keys, codes, true, false, kLimit + 7000);
    CHECK(keys[kUp] == 0x7F);  // masked, not promoted into a press
    CHECK(!down(keys, kUp));

    raw(keys, kUp, false);
    policy.filter(keys, codes, true, true, kLimit + 8000);
    raw(keys, kUp, true);
    policy.filter(keys, codes, true, true, kLimit + 8001);
    CHECK(down(keys, kUp));
}

// A key first pressed while the window was in the background stays silent;
// if the first foreground read already shows it up, it can be used at once.
void test_pressed_while_background() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4];
    make_codes(codes);
    unsigned char keys[256] = {};

    raw(keys, kDown, true);
    policy.filter(keys, codes, false, true, 0);  // background sample
    CHECK(!down(keys, kDown));

    policy.focusLost();  // message may arrive after the background read
    raw(keys, kDown, true);
    policy.filter(keys, codes, true, true, 5);
    CHECK(!down(keys, kDown));

    raw(keys, kDown, false);
    policy.filter(keys, codes, true, true, 6);
    raw(keys, kDown, true);
    policy.filter(keys, codes, true, true, 7);
    CHECK(down(keys, kDown));  // release seen after return: press is usable
}

// Not pressed before the loss, pressed only while away: the first foreground
// read that already shows it up must leave the key immediately usable.
void test_background_new_press_released_on_return() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4];
    make_codes(codes);
    unsigned char keys[256] = {};

    policy.filter(keys, codes, true, true, 0);  // nothing held
    raw(keys, kDown, true);
    policy.filter(keys, codes, false, true, 100);  // new press, background
    CHECK(!down(keys, kDown));

    raw(keys, kDown, false);
    policy.filter(keys, codes, true, true, 200);  // first foreground read: up
    CHECK(!down(keys, kDown));

    raw(keys, kDown, true);
    policy.filter(keys, codes, true, true, 201);
    CHECK(down(keys, kDown));  // usable right away, no extra release needed

    raw(keys, kDown, true);
    policy.filter(keys, codes, true, true, 201 + kLimit - 1);
    CHECK(down(keys, kDown));  // and it still keeps its own 20 s clock
    raw(keys, kDown, true);
    policy.filter(keys, codes, true, true, 201 + kLimit);
    CHECK(!down(keys, kDown));
}

// Auto-repeat keeps the original start, and only the direction's 0x80 is cleared.
void test_repeat_timer_and_other_keys() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4];
    make_codes(codes);
    unsigned char keys[256] = {};
    keys[kLeft] = 0x81;   // direction down plus another state bit
    keys[0x30] = 0x80;    // unrelated key held
    keys[0x39] = 0x00;    // unrelated key released

    policy.filter(keys, codes, true, true, 0);
    for (uint32_t t = 1000; t < kLimit; t += 1000) {  // system repeat samples
        keys[kLeft] = 0x81;
        policy.filter(keys, codes, true, true, t);
        CHECK(down(keys, kLeft));
    }
    raw(keys, kLeft, true);
    policy.filter(keys, codes, true, true, kLimit);
    CHECK(keys[kLeft] == 0x01);  // only 0x80 cleared
    CHECK(keys[0x30] == 0x80);
    CHECK(keys[0x39] == 0x00);
}

// Duplicate and zero mappings must not turn one sample into several timers.
void test_duplicate_and_zero_mapping() {
    qqt_input::HeldDirections policy;
    unsigned char codes[4] = {kLeft, kLeft, 0, 0};
    unsigned char keys[256] = {};

    keys[kLeft] = 0x80;
    keys[0] = 0x80;  // must never be treated as a direction
    policy.filter(keys, codes, true, true, 0);
    CHECK(down(keys, kLeft));

    keys[kLeft] = 0x80;
    keys[0] = 0x80;
    policy.filter(keys, codes, true, true, kLimit);
    CHECK(!down(keys, kLeft));  // single timer from the first sample
    CHECK(down(keys, 0));       // zero mapping untouched
}

}  // namespace

int main() {
    test_press_and_19999_20000();
    test_u32_wrap();
    test_two_keys_order();
    test_double_focus_lost();
    test_background_masks_though_read_ok();
    test_failed_read_keeps_lock();
    test_pressed_while_background();
    test_background_new_press_released_on_return();
    test_repeat_timer_and_other_keys();
    test_duplicate_and_zero_mapping();

    std::printf("%s: %d checks, %d failures\n", g_failures == 0 ? "PASS" : "FAIL", g_checks,
                g_failures);
    return g_failures == 0 ? 0 : 1;
}
