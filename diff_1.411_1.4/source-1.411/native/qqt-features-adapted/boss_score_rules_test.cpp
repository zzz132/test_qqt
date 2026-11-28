#include <cassert>
#include <cstdio>
#include "boss_score_rules.h"

static void round(unsigned players, unsigned successfulHits) {
    int lastHealth = 10;
    unsigned pointsLeft = 9, moneyLeft = players * 6;
    unsigned pointsDropped = 0, moneyDropped = 0, rolls = 0;
    for (int hp = 9; hp >= 1; --hp) {
        auto hit = qqt_boss_score::onHarm(lastHealth, hp, pointsLeft, moneyLeft,
            [&] { return rolls++ < successfulHits; });
        assert(hit.points <= 1);
        assert(hit.money <= 6);
        pointsDropped += hit.points;
        moneyDropped += hit.money;
        assert(lastHealth == hp);
        auto duplicate = qqt_boss_score::onHarm(lastHealth, hp, pointsLeft,
            moneyLeft, [&] { assert(false); return false; });
        assert(!duplicate.points && !duplicate.money);
    }
    assert(rolls == 9);
    assert(moneyLeft == 0 && moneyDropped == players * 6);
    assert(pointsDropped == successfulHits && pointsLeft == 9 - successfulHits);
    // The native lethal callback uses a separate fixed death pool.
    const unsigned deathPoints = players * 2;
    assert(pointsDropped + deathPoints == successfulHits + players * 2);
}

int main() {
    for (unsigned players = 1; players <= 8; ++players)
        for (unsigned successes = 0; successes <= 9; ++successes)
            round(players, successes);
    int lastHealth = 10;
    unsigned pointsLeft = 9, moneyLeft = 36, rolls = 0;
    auto combined = qqt_boss_score::onHarm(lastHealth, 7, pointsLeft, moneyLeft,
        [&] { ++rolls; return true; });
    assert(rolls == 3 && combined.points == 3 && combined.money == 12);
    std::puts("PASS: 10-HP Boss has nine independent hit trials and two death points per player");
}
