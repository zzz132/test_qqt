#include <cassert>
#include <cstdio>
#include <initializer_list>
#include "football_rules.h"

int main() {
    const unsigned maps[] = {0, 1, 700, 701, 702, 703, 1001, 1601};
    const unsigned markers[] = {0, 1500, 180000, 240000, 269999, 270000, 270001, 0xffffffffU};
    const unsigned originals[] = {1500, 180000, 240000, 0x7fffffffU};
    for (unsigned map : maps) for (int rule = 0; rule <= 13; ++rule)
        for (unsigned marker : markers) for (unsigned original : originals) {
            const unsigned expected = (map == 701 || map == 702) && rule == 2 && marker == 270000
                ? 270000 : original;
            assert(qqt_football::roundLimit(original, map, rule, marker) == expected);
        }
    // Reusing the same room/game allocation must not retain a prior marker.
    for (unsigned map : {701U, 702U}) {
        assert(qqt_football::roundLimit(240000, map, 2, 270000) == 270000);
        assert(qqt_football::roundLimit(240000, map, 2, 240000) == 240000);
        assert(qqt_football::roundLimit(240000, map, 2, 270000) == 270000);
    }
    assert(qqt_football::dispatchSpeed(701, 2, 12, 10) == 10);
    assert(qqt_football::dispatchSpeed(702, 2, 12, 10) == 400);
    assert(qqt_football::dispatchSpeed(702, 1, 12, 10) == 10);
    assert(qqt_football::dispatchSpeed(702, 2, 11, 10) == 10);
    assert(qqt_football::dispatchSpeed(702, 2, 12, 500) == 500);
    std::puts("PASS: soccer Boss duration marker matrix, repeated-match reset, existing satellite speed");
}
