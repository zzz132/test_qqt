#include <cassert>
#include <cstdio>
#include <initializer_list>
#include "practice_rules.h"

int main() {
    static_assert(sizeof(void*) == 4, "Verify the original x86 client layout");
    uint8_t packet[qqt_practice::beginSize + 16], original[sizeof(packet)];
    const unsigned roleOffset = qqt_practice::players + 2;
    for (int role = -1; role <= 256; ++role) {
        std::memset(packet, 0xa5, sizeof(packet));
        packet[qqt_practice::playerCount] = 1;
        std::memcpy(original, packet, sizeof(packet));
        bool chosen = qqt_practice::selectCharacter(packet, role);
        assert(chosen == qqt_practice::playableCharacter(role));
        for (unsigned byte = 0; byte < sizeof(packet); ++byte)
            assert(packet[byte] == (chosen && byte == roleOffset ? role : original[byte]));
    }
    for (int count : {0, 2, 6, 8}) {
        packet[qqt_practice::playerCount] = static_cast<uint8_t>(count);
        std::memcpy(original, packet, sizeof(packet));
        assert(!qqt_practice::selectCharacter(packet, 22));
        assert(!std::memcmp(packet, original, sizeof(packet)));
    }
    assert(!qqt_practice::selectCharacter(nullptr, 1));
    std::puts("PASS: all 18 practice roles; only the single-player character byte changes, multiplayer and guards retained.");
}
